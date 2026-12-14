package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	terminalCustodyPlanDirectory = "/station-terminal-plan"
	terminalCustodyDirectory     = "/station-terminal-custody"
	terminalCustodyStateFile     = "terminal-custody.json"
	terminalCustodyStageFile     = ".terminal-custody.next"
	terminalCustodyLockFile      = ".writer.lock"
	terminalCustodyMaxState      = 8192
	terminalCustodyUID           = 65533
)

type terminalCustodyPlan struct {
	Tenant       string    `json:"tenant"`
	Attempt      string    `json:"attempt"`
	Runtime      string    `json:"runtime"`
	Core         string    `json:"core"`
	Generation   string    `json:"generation"`
	Recipient    string    `json:"recipient"`
	Deadline     time.Time `json:"deadline"`
	CaptureUntil time.Time `json:"captureUntil"`
}

func terminalCustodyClock(at time.Time) bool {
	return at.UnixMicro() > 0 && at.Year() <= 9999 && at == at.UTC().Truncate(time.Microsecond)
}

func (plan terminalCustodyPlan) valid() bool {
	return voicewire.IsUUID(plan.Tenant) && voicewire.IsUUID(plan.Attempt) && voicewire.IsUUID(plan.Runtime) &&
		voicewire.IsUUID(plan.Core) && voicewire.IsUUID(plan.Generation) && voicewire.IsUUID(plan.Recipient) &&
		plan.Recipient != plan.Attempt && terminalCustodyClock(plan.Deadline) && terminalCustodyClock(plan.CaptureUntil) &&
		plan.Deadline.Before(plan.CaptureUntil) && plan.CaptureUntil.Sub(plan.Deadline) <= 30*time.Second
}

func (plan terminalCustodyPlan) matches(scope stationrelay.Scope) bool {
	return plan.Tenant == scope.Tenant && plan.Attempt == scope.Attempt && plan.Runtime == scope.Runtime &&
		plan.Core == scope.Core && plan.Generation == scope.Generation && plan.Deadline.Equal(scope.Deadline)
}

func (plan terminalCustodyPlan) accepts(receipt stationrelay.TerminalCustodyReceipt) bool {
	park, terminal := receipt.Park, receipt.Terminal
	if park.Tenant != plan.Tenant || park.Attempt != plan.Attempt || park.Runtime != plan.Runtime ||
		park.Core != plan.Core || park.Generation != plan.Generation || receipt.Recipient != plan.Recipient ||
		!voicewire.IsUUID(park.Park.Leg) || park.Park.Leg == plan.Recipient || park.Park.Leg == plan.Attempt ||
		park.Park.Sequence <= 0 || terminal.Sequence <= park.Park.Sequence || !terminalCustodyClock(terminal.RawAt) ||
		!terminal.RawAt.Before(plan.CaptureUntil) || !terminalCustodyClock(park.Park.RawAt) || !park.Park.RawAt.Before(plan.Deadline) ||
		!terminalCustodyClock(park.CommitAt) || !park.CommitAt.Before(plan.Deadline) {
		return false
	}
	switch receipt.Kind {
	case "station_terminal":
		return terminal.Leg == park.Park.Leg
	case "recipient_terminal":
		return terminal.Leg == plan.Recipient
	default:
		return false
	}
}

type terminalCustodyRecord struct {
	Receipt stationrelay.TerminalCustodyReceipt `json:"receipt"`
	Digest  string                              `json:"digest"`
}

type terminalCustodyState struct {
	Version       int                                 `json:"version"`
	Scope         terminalCustodyPlan                 `json:"scope"`
	Station       *terminalCustodyRecord              `json:"station,omitempty"`
	Recipient     *terminalCustodyRecord              `json:"recipient,omitempty"`
	Anchor        *terminalCustodyAnchor              `json:"anchor,omitempty"`
	GrantDigest   string                              `json:"grantDigest,omitempty"`
	RecipientPark *terminalCustodyRecipientParkRecord `json:"recipientPark,omitempty"`
}

