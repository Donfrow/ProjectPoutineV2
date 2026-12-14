package routing

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// This predicate uses the candidate row alias i. All call state changes and
// reservations share the tenant lock, and the clock fence catches missing or
// delayed lifecycle delivery.
const voiceRouteLive = `(i.voice_deadline IS NULL OR (i.voice_deadline > clock_timestamp()
	AND EXISTS (SELECT FROM v2_voice.calls AS c WHERE c.tenant_id = i.tenant_id AND coalesce(c.routed_queue_id, c.queue_id) = i.queue_id
	AND c.id = (CASE WHEN i.voice_deadline IS NOT NULL THEN coalesce(i.voice_call_id, substring(i.external_id FROM 7)::uuid) END)
	AND c.interaction_id = i.id AND c.deadline = i.voice_deadline AND c.state = 'parked')))
	AND i.work_kind<>'callback' AND ` + voicemailRouteLive

const voicemailRouteLive = `(i.work_kind<>'voicemail' OR EXISTS (SELECT FROM v2_voice.voicemail_assets a
    WHERE a.tenant_id=i.tenant_id AND a.interaction_id=i.id AND a.sealed IS NOT NULL AND a.expires_at>clock_timestamp()))`

// Retire queued or offered voicemail whose evidence expired. Accepted work
// can still complete and release the Agent's reservation.
func ExpireVoicemail(ctx context.Context, tx *sql.Tx, tenant string) error {
	_, err := tx.ExecContext(ctx, `WITH due AS (
		SELECT i.id,i.assigned_agent_id FROM v2_routing.interactions i
		JOIN v2_voice.voicemail_assets a ON a.tenant_id=i.tenant_id AND a.interaction_id=i.id
		WHERE i.tenant_id=$1 AND i.state IN ('pending','offered')
		  AND (a.sealed IS NULL OR a.expires_at<=clock_timestamp()) ORDER BY a.expires_at LIMIT 32
	), expired AS (
		UPDATE v2_routing.interactions i SET state='abandoned',revision=i.revision+1,assigned_agent_id=NULL,offer_expires_at=NULL
		FROM due WHERE i.tenant_id=$1 AND i.id=due.id RETURNING i.id,i.revision,due.assigned_agent_id
	), released AS (
		UPDATE v2_routing.agent_state a SET idle_since=clock_timestamp() FROM expired
		WHERE a.tenant_id=$1 AND a.agent_id=expired.assigned_agent_id
	) INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id)
	SELECT $1,id,revision,'interaction.abandoned',assigned_agent_id FROM expired`, tenant)
	return err
}

// EnqueueVoice admits one verified call under the caller's InTenant transaction.
func EnqueueVoice(ctx context.Context, tx *sql.Tx, tenant, queueID, callID string, deadline time.Time, mediaEnabled, browserEnabled bool) (Interaction, error) {
	if !uuidPattern.MatchString(queueID) || !uuidPattern.MatchString(callID) || deadline.IsZero() {
		return Interaction{}, ErrConflict
	}
	deadline = deadline.UTC().Truncate(time.Microsecond)
	return enqueue(ctx, tx, tenant, queueID, "voice:"+strings.ToLower(callID), "Local voice call", &deadline, mediaEnabled, browserEnabled, "standard")
}

// EnqueueVoicemail uses ordinary Agent capacity and requires a finalized archive
// in the caller's tenant transaction. It has no live switch deadline.
func EnqueueVoicemail(ctx context.Context, tx *sql.Tx, tenant, queueID, assetID string) (Interaction, error) {
	if !uuidPattern.MatchString(queueID) || !uuidPattern.MatchString(assetID) {
		return Interaction{}, ErrNotFound
	}
	return enqueue(ctx, tx, tenant, queueID, "voicemail:"+assetID, "Local voicemail", nil, false, false, "voicemail")
}

