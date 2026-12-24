package main

import (
	"net/http"
	"net/url"
	"time"

	"projectpoutinev2/internal/identity"
)

type cancelBookingInput struct {
	QueueID   string    `json:"queueId"`
	RequestID string    `json:"requestId"`
	BookedFor time.Time `json:"bookedFor"`
}

func (app *application) callbackBookingRoutes(mux *http.ServeMux) {
	const base = "/api/admin/callback-bookings"
	mux.HandleFunc("GET "+base, app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		w.Header().Set("Cache-Control", "private, no-store")
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q["queueId"]) != 1 || !ids(q.Get("queueId")) || len(q) > 1 && (len(q) != 2 || len(q["after"]) != 1 || !ids(q.Get("after"))) {
			writeError(w, errInput)
			return
		}
		result, err := app.router.CallbackBookings(r.Context(), s.TenantID, q.Get("queueId"), q.Get("after"))
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusOK, result)
	}))
	mux.HandleFunc("POST "+base+"/cancel", mutation(app, "admin", http.StatusOK, func(r *http.Request, s identity.Session, in cancelBookingInput) (any, error) {
		if r.URL.RawQuery != "" || !ids(in.QueueID, in.RequestID) || in.BookedFor.IsZero() {
			return nil, errInput
		}
		ok, err := app.router.CancelBookingAt(r.Context(), s.TenantID, in.QueueID, in.RequestID, in.BookedFor)
		return map[string]bool{"cancelled": ok}, err
	}))
}
