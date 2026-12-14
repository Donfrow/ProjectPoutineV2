//go:build linux && amd64 && callbackstationqa

package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/callbackstationqa"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

const (
	stationEndOwnerRole  = "v2_callback_end_owner_qa"
	stationEndWorkerRole = "v2_callback_end_worker_qa"
	stationEndDuration   = 15 * time.Second
)

type stationDurableEnd struct {
	owner, worker *sql.DB
	wake          chan stationEndReceipt
}

type stationEndReceipt struct {
	State       string    `json:"state"`
	RequestID   string    `json:"requestId"`
	RequestedAt time.Time `json:"requestedAt"`
	Deadline    time.Time `json:"stopDeadline"`
}

type stationEndInput struct {
	AttemptID     string `json:"attemptId"`
	InteractionID string `json:"interactionId"`
	Revision      int64  `json:"revision"`
	RequestID     string `json:"requestId"`
}

func openStationDurableEnd(ctx context.Context) (*stationDurableEnd, error) {
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	ownerPassword := os.Getenv("V2_CALLBACK_DURABLE_END_OWNER_PASSWORD")
	workerPassword := os.Getenv("V2_CALLBACK_DURABLE_END_WORKER_PASSWORD")
	if err != nil || config.User != "station_qa" || config.Host != "127.0.0.1" || config.Port != 5439 ||
		config.Database != "ppv2_offer_qa_browser_station" || !isPrivateReceiptPassword(ownerPassword) ||
		!isPrivateReceiptPassword(workerPassword) || ownerPassword == workerPassword ||
		ownerPassword == config.Password || workerPassword == config.Password {
		return nil, errors.New("native callback End requires independent disposable database credentials")
	}
	delete(config.RuntimeParams, "role")
	open := func(role, password string) (*sql.DB, error) {
		login := config.Copy()
		login.User, login.Password = role, password
		db := stdlib.OpenDB(*login)
		db.SetMaxOpenConns(1)
		var authenticated, effective, database string
		if err := db.QueryRowContext(ctx, `SELECT session_user,current_user,current_database()`).Scan(&authenticated, &effective, &database); err != nil || authenticated != role || effective != role || database != config.Database {
			_ = db.Close()
			return nil, errors.New("native callback End database login was refused")
		}
		return db, nil
	}
	owner, err := open(stationEndOwnerRole, ownerPassword)
	if err != nil {
		return nil, err
	}
	worker, err := open(stationEndWorkerRole, workerPassword)
	if err != nil {
		_ = owner.Close()
		return nil, err
	}
	return &stationDurableEnd{owner: owner, worker: worker, wake: make(chan stationEndReceipt, 1)}, nil
}

func (end *stationDurableEnd) close() {
	_ = end.owner.Close()
	_ = end.worker.Close()
}

func (fixture *stationQAFixture) registerNativeEnd(ctx context.Context, scope callbackstationqa.BridgeScope) error {
	if fixture.scope.RuntimeID != fixture.native.RuntimeID() || !voicewire.IsUUID(fixture.scope.RuntimeID) ||
		fixture.scope.SwitchCore != fixture.native.Boot() || fixture.scope.AdapterBoot != scope.Generation || scope.Attempt != fixture.attempt {
		return errors.New("native End authorization lacks the exact runtime and attempt")
	}
	_, err := routing.InTenant(ctx, fixture.db, fixture.tenant, func(tx *sql.Tx) (struct{}, error) {
		owner, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.callback_end_owner_pilot_registry
			(role_oid,tenant_id,agent_id,attempt_id,enabled,not_before,not_after)
			SELECT oid,$1,$2,$3,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute'
			FROM pg_catalog.pg_roles WHERE rolname=$4`, fixture.tenant, fixture.agent, scope.Attempt, stationEndOwnerRole)
		if err != nil {
			return struct{}{}, err
		}
		worker, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.callback_end_worker_pilot_registry
			(role_oid,tenant_id,attempt_id,runtime_id,adapter_boot,switch_core,observation_id,enabled,not_before,not_after)
			SELECT oid,$1,$2,$3,$4,$5,$6,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute'
			FROM pg_catalog.pg_roles WHERE rolname=$7`, fixture.tenant, scope.Attempt, fixture.scope.RuntimeID,
			fixture.scope.AdapterBoot, fixture.scope.SwitchCore, fixture.scope.ObservationID, stationEndWorkerRole)
		if err != nil {
			return struct{}{}, err
		}
		a, ownerErr := owner.RowsAffected()
		b, workerErr := worker.RowsAffected()
		if ownerErr != nil || workerErr != nil || a != 1 || b != 1 {
			return struct{}{}, errors.New("native End did not register one owner and one worker grant")
		}
		return struct{}{}, nil
	})
	if err != nil {
		return errors.New("could not register the exact native End authorities")
	}
	return nil
}

