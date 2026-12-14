package routing

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"projectpoutinev2/internal/voicewire"
)

// CallbackStationScope identifies the disposable backend that could hold a
// station claim. Only the isolated fixture may establish that authority.
type CallbackStationScope struct {
	RuntimeID     string
	AdapterBoot   string
	SwitchCore    string
	ObservationID string
}

// CallbackStationProof is received from trusted fixture code, never an Agent.
type CallbackStationProof struct {
	Scope       CallbackStationScope
	Kind        string
	StationLeg  string
	TokenDigest [32]byte
	At          time.Time
}

type CallbackStationClaim struct {
	AttemptID      string
	Scope          CallbackStationScope
	Deadline       time.Time
	IssuedAt       time.Time
	StopReason     string
	SettlementKind string
	StationLeg     string
	SettledAt      *time.Time
	EvidenceAt     *time.Time
}

const callbackStationClaimFields = `attempt_id,runtime_id,adapter_boot,switch_core,observation_id,deadline,issued_at,
	coalesce(stop_reason,''),coalesce(settlement_kind,''),coalesce(station_leg::text,''),settled_at,evidence_at`

const maxCallbackStationGenerations = 8

func (scope CallbackStationScope) valid() bool {
	return voicewire.IsUUID(scope.RuntimeID) && voicewire.IsUUID(scope.AdapterBoot) &&
		voicewire.IsUUID(scope.SwitchCore) && voicewire.IsUUID(scope.ObservationID)
}

func scanCallbackStationClaim(row scanner) (CallbackStationClaim, error) {
	var result CallbackStationClaim
	var settled, evidence sql.NullTime
	err := row.Scan(&result.AttemptID, &result.Scope.RuntimeID, &result.Scope.AdapterBoot, &result.Scope.SwitchCore,
		&result.Scope.ObservationID, &result.Deadline, &result.IssuedAt, &result.StopReason,
		&result.SettlementKind, &result.StationLeg, &settled, &evidence)
	result.Deadline = result.Deadline.UTC()
	result.IssuedAt = result.IssuedAt.UTC()
	if settled.Valid {
		instant := settled.Time.UTC()
		result.SettledAt = &instant
	}
	if evidence.Valid {
		instant := evidence.Time.UTC()
		result.EvidenceAt = &instant
	}
	return result, err
}

