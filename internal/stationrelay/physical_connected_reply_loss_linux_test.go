//go:build callbackstationqa

package stationrelay

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPhysicalConnectedNativeReplyLoss(t *testing.T) {
	start := time.Now().UTC().Truncate(time.Microsecond)
	command := PhysicalConnectedCommand{
		SwitchCore: "10000000-0000-4000-8000-000000000001", Runtime: "10000000-0000-4000-8000-000000000002",
		AdapterBoot: "10000000-0000-4000-8000-000000000003", Attempt: "10000000-0000-4000-8000-000000000004",
		Station: "10000000-0000-4000-8000-000000000005", Recipient: "10000000-0000-4000-8000-000000000006",
		BridgeGrant: "10000000-0000-4000-8000-000000000007", LeaseID: "10000000-0000-4000-8000-000000000008",
		CapabilityDigest: strings.Repeat("a", 64), ScopeDigest: strings.Repeat("b", 64),
		BridgeCommit: start.Add(-time.Second), SetupUntil: start.Add(3 * time.Second), ConnectedUntil: start.Add(10 * time.Second),
	}
	key := [32]byte{1}
	password := strings.Repeat("c", 64)
	signedCommand := "api " + signPhysicalConnected(command, key) + "\n\n"
	ack := "+OK station-connected " + command.LeaseID + "\r\n"
	ackFrame := connectedReplyLossFrame("api/response", ack)
	for _, test := range []struct {
		name, reply string
		late        bool
		partial     bool
		witness     bool
	}{
		{name: "exact witnessed but withheld", reply: ackFrame, witness: true},
		{name: "wrong lease", reply: connectedReplyLossFrame("api/response", "+OK station-connected "+command.BridgeGrant+"\n")},
		{name: "wrong frame", reply: connectedReplyLossFrame("command/reply", ack)},
		{name: "incomplete reply", reply: ackFrame[:len(ackFrame)-2]},
		{name: "no reply"},
		{name: "late reply", reply: ackFrame, late: true},
		{name: "partial command write", reply: ackFrame, partial: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			var late atomic.Bool
			serverDone := make(chan error, 1)
			go func() {
				defer server.Close()
				serverDone <- serveConnectedReplyLossTest(server, password, signedCommand, test.reply, test.partial, func() { late.Store(test.late) })
			}()
			spends, attempts := 0, 0
			witnessed, err := executePhysicalConnectedReplyLoss(t.Context(), command, password, key, func() error {
				spends++
				return nil
			}, func(context.Context) (net.Conn, error) {
				attempts++
				if spends != 1 {
					return nil, fmt.Errorf("native dial occurred before recording the single spend")
				}
				if test.partial {
					return connectedReplyLossPartialConn{Conn: client, command: signedCommand}, nil
				}
				return client, nil
			}, func() time.Time {
				if late.Load() {
					return command.SetupUntil
				}
				return start
			})
			if err == nil || err.Error() != "connected media native promotion is unconfirmed" || witnessed != test.witness || attempts != 1 || spends != 1 {
				t.Errorf("witness=%t, broker error=%v, native dials=%d, spends=%d", witnessed, err, attempts, spends)
			}
			_ = client.Close()
			if err := <-serverDone; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPhysicalConnectedNativeReplyLossPreservesFullWrite(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	start := time.Now()
	deadline := start.Add(time.Second)
	if err := client.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	const command = "api exact-fixture-command\n\n"
	const leaseID = "10000000-0000-4000-8000-000000000008"
	serverDone := make(chan error, 1)
	go func() {
		defer server.Close()
		body := make([]byte, len(command))
		if _, err := io.ReadFull(server, body); err != nil || string(body) != command {
			serverDone <- fmt.Errorf("fixture did not receive the one complete command")
			return
		}
		_, err := io.WriteString(server, connectedReplyLossFrame("api/response", "+OK station-connected "+leaseID+"\n"))
		serverDone <- err
	}()
	witnessed := false
	conn := &physicalConnectedReplyLossConn{
		Conn: client, ctx: t.Context(), command: []byte(command), leaseID: leaseID,
		dialedAt: start, setupUntil: deadline, now: time.Now, witnessed: &witnessed,
	}
	if n, err := conn.Write([]byte(command)); n != len(command) || err != nil || witnessed {
		t.Errorf("exact native write returned %d, %v, with early witness=%t", n, err, witnessed)
	}
	buffer := []byte("untouched")
	if n, err := conn.Read(buffer); n != 0 || err != io.EOF || !witnessed || string(buffer) != "untouched" {
		t.Errorf("native read returned %d, %v, with witness=%t and buffer=%q", n, err, witnessed, buffer)
	}
	if err := <-serverDone; err != nil {
		t.Fatal(err)
	}
}

func connectedReplyLossFrame(kind, body string) string {
	return fmt.Sprintf("Content-Type: %s\nContent-Length: %d\n\n%s", kind, len(body), body)
}

func serveConnectedReplyLossTest(conn net.Conn, password, command, reply string, partial bool, beforeReply func()) error {
	if _, err := io.WriteString(conn, "Content-Type: auth/request\n\n"); err != nil {
		return err
	}
	auth := "auth " + password + "\n\n"
	authRead := make([]byte, len(auth))
	if _, err := io.ReadFull(conn, authRead); err != nil || string(authRead) != auth {
		return fmt.Errorf("test native socket did not receive exact authentication")
	}
	if _, err := io.WriteString(conn, "Content-Type: command/reply\nReply-Text: +OK accepted\n\n"); err != nil {
		return err
	}
	commandRead := make([]byte, len(command))
	n, err := io.ReadFull(conn, commandRead)
	if partial {
		if err != io.ErrUnexpectedEOF || n != len(command)-1 || string(commandRead[:n]) != command[:n] {
			return fmt.Errorf("test native socket did not receive the expected partial command")
		}
		return nil
	}
	if err != nil || string(commandRead) != command {
		return fmt.Errorf("test native socket did not receive the complete exact command")
	}
	beforeReply()
	if reply == "" {
		return nil
	}
	_, err = io.WriteString(conn, reply)
	return err
}

type connectedReplyLossPartialConn struct {
	net.Conn
	command string
}

func (conn connectedReplyLossPartialConn) Write(body []byte) (int, error) {
	if string(body) == conn.command {
		return conn.Conn.Write(body[:len(body)-1])
	}
	return conn.Conn.Write(body)
}
