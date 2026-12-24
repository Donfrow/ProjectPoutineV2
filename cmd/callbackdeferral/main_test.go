package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/routing"
)

func TestWorkerConfigsRequireIndependentScratchLogins(t *testing.T) {
	const database = "ppv2_offer_qa_callback_lifecycle"
	uri := func(role, password, host, database, query string) string {
		return fmt.Sprintf("postgres://%s:%s@%s/%s?%s", role, password, host, database, query)
	}
	passwordA := strings.Repeat("12", 32)
	passwordB := strings.Repeat("21", 32)
	scan := uri(scanRole, passwordA, "127.0.0.1:5439", database, "sslmode=disable")
	resume := uri(resumeRole, passwordB, "127.0.0.1:5439", database, "sslmode=disable")
	if a, b, err := workerConfigs(scan, resume, false); err != nil || a.User != scanRole || b.User != resumeRole || a.Database != database {
		t.Fatal("exact separate disposable logins rejected")
	}
	for _, badResume := range []string{
		scan,
		resume + "\n",
		uri(resumeRole, passwordA, "127.0.0.1:5439", database, "sslmode=disable"),
		uri(resumeRole, passwordB, "127.0.0.1:5439", database+"_other", "sslmode=disable"),
		uri(resumeRole, passwordB, "127.0.0.1:5439", "poutine_v2", "sslmode=disable"),
		uri(resumeRole, passwordB, "localhost:5439", database, "sslmode=disable"),
		uri(resumeRole, passwordB, "127.0.0.1:5439", database, "sslmode=disable&options=-crole%3Dother"),
	} {
		if _, _, err := workerConfigs(scan, badResume, false); !errors.Is(err, errWorkerConfig) {
			t.Fatal("unsafe disposable database input accepted")
		}
	}
}

func TestInstalledWorkerConfigsRejectScratchAndUnexpectedEndpoint(t *testing.T) {
	makeURI := func(role, password, endpoint, database string) string {
		return fmt.Sprintf("postgres://%s:%s@%s/%s?sslmode=disable", role, password, endpoint, database)
	}
	primary := strings.Repeat("12", 32)
	secondary := strings.Repeat("21", 32)
	host := installedHost + ":5432"
	scan := makeURI(installedScanRole, primary, host, installedDatabase)
	resume := makeURI(installedResumeRole, secondary, host, installedDatabase)
	if _, _, err := workerConfigs(scan, resume, true); err != nil {
		t.Fatal("exact installed credential pair rejected")
	}
	if _, _, err := workerConfigs(scan, resume, false); !errors.Is(err, errWorkerConfig) {
		t.Fatal("scratch mode accepted installed inputs")
	}
	for _, input := range []string{
		makeURI(installedResumeRole, primary, host, installedDatabase),
		makeURI(resumeRole, secondary, host, installedDatabase),
		makeURI(installedResumeRole, secondary, "127.0.0.1:5439", "ppv2_offer_qa_callback"),
		makeURI(installedResumeRole, secondary, "postgres:5432", installedDatabase),
		makeURI(installedResumeRole, secondary, host, "ppv2_offer_qa_callback"),
		resume + "&options=-crole%3Dother",
	} {
		if _, _, err := workerConfigs(scan, input, true); !errors.Is(err, errWorkerConfig) {
			t.Fatal("installed mode accepted an unexpected credential")
		}
	}
}

func TestWorkerPreservesAttemptedCursorAndRewindsOnlyAtEnd(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	var out bytes.Buffer
	var called int
	first := routing.CallbackDeferralCursor{Revision: 3}
	second := routing.CallbackDeferralCursor{Revision: 4}
	scanErr := errors.New("test DSN content must not appear in aggregate worker logs")
	expected := []routing.CallbackDeferralCursor{{}, first, first, second, {}}
	err := sweepUntilStopped(ctx, &out, time.Millisecond, func(ctx context.Context, after routing.CallbackDeferralCursor, limit int) (routing.CallbackDeferralSweepResult, error) {
		if ctx.Err() != nil || limit != 8 || called >= len(expected) || after != expected[called] {
			t.Fatal("worker lost deterministic cursor progress or continued after cancellation")
		}
		called++
		switch called {
		case 1:
			return routing.CallbackDeferralSweepResult{Cursor: first, More: true, Scanned: 8, Stored: 1,
				Failures: []routing.CallbackDeferralSweepFailure{{Cursor: first, Err: scanErr}}}, nil
		case 2:
			return routing.CallbackDeferralSweepResult{Cursor: first}, scanErr
		case 3:
			return routing.CallbackDeferralSweepResult{Cursor: second, More: true, Scanned: 1}, scanErr
		case 4:
			return routing.CallbackDeferralSweepResult{Cursor: second}, nil
		default:
			stop()
			return routing.CallbackDeferralSweepResult{}, nil
		}
	})
	if err != nil || called != len(expected) || strings.Count(out.String(), "CALLBACK_DEFERRAL_SWEEP") != len(expected)-1 ||
		!strings.Contains(out.String(), "failed=1") || strings.Contains(out.String(), scanErr.Error()) {
		t.Fatal("worker did not report bounded aggregate progress and stop cleanly")
	}
}

func TestWorkerDisabledDoesNotOpenCredentials(t *testing.T) {
	if err := run(context.Background(), nil, "", &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "explicit disposable") {
		t.Fatal("worker opened authority before explicit opt-in")
	}
}
