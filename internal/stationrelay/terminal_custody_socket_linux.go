package stationrelay

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

const terminalCustodyControl = "/station-terminal-control"
const maxTerminalCustodyRecipientParkProof = 2048

// TerminalCustodySocket carries only the fixed, bounded custody exchange.
type TerminalCustodySocket struct {
	conn *net.UnixConn
	peer uint32
}

// ListenTerminalCustody publishes the writer endpoint and accepts exactly one
// authenticated relay. The endpoint is unpublished before the exchange.
func ListenTerminalCustody(ctx context.Context, hello []byte, listening func()) (*TerminalCustodySocket, error) {
	if os.Geteuid() != witnessUID {
		return nil, errors.New("terminal custody listener requires its dedicated Unix identity")
	}
	dir, err := openTerminalCustodyControl(false)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	listener, err := listenHandoff(dir, witnessUID, relayGID)
	if err != nil {
		return nil, errors.New("terminal custody socket could not be published")
	}
	defer unix.Unlinkat(dir, socketName, 0)
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	listening()
	conn, err := listener.AcceptUnix()
	if err != nil {
		return nil, errors.New("terminal custody relay did not connect")
	}
	socket := &TerminalCustodySocket{conn: conn, peer: relayUID}
	if !peerUID(conn, relayUID) {
		conn.Close()
		return nil, errors.New("terminal custody relay peer has the wrong Unix identity")
	}
	frame, err := socket.Read(packetDeadline(ctx))
	if err != nil || !bytes.Equal(frame, hello) {
		conn.Close()
		return nil, errors.New("terminal custody relay did not match the prepared scope")
	}
	return socket, nil
}

// DialTerminalCustody connects to the writer before native capture. No caller
// retries or reconnects after this connection is established.
func DialTerminalCustody(ctx context.Context) (*TerminalCustodySocket, error) {
	if os.Geteuid() != relayUID {
		return nil, errors.New("terminal custody publisher requires its dedicated Unix identity")
	}
	dir, err := openTerminalCustodyControl(true)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	conn, err := connectHandoff(ctx, dir, witnessUID, relayGID)
	if err != nil {
		return nil, errors.New("terminal custody writer endpoint is unavailable")
	}
	return &TerminalCustodySocket{conn: conn, peer: witnessUID}, nil
}

func openTerminalCustodyControl(readOnly bool) (int, error) {
	dir, err := unix.Open(terminalCustodyControl, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, errors.New("terminal custody socket directory is unavailable")
	}
	var info unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(dir, &info) != nil || info.Uid != witnessUID || info.Gid != relayGID || info.Mode&07777 != 02750 ||
		unix.Fstatfs(dir, &fs) != nil || (fs.Flags&unix.ST_RDONLY != 0) != readOnly {
		unix.Close(dir)
		return -1, errors.New("terminal custody socket directory has unexpected owner, mode or mount")
	}
	return dir, nil
}

func (socket *TerminalCustodySocket) Close() error { return socket.conn.Close() }

func (socket *TerminalCustodySocket) Read(deadline time.Time) ([]byte, error) {
	return socket.read(deadline, maxPacket)
}

func (socket *TerminalCustodySocket) ReadRecipientParkProof(deadline time.Time) ([]byte, error) {
	return socket.read(deadline, maxTerminalCustodyRecipientParkProof)
}

func (socket *TerminalCustodySocket) read(deadline time.Time, limit int) ([]byte, error) {
	if err := socket.conn.SetReadDeadline(deadline); err != nil {
		return nil, err
	}
	return readHandoffPacket(socket.conn, limit, socket.peer)
}

func (socket *TerminalCustodySocket) Write(ctx context.Context, body []byte) error {
	return socket.write(ctx, body, maxPacket)
}

func (socket *TerminalCustodySocket) WriteRecipientParkProof(ctx context.Context, body []byte) error {
	return socket.write(ctx, body, maxTerminalCustodyRecipientParkProof)
}

func (socket *TerminalCustodySocket) write(ctx context.Context, body []byte, limit int) error {
	if ctx.Err() != nil || len(body) == 0 || len(body) > limit || socket.conn.SetWriteDeadline(packetDeadline(ctx)) != nil {
		return errors.New("terminal custody packet is outside its bounded exchange")
	}
	n, err := socket.conn.Write(body)
	if err != nil || n != len(body) {
		return errors.New("terminal custody packet delivery is unconfirmed")
	}
	return nil
}
