//go:build linux && amd64

package main

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func qaKernelTimestampReader(conn *net.UDPConn) (qaReadCallbackDatagram, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return nil, err
	}
	var socketErr error
	if err := raw.Control(func(fd uintptr) {
		socketErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_NEW, 1)
	}); err != nil {
		return nil, err
	}
	if socketErr != nil {
		return nil, socketErr
	}
	control := make([]byte, unix.CmsgSpace(16))
	return func(packet []byte) (int, *net.UDPAddr, qaCallbackArrival, error) {
		n, metadataBytes, flags, remote, err := conn.ReadMsgUDP(packet, control)
		readAt := time.Now()
		if err != nil {
			return 0, nil, qaCallbackArrival{}, err
		}
		at, err := qaDecodeKernelTimestamp(control[:metadataBytes], flags)
		return n, remote, qaCallbackArrival{at: at, readAt: readAt}, err
	}, nil
}

func qaDecodeKernelTimestamp(metadata []byte, flags int) (time.Time, error) {
	if flags&(unix.MSG_TRUNC|unix.MSG_CTRUNC) != 0 || len(metadata) != unix.CmsgSpace(16) {
		return time.Time{}, errors.New("timestamped UDP datagram did not have a complete timestamp and payload")
	}
	control, err := unix.ParseSocketControlMessage(metadata)
	if err != nil || len(control) != 1 || control[0].Header.Level != unix.SOL_SOCKET ||
		control[0].Header.Type != unix.SO_TIMESTAMPNS_NEW || len(control[0].Data) != 16 {
		return time.Time{}, errors.New("timestamped UDP datagram had unexpected ancillary metadata")
	}
	sec := int64(binary.NativeEndian.Uint64(control[0].Data[:8]))
	nsec := int64(binary.NativeEndian.Uint64(control[0].Data[8:]))
	if sec <= 0 || nsec < 0 || nsec >= int64(time.Second) {
		return time.Time{}, errors.New("timestamped UDP datagram had an invalid receive time")
	}
	return time.Unix(sec, nsec).UTC(), nil
}

func TestCallbackReceiveTimestampRejectsInvalidAncillary(t *testing.T) {
	metadata := make([]byte, unix.CmsgSpace(16))
	binary.NativeEndian.PutUint64(metadata[:8], uint64(unix.CmsgLen(16)))
	binary.NativeEndian.PutUint32(metadata[8:12], unix.SOL_SOCKET)
	binary.NativeEndian.PutUint32(metadata[12:16], unix.SO_TIMESTAMPNS_NEW)
	binary.NativeEndian.PutUint64(metadata[16:24], 1234)
	binary.NativeEndian.PutUint64(metadata[24:], 5678)
	at, err := qaDecodeKernelTimestamp(metadata, 0)
	if err != nil || !at.Equal(time.Unix(1234, 5678)) {
		t.Fatalf("canonical timestamp was not decoded: %v %v", at, err)
	}
	wrongType, wrongTime := append([]byte(nil), metadata...), append([]byte(nil), metadata...)
	binary.NativeEndian.PutUint32(wrongType[12:16], unix.SO_TIMESTAMPNS_OLD)
	binary.NativeEndian.PutUint64(wrongTime[24:], uint64(time.Second))
	for _, tc := range []struct {
		name     string
		metadata []byte
		flags    int
	}{
		{"missing", nil, 0},
		{"duplicate", append(append([]byte(nil), metadata...), metadata...), 0},
		{"short", metadata[:len(metadata)-1], 0},
		{"truncated metadata", metadata, unix.MSG_CTRUNC},
		{"truncated packet", metadata, unix.MSG_TRUNC},
		{"wrong ABI", wrongType, 0},
		{"invalid timespec", wrongTime, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if at, err := qaDecodeKernelTimestamp(tc.metadata, tc.flags); err == nil || !at.IsZero() {
				t.Fatal("invalid ancillary timestamp was accepted")
			}
		})
	}
}

