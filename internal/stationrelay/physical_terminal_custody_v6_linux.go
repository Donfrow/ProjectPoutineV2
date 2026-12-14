package stationrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalTerminalV6StateName  = "terminal-custody-v6.json"
	physicalTerminalV6StageName  = ".terminal-custody-v6.next"
	physicalTerminalV6LockName   = ".writer.lock"
	physicalTerminalV6MaxBytes   = 8192
	physicalTerminalV6ReceiptMax = 512
)

var errPhysicalTerminalV6Collision = errors.New("physical terminal custody observed conflicting original terminal facts")

type PhysicalTerminalCustodyV6Journal struct {
	mu         sync.Mutex
	dir, lock  *os.File
	writer     bool
	failed     bool
	closed     bool
	trustedPin string
	cutoff     time.Time
	state      PhysicalTerminalCustodyV6State
	syncDir    func() error
}

// OpenPhysicalTerminalCustodyV6 creates a single fresh capture. Passing nil
// opens the published facts for inspection under the same exclusive lock.
func OpenPhysicalTerminalCustodyV6(path string, anchor *PhysicalTerminalCustodyV6Anchor, trustedPin string) (*PhysicalTerminalCustodyV6Journal, error) {
	return openPhysicalTerminalCustodyV6(path, anchor, trustedPin, func(dir *os.File) error { return dir.Sync() })
}

func openPhysicalTerminalCustodyV6(path string, anchor *PhysicalTerminalCustodyV6Anchor, trustedPin string,
	syncDirectory func(*os.File) error) (*PhysicalTerminalCustodyV6Journal, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("physical terminal custody directory is unavailable")
	}
	dir := os.NewFile(uintptr(fd), "physical terminal custody directory")
	keep := false
	defer func() {
		if !keep {
			dir.Close()
		}
	}()
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil || info.Uid != uint32(os.Geteuid()) || info.Mode&07777 != 0700 {
		return nil, errors.New("physical terminal custody directory is outside its private boundary")
	}
	flags := unix.O_RDONLY
	if anchor != nil {
		flags = unix.O_RDWR | unix.O_CREAT
	}
	lock, err := openPhysicalTerminalV6File(fd, physicalTerminalV6LockName, flags, 0)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !keep {
			lock.Close()
		}
	}()
	if unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return nil, errors.New("physical terminal custody is held by an active writer or inspector")
	}
	if !physicalTerminalV6NameAbsent(fd, physicalTerminalV6StageName) {
		return nil, errors.New("physical terminal custody has an unconfirmed staging publication")
	}
	journal := &PhysicalTerminalCustodyV6Journal{
		dir: dir, lock: lock, writer: anchor != nil, trustedPin: trustedPin, syncDir: func() error { return syncDirectory(dir) },
	}
	if anchor == nil {
		state, err := readPhysicalTerminalV6State(fd, trustedPin)
		if err != nil {
			return nil, err
		}
		// Reestablish the durability of the published name before inspection
		// after a writer may have stopped between rename and directory fsync.
		if journal.syncDir() != nil {
			return nil, errors.New("physical terminal custody publication durability is unconfirmed")
		}
		journal.state = state
	} else {
		now := time.Now()
		digest, err := physicalTerminalV6Digest(*anchor)
		if !anchor.Valid(trustedPin) || now.Before(anchor.Pickup.ProjectedAt) || !now.Before(anchor.CaptureUntil) ||
			err != nil || digest != anchor.verifiedDigest || !physicalTerminalV6NameAbsent(fd, physicalTerminalV6StateName) {
			return nil, errors.New("physical terminal custody capture requires one fresh exact anchor")
		}
		journal.cutoff = now.Add(anchor.CaptureUntil.Sub(now))
		state := PhysicalTerminalCustodyV6State{Version: 6, Anchor: *anchor, AnchorDigest: digest}
		if err := journal.commit(state, true); err != nil {
			return nil, err
		}
		if !journal.live(time.Now()) {
			return nil, errors.New("physical terminal custody anchor missed its capture window")
		}
	}
	keep = true
	return journal, nil
}

func (journal *PhysicalTerminalCustodyV6Journal) Close() error {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	if journal.closed {
		return nil
	}
	journal.closed = true
	return errors.Join(journal.lock.Close(), journal.dir.Close())
}

func (journal *PhysicalTerminalCustodyV6Journal) Snapshot() (PhysicalTerminalCustodyV6State, error) {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	if journal.closed || journal.failed {
		return PhysicalTerminalCustodyV6State{}, errors.New("physical terminal custody published state is unavailable")
	}
	state := journal.state
	if state.Station != nil {
		station := *state.Station
		state.Station = &station
	}
	if state.Recipient != nil {
		recipient := *state.Recipient
		state.Recipient = &recipient
	}
	return state, nil
}

