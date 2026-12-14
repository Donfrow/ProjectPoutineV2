//go:build linux && amd64 && callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/localsip"
	"projectpoutinev2/internal/wirejson"
)

const (
	provenancePlanDir     = "/station-recipient-admission-plan/input"
	provenanceEvidenceDir = "/station-recipient-admission-evidence/store"
	provenanceSocket      = "/station-recipient-admission/control/station.sock"
	provenanceAuditKey    = "/voice-runtime/station-recipient-admission-key"
)

// Separate types keep qualification independent of the producer's encoding
// and verification logic.
type recipientProvenancePlan struct {
	Nonce             string    `json:"nonce"`
	SwitchCore        string    `json:"switchCore"`
	Runtime           string    `json:"runtime"`
	AdapterBoot       string    `json:"adapterBoot"`
	Attempt           string    `json:"attempt"`
	CapabilityDigest  string    `json:"capabilityDigest"`
	Station           string    `json:"station"`
	Recipient         string    `json:"recipient"`
	OriginalDeadline  time.Time `json:"originalDeadline"`
	EffectiveDeadline time.Time `json:"effectiveDeadline"`
	ReceiptPublicKey  string    `json:"receiptPublicKey"`
}

type recipientProvenanceReceipt struct {
	Branch         string `json:"branch"`
	CSeq           uint32 `json:"cseq"`
	NativeSentUs   int64  `json:"nativeSentUs"`
	KernelRxNs     int64  `json:"kernelRxNs"`
	NativeCommitUs int64  `json:"nativeCommitUs"`
	WireDigest     string `json:"wireDigest"`
	Signature      string `json:"signature"`
}

func (p recipientProvenancePlan) atoms() []string {
	return []string{p.SwitchCore, p.Runtime, p.AdapterBoot, p.Attempt, p.CapabilityDigest, p.Station,
		p.Recipient, strconv.FormatInt(p.OriginalDeadline.UnixMicro(), 10), strconv.FormatInt(p.EffectiveDeadline.UnixMicro(), 10)}
}

func (p recipientProvenancePlan) command(key []byte, verb string, extra ...string) string {
	fields := append(p.atoms(), extra...)
	body := verb + " " + strings.Join(fields, " ")
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("station-v2 " + body))
	return "poutine_station_guard " + body + " " + hex.EncodeToString(mac.Sum(nil))
}

func (r recipientProvenanceReceipt) tuple() []string {
	return []string{r.Branch, strconv.FormatUint(uint64(r.CSeq), 10), strconv.FormatInt(r.NativeSentUs, 10),
		strconv.FormatInt(r.KernelRxNs, 10), strconv.FormatInt(r.NativeCommitUs, 10), r.WireDigest}
}

func (r recipientProvenanceReceipt) nativeReply(park bool) string {
	return "+OK " + recipientProvenancePurpose(park) + " " + strings.Join(r.tuple(), " ") + " " + r.Signature
}

func recipientProvenancePurpose(park bool) string {
	if park {
		return "recipient-admission-park-receipt"
	}
	return "recipient-admission-receipt"
}

func (r recipientProvenanceReceipt) verify(t *testing.T, plan recipientProvenancePlan, parkAt time.Time, park bool) {
	t.Helper()
	fields := append(plan.atoms(), r.tuple()...)
	canonical := "station-v2 " + recipientProvenancePurpose(park) + " " + strings.Join(fields, " ")
	public, publicErr := hex.DecodeString(plan.ReceiptPublicKey)
	signature, sigErr := hex.DecodeString(r.Signature)
	wire, wireErr := hex.DecodeString(r.WireDigest)
	if publicErr != nil || len(public) != ed25519.PublicKeySize || sigErr != nil || hex.EncodeToString(signature) != r.Signature ||
		!ed25519.Verify(ed25519.PublicKey(public), []byte(canonical), signature) || wireErr != nil ||
		len(wire) != sha256.Size || hex.EncodeToString(wire) != r.WireDigest || bytes.Equal(wire, make([]byte, sha256.Size)) {
		t.Fatal("native recipient receipt failed independent Ed25519 or wire digest verification")
	}
	if !strings.HasPrefix(r.Branch, "z9hG4bK") || len(r.Branch) <= len("z9hG4bK") || r.CSeq == 0 ||
		r.NativeSentUs < parkAt.UnixMicro() || r.KernelRxNs <= 0 || r.NativeSentUs > r.KernelRxNs/1000 ||
		r.KernelRxNs/1000 > r.NativeCommitUs || r.NativeCommitUs >= plan.EffectiveDeadline.UnixMicro() ||
		!plan.EffectiveDeadline.Before(plan.OriginalDeadline) {
		t.Fatal("native receipt changed the protected Park, send, kernel RX, or commit order")
	}
}

