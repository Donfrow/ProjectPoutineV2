package operations

import (
	"strings"
	"testing"
	"time"
)

func TestHRP3RecordCriteria(t *testing.T) {
	const date = "2026-11-01T01:30:00-04:00"
	const other = "2026-11-01T01:30:00-05:00"
	const shape = `[[{"field":"date","op":">=","value":"` + date + `"},{"field":"waitSeconds","op":"<","value":"12.5"}],[{"field":"date","op":"=","value":"` + other + `"},{"field":"disposition","op":"=","value":"O'Reilly"}]]`
	f := RecordFilter{View: "visits", Zone: "America/Toronto", Where: shape}
	query, args, err := f.searchSQL()
	if err != nil || len(args) != 4 || args[2].(time.Time).Sub(args[0].(time.Time)) != time.Hour || strings.Contains(query, "Reilly") || !strings.Contains(query, "$15") || !strings.Contains(query, " OR ") {
		t.Fatal(query, args, err)
	}
	for _, bad := range []string{
		"null", "[]", "[[]]", "[null]", "[[null]]", "[{}]", "[[{}]]",
		strings.Replace(shape, date, "2026-11-01T01:30:00", 1),
		strings.Replace(shape, date, "2026-03-08T02:30:00-05:00", 1),
		strings.Replace(shape, date, "2026-11-01T01:30:00-04:60", 1),
		strings.Replace(shape, "12.5", "-1", 1),
		strings.Replace(shape, "12.5", "NaN", 1),
		strings.Replace(shape, "date", "tenantId", 1),
		strings.Replace(shape, "date", "queueId", 1),
		strings.Replace(shape, "waitSeconds", "channel", 1),
		strings.Replace(shape, ">=", "=1 OR true", 1),
		strings.Replace(shape, `"op"`, `"op":"=","op"`, 1),
		strings.Replace(shape, `"field"`, `"filter"`, 1),
		"[" + strings.Repeat(shape[1:len(shape)-1]+",", 3) + shape[1:],
		"[[" + strings.Repeat(`{"field":"channel","op":"=","value":"chat"},`, 12) + `{"field":"channel","op":"=","value":"chat"}]]`,
	} {
		f.Where = bad
		if _, _, err := f.searchSQL(); err != ErrInput {
			t.Errorf("accepted bad criteria %q", bad)
		}
	}
	f.Where = shape
	f.From = "2026-11-01"
	f.To = "2026-11-02"
	f.Cursor = f.cursor("tenant", args[0].(time.Time), "11111111-1111-4111-8111-111111111111")
	if _, _, _, _, err := f.bounds("tenant"); err != nil {
		t.Fatal("criteria cursor was rejected")
	}
	f.Where = ""
	if _, _, _, _, err := f.bounds("tenant"); err != ErrInput {
		t.Fatal("accepted cursor after dropping criteria")
	}
}

func TestREP2NestedRecordCriteria(t *testing.T) {
	const date = `{"field":"date","op":">","value":"2026-11-01T01:15:00-05:00"}`
	const queue = `{"field":"queueId","op":"=","value":"11111111-1111-4111-8111-111111111111"}`
	const agent = `{"field":"agentId","op":"=","value":"22222222-2222-4222-8222-222222222222"}`
	const voice = `{"field":"channel","op":"=","value":"voice"}`
	const first = `{"any":[{"all":[` + date + "," + queue + "," + agent + `]},` + voice + `]}`
	const second = `{"all":[` + date + "," + queue + `,{"any":[` + agent + "," + voice + `]}]}`
	f := RecordFilter{View: "visits", Zone: "America/Toronto", From: "2026-11-01", To: "2026-11-02"}
	for criteria, want := range map[string]string{
		first:  " WHERE ((p.occurred_at > $12 AND p.queue_id = $13::uuid AND agent.agent_id = $14::uuid) OR entry.channel = $15)",
		second: " WHERE (p.occurred_at > $12 AND p.queue_id = $13::uuid AND (agent.agent_id = $14::uuid OR entry.channel = $15))",
	} {
		f.Where = criteria
		sql, args, err := f.searchSQL()
		if err != nil || sql != want || len(args) != 4 || args[3] != "voice" || args[0].(time.Time).Hour() != 6 {
			t.Fatal(sql, args, err)
		}
	}
	f.Where = first
	f.Cursor = f.cursor("tenant", time.Date(2026, 11, 1, 6, 20, 0, 0, time.UTC), "11111111-1111-4111-8111-111111111111")
	if _, _, _, _, err := f.bounds("tenant"); err != nil {
		t.Fatal(err)
	}
	f.Where = second
	if _, _, _, _, err := f.bounds("tenant"); err != ErrInput {
		t.Fatal("reused cursor with different parentheses")
	}

	all := func(child string) string { return `{"all":[` + child + `]}` }
	repeat := func(child string, count int) string { return all(strings.Repeat(child+",", count-1) + child) }
	deep := all(all(all(all(voice))))
	for _, valid := range []string{deep, repeat(all(voice), 7), repeat(voice, 12)} {
		f.Where = valid
		if _, _, err := f.searchSQL(); err != nil {
			t.Errorf("rejected valid boundary %s", valid)
		}
	}
	for _, invalid := range []string{
		voice, `{}`, `{"any":null}`, `{"all":[]}`, `{"ALL":[` + voice + `]}`,
		all(deep), repeat(all(voice), 8), repeat(voice, 13), all(voice + ",null"), all("[" + voice + "]"),
		all(voice + `,{"any":[]}`), all(voice + `,{"any":null}`),
		`{"all":[` + voice + `],"any":null}`, `{"all":[` + voice + `],"any":[` + voice + `]}`,
		`{"all":[` + voice + `],"all":[` + agent + `]}`, `{"all":[` + voice + `],"extra":false}`,
		strings.Replace(first, `"field"`, `"field":"login","field"`, 1),
		strings.Replace(first, `"field"`, `"any":null,"field"`, 1),
		strings.Replace(first, `"field"`, `"Field"`, 1),
		strings.Replace(first, `"voice"`, `null`, 1),
		strings.Replace(first, `"voice"`, `true`, 1),
		strings.Replace(first, `"date"`, `"tenantId"`, 1),
		strings.Replace(first, `">"`, `"> OR TRUE"`, 1),
		strings.Replace(first, `"channel"`, `"taskId"`, 1),
	} {
		f.Where = invalid
		if sql, args, err := f.searchSQL(); err != ErrInput || sql != "" || len(args) != 0 {
			t.Errorf("accepted invalid tree %s", invalid)
		}
	}
}

func TestHRP3RecordComparisons(t *testing.T) {
	for _, op := range []string{"=", "!=", ">", ">=", "<", "<="} {
		for _, sample := range []recordCriterion{
			{"date", op, "2026-12-25T06:12:00Z"},
			{"admittedAt", op, "2026-12-25T07:40:00Z"},
			{"pickedUpAt", op, "2026-12-25T07:49:00Z"},
			{"completedAt", op, "2026-12-25T07:59:00Z"},
			{"waitSeconds", op, "0"},
			{"intakeSeconds", op, "3.5"},
		} {
			sql, _, ok := sample.condition(time.UTC, "$12", "receipts")
			if !ok || !strings.Contains(sql, "$12") {
				t.Errorf("missing comparison %v", sample)
			}
			if sample.Field == "intakeSeconds" {
				if _, _, ok := sample.condition(time.UTC, "$12", "visits"); ok {
					t.Error("intake delay accepted outside receipt search")
				}
			}
		}
	}
}
