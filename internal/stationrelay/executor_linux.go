package stationrelay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

// ExecutorScope is the trusted provision for one original station claim.
type ExecutorScope struct {
	Tenant, Attempt, Runtime, Request       string
	Binding, Queue, SwitchCore, AdapterBoot string
	ObservationID, TokenDigest              string
	Deadline                                time.Time
	BrowserLinked                           bool
	WindowedRecipient                       bool
	RecipientParkReceipt                    bool
	PhysicalBridgeMode                      string
	ReportMissingRecipientProfile           bool
	RequireMissingRecipientProfile          bool
	ProvePhysicalNoAnswer                   bool
}

// ExecutorCredentials are used only for the one private claim and native setup.
type ExecutorCredentials struct {
	Identity                tls.Certificate
	Roots                   *x509.CertPool
	ESLPassword, Capability string
	SigningKey              [32]byte
	reportMissingProfile    func(context.Context, voicewire.CallbackPlatformPreflightReport) error
}

// Execute obtains one fresh private claim and opens and arms its native permit.
// The trusted ready callback runs after the live boot is confirmed and before
// either mutation. A returned error can leave an already forwarded command and
// the original claim in effect.
func Execute(ctx context.Context, expected ExecutorScope, credentials ExecutorCredentials,
	ready func(context.Context, voicewire.CallbackStationClaimV2Response) error) error {
	client, err := voicewire.ConfiguredCallbackWorkerClient(credentials.Identity, credentials.Roots, voicewire.CallbackStationExecutorDNS)
	if err != nil {
		return errors.New("station executor could not configure its private claim client")
	}
	defer client.CloseIdleConnections()
	if expected.ReportMissingRecipientProfile {
		credentials.reportMissingProfile = func(ctx context.Context, report voicewire.CallbackPlatformPreflightReport) error {
			_, err := voicewire.ReportCallbackPlatformPreflight(ctx, client, report)
			return err
		}
	}
	origin := time.Now()
	return execute(ctx, expected, credentials, ready,
		func(ctx context.Context, request voicewire.CallbackStationClaimV2Request) (voicewire.CallbackStationClaimV2Response, error) {
			return voicewire.ClaimCallbackStationV2(ctx, client, request)
		}, func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
		}, func() (time.Time, time.Duration) {
			sample := time.Now()
			return sample, sample.Sub(origin)
		})
}

