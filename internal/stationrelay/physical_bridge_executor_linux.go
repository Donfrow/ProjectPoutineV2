package stationrelay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

type PhysicalBridgeCredentials struct {
	ESLPassword string
	SigningKey  [32]byte
}

// ExecutePhysicalBridge spends the verified grant before sending the sole
// fixed command. Only the native exact queue response acknowledges submission.
func ExecutePhysicalBridge(ctx context.Context, scope PhysicalBridgeScope, proof PhysicalBridgeProof,
	grant voicewire.CallbackPhysicalBridgeGrantResponse, creds PhysicalBridgeCredentials, spend func() error) error {
	return executePhysicalBridge(ctx, scope, proof, grant, creds, spend,
		func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
		}, time.Now)
}

func executePhysicalBridge(ctx context.Context, scope PhysicalBridgeScope, proof PhysicalBridgeProof,
	grant voicewire.CallbackPhysicalBridgeGrantResponse, creds PhysicalBridgeCredentials, spend func() error,
	dial nativeDial, now func() time.Time) error {
	input, valid := voicewire.NewCallbackPhysicalBridgeGrantRequest(scope.Request, proof.Envelope)
	if !valid || !proof.matches(scope) || !grant.Matches(input) || !validHex(creds.ESLPassword) ||
		creds.SigningKey == ([32]byte{}) || spend == nil {
		return errors.New("physical bridge did not receive a fresh exact grant")
	}
	nativeScope := proof.Envelope.Proof.AdmissionScope
	if grant.SwitchCore != nativeScope.SwitchCore || grant.AdapterBoot != nativeScope.AdapterBoot ||
		grant.Station != nativeScope.Station || grant.Recipient != nativeScope.Recipient ||
		!grant.OriginalDeadline.Equal(nativeScope.OriginalDeadline) ||
		grant.ExecuteUntil.After(proof.Envelope.Proof.ObservedAt.Add(time.Second)) {
		return errors.New("physical bridge grant did not match its original scope")
	}
	cutoff := *grant.ExecuteUntil
	var setupUntil time.Time
	if scope.SetupUntil != nil {
		setupUntil = *scope.SetupUntil
		if setupUntil.Before(cutoff) {
			return errors.New("physical bridge grant exceeds its original setup deadline")
		}
	}
	sampledAt := now()
	remaining := cutoff.Sub(sampledAt)
	if ctx.Err() != nil || sampledAt.Before(*proof.Ack.RecordedAt) || remaining <= 0 || remaining > time.Second {
		return errors.New("physical bridge grant window is unavailable")
	}
	monoCutoff := sampledAt.Add(remaining)
	ctx, cancel := context.WithDeadline(ctx, monoCutoff)
	defer cancel()
	within := func() bool {
		at := now()
		return ctx.Err() == nil && !at.Before(sampledAt) && cutoff.After(at) && monoCutoff.After(at)
	}
	if err := spend(); err != nil {
		return errors.New("physical bridge native spend was not durable")
	}
	if !within() {
		return errors.New("physical bridge grant expired before native submission")
	}
	source := nativeSource{password: creds.ESLPassword, dial: dial}
	response, err := source.apiWithin(ctx, signPhysicalBridgeWindow(creds.SigningKey, proof.Envelope, grant, setupUntil), within)
	if err != nil || response != "+OK station-bridge-queued "+grant.GrantID {
		return errors.New("physical bridge native submission was unconfirmed")
	}
	return nil
}

func signPhysicalBridgeWindow(key [32]byte, envelope voicewire.CallbackPhysicalParkProofEnvelope,
	grant voicewire.CallbackPhysicalBridgeGrantResponse, setupUntil time.Time) string {
	scope, parked := envelope.Proof.AdmissionScope, envelope.Proof.RecipientPark
	fields := []string{"bridge-window-physical", scope.SwitchCore, scope.Runtime, scope.AdapterBoot, scope.Attempt,
		scope.CapabilityDigest, scope.Station, scope.Recipient, grant.Request, grant.GrantID, scope.Nonce, envelope.ProofDigest,
		strconv.FormatInt(parked.Sequence, 10), strconv.FormatInt(parked.RawAt.UnixMicro(), 10),
		strconv.FormatInt(scope.OriginalDeadline.UnixMicro(), 10), strconv.FormatInt(scope.EffectiveDeadline.UnixMicro(), 10),
		strconv.FormatInt(grant.ExecuteUntil.UnixMicro(), 10)}
	if !setupUntil.IsZero() {
		fields[0] = "bridge-window-physical-connected"
		fields = append(fields, strconv.FormatInt(setupUntil.UnixMicro(), 10))
	}
	args := strings.Join(fields, " ")
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte("station-v2 " + args))
	return "poutine_station_guard " + args + " " + hex.EncodeToString(mac.Sum(nil))
}
