//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/callbackstationqa"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	stationQAControlDir = "/station-ipc/control"
	stationQASocketPath = stationQAControlDir + "/adapter.sock"
	stationQAPacketSize = 24 << 10
)

type stationQAMessage struct {
	Type       string     `json:"type"`
	Generation string     `json:"generation,omitempty"`
	Offer      string     `json:"offer,omitempty"`
	Answer     string     `json:"answer,omitempty"`
	Attempt    string     `json:"attempt,omitempty"`
	Capability string     `json:"capability,omitempty"`
	Deadline   *time.Time `json:"deadline,omitempty"`
}

type stationQAFixture struct {
	app     *application
	db      *sql.DB
	owner   *routing.Store
	native  *callbackstationqa.Native
	adapter *net.UnixConn
	tenant  string
	binding string
	scope   routing.CallbackStationScope
	done    chan struct{}
	joined  *stationBrowserJoined

	mu           sync.Mutex
	state        string
	agent        string
	session      [32]byte
	attempt      string
	proof        routing.CallbackStationProof
	receiptReady bool
}

func init() {
	serveCallbackStationBrowserQA = runStationQABrowser
}

func runStationQABrowser(t *testing.T, app *application, owner *sql.DB, tenant, binding string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	native, err := callbackstationqa.OpenNative(ctx)
	if err != nil {
		t.Fatal("open exact protected station native fixture:", err)
	}
	defer native.Close()
	adapter, generation, err := acceptStationQAAdapter(ctx)
	if err != nil {
		t.Fatal("open private protected station adapter:", err)
	}
	defer adapter.Close()
	fixture := &stationQAFixture{
		app: app, db: owner, owner: routing.New(owner), native: native, adapter: adapter,
		tenant: tenant, binding: binding, state: "waiting",
		scope: routing.CallbackStationScope{AdapterBoot: generation, SwitchCore: native.Boot()},
	}
	nativeEnd := os.Getenv("V2_CALLBACK_STATION_BROWSER_NATIVE_END") == "1"
	ringingReceipt := os.Getenv("V2_CALLBACK_STATION_BROWSER_RINGING_RECEIPT") == "1"
	ringingApply := os.Getenv("V2_CALLBACK_STATION_BROWSER_RINGING_APPLY") == "1"
	ringingCancel := os.Getenv("V2_CALLBACK_STATION_BROWSER_RINGING_CANCEL") == "1"
	cancelLoss := os.Getenv("V2_CALLBACK_STATION_BROWSER_RINGING_CANCEL_LOSS") == "1"
	if ringingApply && !ringingReceipt {
		t.Fatal("the browser no-answer apply fixture requires ringing receipt recovery")
	}
	if cancelLoss && !ringingCancel {
		t.Fatal("the browser Cancel loss fixture requires ringing Cancel")
	}
	if (nativeEnd || ringingReceipt || ringingCancel) && os.Getenv("V2_CALLBACK_STATION_JOINED") != "1" {
		t.Fatal("the native browser mode requires the joined station fixture")
	}
	if os.Getenv("V2_CALLBACK_STATION_JOINED") == "1" {
		fixture.joined = &stationBrowserJoined{
			end: make(chan struct{}, 1), loseProof: os.Getenv("V2_CALLBACK_STATION_PROOF_LOSS") == "1",
			recoverReceipts: os.Getenv("V2_CALLBACK_STATION_OBSERVER_RECOVERY") == "1",
			ringingReceipt:  ringingReceipt,
		}
		if ringingReceipt && (nativeEnd || fixture.joined.loseProof || fixture.joined.recoverReceipts) {
			t.Fatal("select one disposable native browser branch")
		}
		if ringingCancel {
			if ringingReceipt || nativeEnd || fixture.joined.loseProof || fixture.joined.recoverReceipts {
				t.Fatal("select ringing Cancel independently of other native browser branches")
			}
			fixture.joined.ringingCancel, err = openBrowserRingingCancel(ctx, fixture, cancelLoss)
			if err != nil {
				t.Fatal(err)
			}
			defer fixture.joined.ringingCancel.close()
		}
		if ringingApply {
			fixture.joined.ringingApply, err = openBrowserRingingApply(ctx, fixture)
			if err != nil {
				t.Fatal(err)
			}
			defer fixture.joined.ringingApply.close()
		}
		if nativeEnd {
			fixture.joined.durableEnd, err = openStationDurableEnd(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer fixture.joined.durableEnd.close()
		}
		if _, err := owner.ExecContext(ctx, `INSERT INTO v2_routing.dispositions (tenant_id,id,label)
			VALUES ($1,'callback-fixture-complete','Callback completed')`, tenant); err != nil {
			t.Fatal("seed callback fixture disposition:", err)
		}
	}
	if err := fixture.openRuntime(ctx); err != nil {
		t.Fatal("register disposable station runtime:", err)
	}
	if err := native.OpenGeneration(ctx, generation); err != nil {
		t.Fatal("open matching native station generation:", err)
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		if err := native.Retire(cleanup, generation); err != nil {
			t.Error("retire disposable native station generation:", err)
		}
		if err := fixture.retireRuntime(cleanup); err != nil {
			t.Error("retire disposable database station generation:", err)
		}
	}()
	serveCallbackReservationBrowserFixture(t, app, "hqa-"+tenant, fixture.routes)
	fixture.mu.Lock()
	done := fixture.done
	fixture.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("protected station browser execution did not stop")
		}
	}
	fixture.mu.Lock()
	state := fixture.state
	fixture.mu.Unlock()
	want := "settled"
	if fixture.joined != nil && fixture.joined.loseProof {
		want = "proof_lost"
	}
	if ringingReceipt {
		want = "no_answer_receipts_held"
	}
	if ringingApply {
		want = "no_answer_deferred"
	}
	if ringingCancel {
		want = "ringing_cancelled"
		if cancelLoss {
			want = "ringing_cancel_held"
		}
	}
	if state != want {
		t.Fatalf("protected station browser fixture finished in state %q", state)
	}
	if os.Getenv("V2_CALLBACK_C9_HISTORY") == "1" {
		if fixture.joined == nil || ringingReceipt || ringingCancel || nativeEnd || fixture.joined.recoverReceipts {
			t.Fatal("C9 requires the isolated joined browser fixture")
		}
		verifyC9History(t, fixture, state)
	}
	if nativeEnd {
		if err := fixture.verifyNativeEnd(ctx); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("protected station browser fixture verified %s", want)
}

