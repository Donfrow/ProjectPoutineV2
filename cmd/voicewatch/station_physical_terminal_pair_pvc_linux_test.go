package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

const terminalReporterPVCCase = "V2_TERMINAL_REPORTER_PVC_QA_CASE"

func TestPhysicalTerminalReporterSpoolPVCRemount(t *testing.T) {
	mode := os.Getenv(terminalReporterPVCCase)
	if mode == "" {
		t.Skip("requires the disposable terminal reporter PVC remount")
	}
	if os.Geteuid() != physicalTerminalPairReporterUID || os.Getegid() != stationWitnessInputGroup {
		t.Fatal("terminal reporter PVC qualification requires the dedicated reporter identity")
	}
	for _, forbidden := range []string{physicalTerminalPairSourcePath, physicalTerminalPairPlanPath,
		physicalTerminalPairTLSPath, physicalTerminalPairPinPath, "/voice-runtime", "/station-executor",
		"/var/run/secrets/kubernetes.io/serviceaccount/token"} {
		if _, err := os.Lstat(forbidden); !os.IsNotExist(err) {
			t.Fatalf("terminal reporter PVC qualification unexpectedly mounted %s: %v", forbidden, err)
		}
	}
	if mode == "locked" {
		if spool, err := openPhysicalTerminalPairSpool(true); err == nil {
			spool.close()
			t.Fatal("independent reporter acquired the active spool lock")
		} else if err.Error() != "physical terminal pair reporter spool is locked" {
			t.Fatalf("competing reporter did not reach the lock fence: %v", err)
		}
		fmt.Println("STATION_TERMINAL_REPORTER_PVC_LOCK_REFUSED")
		return
	}
	if mode == "positive" {
		terminalReporterPVCTCP(t, true)
		return
	}
	if mode != "before" && mode != "after" {
		t.Fatal("unexpected disposable terminal reporter case")
	}

	terminalReporterPVCTCP(t, false)
	at := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	state, scope, pin := terminalReporterPVCFixture(t, at)
	body := terminalReporterPVCJSON(t, state)
	if mode == "before" {
		terminalReporterPVCSeed(t, scope, body)
	}

	spool, err := openPhysicalTerminalPairSpool(true)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.close()
	if mode == "before" {
		terminalReporterPVCRequireLockRefusal(t)
	}
	before := terminalReporterPVCSnapshot(t)
	record, err := spool.replay(scope)
	if err != nil || record.Digest != physicalTerminalPairBodyDigest(body) || !bytes.Equal(record.Body, body) {
		t.Fatalf("production replay changed the original reporter bytes: %v", err)
	}
	replayed, err := decodePhysicalTerminalPair(record.Body, scope, pin)
	if err != nil || replayed.Anchor.Pickup != state.Anchor.Pickup || *replayed.Station != *state.Station ||
		*replayed.Recipient != *state.Recipient {
		t.Fatalf("production decoding changed either original terminal receipt: %v", err)
	}
	wrong := scope
	wrong.Pickup.EventID = "e6e13b9c-de4a-4d1f-b157-19592eb5c7e9"
	if _, err := spool.replay(wrong); err == nil || err.Error() != "physical terminal pair replay has a different original scope" {
		t.Fatalf("a different original pickup event reached reporter replay: %v", err)
	}
	if _, err := decodePhysicalTerminalPair(record.Body, scope, strings.Repeat("f", 64)); err == nil {
		t.Fatal("a different native public key pin accepted the original terminal pair")
	}
	_, fresh, freshPin := terminalReporterPVCFixture(t, time.Now().UTC().Truncate(time.Microsecond))
	if !fresh.valid() || !fresh.CaptureUntil.After(time.Now()) {
		t.Fatal("recapture probe does not have a live window")
	}
	var output bytes.Buffer
	if _, err := spool.capture(t.Context(), fresh, freshPin, &output); err == nil ||
		err.Error() != "physical terminal pair reporter capture is closed" || output.Len() != 0 {
		t.Fatalf("durable reporter start did not fence recapture: %v", err)
	}
	if after := terminalReporterPVCSnapshot(t); after != before {
		t.Fatal("inspection, replay or recapture changed the spool files")
	}
	fmt.Printf("STATION_TERMINAL_REPORTER_PVC_MARKERS %s %s %s %s\n", before[0], before[1], before[2], record.Digest)
	fmt.Printf("STATION_TERMINAL_REPORTER_PVC_PAIR %s %s %s %s\n", scope.Pickup.Anchor.Attempt,
		replayed.Station.Receipt.Terminal.Leg, replayed.Recipient.Receipt.Terminal.Leg, replayed.AnchorDigest)
	fmt.Println("STATION_TERMINAL_REPORTER_PVC_RECAPTURE_REFUSED")
}

