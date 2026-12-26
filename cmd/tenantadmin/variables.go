package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"projectpoutinev2/internal/wirejson"
)

// VKD-1/2. Only plain scalar declarations have defaults. The preview
// service validates actual inputs separately, including reference use.
type Variable struct {
	ID          string          `json:"ID"`
	Name        string          `json:"Name"`
	Description string          `json:"Description"`
	Kind        string          `json:"Kind"`
	Default     json.RawMessage `json:"Default,omitempty"`
}

type variableKind struct {
	Kind, Label string
	Scalar      bool
}

var variableKinds = []variableKind{
	{"string", "Text", true}, {"int", "Whole number", true}, {"bool", "True / false", true},
	{"ani", "Caller ID", false}, {"time_zone", "Time zone", false}, {"date_time", "Date and time", false},
	{"attributes", "Attributes", false},
	{"queue_ref", "Queue", false}, {"schedule_ref", "Schedule", false}, {"prompt_ref", "Prompt", false},
	{"workflow_ref", "Workflow", false}, {"agent_ref", "Agent", false}, {"authorization_profile_ref", "Authorization profile", false},
	{"file_ref", "File", false}, {"workflow_list", "Workflow list", false}, {"queue_list", "Queue list", false},
	{"prompt_list", "Prompt list", false}, {"disposition_list", "Disposition list", false},
}

const maxDeclarations = 128
const maxSafeInt = 9007199254740991 // Exact round trip through a browser number.
var errVariableUsage = errors.New("workflow dependency")
var variableName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func reservedName(name string) bool {
	k := strings.ToLower(name)
	if strings.HasPrefix(k, "system_") || strings.HasPrefix(k, "system.") || strings.HasPrefix(k, "schedule.") {
		return true
	}
	switch k {
	case "queue_ref", "callback_queue_ref", "voicemail_queue_ref", "schedule_ref", "callbacks_allowed_schedule_ref", "voicemail_allowed_schedule_ref", "prompt_ref", "workflow_ref":
		return true
	}
	return false
}

func scalarDefault(kind string, value json.RawMessage) bool {
	if len(value) == 0 {
		return true
	}
	if string(value) == "null" {
		return false
	}
	switch kind {
	case "string":
		var text string
		return json.Unmarshal(value, &text) == nil && len(text) <= 4096 && !strings.ContainsAny(text, "\x00\uFFFD")
	case "bool":
		return string(value) == "true" || string(value) == "false"
	case "int":
		var n int64
		return json.Unmarshal(value, &n) == nil && n >= -maxSafeInt && n <= maxSafeInt
	}
	return false
}

func newVariableID() string {
	var id [16]byte
	rand.Read(id[:])
	id[6] = id[6]&0x0f | 0x40
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func (cfg *Config) changeVariable(raw json.RawMessage, uses map[string][]VariableUse) error {
	var in struct {
		Action   string    `json:"Action"`
		ID       string    `json:"ID"`
		Variable *Variable `json:"Variable"`
	}
	invalid := errors.New("Supply a single variable and a supported action.")
	if !utf8.Valid(raw) || !wirejson.Decode(raw, &in) {
		return invalid
	}
	index := func(id string) int {
		return slices.IndexFunc(cfg.Variables, func(v Variable) bool { return v.ID == id && id != "" })
	}
	blocked := func(u VariableUse) error {
		return fmt.Errorf("%w in %s at step %s. Update that workflow before saving.", errVariableUsage, u.Name, u.Step)
	}
	if in.Action == "delete" {
		i := index(in.ID)
		if i < 0 || in.Variable != nil || reservedName(cfg.Variables[i].Name) {
			return invalid
		}
		if refs := uses[cfg.Variables[i].Name]; len(refs) > 0 {
			return blocked(refs[0])
		}
		cfg.Variables = slices.Delete(cfg.Variables, i, i+1)
		return nil
	}
	if in.ID != "" || in.Variable == nil {
		return invalid
	}
	next := *in.Variable
	next.Name = strings.TrimSpace(next.Name)
	next.Description = strings.TrimSpace(next.Description)
	if !variableName.MatchString(next.Name) || reservedName(next.Name) {
		return errors.New("Use an ordinary variable name of 1 to 64 characters. Platform names are reserved.")
	}
	if len(next.Description) > 512 || strings.IndexFunc(next.Description, unicode.IsControl) >= 0 || strings.ContainsRune(next.Description, utf8.RuneError) {
		return errors.New("Use a single line of up to 512 bytes for the description.")
	}
	if !slices.ContainsFunc(variableKinds, func(k variableKind) bool { return next.Kind == k.Kind }) || !scalarDefault(next.Kind, next.Default) {
		return errors.New("Choose a supported type. Only text, whole numbers and true/false may have matching default values.")
	}
	for _, v := range cfg.Variables {
		if v.ID != next.ID && strings.EqualFold(v.Name, next.Name) {
			return errors.New("Choose a unique variable name.")
		}
	}
	i := index(next.ID)
	switch in.Action {
	case "create":
		if next.ID != "" {
			return invalid
		}
		if len(cfg.Variables) >= maxDeclarations {
			return errors.New("Remove an unused variable before adding another. The limit is 128.")
		}
		next.ID = newVariableID()
	case "update":
		if i < 0 {
			return invalid
		}
		old := cfg.Variables[i]
		if reservedName(old.Name) {
			return invalid
		}
		if old.Name != next.Name && len(uses[old.Name]) > 0 {
			return blocked(uses[old.Name][0])
		}
		scalar := func(kind string) bool {
			return slices.ContainsFunc(variableKinds, func(k variableKind) bool { return k.Kind == kind && k.Scalar })
		}
		if next.Kind != old.Kind && (!scalar(old.Kind) || !scalar(next.Kind)) {
			return errors.New("Only plain variables can change between text, whole number and true/false.")
		}
	default:
		return invalid
	}
	if i < 0 || cfg.Variables[i].Kind != next.Kind || cfg.Variables[i].Name != next.Name {
		for _, use := range uses[next.Name] {
			if !compatibleVariable(next.Kind, use) {
				return blocked(use)
			}
		}
	}
	if i < 0 {
		cfg.Variables = append(cfg.Variables, next)
	} else {
		cfg.Variables[i] = next
	}
	return nil
}

// A missing or unavailable workflow owner blocks declaration edits but
// must not abort an unrelated settings read or save during an upgrade.
func (out *snapshot) loadVariableUses(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "SAVEPOINT variable_usage"); err != nil {
		return err
	}
	uses, err := variableUses(ctx, tx, out.Config.declarations())
	if err != nil {
		out.VariableUsesUnavailable = true
		if _, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT variable_usage"); err != nil {
			return err
		}
	} else {
		out.VariableUses = uses
	}
	_, err = tx.ExecContext(ctx, "RELEASE SAVEPOINT variable_usage")
	return err
}