func (fixture *stationQAFixture) openRuntime(ctx context.Context) error {
	runtime := ""
	if fixture.joined != nil && (fixture.joined.durableEnd != nil || fixture.joined.ringingReceipt || fixture.joined.ringingCancel != nil) {
		runtime = fixture.native.RuntimeID()
		if !voicewire.IsUUID(runtime) {
			return errors.New("native switch runtime identity was invalid")
		}
	}
	_, err := routing.InTenant(ctx, fixture.db, fixture.tenant, func(tx *sql.Tx) (struct{}, error) {
		err := tx.QueryRowContext(ctx, `INSERT INTO v2_voice.callback_station_runtimes
			(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id)
			SELECT b.tenant_id,COALESCE(NULLIF($5,'')::uuid,gen_random_uuid()),b.generation,b.queue_id,$3,$4,o.id
			FROM v2_voice.bindings b JOIN v2_voice.observations o
			  ON o.tenant_id=b.tenant_id AND o.binding=b.generation AND o.queue_id=b.queue_id
			WHERE b.tenant_id=$1 AND b.generation=$2 AND b.enabled AND b.browser_enabled
			  AND b.local_callback_offers AND b.local_callback_reservations
			  AND o.opened_at IS NOT NULL AND o.retired_at IS NULL
			RETURNING runtime_id,observation_id`, fixture.tenant, fixture.binding, fixture.scope.AdapterBoot,
			fixture.scope.SwitchCore, runtime).Scan(&fixture.scope.RuntimeID, &fixture.scope.ObservationID)
		return struct{}{}, err
	})
	return err
}

func (fixture *stationQAFixture) retireRuntime(ctx context.Context) error {
	_, err := routing.InTenant(ctx, fixture.db, fixture.tenant, func(tx *sql.Tx) (struct{}, error) {
		result, err := tx.ExecContext(ctx, `UPDATE v2_voice.callback_station_runtimes SET retired_at=clock_timestamp()
			WHERE tenant_id=$1 AND runtime_id=$2 AND retired_at IS NULL`, fixture.tenant, fixture.scope.RuntimeID)
		if err != nil {
			return struct{}{}, err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			err = errors.New("disposable station runtime was not retired exactly once")
		}
		return struct{}{}, err
	})
	return err
}

