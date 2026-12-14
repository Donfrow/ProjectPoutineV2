package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalEndPVCCase       = "V2_PHYSICAL_END_PVC_QA_CASE"
	physicalEndPVCNative     = "70000000-0000-4000-8000-000000000007"
	physicalEndPVCLock       = "80000000-0000-4000-8000-000000000008"
	physicalEndPVCNewRequest = "90000000-0000-4000-8000-000000000009"
)

func TestPhysicalEndSpoolPVCRemount(t *testing.T) {
	mode := os.Getenv(physicalEndPVCCase)
	if mode == "" {
		t.Skip("requires the disposable physical End PVC remount")
	}
	if os.Geteuid() != physicalEndWorkerUID || os.Getegid() != stationWitnessInputGroup {
		t.Fatal("PVC qualification requires the dedicated End worker identity")
	}
	for _, forbidden := range []string{physicalEndTLSDir, physicalEndAuthDir, physicalEndPlanDir, "/voice-runtime",
		"/station-executor", "/var/run/secrets/kubernetes.io/serviceaccount/token"} {
		if _, err := os.Lstat(forbidden); !os.IsNotExist(err) {
			t.Fatalf("PVC qualification unexpectedly mounted a credential or runtime path: %s", forbidden)
		}
	}
	root, err := openPhysicalEndSpoolRoot()
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(root)
	if mode == "locked" {
		spool, err := openPhysicalEndDispatchSpool(root, physicalEndDispatchTestTenant, physicalEndPVCLock)
		if err == nil {
			spool.close()
			t.Fatal("an independent worker acquired the same live attempt lock")
		}
		if err.Error() != "physical End spool is locked or already spent" {
			t.Fatalf("the competing worker did not reach the expected lock fence: %v", err)
		}
		fmt.Println("STATION_PHYSICAL_END_PVC_LOCK_REFUSED")
		return
	}
	if mode != "before" && mode != "after" {
		t.Fatal("unexpected disposable PVC qualification case")
	}
	work := func(attempt, request string) voicewire.CallbackPhysicalEndDispatchWork {
		return voicewire.CallbackPhysicalEndDispatchWork{Tenant: physicalEndDispatchTestTenant, Runtime: physicalEndDispatchTestRuntime,
			Attempt: attempt, Request: request, Phase: voicewire.CallbackPhysicalEndPhaseConnected,
			Deadline: time.Now().UTC().Truncate(time.Microsecond).Add(5 * time.Second)}
	}
	claim := work(physicalEndDispatchTestFirst, physicalEndDispatchTestRequest)
	native := work(physicalEndPVCNative, physicalEndDispatchTestRequest)
	if mode == "before" {
		physicalEndPVCRequireLockRefusal(t, root)
		physicalEndPVCDispatch(t, root, claim, true)
		spool, err := openPhysicalEndDispatchSpool(root, native.Tenant, native.Attempt)
		if err != nil {
			t.Fatal(err)
		}
		err = spool.spend(physicalEndSpentMarker, []byte(native.Request))
		spool.close()
		if err != nil {
			t.Fatalf("could not seed the test-only native marker: %v", err)
		}
	} else {
		claim.Runtime, claim.Phase = physicalEndDispatchTestSibling, voicewire.CallbackPhysicalEndPhaseClassic
		native.Runtime, native.Phase = claim.Runtime, claim.Phase
		physicalEndPVCDispatch(t, root, claim, false)
		physicalEndPVCDispatch(t, root, native, false)
		physicalEndPVCDispatch(t, root, work(physicalEndDispatchTestSecond, physicalEndPVCNewRequest), true)
		physicalEndPVCMarker(t, physicalEndDispatchTestSecond, physicalEndClaimMarker)
		physicalEndPVCMarkerAbsent(t, physicalEndDispatchTestSecond, physicalEndSpentMarker)
	}
	claimBody := physicalEndPVCMarker(t, claim.Attempt, physicalEndClaimMarker)
	var original voicewire.CallbackPhysicalEndDispatchWork
	if !wirejson.Decode(claimBody, &original) || original.ClaimRequest() != work(claim.Attempt, claim.Request).ClaimRequest() ||
		original.Phase != voicewire.CallbackPhysicalEndPhaseConnected || original.Deadline.IsZero() {
		t.Fatal("PVC claim marker did not preserve the original lookup scope")
	}
	physicalEndPVCMarkerAbsent(t, claim.Attempt, physicalEndSpentMarker)
	nativeBody := physicalEndPVCMarker(t, native.Attempt, physicalEndSpentMarker)
	if string(nativeBody) != native.Request {
		t.Fatal("PVC remount did not preserve the test-only native marker")
	}
	physicalEndPVCMarkerAbsent(t, native.Attempt, physicalEndClaimMarker)
	fmt.Printf("STATION_PHYSICAL_END_PVC_MARKERS %x %x\n", sha256.Sum256(claimBody), sha256.Sum256(nativeBody))
}

