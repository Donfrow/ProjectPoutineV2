//go:build linux && amd64 && callbackstationqa

package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"time"

	"projectpoutinev2/internal/callbackstationqa"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/wirejson"
)

type stationBrowserJoined struct {
	end             chan struct{}
	loseProof       bool
	recoverReceipts bool
	ringingReceipt  bool
	ringingApply    *browserRingingApply
	ringingReadAt   time.Time
	ringingCancel   *browserRingingCancel
	durableEnd      *stationDurableEnd
	scope           routing.CallbackJoinScope
	terminal        routing.CallbackTerminalProof
}

type stationRecipientChild struct {
	cmd      *exec.Cmd
	input    io.WriteCloser
	messages <-chan callbackstationqa.RecipientMessage
	joined   bool
}

func startStationRecipient(ctx context.Context, noAnswer, ringingCancel bool) (*stationRecipientChild, error) {
	cmd := exec.CommandContext(ctx, "/voice-runtime/station-recipient", "-test.run=^TestCallbackStationBrowserRecipientChild$", "-test.timeout=22s")
	cmd.Env = []string{"V2_CALLBACK_BROWSER_RECIPIENT_CHILD=1"}
	if noAnswer {
		cmd.Env = append(cmd.Env, "V2_CALLBACK_STATION_RECIPIENT_NO_ANSWER=1")
	}
	if ringingCancel {
		cmd.Env = append(cmd.Env, "V2_CALLBACK_BROWSER_RECIPIENT_CANCEL=1")
	}
	cmd.Stderr = io.Discard
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, err
	}
	messages := make(chan callbackstationqa.RecipientMessage, 5)
	go func() {
		defer close(messages)
		scanner := bufio.NewScanner(output)
		scanner.Buffer(make([]byte, 512), 2048)
		for scanner.Scan() {
			var message callbackstationqa.RecipientMessage
			if !wirejson.Decode(scanner.Bytes(), &message) {
				// A successful test subprocess writes PASS after its protocol.
				return
			}
			select {
			case messages <- message:
			case <-ctx.Done():
				return
			}
		}
	}()
	return &stationRecipientChild{cmd: cmd, input: input, messages: messages}, nil
}

func (child *stationRecipientChild) send(message callbackstationqa.RecipientMessage) error {
	return json.NewEncoder(child.input).Encode(message)
}

func (child *stationRecipientChild) expect(ctx context.Context, kind string, scope callbackstationqa.RecipientMessage) (callbackstationqa.RecipientMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	select {
	case msg, ok := <-child.messages:
		if ok && msg.Kind == kind && msg.Attempt == scope.Attempt && msg.Recipient == scope.Recipient && msg.Deadline.Equal(scope.Deadline) {
			if kind == "invite" || msg.Branch == "" && msg.Digest == "" && msg.CSeq == 0 && msg.ReceivedAt.IsZero() {
				return msg, nil
			}
		}
	case <-ctx.Done():
	}
	return callbackstationqa.RecipientMessage{}, errors.New("recipient child did not confirm " + kind)
}

func (child *stationRecipientChild) wait() error {
	_ = child.input.Close()
	err := child.cmd.Wait()
	child.joined = true
	return err
}

func (child *stationRecipientChild) close() {
	if !child.joined {
		_ = child.cmd.Process.Kill()
		_ = child.wait()
	}
}

