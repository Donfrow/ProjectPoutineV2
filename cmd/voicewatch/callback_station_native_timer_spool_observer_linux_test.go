//go:build linux && amd64 && callbackstationqa

package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/callbackstationqa"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	timerObserverFixture     = "/observer-runtime/fixture"
	timerObserverSpoolDir    = "/observer-runtime/spool"
	timerObserverRequestFile = "/voice-runtime/request.json"
	timerObserverESLFile     = "/voice-runtime/transfer-qa-credential"
	timerObserverModeEnv     = "V2_TIMER_OBSERVER_MODE"
	timerObserverFilter      = "^TestNativeCallbackStationTimerSpoolObserver$"
	timerObserverUID         = 65533
	timerObserverControlUID  = 65532
)

func TestNativeCallbackStationTimerSpoolObserver(t *testing.T) {
	mode := os.Getenv(timerObserverModeEnv)
	if mode == "" {
		t.Skip("requires the disposable timer spool observer sidecar")
	}
	if os.Getuid() != timerObserverUID || os.Geteuid() != timerObserverUID || !privateTimerObserverSpoolDir() {
		t.Fatal("timer spool observer requires its exact rootless UID and private spool directory")
	}
	for _, path := range []string{"/voice-runtime/station-qa-key", "/voice-runtime/station-qa-runtime", "/station-db-auth"} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("timer spool observer has access to a forbidden native signing or database path")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	if mode == "capture" || mode == "capture-deliver" {
		fmt.Println("TIMER_OBSERVER_WAITING")
	}
	req, err := readTimerObserverRequest(ctx, mode == "capture" || mode == "capture-deliver")
	if err != nil {
		t.Fatal(err)
	}
	switch mode {
	case "capture":
		err = captureTimerObserver(ctx, req, false)
	case "capture-deliver":
		err = captureTimerObserver(ctx, req, true)
	case "replay-deliver":
		err = replayTimerObserverDelivery(ctx, req)
	case "probe":
		err = probeTimerObserverLock(req)
	case "signal":
		err = signalTimerObserver(req)
	case "inspect":
		err = inspectTimerObserver(req)
	default:
		err = errors.New("unexpected timer spool observer mode")
	}
	if err != nil {
		t.Fatal(err)
	}
}

func privateTimerObserverSpoolDir() bool {
	info, err := os.Lstat(timerObserverSpoolDir)
	if err != nil || info.Mode() != os.ModeDir|0700 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == timerObserverUID
}

func readTimerObserverRequest(ctx context.Context, wait bool) (timerObserverRequest, error) {
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		body, err := readTimerObserverControlFile(timerObserverRequestFile, callbackstationqa.MaxReceiptObserverFrameBytes)
		if err == nil {
			var request timerObserverRequest
			if !wirejson.Decode(body, &request) || !voicewire.IsUUID(request.Nonce) || !request.Scope.Valid() ||
				request.Token.Boot != request.Scope.SwitchCore || request.Token.Runtime != request.Scope.Runtime ||
				!timerObserverMAC(request.Token.MAC) {
				return timerObserverRequest{}, errors.New("timer observer request did not bind an exact boot, runtime, scope and nonce")
			}
			return request, nil
		}
		if !wait || !errors.Is(err, os.ErrNotExist) {
			return timerObserverRequest{}, errors.New("timer observer request unavailable or unsafe")
		}
		select {
		case <-ctx.Done():
			return timerObserverRequest{}, errors.New("timer observer did not receive a bounded published request")
		case <-ticker.C:
		}
	}
}

func timerObserverMAC(mac string) bool {
	return len(mac) == 64 && strings.IndexFunc(mac, func(c rune) bool {
		return (c < '0' || c > '9') && (c < 'a' || c > 'f')
	}) < 0
}

func readTimerObserverControlFile(path string, limit int) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Mode() != 0640 || info.Size() <= 0 || info.Size() > int64(limit) {
		return nil, errors.New("timer observer control file isn't a permitted private regular file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != timerObserverControlUID || stat.Gid != timerObserverControlUID || stat.Nlink != 1 {
		return nil, errors.New("timer observer control file owner or link count did not match")
	}
	return readTimerObserverBounded(file, limit)
}

func readTimerObserverBounded(file *os.File, limit int) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil || len(data) == 0 || len(data) > limit {
		return nil, errors.New("timer observer file exceeded its bounded format")
	}
	return data, nil
}

