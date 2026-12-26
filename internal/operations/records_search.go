package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"projectpoutinev2/internal/wirejson"
)

// REP-2. A tree of all/any groups, always subordinate to the signed
// tenant, civil-date window, optional cohort filters and cursor position.
type recordCriterion struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

var (
	recordInstant  = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,6})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)
	recordDuration = regexp.MustCompile(`^[0-9]{1,10}(\.[0-9]{1,6})?$`)
	recordLogin    = regexp.MustCompile(`^[a-z][a-z0-9._-]{2,63}$`)
)

func validRecordText(value string) bool {
	return len(value) <= 120 && strings.TrimSpace(value) != "" && utf8.ValidString(value) &&
		!strings.ContainsRune(value, utf8.RuneError) && strings.IndexFunc(value, unicode.IsControl) < 0
}

func (f RecordFilter) searchSQL() (string, []any, error) {
	if f.Where == "" {
		return "", nil, nil
	}
	if len(f.Where) > 4096 || !utf8.ValidString(f.Where) {
		return "", nil, ErrInput
	}
	zone, err := time.LoadLocation(f.Zone)
	if err != nil {
		return "", nil, ErrInput
	}
	search := recordSearch{zone: zone, view: f.View}
	raw := []byte(f.Where)
	if !strings.HasPrefix(strings.TrimSpace(f.Where), "[") {
		// Scan the entire tree for duplicate keys before decoding individual
		// nodes. A map retains the distinction between absent and null keys.
		var root recordNode
		if !wirejson.Decode(raw, &root) {
			return "", nil, ErrInput
		}
		sql := search.compile(root, 1)
		if sql == "" {
			return "", nil, ErrInput
		}
		return " WHERE " + sql, search.args, nil
	}

	// Legacy arrays are strictly OR-of-AND. Never reinterpret a malformed
	// array as a tree or drop a clause that might narrow the result.
	var groups [][]recordCriterion
	if !wirejson.Decode(raw, &groups) || len(groups) < 1 || len(groups) > 4 {
		return "", nil, ErrInput
	}
	var alternatives []string
	for _, group := range groups {
		if len(group) == 0 {
			return "", nil, ErrInput
		}
		var clauses []string
		for _, item := range group {
			test := search.leaf(item)
			if test == "" {
				return "", nil, ErrInput
			}
			clauses = append(clauses, test)
		}
		alternatives = append(alternatives, "("+strings.Join(clauses, " AND ")+")")
	}
	return " WHERE (" + strings.Join(alternatives, " OR ") + ")", search.args, nil
}

type recordNode map[string]json.RawMessage

type recordSearch struct {
	zone   *time.Location
	view   string
	groups int
	args   []any
}

func (s *recordSearch) leaf(item recordCriterion) string {
	if len(s.args) >= 12 {
		return ""
	}
	// The existing seek query already binds $1 through $11.
	test, arg, ok := item.condition(s.zone, "$"+strconv.Itoa(12+len(s.args)), s.view)
	if !ok {
		return ""
	}
	s.args = append(s.args, arg)
	return test
}

func (s *recordSearch) compile(node recordNode, depth int) string {
	if depth > 1 && len(node) == 3 {
		var item recordCriterion
		if json.Unmarshal(node["field"], &item.Field) != nil ||
			json.Unmarshal(node["op"], &item.Op) != nil ||
			json.Unmarshal(node["value"], &item.Value) != nil {
			return ""
		}
		return s.leaf(item)
	}
	if len(node) != 1 || depth > 4 || s.groups >= 8 {
		return ""
	}
	s.groups++
	raw, join := node["all"], " AND "
	if raw == nil {
		raw, join = node["any"], " OR "
	}
	var children []recordNode
	if json.Unmarshal(raw, &children) != nil || len(children) == 0 {
		return ""
	}
	var clauses []string
	for _, child := range children {
		clause := s.compile(child, depth+1)
		if clause == "" {
			return ""
		}
		clauses = append(clauses, clause)
	}
	return "(" + strings.Join(clauses, join) + ")"
}