const terminalReporterPVCProbePort = 31944

func TestPhysicalTerminalReporterPVCNetworkPeer(t *testing.T) {
	if os.Getenv(terminalReporterPVCCase) != "peer" {
		t.Skip("requires the disposable terminal reporter network peer")
	}
	if os.Geteuid() != physicalTerminalPairReporterUID || os.Getegid() != stationWitnessInputGroup {
		t.Fatal("terminal reporter PVC network peer has the wrong identity")
	}
	if _, err := os.Lstat(physicalTerminalPairSpoolRoot); !os.IsNotExist(err) {
		t.Fatal("terminal reporter network peer has a spool mount")
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf(":%d", terminalReporterPVCProbePort))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	fmt.Println("STATION_TERMINAL_REPORTER_PVC_PEER_READY")
	for {
		connection, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		connection.Close()
	}
}

func terminalReporterPVCTCP(t *testing.T, allowed bool) {
	t.Helper()
	target, err := netip.ParseAddrPort(os.Getenv("V2_TERMINAL_REPORTER_PVC_DENY_TARGET"))
	if err != nil || !target.Addr().Is4() || target.Addr().IsLoopback() || target.Port() != terminalReporterPVCProbePort {
		t.Fatal("terminal reporter qualification requires the exact disposable listener")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 900*time.Millisecond)
	defer cancel()
	var dialer net.Dialer
	connection, err := dialer.DialContext(ctx, "tcp4", target.String())
	if err == nil {
		connection.Close()
		if allowed {
			fmt.Println("STATION_TERMINAL_REPORTER_PVC_PEER_REACHABLE")
			return
		}
		t.Fatal("terminal reporter PVC worker reached its disposable peer through the deny policy")
	}
	if allowed {
		t.Fatalf("terminal reporter PVC worker could not establish the positive network control: %v", err)
	}
	fmt.Println("STATION_TERMINAL_REPORTER_PVC_EGRESS_DENIED")
}

func terminalReporterPVCRequireLockRefusal(t *testing.T) {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, path, "-test.run=^TestPhysicalTerminalReporterSpoolPVCRemount$", "-test.v")
	child.Env = append(os.Environ(), terminalReporterPVCCase+"=locked")
	output, err := child.CombinedOutput()
	if err != nil || !bytes.Contains(output, []byte("STATION_TERMINAL_REPORTER_PVC_LOCK_REFUSED\n")) {
		t.Fatalf("independent reporter lock refusal failed: %v, %s", err, output)
	}
	fmt.Print(string(output))
}

func terminalReporterPVCSeed(t *testing.T, scope physicalTerminalPairReporterScope, body []byte) {
	t.Helper()
	// Seed the reporter's completed storage format from test-only canonical V6
	// evidence. The replay pod has no live source, key, or control plane paths.
	spool, err := openPhysicalTerminalPairSpool(false)
	if err != nil {
		t.Fatal(err)
	}
	defer spool.close()
	seal, err := physicalTerminalPairScopeSeal(scope)
	if err != nil {
		t.Fatal(err)
	}
	dir := int(spool.dir.Fd())
	if err := saveRecipientAdmissionEvidenceFile(dir, physicalTerminalPairSpoolStart, 0400, seal); err != nil {
		t.Fatal(err)
	}
	record := physicalTerminalPairSpoolRecord{Digest: physicalTerminalPairBodyDigest(body), Body: body}
	if err := saveRecipientAdmissionEvidenceFile(dir, physicalTerminalPairSpoolStage, 0400, terminalReporterPVCJSON(t, record)); err != nil {
		t.Fatal(err)
	}
	if err := unix.Renameat2(dir, physicalTerminalPairSpoolStage, dir, physicalTerminalPairSpoolName, unix.RENAME_NOREPLACE); err != nil {
		t.Fatal(err)
	}
	if err := spool.dir.Sync(); err != nil {
		t.Fatal(err)
	}
}

