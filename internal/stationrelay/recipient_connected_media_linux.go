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
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/wirejson"
)

type recipientConnectedMediaPlan struct {
	Attempt        string    `json:"attempt"`
	GrantID        string    `json:"grantId"`
	SetupUntil     time.Time `json:"setupUntil"`
	ConnectedUntil time.Time `json:"connectedUntil"`
}

type recipientConnectedMediaWindow struct {
	plan                recipientConnectedMediaPlan
	setupMono, stopMono time.Time
}

type recipientConnectedMedia struct {
	output io.Writer
	plans  chan recipientConnectedMediaWindow
	window recipientConnectedMediaWindow
	stream physicalPickupRTPStream
	frames int
}

func newRecipientConnectedMedia(conn *net.UDPConn, reporter *PhysicalPickupMediaReporter, oneWay bool) (*recipientConnectedMedia, error) {
	enabled := os.Getenv("V2_CALLBACK_PHYSICAL_CONNECTED_MEDIA")
	if enabled == "" {
		return nil, nil
	}
	if enabled != "1" || reporter == nil || reporter.kind != PhysicalPickupRecipientMedia || oneWay || os.Geteuid() != recipientAdmissionReaderUID {
		return nil, errors.New("connected recipient media requires the original reciprocal pickup actor")
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return nil, err
	}
	var optionErr error
	if err := raw.Control(func(fd uintptr) {
		optionErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_TIMESTAMPNS_NEW, 1)
	}); err != nil || optionErr != nil {
		return nil, errors.New("connected recipient media kernel timestamp is unavailable")
	}
	return &recipientConnectedMedia{output: reporter.output, plans: make(chan recipientConnectedMediaWindow, 1)}, nil
}

func (m *recipientConnectedMedia) loadPlan(ctx context.Context, scope PhysicalPickupMediaScope) {
	ctx, cancel := context.WithDeadline(ctx, scope.Deadline)
	defer cancel()
	bridge, err := awaitPhysicalPickupBridge(ctx, scope)
	if err != nil {
		return
	}
	dir, err := openPhysicalPickupDirectory(physicalPickupAuditDir)
	if err != nil {
		return
	}
	defer unix.Close(dir)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		body, err := readPhysicalPickupInput(dir, "connected.json", 512)
		if err == nil {
			var plan recipientConnectedMediaPlan
			if !wirejson.Decode(body, &plan) {
				return
			}
			canonical, err := json.Marshal(plan)
			now := time.Now()
			if err != nil || !bytes.Equal(body, canonical) || plan.Attempt != bridge.Attempt || plan.GrantID != bridge.GrantID ||
				!physicalTerminalV6Clock(plan.SetupUntil) || !physicalTerminalV6Clock(plan.ConnectedUntil) ||
				!bridge.CommitAt.Before(plan.SetupUntil) || !plan.SetupUntil.Before(plan.ConnectedUntil) ||
				!now.Before(plan.SetupUntil) || plan.ConnectedUntil.After(scope.Deadline) {
				return
			}
			m.plans <- recipientConnectedMediaWindow{plan: plan, setupMono: now.Add(plan.SetupUntil.Sub(now)),
				stopMono: now.Add(plan.ConnectedUntil.Sub(now))}
			return
		}
		if !errors.Is(err, unix.ENOENT) {
			return
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
}

// Use the already qualified pickup stream as the starting point. No new SSRC,
// RTP clock or transport can qualify the post-setup observation.
func (m *recipientConnectedMedia) observe(pickup physicalPickupRTPStream, sequence uint16, timestamp, ssrc uint32, kernelAt, arrival time.Time) {
	if m.frames == physicalPickupMinimumFrames || pickup.packets < physicalPickupMinimumFrames {
		return
	}
	if m.stream.packets == 0 {
		m.stream = pickup
	}
	if m.window.plan.Attempt == "" {
		select {
		case m.window = <-m.plans:
		default:
		}
	}
	if !m.stream.observe(sequence, timestamp, ssrc, kernelAt) {
		return
	}
	window := m.window
	if window.plan.Attempt == "" || !kernelAt.After(window.plan.SetupUntil) || !kernelAt.Before(window.plan.ConnectedUntil) ||
		!arrival.After(window.setupMono) || !arrival.Before(window.stopMono) || !arrival.Before(window.plan.ConnectedUntil) {
		return
	}
	m.frames++
	if m.frames == physicalPickupMinimumFrames {
		_, _ = fmt.Fprintf(m.output, "STATION_PHYSICAL_RECIPIENT_CONNECTED_AFTER_SETUP %s %s\n", window.plan.Attempt, window.plan.GrantID)
	}
}
