package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"log"
	"net/http"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

// ILG-9. The runtime can execute a scoped, audited lookup and retention
// routines only. It cannot issue grants, bypass the audit or inspect raw events.
const interactionLogCheck = `
 has_schema_privilege('v2_interaction_log','USAGE')
 AND NOT has_schema_privilege('v2_interaction_log','CREATE')
 AND NOT has_function_privilege('v2_interaction_log.set_access(uuid,uuid,boolean)','EXECUTE')
 AND NOT has_function_privilege('v2_interaction_log.purge(uuid)','EXECUTE')
 AND (SELECT count(*) FROM pg_proc p
    WHERE p.oid IN ('v2_interaction_log.timeline(bytea,uuid)'::regprocedure,
                    'v2_interaction_log.tenant_page(uuid)'::regprocedure,
                    'v2_interaction_log.expire(uuid)'::regprocedure)
      AND p.prosecdef AND p.proowner='v2_schema_owner'::regrole
      AND has_function_privilege(p.oid,'EXECUTE'))=3
 AND NOT EXISTS (
    SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
    WHERE left(n.nspname,3)='v2_' AND c.relkind IN ('r','p','v','m','f')
    AND (has_table_privilege(c.oid,'DELETE,TRUNCATE,TRIGGER')
         OR has_any_column_privilege(c.oid,'INSERT,UPDATE,REFERENCES,SELECT')))
 AND (SELECT count(*) FROM (VALUES
        ('v2_interaction_log.readers','tenant_scope'), ('v2_interaction_log.audit','tenant_scope'),
        ('v2_history.events','narrative_scope'), ('v2_identity.users','users_agent_session_owner'),
        ('v2_identity.sessions','tenant_scope')) q(rel,policy)
     JOIN pg_namespace n ON n.nspname=split_part(q.rel,'.',1)
     JOIN pg_class c ON c.relnamespace=n.oid AND c.relname=split_part(q.rel,'.',2)
     JOIN pg_policy p ON p.polrelid=c.oid AND p.polname=q.policy
     WHERE c.relrowsecurity AND c.relforcerowsecurity AND p.polpermissive AND p.polcmd IN ('*','r')
       AND (0=ANY(p.polroles) OR 'v2_schema_owner'::regrole=ANY(p.polroles)))=5`

type narrativeLine struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}

// ILG-6. Never interpolate routing attributes, staff names, phone numbers or
// provider text. Only confirmed facts are translated into customer-safe prose.
var interactionNarrative = map[string]narrativeLine{
	"task.received":                                {"info", "Intake recorded the request. Queue admission is still pending."},
	"interaction.enqueued":                         {"info", "The router admitted the interaction to the queue."},
	"offer.created":                                {"info", "The router offered the interaction to an eligible agent."},
	"offer.expired":                                {"warn", "The agent did not accept before the offer expired."},
	"offer.declined":                               {"warn", "The agent declined the offer."},
	"offer.accepted":                               {"info", "The agent accepted the offer."},
	"interaction.wrap_up":                          {"info", "The agent started wrap-up."},
	"interaction.completed":                        {"info", "The agent completed the interaction."},
	"interaction.abandoned":                        {"warn", "The customer left before handling finished."},
	"interaction.interrupted":                      {"error", "Handling stopped because the interaction was interrupted."},
	"interaction.voice_transfer_arrived":           {"info", "The transferred call reached its destination queue."},
	"interaction.voice_timed_out":                  {"error", "The call reached its time limit."},
	"interaction.voice_end_unknown":                {"error", "The switch did not confirm the outcome of the call."},
	"interaction.voice_connect_requested":          {"info", "The agent requested a voice connection."},
	"interaction.voice_bridged":                    {"info", "The switch connected the caller and agent."},
	"interaction.voice_connect_failed":             {"error", "The switch could not establish the requested voice connection."},
	"interaction.voice_wrap_unconfirmed":           {"warn", "Wrap-up began before the call outcome was confirmed."},
	"interaction.voice_end_requested":              {"info", "The agent requested the end of the call."},
	"interaction.voice_transferred":                {"info", "The call left the current queue for transfer."},
	"interaction.callback_converted":               {"info", "The waiting call became a callback request."},
	"interaction.callback_queued":                  {"info", "The callback joined the queue."},
	"interaction.callback_resumed":                 {"info", "The deferred callback returned to the queue."},
	"interaction.callback_bridged":                 {"info", "The switch connected the callback."},
	"interaction.callback_wrap_up":                 {"info", "The agent started callback wrap-up."},
	"interaction.callback_completed":               {"info", "The agent completed the callback."},
	"interaction.callback_deferred":                {"warn", "The callback was deferred for a later attempt."},
	"interaction.callback_deferred_cancelled":      {"warn", "The deferred callback was cancelled."},
	"interaction.callback_cancelled":               {"warn", "The callback was cancelled."},
	"interaction.callback_exhausted":               {"error", "The callback exhausted its permitted attempts."},
	"interaction.callback_platform_fault_deferred": {"warn", "A platform fault delayed the next callback attempt."},
	"interaction.callback_platform_exhausted":      {"error", "Platform faults exhausted callback recovery attempts."},
}