func captureTimerObserver(ctx context.Context, request timerObserverRequest, deliver bool) error {
	if credential, err := readTimerObserverControlFile(timerObserverESLFile, 65); err != nil ||
		!timerObserverMAC(strings.TrimSuffix(string(credential), "\n")) {
		return errors.New("timer observer capture lacks its isolated bounded ESL credential")
	}
	spool, err := openCallbackReceiptSpool(timerObserverSpoolDir, request.Scope.SwitchCore)
	if err != nil {
		return errors.New("timer observer could not open the exact capture spool")
	}
	defer spool.Close()
	if len(spool.state.Attempts) != 0 || spool.state.Version != callbackReceiptVersionV1 {
		return errors.New("timer observer capture needs a fresh spool")
	}
	if err := spool.Register(request.Scope); err != nil {
		return errors.New("timer observer could not durably register the exact protected scope")
	}
	scope := request.Scope
	bridge := callbackstationqa.BridgeScope{Generation: scope.AdapterBoot, Attempt: scope.Attempt, Station: scope.Station,
		Recipient: scope.Recipient, Digest: timerObserverScopeDigest(scope.TokenDigest), Deadline: scope.Deadline}
	park := callbackstationqa.NativeFact{Sequence: int64(scope.ParkSequence), At: scope.ParkAt}
	witness, err := callbackstationqa.OpenNoAnswerWitness(ctx, bridge, park, request.Token)
	if err != nil {
		return errors.New("timer observer could not establish its independent native event subscription")
	}
	defer witness.Close()
	fmt.Printf("TIMER_OBSERVER_READY %s\n", request.Nonce)
	recipient, err := witness.AwaitRecipient(ctx)
	if err != nil {
		return errors.New("timer observer could not prove the original recipient no-answer")
	}
	peer := callbackreceipt.Receipt{Scope: scope, Kind: "recipient_no_answer", Leg: scope.Recipient,
		Sequence: uint64(recipient.Terminal.Sequence), At: recipient.Terminal.At.UTC(), TimerUTCMicros: recipient.TimerUTCMicros}
	if err := spool.Append(peer); err != nil {
		return errors.New("timer observer could not persist the exact typed recipient receipt")
	}
	station, err := witness.AwaitStation(ctx)
	if err != nil {
		return errors.New("timer observer could not prove the independent Agent terminal")
	}
	agent := callbackreceipt.Receipt{Scope: scope, Kind: "station_terminal", Leg: scope.Station,
		Sequence: uint64(station.Sequence), At: station.At.UTC()}
	if err := spool.Append(agent); err != nil {
		return errors.New("timer observer could not persist the independent Agent receipt")
	}
	if a, b, err := timerObserverPendingPair(spool, request); err != nil || a != agent || b != peer {
		return errors.New("timer observer did not retain exactly its independently observed terminal receipts")
	}
	if err := witness.Close(); err != nil {
		return errors.New("timer observer could not close its completed native witness")
	}
	pid := os.Getpid()
	start, err := timerObserverStartTicks(filepath.Join("/proc", strconv.Itoa(pid)))
	if err != nil || pid <= 1 {
		return errors.New("timer observer could not identify its capture process")
	}
	fmt.Printf("TIMER_OBSERVER_SAVED %s %d %d %s %d %s %d %s\n", request.Nonce, pid, start, scope.SwitchCore,
		agent.Sequence, agent.Digest(), peer.Sequence, peer.Digest())
	if deliver {
		if err := sendFirstTimerObserverDelivery(ctx, peer); err != nil {
			return err
		}
	}
	<-ctx.Done()
	return errors.New("timer observer was not killed while holding the durable spool writer lock")
}

func timerObserverScopeDigest(value string) [32]byte {
	// Scope.Valid has already required canonical 32-byte lowercase hex.
	var digest [32]byte
	_, _ = hex.Decode(digest[:], []byte(value))
	return digest
}

func timerObserverPendingPair(spool *callbackReceiptSpool, request timerObserverRequest) (callbackreceipt.Receipt, callbackreceipt.Receipt, error) {
	if pending, err := spool.Pending(); err != nil || len(pending) != 2 {
		return callbackreceipt.Receipt{}, callbackreceipt.Receipt{}, errors.New("timer observer spool lacks the exact unacknowledged v2 pair")
	}
	return timerObserverPairInState(spool.state, request, false)
}

