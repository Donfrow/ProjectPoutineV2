package main

import (
	"strings"
	"testing"
)

func TestInteractionLogNarrative(t *testing.T) {
	for _, tc := range []struct{ kind, level string }{
		{"task.received", "info"},
		{"interaction.enqueued", "info"},
		{"offer.declined", "warn"},
		{"interaction.voice_connect_failed", "error"},
		{"interaction.callback_platform_exhausted", "error"},
	} {
		line, ok := interactionNarrative[tc.kind]
		if !ok || line.Level != tc.level {
			t.Fatalf("unexpected treatment for %q", tc.kind)
		}
	}
	for code, line := range interactionNarrative {
		if len(line.Message) == 0 || len(line.Message) > 400 || strings.Contains(line.Message, code) {
			t.Errorf("invalid narrative for %q", code)
		}
	}
	if _, ok := interactionNarrative["unsupported customer text"]; ok {
		t.Fatal("unsupported customer text accepted as a platform event")
	}
}
