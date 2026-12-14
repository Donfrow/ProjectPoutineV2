package localsip

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

const (
	firstSwitchRTP = 16384
	lastSwitchRTP  = 16407
)

func mediaPort(body string) (int, error) {
	port, direction, err := parseMediaDescription(body)
	if err != nil {
		return 0, err
	}
	if direction != "sendrecv" {
		return 0, errors.New("SIP answer did not permit bidirectional media")
	}
	return port, nil
}

// LoopbackPCMUOfferPort validates the media endpoint of a local SIP offer.
func LoopbackPCMUOfferPort(body string) (int, error) {
	return mediaPort(body)
}

func parseMediaDescription(body string) (int, string, error) {
	port, connectionFound := 0, false
	direction, directionFound := "sendrecv", false
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "c="):
			if !slices.Equal(strings.Fields(strings.TrimPrefix(line, "c=")), []string{"IN", "IP4", "127.0.0.1"}) {
				return 0, "", errors.New("SIP description offered a non-loopback media address")
			}
			connectionFound = true
		case strings.HasPrefix(line, "m="):
			parts := strings.Fields(strings.TrimPrefix(line, "m="))
			if port != 0 || len(parts) < 4 || parts[0] != "audio" || parts[2] != "RTP/AVP" || !slices.Contains(parts[3:], "0") {
				return 0, "", errors.New("SIP description did not offer one PCMU audio stream")
			}
			value, err := strconv.Atoi(parts[1])
			if err != nil || value < firstSwitchRTP || value > lastSwitchRTP || value%2 != 0 {
				return 0, "", errors.New("SIP description offered a media port outside the switch RTP fixture")
			}
			port = value
		case strings.HasPrefix(line, "a=rtpmap:0 "):
			if !strings.EqualFold(line, "a=rtpmap:0 PCMU/8000") && !strings.EqualFold(line, "a=rtpmap:0 PCMU/8000/1") {
				return 0, "", errors.New("SIP description mapped payload 0 away from PCMU")
			}
		case line == "a=inactive" || line == "a=sendonly" || line == "a=recvonly" || line == "a=sendrecv":
			next := strings.TrimPrefix(line, "a=")
			if directionFound && direction != next {
				return 0, "", errors.New("SIP description sent conflicting media directions")
			}
			direction, directionFound = next, true
		}
	}
	if !connectionFound || port == 0 {
		return 0, "", errors.New("SIP description did not include bounded loopback PCMU media")
	}
	return port, direction, nil
}
