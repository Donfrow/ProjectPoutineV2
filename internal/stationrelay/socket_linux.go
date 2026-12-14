package stationrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/voicewire"
)

const (
	relayUID     = 65532
	witnessUID   = 65533
	relayGID     = 65532
	controlRoot  = "/station-relay"
	controlDir   = "control"
	socketName   = "station.sock"
	readRequest  = "station-relay/1\n"
	maxPacket    = 1024
	packetBudget = time.Second
)

type readResponse struct {
	Version int  `json:"version"`
	Pair    Pair `json:"pair"`
}

// Serve provides the same complete pair to the witness until ctx ends.
func Serve(ctx context.Context, pair Pair) error {
	if os.Geteuid() != relayUID {
		return errors.New("station relay requires its service UID")
	}
	return servePair(ctx, controlRoot, relayUID, relayGID, witnessUID, pair)
}

// Read obtains one complete pair from the local relay.
func Read(ctx context.Context) (Pair, error) {
	if os.Geteuid() != witnessUID {
		return Pair{}, errors.New("station witness requires its service UID")
	}
	return readPair(ctx, controlRoot, relayUID, relayGID)
}

func openControlDir(path string, owner, group uint32) (int, error) {
	const dirFlags = unix.O_PATH | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	parent, err := unix.Open(path, dirFlags, 0)
	if err != nil {
		return -1, fmt.Errorf("open station relay mount: %w", err)
	}
	defer unix.Close(parent)
	var info unix.Stat_t
	if err := unix.Fstat(parent, &info); err != nil {
		return -1, fmt.Errorf("stat station relay mount: %w", err)
	}
	mode := info.Mode & 07777
	if (info.Uid != 0 && info.Uid != owner) || info.Gid != group || (mode != 0750 && mode != 02750) {
		return -1, errors.New("station relay mount has unexpected owner or mode")
	}
	dir, err := unix.Openat(parent, controlDir, dirFlags, 0)
	if err != nil {
		return -1, fmt.Errorf("open station relay control directory: %w", err)
	}
	if err := unix.Fstat(dir, &info); err != nil {
		unix.Close(dir)
		return -1, fmt.Errorf("stat station relay control directory: %w", err)
	}
	if info.Uid != owner || info.Gid != group || info.Mode&07777 != 02750 {
		unix.Close(dir)
		return -1, errors.New("station relay control directory has unexpected owner or mode")
	}
	return dir, nil
}

func pinnedSocketPath(dir int) string {
	return fmt.Sprintf("/proc/self/fd/%d/%s", dir, socketName)
}

func socketIdentity(dir int, owner, group uint32) (unix.Stat_t, error) {
	var info unix.Stat_t
	if err := unix.Fstatat(dir, socketName, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return info, fmt.Errorf("stat station relay socket: %w", err)
	}
	if info.Mode&(unix.S_IFMT|07777) != unix.S_IFSOCK|0660 || info.Uid != owner || info.Gid != group || info.Nlink != 1 {
		return info, errors.New("station relay socket has unexpected type, owner or mode")
	}
	return info, nil
}

func listenPair(dir int, owner, group uint32) (*net.UnixListener, error) {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "station-relay-listener")
	defer file.Close()
	if err := unix.Bind(fd, &unix.SockaddrUnix{Name: pinnedSocketPath(dir)}); err != nil {
		return nil, err
	}
	// Bind cannot accept connections. Fix permissions before publishing the listener.
	keep := false
	defer func() {
		if !keep {
			_ = unix.Unlinkat(dir, socketName, 0)
		}
	}()
	if err := unix.Fchmodat(dir, socketName, 0660, 0); err != nil {
		return nil, err
	}
	if _, err := socketIdentity(dir, owner, group); err != nil {
		return nil, err
	}
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_PASSCRED, 1); err != nil {
		return nil, err
	}
	if err := unix.Listen(fd, 4); err != nil {
		return nil, err
	}
	listener, err := net.FileListener(file)
	if err != nil {
		return nil, err
	}
	unixListener := listener.(*net.UnixListener)
	unixListener.SetUnlinkOnClose(false)
	keep = true
	return unixListener, nil
}

func servePair(ctx context.Context, path string, owner, group, peer uint32, pair Pair) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validSocketPair(pair) {
		return errors.New("invalid complete station relay pair")
	}
	body, err := json.Marshal(readResponse{Version: 1, Pair: pair})
	if err != nil || len(body) > maxPacket {
		return errors.New("invalid station relay response size")
	}
	dir, err := openControlDir(path, owner, group)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	listener, err := listenPair(dir, owner, group)
	if err != nil {
		return fmt.Errorf("listen for station witness: %w", err)
	}
	defer unix.Unlinkat(dir, socketName, 0)
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		serveSocket(ctx, conn, peer, body)
	}
}

