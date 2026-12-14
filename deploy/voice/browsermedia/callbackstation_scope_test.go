//go:build callbackstationqa

package main

import (
	"testing"
	"time"
)

type callbackAdapterMessage struct {
	Type       string     `json:"type"`
	Offer      string     `json:"offer,omitempty"`
	Answer     string     `json:"answer,omitempty"`
	Generation string     `json:"generation,omitempty"`
	Attempt    string     `json:"attempt,omitempty"`
	Capability string     `json:"capability,omitempty"`
	Deadline   *time.Time `json:"deadline,omitempty"`
}

func callbackGrantMatches(grant callbackAdapterMessage, boot, attempt string, deadline time.Time) bool {
	return grant == (callbackAdapterMessage{
		Type: "grant", Generation: boot, Attempt: attempt, Capability: grant.Capability, Deadline: grant.Deadline,
	}) && grant.Capability != "" && grant.Deadline != nil && grant.Deadline.Equal(deadline)
}

func TestCallbackStationBrowserGrantScope(t *testing.T) {
	boot := "08e20026-7e18-4e7d-a56a-01454e116ce3"
	attempt := "bc6080d9-371b-41e5-9f33-f6c6d9562ea0"
	deadline := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	extended := deadline.Add(time.Microsecond)
	valid := callbackAdapterMessage{Type: "grant", Generation: boot, Attempt: attempt, Deadline: &deadline,
		Capability: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}
	if !callbackGrantMatches(valid, boot, attempt, deadline) {
		t.Fatal("rejected exact grant")
	}
	for _, entry := range []struct {
		name   string
		change func(*callbackAdapterMessage)
	}{
		{"boot", func(grant *callbackAdapterMessage) { grant.Generation = attempt }},
		{"attempt", func(grant *callbackAdapterMessage) { grant.Attempt = boot }},
		{"deadline", func(grant *callbackAdapterMessage) { grant.Deadline = &extended }},
		{"missing cutoff", func(grant *callbackAdapterMessage) { grant.Deadline = nil }},
		{"missing capability", func(grant *callbackAdapterMessage) { grant.Capability = "" }},
		{"unexpected SDP", func(grant *callbackAdapterMessage) { grant.Offer = "unexpected" }},
	} {
		t.Run(entry.name, func(t *testing.T) {
			grant := valid
			entry.change(&grant)
			if callbackGrantMatches(grant, boot, attempt, deadline) {
				t.Fatal("accepted changed grant")
			}
		})
	}
}
