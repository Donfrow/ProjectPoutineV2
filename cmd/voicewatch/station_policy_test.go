package main

import (
	"bytes"
	"encoding/xml"
	"io"
	"os"
	"slices"
	"testing"
)

// VOX-4 / PHN-5. A user dialing rule never becomes a SIP context. Pin the
// permitted synthetic destinations and inspect the actual shipped XML. This
// verifies the source configuration only, not a running switch or its modules.
func TestStationContextHasNoDialOrTransferRoute(t *testing.T) {
	manifest, err := os.ReadFile("../../deploy/voice/voice.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, document, ok := bytes.Cut(manifest, []byte("freeswitch.xml: |"))
	if !ok {
		t.Fatal("missing switch configuration")
	}
	document, _, ok = bytes.Cut(document, []byte("</document>"))
	if !ok {
		t.Fatal("incomplete switch configuration")
	}
	xmlDoc := xml.NewDecoder(bytes.NewReader(append(document, []byte("</document>")...)))
	attr := func(el xml.StartElement, name string) string {
		for _, a := range el.Attr {
			if a.Name.Local == name {
				return a.Value
			}
		}
		return ""
	}
	profile := false
	var context string
	var destinations, profiles, contexts []string
	want := map[string]string{"sip-ip": "127.0.0.1", "rtp-ip": "127.0.0.1", "context": "voice-switch", "apply-inbound-acl": "loopback.auto", "disable-register": "true", "disable-transfer": "true", "dialplan": "XML"}
	seen := map[string]bool{}
	for {
		token, err := xmlDoc.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch el := token.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "profile":
				profiles = append(profiles, attr(el, "name"))
				profile = true
			case "param":
				if !profile {
					continue
				}
				key := attr(el, "name")
				if value, check := want[key]; check && (attr(el, "value") != value || seen[key]) {
					t.Fatalf("unexpected SIP setting %q", key)
				}
				seen[key] = true
			case "gateway", "X-PRE-PROCESS", "anti-action":
				t.Fatalf("unexpected switch entry %s", el.Name.Local)
			case "context":
				context = attr(el, "name")
				contexts = append(contexts, context)
			case "condition":
				if context == "voice-switch" {
					if attr(el, "field") != "destination_number" {
						t.Fatal("unexpected station condition")
					}
					destinations = append(destinations, attr(el, "expression"))
				}
			case "action":
				action := attr(el, "application")
				if context == "voice-switch" && !slices.Contains([]string{"answer", "echo", "set", "verbose_events", "sched_hangup", "park"}, action) {
					t.Fatalf("unexpected station action %q", action)
				}
				if action == "set" && context == "voice-switch" && !slices.Contains([]string{
					"poutine_voice_observer=v2-park", "poutine_voice_observer=v2-admission", "poutine_voice_observer=v2-station",
					"sip_copy_custom_headers=false", "playback_terminators=none", "hangup_after_bridge=true", "max_session_transfers=2",
					"park_timeout=20", "park_timeout=20:ALLOTTED_TIMEOUT", "park_timeout=8:ALLOTTED_TIMEOUT",
				}, attr(el, "data")) {
					t.Fatal("unexpected channel variable")
				}
			}
		case xml.EndElement:
			if el.Name.Local == "profile" {
				profile = false
			}
			if el.Name.Local == "context" {
				context = ""
			}
		}
	}
	for key := range want {
		if !seen[key] {
			t.Fatalf("missing SIP restriction %q", key)
		}
	}
	if !slices.Equal(profiles, []string{"voice-switch"}) || !slices.Equal(contexts, []string{"voice-switch", "voice-transfer", "poutine-survey"}) ||
		!slices.Equal(destinations, []string{"^7001$", "^7002$", "^7003$", "^7004$"}) {
		t.Fatal("unexpected profile, context or direct SIP destination")
	}
}
