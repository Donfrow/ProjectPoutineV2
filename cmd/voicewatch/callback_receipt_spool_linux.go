//go:build linux && callbackstationqa

package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"syscall"

	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	callbackReceiptName        = "callback-receipts.json"
	callbackReceiptStagingName = ".callback-receipts.next"
	callbackReceiptVersionV1   = 1
	callbackReceiptVersionV2   = 2
	maxCallbackReceiptAttempts = 64
	maxCallbackReceiptBytes    = 256 << 10
)

var (
	errInvalidCallbackReceiptState = errors.New("callback receipt spool is invalid")
	errCallbackReceiptUnavailable  = errors.New("callback receipt spool authority is unavailable")
	errCallbackReceiptConflict     = errors.New("callback receipt does not match the reserved native evidence")
	errCallbackReceiptCapacity     = errors.New("callback receipt spool has no free attempt capacity")
)

type callbackReceiptScope = callbackreceipt.Scope
type callbackSpoolReceipt = callbackreceipt.Receipt
type callbackReceiptAck = callbackreceipt.Ack

type callbackReceiptRecord struct {
	Receipt      callbackSpoolReceipt `json:"receipt"`
	Acknowledged bool                 `json:"acknowledged"`
}

type callbackReceiptAttempt struct {
	Scope   callbackReceiptScope    `json:"scope"`
	Records []callbackReceiptRecord `json:"records"`
}

type callbackReceiptState struct {
	Version  int                      `json:"version"`
	Attempts []callbackReceiptAttempt `json:"attempts"`
}

type callbackReceiptID struct {
	boot     string
	sequence uint64
}

type callbackReceiptSpool struct {
	mu           sync.Mutex
	dir, boot    string
	lock         *os.File
	poisoned     bool
	state        callbackReceiptState
	persistState func(dir, name, staging string, state any) error
}

func openCallbackReceiptSpool(dir, boot string) (*callbackReceiptSpool, error) {
	return openCallbackReceiptSpoolWithSync(dir, boot, syncObservationDirectory)
}

func openCallbackReceiptSpoolWithSync(dir, boot string, syncDir func(string) error) (*callbackReceiptSpool, error) {
	if !voicewire.IsUUID(boot) || syncDir == nil {
		return nil, errInvalidCallbackReceiptState
	}
	lock, err := acquireObservationWriter(dir)
	if err != nil {
		return nil, err
	}
	spool := &callbackReceiptSpool{dir: dir, boot: boot, lock: lock, persistState: persistState}
	state, err := readCallbackReceiptState(dir)
	if err == nil {
		err = removeCallbackReceiptStaging(dir)
	}
	// A previous writer may have completed rename before it failed to sync
	// the directory. Validate the visible state and make the name durable
	// before replaying it or allowing a new writer to change it.
	if err == nil {
		err = syncDir(dir)
	}
	if err != nil {
		_ = spool.Close()
		return nil, err
	}
	spool.state = state
	return spool, nil
}

func readCallbackReceiptState(dir string) (callbackReceiptState, error) {
	file, err := os.OpenFile(filepath.Join(dir, callbackReceiptName), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return callbackReceiptState{Version: callbackReceiptVersionV1, Attempts: []callbackReceiptAttempt{}}, nil
	}
	if err != nil {
		return callbackReceiptState{}, errInvalidCallbackReceiptState
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !privateCallbackReceiptFile(info) || info.Size() > maxCallbackReceiptBytes {
		return callbackReceiptState{}, errInvalidCallbackReceiptState
	}
	data, err := io.ReadAll(io.LimitReader(file, maxCallbackReceiptBytes+1))
	var state callbackReceiptState
	if err != nil || len(data) > maxCallbackReceiptBytes || !wirejson.Decode(data, &state) || !state.valid() {
		return callbackReceiptState{}, errInvalidCallbackReceiptState
	}
	return state, nil
}

func removeCallbackReceiptStaging(dir string) error {
	name := filepath.Join(dir, callbackReceiptStagingName)
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !privateCallbackReceiptFile(info) {
		return errInvalidCallbackReceiptState
	}
	// The staging file has no authority. Only a completed rename can publish
	// a receipt. Under the writer lock no live process still needs this file.
	if err := os.Remove(name); err != nil {
		return errCallbackReceiptUnavailable
	}
	return nil
}

func privateCallbackReceiptFile(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode() == 0600 && stat.Uid == uint32(os.Geteuid()) && stat.Nlink == 1
}

func (s *callbackReceiptSpool) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil {
		return nil
	}
	lock := s.lock
	s.lock = nil
	return lock.Close()
}

