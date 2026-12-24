package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	eslAddress              = "127.0.0.1:8021"
	eslSetupTimeout         = 5 * time.Second
	eslReadTimeout          = 60 * time.Second
	eslMaxLine              = 4096
	eslMaxHeaders           = 12 * 1024
	eslMaxBody              = 128 * 1024
	eslSubscription         = "event json CHANNEL_PARK CHANNEL_HANGUP_COMPLETE CHANNEL_BRIDGE CHANNEL_UNBRIDGE CHANNEL_HOLD CHANNEL_UNHOLD PLAYBACK_STOP DTMF RECORD_START RECORD_STOP HEARTBEAT\n\n"
	eslObservationID        = "v2-park"
	eslAdmissionID          = "v2-admission"
	eslStationID            = "v2-station"
	eslTransferID           = "v2-transfer-park"
	eslTransferContext      = "voice-transfer"
	eslTransferDestination  = "7005"
	stationHeader           = "variable_sip_h_X-Poutine-Station"
	transferReleaseVariable = "poutine_transfer_release_request"
	transferReleaseHeader   = "variable_" + transferReleaseVariable
)

type observationEvent struct {
	ReturnIdentity      string
	Kind, CoreID, LegID string
	At                  time.Time
	Admission           bool
	EndReason           string
	Survey              string
	PeerID              string
	TokenDigest         string
	TransferMarker      string
	HoldMarker          string
	WorkflowMarker      string
	WorkflowResult      string
}

type eslFrame struct {
	contentType string
	reply       string
	body        []byte
}

// streamESL connects only to the private switch listener. The ESL credential
// has control permissions, so the transmitted commands are deliberately fixed.
func streamESL(ctx context.Context, password string, listening func() error, consume func(observationEvent) error) error {
	if !eslValidPassword(password) {
		return errors.New("invalid ESL credential configuration")
	}
	dialer := net.Dialer{Timeout: eslSetupTimeout}
	conn, err := dialer.DialContext(ctx, "tcp4", eslAddress)
	if err != nil {
		return fmt.Errorf("connect to loopback ESL: %w", err)
	}
	defer conn.Close()
	err = readESL(ctx, conn, password, listening, consume)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func eslValidPassword(password string) bool {
	if len(password) != 64 {
		return false
	}
	return strings.IndexFunc(password, func(c rune) bool {
		return (c < '0' || c > '9') && (c < 'a' || c > 'f')
	}) < 0
}

func readESL(ctx context.Context, conn net.Conn, password string, listening func() error, consume func(observationEvent) error) error {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := conn.SetDeadline(time.Now().Add(eslSetupTimeout)); err != nil {
		return err
	}
	reader := bufio.NewReaderSize(conn, eslMaxLine)
	challenge, err := readESLFrame(reader)
	if err != nil || challenge.contentType != "auth/request" || len(challenge.body) != 0 {
		return errors.New("invalid ESL auth challenge")
	}
	if err := eslCommand(conn, reader, "auth "+password+"\n\n"); err != nil {
		return errors.New("ESL authentication failed")
	}
	if err := eslCommand(conn, reader, eslSubscription); err != nil {
		return errors.New("ESL event subscription failed")
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	if err := conn.SetReadDeadline(time.Now().Add(eslReadTimeout)); err != nil {
		return err
	}
	if err := listening(); err != nil {
		return err
	}
	for {
		frame, err := readESLFrame(reader)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("read ESL event: %w", err)
		}
		if frame.contentType != "text/event-json" {
			return errors.New("unexpected ESL event frame")
		}
		event, err := decodeESLEvent(frame.body)
		if err != nil {
			return err
		}
		if event.Kind == "" {
			continue
		}
		if event.Kind == "heartbeat" {
			if err := conn.SetReadDeadline(time.Now().Add(eslReadTimeout)); err != nil {
				return err
			}
		}
		if err := consume(event); err != nil {
			return err
		}
	}
}

func eslCommand(conn net.Conn, reader *bufio.Reader, command string) error {
	if _, err := io.WriteString(conn, command); err != nil {
		return err
	}
	reply, err := readESLFrame(reader)
	if err != nil || reply.contentType != "command/reply" || len(reply.body) != 0 ||
		(reply.reply != "+OK" && !strings.HasPrefix(reply.reply, "+OK ")) {
		return errors.New("ESL command refused")
	}
	return nil
}

func readESLFrame(reader *bufio.Reader) (eslFrame, error) {
	var frame eslFrame
	var total int
	var length int
	seen := make(map[string]bool, 3)
	for {
		line, err := reader.ReadSlice('\n')
		if err != nil {
			return eslFrame{}, err
		}
		total += len(line)
		if total > eslMaxHeaders {
			return eslFrame{}, errors.New("ESL headers exceed limit")
		}
		line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte{'\n'}), []byte{'\r'})
		if len(line) == 0 {
			break
		}
		name, value, ok := strings.Cut(string(line), ":")
		if !ok || name == "" {
			return eslFrame{}, errors.New("invalid ESL frame header")
		}
		name = strings.ToLower(name)
		value = strings.TrimSpace(value)
		if seen[name] {
			return eslFrame{}, errors.New("duplicate ESL frame header")
		}
		seen[name] = true
		switch name {
		case "content-type":
			frame.contentType = value
		case "reply-text":
			frame.reply = value
		case "content-length":
			length, err = strconv.Atoi(value)
			if err != nil || !eslDigits(value) || length > eslMaxBody {
				return eslFrame{}, errors.New("invalid ESL body length")
			}
		}
	}
	if frame.contentType == "" {
		return eslFrame{}, errors.New("missing ESL content type")
	}
	if length > 0 {
		frame.body = make([]byte, length)
		if _, err := io.ReadFull(reader, frame.body); err != nil {
			return eslFrame{}, err
		}
	}
	return frame, nil
}

