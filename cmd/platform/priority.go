package main

import (
	"errors"
	"net/http"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

func (app *application) priorityRoutes(bind coreBinder) {
	bind("task-initiator", "GET /api/admin/priority/{id}", "admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		out, err := app.router.QueuePriority(r.Context(), s.TenantID, r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusOK, out)
	})
	bind("task-initiator", "POST /api/admin/priority/{id}", "admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var in routing.PriorityChange
		if !decode(w, r, &in) {
			return
		}
		out, err := app.router.ChangePriority(r.Context(), s.TenantID, r.PathValue("id"), in)
		switch {
		case errors.Is(err, routing.ErrInvalidPolicy):
			write(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		case errors.Is(err, routing.ErrPendingOffer):
			write(w, http.StatusConflict, map[string]string{"error": err.Error()})
		case err != nil:
			writeError(w, err)
		default:
			write(w, http.StatusOK, out)
		}
	})
}
