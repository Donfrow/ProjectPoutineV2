//go:build linux && amd64 && callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/callbackstationqa"
	"projectpoutinev2/internal/routing"
)

const browserRingingCancelLogin = "v2_callback_ringing_cancel_runtime_qa"

type browserRingingCancel struct {
	fixture   *stationQAFixture
	receiptDB *sql.DB
	settleDB  *sql.DB
	loseProof bool
	ownerStop chan routing.CallbackReservation
}

func openBrowserRingingCancel(ctx context.Context, fixture *stationQAFixture, loseProof bool) (*browserRingingCancel, error) {
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	legacy := os.Getenv("V2_CALLBACK_RECEIPT_INGRESS_PASSWORD")
	settle := os.Getenv("V2_CALLBACK_RINGING_CANCEL_PASSWORD")
	if err != nil || config.User != "station_qa" || config.Host != "127.0.0.1" || config.Port != 5439 ||
		config.Database != "ppv2_offer_qa_browser_station" || !isPrivateReceiptPassword(legacy) ||
		!isPrivateReceiptPassword(settle) || legacy == settle || legacy == config.Password || settle == config.Password {
		return nil, errors.New("ringing Cancel requires distinct restricted browser fixture logins")
	}
	cancel := &browserRingingCancel{fixture: fixture, loseProof: loseProof, ownerStop: make(chan routing.CallbackReservation, 1)}
	for _, role := range []struct {
		name, password string
		db             **sql.DB
	}{
		{"v2_callback_receipt_runtime_qa", legacy, &cancel.receiptDB},
		{browserRingingCancelLogin, settle, &cancel.settleDB},
	} {
		conn := config.Copy()
		conn.User, conn.Password = role.name, role.password
		delete(conn.RuntimeParams, "role")
		*role.db = stdlib.OpenDB(*conn)
		var login string
		if (*role.db).QueryRowContext(ctx, `SELECT session_user`).Scan(&login) != nil || login != role.name {
			cancel.close()
			return nil, errors.New("ringing Cancel could not verify the actual restricted database identity")
		}
	}
	return cancel, nil
}

func (c *browserRingingCancel) close() {
	for _, db := range []*sql.DB{c.receiptDB, c.settleDB} {
		if db != nil {
			_ = db.Close()
		}
	}
}

// Keep the normal Cancel handler and its session checks in control. The
// fixture observes the exact owner's successful held reservation response
// and then independently verifies the durable stop before signing anything.
func (c *browserRingingCancel) observeOwnerCancel(base http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/agent/voice/callback/cancel" || r.Header.Get("Origin") != c.fixture.app.origin {
			base.ServeHTTP(w, r)
			return
		}
		c.fixture.mu.Lock()
		attempt := c.fixture.attempt
		ownerRinging := c.fixture.state == "ringing" && attempt != "" &&
			c.fixture.session == sha256.Sum256([]byte(tokenFrom(r)))
		c.fixture.mu.Unlock()
		if !ownerRinging {
			base.ServeHTTP(w, r)
			return
		}
		recorder := httptest.NewRecorder()
		base.ServeHTTP(recorder, r)
		for key, values := range recorder.Header() {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(recorder.Code)
		if _, err := w.Write(recorder.Body.Bytes()); err != nil || recorder.Code != http.StatusOK {
			return
		}
		var reservation routing.CallbackReservation
		if json.Unmarshal(recorder.Body.Bytes(), &reservation) == nil &&
			reservation.AttemptID == attempt && reservation.State == "reserved" {
			select {
			case c.ownerStop <- reservation:
			default:
			}
		}
	})
}

