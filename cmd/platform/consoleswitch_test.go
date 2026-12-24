package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestSwitchUnavailable(t *testing.T) {
	for _, post := range []bool{false, true} {
		w := httptest.NewRecorder()
		switchUnavailable(w, post)
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if post && (w.Code != 503 || body["error"] == nil) {
			t.Fatal(w.Code, body)
		}
		if !post && (w.Code != 200 || body["available"] != false || body["status"] != "offline") {
			t.Fatal(w.Code, body)
		}
	}
}
