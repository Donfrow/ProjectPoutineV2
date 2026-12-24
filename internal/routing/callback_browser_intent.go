package routing

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"projectpoutinev2/internal/voicewire"
)

type CallbackBrowserMetadata struct {
	Revision  int64  `json:"revision"`
	RequestID string `json:"requestId,omitempty"`
}

type CallbackBrowserRequest struct {
	AttemptID     string `json:"attemptId"`
	InteractionID string `json:"interactionId"`
	RequestID     string `json:"requestId"`
	Revision      int64  `json:"revision"`
}

type CallbackBrowserIntent struct {
	AttemptID     string    `json:"attemptId"`
	InteractionID string    `json:"interactionId"`
	RequestID     string    `json:"requestId"`
	Revision      int64     `json:"revision"`
	Deadline      time.Time `json:"deadline"`
	State         string    `json:"state"`
	Fresh         bool      `json:"-"`
}

const callbackBrowserStartFresh = "start-fresh"

// WithPromotedCallbackBrowserIntents confines browser actions on the returned
// store to reservations with scoped Station promotion authority.
func (s *Store) WithPromotedCallbackBrowserIntents() *Store {
	configured := *s
	configured.promotedBrowserIntents = true
	return &configured
}

func (s *Store) WithPrivateCallbackBrowserIntents() *Store {
	configured := *s
	configured.privateBrowserIntents = true
	return &configured
}

func (request CallbackBrowserRequest) valid() bool {
	return voicewire.IsUUID(request.AttemptID) && voicewire.IsUUID(request.InteractionID) &&
		voicewire.IsUUID(request.RequestID) && request.Revision > 0
}

// CallbackBrowserMetadata reports eligibility for the exact owner's reservation.
func (s *Store) CallbackBrowserMetadata(ctx context.Context, tenant, agent, attempt string, session [32]byte) (*CallbackBrowserMetadata, error) {
	record, err := s.callbackBrowserIntent(ctx, tenant, agent, "metadata", CallbackBrowserRequest{AttemptID: attempt}, nil, session)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if record.result != "metadata" || !record.revision.Valid || record.revision.Int64 < 1 ||
		(record.request.Valid && !voicewire.IsUUID(record.request.String)) {
		return nil, errors.New("unexpected callback browser metadata")
	}
	return &CallbackBrowserMetadata{Revision: record.revision.Int64, RequestID: record.request.String}, nil
}

// StartCallbackBrowser stores only the digest of the exact validated offer.
// Fresh is reported only for a new, committed insert.
func (s *Store) StartCallbackBrowser(ctx context.Context, tenant, agent string, request CallbackBrowserRequest,
	digest [32]byte, session [32]byte) (CallbackBrowserIntent, error) {
	if !request.valid() || digest == ([32]byte{}) {
		return CallbackBrowserIntent{}, ErrNotFound
	}
	record, err := s.callbackBrowserIntent(ctx, tenant, agent, callbackBrowserStartFresh, request, digest[:], session)
	return record.pending(request, err, true)
}

// PollCallbackBrowser checks the original request against the current reservation.
func (s *Store) PollCallbackBrowser(ctx context.Context, tenant, agent string, request CallbackBrowserRequest,
	session [32]byte) (CallbackBrowserIntent, error) {
	if !request.valid() {
		return CallbackBrowserIntent{}, ErrNotFound
	}
	record, err := s.callbackBrowserIntent(ctx, tenant, agent, "poll", request, nil, session)
	return record.pending(request, err, false)
}

type callbackBrowserRecord struct {
	result      string
	interaction sql.NullString
	revision    sql.NullInt64
	request     sql.NullString
	deadline    sql.NullTime
}

func (r callbackBrowserRecord) pending(request CallbackBrowserRequest, err error, start bool) (CallbackBrowserIntent, error) {
	if err != nil {
		return CallbackBrowserIntent{}, err
	}
	validResult := r.result == "pending"
	if start {
		validResult = r.result == "stored" || r.result == "replayed"
	}
	if !validResult || !r.interaction.Valid || r.interaction.String != request.InteractionID ||
		!r.revision.Valid || r.revision.Int64 != request.Revision || !r.request.Valid || r.request.String != request.RequestID ||
		!r.deadline.Valid || r.deadline.Time.IsZero() {
		return CallbackBrowserIntent{}, errors.New("unexpected callback browser intent receipt")
	}
	return CallbackBrowserIntent{AttemptID: request.AttemptID, InteractionID: request.InteractionID, RequestID: request.RequestID,
		Revision: request.Revision, Deadline: r.deadline.Time.UTC(), State: "pending", Fresh: start && r.result == "stored"}, nil
}

func (s *Store) callbackBrowserIntent(ctx context.Context, tenant, agent, action string, request CallbackBrowserRequest,
	digest []byte, session [32]byte) (callbackBrowserRecord, error) {
	if !voicewire.IsUUID(agent) || !voicewire.IsUUID(request.AttemptID) || session == ([32]byte{}) {
		return callbackBrowserRecord{}, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (callbackBrowserRecord, error) {
		if action == callbackBrowserStartFresh {
			if _, err := tx.ExecContext(ctx, `SET LOCAL synchronous_commit=on`); err != nil {
				return callbackBrowserRecord{}, err
			}
		}
		if err := RequireAgentSession(ctx, tx, tenant, agent, session); err != nil {
			return callbackBrowserRecord{}, err
		}
		var interaction, revision, requestID any
		if action != "metadata" {
			interaction, revision, requestID = request.InteractionID, request.Revision, request.RequestID
		}
		var record callbackBrowserRecord
		query := `SELECT result,interaction_id,revision,request_id,deadline
			FROM v2_voice.callback_browser_intent($1,$2,$3,$4,$5,$6,$7,$8,$9)`
		if s.privateBrowserIntents {
			query = `SELECT result,interaction_id,revision,request_id,deadline
				FROM v2_voice.private_browser_intent($1,$2,$3,$4,$5,$6,$7,$8,$9)`
		} else if s.promotedBrowserIntents {
			query = `SELECT result,interaction_id,revision,request_id,deadline
				FROM v2_voice.pilot_callback_browser_intent($1,$2,$3,$4,$5,$6,$7,$8,$9)`
		}
		err := tx.QueryRowContext(ctx, query,
			action, tenant, agent, request.AttemptID, session[:], interaction, revision, requestID, digest).
			Scan(&record.result, &record.interaction, &record.revision, &record.request, &record.deadline)
		if errors.Is(err, sql.ErrNoRows) {
			return callbackBrowserRecord{}, ErrNotFound
		}
		if err == nil && record.result == "conflict" {
			return callbackBrowserRecord{}, ErrConflict
		}
		return record, err
	})
}
