package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/voicewire"
)

const callbackLifecycleRole = "v2_callback_pickup_history_runtime_qa"
const callbackLifecycleLimit = 512

type callbackLifecycleQueue struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type callbackLifecycleCounts struct {
	Queue struct {
		Name string `json:"name"`
	} `json:"queue"`
	AsOf    time.Time `json:"asOf"`
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Current struct {
		Waiting  int64 `json:"waiting"`
		Deferred int64 `json:"deferred"`
	} `json:"current"`
	Window struct {
		Deferred            int64 `json:"deferred"`
		Resumed             int64 `json:"resumed"`
		VerifiedPickups     int64 `json:"verifiedPickups"`
		VerifiedCompletions int64 `json:"verifiedCompletions"`
	} `json:"window"`
}

func (app *application) callbackLifecycleRoutes(mux *http.ServeMux) {
	if app.system || app.callbackLifecycleDB == nil {
		return
	}
	for _, role := range []string{"supervisor", "reporting"} {
		for suffix, list := range map[string]bool{"callback-queues": true, "callbacks": false} {
			path := "/api/" + role + "/" + suffix
			mux.HandleFunc("GET "+path, app.authorized(role, func(w http.ResponseWriter, r *http.Request, session identity.Session) {
				app.readCallbackLifecycle(w, r, session, path, list)
			}))
		}
	}
}

func (app *application) readCallbackLifecycle(w http.ResponseWriter, r *http.Request, session identity.Session, path string, list bool) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.EscapedPath() != path || r.Host != app.host {
		http.NotFound(w, r)
		return
	}
	if origin := r.Header.Values("Origin"); len(origin) > 0 && (len(origin) != 1 || origin[0] != app.origin) {
		writeError(w, errAccess)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || (list && (len(query) != 0 || r.URL.ForceQuery)) {
		operationsResult(w, 0, nil, operations.ErrInput)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, app.callbackLifecycleDB, callbackLifecycleRole)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	sessionHash := sha256.Sum256([]byte(tokenFrom(r)))
	if list {
		listCallbackLifecycleQueues(w, ctx, tx, session.TenantID, sessionHash)
		return
	}
	countCallbackLifecycle(w, ctx, tx, session.TenantID, sessionHash, query)
}

func listCallbackLifecycleQueues(w http.ResponseWriter, ctx context.Context, tx *sql.Tx, tenant string, session [sha256.Size]byte) {
	rows, err := tx.QueryContext(ctx, `SELECT outcome,queue_id,queue_name FROM v2_history.pilot_list_callback_lifecycle_queues($1,$2)`, tenant, session[:])
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer rows.Close()
	queues := []callbackLifecycleQueue{}
	found, empty := false, false
	for rows.Next() {
		var outcome string
		var id, name sql.NullString
		if err := rows.Scan(&outcome, &id, &name); err != nil || empty || len(queues) >= callbackLifecycleLimit {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch {
		case !found && outcome == "overflow" && !id.Valid && !name.Valid:
			callbackLifecycleOverflow(w)
			return
		case !found && outcome == "ok" && !id.Valid && !name.Valid:
			empty = true
		case outcome == "ok" && id.Valid && name.Valid && voicewire.IsUUID(id.String) && name.String != "":
			queues = append(queues, callbackLifecycleQueue{ID: id.String, Name: name.String})
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		found = true
	}
	if rows.Err() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !found {
		operationsResult(w, 0, nil, operations.ErrNotFound)
		return
	}
	if tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, struct {
		Queues []callbackLifecycleQueue `json:"queues"`
	}{Queues: queues})
}

func callbackLifecycleOverflow(w http.ResponseWriter) {
	write(w, http.StatusUnprocessableEntity, map[string]string{"error": "Too much callback activity for this selection."})
}

func countCallbackLifecycle(w http.ResponseWriter, ctx context.Context, tx *sql.Tx, tenant string, session [sha256.Size]byte, query url.Values) {
	queueID := query.Get("queueId")
	from, fromErr := time.Parse(time.RFC3339Nano, query.Get("from"))
	to, toErr := time.Parse(time.RFC3339Nano, query.Get("to"))
	if len(query) != 3 || len(query["queueId"]) != 1 || len(query["from"]) != 1 || len(query["to"]) != 1 ||
		!voicewire.IsUUID(queueID) || fromErr != nil || toErr != nil || !to.After(from) || to.Sub(from) > 31*24*time.Hour ||
		!validCallbackStationServiceTime(from.UTC()) || !validCallbackStationServiceTime(to.UTC()) {
		operationsResult(w, 0, nil, operations.ErrInput)
		return
	}
	var outcome string
	var asOf sql.NullTime
	var name sql.NullString
	var counts [7]sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT outcome,as_of,queue_name,waiting,deferred,deferred_in_period,
		resumed_in_period,physical_pickups,legacy_pickups,completed_in_period
		FROM v2_history.pilot_count_callback_lifecycle($1,$2,$3,$4,$5)`,
		tenant, session[:], queueID, from.UTC(), to.UTC()).Scan(&outcome, &asOf, &name,
		&counts[0], &counts[1], &counts[2], &counts[3], &counts[4], &counts[5], &counts[6])
	if errors.Is(err, sql.ErrNoRows) {
		operationsResult(w, 0, nil, operations.ErrNotFound)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if outcome == "overflow" && !asOf.Valid && !name.Valid {
		for _, count := range counts {
			if count.Valid {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		callbackLifecycleOverflow(w)
		return
	}
	result := callbackLifecycleCounts{AsOf: asOf.Time.UTC(), From: from.UTC(), To: to.UTC()}
	if outcome != "ok" || !name.Valid || name.String == "" || !asOf.Valid || !validCallbackStationServiceTime(result.AsOf) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	for _, count := range counts {
		if !count.Valid || count.Int64 < 0 || count.Int64 > callbackLifecycleLimit {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	if tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	result.Queue.Name = name.String
	result.Current.Waiting, result.Current.Deferred = counts[0].Int64, counts[1].Int64
	result.Window.Deferred, result.Window.Resumed = counts[2].Int64, counts[3].Int64
	result.Window.VerifiedPickups, result.Window.VerifiedCompletions = counts[4].Int64, counts[6].Int64
	write(w, http.StatusOK, result)
}