func (c *browserRingingCancel) connect(
	ctx, setup context.Context, claim routing.CallbackStationClaim, native callbackstationqa.BridgeScope,
	park callbackstationqa.NativeFact, child *stationRecipientChild, message callbackstationqa.RecipientMessage,
) error {
	if err := c.fixture.native.JoinBridge(setup, native); err != nil {
		return err
	}
	request, err := stationJoinedUUID()
	if err != nil {
		return err
	}
	token, err := c.fixture.native.SignCancelUnbridgedRead(native, request)
	if err != nil {
		return err
	}
	witness, err := callbackstationqa.OpenCancelUnbridgedWitness(setup, native, park, request, token)
	if err != nil {
		return err
	}
	defer witness.Close()
	scope := (callbackreceipt.Scope{
		Tenant: c.fixture.tenant, Binding: c.fixture.binding, Observation: c.fixture.scope.ObservationID,
		Runtime: c.fixture.scope.RuntimeID, AdapterBoot: c.fixture.scope.AdapterBoot, SwitchCore: c.fixture.scope.SwitchCore,
		Attempt: native.Attempt, Station: native.Station, Recipient: native.Recipient, TokenDigest: hex.EncodeToString(native.Digest[:]),
		Deadline: native.Deadline, ParkAt: park.At, ParkSequence: uint64(park.Sequence),
	}).Canonical()
	if !scope.Valid() {
		return errors.New("ringing Cancel could not bind the original native receipt scope")
	}
	rank, err := c.readHeld(setup, claim.AttemptID, "")
	if err != nil {
		return fmt.Errorf("snapshot unstopped browser reservation before ringing: %w", err)
	}
	lane, err := c.receiptLane(setup, scope)
	if err != nil {
		return err
	}
	defer lane.close()
	dispatched := make(chan error, 1)
	go func() { dispatched <- c.fixture.native.DispatchRecipientCancel(setup, native) }()
	invite, err := child.expect(setup, "invite", message)
	if err != nil {
		return err
	}
	if !c.fixture.currentClaim(setup, claim) {
		return errors.New("ringing Cancel reservation changed before recipient admission")
	}
	if err := c.fixture.native.AdmitRecipient(setup, native, invite); err != nil {
		return err
	}
	invite.Kind = "admit"
	if err := child.send(invite); err != nil {
		return err
	}
	if _, err := child.expect(setup, "ringing", message); err != nil {
		return err
	}
	if err := witness.AwaitProgress(setup); err != nil {
		return errors.New("ringing Cancel did not receive independent recipient progress")
	}
	c.fixture.setState("ringing", "exact_recipient_ring_progress")
	select {
	case response := <-c.ownerStop:
		if response.InteractionID != rank.interaction || !response.Deadline.Equal(scope.Deadline) {
			return errors.New("browser Cancel response did not identify the original reservation")
		}
	case <-setup.Done():
		return errors.New("original signed-in owner Cancel was not observed while ringing")
	}
	stopped, err := c.readHeld(setup, claim.AttemptID, "cancelled")
	if err != nil || !sameRingingCancelRank(stopped, rank) {
		return errors.New("owner Cancel did not commit its exact first durable stop while retaining capacity")
	}
	notBefore, err := c.grant(setup, scope, request)
	if err != nil {
		return fmt.Errorf("grant exact native ringing Cancel: %w", err)
	}
	c.fixture.setState("ringing_cancel_pending", "exact_owner_cancel_committed_capacity_held")
	first, err := c.fixture.native.CancelUnbridged(setup, native, request)
	if err != nil {
		return err
	}
	if _, err := child.expect(setup, "cancelled", message); err != nil {
		return err
	}
	select {
	case err := <-dispatched:
		if err != nil {
			return err
		}
	case <-setup.Done():
		return errors.New("ringing Cancel originate diagnostic unavailable")
	}
	if err := child.wait(); err != nil {
		return errors.New("ringing Cancel recipient did not confirm its exact SIP termination")
	}
	b, err := witness.AwaitRecipient(ctx)
	if err != nil || b.CancelUTCMicros != first || first < notBefore.UnixMicro() || first >= scope.Deadline.UnixMicro() {
		return errors.New("ringing Cancel did not match fresh exact native recipient evidence")
	}
	c.fixture.mu.Lock()
	ownerRinging := c.fixture.joined.ringingReadAt
	c.fixture.mu.Unlock()
	if ownerRinging.IsZero() || ownerRinging.UnixMicro() >= first {
		return errors.New("the signed-in owner did not observe ringing before native Cancel")
	}
	c.fixture.stopStation(ctx, claim.AttemptID, native.Digest)
	a, err := witness.AwaitStation(ctx)
	if err != nil {
		return errors.New("ringing Cancel did not corroborate exact native Agent termination")
	}
	pair := [2]callbackreceipt.Receipt{
		{Scope: scope, Kind: "recipient_terminal", Leg: scope.Recipient, Sequence: uint64(b.Terminal.Sequence), At: b.Terminal.At},
		{Scope: scope, Kind: "station_terminal", Leg: scope.Station, Sequence: uint64(a.Sequence), At: a.At},
	}
	if !pair[0].Valid() || !pair[1].Valid() || pair[0].Sequence == pair[1].Sequence {
		return errors.New("ringing Cancel independently witnessed receipts were not exact")
	}
	return c.deliverAndSettle(ctx, lane.client, scope, request, first, pair, rank)
}

