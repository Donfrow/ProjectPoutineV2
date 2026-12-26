package main

import (
	"context"
	"net/http"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
)

// REP-2, HRP-3. Reject malformed parameters including malformed optional
// filters. Dropping an invalid filter would silently broaden the result.
func analysisParameters(raw string) (operations.AnalysisQuery, error) {
	var q operations.AnalysisQuery
	params, err := workParameters(raw, "from", "to", "zone", "view", "interval", "queueId", "agent", "channel")
	if err != nil {
		return q, err
	}
	q = operations.AnalysisQuery{From: params.Get("from"), To: params.Get("to"), Zone: params.Get("zone"),
		Agent: params.Get("agent"), Channel: params.Get("channel"),
		View: params.Get("view"), Interval: params.Get("interval"), QueueID: params.Get("queueId")}
	if q.Interval == "" {
		q.Interval = "day"
	}
	return q, nil
}

func (app *application) analysisRoutes(bind coreBinder) {
	bind("reporting", "GET /api/reporting/analysis", "reporting", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		q, err := analysisParameters(r.URL.RawQuery)
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), coreBudget("reporting"))
		defer cancel()
		result, err := app.operations.Analyze(ctx, s.TenantID, q)
		app.workspaceResult(ctx, w, r, s, result, err)
	})
}