func acceptStationQAAdapter(ctx context.Context) (*net.UnixConn, string, error) {
	parent, err := os.Lstat(stationQAControlDir)
	if err != nil {
		return nil, "", err
	}
	stat, ok := parent.Sys().(*syscall.Stat_t)
	if !ok || !parent.IsDir() || parent.Mode().Perm() != 0o750 || stat.Uid != 65532 || stat.Gid != 65532 || os.Geteuid() != 65532 {
		return nil, "", errors.New("unexpected private station control directory or controller identity")
	}
	mask := unix.Umask(0o117)
	listener, err := net.ListenUnix("unixpacket", &net.UnixAddr{Name: stationQASocketPath, Net: "unixpacket"})
	unix.Umask(mask)
	if err != nil {
		return nil, "", err
	}
	defer listener.Close()
	if err := os.Chmod(stationQASocketPath, 0o660); err != nil {
		return nil, "", err
	}
	deadline, _ := ctx.Deadline()
	if err := listener.SetDeadline(deadline); err != nil {
		return nil, "", err
	}
	adapter, err := listener.AcceptUnix()
	if err != nil {
		return nil, "", err
	}
	peer, err := stationQAPeer(adapter)
	if err != nil || peer.Uid != 65534 {
		_ = adapter.Close()
		return nil, "", errors.New("unexpected protected station adapter identity")
	}
	hello, err := readStationQAMessage(adapter, deadline)
	if err != nil || !voicewire.IsUUID(hello.Generation) || hello != (stationQAMessage{Type: "hello", Generation: hello.Generation}) {
		_ = adapter.Close()
		return nil, "", errors.New("invalid protected station adapter hello")
	}
	return adapter, hello.Generation, nil
}

func stationQAPeer(conn *net.UnixConn) (*unix.Ucred, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return nil, err
	}
	var credentials *unix.Ucred
	var credentialErr error
	if err := raw.Control(func(fd uintptr) {
		credentials, credentialErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return nil, err
	}
	return credentials, credentialErr
}

func readStationQAMessage(conn *net.UnixConn, deadline time.Time) (stationQAMessage, error) {
	var message stationQAMessage
	var data [stationQAPacketSize]byte
	if err := conn.SetReadDeadline(deadline); err != nil {
		return message, err
	}
	n, _, flags, _, err := conn.ReadMsgUnix(data[:], nil)
	if err != nil {
		return message, err
	}
	if flags&unix.MSG_TRUNC != 0 || !wirejson.Decode(data[:n], &message) {
		return message, errors.New("invalid protected station adapter message")
	}
	return message, nil
}

func sendStationQAMessage(conn *net.UnixConn, deadline time.Time, message stationQAMessage) error {
	data, err := json.Marshal(message)
	if err != nil || len(data) > stationQAPacketSize {
		return errors.New("could not encode protected station adapter message")
	}
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return err
	}
	n, err := conn.Write(data)
	if err == nil && n != len(data) {
		return errors.New("short protected station adapter message")
	}
	return err
}

func (fixture *stationQAFixture) routes(ctx context.Context, base http.Handler) http.Handler {
	if fixture.joined != nil && fixture.joined.ringingApply != nil {
		base = fixture.joined.ringingApply.observeNext(base)
	}
	if fixture.joined != nil && fixture.joined.ringingCancel != nil {
		base = fixture.joined.ringingCancel.observeOwnerCancel(base)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /qa/callback-station/start", fixture.app.authorized("agent", fixture.start(ctx)))
	mux.HandleFunc("GET /qa/callback-station/status", fixture.app.authorized("agent", fixture.status))
	ringing := fixture.joined != nil && (fixture.joined.ringingReceipt || fixture.joined.ringingCancel != nil)
	if !ringing {
		mux.HandleFunc("POST /qa/callback-station/receipt", fixture.app.authorized("agent", fixture.receipt))
	}
	if fixture.joined != nil && !ringing {
		end := fixture.endJoined
		if fixture.joined.durableEnd != nil {
			end = fixture.requestNativeEnd
		}
		mux.HandleFunc("POST /qa/callback-station/end", fixture.app.authorized("agent", end))
		mux.HandleFunc("POST /qa/callback-station/complete", fixture.app.authorized("agent", fixture.completeJoined))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/qa/callback-station/") {
			base.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.URL.RawQuery != "" || r.Host != fixture.app.host ||
			(ringing && r.Header.Get("Origin") != "" && r.Header.Get("Origin") != fixture.app.origin) ||
			(r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("Origin") != fixture.app.origin) {
			writeError(w, errAccess)
			return
		}
		request, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(request))
	})
}