func TestNativeCallbackStationRecipientAdmissionProvenance(t *testing.T) {
	if os.Getenv("V2_CALLBACK_STATION_RECIPIENT_ADMISSION_PROVENANCE_QA") != "1" {
		t.Skip("requires the isolated recipient reader, broker, and protected switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	mode := os.Getenv("V2_CALLBACK_STATION_RECIPIENT_ADMISSION_PROVENANCE_CASE")
	if !eslValidPassword(password) || (mode != "live" && mode != "late" && mode != "recovery" && mode != "park") {
		t.Fatal("invalid disposable recipient admission qualification settings")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	t.Cleanup(cancel)
	parkProof := mode == "park"
	q := openRecipientProvenanceStation(t, ctx, password, parkProof)
	window := 5 * time.Second
	if mode == "late" {
		window = 2 * time.Second
	}
	effective := stationAdmissionWindowCutoff(q, window).UTC()
	inputDir, err := openStationExecutorFixtureDir(provenancePlanDir, 0o2750)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(inputDir)
	public, err := os.ReadFile(provenancePlanDir + "/public-key")
	publicText := strings.TrimSuffix(string(public), "\n")
	if err != nil || !observerPassword.MatchString(publicText) {
		t.Fatal("missing pinned recipient receipt public key")
	}
	keyText, err := os.ReadFile(provenanceAuditKey)
	if err != nil || !observerPassword.Match(keyText) {
		t.Fatal("missing isolated switch-side audit fixture credential")
	}
	auditKey, err := hex.DecodeString(string(keyText))
	if err != nil || len(auditKey) != sha256.Size || hmac.Equal(auditKey, q.station.key) {
		t.Fatal("native recipient admission and station-control identities must be distinct")
	}
	plan := recipientProvenancePlan{Nonce: qaCallbackUUID(t), SwitchCore: q.station.boot, Runtime: q.station.runtime,
		AdapterBoot: q.permit.generation, Attempt: q.permit.attempt, CapabilityDigest: q.permit.digest, Station: q.request.Agent,
		Recipient: q.request.Recipient, OriginalDeadline: q.permit.cutoff.UTC(), EffectiveDeadline: effective, ReceiptPublicKey: publicText}
	status := plan.command(auditKey, "recipient-admission-status")
	requireStationAdmissionWindowReply(q, status, "-ERR recipient-admission-unconfirmed")
	requireStationAdmissionWindowReply(q, signedStationAdmissionWindow(q, plan.SwitchCore, q.permit, effective, plan.Recipient), "+OK station-ok")
	body, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := stageStationExecutorFixtureFile(inputDir, provenancePlanDir, "scope.json", body, 0440); err != nil {
		t.Fatal("stage exact recipient scope once:", err)
	}
	awaitRecipientProvenanceEndpoints(q.qaCallbackTrial, effective)
	fmt.Printf("STATION_RECIPIENT_ADMISSION_QA_STIMULUS %s %s\n", plan.Attempt, mode)
	switch mode {
	case "late":
		qualifyLateRecipientProvenance(q, plan, status)
	case "park":
		qualifyParkRecipientProvenance(q, plan, status)
	default:
		qualifyLiveRecipientProvenance(q, plan, auditKey, status)
	}
	q.closeStation()
	q.assertDrained()
	if mode != "late" {
		receipt, err := readRecipientProvenanceReceipt()
		if err != nil || !time.Now().Before(plan.OriginalDeadline) {
			t.Fatal("could not check original recipient evidence after both exact native terminals:", err)
		}
		requireRecipientProvenanceNativeReceipt(q, status, receipt, parkProof)
	}
	if parkProof {
		q.assertNoBridge()
	} else {
		assertRecipientProvenanceNoMedia(q)
	}
	fmt.Printf("STATION_RECIPIENT_ADMISSION_QA_VERIFIED %s %s\n", plan.Attempt, mode)
}

func awaitRecipientProvenanceEndpoints(q *qaCallbackTrial, cutoff time.Time) {
	q.t.Helper()
	for time.Now().Add(250 * time.Millisecond).Before(cutoff) {
		var socket unix.Stat_t
		if unix.Lstat(provenanceSocket, &socket) == nil && socket.Mode&unix.S_IFMT == unix.S_IFSOCK &&
			socket.Uid == 65539 && recipientProvenanceReaderListening() {
			return
		}
		qaWait(q.t, q.ctx, 10*time.Millisecond)
	}
	q.t.Fatal("isolated broker socket and UID65534 UDP 5078 listener did not become ready in the original window")
}

func recipientProvenanceReaderListening() bool {
	data, err := os.ReadFile("/proc/net/udp")
	if err != nil {
		return false
	}
	for _, row := range strings.Split(string(data), "\n") {
		fields := strings.Fields(row)
		if len(fields) >= 8 && fields[1] == "0100007F:13D6" && fields[2] == "00000000:0000" &&
			fields[3] == "07" && fields[7] == "65534" {
			return true
		}
	}
	return false
}

func readRecipientProvenanceReceipt() (recipientProvenanceReceipt, error) {
	var receipt recipientProvenanceReceipt
	dir, err := unix.Open(provenanceEvidenceDir, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return receipt, err
	}
	defer unix.Close(dir)
	var info unix.Stat_t
	var filesystem unix.Statfs_t
	if unix.Fstat(dir, &info) != nil || info.Uid != 65539 || info.Gid != 65532 || info.Mode&07777 != 02750 ||
		unix.Fstatfs(dir, &filesystem) != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
		return receipt, errors.New("recipient evidence is not a private read-only broker mount")
	}
	fd, err := unix.Openat(dir, "receipt.json", unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return receipt, err
	}
	file := os.NewFile(uintptr(fd), "read-only recipient receipt")
	defer file.Close()
	if unix.Fstat(fd, &info) != nil || info.Mode&unix.S_IFMT != unix.S_IFREG || info.Mode&07777 != 0440 ||
		info.Uid != 65539 || info.Gid != 65532 || info.Nlink != 1 {
		return receipt, errors.New("recipient receipt is not broker-owned group-readable immutable evidence")
	}
	raw, err := io.ReadAll(io.LimitReader(file, 1025))
	if err != nil || len(raw) > 1024 || !wirejson.Decode(raw, &receipt) {
		return receipt, errors.New("recipient receipt did not decode within its exact bound")
	}
	canonical, err := json.Marshal(receipt)
	if err != nil || !bytes.Equal(raw, append(canonical, '\n')) {
		return receipt, errors.New("recipient receipt is noncanonical")
	}
	return receipt, nil
}

func qualifyLiveRecipientProvenance(q *protectedRecipientTrial, plan recipientProvenancePlan, auditKey []byte, status string) {
	q.t.Helper()
	originate := q.originate()
	var receipt recipientProvenanceReceipt
	for {
		var err error
		receipt, err = readRecipientProvenanceReceipt()
		if err == nil {
			break
		}
		if !errors.Is(err, unix.ENOENT) || !time.Now().Add(30*time.Millisecond).Before(plan.EffectiveDeadline) {
			q.t.Fatalf("untagged broker did not publish its exact receipt in the earlier admission window: %v", err)
		}
		qaWait(q.t, q.ctx, 5*time.Millisecond)
	}
	receipt.verify(q.t, plan, q.agentPark.at, false)
	requireRecipientProvenanceNativeReceipt(q, status, receipt, false)
	wrongKey := append([]byte(nil), auditKey...)
	wrongKey[0] ^= 1
	requireStationAdmissionWindowReply(q, plan.command(wrongKey, "recipient-admission-status"), "-ERR station-auth")
	wrongPair := plan
	wrongPair.Recipient = qaCallbackUUID(q.t)
	requireStationAdmissionWindowReply(q, wrongPair.command(auditKey, "recipient-admission-status"), "-ERR recipient-admission-unconfirmed")
	legacy := fmt.Sprintf("poutine_callback_guard recipient-admit %s %s %s %s %d %d %s",
		plan.Attempt, plan.SwitchCore, plan.Recipient, receipt.Branch, receipt.CSeq, receipt.KernelRxNs/1000, receipt.WireDigest)
	requireStationAdmissionWindowReply(q, legacy, "-ERR recipient-receipt-required")
	writeAtoms := []string{receipt.Branch, strconv.FormatUint(uint64(receipt.CSeq), 10),
		strconv.FormatInt(receipt.KernelRxNs, 10), receipt.WireDigest}
	requireStationAdmissionWindowReply(q, plan.command(wrongKey, "recipient-admit-receipt", writeAtoms...), "-ERR station-auth")
	requireStationAdmissionWindowReply(q, plan.command(auditKey, "recipient-admit-receipt", writeAtoms...), "-ERR recipient-denied-used")
	q.assertBridgeDenied()
	if q.api("uuid_exists "+plan.Station) != "true" || q.api("uuid_exists "+plan.Recipient) != "true" {
		q.t.Fatal("isolated provenance did not keep the exact admitted pair live for teardown")
	}
	// Let the reader return its admission-only 100 before stimulating a
	// controlled native CANCEL. The runner independently requires its wire
	// drain marker, which the reader emits only after the exact non-2xx ACK.
	qaWait(q.t, q.ctx, 75*time.Millisecond)
	if reply := q.api("uuid_kill " + plan.Recipient + " ORIGINATOR_CANCEL"); !strings.HasPrefix(reply, "+OK") {
		q.t.Fatalf("could not cancel the exact admitted B without answering: %q", reply)
	}
	terminal := q.hangupRecipient()
	q.assertOriginate(originate, "-ERR ")
	if terminal.cause != "ORIGINATOR_CANCEL" || terminal.sequence <= q.agentPark.sequence || terminal.at.UnixMicro() < receipt.NativeCommitUs ||
		q.api("uuid_exists "+plan.Station) != "true" || !time.Now().Before(plan.OriginalDeadline) {
		q.t.Fatal("recipient terminal did not preserve exact A or original proof order")
	}
	requireRecipientProvenanceNativeReceipt(q, status, receipt, false)
	if changed, err := readRecipientProvenanceReceipt(); err != nil || changed != receipt {
		q.t.Fatal("original signed receipt changed across denial, duplicate, and terminal observations:", err)
	}
	fmt.Printf("STATION_RECIPIENT_ADMISSION_QA_AUDIT %s %d %d %d\n", plan.Attempt,
		receipt.NativeSentUs, receipt.KernelRxNs, receipt.NativeCommitUs)
}

func qualifyParkRecipientProvenance(q *protectedRecipientTrial, plan recipientProvenancePlan, status string) {
	q.t.Helper()
	originate := q.originate()
	answer := q.await("native recipient Answer after its signed receipt", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_ANSWER" && q.nativeRecipient(event)
	})
	park := q.await("native recipient Park after Answer", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_PARK" && q.nativeRecipient(event)
	})
	receipt, err := readRecipientProvenanceReceipt()
	if err != nil {
		q.t.Fatal(err)
	}
	receipt.verify(q.t, plan, q.agentPark.at, true)
	requireRecipientProvenanceNativeReceipt(q, status, receipt, true)
	if answer.sequence <= q.agentPark.sequence || park.sequence <= answer.sequence ||
		answer.observedAt.Before(time.UnixMicro(receipt.NativeCommitUs)) || park.observedAt.Before(answer.observedAt) ||
		park.at.After(plan.EffectiveDeadline) {
		q.t.Fatal("native recipient Answer and Park did not preserve the original signed scope and event order")
	}
	q.assertOriginate(originate, "+OK "+plan.Recipient)
	q.assertBridgeDenied()
	if reply := q.api("uuid_kill " + plan.Recipient + " NORMAL_CLEARING"); reply != "+OK" {
		q.t.Fatal("could not terminate the exact parked recipient dialog")
	}
	terminal := q.hangupRecipient()
	if terminal.cause != "NORMAL_CLEARING" || terminal.sequence <= park.sequence || q.api("uuid_exists "+plan.Station) != "true" {
		q.t.Fatal("the recipient terminal did not retain the original live Agent")
	}
	fmt.Printf("STATION_RECIPIENT_PARK_QA_VERIFIED %s %d %d %d\n", plan.Attempt, answer.sequence, park.sequence, terminal.sequence)
}

