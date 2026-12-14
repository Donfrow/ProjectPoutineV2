//go:build callbackstationqa

package stationrelay

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"time"
)

// ExecutePhysicalConnectedWithNativeReplyLossQA witnesses the real switch's
// acknowledgment below the broker, then returns EOF to its normal response
// reader without exposing any of the native response bytes.
func ExecutePhysicalConnectedWithNativeReplyLossQA(ctx context.Context, command PhysicalConnectedCommand, eslPassword string,
	key [32]byte, spend func() error) (bool, error) {
	return executePhysicalConnectedReplyLoss(ctx, command, eslPassword, key, spend, func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
	}, time.Now)
}

func executePhysicalConnectedReplyLoss(ctx context.Context, command PhysicalConnectedCommand, eslPassword string,
	key [32]byte, spend func() error, dial nativeDial, now func() time.Time) (bool, error) {
	witnessed := false
	err := executePhysicalConnected(ctx, command, eslPassword, key, spend, func(ctx context.Context) (net.Conn, error) {
		conn, err := dial(ctx)
		if err != nil {
			return nil, err
		}
		return &physicalConnectedReplyLossConn{
			Conn: conn, ctx: ctx, auth: []byte("auth " + eslPassword + "\n\n"),
			command: []byte("api " + signPhysicalConnected(command, key) + "\n\n"),
			leaseID: command.LeaseID, dialedAt: now(), setupUntil: command.SetupUntil, now: now, witnessed: &witnessed,
		}, nil
	}, now)
	return witnessed, err
}

type physicalConnectedReplyLossConn struct {
	net.Conn
	ctx           context.Context
	auth, command []byte
	leaseID       string
	dialedAt      time.Time
	setupUntil    time.Time
	now           func() time.Time
	witnessed     *bool
	sent          bool
	awaitingReply bool
}

func (conn *physicalConnectedReplyLossConn) Write(body []byte) (int, error) {
	if conn.sent {
		return 0, io.ErrClosedPipe
	}
	if bytes.Equal(body, conn.auth) {
		return conn.Conn.Write(body)
	}
	if !bytes.Equal(body, conn.command) {
		return 0, io.ErrUnexpectedEOF
	}
	conn.sent = true
	n, err := conn.Conn.Write(body)
	conn.awaitingReply = err == nil && n == len(body)
	return n, err
}

func (conn *physicalConnectedReplyLossConn) Read(body []byte) (int, error) {
	if !conn.sent {
		return conn.Conn.Read(body)
	}
	if !conn.awaitingReply {
		return 0, io.EOF
	}
	conn.awaitingReply = false
	defer conn.Conn.Close()
	frame, err := readNativeFrame(bufio.NewReader(conn.Conn))
	reply, crlf := strings.CutSuffix(string(frame.body), "\r\n")
	if !crlf {
		reply = strings.TrimSuffix(reply, "\n")
	}
	observedAt := conn.now()
	if err == nil && frame.kind == "api/response" && frame.reply == "" && reply == "+OK station-connected "+conn.leaseID &&
		conn.ctx.Err() == nil && !observedAt.Before(conn.dialedAt) && observedAt.Before(conn.setupUntil) {
		*conn.witnessed = true
	}
	return 0, io.EOF
}
