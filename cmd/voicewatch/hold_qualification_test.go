package main

import (
	"context"
	"crypto/sha256"
	"io"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
	"projectpoutinev2/internal/voicewire"
)

func TestNativeHoldQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_HOLD_QA") != "1" {
		t.Skip("requires the disposable native hold switch")
	}
	password := os.Getenv("V2_VOICE_HOLD_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, stop := context.WithTimeout(context.Background(), 58*time.Second)
	defer stop()
	events := qaHoldEvents(t, ctx, password)
	pair := qaBuildHoldPair(t, ctx, password, events)
	qaVerifyTransferMedia(t, ctx, pair.caller, pair.station)
	t.Log("original bridge carried 12 distinct PCMU packets per direction")

	if status := pair.writeHold(t, ctx, password, callerUUIDForNegative(), true, time.Now().Add(time.Second)); status != "wrong_pair" {
		t.Fatalf("wrong station not fenced: %s", status)
	}
	if status := pair.writeHold(t, ctx, password, pair.b.leg, true, time.Now().Add(-time.Millisecond)); status != "stale" {
		t.Fatalf("stale hold not fenced: %s", status)
	}
	qaSetNativeHold(t, ctx, password, events, pair, true)
	if status := pair.writeHold(t, ctx, password, pair.b.leg, true, time.Now().Add(time.Second)); status != "replay" {
		t.Fatalf("hold replay was not fenced: %s", status)
	}
	qaWait(t, ctx, 200*time.Millisecond)
	qaDrainNativeRTP(pair.caller.rtp)
	qaDrainNativeRTP(pair.station.rtp)
	quietUntil := time.Now().Add(time.Second)
	audibleA, audibleB := make(chan int, 1), make(chan int, 1)
	go func() { audibleA <- pair.caller.receive(quietUntil, pair.station.seed) }()
	go func() { audibleB <- pair.station.receive(quietUntil, pair.caller.seed) }()
	if a, b := <-audibleA, <-audibleB; a != 0 || b != 0 {
		t.Fatalf("held pair carried peer audio: caller heard %d, station heard %d", a, b)
	}
	t.Log("held pair carried zero matching peer packets in both directions during the measured window")
	qaSetNativeHold(t, ctx, password, events, pair, false)
	if status := pair.writeHold(t, ctx, password, pair.b.leg, false, time.Now().Add(time.Second)); status != "replay" {
		t.Fatalf("resume replay was not fenced: %s", status)
	}
	qaVerifyTransferMedia(t, ctx, pair.caller, pair.station)
	if pair.writes != 2 {
		t.Fatalf("expected one hold and one resume write, got %d", pair.writes)
	}
	t.Log("resumed original pair carried 12 distinct PCMU packets per direction on the original RTP sockets")

	callerBye := make(chan error, 1)
	go func() { callerBye <- pair.caller.sip.AwaitRemoteBye(ctx) }()
	end := qaTransferEvent(t, ctx, events, "original native caller timer", func(e qaNativeTransferEvent) bool {
		return e.kind == "CHANNEL_HANGUP_COMPLETE" && e.core == pair.a.core && e.leg == pair.a.leg
	})
	if elapsed := end.at.Sub(pair.a.at); end.cause != "ALLOTTED_TIMEOUT" || elapsed < 43*time.Second || elapsed > 48*time.Second {
		t.Fatalf("hold/resume altered original cutoff: cause=%s elapsed=%s", end.cause, elapsed.Round(time.Millisecond))
	} else {
		t.Logf("original caller native cutoff and dialogs preserved, elapsed=%s", elapsed.Round(time.Millisecond))
	}
	qaAwaitHoldBye(t, ctx, callerBye)
	qaAwaitHoldBye(t, ctx, pair.stationBye)
	pair.caller.cancel()
	pair.station.cancel()

	qaWait(t, ctx, 1200*time.Millisecond)
	ending := qaBuildHoldPair(t, ctx, password, events)
	qaSetNativeHold(t, ctx, password, events, ending, true)
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	if !verifySwitchPeers(conn, reader, ending.command(time.Now().Add(time.Second))) {
		_ = conn.Close()
		t.Fatal("held bridge no longer had the reciprocal pair required for End")
	}
	_, err = boundedESLAPI(conn, reader, "uuid_kill "+ending.a.leg+" NORMAL_CLEARING")
	_ = conn.Close()
	if err != nil || ending.caller.sip.AwaitRemoteBye(ctx) != nil {
		t.Fatal("native End did not terminate the original held caller dialog")
	}
	qaAwaitHoldBye(t, ctx, ending.stationBye)
	t.Log("one native End terminated both matching SIP dialogs while held")
}

