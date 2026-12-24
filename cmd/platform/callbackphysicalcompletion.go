package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

type callbackPhysicalWrapView struct {
	AttemptID     string                    `json:"attemptId"`
	InteractionID string                    `json:"interactionId"`
	QueueID       string                    `json:"queueId"`
	Revision      int64                     `json:"revision"`
	State         string                    `json:"state"`
	Dispositions  []routing.Disposition     `json:"dispositions"`
	CallLater     *callbackCallLaterOptions `json:"callLater,omitempty"`
}

type agentCompletionRequest struct {
	ID            string `json:"id"`
	AttemptID     string `json:"attemptId,omitempty"`
	Revision      int64  `json:"revision"`
	RequestID     string `json:"requestId"`
	DispositionID string `json:"dispositionId"`
}

type callbackPhysicalCompletionReceipt struct {
	Outcome       string               `json:"outcome"`
	InteractionID string               `json:"interactionId"`
	Revision      int64                `json:"revision"`
	CompletedAt   time.Time            `json:"completedAt"`
	Disposition   *routing.Disposition `json:"disposition,omitempty"`
}

func (app *application) completeCallbackPhysicalWrap(r *http.Request, owner identity.Session, input agentCompletionRequest) (any, error) {
	if !app.callbackPhysicalCompletionAvailable(owner.TenantID) {
		return nil, routing.ErrNotFound
	}
	if r.Host != app.host || r.Header.Get("Origin") != app.origin || len(r.Header.Values("Origin")) != 1 {
		return nil, errAccess
	}
	if !voicewire.IsUUID(owner.TenantID) {
		return nil, errAccess
	}
	if !voicewire.IsUUID(input.AttemptID) || !voicewire.IsUUID(input.RequestID) || input.Revision < 1 ||
		input.Revision == 1<<63-1 || len(input.DispositionID) > 100 {
		return nil, errInput
	}
	ctx, stop := context.WithTimeout(r.Context(), 3*time.Second)
	defer stop()
	tx, err := beginCallbackStationServiceTransaction(ctx, app.routingDB, "v2_routing")
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// The definer's tenant setting ends when it returns. The deferred
	// reservation check runs at COMMIT as the original routing login.
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, owner.TenantID); err != nil {
		return nil, err
	}
	fingerprint := sha256.Sum256([]byte(tokenFrom(r)))
	result, err := app.writeCallbackPhysicalCompletion(ctx, tx, owner, input, fingerprint)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	snapshot, err := app.router.Agent(ctx, owner.TenantID, owner.UserID)
	if err != nil {
		return nil, err
	}
	return struct {
		routing.AgentSnapshot
		CallbackCompletion callbackPhysicalCompletionReceipt `json:"callbackCompletion"`
	}{AgentSnapshot: snapshot, CallbackCompletion: result}, nil
}

func (app *application) writeCallbackPhysicalCompletion(ctx context.Context, tx *sql.Tx, owner identity.Session, input agentCompletionRequest,
	fingerprint [sha256.Size]byte) (callbackPhysicalCompletionReceipt, error) {
	var result callbackPhysicalCompletionReceipt
	var interaction, choice, label sql.NullString
	var revision sql.NullInt64
	var completed sql.NullTime
	query := `SELECT outcome,interaction_id,revision,completed_at,disposition_id,disposition_label
		FROM v2_voice.pilot_complete_callback_physical_wrap_up($1,$2,$3,$4,$5,$6,$7,$8)`
	args := []any{owner.TenantID, owner.UserID, input.AttemptID, input.ID, input.Revision, fingerprint[:], input.RequestID,
		sql.NullString{String: input.DispositionID, Valid: input.DispositionID != ""}}
	if app.privateCallbackFor(owner.TenantID) {
		query = `SELECT outcome,interaction_id,revision,completed_at,disposition_id,disposition_label
			FROM v2_voice.complete_private_callback($1,$2,$3,$4,$5,$6,$7,$8)`
	} else if app.callbackPhysicalOwner != nil {
		query = `SELECT outcome,interaction_id,revision,completed_at,disposition_id,disposition_label
		FROM v2_voice.installed_complete_callback_physical_wrap_up($1,$9,$2,$3,$4,$5,$6,$7,$8)`
		args = append(args, app.callbackPhysicalOwner.runtime)
	}
	err := tx.QueryRowContext(ctx, query, args...).Scan(
		&result.Outcome, &interaction, &revision, &completed, &choice, &label)
	if errors.Is(err, sql.ErrNoRows) {
		return result, routing.ErrNotFound
	}
	if err != nil {
		return result, err
	}
	if result.Outcome == "conflict" && !interaction.Valid && !revision.Valid && !completed.Valid && !choice.Valid && !label.Valid {
		return result, routing.ErrConflict
	}
	if (result.Outcome != "stored" && result.Outcome != "replayed") || !interaction.Valid || interaction.String != input.ID ||
		!revision.Valid || revision.Int64 != input.Revision+1 || !completed.Valid || !validCallbackStationServiceTime(completed.Time.UTC()) ||
		choice.Valid != (input.DispositionID != "") || choice.Valid != label.Valid ||
		(choice.Valid && (choice.String != input.DispositionID || label.String == "")) {
		return result, errors.New("invalid physical callback completion receipt")
	}
	result.InteractionID, result.Revision, result.CompletedAt = interaction.String, revision.Int64, completed.Time.UTC()
	if choice.Valid {
		result.Disposition = &routing.Disposition{ID: choice.String, Label: label.String}
	}
	return result, nil
}

func (app *application) readCallbackPhysicalWrap(r *http.Request, owner identity.Session) (*callbackPhysicalWrapView, error) {
	ctx, stop := context.WithTimeout(r.Context(), 3*time.Second)
	defer stop()
	tx, err := beginCallbackStationServiceTransaction(ctx, app.routingDB, "v2_routing")
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	fingerprint := sha256.Sum256([]byte(tokenFrom(r)))
	var result callbackPhysicalWrapView
	var options []byte
	query := `SELECT attempt_id,interaction_id,queue_id,revision,state,dispositions
		FROM v2_voice.pilot_read_callback_physical_wrap_up($1,$2,NULL,$3)`
	args := []any{owner.TenantID, owner.UserID, fingerprint[:]}
	if app.privateCallbackFor(owner.TenantID) {
		query = `SELECT attempt_id,interaction_id,queue_id,revision,state,dispositions
			FROM v2_voice.read_private_callback($1,$2,$3)`
	} else if app.callbackPhysicalOwner != nil {
		query = `SELECT attempt_id,interaction_id,queue_id,revision,state,dispositions
		FROM v2_voice.installed_read_callback_physical_wrap_up($1,$4,$2,$3)`
		args = append(args, app.callbackPhysicalOwner.runtime)
	}
	err = tx.QueryRowContext(ctx, query, args...).Scan(
		&result.AttemptID, &result.InteractionID, &result.QueueID, &result.Revision, &result.State, &options)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if result.State != "callback_wrap_up" || result.Revision < 1 || !voicewire.IsUUID(result.AttemptID) ||
		!voicewire.IsUUID(result.InteractionID) || !voicewire.IsUUID(result.QueueID) ||
		!wirejson.Decode(options, &result.Dispositions) || result.Dispositions == nil || len(result.Dispositions) > 100 {
		return nil, errors.New("invalid physical callback Wrap projection")
	}
	for _, option := range result.Dispositions {
		if option.ID == "" || option.Label == "" {
			return nil, errors.New("invalid physical callback disposition option")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &result, nil
}