func (c *browserRingingCancel) readHeld(ctx context.Context, attempt, reason string) (browserRingingRank, error) {
	var rank browserRingingRank
	err := c.fixture.db.QueryRowContext(ctx, `SELECT i.id,i.queue_id,i.callback_source_id,i.enqueued_at,i.revision
		FROM v2_voice.callback_reservations r
		JOIN v2_voice.callback_station_claims claim USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_joined_attempts j USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		WHERE r.tenant_id=$1 AND r.attempt_id=$2 AND r.agent_id=$3 AND r.session_hash=$4 AND r.state='reserved'
		  AND i.state='callback_reserved' AND i.assigned_agent_id=r.agent_id AND i.revision=r.offer_revision+1
		  AND claim.runtime_id=$5 AND claim.settled_at IS NULL AND COALESCE(claim.stop_reason,'')=$6
		  AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL AND j.final_outcome IS NULL`,
		c.fixture.tenant, attempt, c.fixture.agent, c.fixture.session[:], c.fixture.scope.RuntimeID, reason).
		Scan(&rank.interaction, &rank.queue, &rank.source, &rank.enqueued, &rank.reservedRev)
	return rank, err
}

func sameRingingCancelRank(a, b browserRingingRank) bool {
	return a.interaction == b.interaction && a.queue == b.queue && a.source == b.source &&
		a.enqueued.Equal(b.enqueued) && a.reservedRev == b.reservedRev
}

func (c *browserRingingCancel) grant(ctx context.Context, scope callbackreceipt.Scope, request string) (time.Time, error) {
	var notBefore time.Time
	err := c.fixture.db.QueryRowContext(ctx, `INSERT INTO v2_voice.callback_ringing_cancel_pilot_registry
		(role_oid,tenant_id,attempt_id,request_id,enabled,not_before,not_after)
		SELECT oid,$1,$2,$3,true,clock_timestamp(),clock_timestamp()+interval '30 seconds'
		FROM pg_roles WHERE rolname=$4 RETURNING not_before`, scope.Tenant, scope.Attempt, request,
		browserRingingCancelLogin).Scan(&notBefore)
	return notBefore, err
}

type ringingCancelReceiptLane struct {
	server *http.Server
	client *http.Client
}

func (lane *ringingCancelReceiptLane) close() {
	lane.client.CloseIdleConnections()
	_ = lane.server.Close()
}

