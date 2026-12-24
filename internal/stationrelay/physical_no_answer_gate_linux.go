package stationrelay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
)

const (
	physicalNoAnswerGateRoot = "/station-no-answer-gate/gate"
	physicalNoAnswerGateMax  = 2048
	physicalNoAnswerGateGID  = 65532
	physicalNoAnswerSender   = 65538
	physicalNoAnswerObserver = 65555
)

// PhysicalNoAnswerPlan identifies the native stream and the single recipient
// already selected by the protected custody plan before its grant.
type PhysicalNoAnswerPlan struct {
	voicewire.CallbackNoAnswerScope
	OperatorNonce    string    `json:"operatorNonce"`
	Recipient        string    `json:"recipient"`
	ReadinessNonce   string    `json:"readinessNonce"`
	OriginalDeadline time.Time `json:"originalDeadline"`
}

func (plan PhysicalNoAnswerPlan) Valid() bool {
	return plan.CallbackNoAnswerScope.Valid() && voicewire.IsUUID(plan.OperatorNonce) && voicewire.IsUUID(plan.Recipient) &&
		plan.Recipient != plan.Attempt && voicewire.IsUUID(plan.ReadinessNonce) && validSocketTime(plan.OriginalDeadline)
}

func (plan PhysicalNoAnswerPlan) matches(scope PhysicalNoAnswerRecipientScope, now time.Time) bool {
	return scope.valid(now) && scope.CallbackNoAnswerScope == plan.CallbackNoAnswerScope && scope.Recipient == plan.Recipient &&
		scope.ReadinessNonce == plan.ReadinessNonce && scope.OriginalDeadline.Equal(plan.OriginalDeadline)
}

type noAnswerGateRequest struct {
	Version      int                            `json:"version"`
	Nonce        string                         `json:"nonce"`
	ForwardUntil time.Time                      `json:"forwardUntil"`
	Scope        PhysicalNoAnswerRecipientScope `json:"scope"`
}

type noAnswerGateDigest struct {
	Version int    `json:"version"`
	Digest  string `json:"digest"`
}

type noAnswerGateEndpoint struct {
	path                    string
	owner, group, senderUID uint32
}

var physicalNoAnswerEndpoint = noAnswerGateEndpoint{physicalNoAnswerGateRoot, physicalNoAnswerObserver, physicalNoAnswerGateGID, physicalNoAnswerSender}

// PhysicalNoAnswerGate holds the already identity-checked prewarm connection.
type PhysicalNoAnswerGate struct {
	conn *net.UnixConn
	plan PhysicalNoAnswerPlan
	peer uint32
	used atomic.Bool
}

// OpenPhysicalNoAnswerGate authenticates the prepared observer before the grant.
func OpenPhysicalNoAnswerGate(ctx context.Context, plan PhysicalNoAnswerPlan) (*PhysicalNoAnswerGate, error) {
	if os.Geteuid() != physicalNoAnswerSender || os.Getegid() != physicalNoAnswerGateGID {
		return nil, errors.New("physical no-answer gate requires its admission identity")
	}
	return physicalNoAnswerEndpoint.open(ctx, plan)
}

func (endpoint noAnswerGateEndpoint) open(ctx context.Context, plan PhysicalNoAnswerPlan) (*PhysicalNoAnswerGate, error) {
	ctx, stop := noAnswerPlanContext(ctx, plan)
	defer stop()
	if ctx.Err() != nil {
		return nil, errors.New("physical no-answer prewarm window is unavailable")
	}
	dir, err := openControlDir(endpoint.path, endpoint.owner, endpoint.group)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	before, err := socketIdentity(dir, endpoint.owner, endpoint.group)
	if err != nil {
		return nil, err
	}
	dial := net.Dialer{Deadline: packetDeadline(ctx), Control: stationRelayPassCredentials}
	conn, err := dial.DialContext(ctx, "unixpacket", pinnedSocketPath(dir))
	if err != nil {
		return nil, err
	}
	socket := conn.(*net.UnixConn)
	after, err := socketIdentity(dir, endpoint.owner, endpoint.group)
	if err != nil || before.Dev != after.Dev || before.Ino != after.Ino || !peerUID(socket, endpoint.owner) ||
		socket.SetDeadline(dial.Deadline) != nil {
		_ = socket.Close()
		return nil, errors.New("physical no-answer prewarm socket identity changed")
	}
	stopSocket := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stopSocket()
	prewarm, err := readHandoffPacket(socket, physicalNoAnswerGateMax, endpoint.owner)
	if err != nil || !bytes.Equal(prewarm, noAnswerDigestPacket(noAnswerJSON(plan))) {
		_ = socket.Close()
		return nil, errors.New("physical no-answer prewarm plan did not match")
	}
	return &PhysicalNoAnswerGate{conn: socket, plan: plan, peer: endpoint.owner}, nil
}

func (gate *PhysicalNoAnswerGate) Close() error { return gate.conn.Close() }

// Confirm is the admission executor's only allowed scope exchange.
func (gate *PhysicalNoAnswerGate) Confirm(ctx context.Context, scope PhysicalNoAnswerRecipientScope) error {
	deadline, ok := ctx.Deadline()
	if !gate.used.CompareAndSwap(false, true) || !ok || ctx.Err() != nil || !gate.plan.matches(scope, time.Now()) {
		return errors.New("physical no-answer gate declined the original scope")
	}
	request := noAnswerGateRequest{Version: 1, Nonce: gate.plan.OperatorNonce,
		ForwardUntil: deadline.UTC().Truncate(time.Microsecond), Scope: scope}
	if !request.valid(gate.plan, time.Now()) || gate.conn.SetDeadline(deadline) != nil {
		return errors.New("physical no-answer gate forwarding deadline is unavailable")
	}
	stop := context.AfterFunc(ctx, func() { _ = gate.Close() })
	defer stop()
	body := noAnswerJSON(request)
	if !writeNoAnswerPacket(gate.conn, body) || gate.conn.CloseWrite() != nil {
		return errors.New("physical no-answer gate scope was not sent")
	}
	ack, err := readHandoffPacket(gate.conn, physicalNoAnswerGateMax, gate.peer)
	if err != nil || !bytes.Equal(ack, noAnswerDigestPacket(body)) || !handoffEOF(gate.conn, gate.peer) || ctx.Err() != nil {
		return errors.New("physical no-answer gate did not acknowledge the exact scope")
	}
	return nil
}