func stationJoinedUUID() (string, error) {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	data[6] = data[6]&15 | 64
	data[8] = data[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", data[:4], data[4:6], data[6:8], data[8:10], data[10:]), nil
}

func joinedFact(f callbackstationqa.NativeFact) routing.CallbackNativeFact {
	return routing.CallbackNativeFact{Sequence: f.Sequence, At: f.At}
}

func (fixture *stationQAFixture) connectJoined(ctx context.Context, claim routing.CallbackStationClaim, digest [32]byte, channel string) error {
	setup, cancel := context.WithDeadline(ctx, claim.Deadline)
	defer cancel()
	park, ok := fixture.native.ParkedFact()
	recipient, err := stationJoinedUUID()
	if !ok || err != nil {
		return errors.New("protected Park or recipient identity unavailable")
	}
	native := callbackstationqa.BridgeScope{Generation: fixture.scope.AdapterBoot, Attempt: claim.AttemptID,
		Station: channel, Recipient: recipient, Digest: digest, Deadline: claim.Deadline}
	scope := routing.CallbackJoinScope{Station: fixture.scope, TokenDigest: digest, StationLeg: channel, RecipientLeg: recipient}
	child, err := startStationRecipient(ctx, fixture.joined.ringingReceipt, fixture.joined.ringingCancel != nil)
	if err != nil {
		return errors.New("restricted recipient child did not start")
	}
	defer child.close()
	msg := callbackstationqa.RecipientMessage{Kind: "scope", Attempt: claim.AttemptID, Recipient: recipient, Deadline: claim.Deadline}
	if err := child.send(msg); err != nil {
		return errors.New("recipient scope could not be sent")
	}
	if _, err := child.expect(setup, "listening", msg); err != nil {
		return err
	}
	if _, err := fixture.owner.BeginCallbackJoin(setup, fixture.tenant, fixture.agent, claim.AttemptID, fixture.session,
		routing.CallbackJoinProof{Scope: scope, Park: joinedFact(park)}); err != nil {
		return fmt.Errorf("durable recipient claim denied: %w", err)
	}
	if fixture.joined.ringingReceipt {
		return fixture.connectNoAnswerBrowser(ctx, setup, claim, native, park, child, msg)
	}
	if cancel := fixture.joined.ringingCancel; cancel != nil {
		return cancel.connect(ctx, setup, claim, native, park, child, msg)
	}
	var recovery *stationReceiptRecovery
	if fixture.joined.recoverReceipts {
		recovery, err = fixture.startReceiptRecovery(ctx, setup, native, park)
		if err != nil {
			return err
		}
		defer recovery.close()
	}
	if err := fixture.native.JoinBridge(setup, native); err != nil {
		return err
	}
	if !fixture.currentClaim(setup, claim) {
		return errors.New("reservation gone before recipient dispatch")
	}
	origination := make(chan error, 1)
	go func() { origination <- fixture.native.DispatchRecipient(setup, native) }()
	invite, err := child.expect(setup, "invite", msg)
	if err != nil {
		return err
	}
	if !fixture.currentClaim(setup, claim) {
		return errors.New("reservation gone before recipient admission")
	}
	if err := fixture.native.AdmitRecipient(setup, native, invite); err != nil {
		return err
	}
	invite.Kind = "admit"
	if err := child.send(invite); err != nil {
		return errors.New("recipient admission reply could not be sent")
	}
	if _, err := child.expect(setup, "acked", msg); err != nil {
		return err
	}
	select {
	case err := <-origination:
		if err != nil {
			return err
		}
	case <-setup.Done():
		return errors.New("native origination outcome unavailable")
	}
	if err := fixture.native.AwaitRecipientPark(setup, native); err != nil {
		return err
	}
	if _, err := fixture.owner.AuthorizeCallbackBridge(setup, fixture.tenant, fixture.agent, claim.AttemptID, fixture.session, scope); err != nil {
		return fmt.Errorf("durable bridge claim denied: %w", err)
	}
	if !fixture.currentClaim(setup, claim) {
		return errors.New("reservation gone before native bridge request")
	}
	if err := fixture.native.RequestBridge(setup, native); err != nil {
		return err
	}
	bridge, err := fixture.native.AwaitBridge(setup, native)
	if err != nil {
		return err
	}
	if _, err := fixture.owner.RecordCallbackBridge(ctx, fixture.tenant, claim.AttemptID,
		routing.CallbackBridgeProof{Scope: scope, Bridge: joinedFact(bridge)}); err != nil {
		return fmt.Errorf("exact bridge pickup receipt denied: %w", err)
	}
	if recovery != nil {
		if err := recovery.awaitBridge(ctx); err != nil {
			return err
		}
	}
	if _, err := child.expect(ctx, "heard", msg); err != nil {
		return err
	}
	if fixture.joined.durableEnd != nil {
		if err := fixture.registerNativeEnd(ctx, native); err != nil {
			return err
		}
	}
	fixture.setState("active", "exact_pickup_and_recipient_heard_browser_pcmu")
	var endReceipt stationEndReceipt
	if fixture.joined.durableEnd != nil {
		select {
		case endReceipt = <-fixture.joined.durableEnd.wake:
		case <-ctx.Done():
			return errors.New("exact signed-in native End intent was not received")
		}
	} else {
		select {
		case <-fixture.joined.end:
		case <-ctx.Done():
			return errors.New("exact signed-in End was not received")
		}
	}
	if fixture.joined.loseProof {
		if recovery != nil {
			if err := recovery.killBeforeTerminals(ctx); err != nil {
				return err
			}
		}
		if err := fixture.native.Close(); err != nil {
			return errors.New("could not inject native terminal witness loss")
		}
		if recovery != nil {
			if err := fixture.native.VerifyJoinedPairPresent(ctx, native); err != nil {
				return err
			}
			fmt.Println("CALLBACK_RECEIPT_OBSERVER both_witnesses_closed both_exact_legs_present_before_teardown")
		}
	}
	if fixture.joined.durableEnd != nil {
		if err := fixture.dispatchNativeEnd(ctx, native, bridge, endReceipt); err != nil {
			return err
		}
	} else {
		fixture.stopStation(ctx, claim.AttemptID, digest)
	}
	station, customer, err := fixture.native.AwaitJoinedTerminals(ctx, native)
	if fixture.joined.loseProof {
		if err == nil {
			return errors.New("closed native witness unexpectedly returned terminal proof")
		}
		if fixture.joined.durableEnd != nil {
			if err := fixture.confirmNativeEndPeers(ctx, child, msg); err != nil {
				return err
			}
		} else {
			// This cleanup command cannot provide lifecycle proof. The runner
			// separately checks the disposable switch for zero channels.
			if err := fixture.native.CleanupJoinedPair(ctx, native); err != nil {
				return err
			}
			child.close()
		}
		if recovery != nil {
			if err := recovery.replayMissingTerminals(ctx, native, bridge); err != nil {
				return err
			}
		}
		var held bool
		err := fixture.db.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT FROM v2_voice.callback_joined_attempts j JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
			JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
			WHERE j.tenant_id=$1 AND j.attempt_id=$2 AND j.bridge_seq IS NOT NULL AND j.finalized_at IS NULL
			AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND r.state='connected'
			AND i.state='callback_active' AND i.assigned_agent_id=r.agent_id)`, fixture.tenant, claim.AttemptID).Scan(&held)
		if err != nil || !held {
			return errors.New("terminal witness loss changed the exact callback capacity hold")
		}
		fixture.setState("proof_lost", "native_event_subscription_closed_capacity_held")
		return nil
	}
	if err != nil {
		return err
	}
	if fixture.joined.durableEnd != nil {
		if err := fixture.confirmNativeEndPeers(ctx, child, msg); err != nil {
			return err
		}
		fmt.Println("CALLBACK_STATION_NATIVE_END exact_native_terminals_confirmed_before_receipt_hold")
	} else {
		if _, err := child.expect(ctx, "closed", msg); err != nil {
			return err
		}
		if err := child.wait(); err != nil {
			return errors.New("recipient child did not terminate successfully")
		}
	}
	if recovery != nil {
		if err := recovery.replayWithTerminals(ctx, native, bridge, station, customer); err != nil {
			return err
		}
	}
	if _, err := fixture.owner.RecordCallbackTerminal(ctx, fixture.tenant, claim.AttemptID,
		routing.CallbackTerminalProof{Scope: scope, Leg: channel, Terminal: joinedFact(station)}); err != nil {
		return fmt.Errorf("station terminal receipt denied: %w", err)
	}
	fixture.mu.Lock()
	fixture.joined.scope = scope
	fixture.joined.terminal = routing.CallbackTerminalProof{Scope: scope, Leg: recipient, Terminal: joinedFact(customer)}
	fixture.state = "held"
	fixture.mu.Unlock()
	fmt.Println("CALLBACK_STATION_BROWSER state=held reason=exact_recipient_terminal_receipt_withheld")
	return nil
}

func (fixture *stationQAFixture) endJoined(w http.ResponseWriter, r *http.Request, agent identity.Session) {
	var input struct {
		AttemptID string `json:"attemptId"`
	}
	if !decodeBounded(w, r, &input, 256) {
		return
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if !fixture.owns(r, agent) || input.AttemptID != fixture.attempt {
		writeError(w, routing.ErrNotFound)
		return
	}
	switch fixture.state {
	case "active":
		fixture.state = "ending"
		fixture.joined.end <- struct{}{}
	case "ending", "held", "wrap_up", "settled":
	default:
		writeError(w, routing.ErrConflict)
		return
	}
	write(w, http.StatusOK, map[string]string{"state": fixture.state})
}

// The receipt route already holds the fixture mutex and checks the owning session.
func (fixture *stationQAFixture) receiveJoinedTerminal(w http.ResponseWriter, r *http.Request) {
	if fixture.state != "held" && fixture.state != "wrap_up" && fixture.state != "settled" {
		writeError(w, routing.ErrConflict)
		return
	}
	if _, err := fixture.owner.RecordCallbackTerminal(r.Context(), fixture.tenant, fixture.attempt, fixture.joined.terminal); err != nil {
		writeError(w, err)
		return
	}
	if _, err := fixture.owner.FinalizeCallbackJoin(r.Context(), fixture.tenant, fixture.attempt, fixture.joined.scope, true); err != nil {
		writeError(w, err)
		return
	}
	if fixture.state == "held" {
		fixture.state = "wrap_up"
	}
	write(w, http.StatusOK, map[string]string{"state": fixture.state})
}

func (fixture *stationQAFixture) completeJoined(w http.ResponseWriter, r *http.Request, agent identity.Session) {
	var input struct {
		AttemptID     string `json:"attemptId"`
		InteractionID string `json:"interactionId"`
		RequestID     string `json:"requestId"`
		Revision      int64  `json:"revision"`
		DispositionID string `json:"dispositionId"`
	}
	if !decodeBounded(w, r, &input, 1024) {
		return
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if !fixture.owns(r, agent) || input.AttemptID != fixture.attempt {
		writeError(w, routing.ErrNotFound)
		return
	}
	work, err := fixture.owner.CompleteCallbackJoin(r.Context(), fixture.tenant, fixture.agent, input.AttemptID,
		input.InteractionID, input.Revision, fixture.session, input.RequestID, input.DispositionID)
	if err != nil {
		writeError(w, err)
		return
	}
	var complete bool
	err = fixture.db.QueryRowContext(r.Context(), `SELECT
		(SELECT count(*) FROM v2_routing.completion_receipts WHERE tenant_id=$1 AND interaction_id=$2 AND disposition_id=$3)=1
		AND (SELECT count(*) FROM v2_routing.outbox WHERE tenant_id=$1 AND interaction_id=$2 AND event_kind='interaction.callback_bridged')=1
		AND (SELECT count(*) FROM v2_routing.outbox WHERE tenant_id=$1 AND interaction_id=$2 AND event_kind='interaction.callback_completed')=1`,
		fixture.tenant, input.InteractionID, input.DispositionID).Scan(&complete)
	if err != nil || !complete {
		writeError(w, errors.New("exact pickup and disposition were not recorded once"))
		return
	}
	fixture.state = "settled"
	write(w, http.StatusOK, map[string]any{"state": fixture.state, "work": work.Work})
}
