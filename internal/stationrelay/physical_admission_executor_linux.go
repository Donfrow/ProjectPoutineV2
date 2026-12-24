package stationrelay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

// The durable receipt requires the first SIP 180 before this point.
const physicalNoAnswerMinimumReady = 2350 * time.Millisecond

// PhysicalAdmissionProvision binds one native signer to the separately
// prepared grant scope, station credentials, and observed switch generation.
type PhysicalAdmissionProvision struct {
	voicewire.CallbackPhysicalTransferScope
	SwitchCore         string    `json:"switchCore"`
	AdapterBoot        string    `json:"adapterBoot"`
	StationTokenDigest string    `json:"stationTokenDigest"`
	ReadinessDigest    string    `json:"readinessDigest"`
	IssuedAt           time.Time `json:"issuedAt"`
	PhysicalBridge     bool      `json:"physicalBridge,omitempty"`
}

type PhysicalAdmissionCredentials struct {
	ESLPassword string
	SigningKey  [32]byte
}

func (p PhysicalAdmissionProvision) Valid() bool {
	return p.CallbackPhysicalTransferScope.Valid() && voicewire.IsUUID(p.SwitchCore) && voicewire.IsUUID(p.AdapterBoot) &&
		validHex(p.StationTokenDigest) && validHex(p.ReadinessDigest) && validSocketTime(p.IssuedAt) && p.IssuedAt.Before(p.Deadline)
}

func (p PhysicalAdmissionProvision) matches(grant voicewire.CallbackPhysicalTransferResponse) bool {
	return validPhysicalRecipientGrant(p.CallbackPhysicalTransferScope, grant) && grant.SwitchCore == p.SwitchCore &&
		grant.AdapterBoot == p.AdapterBoot && grant.ReadinessDigest == p.ReadinessDigest && p.IssuedAt.Before(*grant.ExecuteUntil)
}

// ExecutePhysicalAdmission opens only the fixed local native connection and
// sends one admission-only join and one literal guarded recipient originate.
// A lost reply leaves any forwarded action in effect and is never retried.
func ExecutePhysicalAdmission(ctx context.Context, provision PhysicalAdmissionProvision, creds PhysicalAdmissionCredentials, ready, joined, originated func()) error {
	return executePhysicalAdmission(ctx, provision, creds, ready, joined, originated, readPhysicalRecipientGrant, dialPhysicalAdmission, time.Now)
}

// ExecutePhysicalNoAnswerAdmission requires the subscribed recipient witness
// to acknowledge the exact signed read scope before the single native write.
// The gate must honor cancellation and return only after consuming readiness.
// The sent callback confirms the write only. The independent witness must
// establish the recipient outcome, including when the native reply is lost.
func ExecutePhysicalNoAnswerAdmission(ctx context.Context, provision PhysicalAdmissionProvision, creds PhysicalAdmissionCredentials,
	browserReadyUntil time.Time, gate func(context.Context, PhysicalNoAnswerRecipientScope) error, ready, joined, sent func()) error {
	return executePhysicalNoAnswerAdmission(ctx, provision, creds, browserReadyUntil, gate, ready, joined, sent,
		readPhysicalRecipientGrant, dialPhysicalAdmission, time.Now)
}

func dialPhysicalAdmission(ctx context.Context) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
}

func executePhysicalAdmission(ctx context.Context, p PhysicalAdmissionProvision, creds PhysicalAdmissionCredentials, ready, joined, originated func(),
	handoff func(context.Context, voicewire.CallbackPhysicalTransferScope) (voicewire.CallbackPhysicalTransferResponse, error),
	dial nativeDial, now func() time.Time) error {
	return executePhysicalAdmissionWithGate(ctx, p, creds, ready, joined, originated, handoff, dial, now, nil)
}

type physicalNoAnswerGate struct {
	readyUntil time.Time
	wait       func(context.Context, PhysicalNoAnswerRecipientScope) error
}

func executePhysicalNoAnswerAdmission(ctx context.Context, p PhysicalAdmissionProvision, creds PhysicalAdmissionCredentials,
	browserReadyUntil time.Time, gate func(context.Context, PhysicalNoAnswerRecipientScope) error, ready, joined, sent func(),
	handoff func(context.Context, voicewire.CallbackPhysicalTransferScope) (voicewire.CallbackPhysicalTransferResponse, error),
	dial nativeDial, now func() time.Time) error {
	if !p.PhysicalBridge || gate == nil || !validSocketTime(browserReadyUntil) ||
		!p.IssuedAt.Before(browserReadyUntil) || !browserReadyUntil.Before(p.Deadline) ||
		browserReadyUntil.Sub(p.IssuedAt) > voicewire.CallbackStationBrowserReadyLimit {
		return errors.New("physical no-answer requires an exact Browser Ready window and recipient gate")
	}
	return executePhysicalAdmissionWithGate(ctx, p, creds, ready, joined, sent, handoff, dial, now,
		&physicalNoAnswerGate{readyUntil: browserReadyUntil, wait: gate})
}

