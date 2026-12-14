//go:build linux && amd64 && callbackstationqa

package main

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestStationTerminalCustodyParkKill(t *testing.T) {
	checkStationTerminalCustodyParkWriter(t, true)
}

func TestStationTerminalCustodyParkWriterIdentity(t *testing.T) {
	checkStationTerminalCustodyParkWriter(t, false)
}

func checkStationTerminalCustodyParkWriter(t *testing.T, signal bool) {
	t.Helper()
	pid, pidOK := parseTimerObserverDecimal(os.Getenv("V2_CALLBACK_CUSTODY_PARK_KILL_PID"))
	start, startOK := parseTimerObserverDecimal(os.Getenv("V2_CALLBACK_CUSTODY_PARK_KILL_START"))
	if os.Getenv("V2_CALLBACK_CUSTODY_PARK_KILL_PID") == "" {
		t.Skip("requires the isolated physical writer's exact PID and start ticks")
	}
	if os.Geteuid() != terminalCustodyUID || !pidOK || !startOK || pid <= 1 || pid > math.MaxInt32 || int(pid) == os.Getpid() {
		t.Fatal("invalid isolated physical custody process identity")
	}
	fd, err := unix.PidfdOpen(int(pid), 0)
	if err != nil {
		t.Fatal("could not pin the live physical custody writer")
	}
	defer unix.Close(fd)
	proc := filepath.Join("/proc", strconv.FormatUint(pid, 10))
	if found, err := timerObserverStartTicks(proc); err != nil || found != start {
		t.Fatal("physical custody writer start ticks changed")
	}
	fixture := "/station-relay-tools/terminal-custody-qa"
	args := fixture + "\x00-test.run\x00^TestStationTerminalCustodyParkHoldBeforeACK$\x00-test.v\x00-test.timeout\x0045s\x00"
	switch os.Getenv("V2_CALLBACK_CUSTODY_PARK_KILL_MODE") {
	case "pre-ack":
	case "continuity":
		fixture = "/station-relay-tools/voicewatch"
		args = fixture + "\x00station-terminal-custody-continue\x00"
	case "recipient":
		fixture = "/station-relay-tools/voicewatch"
		args = fixture + "\x00station-terminal-custody-recipient\x00"
	case "recipient-park-proof":
		fixture = "/station-relay-tools/voicewatch"
		args = fixture + "\x00station-terminal-custody-recipient-proof\x00"
	case "recipient-park-proof-fault":
		args = fixture + "\x00-test.run\x00^TestStationTerminalCustodyRecipientProofHold$\x00-test.v\x00-test.timeout\x0045s\x00"
		env, err := readTimerObserverProcFile(proc, "environ", 16<<10)
		env = append([]byte{0}, env...)
		preRename := bytes.Contains(env, []byte("\x00V2_CALLBACK_RECIPIENT_PROOF_HOLD=pre-rename\x00"))
		preACK := bytes.Contains(env, []byte("\x00V2_CALLBACK_RECIPIENT_PROOF_HOLD=pre-ack\x00"))
		if err != nil || preRename == preACK {
			t.Fatal("physical recipient proof writer lacks its exact tagged fault-mode environment")
		}
	case "physical-terminal-v6-fault":
		args = fixture + "\x00-test.run\x00^TestStationTerminalCustodyV6Hold$\x00-test.v\x00-test.timeout\x0075s\x00"
		ordinal := os.Getenv("V2_CALLBACK_CUSTODY_PARK_KILL_V6_ORDINAL")
		env, err := readTimerObserverProcFile(proc, "environ", 16<<10)
		env = append([]byte{0}, env...)
		if err != nil || (ordinal != "1" && ordinal != "2") ||
			bytes.Count(env, []byte("\x00V2_CALLBACK_PHYSICAL_TERMINAL_V6_HOLD=")) != 1 ||
			!bytes.Contains(env, []byte("\x00V2_CALLBACK_PHYSICAL_TERMINAL_V6_HOLD="+ordinal+"\x00")) ||
			!bytes.Contains(env, []byte("\x00"+physicalTerminalCustodyV6Env+"=1\x00")) {
			t.Fatal("physical V6 writer lacks its exact tagged fault ordinal")
		}
	default:
		t.Fatal("invalid physical custody writer mode")
	}
	if target, err := os.Readlink(filepath.Join(proc, "exe")); err != nil || target != fixture {
		t.Fatal("physical custody writer has a different executable")
	}
	if found, err := readTimerObserverProcFile(proc, "cmdline", 8<<10); err != nil || !bytes.Equal(found, []byte(args)) {
		t.Fatal("physical custody writer has a different invocation")
	}
	status, err := readTimerObserverProcFile(proc, "status", 16<<10)
	if err != nil || !strings.Contains(string(status), "\nUid:\t65533\t65533\t65533\t65533\n") {
		t.Fatal("physical custody writer has a different Unix identity")
	}
	lock, err := unix.Open(filepath.Join(terminalCustodyDirectory, terminalCustodyLockFile), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal("could not open the physical custody writer lock")
	}
	defer unix.Close(lock)
	if err := unix.Flock(lock, unix.LOCK_EX|unix.LOCK_NB); !errors.Is(err, unix.EWOULDBLOCK) {
		t.Fatal("expected the original physical custody writer to hold its exclusive lock")
	}
	if !signal {
		fmt.Printf("STATION_TERMINAL_WRITER_LOCKED %d %d\n", pid, start)
		return
	}
	if err := unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0); err != nil {
		t.Fatal("could not terminate the pinned physical custody writer")
	}
	fmt.Printf("STATION_TERMINAL_WRITER_SIGNALLED %d %d\n", pid, start)
}
