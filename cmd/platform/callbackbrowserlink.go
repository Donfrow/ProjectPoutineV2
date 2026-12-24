package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/callbacksignal"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

const (
	callbackBrowserLinkEnabledEnv    = "VOICE_CALLBACK_BROWSER_LINK_ENABLED"
	callbackBrowserActiveEnabledEnv  = "VOICE_CALLBACK_BROWSER_ACTIVE_ENABLED"
	callbackBrowserLinkControlDSNEnv = "VOICE_CALLBACK_BROWSER_LINK_CONTROL_DSN"
	callbackBrowserLinkRuntimeDSNEnv = "VOICE_CALLBACK_BROWSER_LINK_RUNTIME_DSN"
	callbackBrowserLinkTenantEnv     = "VOICE_CALLBACK_BROWSER_LINK_TENANT"
	callbackBrowserLinkControlRole   = "v2_callback_browser_link_control"
	callbackBrowserLinkRuntimeRole   = "v2_callback_browser_link_runtime"
)

type callbackBrowserLinkService struct {
	privateClaim     [32]byte
	control, runtime *sql.DB
	tenant           string
	epoch            int64
	active           bool
	activation       *callbackBrowserActivation
	physicalPickup   bool
	connectedMedia   bool
	mu               sync.Mutex
	slot             *callbackBrowserLinkSlot
}

type callbackBrowserLinkSlot struct {
	privateDigest    string
	privatePlan      *privateStationPlan
	scope            voicewire.CallbackBrowserLinkScope
	station          callbackStationServiceClaim
	intent           callbacksignal.Intent
	adapter          callbacksignal.Adapter
	signaling        *callbacksignal.Rendezvous
	mu               sync.Mutex
	lease            callbacksignal.Lease
	proof            [32]byte
	readyUntil       time.Time
	readyLimit       time.Time
	nativeConfirmed  atomic.Bool
	expiry           *time.Timer
	connectedExpiry  *time.Timer
	ownerLimit       time.Time
	adapterLimit     time.Time
	originalLimit    time.Time
	connected        callbackBrowserConnectedLease
	ownerAnswered    bool
	ownerPresented   bool
	adapterPresented bool
	closed           atomic.Bool
}

type callbackBrowserConnectedLease struct {
	id    string
	until time.Time
	limit time.Time
}

type callbackBrowserOwnerReadKey struct{}

type callbackBrowserOwnerRead struct {
	slot       *callbackBrowserLinkSlot
	readyUntil time.Time
	action     callbacksignal.Action
}

type callbackBrowserLinkAction func(context.Context, *callbackBrowserLinkSlot, [32]byte, string, []byte, []byte) (time.Time, error)

func newConfiguredCallbackBrowserLinkService(ctx context.Context, voiceEnabled, pendingEnabled bool) (*callbackBrowserLinkService, error) {
	enabled := os.Getenv(callbackBrowserLinkEnabledEnv)
	active, err := configuredCallbackBrowserActive(os.Getenv(callbackBrowserActiveEnabledEnv), enabled == "true")
	if err != nil {
		return nil, err
	}
	controlDSN, runtimeDSN := os.Getenv(callbackBrowserLinkControlDSNEnv), os.Getenv(callbackBrowserLinkRuntimeDSNEnv)
	tenant := os.Getenv(callbackBrowserLinkTenantEnv)
	switch enabled {
	case "", "false":
		if controlDSN != "" || runtimeDSN != "" || tenant != "" {
			return nil, errors.New("disabled callback browser link received private configuration")
		}
		return nil, nil
	case "true":
		if !voiceEnabled || !pendingEnabled || controlDSN == "" || runtimeDSN == "" || !voicewire.IsUUID(tenant) {
			return nil, errors.New("callback browser link requires voice, pending browser routes and scoped database logins")
		}
	default:
		return nil, errors.New("invalid callback browser link configuration")
	}
	controlConfig, err1 := pgx.ParseConfig(controlDSN)
	runtimeConfig, err2 := pgx.ParseConfig(runtimeDSN)
	if err1 != nil || err2 != nil {
		return nil, errors.New("invalid callback browser link database configuration")
	}
	control, runtime := stdlib.OpenDB(*controlConfig), stdlib.OpenDB(*runtimeConfig)
	service, err := newCallbackBrowserLinkService(ctx, control, runtime, tenant)
	if err != nil {
		_ = control.Close()
		_ = runtime.Close()
	} else {
		service.active = active
	}
	return service, err
}

func configuredCallbackBrowserActive(value string, linkEnabled bool) (bool, error) {
	switch value {
	case "", "false":
		return false, nil
	case "true":
		if linkEnabled {
			return true, nil
		}
		return false, errors.New("active callback browser signaling requires the scoped browser link")
	default:
		return false, errors.New("invalid active callback browser signaling configuration")
	}
}

func (service *callbackBrowserLinkService) activeFor(tenant string) bool {
	return service != nil && service.active && service.tenant == tenant
}

