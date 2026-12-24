//go:build connectorlab && workbench

package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"projectpoutinev2/internal/guardedweb"
	"projectpoutinev2/internal/identity"
	tools "projectpoutinev2/internal/interactiontools"
	"projectpoutinev2/internal/routing"
)

const benchToolsDir = labRoot + "/tools"

// Only synthetic account references reach this service. No URL, response path,
// identity or credential can be supplied by a workspace user.
func benchPeer() (*httptest.Server, *atomic.Int32) {
	var calls atomic.Int32
	peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]string
		if r.Method != "POST" || r.Header.Get("X-Request-ID") == "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&q) != nil || q["value"] == "" {
			w.WriteHeader(400)
			return
		}
		calls.Add(1)
		if r.URL.Path == "/verify" {
			write(w, 200, map[string]string{"reference": q["value"], "result": "verified"})
			return
		}
		if r.URL.Path == "/notify" {
			w.WriteHeader(204)
			return
		}
		w.WriteHeader(404)
	}))
	return peer, &calls
}

func benchTools(app *application, r *http.Request, s identity.Session, t labTenant, args []string) (any, error) {
	deny := tools.ErrDenied
	if len(args) < 2 || s.TenantID != t.ID || !ids(args[1], t.ID, t.Queue, t.Agent, t.Reporting) {
		return nil, deny
	}
	action, task := args[0], args[1]
	ctx := r.Context()
	if err := os.MkdirAll(benchToolsDir, 0700); err != nil {
		return nil, err
	}
	grant := benchToolsDir + "/" + t.ID + "-" + task + ".reader"
	// Bind each request to the actual authenticated principal. A press belongs
	// to an assignment generation, allowing the same agent to resume after login.
	current := func() (int64, error) {
		now, err := app.identity.Session(ctx, tokenFrom(r))
		if err != nil || now != s {
			return 0, deny
		}
		return routing.InTenant(ctx, app.routingDB, t.ID, func(tx *sql.Tx) (int64, error) {
			var rev int64
			var state string
			err := tx.QueryRowContext(ctx, "SELECT state,revision FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2 AND queue_id=$3 AND assigned_agent_id=$4 AND external_id LIKE 'customapi:%'", t.ID, task, t.Queue, t.Agent).Scan(&state, &rev)
			if err != nil {
				return 0, deny
			}
			if s.Role == "agent" {
				if s.UserID != t.Agent || state != "active" || routing.RequireAgentSession(ctx, tx, t.ID, t.Agent, sha256.Sum256([]byte(tokenFrom(r)))) != nil {
					return 0, deny
				}
			} else if s.Role == "reporting" {
				data, e := os.ReadFile(grant)
				if e != nil || s.UserID != t.Reporting || string(data) != s.UserID {
					return 0, deny
				}
			} else if s.Role != "admin" || (action == "finalize" && state != "completed") {
				return 0, deny
			}
			return rev, nil
		})
	}
	if s.Role == "agent" {
		snap, err := app.router.Agent(ctx, t.ID, s.UserID)
		if err != nil || snap.Work == nil || snap.Work.ID != task || snap.Work.State != "active" {
			return nil, deny
		}
	}
	rev, err := current()
	if err != nil {
		return nil, err
	}
	a := tools.Access{Tenant: t.ID, Interaction: task, Task: task, Leg: task, Generation: fmt.Sprint(rev), Session: "assignment-" + task, User: s.UserID}
	f := tools.Facts{Access: a, Role: s.Role, State: "Active", CanEdit: s.Role == "agent", CanPress: s.Role == "agent", Variables: []tools.Variable{
		{ID: "reference", Name: "Order reference", Kind: "text", Reported: true, Editable: true, ShowUnset: true},
		{ID: "pin", Name: "PIN", Kind: "text", Reported: true, Editable: true, Secure: true},
	}}
	owner, err := tools.Open(benchToolsDir, time.Now, func(x tools.Access) (tools.Facts, error) {
		n, e := current()
		if e != nil || n != rev || x != a {
			return tools.Facts{}, deny
		}
		return f, nil
	})
	if err != nil {
		return nil, err
	}
	defer owner.Close()
	switch s.Role {
	case "admin":
		if len(args) != 2 {
			return nil, deny
		}
		switch action {
		case "grant", "revoke":
			data := ""
			if action == "grant" {
				data = t.Reporting
			}
			return map[string]bool{"granted": data != ""}, os.WriteFile(grant, []byte(data), 0600)
		case "finalize":
			f.Role = "service:workflow"
			f.State = "Completed"
			f.Completion = tools.Completion{Final: true, Revision: a.Generation, Channel: "customApi", Origin: "inbound", Disconnect: "near_end", Disposition: "completed", AgentReleased: true}
			f.Completion.Layers[1].Near = []tools.Workflow{{ID: "close-case", Version: "1"}, {ID: "close-case", Version: "1"}}
			f.Completion.Layers[3].Wrap = map[string][]tools.Workflow{"completed": {{ID: "queue-followup", Version: "1"}}}
			return benchFinalize(ctx, owner, a)
		}
	case "reporting":
		if action == "history" && len(args) <= 3 {
			var after uint64
			if len(args) == 3 {
				after, err = strconv.ParseUint(args[2], 10, 64)
				if err != nil {
					return nil, deny
				}
			}
			return owner.History(a, after)
		}
	case "agent":
		switch action {
		case "read":
			fields, e := owner.Read(a)
			if e != nil {
				return nil, e
			}
			banners, e := owner.Banners(a)
			return map[string]any{"fields": fields, "banners": banners}, e
		case "save", "clear":
			if action == "clear" && len(args) != 3 || action == "save" && len(args) != 4 {
				return nil, deny
			}
			seq, e := strconv.ParseUint(args[2], 10, 64)
			if e != nil {
				return nil, deny
			}
			var val *string
			if action == "save" {
				val = &args[3]
			}
			return owner.Write(a, "reference", val, seq)
		case "lookup", "press":
			peer, calls := benchPeer()
			defer peer.Close()
			path := "/verify"
			if action == "press" {
				path = "/notify"
			}
			client, e := guardedweb.New(t.ID, peer.URL+path, peer.Certificate())
			if e != nil {
				return nil, e
			}
			if action == "lookup" && len(args) == 2 {
				fields, e := owner.Read(a)
				if e != nil || len(fields) != 1 || !fields[0].Set {
					return nil, deny
				}
				return client.Post(ctx, t.ID, task, map[string]string{"value": fields[0].Text}, map[string]string{"reference": "/reference", "result": "/result"})
			}
			if action == "press" && len(args) == 3 {
				f.Button = tools.Button{ID: reminderID, Version: "1", Banner: reminderID, Message: "Review the order reference before closing.", Source: "reference", Connector: client}
				result, e := owner.Press(ctx, a, reminderID, "1", args[2])
				if e != nil {
					return nil, e
				}
				return map[string]any{"state": result.State, "operation": result.Operation, "posts": calls.Load()}, nil
			}
		}
	}
	return nil, deny
}