func timerObserverPairInState(state callbackReceiptState, request timerObserverRequest, acknowledged bool) (callbackreceipt.Receipt, callbackreceipt.Receipt, error) {
	invalid := errors.New("timer observer spool lacks the exact unacknowledged v2 pair")
	if state.Version != callbackReceiptVersionV2 || len(state.Attempts) != 1 || state.Attempts[0].Scope != request.Scope ||
		len(state.Attempts[0].Records) != 2 {
		return callbackreceipt.Receipt{}, callbackreceipt.Receipt{}, invalid
	}
	records := state.Attempts[0].Records
	if records[0].Acknowledged != acknowledged || records[1].Acknowledged != acknowledged {
		return callbackreceipt.Receipt{}, callbackreceipt.Receipt{}, invalid
	}
	agent, recipient := records[0].Receipt, records[1].Receipt
	if agent.Kind == "recipient_no_answer" {
		agent, recipient = recipient, agent
	}
	if agent.Kind != "station_terminal" || agent.Leg != request.Scope.Station || recipient.Kind != "recipient_no_answer" ||
		recipient.Leg != request.Scope.Recipient || agent.Scope != request.Scope || recipient.Scope != request.Scope ||
		agent.Sequence == recipient.Sequence || !agent.Valid() || !recipient.Valid() {
		return callbackreceipt.Receipt{}, callbackreceipt.Receipt{}, invalid
	}
	return agent, recipient, nil
}

func probeTimerObserverLock(request timerObserverRequest) error {
	path := filepath.Join(timerObserverSpoolDir, observationLockName)
	file, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return errors.New("timer observer probe could not open the existing lock")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !privateCallbackReceiptFile(info) {
		return errors.New("timer observer probe did not find a private existing lock")
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); !errors.Is(err, syscall.EWOULDBLOCK) {
		return errors.New("timer observer probe did not observe exclusive writer-lock contention")
	}
	if os.Getenv("V2_TIMER_OBSERVER_EXPECT_DELIVERY_PENDING") == "1" {
		state, err := readCallbackReceiptState(timerObserverSpoolDir)
		if err != nil {
			return errors.New("timer observer live delivery probe could not read the published spool")
		}
		if _, _, err := timerObserverPairInState(state, request, false); err != nil {
			return err
		}
	}
	fmt.Printf("TIMER_OBSERVER_LOCKED %s\n", request.Nonce)
	return nil
}

func signalTimerObserver(request timerObserverRequest) error {
	pid, pidOK := parseTimerObserverDecimal(os.Getenv("V2_TIMER_OBSERVER_PID"))
	start, startOK := parseTimerObserverDecimal(os.Getenv("V2_TIMER_OBSERVER_START"))
	if !pidOK || !startOK || pid <= 1 || pid > math.MaxInt32 || int(pid) == os.Getpid() ||
		os.Getenv("V2_TIMER_OBSERVER_NONCE") != request.Nonce {
		return errors.New("timer observer signal request lacks exact target identity")
	}
	fd, err := unix.PidfdOpen(int(pid), 0)
	if err != nil {
		return errors.New("timer observer pidfd could not open the exact live target")
	}
	defer unix.Close(fd)
	proc := filepath.Join("/proc", strconv.FormatUint(pid, 10))
	if err := verifyTimerObserverProcess(proc, start); err != nil {
		return err
	}
	if err := unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0); err != nil {
		return errors.New("timer observer pidfd failed to signal the verified process")
	}
	fmt.Printf("TIMER_OBSERVER_SIGNALLED %s %d %d\n", request.Nonce, pid, start)
	return nil
}