func executePhysicalAdmissionWithGate(ctx context.Context, p PhysicalAdmissionProvision, creds PhysicalAdmissionCredentials, ready, joined, originated func(),
	handoff func(context.Context, voicewire.CallbackPhysicalTransferScope) (voicewire.CallbackPhysicalTransferResponse, error),
	dial nativeDial, now func() time.Time, gate *physicalNoAnswerGate) error {
	if !p.Valid() || !validHex(creds.ESLPassword) || creds.SigningKey == ([32]byte{}) || ready == nil || joined == nil || originated == nil {
		return errors.New("physical admission executor provision is invalid")
	}
	start := now()
	remaining := p.Deadline.Sub(start)
	if ctx.Err() != nil || start.Before(p.IssuedAt) || remaining <= 0 || remaining > time.Minute {
		return errors.New("physical admission original window is unavailable")
	}
	ctx, cancel := context.WithDeadline(ctx, start.Add(remaining))
	defer cancel()
	ready()
	grant, err := handoff(ctx, p.CallbackPhysicalTransferScope)
	if err != nil || ctx.Err() != nil || !p.matches(grant) {
		return errors.New("physical admission executor did not receive a fresh exact grant")
	}
	received := now()
	effective := *grant.ExecuteUntil
	if gate != nil && (effective.After(gate.readyUntil) || !gate.hasRingingWindow(received)) {
		return errors.New("physical no-answer grant does not leave the original ringing window")
	}
	remaining = effective.Sub(received)
	if received.Before(p.IssuedAt) || remaining <= 0 || remaining > time.Second {
		return errors.New("physical admission effective window is unavailable")
	}
	// Bound effective time using the sample before the handoff and the
	// current wall clock. A rollback during receipt cannot extend the grant.
	monoCutoff := earlierPhysicalAdmissionCutoff(start.Add(effective.Sub(start)), received.Add(remaining))
	ctx, cancelEffective := context.WithDeadline(ctx, monoCutoff)
	defer cancelEffective()
	within := func() bool {
		at := now()
		return ctx.Err() == nil && !at.Before(p.IssuedAt) && effective.After(at) && monoCutoff.After(at)
	}
	if !within() {
		return errors.New("physical admission effective window closed before inspection")
	}
	statusCommand := signedStationExecutorCommand(creds.SigningKey, "status", p.SwitchCore, p.Runtime,
		p.AdapterBoot, p.Attempt, p.StationTokenDigest, "0", "-")
	fields := strings.Split(statusCommand, " ")
	native := nativeSource{
		password: creds.ESLPassword, dial: dial,
		scope: Scope{
			Tenant: p.Tenant, Attempt: p.Attempt, Runtime: p.Runtime, Core: p.SwitchCore, Generation: p.AdapterBoot,
			Digest: p.StationTokenDigest, StatusMAC: fields[len(fields)-1], IssuedAt: p.IssuedAt, Deadline: p.Deadline,
		},
	}
	boot, err := native.apiWithin(ctx, "global_getvar core_uuid", within)
	if err != nil || boot != p.SwitchCore {
		return errors.New("physical admission could not confirm the exact live switch boot")
	}
	status, err := native.status(ctx)
	if err != nil || !within() || status.state != "committed" || status.leg != grant.Station ||
		status.commitAt.Before(p.IssuedAt) || status.commitAt.After(now()) || !status.commitAt.Before(effective) {
		return errors.New("physical admission could not verify the exact committed station")
	}
	join := signedPhysicalAdmissionWindow(creds.SigningKey, p, effective)
	if reply, err := native.apiWithin(ctx, join, within); err != nil || reply != "+OK station-ok" {
		return errors.New("physical admission join was unconfirmed")
	}
	joined()
	if gate != nil {
		scope := physicalNoAnswerScope(p, grant, gate.readyUntil, creds.SigningKey)
		forwardUntil := gate.readyUntil.Add(-physicalNoAnswerMinimumReady)
		forwardCtx, cancelForward := context.WithDeadline(ctx, earlierPhysicalAdmissionCutoff(
			start.Add(forwardUntil.Sub(start)), received.Add(forwardUntil.Sub(received))))
		defer cancelForward()
		canForward := func() bool { return forwardCtx.Err() == nil && within() && gate.hasRingingWindow(now()) }
		if !scope.valid(now()) || !canForward() || !gate.confirm(forwardCtx, scope) || !canForward() {
			return errors.New("physical no-answer recipient readiness was not confirmed before forwarding")
		}
		if err := sendPhysicalNoAnswerOriginate(forwardCtx, native, p, canForward); err != nil {
			return err
		}
		originated()
		return nil
	}
	if reply, err := native.apiWithin(ctx, physicalAdmissionOriginate(p), within); err != nil || reply != "+OK "+p.Recipient {
		return errors.New("physical admission originate was unconfirmed")
	}
	originated()
	return nil
}

