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
