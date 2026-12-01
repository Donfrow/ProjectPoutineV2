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
	AND EXISTS (SELECT FROM v2_voice.calls AS c WHERE c.tenant_id = i.tenant_id AND c.queue_id = i.queue_id
	AND c.id = (CASE WHEN i.voice_deadline IS NOT NULL THEN substring(i.external_id FROM 7)::uuid END)
	AND c.interaction_id = i.id AND c.deadline = i.voice_deadline AND c.state = 'parked')))`

// EnqueueVoice admits one verified call under the caller's InTenant transaction.
func EnqueueVoice(ctx context.Context, tx *sql.Tx, tenant, queueID, callID string, deadline time.Time, mediaEnabled bool) (Interaction, error) {
	if !uuidPattern.MatchString(queueID) || !uuidPattern.MatchString(callID) || deadline.IsZero() {
		return Interaction{}, ErrConflict
	}
	deadline = deadline.UTC().Truncate(time.Microsecond)
	return enqueue(ctx, tx, tenant, queueID, "voice:"+strings.ToLower(callID), "Local voice call", &deadline, mediaEnabled)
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
	var state, event string
	switch outcome {
	case "caller_hangup":
		state, event = "abandoned", "interaction.abandoned"
	case "switch_timeout":
		state, event = "voice_timed_out", "interaction.voice_timed_out"
	case "interrupted":
		state, event = "interrupted", "interaction.interrupted"
	case "unknown_hangup":
		state, event = "interrupted", "interaction.voice_end_unknown"
	case "connection_failed":
		state, event = "interrupted", "interaction.voice_connect_failed"
	default:
		return Interaction{}, ErrConflict
	}
	externalID := "voice:" + strings.ToLower(callID)
	var previousAgent sql.NullString
	item, err := scanInteraction(tx.QueryRowContext(ctx, `SELECT `+interactionFields+`, assigned_agent_id
		FROM v2_routing.interactions WHERE tenant_id = $1 AND external_id = $2 AND voice_deadline IS NOT NULL`,
		tenant, externalID), &previousAgent)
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
