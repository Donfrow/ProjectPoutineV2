package main

import (
	"errors"
	"net/http"

	"projectpoutinev2/internal/identity"
)

func (app *application) phoneLease(w http.ResponseWriter, r *http.Request, account identity.Session) {
	if len(r.CookiesNamed(sessionCookie)) != 1 || len(r.Header.Values("Origin")) != 1 || len(r.Header.Values("Content-Type")) != 1 || r.URL.RawQuery != "" || r.URL.ForceQuery {
		writeError(w, errAccess)
		return
	}
	var in identity.PhoneRequest
	if !decodeBounded(w, r, &in, 1024) {
		return
	}
	// Another tab can sign in under a different account on this origin.
	if in.TenantID != account.TenantID || in.UserID != account.UserID {
		write(w, 401, map[string]string{"error": "The signed-in account changed. Sign in again to use phone controls."})
		return
	}
	out, err := app.identity.PhoneLease(r.Context(), tokenFrom(r), in)
	switch {
	case err == nil:
		write(w, 200, out)
	case errors.Is(err, identity.ErrSession):
		write(w, 401, map[string]string{"error": "Sign in again to use phone controls."})
	case errors.Is(err, identity.ErrInvalid):
		write(w, 400, map[string]string{"error": "Refresh the phone status and try again."})
	case errors.Is(err, identity.ErrDialDenied):
		write(w, 403, map[string]string{"error": "Ask your administrator to verify your station and Voice access."})
	case errors.Is(err, identity.ErrPhoneConflict):
		write(w, 409, map[string]string{"error": "Phone control changed or work is still active. Refresh the phone status."})
	default:
		write(w, 503, map[string]string{"error": "Could not verify phone control. Refresh the phone status."})
	}
}