func (fixture *stationQAFixture) start(run context.Context) signedHandler {
	return func(w http.ResponseWriter, r *http.Request, agent identity.Session) {
		if agent.TenantID != fixture.tenant {
			writeError(w, routing.ErrNotFound)
			return
		}
		var input struct {
			AttemptID string `json:"attemptId"`
			Offer     string `json:"offer"`
		}
		if !decodeBounded(w, r, &input, stationQAPacketSize) {
			return
		}
		if !voicewire.IsUUID(input.AttemptID) || !voicewire.BrowserSDP(input.Offer, false) {
			writeError(w, errInput)
			return
		}
		fingerprint := sha256.Sum256([]byte(tokenFrom(r)))
		reservation, err := fixture.app.router.CallbackReservation(r.Context(), fixture.tenant, agent.UserID, fingerprint)
		if err != nil {
			writeError(w, err)
			return
		}
		if reservation == nil || reservation.AttemptID != input.AttemptID {
			writeError(w, routing.ErrNotFound)
			return
		}
		fixture.mu.Lock()
		if fixture.attempt != "" {
			fixture.mu.Unlock()
			writeError(w, routing.ErrConflict)
			return
		}
		fixture.agent, fixture.session, fixture.attempt = agent.UserID, fingerprint, reservation.AttemptID
		fixture.done = make(chan struct{})
		fixture.mu.Unlock()

		requestCutoff, _ := r.Context().Deadline()
		cutoff := earlierStationDeadline(reservation.Deadline, requestCutoff)
		err = sendStationQAMessage(fixture.adapter, cutoff, stationQAMessage{
			Type: "offer", Offer: input.Offer, Attempt: input.AttemptID, Deadline: &reservation.Deadline,
		})
		if err == nil {
			var answer stationQAMessage
			answer, err = readStationQAMessage(fixture.adapter, cutoff)
			if err == nil && answer == (stationQAMessage{Type: "answer", Answer: answer.Answer}) &&
				voicewire.BrowserSDP(answer.Answer, true) {
				go fixture.connectAndWitness(run, *reservation)
				write(w, http.StatusOK, map[string]string{"answer": answer.Answer})
				return
			}
		}
		close(fixture.done)
		fixture.setState("failed", "adapter_answer_unavailable")
		writeError(w, errors.New("protected station SDP answer was unavailable"))
	}
}