func terminalReporterPVCSnapshot(t *testing.T) [3]string {
	t.Helper()
	dir := filepath.Join(physicalTerminalPairSpoolRoot, "store")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 3 || entries[0].Name() != physicalTerminalPairSpoolLock ||
		entries[1].Name() != physicalTerminalPairSpoolStart || entries[2].Name() != physicalTerminalPairSpoolName {
		t.Fatalf("terminal reporter spool has an unexpected member: %v", err)
	}
	var snapshot [3]string
	for i, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		var stat unix.Stat_t
		mode := uint32(0400)
		if i == 0 {
			mode = 0600
		}
		if err := unix.Lstat(path, &stat); err != nil || stat.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|mode ||
			stat.Uid != physicalTerminalPairReporterUID || stat.Gid != stationWitnessInputGroup || stat.Nlink != 1 ||
			stat.Size > physicalTerminalPairSpoolMax || (i == 0 && stat.Size != 0) || (i != 0 && stat.Size <= 0) {
			t.Fatalf("unexpected terminal reporter spool member ownership, size or mode for %s: %v", entry.Name(), err)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		snapshot[i] = fmt.Sprintf("%x:%d:%d:%d", sha256.Sum256(body), stat.Ino, stat.Mtim.Sec, stat.Mtim.Nsec)
	}
	return snapshot
}