func execute(ctx context.Context, expected ExecutorScope, credentials ExecutorCredentials,
	ready func(context.Context, voicewire.CallbackStationClaimV2Response) error,
	claim func(context.Context, voicewire.CallbackStationClaimV2Request) (voicewire.CallbackStationClaimV2Response, error),
	dial nativeDial, now func() (time.Time, time.Duration)) error {
	if ready == nil || !expected.valid() || !validHex(credentials.ESLPassword) || !validHex(credentials.Capability) ||
		credentials.SigningKey == ([32]byte{}) {
		return errors.New("station executor provision is invalid")
	}
	capabilityDigest := sha256.Sum256([]byte(credentials.Capability))
	if hex.EncodeToString(capabilityDigest[:]) != expected.TokenDigest {
		return errors.New("station executor capability does not match its provisioned digest")
	}
	wall, monotonic := now()
	remaining := expected.Deadline.Sub(wall)
	if ctx.Err() != nil || monotonic < 0 || remaining <= 0 || remaining > 30*time.Second {
		return errors.New("station executor does not have an open provisioned deadline")
	}
	// Project the original UTC cutoff using a local monotonic sample before
	// contacting the claim service. A wall-clock rollback cannot extend it.
	cutoff := monotonic + remaining
	if cutoff < monotonic {
		return errors.New("station executor monotonic deadline is invalid")
	}
	ctx, cancel := context.WithDeadline(ctx, wall.Add(remaining))
	defer cancel()
	native := nativeSource{password: credentials.ESLPassword, dial: dial}
	if expected.ReportMissingRecipientProfile {
		if credentials.reportMissingProfile == nil {
			return errors.New("station executor preflight reporter is unavailable")
		}
		withinOriginalWindow := func() bool {
			instant, elapsed := now()
			return ctx.Err() == nil && !instant.Before(wall) && instant.Before(expected.Deadline) &&
				elapsed >= monotonic && elapsed < cutoff
		}
		present, err := native.recipientProfilePresent(ctx, expected.SwitchCore, withinOriginalWindow)
		if err != nil {
			return err
		}
		if !present {
			sampled, _ := now()
			if !withinOriginalWindow() || sampled.Before(wall) || !sampled.Before(expected.Deadline) {
				return errors.New("station executor recipient profile observation expired")
			}
			report := voicewire.CallbackPlatformPreflightReport{
				Tenant: expected.Tenant, Attempt: expected.Attempt, Runtime: expected.Runtime,
				Request: expected.Request, SwitchCore: expected.SwitchCore, Stage: voicewire.CallbackPlatformPreflightStage,
				ObservedAt: sampled.UTC().Truncate(time.Microsecond),
			}
			if err := credentials.reportMissingProfile(ctx, report); err != nil {
				return errors.New("station executor could not confirm its recipient profile fault report")
			}
			return errors.New("station executor did not claim because its recipient profile is missing")
		}
		if expected.RequireMissingRecipientProfile {
			return errors.New("station executor fault-only mode found its recipient profile present")
		}
	}
	response, err := claim(ctx, voicewire.CallbackStationClaimV2Request{
		Tenant: expected.Tenant, Attempt: expected.Attempt, Runtime: expected.Runtime, Request: expected.Request,
	})
	if err != nil || response.Outcome != "stored" {
		return errors.New("station executor has no fresh acknowledged claim")
	}
	if !expected.matches(response) || response.IssuedAt == nil || !executorTimestamp(*response.IssuedAt) ||
		!response.IssuedAt.Before(expected.Deadline) {
		return errors.New("station executor claim does not match its provisioned scope")
	}
	issuedAt := *response.IssuedAt
	wallCutoff := expected.Deadline
	if limit := response.BrowserReadyUntil; limit != nil {
		if !executorTimestamp(*limit) || !limit.After(issuedAt) || limit.After(expected.Deadline) ||
			limit.Sub(issuedAt) > voicewire.CallbackStationBrowserReadyLimit {
			return errors.New("station executor claim has an invalid browser readiness cutoff")
		}
		instant, elapsed := now()
		wallRemaining := limit.Sub(instant)
		if elapsed < monotonic || elapsed >= cutoff || wallRemaining <= 0 {
			return errors.New("station executor readiness was not qualified before native setup")
		}
		// Keep the original monotonic projection if wall time moved while
		// fetching the claim, and also honor a shorter current wall interval.
		cutoff = min(cutoff, monotonic+limit.Sub(wall), elapsed+wallRemaining)
		if cutoff <= elapsed {
			return errors.New("station executor readiness was not qualified before native setup")
		}
		wallCutoff = *limit
		var cancelLinked context.CancelFunc
		ctx, cancelLinked = context.WithDeadline(ctx, instant.Add(cutoff-elapsed))
		defer cancelLinked()
	}
	withinWindow := func() bool {
		instant, elapsed := now()
		return ctx.Err() == nil && !instant.Before(issuedAt) && instant.Before(wallCutoff) &&
			elapsed >= monotonic && elapsed < cutoff
	}
	if !withinWindow() {
		return errors.New("station executor claim clock is outside its original window")
	}
	boot, err := native.apiWithin(ctx, "global_getvar core_uuid", withinWindow)
	if err != nil || boot != expected.SwitchCore {
		return errors.New("station executor could not confirm the exact live switch boot")
	}
	// Keep the action's checked clocks insulated from the callback's copies.
	readyIssuedAt, readyDeadline := issuedAt, expected.Deadline
	response.IssuedAt, response.Deadline = &readyIssuedAt, &readyDeadline
	if expected.BrowserLinked {
		readyBrowserDeadline := wallCutoff
		response.BrowserReadyUntil = &readyBrowserDeadline
	}
	if err := ready(ctx, response); err != nil || !withinWindow() {
		return errors.New("station executor readiness was not qualified before native setup")
	}
	openCommand := signedStationExecutorCommand(credentials.SigningKey, "open", boot, expected.Runtime,
		expected.AdapterBoot, "-", "-", "0", "-")
	if reply, err := native.apiWithin(ctx, openCommand, withinWindow); err != nil || reply != "+OK station-ok" {
		return errors.New("station executor did not confirm native OPEN")
	}
	if !withinWindow() {
		return errors.New("station executor deadline closed before native ARM")
	}
	armMode := "ready"
	if expected.RecipientParkReceipt {
		armMode = "ready-windowed-receipt-park"
	} else if expected.WindowedRecipient {
		armMode = "ready-windowed"
	}
	if expected.PhysicalBridgeMode != "" {
		armMode = "ready-windowed-receipt-park-bridge"
		if expected.PhysicalBridgeMode == "hold" {
			armMode += "-hold"
		} else if expected.ProvePhysicalNoAnswer {
			if response.BrowserReadyUntil == nil || !wallCutoff.Before(expected.Deadline) {
				return errors.New("station executor physical ringing requires the exact earlier ready cutoff")
			}
			armMode += "-ringing-" + strconv.FormatInt(wallCutoff.UnixMicro(), 10)
		}
	}
	armCommand := signedStationExecutorCommand(credentials.SigningKey, "arm", boot, expected.Runtime,
		expected.AdapterBoot, expected.Attempt, expected.TokenDigest, strconv.FormatInt(expected.Deadline.UnixMicro(), 10), armMode)
	if reply, err := native.apiWithin(ctx, armCommand, withinWindow); err != nil || reply != "+OK station-ok" {
		return errors.New("station executor did not confirm native ARM")
	}
	return nil
}