type interactionLogEntry struct {
	EventID    string    `json:"eventId"`
	Revision   int64     `json:"revision"`
	OccurredAt time.Time `json:"occurredAt"`
	narrativeLine
}
type interactionTimeline struct {
	InteractionID string                `json:"interactionId"`
	Entries       []interactionLogEntry `json:"entries"`
	Truncated     bool                  `json:"truncated"`
}

func (app *application) interactionLogRoutes(bind coreBinder) {
	bind("interaction-log", "GET /api/admin/interaction-log/{id}", "admin", app.interactionLog)
}

func (app *application) interactionLog(w http.ResponseWriter, r *http.Request, s identity.Session) {
	id := r.PathValue("id")
	if !ids(id) || r.URL.RawQuery != "" {
		writeError(w, routing.ErrNotFound)
		return
	}
	result, err := readInteractionLog(r.Context(), app.coreDB, s.TenantID, id, sha256.Sum256([]byte(tokenFrom(r))))
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, http.StatusOK, result)
}

func readInteractionLog(ctx context.Context, db *sql.DB, tenant, id string, fingerprint [32]byte) (interactionTimeline, error) {
	var empty interactionTimeline
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true)", tenant); err != nil {
		return empty, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT granted,event_id,revision,kind,occurred_at FROM v2_interaction_log.timeline($1,$2)", fingerprint[:], id)
	if err != nil {
		return empty, err
	}
	defer rows.Close()
	result := interactionTimeline{InteractionID: id}
	for rows.Next() {
		var granted bool
		var eventID, kind string
		var revision int64
		var at time.Time
		if err = rows.Scan(&granted, &eventID, &revision, &kind, &at); err != nil {
			return empty, err
		}
		if !granted {
			return empty, errAccess
		}
		if len(result.Entries) == 500 {
			result.Truncated = true
			continue
		}
		line, ok := interactionNarrative[kind]
		if !ok {
			line = narrativeLine{"warn", "The platform recorded an event with no available description."}
		}
		result.Entries = append(result.Entries, interactionLogEntry{eventID, revision, at.UTC(), line})
	}
	if err = rows.Err(); err != nil {
		return empty, err
	}
	if err = tx.Commit(); err != nil {
		return empty, err
	}
	if len(result.Entries) == 0 {
		return empty, routing.ErrNotFound
	}
	return result, nil
}

// ILG-11. Each tenant's expiry is its own bounded transaction. A slow tenant
// cannot block all subsequent tenants indefinitely.
func runInteractionLog(ctx context.Context, db *sql.DB) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := expireInteractionLog(ctx, db); err != nil && ctx.Err() == nil {
			log.Print("Interaction Log audit expiry will retry")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func expireInteractionLog(ctx context.Context, db *sql.DB) error {
	var after any
	var lastErr error
	for ctx.Err() == nil {
		rows, err := db.QueryContext(ctx, "SELECT * FROM v2_interaction_log.tenant_page($1)", after)
		if err != nil {
			return err
		}
		var tenants []string
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			tenants = append(tenants, id)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		for _, tenant := range tenants {
			turn, cancel := context.WithTimeout(ctx, 2*time.Second)
			for turn.Err() == nil {
				var removed int
				if err = db.QueryRowContext(turn, "SELECT v2_interaction_log.expire($1)", tenant).Scan(&removed); err != nil {
					lastErr = err
					break
				}
				if removed < 1000 {
					break
				}
			}
			cancel()
			after = tenant
		}
		if len(tenants) < 32 {
			return lastErr
		}
	}
	return ctx.Err()
}