// ClaimCallbackStation only persists the one-shot fixture claim. The ordinary
// routing database role cannot issue it, and no product handler calls it.
func (s *Store) ClaimCallbackStation(ctx context.Context, tenant, agent, attempt string, session [32]byte,
	scope CallbackStationScope, digest [32]byte) (CallbackStationClaim, error) {
	if !voicewire.IsUUID(agent) || !voicewire.IsUUID(attempt) || !scope.valid() || digest == ([32]byte{}) {
		return CallbackStationClaim{}, ErrConflict
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (CallbackStationClaim, error) {
		if err := RequireAgentSession(ctx, tx, tenant, agent, session); err != nil {
			return CallbackStationClaim{}, err
		}
		var owned bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_voice.callback_reservations
			WHERE tenant_id=$1 AND attempt_id=$2 AND agent_id=$3 AND session_hash=$4)`,
			tenant, attempt, agent, session[:]).Scan(&owned); err != nil {
			return CallbackStationClaim{}, err
		}
		if !owned {
			return CallbackStationClaim{}, ErrNotFound
		}
		result, err := scanCallbackStationClaim(tx.QueryRowContext(ctx, `WITH eligible AS (
			SELECT r.tenant_id,r.attempt_id,r.binding,r.queue_id,r.deadline,
			       v.runtime_id,v.adapter_boot,v.switch_core,v.observation_id
			FROM v2_voice.callback_reservations r
			JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
			JOIN v2_voice.callback_requests q ON q.tenant_id=r.tenant_id AND q.callback_task=r.interaction_id
			  AND q.binding=r.binding AND q.queue_id=r.queue_id
			JOIN v2_voice.bindings b ON b.tenant_id=r.tenant_id AND b.generation=r.binding AND b.queue_id=r.queue_id
			JOIN v2_routing.queue_members m ON m.tenant_id=r.tenant_id AND m.queue_id=r.queue_id AND m.agent_id=r.agent_id
			JOIN v2_identity.users u ON u.tenant_id=r.tenant_id AND u.id=r.agent_id
			JOIN v2_routing.agent_state a ON a.tenant_id=r.tenant_id AND a.agent_id=r.agent_id
			JOIN v2_voice.callback_station_runtimes v ON v.tenant_id=r.tenant_id AND v.binding=r.binding AND v.queue_id=r.queue_id
			JOIN v2_voice.observations o ON o.tenant_id=v.tenant_id AND o.binding=v.binding AND o.id=v.observation_id
			WHERE r.tenant_id=$1 AND r.attempt_id=$2 AND r.agent_id=$3 AND r.session_hash=$4 AND r.state='reserved'
			  AND i.state='callback_reserved' AND i.assigned_agent_id=r.agent_id AND i.revision=r.offer_revision+1
			  AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
			  AND u.active AND u.role='agent' AND a.available
			  AND v.runtime_id=$5 AND v.adapter_boot=$6 AND v.switch_core=$7 AND v.observation_id=$8
			  AND v.retired_at IS NULL AND v.drained_at IS NULL AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
			  AND (SELECT count(*) FROM (
			    SELECT 1 FROM v2_voice.callback_station_runtimes previous
			    WHERE previous.tenant_id=r.tenant_id AND previous.binding=r.binding LIMIT $10+1
			  ) bounded)<=$10
			  AND `+callbackOfferLive+`
			FOR SHARE OF b,m,u,a,v,o
		), issued AS MATERIALIZED (
			SELECT eligible.*,clock_timestamp() AS issued_at FROM eligible
		) INSERT INTO v2_voice.callback_station_claims
			(tenant_id,attempt_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,token_digest,deadline,issued_at)
		SELECT tenant_id,attempt_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,$9,deadline,issued_at
		FROM issued WHERE issued_at<deadline ON CONFLICT DO NOTHING
		RETURNING `+callbackStationClaimFields, tenant, attempt, agent, session[:], scope.RuntimeID, scope.AdapterBoot,
			scope.SwitchCore, scope.ObservationID, digest[:], maxCallbackStationGenerations))
		if errors.Is(err, sql.ErrNoRows) {
			return CallbackStationClaim{}, ErrConflict
		}
		return result, err
	})
}

// SettleCallbackStation records proof and releases the exact Agent reservation
// in the same tenant transaction. It accepts no claims about an absent leg.
func (s *Store) SettleCallbackStation(ctx context.Context, tenant, attempt string, proof CallbackStationProof) (CallbackStationClaim, error) {
	if !validCallbackStationSettlement(attempt, proof) {
		return CallbackStationClaim{}, ErrConflict
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (CallbackStationClaim, error) {
		return settleCallbackStation(ctx, tx, tenant, attempt, proof, unjoinedStationRecovery)
	})
}

func validCallbackStationSettlement(attempt string, proof CallbackStationProof) bool {
	terminal := proof.Kind == "station-terminal" && voicewire.IsUUID(proof.StationLeg)
	drained := proof.Kind == "runtime-drained" && proof.StationLeg == ""
	return voicewire.IsUUID(attempt) && proof.Scope.valid() && (terminal || drained) &&
		!proof.At.IsZero() && proof.TokenDigest != ([32]byte{})
}

// SettleCallbackStationRuntimeDrainInTx reuses the routing settlement and
// capacity transition in the trusted transaction recording the native drain.
// The caller must hold the transaction-scoped tenant fence and commit all work
// only if this returns success.
func SettleCallbackStationRuntimeDrainInTx(ctx context.Context, tx *sql.Tx, tenant, attempt string, proof CallbackStationProof) (CallbackStationClaim, error) {
	return settleRuntimeDrainInTx(ctx, tx, tenant, attempt, proof, unjoinedStationRecovery)
}

// SettleExpiredUnbridgedCallbackTransferInTx is for an operator's fenced
// transaction after authenticated native retirement. The operator must match
// the original custody and verify that no bridge authority or spend exists.
// The immutable joined attempt remains available for audit.
func SettleExpiredUnbridgedCallbackTransferInTx(ctx context.Context, tx *sql.Tx, tenant, attempt string, proof CallbackStationProof) (CallbackStationClaim, error) {
	return settleRuntimeDrainInTx(ctx, tx, tenant, attempt, proof, unbridgedTransferRecovery)
}

type stationRecoveryPhase uint8

const (
	unjoinedStationRecovery stationRecoveryPhase = iota
	unbridgedTransferRecovery
	bridgedLocalFixtureRecovery
)

// SettleExpiredBridgedLocalFixtureInTx resolves one exact retired synthetic
// callback. Its native Bridge evidence remains available for audit.
func SettleExpiredBridgedLocalFixtureInTx(ctx context.Context, tx *sql.Tx, tenant, attempt string, proof CallbackStationProof) (CallbackStationClaim, error) {
	if tenant != "7ce5d4e3-ef75-43ca-bb3d-4f1f38e6c791" || attempt != "8a3e23a6-d712-47bd-97c4-426d7bb2f5fd" {
		return CallbackStationClaim{}, ErrConflict
	}
	return settleRuntimeDrainInTx(ctx, tx, tenant, attempt, proof, bridgedLocalFixtureRecovery)
}

// SettleExpiredReciprocalFixtureInTx resolves one exact diagnostic callback
// whose three authenticated witnesses never reached Pickup projection.
func SettleExpiredReciprocalFixtureInTx(ctx context.Context, tx *sql.Tx, tenant, attempt string, proof CallbackStationProof) (CallbackStationClaim, error) {
	if tenant != "a5842a37-8976-43c3-958a-863b1cfdba86" || attempt != "04d1072d-5605-49b3-9dcf-93a4c35f8447" {
		return CallbackStationClaim{}, ErrConflict
	}
	return settleRuntimeDrainInTx(ctx, tx, tenant, attempt, proof, bridgedLocalFixtureRecovery)
}

func settleRuntimeDrainInTx(ctx context.Context, tx *sql.Tx, tenant, attempt string, proof CallbackStationProof, phase stationRecoveryPhase) (CallbackStationClaim, error) {
	if !voicewire.IsUUID(tenant) || proof.Kind != "runtime-drained" || !validCallbackStationSettlement(attempt, proof) {
		return CallbackStationClaim{}, ErrConflict
	}
	var activeTenant string
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(current_setting('app.current_tenant',true),'')`).Scan(&activeTenant); err != nil {
		return CallbackStationClaim{}, err
	}
	if activeTenant != tenant {
		return CallbackStationClaim{}, ErrConflict
	}
	return settleCallbackStation(ctx, tx, tenant, attempt, proof, phase)
}