func eslDigits(value string) bool {
	return value != "" && strings.IndexFunc(value, func(c rune) bool { return c < '0' || c > '9' }) < 0
}

// decodeESLEvent projects only the typed, trusted routing fields. FreeSWITCH
// also emits untrusted SIP metadata in the same body, which stays in memory.
func decodeESLEvent(body []byte) (observationEvent, error) {
	fields, err := eslEventFields(body)
	if err != nil {
		return observationEvent{}, err
	}
	if fields["Event-Name"] == "" {
		return observationEvent{}, errors.New("missing ESL event name")
	}
	var event observationEvent
	switch fields["Event-Name"] {
	case "HEARTBEAT":
		event.Kind = "heartbeat"
	case "CHANNEL_BRIDGE":
		event.Kind, event.Admission = "bridged", true
		event.LegID, event.PeerID = fields["Bridge-A-Unique-ID"], fields["Bridge-B-Unique-ID"]
		if !eslUUID(event.LegID) || !eslUUID(event.PeerID) || event.LegID == event.PeerID {
			return observationEvent{}, errors.New("invalid ESL bridge identities")
		}
	case "CHANNEL_UNBRIDGE":
		event.Kind, event.Admission = "unbridged", true
		event.LegID, event.PeerID = fields["Bridge-A-Unique-ID"], fields["Bridge-B-Unique-ID"]
		if !eslUUID(event.LegID) || !eslUUID(event.PeerID) || event.LegID == event.PeerID {
			// Some FreeSWITCH unbridge paths include only the reporting channel.
			event.LegID, event.PeerID = fields["Unique-ID"], ""
			if !eslUUID(event.LegID) {
				return observationEvent{}, nil
			}
		}
	case "CHANNEL_HOLD", "CHANNEL_UNHOLD":
		held := fields["Event-Name"] == "CHANNEL_HOLD"
		function, kind := "switch_ivr_unhold", "resumed"
		if held {
			function, kind = "switch_ivr_hold", "held"
		}
		if fields["Caller-Context"] != "voice-switch" || fields["Caller-Destination-Number"] != "7004" ||
			fields["Call-Direction"] != "inbound" || fields["variable_poutine_voice_observer"] != eslStationID ||
			fields["Event-Calling-Function"] != function || !eslUUID(fields[holdMarkerHeader]) ||
			!eslUUID(fields["Unique-ID"]) {
			return observationEvent{}, nil
		}
		event.Kind, event.Admission, event.LegID, event.HoldMarker = kind, true, fields["Unique-ID"], fields[holdMarkerHeader]
	case "PLAYBACK_STOP", "DTMF":
		marker, leg := fields[workflowMarkerHeader], fields["Unique-ID"]
		if !eslUUID(marker) || !eslUUID(leg) || fields["Caller-Context"] != "voice-switch" ||
			fields["Caller-Destination-Number"] != "7003" || fields["Call-Direction"] != "inbound" ||
			fields["variable_poutine_voice_observer"] != eslAdmissionID {
			return observationEvent{}, nil
		}
		result := "played"
		if fields["Event-Name"] == "DTMF" {
			if fields["DTMF-Source"] != "RTP" || fields["DTMF-Category"] == "" {
				return observationEvent{}, nil
			}
			result = fields["DTMF-Category"]
		} else {
			if fields["Event-Calling-Function"] != "switch_ivr_play_file" ||
				fields["Playback-File-Type"] != "tone_stream" || fields["Playback-Status"] != "done" {
				return observationEvent{}, nil
			}
			switch fields["Playback-File-Path"] {
			case workflowTone:
			case workflowHoldTone:
				result = "elapsed"
			default:
				return observationEvent{}, nil
			}
		}
		event.Kind, event.Admission, event.LegID = "workflow_effect", true, leg
		event.WorkflowMarker, event.WorkflowResult = marker, result
	case "RECORD_START", "RECORD_STOP":
		marker, leg := fields[workflowMarkerHeader], fields["Unique-ID"]
		if !eslUUID(marker) || !eslUUID(leg) || fields["Caller-Context"] != "voice-switch" ||
			fields["Caller-Destination-Number"] != "7003" || fields["Call-Direction"] != "inbound" ||
			fields["variable_poutine_voice_observer"] != eslAdmissionID ||
			fields["Event-Calling-Function"] != "switch_ivr_record_file_event" ||
			fields["Record-File-Path"] != capturePath(marker) {
			return observationEvent{}, nil
		}
		event.Kind = "voicemail_start"
		if fields["Event-Name"] == "RECORD_STOP" {
			event.Kind = "voicemail_stop"
		}
		event.Admission, event.LegID, event.WorkflowMarker = true, leg, marker
	case "CHANNEL_PARK", "CHANNEL_HANGUP_COMPLETE":
		if fields["Call-Direction"] != "inbound" {
			return observationEvent{}, nil
		}
		switch fields["Caller-Context"] {
		case "poutine-survey":
			if fields["Caller-Destination-Number"] != "9358" || fields["variable_poutine_voice_observer"] != "v2-survey" ||
				fields["Event-Name"] != "CHANNEL_HANGUP_COMPLETE" {
				return observationEvent{}, nil
			}
			event.Admission = true
			event.Survey = surveyOutcome(fields)
		case eslTransferContext:
			if fields["Caller-Destination-Number"] != eslTransferDestination || fields["variable_poutine_voice_observer"] != eslTransferID {
				return observationEvent{}, nil
			}
			event.Admission = true
			if fields["Event-Name"] == "CHANNEL_PARK" {
				event.Kind = "repark"
			}
		case "voice-switch":
		default:
			return observationEvent{}, nil
		}
		switch {
		case fields["Caller-Context"] == eslTransferContext || fields["Caller-Context"] == "poutine-survey":
		case fields["Caller-Destination-Number"] == "7002" && fields["variable_poutine_voice_observer"] == eslObservationID:
		case fields["Caller-Destination-Number"] == "7003" && fields["variable_poutine_voice_observer"] == eslAdmissionID:
			event.Admission = true
			// Only accept the authenticated directory identity. Caller ID, SIP
			// From and X-headers are never trusted return destinations.
			if id := fields["variable_sip_auth_username"]; fields["Event-Name"] == "CHANNEL_PARK" &&
				fields["variable_sip_authorized"] == "true" && fields["variable_poutine_callback_identity"] == id && voicewire.IsUUID(id) {
				event.ReturnIdentity = id
			}
		case fields["Caller-Destination-Number"] == "7004" && fields["variable_poutine_voice_observer"] == eslStationID:
			event.Admission = true
			if fields["Event-Name"] == "CHANNEL_PARK" {
				digest, valid := voicewire.StationDigest(fields[stationHeader])
				if !valid || fields[stationHeader+"-1"] != "" {
					return observationEvent{}, nil
				}
				event.Kind, event.TokenDigest = "station", digest
			} else {
				event.Kind = "station_end"
				if marker := fields[transferReleaseHeader]; eslUUID(marker) {
					event.TransferMarker = marker
				}
			}
		default:
			return observationEvent{}, nil
		}
		if event.Kind == "" {
			event.Kind = "park"
		}
		if event.Kind == "park" && fields["Event-Name"] == "CHANNEL_HANGUP_COMPLETE" {
			event.Kind = "hangup"
			if event.Admission {
				switch fields["variable_sip_hangup_disposition"] {
				case "recv_bye", "recv_cancel":
					event.EndReason = "caller_hangup"
				case "send_bye":
					if fields["Hangup-Cause"] == "ALLOTTED_TIMEOUT" {
						event.EndReason = "switch_timeout"
					} else {
						event.EndReason = "unknown_hangup"
					}
				default:
					event.EndReason = "unknown_hangup"
				}
			}
		}
		event.LegID = fields["Unique-ID"]
		if !eslUUID(event.LegID) {
			return observationEvent{}, errors.New("invalid ESL leg identifier")
		}
	default:
		return observationEvent{}, nil
	}
	event.CoreID = fields["Core-UUID"]
	if !eslUUID(event.CoreID) {
		return observationEvent{}, errors.New("invalid ESL core identifier")
	}
	stamp := fields["Event-Date-Timestamp"]
	micros, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || !eslDigits(stamp) || micros <= 0 || micros > 253402300799999999 {
		return observationEvent{}, errors.New("invalid ESL event timestamp")
	}
	event.At = time.UnixMicro(micros).UTC()
	return event, nil
}