// EnqueueVoiceTransfer adds the destination task after the caller has
// reparked and the source task has been terminally transferred in this transaction.
func EnqueueVoiceTransfer(ctx context.Context, tx *sql.Tx, tenant, queueID, callID, sourceID string, deadline time.Time, browser bool) (Interaction, error) {
	if !uuidPattern.MatchString(queueID) || !uuidPattern.MatchString(callID) || !uuidPattern.MatchString(sourceID) || deadline.IsZero() {
		return Interaction{}, ErrConflict
	}
	deadline = deadline.UTC().Truncate(time.Microsecond)
	item, err := scanInteraction(tx.QueryRowContext(ctx, `WITH destination AS (
		SELECT q.tenant_id, q.id AS queue_id, gen_random_uuid() AS id
		FROM v2_routing.queues q JOIN v2_routing.interactions source ON source.tenant_id=q.tenant_id
		WHERE q.tenant_id=$1 AND q.id=$2 AND source.id=$4 AND source.queue_id<>q.id
		  AND source.state='transferred' AND source.voice_can_answer AND source.voice_source_id IS NULL
		  AND source.external_id='voice:' || ($3::uuid)::text AND source.voice_browser_media=$6
		  AND $5::timestamptz>clock_timestamp()
	)
	INSERT INTO v2_routing.interactions (tenant_id, id, queue_id, external_id, subject, voice_deadline,
		voice_can_answer, voice_browser_media, voice_call_id, voice_source_id)
	SELECT tenant_id, id, queue_id, 'voice:' || id::text, 'Local voice call', $5, true, $6, $3, $4 FROM destination
	ON CONFLICT DO NOTHING RETURNING `+interactionFields, tenant, queueID, callID, sourceID, deadline, browser))
	if errors.Is(err, sql.ErrNoRows) {
		return Interaction{}, ErrConflict
	}
	if err != nil {
		return Interaction{}, err
	}
	return item, appendEvent(ctx, tx, tenant, item, "interaction.voice_transfer_arrived", nil)
}

// TransferVoiceSource releases the source assignment after proof, retaining
// the Agent and source queue on the terminal task for history.
func TransferVoiceSource(ctx context.Context, tx *sql.Tx, tenant, sourceID, agentID string, revision int64) error {
	if !uuidPattern.MatchString(sourceID) || !uuidPattern.MatchString(agentID) || revision < 1 {
		return ErrNotFound
	}
	item, err := scanInteraction(tx.QueryRowContext(ctx, `UPDATE v2_routing.interactions
		SET state='transferred', revision=revision+1
		WHERE tenant_id=$1 AND id=$2 AND assigned_agent_id=$3 AND revision=$4 AND state='active'
		  AND voice_can_answer AND NOT voice_end_pending AND voice_source_id IS NULL
		RETURNING `+interactionFields, tenant, sourceID, agentID, revision))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return appendEvent(ctx, tx, tenant, item, "interaction.voice_transferred", agentID)
}

// RequestVoiceConnect keeps the Agent reservation while the private station rings.
// The caller records the matching station intent in this same tenant transaction.
func RequestVoiceConnect(ctx context.Context, tx *sql.Tx, tenant, agentID, interactionID string, revision int64) error {
	if !uuidPattern.MatchString(agentID) || !uuidPattern.MatchString(interactionID) || revision < 1 {
		return ErrNotFound
	}
	item, err := scanInteraction(tx.QueryRowContext(ctx, `UPDATE v2_routing.interactions AS i
		SET state='connecting', offer_expires_at=NULL, revision=revision+1
		WHERE i.tenant_id=$1 AND i.id=$2 AND i.assigned_agent_id=$3 AND i.revision=$4 AND i.state='offered'
		  AND i.voice_can_answer AND i.offer_expires_at > clock_timestamp() AND `+voiceRouteLive+`
		  AND EXISTS (SELECT FROM v2_identity.users AS u
		    WHERE u.tenant_id=i.tenant_id AND u.id=i.assigned_agent_id AND u.role='agent' AND u.active)
		RETURNING `+interactionFields, tenant, interactionID, agentID, revision))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return appendEvent(ctx, tx, tenant, item, "interaction.voice_connect_requested", agentID)
}

// ConfirmVoiceBridge marks a connecting interaction active only after the voice
// service has verified its current attempt and both switch legs.
func ConfirmVoiceBridge(ctx context.Context, tx *sql.Tx, tenant, interactionID string) error {
	return advanceVoiceInteraction(ctx, tx, tenant, interactionID, "connecting", "active", "interaction.voice_bridged")
}

