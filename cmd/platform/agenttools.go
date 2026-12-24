package main

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/interactiontools"
	"projectpoutinev2/internal/routing"
	"sync"
	"time"
)

// The standard-work layout has one reported field and one local
// reminder. No remote connector may run under the routing transaction.
const reminderID = "302b2551-89d4-4619-9a9a-613248801057"

type localToolPolicy struct {
	tenants map[string]bool
	grants  sync.Map // interactiontools.Access -> locked state, request lifetime only
}

func (app *application) hasTools(tenant string) bool {
	return app.tools != nil && app.toolPolicy != nil && app.toolPolicy.tenants[tenant]
}

func (app *application) openLocalTools(root string, tenants []string) error {
	if len(tenants) == 0 {
		return nil
	}
	if len(tenants) > 128 {
		return errConnector
	}
	p := &localToolPolicy{tenants: make(map[string]bool)}
	for _, id := range tenants {
		if !ids(id) || p.tenants[id] {
			return errConnector
		}
		p.tenants[id] = true
	}
	dir := filepath.Join(root, "agent-tools")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	owner, err := interactiontools.Open(dir, time.Now, p.resolve)
	if err != nil {
		return err
	}
	app.toolPolicy, app.tools = p, owner
	return nil
}

func (p *localToolPolicy) resolve(a interactiontools.Access) (interactiontools.Facts, error) {
	state, ok := p.grants.Load(a)
	if !ok || !p.tenants[a.Tenant] {
		return interactiontools.Facts{}, interactiontools.ErrDenied
	}
	return interactiontools.Facts{Access: a, Role: "agent", State: state.(string), CanEdit: true, CanPress: true,
		Variables: []interactiontools.Variable{{ID: "reference", Name: "Order reference", Kind: "text", Reported: true, Editable: true, ShowUnset: true}},
		Button:    interactiontools.Button{ID: reminderID, Version: "1", Banner: reminderID, Message: "Confirm the delivery address before closing."}}, nil
}

func (app *application) agentTools(w http.ResponseWriter, r *http.Request, s identity.Session) {
	w.Header().Set("Cache-Control", "private, no-store")
	var q struct {
		ID       string  `json:"id"`
		Action   string  `json:"action"`
		Request  string  `json:"request"`
		Revision int64   `json:"revision"`
		Expected uint64  `json:"expected"`
		Value    *string `json:"value"`
	}
	if !decode(w, r, &q) {
		return
	}
	ctx := r.Context()
	result, err := routing.InTenant(ctx, app.routingDB, s.TenantID, func(tx *sql.Tx) (any, error) {
		if !app.hasTools(s.TenantID) || !ids(q.ID) || q.Revision < 1 {
			return nil, interactiontools.ErrDenied
		}
		var state string
		err := tx.QueryRowContext(ctx, `SELECT state FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2 AND assigned_agent_id=$3 AND revision=$4 AND state IN ('active','wrap_up') AND work_kind='standard' AND voice_deadline IS NULL FOR UPDATE`, s.TenantID, q.ID, s.UserID, q.Revision).Scan(&state)
		if err != nil {
			return nil, interactiontools.ErrDenied
		}
		session := sha256.Sum256([]byte(tokenFrom(r)))
		if routing.RequireAgentSession(ctx, tx, s.TenantID, s.UserID, session) != nil {
			return nil, interactiontools.ErrDenied
		}
		a := interactiontools.Access{Tenant: s.TenantID, User: s.UserID, Session: fmt.Sprintf("%x", session), Interaction: q.ID, Task: q.ID, Leg: q.ID, Generation: fmt.Sprint(q.Revision)}
		if p := app.toolPolicy; p != nil {
			phase := "Active"
			if state == "wrap_up" {
				phase = "WrapUp"
			}
			if _, exists := p.grants.LoadOrStore(a, phase); exists {
				return nil, interactiontools.ErrDenied
			}
			defer p.grants.Delete(a)
		}
		switch q.Action {
		case "save":
			if q.Value == nil {
				return nil, interactiontools.ErrDenied
			}
			_, err = app.tools.Write(a, "reference", q.Value, q.Expected)
		case "clear":
			_, err = app.tools.Write(a, "reference", nil, q.Expected)
		case "remind":
			_, err = app.tools.Press(ctx, a, reminderID, "1", q.Request)
		case "read":
		default:
			return nil, interactiontools.ErrDenied
		}
		if err != nil {
			return nil, err
		}
		fields, err := app.tools.Read(a)
		if err != nil || len(fields) != 1 {
			return nil, interactiontools.ErrDenied
		}
		banners, err := app.tools.Banners(a)
		return map[string]any{"field": fields[0], "banners": banners}, err
	})
	if err != nil {
		write(w, 409, map[string]string{"error": "Check the current assignment and reload the field."})
		return
	}
	write(w, 200, result)
}
