package workflow

import (
	"encoding/json"
	"strings"

	"projectpoutinev2/internal/workflow/expr"
)

// EXP-4. Synthetic run fingerprints contain only bounded scalars. Collections
// can be built inside a formula or decoded from a text sample using json().
// Reference samples are opaque text and never grant access to an object.
func FormulaSamples(kinds map[string]string, raw map[string]json.RawMessage) (map[string]any, bool) {
	if len(raw) > maxVariables {
		return nil, false
	}
	samples := make(map[string]any, len(raw))
	for name, input := range raw {
		v, ok := primitive(input)
		if !ok || !formulaName(name) {
			return nil, false
		}
		kind := kinds[name]
		switch value := v.(type) {
		case int64:
			if kind != "" && kind != "int" {
				return nil, false
			}
		case bool:
			if kind != "" && kind != "bool" {
				return nil, false
			}
		case string:
			if strings.ContainsAny(value, "\x00\ufffd") {
				return nil, false
			}
			switch kind {
			case "", "string", "ani", "queue_ref", "schedule_ref", "prompt_ref", "workflow_ref", "agent_ref", "authorization_profile_ref", "file_ref":
			case "date_time":
				if !expr.ValidInstant(value) {
					return nil, false
				}
			case "time_zone":
				if !expr.ValidZone(value) {
					return nil, false
				}
			default:
				return nil, false
			}
		default:
			return nil, false
		}
		samples[name] = v
	}
	return samples, true
}