// Append accepts one exact canonical receipt and returns its ACK digest only
// after its slot and the containing directory have both been synced.
func (journal *PhysicalTerminalCustodyV6Journal) Append(ctx context.Context, body []byte) (string, error) {
	journal.mu.Lock()
	defer journal.mu.Unlock()
	now := time.Now()
	if ctx.Err() != nil || !journal.live(now) {
		return "", errors.New("physical terminal custody capture is closed")
	}
	var receipt PhysicalTerminalCustodyV6Receipt
	next := journal.state
	if len(body) > physicalTerminalV6ReceiptMax || !wirejson.Decode(body, &receipt) || !next.accepts(receipt) ||
		receipt.ObservedAt.After(now) {
		return "", errors.New("physical terminal custody refused an invalid or mismatched receipt")
	}
	canonical, err := json.Marshal(receipt)
	if err != nil || !bytes.Equal(body, canonical) {
		return "", errors.New("physical terminal custody receipt is noncanonical")
	}
	slot, other := &next.Station, &next.Recipient
	if receipt.Kind == PhysicalTerminalCustodyV6Recipient {
		slot, other = other, slot
	}
	if *slot != nil && (*slot).Receipt == receipt {
		if ctx.Err() != nil || !journal.live(time.Now()) {
			return "", errors.New("physical terminal custody missed its original acknowledgement window")
		}
		return (*slot).Digest, nil
	}
	if *slot != nil || (*other != nil && (*other).Receipt.Terminal.Sequence == receipt.Terminal.Sequence) {
		next.Disputed = true
		if err := journal.commit(next, false); err != nil {
			return "", err
		}
		return "", errPhysicalTerminalV6Collision
	}
	digest, err := physicalTerminalV6Digest(receipt)
	if err != nil {
		return "", err
	}
	*slot = &PhysicalTerminalCustodyV6Record{Receipt: receipt, Digest: digest}
	if err := journal.commit(next, false); err != nil {
		return "", err
	}
	if ctx.Err() != nil || !journal.live(time.Now()) {
		return "", errors.New("physical terminal custody missed its original acknowledgement window")
	}
	return digest, nil
}

func (journal *PhysicalTerminalCustodyV6Journal) live(now time.Time) bool {
	return journal.writer && !journal.failed && !journal.closed && !journal.state.Disputed &&
		!now.Before(journal.state.Anchor.Pickup.ProjectedAt) &&
		now.Before(journal.state.Anchor.CaptureUntil) && now.Before(journal.cutoff)
}

func (journal *PhysicalTerminalCustodyV6Journal) commit(state PhysicalTerminalCustodyV6State, first bool) error {
	if !state.Valid(journal.trustedPin) {
		return errors.New("physical terminal custody state did not validate")
	}
	if err := journal.publish(state, first); err != nil {
		journal.failed = true
		return errors.New("physical terminal custody durability is unconfirmed")
	}
	journal.state = state
	return nil
}

func (journal *PhysicalTerminalCustodyV6Journal) publish(state PhysicalTerminalCustodyV6State, first bool) error {
	body, err := json.Marshal(state)
	if err != nil || len(body)+1 > physicalTerminalV6MaxBytes {
		return errors.New("physical terminal custody state exceeds its publication bound")
	}
	dir := int(journal.dir.Fd())
	stage, err := openPhysicalTerminalV6File(dir, physicalTerminalV6StageName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0)
	if err != nil {
		return err
	}
	defer stage.Close()
	renamed := false
	defer func() {
		if !renamed {
			_ = unix.Unlinkat(dir, physicalTerminalV6StageName, 0)
		}
	}()
	body = append(body, '\n')
	if count, err := stage.Write(body); err != nil || count != len(body) {
		return errors.New("physical terminal custody stage write was incomplete")
	}
	if err := stage.Sync(); err != nil {
		return err
	}
	if err := stage.Close(); err != nil {
		return err
	}
	var flags uint
	if first {
		flags = unix.RENAME_NOREPLACE
	}
	if err := unix.Renameat2(dir, physicalTerminalV6StageName, dir, physicalTerminalV6StateName, flags); err != nil {
		return err
	}
	renamed = true
	return journal.syncDir()
}

func physicalTerminalV6NameAbsent(dir int, name string) bool {
	var info unix.Stat_t
	return errors.Is(unix.Fstatat(dir, name, &info, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT)
}

func openPhysicalTerminalV6File(dir int, name string, flags int, maximum int64) (*os.File, error) {
	fd, err := unix.Openat(dir, name, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil || info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0600 ||
		info.Uid != uint32(os.Geteuid()) || info.Nlink != 1 || info.Size > maximum {
		unix.Close(fd)
		return nil, errors.New("physical terminal custody file is outside its private boundary")
	}
	return os.NewFile(uintptr(fd), name), nil
}

func readPhysicalTerminalV6State(dir int, trustedPin string) (PhysicalTerminalCustodyV6State, error) {
	var state PhysicalTerminalCustodyV6State
	file, err := openPhysicalTerminalV6File(dir, physicalTerminalV6StateName, unix.O_RDONLY, physicalTerminalV6MaxBytes)
	if err != nil {
		return state, err
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, physicalTerminalV6MaxBytes+1))
	if err != nil || len(body) > physicalTerminalV6MaxBytes || !wirejson.Decode(body, &state) || !state.Valid(trustedPin) {
		return PhysicalTerminalCustodyV6State{}, errors.New("physical terminal custody published state is invalid")
	}
	canonical, err := json.Marshal(state)
	if err != nil || !bytes.Equal(body, append(canonical, '\n')) {
		return PhysicalTerminalCustodyV6State{}, errors.New("physical terminal custody published state is noncanonical")
	}
	return state, nil
}
