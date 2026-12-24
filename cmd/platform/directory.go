package main

import (
	"errors"
	"net/http"
	"projectpoutinev2/internal/directory"
	"projectpoutinev2/internal/identity"
)

func (app *application) directoryRoutes(mux *http.ServeMux) {
	for path, kind := range map[string]string{"rows": "table", "contacts": "directory"} {
		mux.HandleFunc("POST /api/directory/"+path, app.authorized("", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
			w.Header().Set("Cache-Control", "private, no-store")
			var q directory.Request
			if !decode(w, r, &q) {
				return
			}
			out, e := app.directory.Apply(r.Context(), s, kind, q)
			switch {
			case e == nil:
				write(w, 200, out)
			case errors.Is(e, directory.Invalid):
				write(w, 422, map[string]string{"error": "Check the directory fields."})
			case errors.Is(e, directory.Conflict):
				write(w, 409, map[string]string{"error": "Check duplicates and references."})
			case errors.Is(e, directory.Missing):
				write(w, 404, map[string]string{"error": "Unavailable or changed. Refresh the directory."})
			default:
				write(w, 503, map[string]string{"error": "Directory unavailable."})
			}
		}))
	}
}