func callbackReceiptIdentity(r callbackSpoolReceipt) callbackReceiptID {
	return callbackReceiptID{boot: r.Scope.SwitchCore, sequence: r.Sequence}
}

func (a callbackReceiptAttempt) valid() bool {
	if !a.Scope.Valid() || a.Records == nil || len(a.Records) > 3 {
		return false
	}
	var bridge callbackSpoolReceipt
	kinds := make(map[string]bool, len(a.Records))
	for _, item := range a.Records {
		r := item.Receipt
		if r.Scope != a.Scope || !r.Valid() || kinds[r.Kind] {
			return false
		}
		kinds[r.Kind] = true
		if r.Kind == "bridge" {
			bridge = r
		}
	}
	// Typed no-answer occupies the recipient-terminal slot and excludes a
	// bridge regardless of arrival order or the native ordinal on either fact.
	if kinds["recipient_no_answer"] && (kinds["recipient_terminal"] || bridge.Sequence != 0) {
		return false
	}
	if bridge.Sequence != 0 {
		for _, item := range a.Records {
			r := item.Receipt
			// Terminal event time can use FreeSWITCH's cached wall clock. Native
			// sequence orders what this spool captures. Keeping evidence here is
			// not settlement. A receiver unable to qualify the UTC relationship
			// must leave the exact receipt unacknowledged.
			if r.Kind != "bridge" && r.Sequence <= bridge.Sequence {
				return false
			}
		}
	}
	return true
}

func (s callbackReceiptState) valid() bool {
	if (s.Version != callbackReceiptVersionV1 && s.Version != callbackReceiptVersionV2) ||
		s.Attempts == nil || len(s.Attempts) > maxCallbackReceiptAttempts {
		return false
	}
	hasTypedReceipt := false
	attempts, legs, digests := make(map[[2]string]bool), make(map[[2]string]bool), make(map[[2]string]bool)
	seen := make(map[callbackReceiptID]bool)
	for _, attempt := range s.Attempts {
		if !attempt.valid() {
			return false
		}
		scope := attempt.Scope
		attemptID := [2]string{scope.Tenant, scope.Attempt}
		park := callbackReceiptID{scope.SwitchCore, scope.ParkSequence}
		station, recipient := [2]string{scope.SwitchCore, scope.Station}, [2]string{scope.SwitchCore, scope.Recipient}
		digest := [2]string{scope.SwitchCore, scope.TokenDigest}
		if attempts[attemptID] || seen[park] || legs[station] || legs[recipient] || digests[digest] {
			return false
		}
		attempts[attemptID], seen[park], legs[station], legs[recipient], digests[digest] = true, true, true, true, true
		for _, record := range attempt.Records {
			id := callbackReceiptIdentity(record.Receipt)
			if seen[id] {
				return false
			}
			seen[id] = true
			hasTypedReceipt = hasTypedReceipt || record.Receipt.Kind == "recipient_no_answer"
		}
	}
	// Acknowledgment retains the immutable record, so a valid v2 journal
	// always retains the typed fact that caused the upgrade.
	return (s.Version == callbackReceiptVersionV2) == hasTypedReceipt
}

func (s *callbackReceiptSpool) available() bool {
	return s.lock != nil && !s.poisoned
}