func earlierStationDeadline(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (fixture *stationQAFixture) setState(state, reason string) {
	fixture.mu.Lock()
	fixture.state = state
	fixture.mu.Unlock()
	fmt.Printf("CALLBACK_STATION_BROWSER state=%s reason=%s\n", state, reason)
}

func (fixture *stationQAFixture) connectAndWitness(ctx context.Context, reservation routing.CallbackReservation) {
	defer close(fixture.done)
	setup, cancel := context.WithDeadline(ctx, reservation.Deadline)
	defer cancel()
	if err := fixture.expectAdapter("ready", reservation.Deadline); err != nil {
		fixture.setState("failed", "browser_pair_not_ready")
		return
	}
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		fixture.setState("failed", "capability_unavailable")
		return
	}
	capability := hex.EncodeToString(token[:])
	digest := sha256.Sum256([]byte(capability))
	claim, err := fixture.owner.ClaimCallbackStation(setup, fixture.tenant, fixture.agent, reservation.AttemptID,
		fixture.session, fixture.scope, digest)
	if err != nil || claim.AttemptID != reservation.AttemptID || claim.Scope != fixture.scope ||
		!claim.Deadline.Equal(reservation.Deadline) || claim.IssuedAt.IsZero() || !claim.IssuedAt.Before(claim.Deadline) ||
		claim.StopReason != "" || claim.SettledAt != nil {
		fixture.setState("failed", "durable_claim_denied")
		return
	}
	if reason := fixture.grantStation(setup, claim, capability, digest); reason != "" {
		fixture.abortStationSetup(ctx, claim.AttemptID, digest)
		fixture.setState("failed", reason)
		return
	}
	// Await native evidence after the adapter reports its exact client dialog.
	// The native subscriber was opened before the one-use claim and arm.
	if !fixture.awaitEstablishment(setup, claim) {
		fixture.abortStationSetup(ctx, claim.AttemptID, digest)
		fixture.setState("failed", "adapter_dialog_unconfirmed")
		return
	}
	channel, err := fixture.native.AwaitPark(setup, fixture.scope.AdapterBoot, claim.AttemptID, digest, claim.Deadline)
	if err != nil {
		fixture.abortStationSetup(ctx, claim.AttemptID, digest)
		fixture.setState("failed", "native_park_unconfirmed")
		return
	}
	if fixture.joined != nil {
		if err := fixture.connectJoined(ctx, claim, digest, channel); err != nil {
			fixture.abortStationSetup(ctx, claim.AttemptID, digest)
			fixture.setState("failed", err.Error())
		}
		return
	}
	fixture.setState("parked", "browser_pair_and_native_park_confirmed")
	stopReason, err := fixture.awaitStop(ctx, claim)
	fixture.stopStation(ctx, claim.AttemptID, digest)
	if err != nil || stopReason != "cancelled" {
		fixture.setState("failed", "exact_agent_cancel_unconfirmed")
		return
	}
	at, err := fixture.native.AwaitTerminal(ctx, fixture.scope.AdapterBoot, claim.AttemptID, channel, digest)
	if err != nil || at.Before(claim.IssuedAt) {
		fixture.setState("failed", "exact_terminal_witness_unavailable")
		return
	}
	if err := fixture.checkCapacity(ctx, false); err != nil {
		fixture.setState("failed", "capacity_changed_without_receipt")
		return
	}
	fixture.mu.Lock()
	fixture.proof = routing.CallbackStationProof{Scope: fixture.scope, Kind: "station-terminal", StationLeg: channel,
		TokenDigest: digest, At: at}
	fixture.state = "held"
	fixture.mu.Unlock()
	fmt.Println("CALLBACK_STATION_BROWSER state=held reason=exact_native_terminal_receipt_withheld")
}

func (fixture *stationQAFixture) abortStationSetup(ctx context.Context, attempt string, digest [32]byte) {
	if fixture.joined == nil || fixture.joined.durableEnd == nil {
		fixture.stopStation(ctx, attempt, digest)
	}
}

func (fixture *stationQAFixture) expectAdapter(kind string, cutoff time.Time) error {
	message, err := readStationQAMessage(fixture.adapter, cutoff)
	if err == nil && message != (stationQAMessage{Type: kind}) {
		err = errors.New("protected station adapter reported an unexpected state")
	}
	return err
}

func (fixture *stationQAFixture) awaitEstablishment(ctx context.Context, claim routing.CallbackStationClaim) bool {
	for ctx.Err() == nil {
		cutoff := earlierStationDeadline(claim.Deadline, time.Now().Add(100*time.Millisecond))
		err := fixture.expectAdapter("established", cutoff)
		if err == nil {
			return fixture.currentClaim(ctx, claim)
		}
		var timeout net.Error
		if !errors.As(err, &timeout) || !timeout.Timeout() || !fixture.currentClaim(ctx, claim) {
			return false
		}
	}
	return false
}

func (fixture *stationQAFixture) currentClaim(ctx context.Context, claim routing.CallbackStationClaim) bool {
	current, err := fixture.app.router.CallbackReservation(ctx, fixture.tenant, fixture.agent, fixture.session)
	return err == nil && current != nil && current.AttemptID == claim.AttemptID && current.Deadline.Equal(claim.Deadline)
}

func (fixture *stationQAFixture) grantStation(ctx context.Context, claim routing.CallbackStationClaim, capability string, digest [32]byte) string {
	if !fixture.currentClaim(ctx, claim) {
		return "reservation_gone_before_arm"
	}
	if err := fixture.native.Arm(ctx, fixture.scope.AdapterBoot, claim.AttemptID, digest, claim.Deadline, "ready"); err != nil {
		return "native_arm_unconfirmed"
	}
	if !fixture.currentClaim(ctx, claim) {
		return "reservation_gone_before_grant"
	}
	if err := sendStationQAMessage(fixture.adapter, claim.Deadline, stationQAMessage{Type: "grant",
		Generation: fixture.scope.AdapterBoot, Attempt: claim.AttemptID, Capability: capability, Deadline: &claim.Deadline}); err != nil {
		return "adapter_grant_unconfirmed"
	}
	return ""
}

