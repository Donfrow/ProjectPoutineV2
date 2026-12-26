package voicewire

import (
	"fmt"
	"testing"
	"time"
)

func TestRegistrationsRequireCompleteScopedReport(t *testing.T) {
	report := Registrations{Binding: "00000000-0000-0000-0000-000000000001", Observation: "00000000-0000-0000-0000-000000000002", At: time.Unix(1767225600, 0)}
	if report.Valid() {
		t.Fatal("omitted registrations treated as an explicit absence")
	}
	report.Rows = []Registration{}
	if !report.Valid() {
		t.Fatal("explicit absence rejected")
	}
	for i := range MaxRegistrations {
		report.Rows = append(report.Rows, Registration{Number: fmt.Sprint(i), Realm: "office.example", Expires: report.At.Unix() + 120})
	}
	if !report.Valid() {
		t.Fatal("valid populated report rejected")
	}
	for _, tt := range []struct {
		name   string
		change func(*Registrations)
	}{
		{"binding", func(s *Registrations) { s.Binding = "" }},
		{"observation", func(s *Registrations) { s.Observation = "browser" }},
		{"timestamp", func(s *Registrations) { s.At = time.Time{} }},
		{"oversize", func(s *Registrations) {
			s.Rows = append(s.Rows, Registration{Number: "9999", Realm: "office.example", Expires: s.At.Unix() + 60})
		}},
		{"duplicate", func(s *Registrations) { s.Rows[1] = s.Rows[0] }},
		{"expired", func(s *Registrations) { s.Rows[1].Expires = s.At.Unix() }},
		{"overflow", func(s *Registrations) { s.Rows[1].Expires = 253402300800 }},
		{"mixed case", func(s *Registrations) { s.Rows[1].Realm = "Office.example" }},
		{"IP literal", func(s *Registrations) { s.Rows[1].Realm = "192.0.2.1" }},
		{"contact", func(s *Registrations) { s.Rows[1].Number = "sip:user@host" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			bad := report
			bad.Rows = append([]Registration(nil), report.Rows...)
			tt.change(&bad)
			if bad.Valid() {
				t.Fatal("invalid report accepted")
			}
		})
	}
}