func serveSocket(ctx context.Context, conn *net.UnixConn, peer uint32, body []byte) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if !peerUID(conn, peer) || conn.SetDeadline(packetDeadline(ctx)) != nil {
		return
	}
	request, err := readPacket(conn, len(readRequest))
	if err != nil || string(request) != readRequest || !endOfPackets(conn) {
		return
	}
	_, _ = conn.Write(body)
}

func readPair(ctx context.Context, path string, owner, group uint32) (Pair, error) {
	dir, err := openControlDir(path, owner, group)
	if err != nil {
		return Pair{}, err
	}
	defer unix.Close(dir)
	before, err := socketIdentity(dir, owner, group)
	if err != nil {
		return Pair{}, err
	}
	dialer := net.Dialer{Deadline: packetDeadline(ctx), Control: stationRelayPassCredentials}
	conn, err := dialer.DialContext(ctx, "unixpacket", pinnedSocketPath(dir))
	if err != nil {
		return Pair{}, err
	}
	defer conn.Close()
	socket := conn.(*net.UnixConn)
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	after, err := socketIdentity(dir, owner, group)
	if err != nil || before.Dev != after.Dev || before.Ino != after.Ino || !peerUID(socket, owner) {
		return Pair{}, errors.New("station relay peer identity mismatch")
	}
	if err := socket.SetDeadline(dialer.Deadline); err != nil {
		return Pair{}, err
	}
	if n, err := socket.Write([]byte(readRequest)); err != nil || n != len(readRequest) {
		return Pair{}, errors.New("send station relay read request")
	}
	if err := socket.CloseWrite(); err != nil {
		return Pair{}, err
	}
	body, err := readPacket(socket, maxPacket)
	if err != nil {
		return Pair{}, fmt.Errorf("read station relay response packet: %w", err)
	}
	if !endOfPackets(socket) {
		return Pair{}, errors.New("station relay response did not end after one packet")
	}
	var response readResponse
	if err := json.Unmarshal(body, &response); err != nil || response.Version != 1 || !validSocketPair(response.Pair) {
		return Pair{}, errors.New("invalid station relay response")
	}
	canonical, err := json.Marshal(response)
	if err != nil || !bytes.Equal(body, canonical) {
		return Pair{}, errors.New("noncanonical station relay response")
	}
	return response.Pair, nil
}

func peerUID(conn *net.UnixConn, expected uint32) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var matches bool
	if err := raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		// The kernel can report PID zero across PID namespaces while still
		// authenticating the peer UID in the shared user namespace.
		matches = err == nil && cred.Uid == expected
	}); err != nil {
		return false
	}
	return matches
}

func packetDeadline(ctx context.Context) time.Time {
	deadline := time.Now().Add(packetBudget)
	if earlier, ok := ctx.Deadline(); ok && earlier.Before(deadline) {
		return earlier
	}
	return deadline
}

func stationRelayPassCredentials(_, _ string, raw syscall.RawConn) error {
	var optionErr error
	if err := raw.Control(func(fd uintptr) {
		optionErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_PASSCRED, 1)
	}); err != nil {
		return err
	}
	return optionErr
}

func readPacket(conn *net.UnixConn, limit int) ([]byte, error) {
	buf := make([]byte, limit)
	n, _, flags, _, err := conn.ReadMsgUnix(buf, nil)
	if err != nil {
		return nil, err
	}
	// The zero-size control buffer discards ancillary data, including any
	// descriptors. Peer credentials are checked separately via SO_PEERCRED.
	if n == 0 || flags&unix.MSG_TRUNC != 0 {
		return nil, errors.New("invalid station relay packet")
	}
	return buf[:n], nil
}

func endOfPackets(conn *net.UnixConn) bool {
	var buf [1]byte
	n, control, flags, _, err := conn.ReadMsgUnix(buf[:], nil)
	// Linux may echo the MSG_CMSG_CLOEXEC option Go passes to recvmsg.
	// SO_PASSCRED marks an empty packet with MSG_CTRUNC even when Go turns
	// the zero-byte read into EOF. Shutdown has no credentials to discard.
	return n == 0 && control == 0 && flags&^unix.MSG_CMSG_CLOEXEC == 0 && errors.Is(err, io.EOF)
}

func validSocketPair(pair Pair) bool {
	return voicewire.IsUUID(pair.Tenant) && voicewire.IsUUID(pair.Attempt) &&
		voicewire.IsUUID(pair.Runtime) && voicewire.IsUUID(pair.Core) && voicewire.IsUUID(pair.Generation) &&
		voicewire.IsUUID(pair.Park.Leg) && pair.Park.Leg != pair.Attempt && pair.Terminal.Leg == pair.Park.Leg &&
		pair.Park.Sequence > 0 && pair.Terminal.Sequence > pair.Park.Sequence &&
		validSocketTime(pair.Park.RawAt) && validSocketTime(pair.Terminal.RawAt) && validSocketTime(pair.CommitAt)
}

func validSocketTime(at time.Time) bool {
	_, offset := at.Zone()
	return offset == 0 && at.UnixMicro() > 0 && at.Year() <= 9999 && at.Nanosecond()%1000 == 0
}