// RequestVoiceEnd marks a current Agent's connected call as ending. The voice
// service commits the corresponding effect intent in the same transaction.
func RequestVoiceEnd(ctx context.Context, tx *sql.Tx, tenant, agentID, interactionID string, revision int64) error {
	if !uuidPattern.MatchString(agentID) || !uuidPattern.MatchString(interactionID) || revision < 1 {
		return ErrNotFound
	}
	item, err := scanInteraction(tx.QueryRowContext(ctx, `UPDATE v2_routing.interactions AS i
		SET voice_end_pending=true, revision=revision+1
		WHERE i.tenant_id=$1 AND i.id=$2 AND i.assigned_agent_id=$3 AND i.revision=$4 AND i.state='active'
		  AND i.voice_can_answer AND NOT i.voice_end_pending
		  AND EXISTS (SELECT FROM v2_identity.users AS u
		    WHERE u.tenant_id=i.tenant_id AND u.id=i.assigned_agent_id AND u.role='agent' AND u.active)
		RETURNING `+interactionFields, tenant, interactionID, agentID, revision))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return appendEvent(ctx, tx, tenant, item, "interaction.voice_end_requested", agentID)
}

// WrapVoice keeps the Agent assigned until completion. An unconfirmed media
// end gets an explicit event so reporting can omit its elapsed handling time.
func WrapVoice(ctx context.Context, tx *sql.Tx, tenant, interactionID string, confirmed bool) error {
	kind := "interaction.wrap_up"
	if !confirmed {
		kind = "interaction.voice_wrap_unconfirmed"
	}
	return advanceVoiceInteraction(ctx, tx, tenant, interactionID, "active", "wrap_up", kind)
}

func advanceVoiceInteraction(ctx context.Context, tx *sql.Tx, tenant, interactionID, from, to, event string) error {
	if !uuidPattern.MatchString(interactionID) {
		return ErrNotFound
	}
	var agentID string
	item, err := scanInteraction(tx.QueryRowContext(ctx, `UPDATE v2_routing.interactions
		SET state=$4, voice_end_pending=false, revision=revision+1
		WHERE tenant_id=$1 AND id=$2 AND state=$3 AND voice_can_answer
		RETURNING `+interactionFields+`, assigned_agent_id`, tenant, interactionID, from, to), &agentID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return appendEvent(ctx, tx, tenant, item, event, agentID)
}

// CloseVoice withdraws an admitted call, if any, under the caller's InTenant
// transaction. The assigned Agent remains available for another offer.
func CloseVoice(ctx context.Context, tx *sql.Tx, tenant, callID, outcome string) (Interaction, error) {
	if !uuidPattern.MatchString(callID) {
		return Interaction{}, ErrNotFound
	}
	return closeVoice(ctx, tx, tenant, "", "voice:"+strings.ToLower(callID), outcome)
}

// CloseVoiceInteraction closes the specified routed task, including a
// destination task whose external identity differs from the native call ID.
func CloseVoiceInteraction(ctx context.Context, tx *sql.Tx, tenant, interactionID, outcome string) (Interaction, error) {
	if !uuidPattern.MatchString(interactionID) {
		return Interaction{}, ErrNotFound
	}
	return closeVoice(ctx, tx, tenant, interactionID, "", outcome)
}

func closeVoice(ctx context.Context, tx *sql.Tx, tenant, interactionID, externalID, outcome string) (Interaction, error) {
	var state, event string
	switch outcome {
	case "caller_hangup":
		state, event = "abandoned", "interaction.abandoned"
	case "switch_timeout":
		state, event = "voice_timed_out", "interaction.voice_timed_out"
	case "interrupted", "bridge_unconfirmed":
		state, event = "interrupted", "interaction.interrupted"
	case "unknown_hangup":
		state, event = "interrupted", "interaction.voice_end_unknown"
	case "connection_failed":
		state, event = "interrupted", "interaction.voice_connect_failed"
	default:
		return Interaction{}, ErrConflict
	}
	var previousAgent sql.NullString
	item, err := scanInteraction(tx.QueryRowContext(ctx, `SELECT `+interactionFields+`, assigned_agent_id
		FROM v2_routing.interactions WHERE tenant_id = $1 AND voice_deadline IS NOT NULL
		  AND (id=nullif($2,'')::uuid OR external_id=nullif($3,''))`,
		tenant, interactionID, externalID), &previousAgent)
	if errors.Is(err, sql.ErrNoRows) {
		return Interaction{}, nil
	}
	if err != nil || (item.State != "pending" && item.State != "offered" && item.State != "connecting") {
		return item, err
	}
	item, err = scanInteraction(tx.QueryRowContext(ctx, `UPDATE v2_routing.interactions
		SET state = $3, assigned_agent_id = NULL, offer_expires_at = NULL, revision = revision + 1
		WHERE tenant_id = $1 AND id = $2 RETURNING `+interactionFields, tenant, item.ID, state))
	if err != nil {
		return Interaction{}, err
	}
	return item, appendEvent(ctx, tx, tenant, item, event, previousAgent)
}
