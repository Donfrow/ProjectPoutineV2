//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

const nativeCallbackEndWindow = 15 * time.Second

type nativeCallbackEndCommand struct {
	core, runtime, generation, attempt, digest string
	station, recipient, request                string
	requested, deadline                        time.Time
}

func TestNativeCallbackStationEndQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_STATION_NATIVE_END_QA") != "1" {
		t.Skip("requires the disposable protected callback End switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(t.Context(), qaCallbackTestLimit)
	defer cancel()
	if !t.Run("exact committed bridge stops once after original setup cutoff", func(t *testing.T) {
		trial := openProtectedRecipientTrial(t, ctx, password, 2200*time.Millisecond)
		// The closed pair's replay test outlives the original trial's signaling
		// context. Keep only the station-controller cleanup on the outer budget.
		trial.station.ctx = ctx
		// Give the recipient signaling fixture its own Park lifetime. Native
		// admission and bridge still inherit the original 2.2-second cutoff.
		media := trial.readyBridgePair(time.Now().Add(8 * time.Second))
		beforeBridge := callbackNativeEndCommand(t, trial)
		denyNativeCallbackEnd(t, trial, beforeBridge.signed(trial.station.key))
		trial.verifyBridgeSilence(media)
		trial.queueBridge("ready")
		trial.awaitGuardStatus("bridge-committed")
		bridge := protectedNativeEndBridge(t, trial, media)
		qaWait(t, trial.ctx, time.Until(trial.request.Deadline)+10*time.Millisecond)
		command := callbackNativeEndCommand(t, trial)
		if !command.requested.After(trial.request.Deadline) {
			t.Fatal("native End did not exercise a fresh stop window after setup cutoff")
		}
		assertNativeEndPairPresent(t, trial, "after setup cutoff, before denied End commands")
		denyChangedNativeCallbackEnd(t, trial, command, bridge)
		assertNativeEndPairPresent(t, trial, "after denied End commands")
		drainNativeEndMedia(t, trial.agent.rtp, media.rtp)
		trial.verifyCommittedBridge(media)
		assertNativeEndPairPresent(t, trial, "after fresh reciprocal PCMU, before exact End")

		type apiResult struct {
			text string
			err  error
		}
		signed := command.signed(trial.station.key)
		start := make(chan struct{})
		results := make(chan apiResult, 2)
		for range 2 {
			go func() {
				<-start
				text, err := runNativeCallbackEndAPI(trial.ctx, password, signed)
				results <- apiResult{text, err}
			}()
		}
		close(start)
		first, second := <-results, <-results
		if first.err != nil || second.err != nil {
			t.Fatalf("parallel exact End ESL responses failed: %v / %v", first.err, second.err)
		}
		if strings.HasPrefix(first.text, "+OK station-end-replayed ") {
			first, second = second, first
		}
		committed := requireNativeCallbackEndReply(t, first.text, "station-end-committed", command)
		if replay := requireNativeCallbackEndReply(t, second.text, "station-end-replayed", command); replay != committed {
			t.Fatal("parallel End replay changed the native commitment")
		}
		settleNativeCallbackEndSIP(t, trial, bridge, true)
		changed := command
		changed.request = qaCallbackUUID(t)
		denyNativeCallbackEnd(t, trial, changed.signed(trial.station.key))
		changed = command
		changed.requested = command.requested.Add(-time.Microsecond)
		changed.deadline = command.deadline.Add(-time.Microsecond)
		denyNativeCallbackEnd(t, trial, changed.signed(trial.station.key))
		if replay := requireNativeCallbackEndReply(t, trial.api(signed), "station-end-replayed", command); replay != committed {
			t.Fatal("End retry after both exact terminals changed the native commitment")
		}

		qaWait(t, ctx, time.Until(command.deadline)+10*time.Millisecond)
		if reply, err := runNativeCallbackEndAPI(ctx, password, signed); err != nil || reply != "-ERR station-end-expired" {
			t.Fatalf("identical committed native End became reusable after its independent cutoff: %q, %v", reply, err)
		}
	}) {
		return
	}
	qaWait(t, ctx, 1100*time.Millisecond)
	if !t.Run("lost first diagnostic replays exact native End on the same core", func(t *testing.T) {
		trial := openProtectedRecipientTrial(t, ctx, password, 6*time.Second)
		media := trial.readyBridgePair(trial.request.Deadline)
		trial.queueBridge("ready")
		trial.awaitGuardStatus("bridge-committed")
		bridge := protectedNativeEndBridge(t, trial, media)
		command := callbackNativeEndCommand(t, trial)
		signed := command.signed(trial.station.key)
		conn, _, err := qaESL(trial.ctx, password)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		// Never read the first socket's diagnostic. Prove it executed by the
		// independent switch-originated SIP BYEs and both terminal witnesses.
		if _, err := io.WriteString(conn, "api "+signed+"\n\n"); err != nil {
			t.Fatal("could not send native End before discarding its ESL diagnostic")
		}
		settleNativeCallbackEndSIP(t, trial, bridge, true)
		_ = conn.Close()
		first := requireNativeCallbackEndReply(t, trial.api(signed), "station-end-replayed", command)
		second := requireNativeCallbackEndReply(t, trial.api(signed), "station-end-replayed", command)
		if first != second {
			t.Fatal("lost End diagnostic did not recover a stable native commitment")
		}
	}) {
		return
	}
	qaWait(t, ctx, 1100*time.Millisecond)
	t.Run("natural terminal wins before a new signed End", func(t *testing.T) {
		trial := openProtectedRecipientTrial(t, ctx, password, 6*time.Second)
		media := trial.readyBridgePair(trial.request.Deadline)
		trial.queueBridge("ready")
		trial.awaitGuardStatus("bridge-committed")
		bridge := protectedNativeEndBridge(t, trial, media)
		trial.closeStationDialog()
		settleNativeCallbackEndSIP(t, trial, bridge, false)
		command := callbackNativeEndCommand(t, trial)
		denyNativeCallbackEnd(t, trial, command.signed(trial.station.key))
	})
}