// Both fixed workflows publish an immutable local outbox artifact. A crash
// between publication and Finish can resume only from the exact same artifact.
func benchFinalize(ctx context.Context, o *tools.Owner, a tools.Access) (tools.Plan, error) {
	p, err := o.Complete(a)
	if err != nil {
		return tools.Plan{}, err
	}
	for _, step := range p.Runs {
		if ctx.Err() != nil {
			return tools.Plan{}, ctx.Err()
		}
		if step.Outcome == "complete" {
			continue
		}
		if step.Outcome == "pending" {
			next, e := o.ClaimNext(a)
			if e != nil || next.Operation != step.Operation {
				return tools.Plan{}, tools.ErrConflict
			}
		} else if step.Outcome != "claimed" {
			return tools.Plan{}, tools.ErrConflict
		}
		data, _ := json.Marshal(map[string]any{"workflow": step.Workflow, "operation": step.Operation, "tenant": a.Tenant, "task": a.Task, "sequence": p.Sequence, "trigger": step.Trigger})
		name := benchToolsDir + "/" + step.Operation + ".job"
		tmp, e := os.CreateTemp(benchToolsDir, ".job-")
		if e != nil {
			return tools.Plan{}, e
		}
		defer os.Remove(tmp.Name())
		_, e = tmp.Write(data)
		if e == nil {
			e = tmp.Sync()
		}
		if closeErr := tmp.Close(); e == nil {
			e = closeErr
		}
		if e != nil {
			return tools.Plan{}, e
		}
		if e = os.Link(tmp.Name(), name); errors.Is(e, os.ErrExist) {
			prior, readErr := os.ReadFile(name)
			if readErr != nil || string(prior) != string(data) {
				return tools.Plan{}, tools.ErrConflict
			}
		} else if e != nil {
			return tools.Plan{}, e
		}
		if e = o.Finish(a, step.Operation, "complete"); e != nil {
			return tools.Plan{}, e
		}
	}
	return o.Complete(a)
}
