//go:build connectorlab && workbench

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgconn"
	"net/http"
	"os"
	"regexp"
	"sync"
	"time"

	"projectpoutinev2/internal/identity"
)

const benchEnabled = true

var benchWord = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

type benchAction func(*application, *http.Request, identity.Session, labTenant, []string) (any, error)

func benchRegister(mux *http.ServeMux, app *application, c labConfig) {
	var mu sync.Mutex
	actions := map[string]benchAction{"tools": benchTools, "quality": benchQuality, "callback": benchCallback, "digital": benchDigital, "whatsapp": benchWhatsApp}
	mux.HandleFunc("POST /api/bench", app.authorized("", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var in struct {
			Args []string `json:"args"`
		}
		if r.Header.Get("Origin") != app.origin {
			w.WriteHeader(403)
			return
		}
		if !decodeBounded(w, r, &in, 2048) {
			return
		}
		if len(in.Args) < 2 || len(in.Args) > 8 || actions[in.Args[0]] == nil {
			w.WriteHeader(400)
			return
		}
		for _, a := range in.Args {
			if !benchWord.MatchString(a) {
				w.WriteHeader(400)
				return
			}
		}
		if !mu.TryLock() {
			w.WriteHeader(409)
			return
		}
		defer mu.Unlock()
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		tenant := c.Tenants[0]
		if in.Args[0] == "digital" && in.Args[1] == "rollover" {
			tenant = c.Tenants[2]
		}
		if s.TenantID != tenant.ID {
			w.WriteHeader(403)
			return
		}
		out, err := actions[in.Args[0]](app, r.WithContext(ctx), s, tenant, in.Args[1:])
		if err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) {
				fmt.Fprintf(os.Stderr, "database %s %s\n", pg.Code, pg.ConstraintName)
			}
			w.WriteHeader(409)
			return
		}
		write(w, 200, out)
	}))
}
func benchCall(h labHTTP, c labConfig, args []string) error {
	if len(args) < 3 {
		return errConnector
	}
	t := c.Tenants[0]
	role := args[0]
	if role == "mailadmin" && args[1] == "digital" {
		role = "admin"
		t = c.Tenants[2]
	}
	if role == "foreign" {
		role = "agent"
		t = c.Tenants[1]
	}
	switch role {
	case "agent", "admin", "quality", "reporting", "station":
	case "peer":
		if args[1] != "quality" || t.QualityPeer == "" || t.QualityPeer == t.Quality || t.PeerPassword == "" {
			return errConnector
		}
		t.Password = t.PeerPassword
	default:
		return errConnector
	}
	actor, err := h.login(t, role)
	if err != nil {
		return err
	}
	defer actor.logout()
	var result json.RawMessage
	if err = actor.request("/api/bench", labFields{"args": args[1:]}, 200, &result); err != nil {
		var status labDenied
		if errors.As(err, &status) {
			return json.NewEncoder(os.Stdout).Encode(map[string]int{"refused": int(status)})
		}
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
