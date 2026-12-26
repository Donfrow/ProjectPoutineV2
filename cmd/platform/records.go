package main

import (
	"context"
	"net/http"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
)

// REP-2. Reject partial parses, duplicate assertions and unrecognized keys.
// Only the authenticated reporting session can supply a tenant.
func recordFilter(raw string) (operations.RecordFilter, error) {
	q, err := workParameters(raw, "view", "from", "to", "zone", "queueId", "taskId", "admission", "outcome", "cursor")
	if err != nil {
		return operations.RecordFilter{}, err
	}
	return operations.RecordFilter{
		View: q.Get("view"), From: q.Get("from"), To: q.Get("to"), Zone: q.Get("zone"), QueueID: q.Get("queueId"),
		TaskID: q.Get("taskId"), Admission: q.Get("admission"), Outcome: q.Get("outcome"), Cursor: q.Get("cursor"),
	}, nil
}

func (app *application) recordsRoutes(bind coreBinder) {
	bind("reporting", "GET /api/reporting/records", "reporting", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		f, err := recordFilter(r.URL.RawQuery)
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), coreBudget("reporting"))
		defer cancel()
		page, err := app.operations.Records(ctx, s.TenantID, f)
		app.workspaceResult(ctx, w, r, s, page, err)
	})
}