func (s *callbackReceiptSpool) commit(next callbackReceiptState) error {
	if !next.valid() {
		return errCallbackReceiptConflict
	}
	encoded, err := json.Marshal(next)
	// persistState uses the same encoding with one trailing newline.
	if err != nil || len(encoded)+1 > maxCallbackReceiptBytes {
		return errCallbackReceiptCapacity
	}
	if err := s.persistState(s.dir, callbackReceiptName, callbackReceiptStagingName, next); err != nil {
		// Persistence may have failed after rename. Expose neither a replay
		// nor a write from this instance until a new locked open reconciles it.
		s.poisoned = true
		return errCallbackReceiptUnavailable
	}
	s.state = next
	return nil
}

// Register reserves space for the exact receipt set. A successful replay
// confirms that reservation and never authorizes repeating native dispatch.
func (s *callbackReceiptSpool) Register(scope callbackReceiptScope) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available() {
		return errCallbackReceiptUnavailable
	}
	scope = scope.Canonical()
	if scope.SwitchCore != s.boot || !scope.Valid() {
		return errCallbackReceiptConflict
	}
	for _, attempt := range s.state.Attempts {
		if attempt.Scope.Tenant == scope.Tenant && attempt.Scope.Attempt == scope.Attempt {
			if attempt.Scope == scope {
				return nil
			}
			return errCallbackReceiptConflict
		}
	}
	if len(s.state.Attempts) >= maxCallbackReceiptAttempts {
		return errCallbackReceiptCapacity
	}
	next := s.state
	next.Attempts = append(slices.Clone(next.Attempts), callbackReceiptAttempt{Scope: scope, Records: []callbackReceiptRecord{}})
	return s.commit(next)
}

func (s *callbackReceiptSpool) Append(receipt callbackSpoolReceipt) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available() {
		return errCallbackReceiptUnavailable
	}
	receipt = receipt.Canonical()
	if receipt.Scope.SwitchCore != s.boot {
		return errCallbackReceiptConflict
	}
	for i, attempt := range s.state.Attempts {
		if attempt.Scope != receipt.Scope {
			continue
		}
		if !receipt.Valid() {
			return errCallbackReceiptConflict
		}
		for _, record := range attempt.Records {
			if record.Receipt == receipt {
				return nil
			}
		}
		next := s.state
		next.Attempts = slices.Clone(next.Attempts)
		next.Attempts[i].Records = append(slices.Clone(attempt.Records), callbackReceiptRecord{Receipt: receipt})
		if receipt.Kind == "recipient_no_answer" {
			// Publish the new format and its first typed fact in the same write.
			next.Version = callbackReceiptVersionV2
		}
		return s.commit(next)
	}
	return errCallbackReceiptConflict
}

func (s *callbackReceiptSpool) Pending() ([]callbackSpoolReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available() {
		return nil, errCallbackReceiptUnavailable
	}
	pending := make([]callbackSpoolReceipt, 0)
	for _, attempt := range s.state.Attempts {
		for _, record := range attempt.Records {
			if !record.Acknowledged {
				pending = append(pending, record.Receipt)
			}
		}
	}
	sort.Slice(pending, func(i, j int) bool {
		a, b := callbackReceiptIdentity(pending[i]), callbackReceiptIdentity(pending[j])
		if a.boot != b.boot {
			return a.boot < b.boot
		}
		return a.sequence < b.sequence
	})
	return pending, nil
}

func (s *callbackReceiptSpool) Acknowledge(ack callbackReceiptAck) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available() {
		return errCallbackReceiptUnavailable
	}
	if !ack.Valid() {
		return errCallbackReceiptConflict
	}
	id := callbackReceiptID{ack.Boot, ack.Sequence}
	for i, attempt := range s.state.Attempts {
		for j, record := range attempt.Records {
			if callbackReceiptIdentity(record.Receipt) != id {
				continue
			}
			if record.Receipt.Digest() != ack.Digest {
				return errCallbackReceiptConflict
			}
			if record.Acknowledged {
				return nil
			}
			next := s.state
			next.Attempts = slices.Clone(next.Attempts)
			next.Attempts[i].Records = slices.Clone(attempt.Records)
			next.Attempts[i].Records[j].Acknowledged = true
			return s.commit(next)
		}
	}
	return errCallbackReceiptConflict
}
