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
	q, err := workParameters(raw, "view", "from", "to", "zone", "queueId", "taskId", "admission", "outcome", "cursor", "where", "search")
	if err != nil {
		return operations.RecordFilter{}, err
	}
	if q.Get("view") == "people" {
		if len(q) != 2 || q.Get("search") == "" {
			return operations.RecordFilter{}, operations.ErrInput
		}
		return operations.RecordFilter{View: "people", Search: q.Get("search")}, nil
	}
	if q.Has("search") {
		return operations.RecordFilter{}, operations.ErrInput
	}
	return operations.RecordFilter{
		View: q.Get("view"), From: q.Get("from"), To: q.Get("to"), Zone: q.Get("zone"), QueueID: q.Get("queueId"),
		TaskID: q.Get("taskId"), Admission: q.Get("admission"), Outcome: q.Get("outcome"), Cursor: q.Get("cursor"), Where: q.Get("where"),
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
		if f.View == "people" {
			page, err := app.operations.ReportPeople(ctx, s.TenantID, f.Search)
			app.workspaceResult(ctx, w, r, s, page, err)
			return
		}
		page, err := app.operations.Records(ctx, s.TenantID, f)
		app.workspaceResult(ctx, w, r, s, page, err)
	})
}