func protectedNativeEndBridge(t *testing.T, trial *protectedRecipientTrial, media *qaTransferLeg) qaCallbackNative {
	t.Helper()
	trial.verifyCommittedBridge(media)
	event := trial.await("exact committed bridge for native End", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_BRIDGE" && e.core == trial.request.Core && e.first == trial.request.Agent &&
			e.second == trial.request.Recipient && e.bridgeCommit == trial.request.Attempt
	})
	if event.sequence <= trial.parkSequence {
		t.Fatal("native End bridge did not follow the exact protected recipient Park")
	}
	assertNativeEndPairPresent(t, trial, "after exact bridge")
	return event
}

func callbackNativeEndCommand(t *testing.T, trial *protectedRecipientTrial) nativeCallbackEndCommand {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	return nativeCallbackEndCommand{
		core: trial.request.Core, runtime: trial.station.runtime, generation: trial.permit.generation,
		attempt: trial.request.Attempt, digest: trial.permit.digest, station: trial.request.Agent,
		recipient: trial.request.Recipient, request: qaCallbackUUID(t), requested: now, deadline: now.Add(nativeCallbackEndWindow),
	}
}

func (command nativeCallbackEndCommand) signed(key []byte) string {
	fields := []string{"end", command.core, command.runtime, command.generation, command.attempt,
		command.digest, command.station, command.recipient, command.request,
		strconv.FormatInt(command.requested.UnixMicro(), 10), strconv.FormatInt(command.deadline.UnixMicro(), 10)}
	args := strings.Join(fields, " ")
	mac := hmac.New(sha256.New, key)
	_, _ = io.WriteString(mac, "station-v2 "+args)
	return "poutine_station_guard " + args + " " + hex.EncodeToString(mac.Sum(nil))
}

func denyChangedNativeCallbackEnd(t *testing.T, trial *protectedRecipientTrial, command nativeCallbackEndCommand, bridge qaCallbackNative) {
	t.Helper()
	key := append([]byte(nil), trial.station.key...)
	key[0] ^= 1
	denyNativeCallbackEnd(t, trial, command.signed(key))
	wrong := qaCallbackUUID(t)
	for _, mutate := range []func(*nativeCallbackEndCommand){
		func(c *nativeCallbackEndCommand) { c.core = wrong },
		func(c *nativeCallbackEndCommand) { c.runtime = wrong },
		func(c *nativeCallbackEndCommand) { c.generation = wrong },
		func(c *nativeCallbackEndCommand) { c.attempt = wrong },
		func(c *nativeCallbackEndCommand) { c.digest = strings.Repeat("d", 64) },
		func(c *nativeCallbackEndCommand) { c.station, c.recipient = c.recipient, c.station },
		func(c *nativeCallbackEndCommand) { c.recipient = wrong },
		func(c *nativeCallbackEndCommand) { c.request = "-" },
		func(c *nativeCallbackEndCommand) { c.deadline = c.deadline.Add(time.Microsecond) },
		func(c *nativeCallbackEndCommand) {
			c.requested = c.requested.Add(time.Second)
			c.deadline = c.requested.Add(nativeCallbackEndWindow)
		},
		func(c *nativeCallbackEndCommand) {
			c.requested = c.requested.Add(-nativeCallbackEndWindow - time.Second)
			c.deadline = c.requested.Add(nativeCallbackEndWindow)
		},
	} {
		changed := command
		mutate(&changed)
		denyNativeCallbackEnd(t, trial, changed.signed(trial.station.key))
	}
	bridgeMicros, err := strconv.ParseInt(bridge.bridgeCommitMicros, 10, 64)
	if err != nil || bridgeMicros <= 0 {
		t.Fatal("could not read exact native bridge commitment time")
	}
	beforeBridge := command
	beforeBridge.requested = time.UnixMicro(bridgeMicros - 1)
	beforeBridge.deadline = beforeBridge.requested.Add(nativeCallbackEndWindow)
	denyNativeCallbackEnd(t, trial, beforeBridge.signed(trial.station.key))
}