func eslEventFields(body []byte) (map[string]string, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, errors.New("invalid ESL event object")
	}
	fields := make(map[string]string, 8)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, errors.New("invalid ESL event field name")
		}
		name, ok := key.(string)
		if !ok {
			return nil, errors.New("invalid ESL event field name")
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, errors.New("invalid ESL event field value")
		}
		switch name {
		case "DTMF-Digit":
			digit, valid := eslFieldString(raw)
			_, seen := fields["DTMF-Category"]
			switch {
			case seen || !valid || len(digit) != 1 || !strings.ContainsAny(digit, "0123456789ABCD*#"):
				fields["DTMF-Category"] = ""
			case digit == "1":
				fields["DTMF-Category"] = "chosen"
			case digit == "2":
				fields["DTMF-Category"] = "alternative"
			default:
				fields["DTMF-Category"] = "invalid"
			}
		case "variable_sip_auth_username", "variable_sip_authorized", "variable_poutine_callback_identity",
			"variable_poutine_survey_answer", "variable_poutine_survey_finished", "variable_poutine_survey_answer_invalid",
			"Hangup-Cause", "variable_sip_hangup_disposition", transferReleaseHeader, holdMarkerHeader, "Event-Calling-Function",
			workflowMarkerHeader, "Playback-File-Path", "Playback-File-Type", "Playback-Status", "DTMF-Source", "Record-File-Path":
			value, valid := eslFieldString(raw)
			previous, seen := fields[name]
			// FreeSWITCH's hangup-complete builder and its channel-data helper
			// both serialize Hangup-Cause. Ambiguous optional evidence must
			// not prevent the observer from recording a verified terminal leg.
			if !valid || (seen && (name != "Hangup-Cause" || previous != value)) {
				value = ""
			}
			fields[name] = value
		case "Event-Name", "Core-UUID", "Unique-ID", "Event-Date-Timestamp", "Call-Direction",
			"Caller-Destination-Number", "Caller-Context", "variable_poutine_voice_observer", "Bridge-A-Unique-ID", "Bridge-B-Unique-ID":
			value, valid := eslFieldString(raw)
			if _, seen := fields[name]; seen || !valid {
				return nil, errors.New("invalid ESL routing field")
			}
			fields[name] = value
		default:
			if strings.EqualFold(name, stationHeader) {
				value, valid := eslFieldString(raw)
				if _, seen := fields[stationHeader]; seen || !valid {
					value = ""
				}
				fields[stationHeader] = value
			} else if strings.HasPrefix(strings.ToLower(name), strings.ToLower(stationHeader)+"-") {
				fields[stationHeader+"-1"] = "duplicate"
			}
		}
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
		return nil, errors.New("invalid ESL event terminator")
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after ESL event")
	}
	return fields, nil
}

func surveyOutcome(fields map[string]string) string {
	if fields["variable_poutine_survey_finished"] == "true" {
		if answer, ok := fields["variable_poutine_survey_answer"]; ok {
			if answer == "1" || answer == "2" {
				return answer
			}
			return "failed"
		}
		if fields["variable_poutine_survey_answer_invalid"] != "" {
			return "failed"
		}
		return "timeout"
	}
	switch fields["variable_sip_hangup_disposition"] {
	case "recv_bye", "recv_cancel":
		return "abandoned"
	}
	if fields["Hangup-Cause"] == "ALLOTTED_TIMEOUT" {
		return "timeout"
	}
	return "failed"
}

func eslFieldString(raw json.RawMessage) (string, bool) {
	var value string
	valid := len(raw) >= 2 && raw[0] == '"' && json.Unmarshal(raw, &value) == nil && len(value) <= 128
	return value, valid
}

func eslUUID(value string) bool {
	if len(value) != 36 || value == "00000000-0000-0000-0000-000000000000" {
		return false
	}
	for i, c := range value {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