func (fixture *stationQAFixture) awaitStop(ctx context.Context, claim routing.CallbackStationClaim) (string, error) {
	ticker := time.NewTicker(60 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(time.Until(claim.Deadline) + time.Second)
	defer deadline.Stop()
	for {
		check, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
		current, err := fixture.app.router.CallbackReservation(check, fixture.tenant, fixture.agent, fixture.session)
		if err != nil && !errors.Is(err, routing.ErrNotFound) {
			cancel()
			return "", err
		}
		if current == nil || current.AttemptID != claim.AttemptID || !current.Deadline.Equal(claim.Deadline) {
			reason, err := fixture.readStopReason(check, claim)
			cancel()
			return reason, err
		}
		cancel()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-deadline.C:
			return "", context.DeadlineExceeded
		case <-ticker.C:
		}
	}
}

func (fixture *stationQAFixture) readStopReason(ctx context.Context, claim routing.CallbackStationClaim) (string, error) {
	return routing.InTenant(ctx, fixture.db, fixture.tenant, func(tx *sql.Tx) (string, error) {
		var reason string
		err := tx.QueryRowContext(ctx, `SELECT COALESCE(stop_reason,'') FROM v2_voice.callback_station_claims
			WHERE tenant_id=$1 AND attempt_id=$2 AND runtime_id=$3 AND settled_at IS NULL`,
			fixture.tenant, claim.AttemptID, fixture.scope.RuntimeID).Scan(&reason)
		return reason, err
	})
}

func (fixture *stationQAFixture) stopStation(ctx context.Context, attempt string, digest [32]byte) {
	stop, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	// Neither command success nor an adapter diagnostic proves native terminal.
	_ = fixture.native.Revoke(stop, fixture.scope.AdapterBoot, attempt, digest)
	cutoff, _ := stop.Deadline()
	_ = sendStationQAMessage(fixture.adapter, cutoff, stationQAMessage{Type: "stop"})
}

func (fixture *stationQAFixture) status(w http.ResponseWriter, r *http.Request, agent identity.Session) {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if !fixture.owns(r, agent) && (agent.TenantID != fixture.tenant || fixture.attempt != "") {
		writeError(w, routing.ErrNotFound)
		return
	}
	if fixture.joined != nil && fixture.joined.ringingReceipt && (fixture.state == "ringing" || fixture.state == "no_answer_receipts_held") {
		if err := fixture.assertNoAnswerReservationHeld(r.Context()); err != nil {
			writeError(w, err)
			return
		}
		if fixture.state == "ringing" && fixture.joined.ringingReadAt.IsZero() {
			fixture.joined.ringingReadAt = time.Now().UTC()
		}
	}
	if fixture.joined != nil && fixture.joined.ringingCancel != nil && (fixture.state == "ringing" || fixture.state == "ringing_cancel_held") {
		if err := fixture.assertNoAnswerReservationHeld(r.Context()); err != nil {
			writeError(w, err)
			return
		}
		if fixture.state == "ringing" && fixture.joined.ringingReadAt.IsZero() {
			fixture.joined.ringingReadAt = time.Now().UTC()
		}
	}
	if fixture.joined != nil && (fixture.state == "active" || fixture.state == "ending" || fixture.state == "held" ||
		fixture.state == "wrap_up" || fixture.state == "settled" || fixture.state == "proof_lost") {
		work, err := fixture.owner.CallbackJoinedStatus(r.Context(), fixture.tenant, fixture.agent, fixture.attempt, fixture.session)
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusOK, map[string]any{"state": fixture.state, "work": work.Work, "dispositions": work.Dispositions})
		return
	}
	write(w, http.StatusOK, map[string]string{"state": fixture.state})
}

// The caller holds mu when reading the authenticated attempt identity.
func (fixture *stationQAFixture) owns(r *http.Request, agent identity.Session) bool {
	return agent.TenantID == fixture.tenant && agent.UserID == fixture.agent &&
		sha256.Sum256([]byte(tokenFrom(r))) == fixture.session
}