func requireRecipientProvenanceNativeReceipt(q *protectedRecipientTrial, command string, expected recipientProvenanceReceipt, park bool) {
	q.t.Helper()
	conn, reader, err := qaESL(q.ctx, q.password)
	if err != nil {
		q.t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "api "+command+"\n\n"); err != nil {
		q.t.Fatal(err)
	}
	reply, err := readESLFrame(reader)
	if err != nil || reply.contentType != "api/response" || len(reply.body) > 512 ||
		strings.TrimSpace(string(reply.body)) != expected.nativeReply(park) {
		q.t.Fatalf("native readback did not return the exact signed recipient receipt: %v", err)
	}
}

func qualifyLateRecipientProvenance(q *protectedRecipientTrial, plan recipientProvenancePlan, status string) {
	q.t.Helper()
	qaWait(q.t, q.ctx, time.Until(plan.EffectiveDeadline)+20*time.Millisecond)
	requireStationWindowStillCommitted(q, plan.EffectiveDeadline)
	q.assertOriginate(q.originate(), "-ERR ")
	requireStationAdmissionWindowReply(q, status, "-ERR recipient-admission-unconfirmed")
	if _, err := readRecipientProvenanceReceipt(); !errors.Is(err, unix.ENOENT) {
		q.t.Fatalf("expired original native admission produced broker evidence: %v", err)
	}
	if q.api("uuid_exists "+plan.Recipient) != "false" {
		q.t.Fatal("an expired earlier admission opened the prepared recipient leg")
	}
	assertRecipientProvenanceNoMedia(q)
}