func (fixture *stationQAFixture) requestNativeEnd(w http.ResponseWriter, r *http.Request, agent identity.Session) {
	var input stationEndInput
	if !decodeBounded(w, r, &input, 512) {
		return
	}
	if !voicewire.IsUUID(input.AttemptID) || !voicewire.IsUUID(input.InteractionID) || !voicewire.IsUUID(input.RequestID) || input.Revision <= 0 {
		writeError(w, errInput)
		return
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if !fixture.owns(r, agent) || input.AttemptID != fixture.attempt {
		writeError(w, routing.ErrNotFound)
		return
	}
	switch fixture.state {
	case "active", "ending", "held", "wrap_up", "settled", "proof_lost":
	default:
		writeError(w, routing.ErrConflict)
		return
	}
	end := fixture.joined.durableEnd
	receipt, err := end.request(r.Context(), fixture.tenant, fixture.agent, fixture.session, input)
	if err != nil {
		writeError(w, err)
		return
	}
	if fixture.state == "active" {
		// A replay can recover an intent whose original transaction result was
		// ambiguous before the first worker wake. Only this state sends a wake.
		end.wake <- receipt
		fixture.state = "ending"
		fmt.Println("CALLBACK_STATION_NATIVE_END durable_owner_intent_committed_before_worker_wake")
	}
	write(w, http.StatusOK, receipt)
}

func (end *stationDurableEnd) request(ctx context.Context, tenant, agent string, session [32]byte, input stationEndInput) (stationEndReceipt, error) {
	tx, err := beginStationEndTransaction(ctx, end.owner)
	if err != nil {
		return stationEndReceipt{}, err
	}
	defer tx.Rollback()
	var result stationEndReceipt
	var outcome string
	err = tx.QueryRowContext(ctx, `SELECT request_id,requested_at,stop_deadline,outcome FROM
		v2_voice.pilot_request_callback_end($1,$2,$3,$4,$5,$6,$7)`, tenant, agent, input.AttemptID, input.InteractionID,
		input.Revision, input.RequestID, session[:]).Scan(&result.RequestID, &result.RequestedAt, &result.Deadline, &outcome)
	if errors.Is(err, sql.ErrNoRows) {
		return stationEndReceipt{}, routing.ErrConflict
	}
	if err != nil || result.RequestID != input.RequestID || (outcome != "stored" && outcome != "replayed") ||
		result.RequestedAt.IsZero() || result.Deadline.Sub(result.RequestedAt) != stationEndDuration {
		return stationEndReceipt{}, errors.New("native End owner receipt was unavailable")
	}
	if err := tx.Commit(); err != nil {
		return stationEndReceipt{}, errors.New("native End owner transaction was unconfirmed")
	}
	result.State = "ending"
	result.RequestedAt, result.Deadline = result.RequestedAt.UTC(), result.Deadline.UTC()
	return result, nil
}

func (fixture *stationQAFixture) dispatchNativeEnd(ctx context.Context, scope callbackstationqa.BridgeScope, bridge callbackstationqa.NativeFact, receipt stationEndReceipt) error {
	tx, err := beginStationEndTransaction(ctx, fixture.joined.durableEnd.worker)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var request, binding, station, recipient string
	var sequence int64
	var deadline, claimed time.Time
	var digest []byte
	err = tx.QueryRowContext(ctx, `SELECT request_id,binding_id,station_channel,recipient_channel,bridge_seq,stop_deadline,claimed_at,token_digest FROM
		v2_voice.pilot_claim_callback_end($1,$2,$3,$4,$5,$6,$7)`, fixture.tenant, scope.Attempt, receipt.RequestID,
		fixture.scope.RuntimeID, scope.Generation, fixture.scope.SwitchCore, fixture.scope.ObservationID).
		Scan(&request, &binding, &station, &recipient, &sequence, &deadline, &claimed, &digest)
	if err != nil || request != receipt.RequestID || binding != fixture.binding || station != scope.Station || recipient != scope.Recipient ||
		sequence != bridge.Sequence || !bytes.Equal(digest, scope.Digest[:]) || !deadline.Equal(receipt.Deadline) ||
		receipt.RequestedAt.Before(bridge.At) || claimed.Before(receipt.RequestedAt) || !claimed.Before(deadline) {
		return errors.New("native End worker command did not match the exact durable pickup and stop intent")
	}
	if err := tx.Commit(); err != nil {
		return errors.New("native End worker claim commit was unconfirmed")
	}
	fmt.Println("CALLBACK_STATION_NATIVE_END exact_worker_claim_committed_before_dispatch")
	stop, cancel := context.WithDeadline(ctx, receipt.Deadline)
	defer cancel()
	if err := fixture.native.CommittedEnd(stop, scope, request, receipt.RequestedAt, receipt.Deadline); err != nil {
		return errors.New("native End command outcome was unconfirmed")
	}
	fmt.Println("CALLBACK_STATION_NATIVE_END exact_native_commit_confirmed")
	return nil
}

func beginStationEndTransaction(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, errors.New("could not start the native End transaction")
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL synchronous_commit=on`); err != nil {
		_ = tx.Rollback()
		return nil, errors.New("could not request durable native End commit")
	}
	return tx, nil
}

func (fixture *stationQAFixture) confirmNativeEndPeers(ctx context.Context, child *stationRecipientChild, scope callbackstationqa.RecipientMessage) error {
	if _, err := child.expect(ctx, "closed", scope); err != nil {
		return err
	}
	if err := child.wait(); err != nil {
		return errors.New("recipient child did not terminate successfully")
	}
	deadline := time.Now().Add(4 * time.Second)
	if cutoff, bounded := ctx.Deadline(); bounded {
		deadline = earlierStationDeadline(deadline, cutoff)
	}
	if err := fixture.expectAdapter("remote_closed", deadline); err != nil {
		return errors.New("protected browser adapter did not confirm its remote SIP closure")
	}
	fmt.Println("CALLBACK_STATION_NATIVE_END both_exact_sip_peer_closures_confirmed")
	return nil
}

func (fixture *stationQAFixture) verifyNativeEnd(ctx context.Context) error {
	var exact bool
	err := fixture.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT FROM v2_voice.callback_end_pilot_intents e JOIN v2_voice.callback_joined_attempts j USING(tenant_id,attempt_id)
		WHERE e.tenant_id=$1 AND e.attempt_id=$2 AND e.claimed_at>=e.requested_at AND e.claimed_at<e.stop_deadline
		AND e.runtime_id=$3 AND e.adapter_boot=$4 AND e.switch_core=$5 AND e.observation_id=$6
		AND e.station_channel=j.station_leg AND e.recipient_channel=j.recipient_leg AND e.bridge_seq=j.bridge_seq)`,
		fixture.tenant, fixture.attempt, fixture.scope.RuntimeID, fixture.scope.AdapterBoot, fixture.scope.SwitchCore, fixture.scope.ObservationID).Scan(&exact)
	if err != nil || !exact {
		return errors.New("browser native End did not preserve its one-use claim on the exact joined pair")
	}
	return nil
}
