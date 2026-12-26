package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"

	"projectpoutinev2/internal/identity"
)

// DPL-4. Only a commissioned server adapter may resolve the current
// session's station lease, permitted country and tenant switch route. Submit
// must fence those values atomically against changes. The loopback switch
// has no such directory or manual route, so the installed adapter stays nil.
type manualStation interface {
	Resolve(ctx context.Context, session [32]byte, caller identity.DialDecision, digits, country string) (identity.ManualBinding, error)
	Submit(ctx context.Context, binding identity.ManualBinding, operation, destination string) (setupLeg string, err error)
}

func (app *application) dialRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/dial/check", app.authorized("admin", app.dialRequest("admin")))
	for _, action := range []string{"check", "manual", "transfer"} {
		mux.HandleFunc("POST /api/agent/dial/"+action, app.authorized("agent", app.dialRequest(action)))
	}
}

func dialError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, identity.ErrInvalid):
		write(w, 400, map[string]string{"error": "Check the entered digits, country selection and request ID."})
	case errors.Is(err, identity.ErrDialDenied):
		write(w, 403, map[string]string{"error": "Dialing is unavailable for this account or destination. Check with your administrator."})
	case errors.Is(err, identity.ErrDialPending), errors.Is(err, identity.ErrDialConflict):
		write(w, 409, map[string]string{"error": err.Error()})
	default:
		write(w, 503, map[string]string{"error": "Could not verify current dialing access. Contact your administrator."})
	}
}

func (app *application) dialRequest(action string) signedHandler {
	return func(w http.ResponseWriter, r *http.Request, _ identity.Session) {
		if len(r.CookiesNamed(sessionCookie)) != 1 || len(r.Header.Values("Origin")) != 1 || len(r.Header.Values("Content-Type")) != 1 || r.URL.RawQuery != "" {
			writeError(w, errAccess)
			return
		}
		var digits, subject, operation, country, holder, generation string
		switch action {
		case "admin":
			var in struct {
				UserID string `json:"userId"`
				Digits string `json:"digits"`
			}
			if !decodeBounded(w, r, &in, 1024) {
				return
			}
			if !uuidPattern.MatchString(in.UserID) {
				dialError(w, identity.ErrInvalid)
				return
			}
			digits, subject = in.Digits, in.UserID
		case "check":
			var in struct {
				Digits string `json:"digits"`
			}
			if !decodeBounded(w, r, &in, 1024) {
				return
			}
			digits = in.Digits
		case "manual", "transfer":
			var in struct {
				Operation  string `json:"operationId"`
				Digits     string `json:"digits"`
				Country    string `json:"countryCode"`
				Holder     string `json:"holder"`
				Generation string `json:"generation"`
			}
			if !decodeBounded(w, r, &in, 1024) {
				return
			}
			if !uuidPattern.MatchString(in.Operation) || !identity.ValidCountryChoice(in.Digits, in.Country) || action == "transfer" && in.Country != "" {
				dialError(w, identity.ErrInvalid)
				return
			}
			digits, operation, country = in.Digits, in.Operation, in.Country
			holder, generation = in.Holder, in.Generation
		default:
			writeError(w, errAccess)
			return
		}

		token := tokenFrom(r)
		d, err := app.identity.CheckDial(r.Context(), token, subject, digits)
		if err != nil {
			dialError(w, err)
			return
		}
		if action == "admin" || action == "check" {
			write(w, 200, map[string]bool{"allowed": d.Allowed})
			return
		}
		if !d.Allowed {
			dialError(w, identity.ErrDialDenied)
			return
		}

		// A blind transfer requires the verified, unmanaged pair of current
		// legs. Queue transfers continue to use the Task Router. Never accept
		// client-supplied leg IDs or treat a transfer as an originate.
		if action == "transfer" {
			write(w, 503, map[string]string{"error": "No verified phone connection is available for transfer. Use the interaction controls for queued calls."})
			return
		}
		if app.manualPhone == nil {
			write(w, 503, map[string]string{"error": "Manual calling requires a verified phone station and switch route."})
			return
		}
		binding, err := app.manualPhone.Resolve(r.Context(), sha256.Sum256([]byte(token)), d, digits, country)
		if err != nil || binding.Decision != d || binding.CountryCode != country || !binding.Current() || generation != binding.Lease {
			dialError(w, identity.ErrDialDenied)
			return
		}
		leg, err := app.identity.SubmitManual(r.Context(), token, operation, digits, holder, binding, func(ctx context.Context) (string, error) {
			// This is the only place a manual destination is constructed. It runs
			// after the final, fenced check on exactly what the agent typed.
			destination := digits
			if country != "" {
				destination = "+" + country + digits
			}
			return app.manualPhone.Submit(ctx, binding, operation, destination)
		})
		if err != nil {
			dialError(w, err)
			return
		}
		write(w, 202, map[string]string{"state": "submitted", "setupLeg": leg})
	}
}