func (state terminalCustodyState) valid() bool {
	if !state.Scope.valid() || (state.Version == 5) != (state.RecipientPark != nil) {
		return false
	}
	if state.Version == 2 {
		return state.GrantDigest == "" && state.Station == nil && state.Recipient == nil && state.Anchor != nil && state.Anchor.valid(state.Scope)
	}
	if state.Version == 3 {
		return state.GrantDigest == "" && state.Station != nil && state.Recipient == nil && state.Anchor != nil && state.Anchor.valid(state.Scope) &&
			validTerminalCustodyRecord(state.Scope, state.Station, "station_terminal") && state.Anchor.matchesStationTerminal(state.Station.Receipt)
	}
	if state.Version == 4 || state.Version == 5 {
		if !validTerminalCustodyDigest(state.GrantDigest) || state.Anchor == nil || !state.Anchor.valid(state.Scope) ||
			(state.Station != nil && !state.Anchor.matchesTerminal(state.Station.Receipt)) ||
			(state.Recipient != nil && !state.Anchor.matchesTerminal(state.Recipient.Receipt)) {
			return false
		}
		if state.Version == 5 && !state.validRecipientPark() {
			return false
		}
	} else if state.Version != 1 || state.Anchor != nil || state.GrantDigest != "" {
		return false
	}
	if !validTerminalCustodyRecord(state.Scope, state.Station, "station_terminal") ||
		!validTerminalCustodyRecord(state.Scope, state.Recipient, "recipient_terminal") {
		return false
	}
	return state.Station == nil || state.Recipient == nil ||
		state.Station.Receipt.Park == state.Recipient.Receipt.Park &&
			state.Station.Receipt.Terminal.Sequence != state.Recipient.Receipt.Terminal.Sequence
}

func validTerminalCustodyDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && hex.EncodeToString(decoded) == value &&
		!bytes.Equal(decoded, make([]byte, sha256.Size))
}

func validTerminalCustodyRecord(plan terminalCustodyPlan, record *terminalCustodyRecord, kind string) bool {
	if record == nil {
		return true
	}
	body, err := json.Marshal(record.Receipt)
	return err == nil && record.Receipt.Kind == kind && plan.accepts(record.Receipt) && record.Digest == terminalCustodyDigest(body)
}

func terminalCustodyDigest(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

type terminalCustodyJournal struct {
	dir     *os.File
	lock    *os.File
	path    string
	state   terminalCustodyState
	failed  bool
	writer  bool
	persist func(dir, name, staging string, state any) error
}

// Fresh capture never resumes a previous attempt. Inspection acquires the
// same exclusive lock and only reads the published state.
func openTerminalCustodyJournal(path string, plan *terminalCustodyPlan) (*terminalCustodyJournal, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("terminal custody journal directory is unavailable")
	}
	dir := os.NewFile(uintptr(fd), "terminal-custody-directory")
	keep := false
	defer func() {
		if !keep {
			dir.Close()
		}
	}()
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || info.Uid != uint32(os.Geteuid()) || info.Mode&07777 != 0700 {
		return nil, errors.New("terminal custody journal directory is outside its private boundary")
	}
	flags := unix.O_RDONLY
	if plan != nil {
		flags = unix.O_RDWR | unix.O_CREAT
	}
	lock, err := terminalCustodyFile(fd, terminalCustodyLockFile, flags, 0)
	if err != nil {
		return nil, errors.New("terminal custody journal lock is unavailable")
	}
	defer func() {
		if !keep {
			lock.Close()
		}
	}()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return nil, errors.New("terminal custody journal is held by an active writer")
	}
	journal := &terminalCustodyJournal{
		dir: dir, lock: lock, path: fmt.Sprintf("/proc/self/fd/%d", fd), writer: plan != nil, persist: persistState,
	}
	if plan == nil {
		state, err := loadTerminalCustodyState(fd)
		if err != nil {
			return nil, err
		}
		// If the original writer died after rename, establish durability of
		// the published name before exposing the recovered state.
		if err := dir.Sync(); err != nil {
			return nil, errors.New("terminal custody recovery could not verify directory durability")
		}
		journal.state = state
	} else {
		if !plan.valid() || !terminalCustodyNameAbsent(fd, terminalCustodyStateFile) || !terminalCustodyNameAbsent(fd, terminalCustodyStageFile) {
			return nil, errors.New("terminal custody capture requires an unused private journal")
		}
		if err := journal.commit(terminalCustodyState{Version: 1, Scope: *plan}); err != nil {
			return nil, err
		}
	}
	keep = true
	return journal, nil
}

