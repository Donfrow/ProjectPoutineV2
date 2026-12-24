package stationrelay

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
)

const (
	recipientProfile           = "voice-callback-guard"
	recipientSIPIP             = "127.0.0.1"
	recipientBindURL           = "sip:mod_sofia@127.0.0.1:5072;maddr=127.0.0.1;transport=udp"
	recipientProfileProbeLimit = 250 * time.Millisecond
)

// Only the exact, authenticated Sofia absence response can authorize a fault
// report. The same ESL connection confirms the original core around the check.
func (n nativeSource) recipientProfilePresent(ctx context.Context, core string, withinWindow func() bool) (bool, error) {
	probe, cancel := context.WithTimeout(ctx, recipientProfileProbeLimit)
	defer cancel()
	conn, reader, err := n.connect(probe)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	stop := context.AfterFunc(probe, func() { _ = conn.Close() })
	defer stop()

	sameCore := func() bool {
		boot, err := nativeAPIRequest(probe, conn, reader, "global_getvar core_uuid", 128, withinWindow)
		return err == nil && boot == core
	}
	if !sameCore() {
		return false, errors.New("station executor could not validate its preflight switch core")
	}
	status, err := nativeAPIRequest(probe, conn, reader, "sofia xmlstatus profile "+recipientProfile, 16<<10, withinWindow)
	if err != nil {
		return false, errors.New("station executor could not confirm its recipient profile status")
	}
	if status == "Invalid Profile!" {
		// The specific lookup can also fail while a running profile's
		// read lock is unavailable. Require an independent registry result
		// on the same connection before treating the route as unavailable.
		list, err := nativeAPIRequest(probe, conn, reader, "sofia xmlstatus", 16<<10, withinWindow)
		if err == nil && sameCore() && recipientProfileAbsent(list) {
			return false, nil
		}
		return false, errors.New("station executor could not confirm recipient profile absence")
	}
	if !sameCore() || !exactRecipientProfile(status) {
		return false, errors.New("station executor received an unrecognized recipient profile status")
	}
	return true, nil
}

func recipientProfileAbsent(status string) bool {
	var list struct {
		XMLName xml.Name `xml:"profiles"`
		Entries []struct {
			XMLName xml.Name
			Name    []string `xml:"name"`
			Type    []string `xml:"type"`
			State   []string `xml:"state"`
		} `xml:",any"`
	}
	if !readRecipientProfileXML(status, &list) || list.XMLName.Space != "" {
		return false
	}
	otherRunningProfile := false
	for _, entry := range list.Entries {
		if entry.XMLName.Space != "" || len(entry.Name) != 1 || len(entry.Type) != 1 || len(entry.State) != 1 ||
			entry.Name[0] == "" || entry.Type[0] != entry.XMLName.Local {
			return false
		}
		switch entry.XMLName.Local {
		case "profile":
			if !runningSofiaProfile(entry.State[0]) {
				return false
			}
			otherRunningProfile = true
		case "alias":
			if entry.State[0] != "ALIASED" {
				return false
			}
		case "gateway":
			if entry.State[0] == "" {
				return false
			}
		default:
			return false
		}
		if entry.Name[0] == recipientProfile && entry.XMLName.Local != "gateway" {
			return false
		}
	}
	return otherRunningProfile
}

func runningSofiaProfile(state string) bool {
	text, ok := strings.CutPrefix(state, "RUNNING (")
	count, variant, closed := strings.Cut(text, ")")
	if !ok || !closed {
		return false
	}
	inUse, err := strconv.ParseUint(count, 10, 32)
	if err != nil || strconv.FormatUint(inUse, 10) != count {
		return false
	}
	return variant == "" || variant == " (TLS)" || variant == " (WS)" || variant == " (WSS)"
}

func exactRecipientProfile(status string) bool {
	var profile struct {
		XMLName xml.Name `xml:"profile"`
		Info    []struct {
			Name    []string `xml:"name"`
			Alias   []string `xml:"alias-of"`
			SIPIP   []string `xml:"sip-ip"`
			BindURL []string `xml:"bind-url"`
		} `xml:"profile-info"`
	}
	if !readRecipientProfileXML(status, &profile) || profile.XMLName.Space != "" || len(profile.Info) != 1 {
		return false
	}
	info := profile.Info[0]
	return len(info.Name) == 1 && info.Name[0] == recipientProfile && len(info.Alias) == 0 &&
		len(info.SIPIP) == 1 && info.SIPIP[0] == recipientSIPIP &&
		len(info.BindURL) == 1 && info.BindURL[0] == recipientBindURL
}

func readRecipientProfileXML(status string, target any) bool {
	decoder := xml.NewDecoder(strings.NewReader(status))
	decoder.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
		// Sofia emits ISO-8859-1 profile status on the pinned switch.
		if !strings.EqualFold(charset, "ISO-8859-1") {
			return nil, errors.New("unknown Sofia XML encoding")
		}
		data, err := io.ReadAll(input)
		if err != nil {
			return nil, err
		}
		var decoded strings.Builder
		decoded.Grow(len(data))
		for _, value := range data {
			decoded.WriteRune(rune(value))
		}
		return strings.NewReader(decoded.String()), nil
	}
	if err := decoder.Decode(target); err != nil {
		return false
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return true
		}
		text, ok := token.(xml.CharData)
		if err != nil || !ok || strings.TrimSpace(string(text)) != "" {
			return false
		}
	}
}