func qaCheckReceiveClock(t *testing.T, start time.Time, arrival qaCallbackArrival) {
	t.Helper()
	wallElapsed := arrival.readAt.Round(0).Sub(start.Round(0))
	monotonicElapsed := arrival.readAt.Sub(start)
	if monotonicElapsed < 0 || (wallElapsed-monotonicElapsed).Abs() > qaReceiveClockTolerance ||
		arrival.at.Before(start.Add(-qaReceiveClockTolerance)) || arrival.at.After(arrival.readAt.Add(qaReceiveClockTolerance)) {
		t.Fatalf("kernel receive time is outside a stable measurement bracket: wall=%s monotonic=%s", wallElapsed, monotonicElapsed)
	}
}

func qaAwaitReadableCallbackSocket(t *testing.T, conn *net.UDPConn) {
	t.Helper()
	raw, err := conn.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		var events int16
		var pollErr error
		err := raw.Control(func(fd uintptr) {
			poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
			_, pollErr = unix.Poll(poll, 0)
			events = poll[0].Revents
		})
		if err != nil || (pollErr != nil && !errors.Is(pollErr, unix.EINTR)) || events & ^int16(unix.POLLIN) != 0 {
			t.Fatalf("loopback timestamp calibration poll failed: %v %v %d", err, pollErr, events)
		}
		if events&unix.POLLIN != 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("loopback timestamp calibration packet never became readable")
}

func TestCallbackReceiveTimestampDelayedRead(t *testing.T) {
	listener, err := net.ListenUDP("udp4", qaLoopback(0))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	read, err := qaKernelTimestampReader(listener)
	if err != nil {
		t.Fatal(err)
	}
	sender, err := net.DialUDP("udp4", qaLoopback(0), listener.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	start := time.Now()
	const payload = "v2-loopback-receive-clock"
	if _, err := sender.Write([]byte(payload)); err != nil {
		t.Fatal(err)
	}
	qaAwaitReadableCallbackSocket(t, listener)
	readableAt := time.Now()
	cutoff := time.UnixMicro(readableAt.Add(25 * time.Millisecond).UnixMicro())
	time.Sleep(100 * time.Millisecond)
	if err := listener.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var buffer [128]byte
	n, source, arrival, err := read(buffer[:])
	if err != nil || source == nil || source.String() != sender.LocalAddr().String() || string(buffer[:n]) != payload {
		t.Fatalf("did not read the exact calibration packet: %v", err)
	}
	qaCheckReceiveClock(t, start, arrival)
	if arrival.at.After(readableAt.Add(qaReceiveClockTolerance)) || arrival.at.Sub(cutoff) >= -qaReceiveClockTolerance ||
		arrival.readAt.Sub(cutoff) <= qaReceiveClockTolerance {
		t.Fatalf("calibration did not distinguish receive from delayed read: kernel=%s read=%s", arrival.at.Sub(cutoff), arrival.readAt.Sub(cutoff))
	}
	t.Logf("loopback calibration: kernel timestamp %s from cutoff, delayed read %s from cutoff", arrival.at.Sub(cutoff), arrival.readAt.Sub(cutoff))
}

func TestNativeCallbackReceiveTimestamp(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_GUARD_QA") != "1" {
		t.Skip("requires the disposable patched callback switch")
	}
	if !t.Run("strict ancillary metadata", TestCallbackReceiveTimestampRejectsInvalidAncillary) ||
		!t.Run("delayed userspace read calibration", TestCallbackReceiveTimestampDelayedRead) {
		return
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), qaCallbackTestLimit)
	defer cancel()
	q := qaBuildCallbackTrialWithRecipient(t, ctx, password, 5078, 5072, qaKernelTimestampReader)
	start := time.Now()
	invite := q.guardedPostClock()
	q.assertDrained()
	if len(q.recipient.inviteArrivals) != 1 || !q.recipient.inviteArrivals[0].at.Equal(invite.at) {
		t.Fatal("timing evidence did not match one exact INVITE datagram")
	}
	arrival := q.recipient.inviteArrivals[0]
	qaCheckReceiveClock(t, start, arrival)
	cutoff := time.UnixMicro(q.request.Deadline.UnixMicro())
	if late := arrival.at.Sub(cutoff); late <= qaReceiveClockTolerance {
		t.Fatalf("late control did not exceed the cutoff and clock tolerance: %s", late)
	}
	t.Logf("exact loopback INVITE: kernel receive timestamp %s from original cutoff, userspace read %s from cutoff (clock tolerance %s)",
		arrival.at.Sub(cutoff), arrival.readAt.Sub(cutoff), qaReceiveClockTolerance)
}