func physicalEndPVCRequireLockRefusal(t *testing.T, root int) {
	t.Helper()
	spool, err := openPhysicalEndDispatchSpool(root, physicalEndDispatchTestTenant, physicalEndPVCLock)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.close()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, path, "-test.run=^TestPhysicalEndSpoolPVCRemount$", "-test.v")
	child.Env = append(os.Environ(), physicalEndPVCCase+"=locked")
	output, err := child.CombinedOutput()
	if err != nil || !bytes.Contains(output, []byte("STATION_PHYSICAL_END_PVC_LOCK_REFUSED\n")) {
		t.Fatalf("independent attempt lock refusal failed: %v, %s", err, output)
	}
	fmt.Print(string(output))
}

func physicalEndPVCDispatch(t *testing.T, root int, work voicewire.CallbackPhysicalEndDispatchWork, first bool) {
	t.Helper()
	var output bytes.Buffer
	executePhysicalEndDispatchWork(t.Context(), &output, root, nil, stationrelay.PhysicalEndCredentials{}, work)
	if first {
		want := "STATION_PHYSICAL_END_CLAIM_SPENT " + work.Attempt + " " + work.Request + "\n" +
			"STATION_PHYSICAL_END_DISPATCH_CLAIM_UNCONFIRMED " + work.Attempt + " " + work.Request + "\n"
		if output.String() != want {
			t.Fatalf("nil-client dispatch did not stop before native spend: %s", output.String())
		}
	} else if want := "STATION_PHYSICAL_END_DISPATCH_LOCAL_SKIP " + work.Attempt + " " + work.Request + "\n"; output.String() != want {
		t.Fatalf("a replacement worker crossed a persistent spend fence: %s", output.String())
	}
	fmt.Print(output.String())
}

func physicalEndPVCMarker(t *testing.T, attempt, marker string) []byte {
	t.Helper()
	path := physicalEndPVCMarkerPath(attempt, marker)
	var info unix.Stat_t
	if err := unix.Lstat(path, &info); err != nil || info.Uid != physicalEndWorkerUID || info.Gid != stationWitnessInputGroup ||
		info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0400 || info.Nlink != 1 || info.Size <= 0 || info.Size > 2048 {
		t.Fatalf("PVC marker has unexpected ownership, mode or size: %s (%v)", marker, err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func physicalEndPVCMarkerAbsent(t *testing.T, attempt, marker string) {
	t.Helper()
	if _, err := os.Lstat(physicalEndPVCMarkerPath(attempt, marker)); !os.IsNotExist(err) {
		t.Fatalf("PVC attempt unexpectedly wrote %s: %v", marker, err)
	}
}

func physicalEndPVCMarkerPath(attempt, marker string) string {
	return filepath.Join(physicalEndSpoolRoot, physicalEndDispatchTestTenant+"_"+attempt, marker)
}
