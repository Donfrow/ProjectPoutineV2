package stationrelay

import (
	"context"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestNativeRecipientProfilePreflight(t *testing.T) {
	mode := os.Getenv("V2_CALLBACK_PREFLIGHT_NATIVE_QA")
	if mode == "" {
		t.Skip("requires the disposable FreeSWITCH preflight fixture")
	}
	if mode != "present" && mode != "absent" {
		t.Fatal("invalid native preflight fixture mode")
	}
	password, err := os.ReadFile("/voice-runtime/preflight-password")
	if err != nil || !validHex(string(password)) {
		t.Fatal("disposable ESL credential is unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	native := nativeSource{password: string(password), dial: func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
	}}
	core, err := native.apiWithin(ctx, "global_getvar core_uuid", func() bool { return ctx.Err() == nil })
	if err != nil || !voicewire.IsUUID(core) {
		t.Fatal("disposable native switch identity is unavailable")
	}
	start := time.Now()
	in := newExecutorTestInputs()
	in.scope.SwitchCore = core
	in.scope.BrowserLinked = true
	in.scope.WindowedRecipient = true
	in.scope.RecipientParkReceipt = true
	in.scope.PhysicalBridgeMode = "live"
	in.scope.ReportMissingRecipientProfile = true
	in.creds.ESLPassword = native.password
	var reports, claims int
	in.creds.reportMissingProfile = func(_ context.Context, report voicewire.CallbackPlatformPreflightReport) error {
		reports++
		if !report.Valid() || report.Attempt != in.scope.Attempt || report.SwitchCore != core {
			t.Fatal("native preflight report lost its exact scope")
		}
		return nil
	}
	err = execute(ctx, in.scope, in.creds, func(context.Context, voicewire.CallbackStationClaimV2Response) error {
		t.Fatal("the probe must stop before native call control")
		return nil
	}, func(context.Context, voicewire.CallbackStationClaimV2Request) (voicewire.CallbackStationClaimV2Response, error) {
		claims++
		return voicewire.CallbackStationClaimV2Response{}, errors.New("isolated probe ends at Claim")
	}, native.dial, func() (time.Time, time.Duration) {
		now := time.Now()
		return now, now.Sub(start)
	})
	wantReports, wantClaims := 0, 1
	if mode == "absent" {
		wantReports, wantClaims = 1, 0
	}
	if err == nil || reports != wantReports || claims != wantClaims {
		t.Fatalf("unexpected native preflight result for %s: reports=%d claims=%d err=%v", mode, reports, claims, err)
	}
	t.Logf("native mode %s confirmed in %s", mode, time.Since(start))
}
