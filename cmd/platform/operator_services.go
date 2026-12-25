package main

import (
	"encoding/json"
	"net/http"
)

// A named owner session is required even for inspections. Do not accept
// bootstrap tokens or tenant sessions for access grants or job retries.
func (app *application) operatorServiceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/console/tenants/{id}/services", func(w http.ResponseWriter, r *http.Request) {
		if len(r.CookiesNamed(systemCookie)) != 1 || r.Header.Get("Authorization") != "" || len(r.Header.Values("Origin")) != 1 {
			writeError(w, errAccess)
			return
		}
		var in struct {
			Action   string  `json:"action"`
			Target   *string `json:"target"`
			Expected *int64  `json:"expected"`
		}
		if !decodeBounded(w, r, &in, 512) {
			return
		}
		a, ok := app.requireSystemAccount(w, r, false)
		if !ok {
			return
		}
		if a.Role != "owner" {
			writeError(w, errAccess)
			return
		}
		t := r.PathValue("id")
		if !ids(t) || !validServiceCommand(in.Action, in.Target, in.Expected) {
			writeError(w, errInput)
			return
		}
		// One statement holds the system owner, tenant and target locks through
		// explicit audit insertion. A missing dependency rolls back the mutation.
		var payload []byte
		err := app.systemAccounts.db.QueryRowContext(r.Context(),
			"SELECT v2_identity.console_services($1,$2,$3,$4,$5,$6)", t, a.Username, a.revision, in.Action, in.Target, in.Expected).Scan(&payload)
		if err != nil {
			write(w, 503, map[string]string{"error": "Service status unavailable. Check the database migrations and refresh."})
			return
		}
		if len(payload) == 0 {
			write(w, 409, map[string]string{"error": "Check owner access, tenant status and the latest service state before retrying."})
			return
		}
		write(w, 200, json.RawMessage(payload))
	})
}

func validServiceCommand(action string, target *string, expected *int64) bool {
	switch action {
	case "inspect":
		return target == nil && expected == nil
	case "grant", "revoke":
		return target != nil && ids(*target) && expected == nil
	case "retry":
		return target != nil && ids(*target) && expected != nil && *expected > 0
	}
	return false
}