func newCallbackBrowserLinkService(ctx context.Context, control, runtime *sql.DB, tenant string) (*callbackBrowserLinkService, error) {
	if control == nil || runtime == nil || control == runtime || !voicewire.IsUUID(tenant) {
		return nil, errors.New("callback browser link requires scoped separate database pools")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	check, err := beginCallbackStationServiceTransaction(ctx, runtime, callbackBrowserLinkRuntimeRole)
	if err != nil {
		return nil, errors.New("callback browser link runtime authority is unavailable")
	}
	const action = "v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)"
	var permitted bool
	err = check.QueryRowContext(ctx, `SELECT has_function_privilege(current_user,$1,'EXECUTE')`, action).Scan(&permitted)
	_ = check.Rollback()
	if err != nil || !permitted {
		return nil, errors.New("callback browser link runtime action is unavailable")
	}
	tx, err := beginCallbackStationServiceTransaction(ctx, control, callbackBrowserLinkControlRole)
	if err != nil {
		return nil, errors.New("callback browser link control authority is unavailable")
	}
	defer tx.Rollback()
	const bind = "v2_voice.bind_callback_browser_station_link(uuid,uuid,uuid,uuid,uuid,bigint,bytea,bigint)"
	if err := tx.QueryRowContext(ctx, `SELECT has_function_privilege(current_user,$1,'EXECUTE')`, bind).Scan(&permitted); err != nil || !permitted {
		return nil, errors.New("callback browser link control action is unavailable")
	}
	var epoch int64
	if err := tx.QueryRowContext(ctx, `SELECT v2_voice.advance_callback_browser_link_epoch($1)`, tenant).Scan(&epoch); err != nil || epoch < 1 {
		return nil, errors.New("callback browser link epoch could not advance")
	}
	if err := tx.Commit(); err != nil {
		return nil, errors.New("callback browser link epoch could not commit")
	}
	return &callbackBrowserLinkService{control: control, runtime: runtime, tenant: tenant, epoch: epoch}, nil
}

func (service *callbackBrowserLinkService) Close() error {
	service.mu.Lock()
	if service.slot != nil {
		service.slot.close()
		service.slot = nil
	}
	service.mu.Unlock()
	if service.runtime == nil {
		return service.control.Close()
	}
	return errors.Join(service.runtime.Close(), service.control.Close())
}

func (service *callbackBrowserLinkService) publish(ctx context.Context, tenant, agent string, session [32]byte,
	receipt routing.CallbackBrowserIntent, digest [32]byte, sdp string) error {
	if !receipt.Fresh || service.tenant != tenant {
		return nil
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.slot != nil && (service.slot.intent.Cutoff.After(time.Now()) || service.connectedV2() && !service.slot.closed.Load()) {
		return nil
	}
	if service.slot != nil {
		service.slot.close()
		service.slot = nil
	}
	ctx, cancel := context.WithDeadline(ctx, receipt.Deadline)
	defer cancel()
	slot, err := service.bind(ctx, tenant, agent, session, receipt, digest)
	if err != nil || slot == nil {
		return err
	}
	return service.installSlot(ctx, slot, sdp)
}

func (service *callbackBrowserLinkService) publishCommitted(ctx context.Context, slot *callbackBrowserLinkSlot, sdp string) error {
	service.mu.Lock()
	defer service.mu.Unlock()
	if service.connectedV2() && service.slot != nil && service.slot.closed.Load() {
		service.slot.close()
		service.slot = nil
	}
	if service.slot != nil || service.activation == nil || slot.intent.Tenant != service.tenant ||
		slot.scope.Runtime != service.activation.runtime || slot.adapter.Leaf != service.activation.leaf {
		return callbacksignal.ErrUnavailable
	}
	return service.installSlot(ctx, slot, sdp)
}

func (service *callbackBrowserLinkService) hasBoundSlot(proof callbackBrowserBoundReceipt) bool {
	slot := service.currentSlot()
	return slot != nil && !slot.closed.Load() && slot.signaling.Live() && proof.epoch == service.epoch &&
		slot.intent.Tenant == proof.tenant && slot.intent.Agent == proof.agent && slot.intent.Session == proof.session &&
		slot.intent.Attempt == proof.attempt && slot.intent.Interaction == proof.interaction && slot.intent.Request == proof.request &&
		slot.intent.Revision == proof.revision && slot.intent.OfferDigest == proof.digest && slot.intent.Cutoff.Equal(proof.deadline) &&
		time.Now().Before(slot.intent.Cutoff)
}

// installSlot requires service.mu. The installed profile reaches it only from
// the committed bind; the pending offer is published before runtime can log in.
func (service *callbackBrowserLinkService) installSlot(ctx context.Context, slot *callbackBrowserLinkSlot, sdp string) error {
	var err error
	newLink := callbacksignal.New
	if service.privateClaim != ([32]byte{}) {
		newLink = callbacksignal.NewPrivateStation
	}
	slot.signaling, err = newLink(slot.intent, slot.adapter,
		func(context.Context, callbacksignal.Intent) (bool, error) { return true, nil },
		func(ctx context.Context, access callbacksignal.Access) (bool, error) {
			if service.activation != nil {
				switch access.Action {
				case callbacksignal.Publish:
					return true, nil
				case callbacksignal.ReadAnswer:
					if read, _ := ctx.Value(callbackBrowserOwnerReadKey{}).(*callbackBrowserOwnerRead); read == nil {
						ready, err := service.action(ctx, slot, access.Adapter.Leaf, "authorize", nil, nil)
						if service.physicalPickup && service.connectedMedia && service.activeFor(slot.scope.Tenant) &&
							slot.readyUntil.IsZero() && callbackBrowserAnswerReadUnconfirmed(ctx, err) {
							return false, callbacksignal.ErrAnswerReadUnconfirmed
						}
						return err == nil && ready.IsZero(), err
					}
				}
			}
			return authorizeCallbackBrowserLinkAccess(ctx, slot, access, service.action)
		})
	if err != nil {
		return err
	}
	if err := slot.signaling.Start(ctx, slot.intent, sdp); err != nil {
		slot.signaling.Close()
		return err
	}
	service.slot = slot
	now := time.Now()
	slot.originalLimit = now.Add(slot.intent.Cutoff.Sub(now))
	slot.expiry = time.AfterFunc(time.Until(slot.originalLimit), func() {
		service.mu.Lock()
		defer service.mu.Unlock()
		if service.slot == slot {
			slot.mu.Lock()
			promoted := service.connectedV2() && slot.connected.id != "" && !slot.closed.Load() && slot.connected.until.After(slot.intent.Cutoff)
			slot.mu.Unlock()
			if promoted {
				return
			}
			slot.close()
			service.slot = nil
		}
	})
	return nil
}

func callbackBrowserAnswerReadUnconfirmed(ctx context.Context, err error) bool {
	if err == nil || errors.Is(err, sql.ErrNoRows) || errors.Is(err, callbacksignal.ErrUnavailable) {
		return false
	}
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return true
	}
	var pgError *pgconn.PgError
	return errors.As(err, &pgError) && (pgError.Code == "55P03" || (pgError.Code == "57014" && ctx.Err() != nil))
}

func (service *callbackBrowserLinkService) bind(ctx context.Context, tenant, agent string, session [32]byte,
	receipt routing.CallbackBrowserIntent, digest [32]byte) (*callbackBrowserLinkSlot, error) {
	tx, err := beginCallbackStationServiceTransaction(ctx, service.control, callbackBrowserLinkControlRole)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	slot := &callbackBrowserLinkSlot{
		intent: callbacksignal.Intent{Tenant: tenant, Agent: agent, Attempt: receipt.AttemptID, Interaction: receipt.InteractionID,
			Request: receipt.RequestID, Revision: receipt.Revision, Session: session, OfferDigest: digest},
		scope: voicewire.CallbackBrowserLinkScope{Tenant: tenant, Attempt: receipt.AttemptID, Request: receipt.RequestID, Revision: receipt.Revision},
	}
	var leaf, storedDigest []byte
	if service.privateClaim != ([32]byte{}) {
		if err := service.preparePrivateStation(ctx, tx, slot); err != nil {
			return nil, err
		}
	}
	var epoch int64
	err = tx.QueryRowContext(ctx, `SELECT binding,queue_id,runtime_id,native_request_id,adapter_grant_id,adapter_boot,
		leaf_fingerprint,epoch,deadline,offer_digest FROM v2_voice.bind_callback_browser_station_link($1,$2,$3,$4,$5,$6,$7,$8)`,
		tenant, agent, receipt.AttemptID, receipt.InteractionID, receipt.RequestID, receipt.Revision, session[:], service.epoch).
		Scan(&slot.intent.Binding, &slot.intent.Queue, &slot.scope.Runtime, &slot.station.Request, &slot.scope.Grant,
			&slot.scope.AdapterBoot, &leaf, &epoch, &slot.intent.Cutoff, &storedDigest)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	slot.station.Tenant, slot.station.Attempt, slot.station.Runtime = tenant, receipt.AttemptID, slot.scope.Runtime
	if err != nil || epoch != service.epoch || !slot.intent.Cutoff.Equal(receipt.Deadline) || !bytes.Equal(storedDigest, digest[:]) ||
		len(leaf) != sha256.Size || !slot.scope.Valid() || !slot.station.valid() {
		return nil, errors.New("callback browser link returned unexpected scope")
	}
	slot.adapter = callbacksignal.Adapter{Grant: slot.scope.Grant, Boot: slot.scope.AdapterBoot, Leaf: [32]byte(leaf)}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return slot, nil
}

func authorizeCallbackBrowserLinkAccess(ctx context.Context, slot *callbackBrowserLinkSlot, access callbacksignal.Access,
	action callbackBrowserLinkAction) (bool, error) {
	read, _ := ctx.Value(callbackBrowserOwnerReadKey{}).(*callbackBrowserOwnerRead)
	if read != nil && read.slot == slot && access.Action == read.action {
		// The exact owner already obtained this lease under slot.mu. The
		// rendezvous still owns the answered-phase and cutoff checks.
		return slot.lease != (callbacksignal.Lease{}) && read.readyUntil.Equal(slot.readyUntil) &&
			read.readyUntil.After(time.Now()) && !read.readyUntil.After(slot.intent.Cutoff), nil
	}
	_, err := action(ctx, slot, access.Adapter.Leaf, "authorize", nil, nil)
	return err == nil, err
}

func callbackBrowserReadiness(ctx context.Context, slot *callbackBrowserLinkSlot, operation string, action callbackBrowserLinkAction) time.Time {
	if slot.lease == (callbacksignal.Lease{}) || !slot.readyUntil.After(time.Now()) {
		return time.Time{}
	}
	ready, err := action(ctx, slot, slot.adapter.Leaf, operation, slot.lease[:], nil)
	if err != nil || !ready.Equal(slot.readyUntil) || !ready.After(time.Now()) || ready.After(slot.intent.Cutoff) {
		return time.Time{}
	}
	return ready
}

func (slot *callbackBrowserLinkSlot) close() {
	slot.closed.Store(true)
	slot.signaling.Close()
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.expiry != nil {
		slot.expiry.Stop()
	}
	slot.closeConnectedLocked()
}

func (slot *callbackBrowserLinkSlot) closeConnectedLocked() {
	slot.closed.Store(true)
	if slot.connectedExpiry != nil {
		slot.connectedExpiry.Stop()
	}
	slot.signaling.Close()
	slot.lease, slot.proof, slot.readyUntil = callbacksignal.Lease{}, [32]byte{}, time.Time{}
	slot.readyLimit, slot.connected = time.Time{}, callbackBrowserConnectedLease{}
	slot.ownerAnswered, slot.ownerPresented, slot.adapterPresented = false, false, false
}

func (service *callbackBrowserLinkService) currentSlot() *callbackBrowserLinkSlot {
	service.mu.Lock()
	defer service.mu.Unlock()
	return service.slot
}

func (service *callbackBrowserLinkService) stop(session [32]byte, attempt string) {
	service.mu.Lock()
	slot := service.slot
	if slot == nil || slot.intent.Session != session || (attempt != "" && slot.intent.Attempt != attempt) {
		service.mu.Unlock()
		return
	}
	slot.closed.Store(true)
	service.slot = nil
	service.mu.Unlock()
	slot.close()
}

func (service *callbackBrowserLinkService) ownerSlot(tenant, agent string, session [32]byte, request routing.CallbackBrowserRequest) *callbackBrowserLinkSlot {
	slot := service.currentSlot()
	if slot == nil || slot.intent.Tenant != tenant || slot.intent.Agent != agent || slot.intent.Session != session ||
		slot.intent.Attempt != request.AttemptID || slot.intent.Interaction != request.InteractionID || slot.intent.Request != request.RequestID ||
		slot.intent.Revision != request.Revision {
		return nil
	}
	return slot
}

func (service *callbackBrowserLinkService) answer(ctx context.Context, tenant, agent string, session [32]byte, receipt routing.CallbackBrowserIntent) string {
	slot := service.ownerSlot(tenant, agent, session, routing.CallbackBrowserRequest{AttemptID: receipt.AttemptID,
		InteractionID: receipt.InteractionID, RequestID: receipt.RequestID, Revision: receipt.Revision})
	if slot == nil || !slot.intent.Cutoff.Equal(receipt.Deadline) {
		return ""
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	answer, err := slot.signaling.Answer(ctx, slot.intent)
	if err != nil {
		return ""
	}
	return answer.SDP
}

func (service *callbackBrowserLinkService) activeOwnerSignal(ctx context.Context, tenant, agent string, session [32]byte,
	request routing.CallbackBrowserRequest, requireReady bool) (callbackBrowserPollResponse, bool) {
	return service.readActiveOwnerSignal(ctx, tenant, agent, session, request, requireReady)
}

func (service *callbackBrowserLinkService) activePhysicalOwnerSignal(ctx context.Context, tenant, agent string, fingerprint [32]byte,
	request routing.CallbackBrowserRequest) (callbackBrowserPollResponse, bool, error) {
	var empty callbackBrowserPollResponse
	if !service.activeFor(tenant) || !service.physicalPickup {
		return empty, false, nil
	}
	slot := service.ownerSlot(tenant, agent, fingerprint, request)
	if slot == nil {
		return empty, false, nil
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if service.connectedMedia && slot.closed.Load() {
		return empty, true, callbacksignal.ErrUnavailable
	}
	if slot.readyUntil.IsZero() {
		return empty, false, nil
	}
	if service.connectedMedia && slot.ownerAnswered && (slot.nativeConfirmed.Load() || service.privateClaim != ([32]byte{})) {
		connected, err := service.connectedLease(ctx, slot, &slot.ownerPresented)
		if err == nil {
			if service.connectedV2() {
				slot.ownerLimit = time.Now().Add(3 * time.Second)
			}
			ready := slot.readyUntil
			return callbackBrowserPollResponse{CallbackBrowserIntent: routing.CallbackBrowserIntent{AttemptID: request.AttemptID,
				InteractionID: request.InteractionID, RequestID: request.RequestID, Revision: request.Revision,
				Deadline: slot.intent.Cutoff, State: "pending"}, ReadyUntil: &ready, Connected: true,
				ConnectedUntil: &connected.until, ConnectedLeaseID: connected.id}, true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return empty, true, err
		}
	}
	if slot.lease == (callbacksignal.Lease{}) || !slot.readyUntil.After(time.Now()) {
		return empty, true, callbacksignal.ErrUnavailable
	}
	ready, connected, err := service.actionOutcome(ctx, slot, slot.adapter.Leaf, "owner-lease", slot.lease[:], nil)
	if err != nil {
		return empty, true, err
	}
	if !ready.Equal(slot.readyUntil) || !ready.After(time.Now()) || ready.After(slot.intent.Cutoff) {
		return empty, true, callbacksignal.ErrUnavailable
	}
	result, ok := callbackBrowserOwnerAnswer(ctx, slot, request, ready, true, false)
	if !ok {
		return empty, true, callbacksignal.ErrUnavailable
	}
	result.Connected = connected
	result.ConnectedMedia = service.connectedMedia
	if service.connectedMedia {
		slot.ownerAnswered = true
	}
	return result, true, nil
}

// Only the exact owner poll uses the continuing lease. Reservation metadata
// keeps its previous authorization, so continuation does not expose controls.
func (service *callbackBrowserLinkService) readActiveOwnerSignal(ctx context.Context, tenant, agent string, session [32]byte,
	request routing.CallbackBrowserRequest, requireReady bool) (callbackBrowserPollResponse, bool) {
	if !service.activeFor(tenant) {
		return callbackBrowserPollResponse{}, false
	}
	slot := service.ownerSlot(tenant, agent, session, request)
	if slot == nil {
		return callbackBrowserPollResponse{}, false
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	ready := callbackBrowserReadiness(ctx, slot, "owner-lease", service.action)
	requireReady = requireReady || (service.activation != nil && !slot.readyUntil.IsZero())
	preserveAnswer := service.activation != nil && service.connectedMedia && service.physicalPickup && !requireReady &&
		slot.readyUntil.IsZero() && slot.lease != (callbacksignal.Lease{}) && !slot.closed.Load()
	result, ok := callbackBrowserOwnerAnswer(ctx, slot, request, ready, requireReady, preserveAnswer)
	if ok && service.connectedMedia {
		slot.ownerAnswered = true
	}
	return result, ok
}

func callbackBrowserOwnerAnswer(ctx context.Context, slot *callbackBrowserLinkSlot, request routing.CallbackBrowserRequest,
	ready time.Time, requireReady, preserveAnswer bool) (callbackBrowserPollResponse, bool) {
	if requireReady && ready.IsZero() {
		return callbackBrowserPollResponse{}, false
	}
	if !ready.IsZero() {
		read := callbackBrowserOwnerRead{slot: slot, readyUntil: ready, action: callbacksignal.ReadAnswer}
		ctx = context.WithValue(ctx, callbackBrowserOwnerReadKey{}, &read)
	}
	readAnswer := slot.signaling.Answer
	if preserveAnswer {
		readAnswer = slot.signaling.AnswerWhileAuthorizationPending
	}
	answer, err := readAnswer(ctx, slot.intent)
	if err != nil || answer.SDP == "" || !answer.Cutoff.Equal(slot.intent.Cutoff) ||
		(preserveAnswer && (ctx.Err() != nil || slot.closed.Load() || !time.Now().Before(answer.Cutoff))) {
		return callbackBrowserPollResponse{}, false
	}
	var readyUntil *time.Time
	if ready.After(time.Now()) {
		readyUntil = &ready
	}
	if requireReady && readyUntil == nil {
		return callbackBrowserPollResponse{}, false
	}
	return callbackBrowserPollResponse{CallbackBrowserIntent: routing.CallbackBrowserIntent{AttemptID: request.AttemptID,
		InteractionID: request.InteractionID, RequestID: request.RequestID, Revision: request.Revision,
		Deadline: slot.intent.Cutoff, State: "pending"}, Answer: answer.SDP, ReadyUntil: readyUntil}, true
}

func (service *callbackBrowserLinkService) activeReservation(ctx context.Context, tenant, agent string, session [32]byte,
	reservation *routing.CallbackReservation) *routing.CallbackBrowserMetadata {
	if !service.activeFor(tenant) || reservation == nil || reservation.State != "reserved" {
		return nil
	}
	slot := service.currentSlot()
	if slot == nil || slot.intent.Attempt != reservation.AttemptID || slot.intent.Interaction != reservation.InteractionID ||
		!slot.intent.Cutoff.Equal(reservation.Deadline) {
		return nil
	}
	request := routing.CallbackBrowserRequest{AttemptID: reservation.AttemptID, InteractionID: reservation.InteractionID,
		RequestID: slot.intent.Request, Revision: slot.intent.Revision}
	if service.ownerSlot(tenant, agent, session, request) != slot {
		return nil
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	// Reservation metadata does not read SDP. A second signaling authorization
	// could close the rendezvous while the original station takes custody.
	if slot.closed.Load() || callbackBrowserReadiness(ctx, slot, "lease", service.action).IsZero() {
		return nil
	}
	return &routing.CallbackBrowserMetadata{Revision: request.Revision, RequestID: request.RequestID}
}

func (service *callbackBrowserLinkService) physicalOwnerReservation(ctx context.Context, tenant, agent string, session [32]byte,
	allowConnectedEnd bool) (*routing.CallbackReservation, *routing.CallbackBrowserMetadata, bool) {
	if service == nil || !service.physicalPickup || !service.activeFor(tenant) {
		return nil, nil, false
	}
	slot := service.currentSlot()
	if slot == nil {
		return nil, nil, false
	}
	request := routing.CallbackBrowserRequest{AttemptID: slot.intent.Attempt, InteractionID: slot.intent.Interaction,
		RequestID: slot.intent.Request, Revision: slot.intent.Revision}
	if service.ownerSlot(tenant, agent, session, request) != slot {
		return nil, nil, false
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if service.connectedMedia && slot.ownerPresented {
		if _, err := service.connectedLease(ctx, slot, &slot.ownerPresented); err != nil {
			return nil, nil, false
		}
	} else if service.activation != nil {
		if slot.closed.Load() || slot.lease == (callbacksignal.Lease{}) || !slot.setupLive(time.Now()) {
			return nil, nil, false
		}
		ready, connected, err := service.actionOutcome(ctx, slot, slot.adapter.Leaf, "owner-lease", slot.lease[:], nil)
		now := time.Now()
		if err != nil || !connected || !ready.Equal(slot.readyUntil) || ready.After(slot.intent.Cutoff) ||
			!now.Before(slot.intent.Cutoff) || !slot.setupLive(now) || slot.closed.Load() {
			return nil, nil, false
		}
	} else if !callbackBrowserReadiness(ctx, slot, "owner-pickup", service.action).After(time.Now()) {
		return nil, nil, false
	}
	return &routing.CallbackReservation{AttemptID: request.AttemptID, InteractionID: request.InteractionID,
			State: "connected", Deadline: slot.intent.Cutoff},
		&routing.CallbackBrowserMetadata{Revision: request.Revision, RequestID: request.RequestID},
		!service.connectedMedia || slot.setupLive(time.Now()) || (allowConnectedEnd && slot.ownerPresented)
}

func (service *callbackBrowserLinkService) claimProof(ctx context.Context, input callbackStationServiceClaim) (int64, [32]byte, time.Time, bool) {
	slot := service.currentSlot()
	if slot == nil || slot.station != input {
		return 0, [32]byte{}, time.Time{}, false
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.proof == ([32]byte{}) || !slot.readyUntil.After(time.Now()) ||
		!slot.signaling.LeaseCurrent(ctx, slot.intent, slot.adapter, slot.lease) {
		return 0, [32]byte{}, time.Time{}, false
	}
	return service.epoch, slot.proof, slot.readyUntil, true
}

func (service *callbackBrowserLinkService) action(ctx context.Context, slot *callbackBrowserLinkSlot, leaf [32]byte, action string,
	lease, digest []byte) (time.Time, error) {
	ready, _, err := service.actionOutcome(ctx, slot, leaf, action, lease, digest)
	return ready, err
}

func (service *callbackBrowserLinkService) actionOutcome(ctx context.Context, slot *callbackBrowserLinkSlot, leaf [32]byte,
	action string, lease, digest []byte) (time.Time, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	tx, err := service.beginBrowserAction(ctx, slot.scope, leaf)
	if err != nil {
		return time.Time{}, false, err
	}
	defer tx.Rollback()
	var result string
	var ready sql.NullTime
	s := slot.scope
	statement := `SELECT outcome,ready_until FROM v2_voice.callback_browser_station_link($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`
	args := []any{leaf[:], s.Tenant, s.Attempt, s.Runtime, s.Request, s.Revision, s.Grant, s.AdapterBoot, service.epoch, action, lease, digest}
	if service.activation != nil {
		statement = `SELECT outcome,ready_until FROM v2_voice.pilot_activate_callback_browser_station_link($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`
		if service.privateClaim != ([32]byte{}) {
			statement = `SELECT outcome,ready_until FROM v2_voice.private_station_media($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`
		}
		if action == "owner-lease" {
			args = append(args, slot.intent.Agent, slot.intent.Session[:], slot.intent.Interaction)
		} else {
			args = append(args, nil, nil, nil)
		}
	}
	err = tx.QueryRowContext(ctx, statement, args...).Scan(&result, &ready)
	var dbError *pgconn.PgError
	if action == "owner-lease" && service.activation != nil && service.connectedMedia && errors.As(err, &dbError) && dbError.Code == "55P03" {
		// The caller holds slot.mu. Closing a displaced slot sets the atomic
		// closed flag before waiting for this mutex. Never take service.mu here.
		originalReady, originalLimit, hard := slot.readyUntil, slot.readyLimit, slot.intent.Cutoff
		stillOwned := func() bool {
			now := time.Now()
			return ctx.Err() == nil && !slot.closed.Load() && service.activeFor(s.Tenant) && slot.scope == s &&
				leaf == slot.adapter.Leaf && bytes.Equal(lease, slot.lease[:]) && slot.lease != (callbacksignal.Lease{}) &&
				slot.readyUntil.Equal(originalReady) && slot.readyLimit.Equal(originalLimit) && slot.intent.Cutoff.Equal(hard) &&
				slot.setupLive(now) && now.Before(hard)
		}
		if tx.Rollback() != nil || !stillOwned() {
			return time.Time{}, false, err
		}
		retryCtx, stopRetry := context.WithDeadline(ctx, minCallbackBrowserDeadline(originalLimit, minCallbackBrowserDeadline(originalReady, hard)))
		defer stopRetry()
		tx, err = service.beginBrowserAction(retryCtx, s, leaf)
		if err != nil {
			return time.Time{}, false, err
		}
		defer tx.Rollback()
		if !stillOwned() || retryCtx.Err() != nil {
			return time.Time{}, false, callbacksignal.ErrUnavailable
		}
		if err := tx.QueryRowContext(retryCtx, statement, args...).Scan(&result, &ready); err != nil {
			return time.Time{}, false, err
		}
		if !ready.Valid || !ready.Time.Equal(originalReady) || !stillOwned() || retryCtx.Err() != nil {
			return time.Time{}, false, callbacksignal.ErrUnavailable
		}
		if result != "authorized" && result != "connected" {
			return time.Time{}, false, callbacksignal.ErrUnavailable
		}
		if err := tx.Commit(); err != nil {
			return time.Time{}, false, err
		}
		if !stillOwned() || retryCtx.Err() != nil {
			return time.Time{}, false, callbacksignal.ErrUnavailable
		}
		return originalReady.UTC(), result == "connected", nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	connected := action == "owner-lease" && result == "connected"
	if result != "stored" && result != "replayed" && result != "authorized" && !connected {
		return time.Time{}, false, callbacksignal.ErrUnavailable
	}
	if err := tx.Commit(); err != nil {
		return time.Time{}, false, err
	}
	return ready.Time.UTC(), connected, nil
}

func (service *callbackBrowserLinkService) beginBrowserAction(ctx context.Context, scope voicewire.CallbackBrowserLinkScope,
	leaf [32]byte) (*sql.Tx, error) {
	tx, err := beginCallbackStationServiceTransaction(ctx, service.runtime, callbackBrowserLinkRuntimeRole)
	if err != nil || service.activation == nil || !service.physicalPickup || !service.connectedMedia ||
		!service.activeFor(scope.Tenant) || scope.Runtime != service.activation.runtime || leaf != service.activation.leaf {
		return tx, err
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL join_collapse_limit = 1`); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func (slot *callbackBrowserLinkSlot) setupLive(now time.Time) bool {
	return !slot.readyLimit.IsZero() && now.Before(slot.readyUntil) && now.Before(slot.readyLimit)
}

func (service *callbackBrowserLinkService) noteConnectedConfirmation(scope voicewire.CallbackPhysicalConnectedConfirmation) {
	if service == nil || !service.connectedMedia || !service.activeFor(scope.Tenant) {
		return
	}
	slot := service.currentSlot()
	if slot != nil && !slot.closed.Load() && slot.scope.Tenant == scope.Tenant && slot.scope.Attempt == scope.Attempt &&
		slot.scope.Runtime == scope.Runtime {
		// This wake only avoids pre-confirmation database reads. A fresh exact
		// owner read remains necessary before either peer receives authority.
		slot.nativeConfirmed.Store(true)
	}
}

// The caller holds slot.mu. First presentation is distinct for each of the
// two original consumers, even when one acquired its phase before the other.
func (service *callbackBrowserLinkService) connectedV2() bool {
	return service != nil && service.privateClaim != ([32]byte{}) && os.Getenv("V2_CALLBACK_CONNECTED_V2") == "true"
}
func (service *callbackBrowserLinkService) connectedBound(slot *callbackBrowserLinkSlot, now, until time.Time) bool {
	if slot.connected.id != "" && !slot.connectedLive(now) {
		return false
	}
	if !service.connectedV2() {
		return !until.After(slot.intent.Cutoff)
	}
	return !until.After(slot.intent.Cutoff.Add(15*time.Minute)) && now.Before(slot.originalLimit.Add(15*time.Minute))
}
func (slot *callbackBrowserLinkSlot) connectedLive(now time.Time) bool {
	return now.Before(slot.connected.until) && now.Before(slot.connected.limit) && (slot.ownerLimit.IsZero() || now.Before(slot.ownerLimit) && now.Before(slot.adapterLimit))
}

// The reservation endpoint cannot refresh the browser poll or media heartbeat.
func (slot *callbackBrowserLinkSlot) watchConnectedLocked(now time.Time) {
	limit := slot.connected.limit
	if !slot.ownerLimit.IsZero() {
		limit = minCallbackBrowserDeadline(limit, minCallbackBrowserDeadline(slot.ownerLimit, slot.adapterLimit))
	}
	slot.connectedExpiry = time.AfterFunc(limit.Sub(now), func() {
		slot.mu.Lock()
		defer slot.mu.Unlock()
		if slot.closed.Load() {
			return
		}
		sample := time.Now()
		if !slot.connectedLive(sample) {
			slot.closeConnectedLocked()
			return
		}
		slot.watchConnectedLocked(sample)
	})
}
func (service *callbackBrowserLinkService) connectedLease(ctx context.Context, slot *callbackBrowserLinkSlot,
	presented *bool) (callbackBrowserConnectedLease, error) {
	var empty callbackBrowserConnectedLease
	now := time.Now()
	if slot.closed.Load() || slot.lease == (callbacksignal.Lease{}) || (!now.Before(slot.intent.Cutoff) && (!service.connectedV2() || !*presented)) ||
		(!*presented && !slot.setupLive(now)) {
		return empty, callbacksignal.ErrUnavailable
	}
	if slot.connected.id != "" && !slot.connectedLive(now) {
		slot.closeConnectedLocked()
		return empty, callbacksignal.ErrUnavailable
	}
	limit := now.Add(800 * time.Millisecond)
	if *presented {
		limit = minCallbackBrowserDeadline(limit, slot.connected.limit)
	} else {
		limit = minCallbackBrowserDeadline(limit, slot.readyLimit)
	}
	ctx, cancel := context.WithDeadline(ctx, limit)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, service.runtime, callbackBrowserLinkRuntimeRole)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	var leaseID string
	var cutoff sql.NullTime
	scope := slot.scope
	query := `SELECT lease_id,connected_until FROM v2_voice.pilot_read_callback_physical_connected($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`
	if service.privateClaim != ([32]byte{}) {
		query = `SELECT lease_id,connected_until FROM v2_voice.private_station_connected($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`
		if service.connectedV2() {
			query = `SELECT lease_id,connected_until FROM v2_voice.station_connected_v2($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`
		}
	}
	err = tx.QueryRowContext(ctx, query,
		slot.adapter.Leaf[:], scope.Tenant, scope.Attempt, scope.Runtime, scope.Request, scope.Revision, scope.Grant,
		scope.AdapterBoot, service.epoch, slot.lease[:]).Scan(&leaseID, &cutoff)
	if errors.Is(err, sql.ErrNoRows) && slot.connected.id != "" {
		slot.closeConnectedLocked()
		return empty, callbacksignal.ErrUnavailable
	}
	if err != nil {
		return empty, err
	}
	if err := tx.Commit(); err != nil {
		return empty, err
	}
	now = time.Now()
	until := cutoff.Time.UTC()
	if ctx.Err() != nil || slot.closed.Load() || (!*presented && !slot.setupLive(now)) {
		return empty, callbacksignal.ErrUnavailable
	}
	if !voicewire.IsUUID(leaseID) || leaseID == "00000000-0000-0000-0000-000000000000" || !cutoff.Valid ||
		!validCallbackStationServiceTime(until) || !now.Before(until) || !slot.readyUntil.Before(until) || !service.connectedBound(slot, now, until) ||
		(slot.connected.id != "" && (slot.connected.id != leaseID || !slot.connected.until.Equal(until) || !now.Before(slot.connected.limit))) {
		slot.closeConnectedLocked()
		return empty, callbacksignal.ErrUnavailable
	}
	if slot.connected.id == "" {
		slot.connected = callbackBrowserConnectedLease{id: leaseID, until: until, limit: now.Add(until.Sub(now))}
		if service.connectedV2() {
			slot.ownerLimit = now.Add(3 * time.Second)
			slot.adapterLimit = slot.ownerLimit
			slot.connected.limit = minCallbackBrowserDeadline(slot.connected.limit, slot.originalLimit.Add(15*time.Minute))
		}
		slot.watchConnectedLocked(now)
		// Retire SDP and setup mutations. Subsequent reads require the exact
		// retained lease in this slot and a fresh authorization from PostgreSQL.
		slot.signaling.Close()
		slot.proof = [32]byte{}
	}
	*presented = true
	return slot.connected, nil
}

func minCallbackBrowserDeadline(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func (service *callbackBrowserLinkService) privateHandler(fallback http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case voicewire.PrivateBrowserPlanPath, voicewire.CallbackBrowserLinkCheckout, voicewire.CallbackBrowserLinkAnswer, voicewire.CallbackBrowserLinkLease:
		case voicewire.CallbackBrowserLinkOwnerLease:
			if !service.physicalPickup {
				fallback.ServeHTTP(w, r)
				return
			}
		default:
			fallback.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		leaf := callbackStationVerifiedLeaf(r.TLS, voicewire.CallbackBrowserLinkAdapterName)
		if leaf == nil || (service.activation != nil && !service.activation.verifyAdapter(r.TLS)) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		fingerprint := sha256.Sum256(leaf.Raw)
		switch r.URL.Path {
		case voicewire.PrivateBrowserPlanPath:
			service.privateBrowserPlan(w, r, fingerprint)
		case voicewire.CallbackBrowserLinkCheckout:
			service.checkout(w, r, fingerprint)
		case voicewire.CallbackBrowserLinkAnswer:
			service.acceptAnswer(w, r, fingerprint)
		case voicewire.CallbackBrowserLinkLease:
			service.adapterLease(w, r, fingerprint, false)
		case voicewire.CallbackBrowserLinkOwnerLease:
			service.adapterLease(w, r, fingerprint, true)
		}
	})
}

func readCallbackBrowserLinkRequest(w http.ResponseWriter, r *http.Request, destination any) bool {
	if (r.Host != voicewire.ServerName && r.Host != voicewire.ServerName+":9443") ||
		r.URL.EscapedPath() != r.URL.Path || r.URL.RawQuery != "" || r.URL.ForceQuery {
		w.WriteHeader(http.StatusNotFound)
		return false
	}
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" || len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Encoding") != "" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
	if err != nil || json.Unmarshal(body, destination) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	// Exact encoding also excludes duplicate fields, aliases and unknown fields.
	canonical, err := json.Marshal(destination)
	if err != nil || !bytes.Equal(canonical, body) {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	return true
}

func callbackBrowserLinkFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, callbacksignal.ErrUnavailable) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
}

func callbackCheckoutFailureCode(err error) string {
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, callbacksignal.ErrUnavailable) {
		return ""
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "request-ended"
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		switch pgError.Code {
		case "28P01", "28000":
			return "database-authentication"
		case "42501":
			return "database-privilege"
		case "55P03", "57014", "40P01", "40001":
			return "database-contention"
		case "53300", "57P03", "08006":
			return "database-unavailable"
		default:
			return "database-error"
		}
	}
	var networkError *net.OpError
	if errors.As(err, &networkError) {
		return "database-network"
	}
	return "internal-error"
}

func (service *callbackBrowserLinkService) reportCheckoutFailure(stage string, err error) {
	if service.activation != nil {
		if code := callbackCheckoutFailureCode(err); code != "" {
			log.Printf("callback Browser checkout failed stage=%s code=%s", stage, code)
		}
	}
}

func (service *callbackBrowserLinkService) adapterSlot(scope voicewire.CallbackBrowserLinkScope, leaf [32]byte) *callbackBrowserLinkSlot {
	slot := service.currentSlot()
	if slot == nil || slot.scope != scope || slot.adapter.Leaf != leaf {
		return nil
	}
	return slot
}

func (service *callbackBrowserLinkService) checkout(w http.ResponseWriter, r *http.Request, leaf [32]byte) {
	var scope voicewire.CallbackBrowserLinkScope
	if !readCallbackBrowserLinkRequest(w, r, &scope) {
		return
	}
	if !scope.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	slot := service.adapterSlot(scope, leaf)
	if slot == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if service.activation != nil {
		// A denied pre-arm probe must leave the sole offer for later checkout.
		if _, err := service.action(r.Context(), slot, leaf, "authorize", nil, nil); err != nil {
			service.reportCheckoutFailure("authorize", err)
			callbackBrowserLinkFailure(w, err)
			return
		}
	}
	offer, err := slot.signaling.Take(r.Context(), slot.intent, slot.adapter)
	if err != nil {
		callbackBrowserLinkFailure(w, err)
		return
	}
	if _, err := service.action(r.Context(), slot, leaf, "checkout", offer.Lease[:], nil); err != nil {
		service.reportCheckoutFailure("commit", err)
		slot.closed.Store(true)
		slot.signaling.Close()
		callbackBrowserLinkFailure(w, err)
		return
	}
	if !offer.Cutoff.After(time.Now()) {
		slot.closed.Store(true)
		slot.signaling.Close()
		w.WriteHeader(http.StatusNotFound)
		return
	}
	slot.lease = offer.Lease
	write(w, http.StatusOK, voicewire.CallbackBrowserLinkOffer{
		Offer: offer.SDP, Deadline: offer.Cutoff, Lease: hex.EncodeToString(offer.Lease[:]),
	})
}

func parseCallbackBrowserLinkLease(raw string) (callbacksignal.Lease, bool) {
	var lease callbacksignal.Lease
	value, err := hex.DecodeString(raw)
	if err != nil || len(value) != len(lease) || raw != hex.EncodeToString(value) {
		return lease, false
	}
	copy(lease[:], value)
	return lease, lease != (callbacksignal.Lease{})
}

func (service *callbackBrowserLinkService) acceptAnswer(w http.ResponseWriter, r *http.Request, leaf [32]byte) {
	var input voicewire.CallbackBrowserLinkAnswerRequest
	if !readCallbackBrowserLinkRequest(w, r, &input) {
		return
	}
	lease, valid := parseCallbackBrowserLinkLease(input.Lease)
	private := service.privateClaim != ([32]byte{})
	if !valid || !input.Valid() || (private && !voicewire.PrivateBrowserAnswer(input.Answer)) || (!private && !voicewire.BrowserSDP(input.Answer, true)) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	slot := service.adapterSlot(input.CallbackBrowserLinkScope, leaf)
	if slot == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if err := slot.signaling.AcceptAnswer(r.Context(), slot.intent, slot.adapter, lease, input.Answer); err != nil {
		callbackBrowserLinkFailure(w, err)
		return
	}
	digest := sha256.Sum256([]byte(input.Answer))
	if _, err := service.action(r.Context(), slot, leaf, "answer", lease[:], digest[:]); err != nil {
		slot.signaling.Close()
		callbackBrowserLinkFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (service *callbackBrowserLinkService) adapterLease(w http.ResponseWriter, r *http.Request, leaf [32]byte, continuation bool) {
	var input voicewire.CallbackBrowserLinkLeaseRequest
	if !readCallbackBrowserLinkRequest(w, r, &input) {
		return
	}
	lease, valid := parseCallbackBrowserLinkLease(input.Lease)
	if !valid || !input.Valid() || (continuation && input.Ready) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	slot := service.adapterSlot(input.CallbackBrowserLinkScope, leaf)
	if slot == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if continuation {
		if service.connectedMedia && (slot.nativeConfirmed.Load() || service.privateClaim != ([32]byte{})) {
			if slot.closed.Load() || lease != slot.lease {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			connected, err := service.connectedLease(r.Context(), slot, &slot.adapterPresented)
			if err == nil {
				if service.connectedV2() {
					slot.adapterLimit = time.Now().Add(3 * time.Second)
				}
				write(w, http.StatusOK, voicewire.CallbackBrowserLinkReady{Deadline: slot.intent.Cutoff, ReadyUntil: slot.readyUntil,
					ConnectedUntil: &connected.until, ConnectedLeaseID: connected.id})
				return
			}
			if !errors.Is(err, sql.ErrNoRows) {
				callbackBrowserLinkFailure(w, err)
				return
			}
		}
		if lease != slot.lease || !slot.readyUntil.After(time.Now()) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		ready, err := service.action(r.Context(), slot, leaf, "owner-lease", lease[:], nil)
		if err != nil {
			callbackBrowserLinkFailure(w, err)
			return
		}
		read := callbackBrowserOwnerRead{slot: slot, readyUntil: ready, action: callbacksignal.CheckLease}
		ctx := context.WithValue(r.Context(), callbackBrowserOwnerReadKey{}, &read)
		if !slot.signaling.LeaseCurrent(ctx, slot.intent, slot.adapter, lease) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		write(w, http.StatusOK, voicewire.CallbackBrowserLinkReady{Deadline: slot.intent.Cutoff, ReadyUntil: ready})
		return
	}
	if slot.closed.Load() || !slot.signaling.LeaseCurrent(r.Context(), slot.intent, slot.adapter, lease) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	action := "lease"
	var digest []byte
	proof := slot.proof
	if input.Ready {
		action = "ready"
		if proof == ([32]byte{}) {
			if _, err := rand.Read(proof[:]); err != nil || proof == ([32]byte{}) {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		digest = proof[:]
	}
	readyUntil, err := service.action(r.Context(), slot, leaf, action, lease[:], digest)
	if err != nil {
		callbackBrowserLinkFailure(w, err)
		return
	}
	if !readyUntil.After(time.Now()) || readyUntil.After(slot.intent.Cutoff) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if input.Ready {
		if service.connectedMedia {
			if slot.readyLimit.IsZero() {
				now := time.Now()
				slot.readyLimit = now.Add(readyUntil.Sub(now))
			} else if !slot.readyUntil.Equal(readyUntil) || !slot.setupLive(time.Now()) {
				slot.closeConnectedLocked()
				w.WriteHeader(http.StatusNotFound)
				return
			}
		}
		slot.proof, slot.readyUntil = proof, readyUntil
	}
	write(w, http.StatusOK, voicewire.CallbackBrowserLinkReady{Deadline: slot.intent.Cutoff, ReadyUntil: readyUntil})
}