type qaHoldPair struct {
	caller, station *qaTransferLeg
	a, b            qaNativeTransferEvent
	directions      <-chan string
	stationBye      <-chan error
	held            bool
	writes          int
}

func qaBuildHoldPair(t *testing.T, ctx context.Context, password string, events <-chan qaNativeTransferEvent) *qaHoldPair {
	t.Helper()
	caller := qaOpenTransferLeg(t, ctx, localsip.Admission, "", 41)
	a := qaTransferEvent(t, ctx, events, "native caller park", func(e qaNativeTransferEvent) bool {
		return e.parked("voice-switch", "7003", eslAdmissionID)
	})
	qaWait(t, ctx, 1200*time.Millisecond)
	code, digest := qaStationCode(t)
	station, directions, bye := qaOpenHeldStation(t, ctx, code)
	b := qaTransferEvent(t, ctx, events, "native station park", func(e qaNativeTransferEvent) bool {
		return e.parked("voice-switch", "7004", eslStationID) && e.core == a.core && e.digest == digest
	})
	qaBridgeTransferLegs(t, ctx, password, a.leg, b.leg, eslAdmissionID)
	qaTransferEvent(t, ctx, events, "exact original bridge", func(e qaNativeTransferEvent) bool { return e.bridge(a, b) })
	return &qaHoldPair{caller: caller, station: station, a: a, b: b, directions: directions, stationBye: bye}
}

func (pair *qaHoldPair) command(deadline time.Time) voicewire.BridgeCommand {
	return voicewire.BridgeCommand{Attempt: pair.a.leg, Observation: pair.a.leg, Core: pair.a.core,
		Caller: pair.a.leg, Station: pair.b.leg, Deadline: deadline}
}

func (pair *qaHoldPair) writeHold(t *testing.T, ctx context.Context, password, station string, held bool, deadline time.Time) string {
	t.Helper()
	if !deadline.After(time.Now()) {
		return "stale"
	}
	if pair.writes != 0 && pair.held == held {
		return "replay"
	}
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		return "transport"
	}
	defer conn.Close()
	command := pair.command(deadline)
	command.Station = station
	if !verifySwitchLeg(conn, reader, command.Caller, eslAdmissionID) ||
		!verifySwitchLeg(conn, reader, command.Station, eslStationID) || !verifySwitchPeers(conn, reader, command) {
		return "wrong_pair"
	}
	if !deadline.After(time.Now()) || conn.SetWriteDeadline(deadline) != nil {
		return "stale"
	}
	commandText := "api uuid_hold "
	if !held {
		commandText += "off "
	}
	pair.writes++
	pair.held = held
	if _, err := io.WriteString(conn, commandText+station+"\n\n"); err != nil {
		return "ambiguous"
	}
	// Keep the connection open long enough for the switch to read the write.
	// The returned command result grants no authority.
	qaWait(t, ctx, 30*time.Millisecond)
	return "sent"
}

func qaSetNativeHold(t *testing.T, ctx context.Context, password string, events <-chan qaNativeTransferEvent, pair *qaHoldPair, held bool) {
	t.Helper()
	now := time.Now()
	if status := pair.writeHold(t, ctx, password, pair.b.leg, held, now.Add(time.Second)); status != "sent" {
		t.Fatalf("native hold/resume write failed: %s", status)
	}
	check, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	kind := "CHANNEL_UNHOLD"
	if held {
		kind = "CHANNEL_HOLD"
	}
	qaTransferEvent(t, check, events, kind, func(e qaNativeTransferEvent) bool {
		return e.kind == kind && e.core == pair.a.core && e.leg == pair.b.leg &&
			e.marker == eslStationID && !e.at.Before(now.Add(-100*time.Millisecond))
	})
	select {
	case direction := <-pair.directions:
		if held && direction != "recvonly" && direction != "inactive" {
			t.Fatalf("native Hold re-INVITE negotiated unexpected local %s", direction)
		}
		if !held && direction != "sendrecv" {
			t.Fatalf("native Resume re-INVITE negotiated unexpected local %s", direction)
		}
		t.Logf("%s and exact station SIP re-INVITE/ACK confirmed, direction=%s", kind, direction)
	case err := <-pair.stationBye:
		t.Fatalf("station dialog ended during native re-INVITE authentication: %v", err)
	case <-check.Done():
		t.Fatal("missing matched native station re-INVITE/ACK")
	}
}