func terminalCustodyNameAbsent(dir int, name string) bool {
	var info unix.Stat_t
	return errors.Is(unix.Fstatat(dir, name, &info, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT)
}

func terminalCustodyFile(dir int, name string, flags int, max int64) (*os.File, error) {
	fd, err := unix.Openat(dir, name, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0600 ||
		info.Uid != uint32(os.Geteuid()) || info.Nlink != 1 || info.Size > max {
		unix.Close(fd)
		return nil, errors.New("terminal custody file is outside its private boundary")
	}
	return os.NewFile(uintptr(fd), name), nil
}

func loadTerminalCustodyState(dir int) (terminalCustodyState, error) {
	var state terminalCustodyState
	file, err := terminalCustodyFile(dir, terminalCustodyStateFile, unix.O_RDONLY, terminalCustodyMaxState)
	if err != nil {
		return state, errors.New("terminal custody published state is unavailable")
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, terminalCustodyMaxState+1))
	if err != nil || len(body) > terminalCustodyMaxState || !wirejson.Decode(body, &state) || !state.valid() {
		return terminalCustodyState{}, errors.New("terminal custody published state is invalid")
	}
	canonical, err := json.Marshal(state)
	if err != nil || !bytes.Equal(body, append(canonical, '\n')) {
		return terminalCustodyState{}, errors.New("terminal custody published state is noncanonical")
	}
	return state, nil
}

func (journal *terminalCustodyJournal) close() {
	journal.lock.Close()
	journal.dir.Close()
}

func (journal *terminalCustodyJournal) commit(next terminalCustodyState) error {
	return journal.commitWith(next, journal.persist)
}

func (journal *terminalCustodyJournal) commitWith(next terminalCustodyState, persist func(string, string, string, any) error) error {
	if !journal.writer || journal.failed || !next.valid() {
		return errors.New("terminal custody cannot persist the proposed state")
	}
	if err := persist(journal.path, terminalCustodyStateFile, terminalCustodyStageFile, next); err != nil {
		journal.failed = true
		return errors.New("terminal custody durability is unconfirmed")
	}
	journal.state = next
	return nil
}

func (journal *terminalCustodyJournal) append(receipt stationrelay.TerminalCustodyReceipt, body []byte) (string, error) {
	next := journal.state
	record := &terminalCustodyRecord{Receipt: receipt, Digest: terminalCustodyDigest(body)}
	switch {
	case receipt.Kind == "station_terminal" && next.Station == nil:
		next.Station = record
	case receipt.Kind == "recipient_terminal" && next.Recipient == nil:
		next.Recipient = record
	default:
		return "", errors.New("terminal custody refuses a repeated or unknown slot")
	}
	if err := journal.commit(next); err != nil {
		return "", err
	}
	return record.Digest, nil
}

func (journal *terminalCustodyJournal) appendAnchoredStationTerminal(receipt stationrelay.TerminalCustodyReceipt, body []byte) (string, error) {
	next := journal.state
	if next.Version != 2 {
		return "", errors.New("terminal custody requires a single anchored station continuation")
	}
	record := &terminalCustodyRecord{Receipt: receipt, Digest: terminalCustodyDigest(body)}
	next.Version, next.Station = 3, record
	if err := journal.commit(next); err != nil {
		return "", err
	}
	return record.Digest, nil
}

func loadTerminalCustodyPlan() (terminalCustodyPlan, string, error) {
	var plan terminalCustodyPlan
	fd, err := openStationWitnessDirectory(terminalCustodyPlanDirectory)
	if err != nil {
		return plan, "", err
	}
	defer unix.Close(fd)
	body, err := readStationWitnessInput(fd, "scope.json", 1024)
	if err != nil || !wirejson.Decode(body, &plan) || !plan.valid() {
		return plan, "", errors.New("terminal custody scope is invalid")
	}
	canonical, err := json.Marshal(plan)
	if err != nil || !bytes.Equal(body, canonical) {
		return plan, "", errors.New("terminal custody scope is noncanonical")
	}
	return plan, terminalCustodyDigest(body), nil
}

func terminalCustodyMessage(operation, digest string) []byte {
	return []byte("station-terminal-custody/1 " + operation + " " + digest)
}

func stationTerminalCustody(ctx context.Context, out io.Writer) error {
	if os.Geteuid() != terminalCustodyUID {
		return errors.New("terminal custody writer requires its dedicated Unix identity")
	}
	plan, digest, err := loadTerminalCustodyPlan()
	if err != nil || !time.Now().Before(plan.Deadline) {
		return errors.New("terminal custody setup scope is unavailable")
	}
	journal, err := openTerminalCustodyJournal(terminalCustodyDirectory, &plan)
	if err != nil {
		return err
	}
	defer journal.close()
	setup, cancelSetup := context.WithDeadline(ctx, plan.Deadline)
	defer cancelSetup()
	socket, err := stationrelay.ListenTerminalCustody(setup, terminalCustodyMessage("hello", digest), func() {
		fmt.Fprintf(out, "STATION_TERMINAL_WRITER_LISTENING %s\n", plan.Attempt)
	})
	if err != nil {
		return err
	}
	defer socket.Close()
	if err := socket.Write(setup, terminalCustodyMessage("ready", digest)); err != nil {
		return err
	}
	cancelSetup()

	ctx, cancel := context.WithDeadline(ctx, plan.CaptureUntil)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	for range 2 {
		if err := receiveTerminalCustodyReceipt(ctx, socket, journal, out); err != nil {
			return err
		}
	}
	// Hold the exclusive lock for the remainder of this capture window. An
	// inspector may only open the journal once this process is gone.
	<-ctx.Done()
	return nil
}

func receiveTerminalCustodyReceipt(ctx context.Context, socket *stationrelay.TerminalCustodySocket, journal *terminalCustodyJournal, out io.Writer) error {
	body, err := socket.Read(journal.state.Scope.CaptureUntil)
	if err != nil {
		return errors.New("terminal custody capture ended without the exact pending receipt")
	}
	return storeTerminalCustodyReceipt(ctx, journal, body, func(ack []byte) error { return socket.Write(ctx, ack) }, out)
}

func storeTerminalCustodyReceipt(ctx context.Context, journal *terminalCustodyJournal, body []byte, acknowledge func([]byte) error, out io.Writer) error {
	var receipt stationrelay.TerminalCustodyReceipt
	if ctx.Err() != nil || !wirejson.Decode(body, &receipt) || receipt.Terminal.RawAt.After(time.Now()) {
		return errors.New("terminal custody capture ended without the exact pending receipt")
	}
	canonical, err := json.Marshal(receipt)
	if err != nil || !bytes.Equal(body, canonical) {
		return errors.New("terminal custody receipt is noncanonical")
	}
	digest, err := journal.append(receipt, body)
	if err != nil {
		return err
	}
	if err := acknowledge(terminalCustodyMessage("stored", digest)); err != nil {
		return err
	}
	fmt.Fprintf(out, "STATION_TERMINAL_SAVED %s %s %d %s\n", journal.state.Scope.Attempt, receipt.Kind, receipt.Terminal.Sequence, digest)
	return nil
}

func inspectStationTerminalCustody(ctx context.Context, out io.Writer) error {
	if os.Geteuid() != terminalCustodyUID || ctx.Err() != nil {
		return errors.New("terminal custody inspector requires its dedicated Unix identity")
	}
	journal, err := openTerminalCustodyJournal(terminalCustodyDirectory, nil)
	if err != nil {
		return err
	}
	defer journal.close()
	if journal.state.RecipientPark != nil {
		pins, err := loadTerminalCustodyRecipientPins()
		if err != nil || !journal.state.matchesRecipientPins(pins) {
			return errors.New("terminal custody inspector could not validate the original physical recipient proof pins")
		}
	}
	return json.NewEncoder(out).Encode(journal.state)
}

func relayStationTerminalCustody(ctx context.Context, scope stationrelay.Scope, password string, anchor func(context.Context) (stationrelay.ParkCheckpoint, error), out io.Writer) error {
	plan, digest, err := loadTerminalCustodyPlan()
	if err != nil || !plan.matches(scope) || !time.Now().Before(plan.Deadline) {
		return errors.New("terminal custody scope does not match the native relay plan")
	}
	setup, cancelSetup := context.WithDeadline(ctx, plan.Deadline)
	defer cancelSetup()
	socket, err := stationrelay.DialTerminalCustody(setup)
	if err != nil {
		return err
	}
	defer socket.Close()
	if err := socket.Write(setup, terminalCustodyMessage("hello", digest)); err != nil {
		return err
	}
	frame, err := socket.Read(plan.Deadline)
	if err != nil || !bytes.Equal(frame, terminalCustodyMessage("ready", digest)) {
		return errors.New("terminal custody writer did not authenticate this scope")
	}
	cancelSetup()

	ctx, cancel := context.WithDeadline(ctx, plan.CaptureUntil)
	defer cancel()
	acks := make(chan []byte, 1)
	go watchTerminalCustodyWriter(ctx, cancel, socket, plan.CaptureUntil, acks)
	return stationrelay.CaptureTerminalCustody(ctx, scope, password, plan.Recipient, func() {
		if ctx.Err() == nil {
			fmt.Fprintf(out, "STATION_TERMINAL_RELAY_READY %s\n", plan.Attempt)
		}
	}, anchor, func() {
		if ctx.Err() == nil {
			fmt.Fprintf(out, "STATION_TERMINAL_ANCHOR_BOUND %s\n", plan.Attempt)
		}
	}, func(ctx context.Context, receipt stationrelay.TerminalCustodyReceipt) error {
		body, err := json.Marshal(receipt)
		if err != nil || !plan.accepts(receipt) {
			return errors.New("terminal custody relay produced a conflicting receipt")
		}
		if err := socket.Write(ctx, body); err != nil {
			return err
		}
		ackDeadline, cancelACK := context.WithTimeout(ctx, time.Second)
		defer cancelACK()
		select {
		case frame := <-acks:
			if ackDeadline.Err() == nil && bytes.Equal(frame, terminalCustodyMessage("stored", terminalCustodyDigest(body))) {
				return nil
			}
		case <-ackDeadline.Done():
		}
		return errors.New("terminal custody writer did not confirm the exact durable receipt")
	})
}

func watchTerminalCustodyWriter(ctx context.Context, cancel context.CancelFunc, socket *stationrelay.TerminalCustodySocket, cutoff time.Time, acks chan<- []byte) {
	for ctx.Err() == nil {
		frame, err := socket.Read(cutoff)
		if err != nil {
			cancel()
			return
		}
		select {
		case acks <- frame:
		default:
			cancel()
			return
		}
	}
}