func denyNativeCallbackEnd(t *testing.T, trial *protectedRecipientTrial, signed string) {
	t.Helper()
	if reply := trial.api(signed); !strings.HasPrefix(reply, "-ERR ") {
		t.Fatalf("unexpected acceptance of native End: %s", reply)
	}
}

func runNativeCallbackEndAPI(ctx context.Context, password, signed string) (string, error) {
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	return boundedESLAPI(conn, reader, signed)
}

func requireNativeCallbackEndReply(t *testing.T, reply, outcome string, command nativeCallbackEndCommand) int64 {
	t.Helper()
	fields := strings.Fields(reply)
	if len(fields) != 4 || fields[0] != "+OK" || fields[1] != outcome || fields[2] != command.request {
		t.Fatalf("native End response did not return exact %s: %q", outcome, reply)
	}
	micros, err := strconv.ParseInt(fields[3], 10, 64)
	if err != nil || strconv.FormatInt(micros, 10) != fields[3] || micros < command.requested.UnixMicro() || micros >= command.deadline.UnixMicro() {
		t.Fatalf("native End response did not return a commitment within its signed window: %q", reply)
	}
	return micros
}

func assertNativeEndPairPresent(t *testing.T, trial *protectedRecipientTrial, phase string) {
	t.Helper()
	agent := trial.api("uuid_exists " + trial.request.Agent)
	recipient := trial.api("uuid_exists " + trial.request.Recipient)
	if agent != "true" || recipient != "true" {
		t.Fatalf("native End %s requires both exact legs live: Agent=%q, recipient=%q (setup cutoff elapsed %s)",
			phase, agent, recipient, time.Since(trial.request.Deadline).Round(time.Millisecond))
	}
}

func drainNativeEndMedia(t *testing.T, sockets ...*net.UDPConn) {
	t.Helper()
	var buffer [1024]byte
	for _, socket := range sockets {
		if err := socket.SetReadDeadline(time.Now().Add(5 * time.Millisecond)); err != nil {
			t.Fatal("could not bound the pre-End RTP drain")
		}
		for {
			if _, _, err := socket.ReadFromUDP(buffer[:]); err != nil {
				if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
					t.Fatal("could not discard queued RTP before fresh post-cutoff media proof")
				}
				break
			}
		}
	}
}

func settleNativeCallbackEndSIP(t *testing.T, trial *protectedRecipientTrial, bridge qaCallbackNative, switchEndsAgent bool) {
	t.Helper()
	if switchEndsAgent {
		trial.awaitRemoteBYE = true
		trial.closeStationDialog()
	}
	bye := trial.recipient.await(t, trial.ctx, "BYE")
	if bye.callID != trial.request.Recipient {
		t.Fatal("native End addressed the wrong recipient SIP dialog")
	}
	trial.recipient.reply(t, bye, 200)
	recipient := trial.hangupRecipient()
	trial.closeStation()
	station := trial.await("exact protected Agent native terminal for End", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_HANGUP_COMPLETE" && e.core == trial.request.Core && e.leg == trial.request.Agent &&
			e.context == "voice-callback-station" && e.direction == "inbound"
	})
	if station.sequence <= bridge.sequence || recipient.sequence <= bridge.sequence || station.sequence == recipient.sequence {
		t.Fatal("both independent native terminal sequences did not follow the exact bridge")
	}
	trial.assertDialCount(1)
	trial.countExactBridgeCommit()
	trial.assertDrained()
}