// This trial leaves fixed UDP 5078 exclusively to the untagged recipient.
// The independent ESL subscription starts before A is armed.
func openRecipientProvenanceStation(t *testing.T, ctx context.Context, password string, park bool) *protectedRecipientTrial {
	t.Helper()
	station := openStationControl(t, ctx)
	base := &qaCallbackTrial{t: t, ctx: ctx, password: password, events: qaCallbackNativeEvents(t, ctx, password)}
	generation := stationPermitWitness{generation: qaCallbackUUID(t)}
	station.requireOK(t, station.control(t, "open", station.boot, generation, "-"))
	t.Cleanup(func() { station.requireOK(t, station.control(t, "retire", station.boot, generation, "-")) })
	rtp, err := net.ListenUDP("udp4", stationLoopback(stationWitnessRTPPort))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rtp.Close() })
	armMode := "ready-windowed-receipt"
	if park {
		armMode = "ready-windowed-receipt-park"
	}
	permit := station.arm(t, generation.generation, 12*time.Second, armMode)
	recipient := qaCallbackUUID(t)
	dialog, err := localsip.NewProtectedStationDialog(permit.generation, permit.attempt, permit.raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		dialog.Cleanup(ctx)
		if err := dialog.CloseProtectedStation(); err != nil {
			t.Error(err)
		}
	})
	peer, err := dialog.Establish(ctx, stationWitnessRTPPort)
	if err != nil {
		t.Fatalf("establish the actual protected A station: %v", err)
	}
	status := station.awaitState(t, permit, "committed", time.Second)
	if status.channel == "" || status.commit.IsZero() || !status.commit.Before(permit.cutoff) {
		t.Fatal("protected Agent lacked a timely native commitment")
	}
	station.requirePositiveEvents(t, permit, status)
	base.request = qaCallbackRequest{Attempt: permit.attempt, Core: station.boot, Agent: status.channel, Recipient: recipient,
		Port: protectedRecipientPort, Deadline: permit.cutoff}
	await := func(kind string) qaCallbackNative {
		return base.await("exact protected A "+kind, func(event qaCallbackNative) bool {
			return event.kind == kind && event.core == station.boot && event.leg == status.channel &&
				event.context == "voice-callback-station" && event.direction == "inbound"
		})
	}
	base.agentAnswer = await("CHANNEL_ANSWER")
	base.agentPark = await("CHANNEL_PARK")
	return &protectedRecipientTrial{qaCallbackTrial: base, station: station, permit: permit, status: status,
		dialog: dialog, agentRTP: rtp, agentMediaPort: peer}
}

func assertRecipientProvenanceNoMedia(q *protectedRecipientTrial) {
	q.t.Helper()
	q.assertNoBridge()
	for _, event := range q.seen {
		if q.nativeRecipient(event) && (event.kind == "CHANNEL_ANSWER" || event.kind == "CHANNEL_PARK") {
			q.t.Fatalf("provenance-only recipient reached native media: %s", q.timeline())
		}
	}
}
