package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"projectpoutinev2/internal/wirejson"
)

// Appendix A.2. The editor, tenant writes and precedence checks share
// these definitions. Saved choices alone do not start media or workers.
type settingDefinition struct {
	Key, Group, Label, Description, Kind string
	Fallback                             json.RawMessage
	Min, Max                             int
	Choices                              []string
	TenantOnly, Queue, LowerOnly         bool
}

func setting(key, group, label, description, kind, fallback string) settingDefinition {
	return settingDefinition{Key: key, Group: group, Label: label, Description: description, Kind: kind, Fallback: json.RawMessage(fallback)}
}
func (d settingDefinition) bounds(min, max int) settingDefinition    { d.Min, d.Max = min, max; return d }
func (d settingDefinition) tenantOnly() settingDefinition            { d.TenantOnly = true; return d }
func (d settingDefinition) queueLayer() settingDefinition            { d.Queue = true; return d }
func (d settingDefinition) lowerOnly() settingDefinition             { d.LowerOnly = true; return d }
func (d settingDefinition) choices(keys ...string) settingDefinition { d.Choices = keys; return d }

var settingCatalog = []settingDefinition{
	setting("qcb_agent_custom_time_enabled", "Queue callback", "Agents may choose the Call Later time", "Requires the matching permission as well.", "bool", "true"),
	setting("qcb_alert_position", "Queue callback", "Callback alert position", "1 is next in line. A workflow can only lower this threshold.", "int", "3").bounds(1, 10000).lowerOnly(),
	setting("qcb_deferral_minutes", "Queue callback", "Call Later time (minutes)", "Delay before another callback attempt.", "int", "30").bounds(1, 10080),
	setting("qcb_ewt_alert_minutes", "Queue callback", "Callback alert wait (minutes)", "Estimated wait threshold. A workflow can only lower it.", "int", "15").bounds(1, 1440).lowerOnly(),
	setting("qcb_max_attempts", "Queue callback", "Maximum callback attempts", "Limit for trying a waiting caller again.", "int", "3").bounds(1, 10),
	setting("disposition_timer", "Disposition", "Disposition timer (seconds)", "Use 0 for no wrap-up timer.", "int", "0").bounds(0, 86400).queueLayer(),
	setting("call_recording_enabled", "Call recording", "Record calls", "Recording policy for connected queue calls.", "bool", "false").queueLayer(),
	setting("secure_pause_enabled", "Call recording", "Agents may use Secure Pause", "Requires recording and the matching agent permission.", "bool", "true").queueLayer(),
	setting("secure_pause_seconds", "Call recording", "Secure Pause time (seconds)", "Time before recording resumes automatically.", "int", "60").bounds(5, 1800).queueLayer(),
	setting("time_zone", "Time", "Time zone", "Business time for setup history and new business hours. Existing schedules keep their saved zone.", "time_zone", `"UTC"`),
	setting("allow_multi_workspace_sign_in", "Sign-in", "Allow signing into several workspaces at once", "Sign into additional authorized workspaces from one session.", "bool", "true").tenantOnly(),
	setting("max_idle_minutes", "Sign-in", "Maximum idle time (minutes)", "Use 0 for no idle timeout.", "int", "0").bounds(0, 1440).tenantOnly(),
	setting("allow_call_waiting", "Voice", "Agents can take a queue call while on a call", "Offer a second voice interaction as a waiting call.", "bool", "false").tenantOnly(),
	setting("chat_display_name_format", "Chat", "Chat display name format", "How an agent name appears to a customer.", "choice", `"first_last_initial"`).choices("first_last", "first_last_initial", "first_initial_last").tenantOnly(),
}

func settingByKey(key string) (settingDefinition, bool) {
	for _, d := range settingCatalog {
		if d.Key == key {
			return d, true
		}
	}
	return settingDefinition{}, false
}

func (d settingDefinition) valid(raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return false
	}
	switch d.Kind {
	case "int":
		var n int
		return json.Unmarshal(raw, &n) == nil && n >= d.Min && n <= d.Max
	case "bool":
		return string(raw) == "true" || string(raw) == "false"
	case "time_zone", "choice":
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return false
		}
		if d.Kind == "choice" {
			return slices.Contains(d.Choices, text)
		}
		if text == "UTC" {
			return true
		}
		if len(text) > 80 || !strings.Contains(text, "/") || strings.HasPrefix(text, "right/") || strings.HasPrefix(text, "posix/") {
			return false
		}
		_, err := time.LoadLocation(text)
		return err == nil
	}
	return false
}

func (cfg *Config) changeDefault(raw json.RawMessage) error {
	var in struct {
		Key   string          `json:"Key"`
		Value json.RawMessage `json:"Value"`
		Reset bool            `json:"Reset"`
	}
	invalid := errors.New("Choose a listed setting and supply a valid value or reset it.")
	if !wirejson.Decode(raw, &in) {
		return invalid
	}
	d, ok := settingByKey(in.Key)
	if !ok {
		return invalid
	}
	if in.Reset {
		if in.Value != nil || cfg.Defaults[d.Key] == nil {
			return invalid
		}
		delete(cfg.Defaults, d.Key)
		return nil
	}
	if !d.valid(in.Value) {
		return invalid
	}
	if cfg.Defaults == nil {
		cfg.Defaults = make(map[string]json.RawMessage)
	}
	cfg.Defaults[d.Key] = in.Value
	return nil
}

type effectiveSetting struct {
	Source string
	Value  json.RawMessage
}

func (cfg Config) effective(d settingDefinition) effectiveSetting {
	if v := cfg.Defaults[d.Key]; d.valid(v) {
		return effectiveSetting{"Tenant", v}
	}
	return effectiveSetting{"Built-in", d.Fallback}
}

func (cfg Config) businessZone() string {
	d, _ := settingByKey("time_zone")
	var zone string
	if json.Unmarshal(cfg.effective(d).Value, &zone) != nil {
		return "UTC"
	}
	return zone
}

// Resolve from the least specific to the most specific layer. Validate
// every supplied value, including choices hidden by a higher priority.
func (cfg Config) previewSetting(raw json.RawMessage) (effectiveSetting, error) {
	var in struct {
		Key      string          `json:"Key"`
		Queue    json.RawMessage `json:"Queue"`
		Campaign json.RawMessage `json:"Campaign"`
		Workflow json.RawMessage `json:"Workflow"`
	}
	invalid := errors.New("Choose a supported setting and override layer.")
	if !wirejson.Decode(raw, &in) {
		return effectiveSetting{}, invalid
	}
	d, ok := settingByKey(in.Key)
	if !ok || (!d.Queue && in.Queue != nil) || (d.TenantOnly && (in.Campaign != nil || in.Workflow != nil)) {
		return effectiveSetting{}, invalid
	}
	result := cfg.effective(d)
	for _, next := range []effectiveSetting{{"Queue", in.Queue}, {"Campaign", in.Campaign}, {"Workflow", in.Workflow}} {
		if next.Value == nil {
			continue
		}
		if !d.valid(next.Value) {
			return effectiveSetting{}, fmt.Errorf("Check the %s value for %s.", strings.ToLower(next.Source), d.Label)
		}
		if next.Source == "Workflow" && d.LowerOnly {
			var old, newValue int
			if json.Unmarshal(result.Value, &old) != nil || json.Unmarshal(next.Value, &newValue) != nil || newValue > old {
				return effectiveSetting{}, errors.New("A workflow may lower the callback alert threshold but cannot raise it.")
			}
		}
		result = next
	}
	return result, nil
}
