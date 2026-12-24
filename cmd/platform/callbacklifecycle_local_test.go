package main

import (
	"database/sql"
	"testing"
)

func TestCallbackLifecycleCountIntegrity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values []int64
		want   bool
	}{
		{"pilot", []int64{0, 0, 0, 0, 0, 1, 0}, true},
		{"current only", []int64{510, 2, 0, 0, 0, 0, 0, 0}, true},
		{"one callback across four events", []int64{508, 0, 1, 1, 1, 0, 1, 1}, true},
		{"pickup before window", []int64{0, 0, 0, 0, 0, 0, 1, 1}, true},
		{"overflow", []int64{509, 0, 1, 1, 1, 0, 1, 1}, false},
		{"negative", []int64{0, 0, 0, 0, 0, 0, 0, -1}, false},
		{"orphan source", []int64{1, 0, 0, 0, 0, 0, 0, 1}, false},
		{"missing source", []int64{0, 0, 1, 0, 0, 0, 0, 0}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fields []sql.NullInt64
			for _, value := range tc.values {
				fields = append(fields, sql.NullInt64{Int64: value, Valid: true})
			}
			if validCallbackCounts(fields) != tc.want {
				t.Fatalf("expected validity %v", tc.want)
			}
			fields[len(fields)-1].Valid = false
			if validCallbackCounts(fields) {
				t.Fatal("null count accepted")
			}
		})
	}
}
