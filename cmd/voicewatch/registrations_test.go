package main

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestRegistrationReportPinnedProjection(t *testing.T) {
	const binding = "00000000-0000-0000-0000-000000000001"
	const observation = "00000000-0000-0000-0000-000000000002"
	const row = `{"reg_user":"0021","realm":"Office.Example","token":"private","network_ip":"192.0.2.44","url":"sip:private@example","expires":"1767225660"}`
	const prefix = `{"binding":"` + binding + `","observation":"` + observation + `","at":"2026-01-01T00:00:00Z","rows":`
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct{ name, body, want string }{
		{"registered", `{"row_count":1,"rows":[` + row + `]}`, prefix + `[{"number":"0021","realm":"office.example","expires":1767225660}]}`},
		{"empty", `{"row_count": 0}`, prefix + `[]}`},
		{"no count", `{}`, ""},
		{"null rows", `{"row_count":0,"rows":null}`, ""},
		{"truncated", `{"row_count":1,"rows":[` + row, ""},
		{"missing rows", `{"row_count":1}`, ""},
		{"count mismatch", `{"row_count":2,"rows":[` + row + `]}`, ""},
		{"duplicate field", `{"row_count":1,"rows":[{"reg_user":"0021",` + row[1:] + `]}`, ""},
		{"duplicate contact", `{"row_count":2,"rows":[` + row + `,` + strings.ToLower(row) + `]}`, ""},
		{"expired", `{"row_count":1,"rows":[` + strings.Replace(row, "1767225660", "1767225600", 1) + `]}`, ""},
		{"invalid user", `{"row_count":1,"rows":[` + strings.Replace(row, "0021", "sip:0021", 1) + `]}`, ""},
		{"invalid realm", `{"row_count":1,"rows":[` + strings.Replace(row, "Office.Example", "Agent@Office.Example", 1) + `]}`, ""},
		{"address realm", `{"row_count":1,"rows":[` + strings.Replace(row, "Office.Example", "192.0.2.1", 1) + `]}`, ""},
		{"failed query", `-ERR not available`, ""},
		{"over limit", `{"row_count":513}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reply := fmt.Sprintf("Content-Type: api/response\nContent-Length: %d\n\n%s", len(tt.body), tt.body)
			var command bytes.Buffer
			got := registrationReport(&command, bufio.NewReader(strings.NewReader(reply)), binding, observation, at)
			if command.String() != "api show registrations as json\n\n" || string(got) != tt.want {
				t.Errorf("unexpected registration report %q", got)
			}
		})
	}
}

func TestRegistrationScopeRequiresLiveSubscription(t *testing.T) {
	s := new(deliverySpool)
	if b, o := s.registrationScope(); b != "" || o != "" {
		t.Fatal("no observation")
	}
	s.state.Active = &voicewire.Event{Binding: "binding", Observation: "running"}
	if b, o := s.registrationScope(); b != "binding" || o != "running" {
		t.Fatal("wrong active subscription")
	}
	s.stopped = true
	if b, o := s.registrationScope(); b != "" || o != "" {
		t.Fatal("stopped spool")
	}
}