func terminalReporterPVCJSON(t *testing.T, value any) []byte {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func terminalReporterPVCFixture(t *testing.T, at time.Time) (stationrelay.PhysicalTerminalCustodyV6State, physicalTerminalPairReporterScope, string) {
	t.Helper()
	const tenant = "10000000-0000-4000-8000-000000000001"
	seed := sha256.Sum256([]byte("synthetic terminal reporter PVC evidence"))
	privateKey := ed25519.NewKeyFromSeed(seed[:])
	pin := hex.EncodeToString(privateKey.Public().(ed25519.PublicKey))
	a := stationrelay.RecipientAdmissionScope{
		Nonce: "20000000-0000-4000-8000-000000000002", SwitchCore: "30000000-0000-4000-8000-000000000003",
		Runtime: "40000000-0000-4000-8000-000000000004", AdapterBoot: "50000000-0000-4000-8000-000000000005",
		Attempt: "60000000-0000-4000-8000-000000000006", Station: "70000000-0000-4000-8000-000000000007",
		Recipient: "80000000-0000-4000-8000-000000000008", CapabilityDigest: strings.Repeat("a", 64),
		OriginalDeadline: at.Add(2 * time.Second), EffectiveDeadline: at.Add(-time.Millisecond), ReceiptPublicKey: pin,
	}
	admission := stationrelay.RecipientAdmissionReceipt{Branch: "z9hG4bK-pvc-terminal", CSeq: 19,
		NativeSentUs: at.Add(-9 * time.Millisecond).UnixMicro(), KernelRxNs: at.Add(-8 * time.Millisecond).UnixNano(),
		NativeCommitUs: at.Add(-7 * time.Millisecond).UnixMicro(), WireDigest: strings.Repeat("c", 64)}
	signatureBody := fmt.Sprintf("station-v2 recipient-admission-park-receipt %s %s %s %s %s %s %s %d %d %s %s %d %d %d %s",
		a.SwitchCore, a.Runtime, a.AdapterBoot, a.Attempt, a.CapabilityDigest, a.Station, a.Recipient,
		a.OriginalDeadline.UnixMicro(), a.EffectiveDeadline.UnixMicro(), admission.Branch,
		strconv.FormatUint(uint64(admission.CSeq), 10), admission.NativeSentUs, admission.KernelRxNs,
		admission.NativeCommitUs, admission.WireDigest)
	admission.Signature = hex.EncodeToString(ed25519.Sign(privateKey, []byte(signatureBody)))
	proof := stationrelay.RecipientAdmissionParkProof{
		StationPark: stationrelay.ParkCheckpoint{Tenant: tenant, Attempt: a.Attempt, Runtime: a.Runtime, Core: a.SwitchCore,
			Generation: a.AdapterBoot, Park: stationrelay.Fact{Leg: a.Station, Sequence: 22, RawAt: at.Add(-time.Second)},
			CommitAt: at.Add(-2 * time.Second)},
		AdmissionScope: a, Admission: admission,
		Answer:        stationrelay.Fact{Leg: a.Recipient, Sequence: 31, RawAt: at.Add(-6 * time.Millisecond)},
		RecipientPark: stationrelay.Fact{Leg: a.Recipient, Sequence: 32, RawAt: at.Add(-5 * time.Millisecond)}, ObservedAt: at,
	}
	envelope, err := stationrelay.NewPhysicalRecipientParkProofEnvelope(proof, strings.Repeat("d", 64), strings.Repeat("e", 64))
	if err != nil {
		t.Fatal(err)
	}
	requestID := "8cdb8283-a76d-4a17-9971-d23ac092df67"
	request, ok := voicewire.NewCallbackPhysicalBridgeGrantRequest(requestID, envelope)
	if !ok {
		t.Fatal("invalid synthetic physical bridge grant request")
	}
	executeUntil := at.Add(800 * time.Millisecond)
	grant := voicewire.CallbackPhysicalBridgeGrantResponse{Outcome: "stored", GrantID: "c35bc794-53e1-410e-a42f-89af3fdd2ef3",
		Tenant: tenant, Attempt: a.Attempt, Runtime: a.Runtime, Request: requestID, Station: a.Station, Recipient: a.Recipient,
		SwitchCore: a.SwitchCore, AdapterBoot: a.AdapterBoot, ProofDigest: request.ProofDigest, AnchorDigest: request.AnchorDigest,
		V4GrantDigest: request.V4GrantDigest, EnvelopeDigest: request.EnvelopeDigest, OriginalDeadline: &a.OriginalDeadline,
		ExecuteUntil: &executeUntil}
	native := voicewire.CallbackPhysicalPickupEvidence{Tenant: tenant, Attempt: a.Attempt, Runtime: a.Runtime, SwitchCore: a.SwitchCore,
		AdapterBoot: a.AdapterBoot, Station: a.Station, Recipient: a.Recipient, GrantID: grant.GrantID, Nonce: a.Nonce,
		ProofDigest: envelope.ProofDigest, Kind: "native_bridge", SourceID: "359d8257-800d-4596-ae67-c0b972e90b3c",
		BridgeSequence: 50, CommitAt: at, FirstSequence: 50, LastSequence: 50, FirstRawAt: at.Add(-50 * time.Microsecond),
		LastRawAt: at.Add(-50 * time.Microsecond), ObservedAt: at}
	pickup := stationrelay.PhysicalTerminalCustodyV6Pickup{Anchor: native.Anchor(), InteractionID: "e4ed6d98-fa0c-4aa2-abeb-09d862553a0c",
		Revision: 5, EventID: "f16da00a-a335-40c7-a0ef-a59e40f2f179", ProjectedAt: at}
	scope := physicalTerminalPairReporterScope{Pickup: pickup, CaptureUntil: at.Add(22 * time.Second)}
	anchor, err := stationrelay.NewPhysicalTerminalCustodyV6Anchor(envelope, grant, native, pickup, scope.CaptureUntil, pin)
	if err != nil {
		t.Fatal(err)
	}
	digest := physicalTerminalPairBodyDigest(terminalReporterPVCJSON(t, anchor))
	slot := func(kind, leg string, seq int64) *stationrelay.PhysicalTerminalCustodyV6Record {
		receipt := stationrelay.PhysicalTerminalCustodyV6Receipt{AnchorDigest: digest, SwitchCore: a.SwitchCore, Kind: kind,
			Terminal:   voicewire.CallbackPhysicalParkProofFact{Leg: leg, Sequence: seq, RawAt: at.Add(-150 * time.Microsecond)},
			ObservedAt: at}
		return &stationrelay.PhysicalTerminalCustodyV6Record{Receipt: receipt, Digest: physicalTerminalPairBodyDigest(terminalReporterPVCJSON(t, receipt))}
	}
	state := stationrelay.PhysicalTerminalCustodyV6State{Version: 6, Anchor: anchor, AnchorDigest: digest,
		Station:   slot(stationrelay.PhysicalTerminalCustodyV6Station, a.Station, 80),
		Recipient: slot(stationrelay.PhysicalTerminalCustodyV6Recipient, a.Recipient, 70)}
	if !state.Complete(pin) || !scope.valid() {
		t.Fatal("synthetic V6 state does not satisfy production validation")
	}
	return state, scope, pin
}