func (fixture *stationQAFixture) receipt(w http.ResponseWriter, r *http.Request, agent identity.Session) {
	var input struct{}
	if !decodeBounded(w, r, &input, 256) {
		return
	}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if !fixture.owns(r, agent) {
		writeError(w, routing.ErrNotFound)
		return
	}
	if fixture.joined != nil {
		fixture.receiveJoinedTerminal(w, r)
		return
	}
	if fixture.state != "held" && fixture.state != "settled" {
		writeError(w, routing.ErrConflict)
		return
	}
	if err := fixture.settleProof(r.Context()); err != nil {
		fmt.Println("CALLBACK_STATION_BROWSER state=held reason=receipt_verification_failed")
		writeError(w, err)
		return
	}
	fixture.state = "settled"
	fmt.Println("CALLBACK_STATION_BROWSER state=settled reason=exact_receipt_committed_and_replayed")
	write(w, http.StatusOK, map[string]string{"state": fixture.state})
}

func (fixture *stationQAFixture) settleProof(ctx context.Context) error {
	if !fixture.receiptReady {
		mismatch := fixture.proof
		mismatch.TokenDigest[0] ^= 1
		if _, err := fixture.owner.SettleCallbackStation(ctx, fixture.tenant, fixture.attempt, mismatch); !errors.Is(err, routing.ErrNotFound) {
			return errors.New("mismatched station receipt did not fail closed")
		}
		if err := fixture.checkCapacity(ctx, false); err != nil {
			return err
		}
		fixture.receiptReady = true
	}
	first, err := fixture.owner.SettleCallbackStation(ctx, fixture.tenant, fixture.attempt, fixture.proof)
	if err != nil || first.AttemptID != fixture.attempt || first.Scope != fixture.scope || first.StopReason != "cancelled" ||
		first.SettlementKind != fixture.proof.Kind || first.StationLeg != fixture.proof.StationLeg || first.SettledAt == nil ||
		first.EvidenceAt == nil || !first.EvidenceAt.Equal(fixture.proof.At) {
		return errors.New("exact native receipt did not settle the station reservation")
	}
	replay, err := fixture.owner.SettleCallbackStation(ctx, fixture.tenant, fixture.attempt, fixture.proof)
	if err != nil || replay.SettledAt == nil || !replay.SettledAt.Equal(*first.SettledAt) ||
		replay.EvidenceAt == nil || !replay.EvidenceAt.Equal(*first.EvidenceAt) || replay.AttemptID != first.AttemptID ||
		replay.Scope != first.Scope || replay.StationLeg != first.StationLeg || replay.SettlementKind != first.SettlementKind {
		return errors.New("exact station receipt replay did not preserve the first commit")
	}
	return fixture.checkCapacity(ctx, true)
}

func (fixture *stationQAFixture) checkCapacity(ctx context.Context, settled bool) error {
	valid, err := routing.InTenant(ctx, fixture.db, fixture.tenant, func(tx *sql.Tx) (bool, error) {
		var held, released bool
		err := tx.QueryRowContext(ctx, `SELECT
			r.state='reserved' AND i.state='callback_reserved' AND i.assigned_agent_id=r.agent_id
			  AND i.revision=r.offer_revision+1 AND c.stop_reason='cancelled' AND c.settled_at IS NULL,
			r.state='cancelled' AND i.state='callback_waiting' AND i.assigned_agent_id IS NULL
			  AND i.revision=r.offer_revision+2 AND c.settlement_kind='station-terminal' AND c.settled_at IS NOT NULL
			FROM v2_voice.callback_reservations r
			JOIN v2_voice.callback_station_claims c ON c.tenant_id=r.tenant_id AND c.attempt_id=r.attempt_id
			JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
			WHERE r.tenant_id=$1 AND r.attempt_id=$2 AND r.agent_id=$3 AND c.runtime_id=$4
			  AND NOT EXISTS (SELECT FROM v2_routing.outbox e WHERE e.tenant_id=i.tenant_id
			    AND e.interaction_id=i.id AND e.event_kind='interaction.voice_bridged')`,
			fixture.tenant, fixture.attempt, fixture.agent, fixture.scope.RuntimeID).Scan(&held, &released)
		return (!settled && held) || (settled && released), err
	})
	if err != nil || !valid {
		return errors.New("protected station capacity and callback revision did not match the receipt state")
	}
	return nil
}