func qaOpenHeldStation(t *testing.T, ctx context.Context, code string) (*qaTransferLeg, <-chan string, <-chan error) {
	t.Helper()
	sip, err := net.ListenUDP("udp4", qaLoopback(0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sip.Close() })
	media, err := net.ListenUDP("udp4", qaLoopback(0))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = media.Close() })
	dialog := localsip.NewDialog(sip, localsip.Station)
	directions, err := dialog.EnableStationHold()
	if err != nil || dialog.SetStationCode(code) != nil {
		t.Fatal("could not enable disposable station renegotiation")
	}
	t.Cleanup(func() { dialog.Cleanup(ctx) })
	port, err := dialog.Establish(ctx, media.LocalAddr().(*net.UDPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	mediaCtx, cancel := context.WithCancel(ctx)
	leg := &qaTransferLeg{sip: dialog, rtp: media, peer: qaLoopback(port), seed: sha256.Sum256([]byte{42}), cancel: cancel}
	done, sipDone := make(chan struct{}), make(chan struct{})
	bye := make(chan error, 1)
	go func() { defer close(done); leg.send(mediaCtx) }()
	go func() { defer close(sipDone); bye <- dialog.AwaitRemoteBye(mediaCtx) }()
	t.Cleanup(func() { cancel(); <-done; <-sipDone })
	return leg, directions, bye
}

func qaAwaitHoldBye(t *testing.T, ctx context.Context, bye <-chan error) {
	t.Helper()
	select {
	case <-ctx.Done():
		t.Fatal("missing matched switch BYE at native end")
	case err := <-bye:
		if err != nil {
			t.Fatalf("matched switch BYE failed: %v", err)
		}
	}
}

func qaDrainNativeRTP(socket *net.UDPConn) {
	var packet [2048]byte
	_ = socket.SetReadDeadline(time.Now().Add(5 * time.Millisecond))
	for {
		if _, _, err := socket.ReadFromUDP(packet[:]); err != nil {
			return
		}
	}
}

func qaHoldEvents(t *testing.T, ctx context.Context, password string) <-chan qaNativeTransferEvent {
	t.Helper()
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	const subscription = "event json CHANNEL_PARK CHANNEL_BRIDGE CHANNEL_HOLD CHANNEL_UNHOLD CHANNEL_HANGUP_COMPLETE\n\n"
	if eslCommand(conn, reader, subscription) != nil || conn.SetDeadline(time.Time{}) != nil {
		t.Fatal("could not subscribe to disposable hold events")
	}
	events := make(chan qaNativeTransferEvent, 32)
	go func() {
		defer close(events)
		for {
			frame, err := readESLFrame(reader)
			if err != nil || frame.contentType != "text/event-json" {
				return
			}
			fields, err := eslEventFields(frame.body)
			if err != nil {
				return
			}
			stamp, err := strconv.ParseInt(fields["Event-Date-Timestamp"], 10, 64)
			if err != nil || stamp <= 0 || !eslUUID(fields["Core-UUID"]) {
				return
			}
			digest, _ := voicewire.StationDigest(fields[stationHeader])
			e := qaNativeTransferEvent{kind: fields["Event-Name"], core: fields["Core-UUID"], leg: fields["Unique-ID"],
				first: fields["Bridge-A-Unique-ID"], second: fields["Bridge-B-Unique-ID"], context: fields["Caller-Context"],
				destination: fields["Caller-Destination-Number"], marker: fields["variable_poutine_voice_observer"],
				direction: fields["Call-Direction"], cause: fields["Hangup-Cause"], digest: digest, at: time.UnixMicro(stamp)}
			select {
			case events <- e:
			case <-ctx.Done():
				return
			}
		}
	}()
	return events
}