func (c recordCriterion) condition(zone *time.Location, bind, view string) (string, any, bool) {
	// SQL expressions come solely from this allowlist. Values, including
	// names and historical aliases, are bound separately as typed arguments.
	op := map[string]string{"=": "=", "!=": "<>", ">": ">", ">=": ">=", "<": "<", "<=": "<="}[c.Op]
	if op == "" || !validRecordText(c.Value) {
		return "", nil, false
	}
	var column string
	var arg any = c.Value
	switch c.Field {
	case "date", "admittedAt", "pickedUpAt", "completedAt":
		stamp, err := time.Parse(time.RFC3339Nano, c.Value)
		if err != nil || stamp.Year() < 1 || !recordInstant.MatchString(c.Value) {
			return "", nil, false
		}
		// Z explicitly denotes an absolute instant. A local offset must
		// actually occur in the selected zone (including repeated hours).
		_, got := stamp.Zone()
		_, want := stamp.In(zone).Zone()
		if !strings.HasSuffix(c.Value, "Z") && got != want {
			return "", nil, false
		}
		column = map[string]string{"date": "p.occurred_at", "admittedAt": "p.admitted_at", "pickedUpAt": "pickup.occurred_at", "completedAt": "done.occurred_at"}[c.Field]
		arg = stamp.UTC()
	case "waitSeconds", "intakeSeconds":
		if !recordDuration.MatchString(c.Value) || c.Field == "intakeSeconds" && view != "receipts" {
			return "", nil, false
		}
		// Never treat a missing or reversed stage as a zero-second wait.
		column = "CASE WHEN pickup.occurred_at>=p.admitted_at THEN extract(epoch FROM pickup.occurred_at-p.admitted_at) END"
		if c.Field == "intakeSeconds" {
			column = "CASE WHEN p.admitted_at>=p.occurred_at THEN extract(epoch FROM p.admitted_at-p.occurred_at) END"
		}
		bind += "::text::numeric"
	default:
		if op != "=" && op != "<>" {
			return "", nil, false
		}
		switch c.Field {
		case "agentId", "queueId", "taskId":
			if !uuidPattern.MatchString(c.Value) {
				return "", nil, false
			}
			column = map[string]string{"agentId": "agent.agent_id", "queueId": "p.queue_id", "taskId": "p.interaction_id"}[c.Field]
			bind += "::uuid"
		case "login":
			if !recordLogin.MatchString(strings.ToLower(c.Value)) || op != "=" {
				return "", nil, false
			}
			column = "agent.agent_id"
			bind = "(SELECT id FROM v2_routing.report_people_v1(" + bind + ",NULL) WHERE exact_login)"
		case "channel":
			switch c.Value {
			case "chat", "sms", "email", "voice", "voicemail", "whatsapp", "customapi", "synthetic":
			default:
				return "", nil, false
			}
			column = "entry.channel"
		case "outcome":
			if recordOutcomes[c.Value] == "" || op != "=" {
				return "", nil, false
			}
			return "EXISTS (SELECT FROM v2_history.events x WHERE x.tenant_id=$1 AND x.interaction_id=p.interaction_id AND x.kind=" + bind + ")", recordOutcomes[c.Value], true
		case "disposition":
			column = "lower(result.disposition_label)"
			bind = "lower(" + bind + "::text)"
		default:
			return "", nil, false
		}
	}
	return column + " " + op + " " + bind, arg, true
}

type ReportPerson struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Login  string `json:"login"`
	Former bool   `json:"former"`
}

type ReportPeople struct {
	Rows      []ReportPerson `json:"rows"`
	Truncated bool           `json:"truncated"`
}

// REP-2. A former login must match exactly. Never return an alias list,
// email address, password field or any non-agent identity.
func (s *Store) ReportPeople(ctx context.Context, tenant, term string) (ReportPeople, error) {
	term = strings.TrimSpace(term)
	if !validRecordText(term) {
		return ReportPeople{}, ErrInput
	}
	return tenantTx(ctx, s.reportingDB, tenant, true, func(tx *sql.Tx) (ReportPeople, error) {
		page := ReportPeople{Rows: []ReportPerson{}}
		rows, err := tx.QueryContext(ctx, `SELECT id,label,login,exact_login AND login<>lower($1)
   FROM v2_routing.report_people_v1($1,NULL) ORDER BY exact_login DESC,lower(label),id`, term)
		if err != nil {
			return ReportPeople{}, err
		}
		defer rows.Close()
		for rows.Next() {
			if len(page.Rows) == 20 {
				page.Truncated = true
				break
			}
			var p ReportPerson
			if err := rows.Scan(&p.ID, &p.Name, &p.Login, &p.Former); err != nil {
				return ReportPeople{}, err
			}
			page.Rows = append(page.Rows, p)
		}
		return page, rows.Err()
	})
}