func (c *browserRingingCancel) receiptLane(ctx context.Context, scope callbackreceipt.Scope) (*ringingCancelReceiptLane, error) {
	server, leaf, roots, _, err := issueBrowserRingingPKI()
	if err != nil {
		return nil, err
	}
	fingerprint := sha256.Sum256(leaf.Leaf.Raw)
	grant, err := c.fixture.db.ExecContext(ctx, `INSERT INTO v2_voice.callback_receipt_pilot_registry
		(role_oid,leaf_fingerprint,tenant_id,attempt_id,enabled,not_before,not_after)
		SELECT oid,$1,$2,$3,true,$4,$5 FROM pg_roles WHERE rolname='v2_callback_receipt_runtime_qa'`,
		fingerprint[:], scope.Tenant, scope.Attempt, leaf.Leaf.NotBefore, leaf.Leaf.NotAfter)
	if err != nil {
		return nil, err
	}
	if count, err := grant.RowsAffected(); err != nil || count != 1 {
		return nil, errors.New("ringing Cancel receipt leaf did not bind its exact restricted login")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	client, err := callbackreceipt.NewClient(listener.Addr().String(), leaf, roots)
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	lane := &ringingCancelReceiptLane{client: client, server: &http.Server{
		TLSConfig: callbackreceipt.ServerTLS(server, roots), ReadHeaderTimeout: time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 3 * time.Second, MaxHeaderBytes: 4 << 10,
		Handler: callbackreceipt.NewHandler(c.receiptDB, callbackreceipt.ReceiverName),
	}}
	go func() { _ = lane.server.ServeTLS(listener, "", "") }()
	return lane, nil
}

type browserRingingCancelSettlement struct {
	revision int64
	at       time.Time
	outcome  string
}

func (c *browserRingingCancel) settle(ctx context.Context, scope callbackreceipt.Scope, request string,
	first int64, recipient callbackreceipt.Receipt) (browserRingingCancelSettlement, error) {
	tx, err := c.settleDB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return browserRingingCancelSettlement{}, err
	}
	defer tx.Rollback()
	var result browserRingingCancelSettlement
	err = tx.QueryRowContext(ctx, `SELECT revision,settled_at,outcome
		FROM v2_voice.pilot_settle_cancelled_callback($1,$2,$3,$4,$5,$6)`,
		scope.Tenant, scope.Attempt, request, first, recipient.Sequence, recipient.At).
		Scan(&result.revision, &result.at, &result.outcome)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func (c *browserRingingCancel) deliverAndSettle(ctx context.Context, client *http.Client, scope callbackreceipt.Scope,
	request string, first int64, pair [2]callbackreceipt.Receipt, rank browserRingingRank) error {
	verify, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	want := pair[:]
	if c.loseProof {
		want = pair[:1]
	}
	for _, receipt := range want {
		ack, err := callbackreceipt.Send(verify, client, receipt)
		if err != nil || !ack.Matches(receipt) || ack.Outcome != "stored" {
			return errors.New("ringing Cancel did not commit exact legacy mTLS receipt evidence")
		}
	}
	if err := c.verifyInbox(verify, scope, want); err != nil {
		return err
	}
	result, err := c.settle(verify, scope, request, first, pair[0])
	if c.loseProof {
		if !errors.Is(err, sql.ErrNoRows) {
			return errors.New("ringing Cancel settlement did not deny the deliberately missing Agent receipt")
		}
		held, err := c.readHeld(verify, scope.Attempt, "cancelled")
		if err != nil || !sameRingingCancelRank(held, rank) {
			return errors.New("ringing Cancel proof loss changed the held reservation or original rank")
		}
		if err := c.fixture.assertNoAnswerReservationHeld(verify); err != nil {
			return err
		}
		if err := c.verifyNoCharge(verify, scope); err != nil {
			return err
		}
		fmt.Println("TIMER_BROWSER_RINGING_CANCEL exact_sip_cancel exact_native_both_closed station_receipt_withheld settlement_denied capacity_held")
		c.fixture.setState("ringing_cancel_held", "ringing_cancel_missing_agent_receipt")
		return nil
	}
	if err != nil {
		return fmt.Errorf("settle exact browser ringing Cancel: %w", err)
	}
	if result.outcome != "stored" || result.revision != rank.reservedRev+1 || result.at.Before(pair[0].At) || result.at.Before(pair[1].At) {
		return errors.New("ringing Cancel settlement did not release the exact original revision once")
	}
	if err := c.verifySettled(verify, scope, pair, rank, result); err != nil {
		return err
	}
	replay, err := c.settle(verify, scope, request, first, pair[0])
	if err != nil || replay.outcome != "replayed" || replay.revision != result.revision || !replay.at.Equal(result.at) {
		return errors.New("ringing Cancel historical replay changed the exact committed settlement")
	}
	fmt.Println("TIMER_BROWSER_RINGING_CANCEL exact_sip_cancel exact_native_pair no_attempt_charge original_fifo_unassigned historical_replay")
	c.fixture.setState("ringing_cancelled", "exact_ringing_cancel_requeued")
	return nil
}

func (c *browserRingingCancel) verifyInbox(ctx context.Context, scope callbackreceipt.Scope, want []callbackreceipt.Receipt) error {
	rows, err := c.fixture.db.QueryContext(ctx, `SELECT kind,canonical_body,digest FROM v2_voice.callback_receipt_pilot_inbox
		WHERE tenant_id=$1 AND attempt_id=$2`, scope.Tenant, scope.Attempt)
	if err != nil {
		return err
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var kind string
		var body, digest []byte
		if rows.Scan(&kind, &body, &digest) != nil || seen[kind] {
			return errors.New("ringing Cancel received an unexpected stored receipt")
		}
		for _, receipt := range want {
			if receipt.Kind != kind {
				continue
			}
			expected, err := receipt.CanonicalBody()
			if err != nil || !bytes.Equal(expected, body) || hex.EncodeToString(digest) != receipt.Digest() {
				return errors.New("ringing Cancel stored receipt differed from original native evidence")
			}
			seen[kind] = true
		}
		if !seen[kind] {
			return errors.New("ringing Cancel received a receipt outside the exact intended proof")
		}
	}
	if rows.Err() != nil || len(seen) != len(want) {
		return errors.New("ringing Cancel inbox lacked the exact expected receipt count")
	}
	return nil
}

func (c *browserRingingCancel) verifyNoCharge(ctx context.Context, scope callbackreceipt.Scope) error {
	var hasBudgetTable bool
	if err := c.fixture.db.QueryRowContext(ctx, `SELECT to_regclass('v2_voice.callback_no_answer_apply_pilot_consumptions') IS NOT NULL`).
		Scan(&hasBudgetTable); err != nil {
		return err
	}
	if !hasBudgetTable {
		return nil
	}
	var charged bool
	if err := c.fixture.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_voice.callback_no_answer_apply_pilot_consumptions
		WHERE tenant_id=$1 AND attempt_id=$2)`, scope.Tenant, scope.Attempt).Scan(&charged); err != nil {
		return err
	}
	if charged {
		return errors.New("explicit owner Cancel unexpectedly charged a customer attempt")
	}
	return nil
}

func (c *browserRingingCancel) verifySettled(ctx context.Context, scope callbackreceipt.Scope,
	pair [2]callbackreceipt.Receipt, rank browserRingingRank, result browserRingingCancelSettlement) error {
	var exact bool
	err := c.fixture.db.QueryRowContext(ctx, `SELECT COALESCE(
		r.state='cancelled' AND r.offer_revision+2=$6 AND r.agent_id=$7 AND r.session_hash=$8
		AND i.state='callback_waiting' AND i.assigned_agent_id IS NULL AND i.revision=$6
		AND i.queue_id=$3 AND i.callback_source_id=$4 AND i.enqueued_at=$5 AND NOT agent.available
		AND c.stop_reason='cancelled' AND c.runtime_id=$9 AND c.station_leg=$10
		AND c.evidence_at=$11 AND c.settled_at=$12 AND c.settlement_kind='station-terminal'
		AND j.final_outcome='no-bridge' AND j.finalized_at=$12 AND j.station_terminal_at=$11 AND j.recipient_terminal_at=$13
		AND j.station_terminal_seq=$14 AND j.recipient_terminal_seq=$15 AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL
		AND NOT EXISTS (SELECT FROM v2_routing.outbox e WHERE e.tenant_id=i.tenant_id AND e.interaction_id=i.id
		   AND (e.revision >= $6 OR e.event_kind IN ('interaction.callback_bridged','interaction.callback_wrap_up',
			'interaction.callback_completed','interaction.callback_deferred','interaction.callback_exhausted'))),false)
		FROM v2_voice.callback_reservations r
		JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_joined_attempts j USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		JOIN v2_routing.agent_state agent ON agent.tenant_id=r.tenant_id AND agent.agent_id=r.agent_id
		WHERE r.tenant_id=$1 AND r.attempt_id=$2 AND i.id=$16`,
		scope.Tenant, scope.Attempt, rank.queue, rank.source, rank.enqueued, result.revision, c.fixture.agent, c.fixture.session[:],
		scope.Runtime, scope.Station, pair[1].At, result.at, pair[0].At, pair[1].Sequence, pair[0].Sequence, rank.interaction).Scan(&exact)
	if err != nil {
		return fmt.Errorf("verify exact ringing Cancel FIFO release: %w", err)
	}
	if !exact {
		return errors.New("ringing Cancel did not preserve exact native proof, original rank and unavailable Agent")
	}
	return c.verifyNoCharge(ctx, scope)
}