func settleCallbackStation(ctx context.Context, tx *sql.Tx, tenant, attempt string, proof CallbackStationProof, phase stationRecoveryPhase) (CallbackStationClaim, error) {
	proof.At = proof.At.UTC().Truncate(time.Microsecond)
	scope := proof.Scope
	result, err := scanCallbackStationClaim(tx.QueryRowContext(ctx, `SELECT `+callbackStationClaimFields+`
			FROM v2_voice.callback_station_claims
			WHERE tenant_id=$1 AND attempt_id=$2 AND runtime_id=$3 AND adapter_boot=$4 AND switch_core=$5
			  AND observation_id=$6 AND token_digest=$7 FOR UPDATE`,
		tenant, attempt, scope.RuntimeID, scope.AdapterBoot, scope.SwitchCore, scope.ObservationID, proof.TokenDigest[:]))
	if errors.Is(err, sql.ErrNoRows) {
		return CallbackStationClaim{}, ErrNotFound
	}
	if err != nil {
		return CallbackStationClaim{}, err
	}
	var joined bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_voice.callback_joined_attempts
			WHERE tenant_id=$1 AND attempt_id=$2)`, tenant, attempt).Scan(&joined); err != nil {
		return CallbackStationClaim{}, err
	}
	if joined != (phase != unjoinedStationRecovery) {
		return CallbackStationClaim{}, ErrConflict
	}
	if phase == unbridgedTransferRecovery {
		var expiredUnbridged bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT FROM v2_voice.callback_joined_attempts j
			JOIN v2_voice.callback_custody_execution_grants g USING (tenant_id,attempt_id)
			JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id)=($1,$3)
			WHERE (j.tenant_id,j.attempt_id)=($1,$2) AND g.execute_until<=$4
			  AND v.retired_at=$4 AND v.drained_at=$4
			  AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,
			      j.station_terminal_at,j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0
			  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants b
			                  WHERE (b.tenant_id,b.attempt_id)=(j.tenant_id,j.attempt_id))
			FOR UPDATE OF j,g)`, tenant, attempt, scope.RuntimeID, proof.At).Scan(&expiredUnbridged); err != nil {
			return CallbackStationClaim{}, err
		}
		if !expiredUnbridged || result.StopReason != "expired" {
			return CallbackStationClaim{}, ErrConflict
		}
	}
	if phase == bridgedLocalFixtureRecovery {
		if result.StopReason != "expired" {
			return CallbackStationClaim{}, ErrConflict
		}
		if err := verifyBridgedFixtureDrain(ctx, tx, tenant, attempt, proof); err != nil {
			return CallbackStationClaim{}, err
		}
	}
	if result.SettledAt != nil {
		if result.SettlementKind != proof.Kind || result.StationLeg != proof.StationLeg ||
			result.EvidenceAt == nil || !result.EvidenceAt.Equal(proof.At) {
			return CallbackStationClaim{}, ErrConflict
		}
		return result, nil
	}
	// Classify withdrawal, expiry, or session loss while the claim still
	// holds capacity. Failed proof validation rolls this back with the receipt.
	if err := expireCallbackReservations(ctx, tx, tenant); err != nil {
		return CallbackStationClaim{}, err
	}
	result, err = scanCallbackStationClaim(tx.QueryRowContext(ctx, `WITH times AS MATERIALIZED (SELECT clock_timestamp() AS now)
			UPDATE v2_voice.callback_station_claims c SET settled_at=t.now,settlement_kind=$3,
				station_leg=nullif($4,'')::uuid,evidence_at=$5
			FROM times t WHERE c.tenant_id=$1 AND c.attempt_id=$2 AND c.settled_at IS NULL
			  AND $5::timestamptz BETWEEN c.issued_at AND t.now
			  AND ($3='station-terminal' OR EXISTS (
			    SELECT FROM v2_voice.callback_station_runtimes v
			    WHERE v.tenant_id=c.tenant_id AND v.runtime_id=c.runtime_id AND v.retired_at IS NOT NULL
			      AND v.drained_at=$5 FOR SHARE OF v))
			  AND ($3='runtime-drained' OR NOT EXISTS (
			    SELECT FROM v2_voice.callback_station_claims prior WHERE prior.tenant_id=c.tenant_id
			      AND prior.switch_core=c.switch_core AND prior.station_leg=nullif($4,'')::uuid))
			  AND ($3='runtime-drained' OR NOT EXISTS (
			    SELECT FROM v2_voice.callback_joined_attempts j JOIN v2_voice.callback_station_claims prior USING (tenant_id,attempt_id)
			    WHERE prior.tenant_id=c.tenant_id AND prior.switch_core=c.switch_core
			      AND nullif($4,'')::uuid IN (j.station_leg,j.recipient_leg)))
			RETURNING `+callbackStationClaimFields, tenant, attempt, proof.Kind, proof.StationLeg, proof.At))
	if errors.Is(err, sql.ErrNoRows) {
		return CallbackStationClaim{}, ErrConflict
	}
	if err != nil {
		return CallbackStationClaim{}, err
	}
	if err := releaseCallbackStationClaim(ctx, tx, tenant, attempt); err != nil {
		return CallbackStationClaim{}, err
	}
	return result, nil
}