func (gate physicalNoAnswerGate) hasRingingWindow(now time.Time) bool {
	return now.Before(gate.readyUntil.Add(-physicalNoAnswerMinimumReady))
}

func (gate physicalNoAnswerGate) confirm(ctx context.Context, scope PhysicalNoAnswerRecipientScope) bool {
	result := make(chan error, 1)
	go func() { result <- gate.wait(ctx, scope) }()
	select {
	case err := <-result:
		return err == nil && ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func physicalNoAnswerScope(p PhysicalAdmissionProvision, grant voicewire.CallbackPhysicalTransferResponse, readyUntil time.Time,
	key [32]byte) PhysicalNoAnswerRecipientScope {
	message := strings.Join([]string{"station-v2 physical-no-answer", p.SwitchCore, p.Runtime, p.AdapterBoot,
		p.Attempt, p.StationTokenDigest, grant.Station, p.Recipient, p.ReadinessNonce}, " ")
	mac := hmac.New(sha256.New, key[:])
	_, _ = io.WriteString(mac, message)
	return PhysicalNoAnswerRecipientScope{
		CallbackNoAnswerScope: voicewire.CallbackNoAnswerScope{
			Tenant: p.Tenant, Attempt: p.Attempt, Runtime: p.Runtime, SwitchCore: p.SwitchCore, AdapterBoot: p.AdapterBoot,
		},
		Station: grant.Station, Recipient: p.Recipient, ReadinessNonce: p.ReadinessNonce, OriginalDeadline: p.Deadline,
		ReadyUntil: readyUntil, TokenDigest: p.StationTokenDigest, ReadMAC: hex.EncodeToString(mac.Sum(nil)),
	}
}

func sendPhysicalNoAnswerOriginate(ctx context.Context, native nativeSource, p PhysicalAdmissionProvision, canForward func() bool) error {
	conn, _, err := native.connect(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err := conn.SetWriteDeadline(deadline); err != nil || !canForward() {
		return errors.New("physical no-answer window closed before originating")
	}
	command := "api " + physicalAdmissionOriginate(p) + "\n\n"
	if count, err := io.WriteString(conn, command); err != nil || count != len(command) {
		return errors.New("physical no-answer originate write was unconfirmed")
	}
	return nil
}

func earlierPhysicalAdmissionCutoff(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func signedPhysicalAdmissionWindow(key [32]byte, p PhysicalAdmissionProvision, cutoff time.Time) string {
	// The windowed verb signs the original Park cutoff and the separately
	// bounded recipient cutoff in precisely the switch's native order.
	verb := "join-admission-window"
	pair := p.Recipient
	if p.PhysicalBridge {
		verb = "join-admission-window-physical"
		pair += " " + p.ReadinessNonce
	}
	return signedStationExecutorCommand(key, verb, p.SwitchCore, p.Runtime, p.AdapterBoot,
		p.Attempt, p.StationTokenDigest, strconv.FormatInt(p.Deadline.UnixMicro(), 10),
		strconv.FormatInt(cutoff.UnixMicro(), 10)+" "+pair)
}

func physicalAdmissionOriginate(p PhysicalAdmissionProvision) string {
	return fmt.Sprintf("originate {origination_uuid=%s,sip_invite_call_id=%s,sip_h_X-Poutine-Callback-Attempt=%s,"+
		"poutine_callback_attempt=%s,poutine_voice_observer=v2-callback-recipient,ignore_early_media=true,"+
		"originate_timeout=3,leg_timeout=3,hangup_after_bridge=true,absolute_codec_string=PCMU,"+
		"poutine_callback_cutoff=%d}sofia/voice-callback-guard/sip:recipient@127.0.0.1:5078 7006 XML voice-callback-qualification",
		p.Recipient, p.Recipient, p.Attempt, p.Attempt, p.Deadline.Unix())
}
