package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

const (
	physicalEndDispatchTestTenant  = "10000000-0000-4000-8000-000000000001"
	physicalEndDispatchTestRuntime = "20000000-0000-4000-8000-000000000002"
	physicalEndDispatchTestFirst   = "30000000-0000-4000-8000-000000000003"
	physicalEndDispatchTestSecond  = "40000000-0000-4000-8000-000000000004"
	physicalEndDispatchTestRequest = "50000000-0000-4000-8000-000000000005"
	physicalEndDispatchTestSibling = "60000000-0000-4000-8000-000000000006"
)

func TestPhysicalEndDispatchKeysetReset(t *testing.T) {
	scope := physicalEndDispatchScope{Tenant: physicalEndDispatchTestTenant, Runtime: physicalEndDispatchTestRuntime}
	first := voicewire.CallbackPhysicalEndDispatchWork{
		Tenant: scope.Tenant, Runtime: scope.Runtime, Attempt: physicalEndDispatchTestFirst, Request: physicalEndDispatchTestRequest,
		Phase: voicewire.CallbackPhysicalEndPhaseConnected, Deadline: time.Now().UTC().Truncate(time.Microsecond).Add(3 * time.Second),
	}
	second := first
	second.Attempt = physicalEndDispatchTestSecond
	sibling := second
	sibling.Tenant = physicalEndDispatchTestSibling
	steps := []struct {
		after string
		work  *voicewire.CallbackPhysicalEndDispatchWork
		err   error
	}{
		{work: &sibling},
		{work: &first},
		{after: first.Attempt, err: errors.New("lookup unavailable")},
		{after: first.Attempt, work: &first},
		{after: first.Attempt, work: &second},
		{after: second.Attempt},
		{work: &first},
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var output bytes.Buffer
	var executed []string
	polls := 0
	runPhysicalEndDispatch(ctx, &output, scope, time.Millisecond, func(_ context.Context, input voicewire.CallbackPhysicalEndDispatchRequest) (*voicewire.CallbackPhysicalEndDispatchWork, error) {
		if polls == len(steps) {
			cancel()
			return nil, nil
		}
		step := steps[polls]
		polls++
		if input.Tenant != scope.Tenant || input.Runtime != scope.Runtime || input.After != step.after {
			t.Fatalf("lookup %d: unexpected exact keyset request %+v", polls, input)
		}
		return step.work, step.err
	}, func(_ context.Context, work voicewire.CallbackPhysicalEndDispatchWork) {
		executed = append(executed, work.Attempt)
	})
	if want := []string{first.Attempt, second.Attempt, first.Attempt}; polls != len(steps) || !reflect.DeepEqual(executed, want) {
		t.Fatalf("lookup called %d times, handed off %v, want %d and %v", polls, executed, len(steps), want)
	}
	if want := "STATION_PHYSICAL_END_DISPATCH_FIRST_SCAN_COMPLETE " + scope.Tenant + " " + scope.Runtime + "\n"; output.String() != want {
		t.Fatalf("first complete scan emitted %q, want %q", output.String(), want)
	}
}

func TestPhysicalEndDispatchPersistentAttemptFence(t *testing.T) {
	if os.Geteuid() != physicalEndWorkerUID || os.Getegid() != stationWitnessInputGroup {
		t.Skip("requires the dedicated Linux End worker identity")
	}
	spoolPath := t.TempDir()
	root, err := unix.Open(spoolPath, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(root)
	tenant, attempt := physicalEndDispatchTestTenant, physicalEndDispatchTestFirst
	spool, err := openPhysicalEndDispatchSpool(root, tenant, attempt)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := openPhysicalEndDispatchSpool(root, tenant, attempt); err == nil {
		second.close()
		spool.close()
		t.Fatal("live attempt lock admitted a competing worker")
	}
	spool.close()

	work := voicewire.CallbackPhysicalEndDispatchWork{
		Tenant: tenant, Runtime: physicalEndDispatchTestRuntime, Attempt: attempt, Request: physicalEndDispatchTestRequest,
		Phase: voicewire.CallbackPhysicalEndPhaseConnected, Deadline: time.Now().UTC().Truncate(time.Microsecond).Add(3 * time.Second),
	}
	var output bytes.Buffer
	credentials := stationrelay.PhysicalEndCredentials{}
	executePhysicalEndDispatchWork(t.Context(), &output, root, nil, credentials, work)
	claim := "STATION_PHYSICAL_END_DISPATCH_CLAIM_UNCONFIRMED " + attempt + " " + work.Request
	if !strings.Contains(output.String(), claim) {
		t.Fatalf("unacknowledged claim did not reach fail-closed boundary: %s", output.String())
	}
	firstPath := filepath.Join(spoolPath, tenant+"_"+attempt)
	if body, err := os.ReadFile(filepath.Join(firstPath, physicalEndClaimMarker)); err != nil || !bytes.Contains(body, []byte(work.Runtime)) {
		t.Fatalf("claim marker did not preserve the original exact lookup scope: %s (%v)", body, err)
	}
	if _, err := os.Lstat(filepath.Join(firstPath, physicalEndSpentMarker)); !os.IsNotExist(err) {
		t.Fatalf("unacknowledged claim wrote a native spend marker: %v", err)
	}
	work.Phase = voicewire.CallbackPhysicalEndPhaseClassic
	work.Runtime = physicalEndDispatchTestSibling
	executePhysicalEndDispatchWork(t.Context(), &output, root, nil, credentials, work)
	if !strings.Contains(output.String(), "STATION_PHYSICAL_END_DISPATCH_LOCAL_SKIP "+attempt+" "+work.Request) ||
		strings.Count(output.String(), claim) != 1 {
		t.Fatalf("a replacement phase or runtime crossed the original attempt fence: %s", output.String())
	}

	work.Attempt = physicalEndDispatchTestSecond
	executePhysicalEndDispatchWork(t.Context(), &output, root, nil, credentials, work)
	if !strings.Contains(output.String(), "STATION_PHYSICAL_END_DISPATCH_CLAIM_UNCONFIRMED "+work.Attempt+" "+work.Request) {
		t.Fatalf("one spent attempt blocked another attempt: %s", output.String())
	}
	if other, err := openPhysicalEndDispatchSpool(root, physicalEndDispatchTestSibling, attempt); err != nil {
		t.Fatalf("one tenant blocked an independent tenant's attempt: %v", err)
	} else {
		other.close()
	}

	incomplete := tenant + "_" + physicalEndDispatchTestSibling
	if err := unix.Mkdirat(root, incomplete, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(spoolPath, incomplete), 0700|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	spool, err = openPhysicalEndDispatchSpool(root, tenant, physicalEndDispatchTestSibling)
	if err != nil {
		t.Fatalf("unspent directory left before creation completed did not recover: %v", err)
	}
	err = spool.spend(physicalEndSpentMarker, []byte(work.Request))
	spool.close()
	if err != nil {
		t.Fatal(err)
	}
	if nativeSpent, err := openPhysicalEndDispatchSpool(root, tenant, physicalEndDispatchTestSibling); err == nil {
		nativeSpent.close()
		t.Fatal("native marker admitted a replacement worker")
	}

	if err := unix.Symlinkat(incomplete, root, tenant+"_"+physicalEndDispatchTestRuntime); err != nil {
		t.Fatal(err)
	}
	if alias, err := openPhysicalEndDispatchSpool(root, tenant, physicalEndDispatchTestRuntime); err == nil {
		alias.close()
		t.Fatal("spool opened a substituted directory")
	}
}