func verifyTimerObserverProcess(proc string, expectedStart uint64) error {
	invalid := errors.New("timer observer pidfd process did not match the exact capture fixture")
	start, err := timerObserverStartTicks(proc)
	if err != nil || start != expectedStart {
		return invalid
	}
	status, err := readTimerObserverProcFile(proc, "status", 16<<10)
	if err != nil {
		return invalid
	}
	var uid []string
	for _, line := range strings.Split(string(status), "\n") {
		if value, found := strings.CutPrefix(line, "Uid:"); found {
			uid = strings.Fields(value)
			break
		}
	}
	wantUID := strconv.Itoa(timerObserverUID)
	if len(uid) != 4 || uid[0] != wantUID || uid[1] != wantUID || uid[2] != wantUID || uid[3] != wantUID {
		return invalid
	}
	if executable, err := os.Readlink(filepath.Join(proc, "exe")); err != nil || executable != timerObserverFixture {
		return invalid
	}
	args, err := readTimerObserverProcFile(proc, "cmdline", 8<<10)
	if err != nil || !timerObserverProcessArgs(args) {
		return invalid
	}
	environment, err := readTimerObserverProcFile(proc, "environ", 128<<10)
	if err != nil {
		return invalid
	}
	var captureMode bool
	for _, value := range bytes.Split(environment, []byte{0}) {
		if found, ok := bytes.CutPrefix(value, []byte(timerObserverModeEnv+"=")); ok {
			if captureMode || (string(found) != "capture" && string(found) != "capture-deliver") {
				return invalid
			}
			captureMode = true
		}
	}
	if !captureMode {
		return invalid
	}
	if finalStart, err := timerObserverStartTicks(proc); err != nil || finalStart != start {
		return invalid
	}
	return nil
}

func timerObserverProcessArgs(command []byte) bool {
	args := strings.Split(string(command), "\x00")
	if len(args) < 2 || args[0] != timerObserverFixture {
		return false
	}
	matched := false
	for index := 1; index < len(args); index++ {
		var value string
		if args[index] == "-test.run" {
			index++
			if index == len(args) {
				return false
			}
			value = args[index]
		} else if named, ok := strings.CutPrefix(args[index], "-test.run="); ok {
			value = named
		} else {
			continue
		}
		if matched || value != timerObserverFilter {
			return false
		}
		matched = true
	}
	return matched
}

func timerObserverStartTicks(proc string) (uint64, error) {
	stat, err := readTimerObserverProcFile(proc, "stat", 8<<10)
	if err != nil {
		return 0, err
	}
	end := bytes.LastIndexByte(stat, ')')
	if end < 0 {
		return 0, errors.New("timer observer process stat lacked command framing")
	}
	fields := bytes.Fields(stat[end+1:])
	// The remaining fields begin with state (proc stat field 3).
	const startTimeIndex = 22 - 3
	if len(fields) <= startTimeIndex {
		return 0, errors.New("timer observer process stat lacked starttime")
	}
	start, ok := parseTimerObserverDecimal(string(fields[startTimeIndex]))
	if !ok {
		return 0, errors.New("timer observer process stat had invalid starttime")
	}
	return start, nil
}

func readTimerObserverProcFile(proc, name string, limit int) ([]byte, error) {
	file, err := os.Open(filepath.Join(proc, name))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return readTimerObserverBounded(file, limit)
}

func parseTimerObserverDecimal(text string) (uint64, bool) {
	value, err := strconv.ParseUint(text, 10, 64)
	return value, err == nil && value > 0 && strconv.FormatUint(value, 10) == text
}

func inspectTimerObserver(request timerObserverRequest) error {
	if _, err := os.Lstat(timerObserverESLFile); !errors.Is(err, os.ErrNotExist) {
		return errors.New("timer observer inspection requires the copied ESL credential to be absent")
	}
	before, err := readTimerInspectorSpool()
	if err != nil {
		return err
	}
	spool, err := openCallbackReceiptSpool(timerObserverSpoolDir, request.Scope.SwitchCore)
	if err != nil {
		return errors.New("timer observer inspection could not reopen the exact protected journal")
	}
	agent, recipient, pairErr := timerObserverPendingPair(spool, request)
	closeErr := spool.Close()
	if pairErr != nil || closeErr != nil {
		return errors.New("timer observer inspection did not find both exact pending receipts")
	}
	after, err := readTimerInspectorSpool()
	if err != nil || !bytes.Equal(before, after) {
		return errors.New("timer observer inspection changed the published spool")
	}
	fmt.Printf("TIMER_OBSERVER_INSPECTED %s %d %s %d %s %d %s\n", request.Nonce, os.Getpid(), request.Scope.SwitchCore,
		agent.Sequence, agent.Digest(), recipient.Sequence, recipient.Digest())
	return nil
}

func readTimerInspectorSpool() ([]byte, error) {
	path := filepath.Join(timerObserverSpoolDir, callbackReceiptName)
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("timer observer inspection could not read the existing spool")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !privateCallbackReceiptFile(info) || info.Size() > maxCallbackReceiptBytes {
		return nil, errors.New("timer observer inspection did not find a private bounded spool")
	}
	return readTimerObserverBounded(file, maxCallbackReceiptBytes)
}
