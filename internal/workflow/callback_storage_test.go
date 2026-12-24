package workflow

import (
	"encoding/json"
	"testing"
)

func TestCallbackVariableStorageBoundary(t *testing.T) {
	raw, err := EncodeCallbackVariables(map[string]json.RawMessage{
		"pin":  json.RawMessage(`{"kind":"digits","secure":true,"value":"123","ciphertext":"never","metadata":{"key":"never"}}`),
		"step": json.RawMessage(`9223372036854775807`),
		"ok":   json.RawMessage(`true`),
	})
	if err != nil || string(raw) != `{"ok":true,"pin":{"kind":"digits","secure":true},"step":9223372036854775807}` {
		t.Fatal("storage must preserve whole numbers and only persist secure markers")
	}
	for _, bad := range []string{`null`, `[1]`, `{"kind":"pin","secure":false}`, `{"kind":"bad kind","secure":true}`, `{"secure":true}`, `1.3`} {
		if raw, err := EncodeCallbackVariables(map[string]json.RawMessage{"pin": json.RawMessage(bad)}); err == nil || raw != nil {
			t.Fatal("invalid variable reached storage")
		}
	}
	for _, name := range []string{"system.qcb_position", "system_override_max", "schedule.test"} {
		if _, err := EncodeCallbackVariables(map[string]json.RawMessage{name: json.RawMessage("1")}); err == nil {
			t.Fatal("reserved facts reached storage")
		}
	}
}