// ObservePhysicalNoAnswerGate accepts exactly one admission peer after the
// original native stream is already subscribed.
func ObservePhysicalNoAnswerGate(ctx context.Context, plan PhysicalNoAnswerPlan, stream *PreparedPhysicalNoAnswerRecipient,
	prewarmed, subscribed func()) (PhysicalNoAnswerRecipientScope, voicewire.CallbackNoAnswerRecipient, error) {
	if os.Geteuid() != physicalNoAnswerObserver || os.Getegid() != physicalNoAnswerGateGID || stream == nil || stream.core != plan.SwitchCore {
		return PhysicalNoAnswerRecipientScope{}, voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer gate requires its observer identity")
	}
	return physicalNoAnswerEndpoint.observe(ctx, plan, prewarmed, subscribed, stream.Capture)
}

func (endpoint noAnswerGateEndpoint) observe(ctx context.Context, plan PhysicalNoAnswerPlan, prewarmed, subscribed func(),
	capture func(context.Context, PhysicalNoAnswerRecipientScope, func()) (voicewire.CallbackNoAnswerRecipient, error),
) (PhysicalNoAnswerRecipientScope, voicewire.CallbackNoAnswerRecipient, error) {
	var scope PhysicalNoAnswerRecipientScope
	var receipt voicewire.CallbackNoAnswerRecipient
	ctx, cancel := noAnswerPlanContext(ctx, plan)
	defer cancel()
	if ctx.Err() != nil || prewarmed == nil || subscribed == nil {
		return scope, receipt, errors.New("physical no-answer prewarm window is unavailable")
	}
	dir, err := openControlDir(endpoint.path, endpoint.owner, endpoint.group)
	if err != nil {
		return scope, receipt, err
	}
	defer unix.Close(dir)
	listener, err := listenPair(dir, endpoint.owner, endpoint.group)
	if err != nil {
		return scope, receipt, err
	}
	defer unix.Unlinkat(dir, socketName, 0)
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	prewarmed()
	socket, err := listener.AcceptUnix()
	if err != nil {
		return scope, receipt, err
	}
	defer socket.Close()
	_ = listener.Close()
	stopSocket := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stopSocket()
	deadline, _ := ctx.Deadline()
	if !peerUID(socket, endpoint.senderUID) || socket.SetDeadline(deadline) != nil ||
		!writeNoAnswerPacket(socket, noAnswerDigestPacket(noAnswerJSON(plan))) {
		return scope, receipt, errors.New("physical no-answer gate refused the admission peer")
	}
	body, err := readHandoffPacket(socket, physicalNoAnswerGateMax, endpoint.senderUID)
	var request noAnswerGateRequest
	if err != nil || json.Unmarshal(body, &request) != nil || !bytes.Equal(body, noAnswerJSON(request)) ||
		!request.valid(plan, time.Now()) || socket.SetDeadline(request.ForwardUntil) != nil || !handoffEOF(socket, endpoint.senderUID) {
		return scope, receipt, errors.New("physical no-answer gate refused the admission scope")
	}
	var acknowledged bool
	receipt, err = capture(ctx, request.Scope, func() {
		if !request.valid(plan, time.Now()) || !writeNoAnswerPacket(socket, noAnswerDigestPacket(body)) || socket.CloseWrite() != nil {
			cancel()
			return
		}
		acknowledged = true
		subscribed()
	})
	if !acknowledged {
		return scope, voicewire.CallbackNoAnswerRecipient{}, errors.New("physical no-answer native readiness was not acknowledged")
	}
	return request.Scope, receipt, err
}

func (request noAnswerGateRequest) valid(plan PhysicalNoAnswerPlan, now time.Time) bool {
	return request.Version == 1 && request.Nonce == plan.OperatorNonce && plan.matches(request.Scope, now) &&
		validSocketTime(request.ForwardUntil) && request.ForwardUntil.After(now) && request.ForwardUntil.Sub(now) <= time.Second &&
		!request.ForwardUntil.After(request.Scope.ReadyUntil.Add(-physicalNoAnswerMinimumReady))
}

func noAnswerPlanContext(ctx context.Context, plan PhysicalNoAnswerPlan) (context.Context, context.CancelFunc) {
	now := time.Now()
	if !plan.Valid() || plan.OriginalDeadline.Sub(now) > time.Minute {
		return context.WithDeadline(ctx, now)
	}
	return context.WithDeadline(ctx, now.Add(plan.OriginalDeadline.Sub(now)))
}

func noAnswerJSON(value any) []byte {
	body, _ := json.Marshal(value)
	return body
}

func noAnswerDigestPacket(body []byte) []byte {
	digest := sha256.Sum256(body)
	return noAnswerJSON(noAnswerGateDigest{Version: 1, Digest: hex.EncodeToString(digest[:])})
}

func writeNoAnswerPacket(socket *net.UnixConn, body []byte) bool {
	if len(body) == 0 || len(body) > physicalNoAnswerGateMax {
		return false
	}
	n, err := socket.Write(body)
	return err == nil && n == len(body)
}
