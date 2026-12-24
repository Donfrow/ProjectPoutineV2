package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

type pauseReason struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Tags    []string `json:"tags"`
	Deleted bool     `json:"deleted"`
}
type pauseList struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Tags    []string `json:"tags"`
	Deleted bool     `json:"deleted"`
	Reasons []string `json:"reasonIds"`
}
type pauseQueue struct {
	Queue     string   `json:"queueId"`
	Lists     []string `json:"listIds"`
	Reasons   []string `json:"reasonIds"`
	AllowNote bool     `json:"allowNote"`
	AllowText bool     `json:"allowFreeText"`
	AllowTime bool     `json:"allowCustomTime"`
}
type pausePolicy struct {
	Revision int64         `json:"revision"`
	Reasons  []pauseReason `json:"reasons"`
	Lists    []pauseList   `json:"lists"`
	Queues   []pauseQueue  `json:"queues"`
	Notes    []string      `json:"noteAgents"`
	Texts    []string      `json:"freeTextAgents"`
	Times    []string      `json:"customTimeAgents"`
}

func validPauseText(s string, limit int, note bool) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > limit || strings.TrimSpace(s) == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) && !(note && (r == '\n' || r == '\t')) {
			return false
		}
	}
	return true
}
func validPauseRefs(ids []string, allowed map[string]bool) bool {
	seen := map[string]bool{}
	for _, id := range ids {
		if !allowed[id] || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}
func (p pausePolicy) valid(old pausePolicy, agents, queues map[string]bool) bool {
	if len(p.Reasons) > 500 || len(p.Lists) > 200 || len(p.Queues) > 500 || p.Revision < 0 {
		return false
	}
	reasons, lists := map[string]bool{}, map[string]bool{}
	names := map[string]bool{}
	add := func(index map[string]bool, id, name string, deleted bool, tags []string) bool {
		key := strings.ToLower(name)
		if _, ok := index[id]; ok || !voicewire.IsUUID(id) || !validPauseText(name, 100, false) || strings.TrimSpace(name) != name || (!deleted && names[key]) || len(tags) > 20 {
			return false
		}
		for _, t := range tags {
			if !validPauseText(t, 50, false) {
				return false
			}
		}
		index[id] = true
		if !deleted {
			names[key] = true
		}
		return true
	}
	for _, r := range p.Reasons {
		if !add(reasons, r.ID, r.Name, r.Deleted, r.Tags) {
			return false
		}
	}
	names = map[string]bool{}
	for _, l := range p.Lists {
		if !add(lists, l.ID, l.Name, l.Deleted, l.Tags) || !validPauseRefs(l.Reasons, reasons) {
			return false
		}
	}
	// Never erase registry IDs. Soft deletion removes their effective membership.
	for _, r := range old.Reasons {
		if !reasons[r.ID] {
			return false
		}
	}
	for _, l := range old.Lists {
		if !lists[l.ID] {
			return false
		}
	}
	seen := map[string]bool{}
	for _, q := range p.Queues {
		if !queues[q.Queue] || seen[q.Queue] || !validPauseRefs(q.Lists, lists) || !validPauseRefs(q.Reasons, reasons) {
			return false
		}
		seen[q.Queue] = true
	}
	return validPauseRefs(p.Notes, agents) && validPauseRefs(p.Texts, agents) && validPauseRefs(p.Times, agents)
}

type pauseChoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (p pausePolicy) options(queue, agent string, o *callbackCallLaterOptions) {
	o.Reasons = []pauseChoice{}
	for _, q := range p.Queues {
		if q.Queue != queue {
			continue
		}
		o.AllowNote = q.AllowNote && slices.Contains(p.Notes, agent)
		o.AllowText = q.AllowText && slices.Contains(p.Texts, agent)
		o.AllowTime = q.AllowTime && slices.Contains(p.Times, agent)
		labels := map[string]string{}
		for _, r := range p.Reasons {
			if !r.Deleted {
				labels[r.ID] = r.Name
			}
		}
		appendIDs := func(ids []string) {
			for _, id := range ids {
				if label, ok := labels[id]; ok {
					o.Reasons = append(o.Reasons, pauseChoice{id, label})
					delete(labels, id)
				}
			}
		}
		for _, id := range q.Lists {
			for _, l := range p.Lists {
				if !l.Deleted && l.ID == id {
					appendIDs(l.Reasons)
				}
			}
		}
		appendIDs(q.Reasons)
		return
	}
}
func readPausePolicy(ctx context.Context, tx *sql.Tx, tenant string) (pausePolicy, error) {
	p := pausePolicy{0, []pauseReason{}, []pauseList{}, []pauseQueue{}, []string{}, []string{}, []string{}}
	var raw []byte
	err := tx.QueryRowContext(ctx, "SELECT policy FROM v2_routing.callback_policy WHERE tenant_id=$1 ORDER BY revision DESC LIMIT 1", tenant).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	err = json.Unmarshal(raw, &p)
	return p, err
}

func (app *application) callbackPolicyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/callback-policy", app.authorized("admin", app.callbackPolicy))
	mux.HandleFunc("PUT /api/admin/callback-policy", app.authorized("admin", app.callbackPolicy))
	for _, role := range []string{"agent", "supervisor"} {
		mux.HandleFunc("GET /api/"+role+"/callback-pauses", app.authorized(role, func(w http.ResponseWriter, r *http.Request, s identity.Session) {
			w.Header().Set("Cache-Control", "no-store")
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			var pauses []operations.CallbackPause
			var err error
			if s.Role == "supervisor" {
				pauses, err = app.operations.CallbackPauses(ctx, s.TenantID, s.UserID)
			} else {
				pauses, err = routing.InTenant(ctx, app.routingDB, s.TenantID, func(tx *sql.Tx) ([]operations.CallbackPause, error) {
					return operations.CallbackPauses(ctx, tx, s.TenantID, s.UserID, false)
				})
			}
			if err != nil {
				writeError(w, err)
				return
			}
			write(w, 200, map[string]any{"pauses": pauses})
		}))
	}
}
func (app *application) callbackPolicy(w http.ResponseWriter, r *http.Request, s identity.Session) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	var input pausePolicy
	agents := map[string]bool{}
	if r.Method == "PUT" {
		if !decodeBounded(w, r, &input, 256<<10) {
			return
		}
		users, err := app.identity.Agents(ctx, s.TenantID)
		if err != nil {
			writeError(w, err)
			return
		}
		for _, u := range users {
			agents[u.ID] = true
		}
	}
	p, err := routing.InTenant(ctx, app.routingDB, s.TenantID, func(tx *sql.Tx) (pausePolicy, error) {
		if r.Method == "PUT" {
			if err := lockPausePolicy(ctx, tx, s.TenantID); err != nil {
				return pausePolicy{}, err
			}
		}
		old, err := readPausePolicy(ctx, tx, s.TenantID)
		if err != nil || r.Method != "PUT" {
			return old, err
		}
		if old.Revision != input.Revision {
			return old, routing.ErrConflict
		}
		queues := map[string]bool{}
		rows, err := tx.QueryContext(ctx, "SELECT id FROM v2_routing.queues WHERE tenant_id=$1", s.TenantID)
		if err != nil {
			return old, err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return old, err
			}
			queues[id] = true
		}
		if err := rows.Err(); err != nil {
			return old, err
		}
		if !input.valid(old, agents, queues) {
			return old, errInput
		}
		input.Revision++
		raw, err := json.Marshal(input)
		if err != nil {
			return old, err
		}
		result, err := tx.ExecContext(ctx, "INSERT INTO v2_routing.callback_policy(tenant_id,revision,actor_id,policy) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING", s.TenantID, input.Revision, s.UserID, raw)
		if err == nil {
			n, e := result.RowsAffected()
			if e != nil {
				return old, e
			}
			if n != 1 {
				return old, routing.ErrConflict
			}
		}
		return input, err
	})
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, 200, p)
}