func (scope ExecutorScope) valid() bool {
	for _, id := range []string{scope.Tenant, scope.Attempt, scope.Runtime, scope.Request, scope.Binding,
		scope.Queue, scope.SwitchCore, scope.AdapterBoot, scope.ObservationID} {
		if !voicewire.IsUUID(id) {
			return false
		}
	}
	return validHex(scope.TokenDigest) && executorTimestamp(scope.Deadline) && (!scope.WindowedRecipient || scope.BrowserLinked) &&
		(!scope.RecipientParkReceipt || scope.WindowedRecipient) &&
		(!scope.ReportMissingRecipientProfile || scope.PhysicalBridgeMode == "live") &&
		(!scope.RequireMissingRecipientProfile || scope.ReportMissingRecipientProfile) &&
		(!scope.ProvePhysicalNoAnswer || scope.PhysicalBridgeMode == "live") &&
		(scope.PhysicalBridgeMode == "" || scope.RecipientParkReceipt && (scope.PhysicalBridgeMode == "live" || scope.PhysicalBridgeMode == "hold"))
}

func (scope ExecutorScope) matches(claim voicewire.CallbackStationClaimV2Response) bool {
	return claim.Tenant == scope.Tenant && claim.Attempt == scope.Attempt && claim.Runtime == scope.Runtime &&
		claim.Request == scope.Request && claim.Binding == scope.Binding && claim.Queue == scope.Queue &&
		claim.SwitchCore == scope.SwitchCore && claim.AdapterBoot == scope.AdapterBoot &&
		claim.ObservationID == scope.ObservationID && claim.TokenDigest == scope.TokenDigest &&
		claim.Deadline != nil && executorTimestamp(*claim.Deadline) && claim.Deadline.Equal(scope.Deadline) &&
		scope.BrowserLinked == (claim.BrowserReadyUntil != nil)
}

func executorTimestamp(at time.Time) bool {
	return validTimestamp(at) && at == at.UTC().Truncate(time.Microsecond)
}

func signedStationExecutorCommand(key [32]byte, verb, boot, runtime, adapter, attempt, digest, cutoff, mode string) string {
	args := strings.Join([]string{verb, boot, runtime, adapter, attempt, digest, cutoff, mode}, " ")
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte("station-v2 " + args))
	return "poutine_station_guard " + args + " " + hex.EncodeToString(mac.Sum(nil))
}
