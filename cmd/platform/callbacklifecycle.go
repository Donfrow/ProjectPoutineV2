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
const callbackLifecycleLocalRole = "v2_callback_lifecycle_reader"
const callbackLifecycleEnv = "CALLBACK_LIFECYCLE_DB"
const callbackLifecycleLimit = 512

func validCallbackLifecycleReader(db *sql.DB) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// A new pod can start before its database network path is ready.
	// Keep the startup deadline and validate privileges exactly once.
	for db.PingContext(ctx) != nil {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(200 * time.Millisecond):
		}
	}
	var valid bool
	err := db.QueryRowContext(ctx, `SELECT session_user::text=$1 AND current_user::text=$1
		AND current_database() IN ('poutine_v2','ppv2_334_qa')
		AND rolcanlogin AND NOT (rolsuper OR rolbypassrls OR rolcreatedb OR rolcreaterole OR rolreplication OR rolinherit)
		AND NOT EXISTS (SELECT FROM pg_catalog.pg_auth_members WHERE r.oid IN (member,roleid))
		AND has_schema_privilege('v2_history','USAGE')
		AND has_function_privilege('v2_history.list_callback_lifecycle_queues(uuid,bytea)','EXECUTE')
		AND has_function_privilege('v2_history.count_callback_lifecycle(uuid,bytea,uuid,timestamptz,timestamptz)','EXECUTE')
		AND NOT EXISTS (SELECT FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
			WHERE n.nspname LIKE 'v2\_%' AND c.relkind IN ('r','p','v','m','f')
			AND (has_any_column_privilege(c.oid,'SELECT,INSERT,UPDATE,REFERENCES')
				OR has_table_privilege(c.oid,'DELETE,TRUNCATE,TRIGGER')))
		FROM pg_catalog.pg_roles r WHERE rolname=current_user`, callbackLifecycleLocalRole).Scan(&valid)
	return err == nil && valid
}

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
		DistinctSources     *int64 `json:"distinctSources,omitempty"`
		Deferred            int64  `json:"deferred"`
		Resumed             int64  `json:"resumed"`
		VerifiedPickups     int64  `json:"verifiedPickups"`
		VerifiedCompletions int64  `json:"verifiedCompletions"`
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
	role := callbackLifecycleRole
	if app.callbackLifecycleLocal {
		role = callbackLifecycleLocalRole
	}
	tx, err := beginCallbackStationServiceTransaction(ctx, app.callbackLifecycleDB, role)
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	sessionHash := sha256.Sum256([]byte(tokenFrom(r)))
	if list {
		listCallbackLifecycleQueues(w, ctx, tx, session.TenantID, sessionHash, app.callbackLifecycleLocal)
		return
	}
	countCallbackLifecycle(w, ctx, tx, session.TenantID, sessionHash, query, app.callbackLifecycleLocal)
}

func listCallbackLifecycleQueues(w http.ResponseWriter, ctx context.Context, tx *sql.Tx, tenant string, session [sha256.Size]byte, local bool) {
	statement := `SELECT outcome,queue_id,queue_name FROM v2_history.pilot_list_callback_lifecycle_queues($1,$2)`
	if local {
		statement = `SELECT outcome,queue_id,queue_name FROM v2_history.list_callback_lifecycle_queues($1,$2)`
	}
	rows, err := tx.QueryContext(ctx, statement, tenant, session[:])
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

func countCallbackLifecycle(w http.ResponseWriter, ctx context.Context, tx *sql.Tx, tenant string, session [sha256.Size]byte, query url.Values, local bool) {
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
	counts := make([]sql.NullInt64, 7, 8)
	statement := `SELECT outcome,as_of,queue_name,waiting,deferred,deferred_in_period,
		resumed_in_period,physical_pickups,legacy_pickups,completed_in_period
		FROM v2_history.pilot_count_callback_lifecycle($1,$2,$3,$4,$5)`
	fields := []any{&outcome, &asOf, &name}
	if local {
		statement = `SELECT outcome,as_of,queue_name,waiting,deferred,deferred_in_period,
			resumed_in_period,physical_pickups,legacy_pickups,completed_in_period,distinct_sources
			FROM v2_history.count_callback_lifecycle($1,$2,$3,$4,$5)`
		counts = counts[:8]
	}
	for i := range counts {
		fields = append(fields, &counts[i])
	}
	err := tx.QueryRowContext(ctx, statement, tenant, session[:], queueID, from.UTC(), to.UTC()).Scan(fields...)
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
	if !validCallbackCounts(counts) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	result.Queue.Name = name.String
	result.Current.Waiting, result.Current.Deferred = counts[0].Int64, counts[1].Int64
	result.Window.Deferred, result.Window.Resumed = counts[2].Int64, counts[3].Int64
	result.Window.VerifiedPickups, result.Window.VerifiedCompletions = counts[4].Int64, counts[6].Int64
	if local {
		result.Window.DistinctSources = &counts[7].Int64
	}
	write(w, http.StatusOK, result)
}

func validCallbackCounts(counts []sql.NullInt64) bool {
	var total int64
	for i, count := range counts {
		if !count.Valid || count.Int64 < 0 || count.Int64 > callbackLifecycleLimit {
			return false
		}
		if i < 7 {
			total += count.Int64
		}
	}
	if total > callbackLifecycleLimit {
		return false
	}
	if len(counts) == 7 { // Disposable pilot has no distinct source column.
		return true
	}
	events := total - counts[0].Int64 - counts[1].Int64
	sources := counts[7].Int64
	return sources <= events && (events == 0 || sources > 0)
}
