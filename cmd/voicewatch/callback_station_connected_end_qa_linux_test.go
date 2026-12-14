//go:build linux && amd64 && callbackstationqa

package main

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
)

const (
	stationConnectedEndEnv         = "V2_CALLBACK_PHYSICAL_CONNECTED_END_QA"
	stationConnectedEndLoss        = "V2_CALLBACK_PHYSICAL_CONNECTED_END_REPLY_LOSS_QA"
	stationConnectedEndRetireFirst = "V2_CALLBACK_PHYSICAL_CONNECTED_END_RETIRE_FIRST_QA"
	stationConnectedEndGate        = "connected-end"
	stationConnectedEndGo          = "connected-end-go"
)

// The fixture witnesses the genuine native response without releasing any
// response bytes to the command caller. The caller has to recover by replay.
type stationConnectedEndLostAck struct {
	reader *bufio.Reader
	reply  string
}

func (loss *stationConnectedEndLostAck) Read([]byte) (int, error) {
	frame, err := readESLFrame(loss.reader)
	if err == nil && frame.contentType == "api/response" && len(frame.body) <= 128 {
		loss.reply = strings.TrimSpace(string(frame.body))
	}
	return 0, io.EOF
}

func TestStationConnectedEndLostAckHidesFrame(t *testing.T) {
	const reply = "+OK station-end-committed 21780e9e-cce9-4724-8e39-5ccc76d9579e 1796827300000000"
	for _, tc := range []struct{ name, kind, witnessed string }{
		{name: "genuine API response", kind: "api/response", witnessed: reply},
		{name: "wrong frame type", kind: "text/event-json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := fmt.Sprintf("Content-Type: %s\nContent-Length: %d\n\n%s", tc.kind, len(reply), reply)
			loss := stationConnectedEndLostAck{reader: bufio.NewReader(strings.NewReader(frame))}
			n, err := loss.Read(make([]byte, 128))
			if n != 0 || err != io.EOF || loss.reply != tc.witnessed {
				t.Fatalf("caller read %d bytes with %v, witness read %q", n, err, loss.reply)
			}
		})
	}
}

type stationConnectedEndScope struct {
	Nonce            string    `json:"nonce"`
	SwitchCore       string    `json:"switchCore"`
	Runtime          string    `json:"runtime"`
	AdapterBoot      string    `json:"adapterBoot"`
	Attempt          string    `json:"attempt"`
	CapabilityDigest string    `json:"capabilityDigest"`
	Station          string    `json:"station"`
	Recipient        string    `json:"recipient"`
	BridgeGrant      string    `json:"bridgeGrant"`
	BridgeCommit     time.Time `json:"bridgeCommit"`
	LeaseID          string    `json:"leaseId"`
	ScopeDigest      string    `json:"scopeDigest"`
	SetupUntil       time.Time `json:"setupUntil"`
	ConnectedUntil   time.Time `json:"connectedUntil"`
}

func (scope stationConnectedEndScope) valid(command stationrelay.PhysicalEndCommand) bool {
	digest, err := hex.DecodeString(scope.ScopeDigest)
	return command.Valid() && eslUUID(scope.Nonce) && eslUUID(scope.LeaseID) &&
		err == nil && len(digest) == sha256.Size && hex.EncodeToString(digest) == scope.ScopeDigest &&
		scope.SetupUntil.Equal(scope.SetupUntil.Truncate(time.Microsecond)) &&
		scope.ConnectedUntil.Equal(scope.ConnectedUntil.Truncate(time.Microsecond)) &&
		scope.BridgeCommit.Before(scope.SetupUntil) && !command.RequestedAt.Before(scope.SetupUntil) &&
		!command.Deadline.After(scope.ConnectedUntil)
}

func (scope stationConnectedEndScope) sign(command stationrelay.PhysicalEndCommand, key [32]byte, connected bool) string {
	verb := "end-physical"
	if connected {
		verb = "end-physical-connected"
	}
	fields := []string{verb, command.SwitchCore, command.Runtime, command.AdapterBoot, command.Attempt,
		command.CapabilityDigest, command.Station, command.Recipient, command.BridgeGrant,
		strconv.FormatInt(command.BridgeCommitAt.UnixMicro(), 10), command.Request,
		strconv.FormatInt(command.RequestedAt.UnixMicro(), 10), strconv.FormatInt(command.Deadline.UnixMicro(), 10)}
	if connected {
		fields = append(fields, scope.LeaseID, scope.ScopeDigest, strconv.FormatInt(scope.SetupUntil.UnixMicro(), 10),
			strconv.FormatInt(scope.ConnectedUntil.UnixMicro(), 10))
	}
	input := strings.Join(fields, " ")
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte("station-v2 " + input))
	return "poutine_station_guard " + input + " " + hex.EncodeToString(mac.Sum(nil))
}

func TestStationPhysicalConnectedEndNativeFixture(t *testing.T) {
	if os.Getenv(stationConnectedEndEnv) != "1" {
		t.Skip("requires disposable connected End worker")
	}
	if os.Geteuid() != physicalEndWorkerUID || os.Getegid() != stationWitnessInputGroup {
		t.Fatal("connected End requires the dedicated End worker identity")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	credentials, err := readPhysicalEndCredentials()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := openStationWitnessDirectory(physicalEndPlanDir)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	spool, err := openPhysicalEndSpool()
	if err != nil {
		t.Fatal(err)
	}
	defer spool.close()
	fmt.Println("STATION_PHYSICAL_CONNECTED_END_WAITING")
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for terminalCustodyNameAbsent(dir, stationConnectedEndGo) {
		select {
		case <-ctx.Done():
			t.Fatal("connected End worker never received its exact observation barrier")
		case <-tick.C:
		}
	}
	var scope stationConnectedEndScope
	trigger, err := readStationWitnessInput(dir, stationConnectedEndGo, 37)
	if err != nil || !readStationWitnessCanonical(dir, "connected-end.json", &scope) || string(trigger) != scope.Nonce+"\n" {
		t.Fatal("connected End worker did not receive the exact confirmed lease and nonce")
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	deadline := minTimeLimit(now.Add(8*time.Second), scope.ConnectedUntil)
	command := stationrelay.PhysicalEndCommand{
		SwitchCore: scope.SwitchCore, Runtime: scope.Runtime, AdapterBoot: scope.AdapterBoot, Attempt: scope.Attempt,
		CapabilityDigest: scope.CapabilityDigest, Station: scope.Station, Recipient: scope.Recipient,
		BridgeGrant: scope.BridgeGrant, BridgeCommitAt: scope.BridgeCommit, Request: qaCallbackUUID(t),
		RequestedAt: now, Deadline: deadline,
	}
	if !scope.valid(command) || deadline.Sub(now) < 3*time.Second {
		t.Fatal("connected End worker did not have both the original lease and sufficient teardown runway")
	}
	ctx, stop := context.WithDeadline(ctx, deadline)
	defer stop()
	call := func(cmd string) string {
		t.Helper()
		conn, reader, err := qaESL(ctx, credentials.ESLPassword)
		if err != nil {
			t.Fatal("authenticate the private End worker on loopback:", err)
		}
		defer conn.Close()
		reply, err := boundedESLAPI(conn, reader, cmd)
		if err != nil {
			t.Fatal("no bounded native End result:", err)
		}
		return reply
	}
	key := credentials.SigningKey
	if os.Getenv(stationConnectedEndRetireFirst) == "1" {
		if call(scope.sign(command, key, true)) != "-ERR station-end-unavailable" {
			t.Fatal("retirement did not deny the exact authenticated connected End")
		}
		if !terminalCustodyNameAbsent(int(spool.dir.Fd()), physicalEndSpentMarker) {
			t.Fatal("retired connected End wrote a fresh native spend marker")
		}
		fmt.Printf("STATION_PHYSICAL_CONNECTED_END_RETIRE_DENIED %s %s %s\n", scope.Nonce, scope.Attempt, command.Request)
		return
	}
	wrongKey := key
	wrongKey[0] ^= 1
	if call(scope.sign(command, wrongKey, true)) != "-ERR station-auth" {
		t.Fatal("native End did not reject the incorrect signing key")
	}
	wrongLease := scope
	wrongLease.LeaseID = qaCallbackUUID(t)
	if call(wrongLease.sign(command, key, true)) != "-ERR station-end-unavailable" {
		t.Fatal("native End did not reject an authenticated but different lease")
	}
	if call(scope.sign(command, key, false)) != "-ERR station-end-unavailable" {
		t.Fatal("native End did not reject legacy authority after the original setup cutoff")
	}
	fmt.Printf("STATION_PHYSICAL_CONNECTED_END_NEGATIVES %s %s\n", scope.Nonce, scope.Attempt)
	if err := spool.spend(physicalEndSpentMarker, []byte(command.Request)); err != nil {
		t.Fatal("connected End native spend is unconfirmed")
	}
	first := scope.sign(command, key, true)
	var firstReply string
	if os.Getenv(stationConnectedEndLoss) == "1" {
		conn, reader, err := qaESL(ctx, credentials.ESLPassword)
		if err != nil {
			t.Fatal("authenticate the private End worker for the loss fixture:", err)
		}
		witness := stationConnectedEndLostAck{reader: reader}
		callerReply, callerErr := boundedESLAPI(conn, bufio.NewReader(&witness), first)
		conn.Close()
		if callerErr == nil || callerReply != "" || witness.reply == "" {
			t.Fatal("the first native response was not observed and withheld")
		}
		firstReply = witness.reply
		fmt.Printf("STATION_PHYSICAL_CONNECTED_END_ACK_LOST %s %s %s\n", scope.Nonce, scope.Attempt, command.Request)
	} else {
		firstReply = call(first)
	}
	fields := strings.Split(firstReply, " ")
	if len(fields) != 4 || fields[0] != "+OK" || fields[1] != "station-end-committed" || fields[2] != command.Request {
		t.Fatal("native End did not commit on the exact promoted lease")
	}
	commit, err := strconv.ParseInt(fields[3], 10, 64)
	if err != nil || commit < now.UnixMicro() || commit >= deadline.UnixMicro() || commit > time.Now().UnixMicro() {
		t.Fatal("native End reported an invalid first commit clock")
	}
	fmt.Printf("STATION_PHYSICAL_CONNECTED_END_COMMITTED %s %s %s %d\n", scope.Nonce, scope.Attempt, command.Request, commit)
	if call(first) != "+OK station-end-replayed" {
		t.Fatal("native End failed to return the inert exact replay outcome")
	}
	if strings.HasPrefix(call(wrongLease.sign(command, key, true)), "+OK") ||
		strings.HasPrefix(call(scope.sign(command, key, false)), "+OK") {
		t.Fatal("native End replay crossed the original lease or command version")
	}
	fmt.Printf("STATION_PHYSICAL_CONNECTED_END_REPLAYED %s %s %s\n", scope.Nonce, scope.Attempt, command.Request)
}

type stationConnectedEndObservation struct {
	started, cutoff time.Time
}

func (o *stationConnectedEndObservation) observe(t *testing.T, station *stationQualification, permit stationPermitWitness, nonce, agent, recipient string) {
	t.Helper()
	waitStationRelayFixtureBarrier(t, station.ctx, stationSIPControlDirectory+"/"+stationConnectedEndGate,
		nonce, time.Until(permit.cutoff.Add(-3*time.Second)))
	requireStationRelayLegVisibility(t, station, agent, true, recipient)
	o.started, o.cutoff = time.Now(), permit.cutoff
	fmt.Printf("STATION_PHYSICAL_CONNECTED_END_OBSERVING %s %s %s %s\n", nonce, station.boot, agent, recipient)
}

func (o *stationConnectedEndObservation) verifyTerminals(t *testing.T, nonce string, agent, recipient qaCallbackNative) {
	t.Helper()
	for _, leg := range []qaCallbackNative{agent, recipient} {
		if o.started.IsZero() || leg.cause == "" || leg.at.UnixMicro() < o.started.UnixMicro() || !leg.at.Before(o.cutoff) {
			t.Fatal("connected End native event fell outside the original connected pair window")
		}
	}
	fmt.Printf("STATION_PHYSICAL_CONNECTED_END_TERMINAL %s %s %s %d %d\n", nonce, agent.leg, recipient.leg,
		agent.at.UnixMicro(), recipient.at.UnixMicro())
}

func (r *stationGenerationRetirementObservation) verifyConnectedEndRetirement(t *testing.T, nonce string, agent, recipient qaCallbackNative) {
	t.Helper()
	if r.started.IsZero() || agent.leg == recipient.leg || agent.cause == "" || recipient.cause == "" {
		t.Fatal("missing exact native terminal evidence before the delayed End")
	}
	// FreeSWITCH stamps each event from its cached wall time. The independent
	// subscriber timestamps receipt in the same monotonic domain as the send.
	// Keep the raw clocks for durable receipt matching and the wall cutoff.
	for _, event := range []qaCallbackNative{agent, recipient} {
		elapsed := event.observedAt.Sub(r.started)
		if event.observedAt.IsZero() || elapsed < 0 || elapsed > stationRetirementTerminalBudget ||
			event.at.IsZero() || !event.at.Before(r.cutoff) || event.sequence == 0 {
			t.Fatal("paired retirement events did not arrive in the exact observation window")
		}
	}
	fmt.Printf("STATION_PHYSICAL_CONNECTED_END_RETIRE_OBSERVED %s %d %d\n", nonce,
		agent.observedAt.Sub(r.started).Microseconds(), recipient.observedAt.Sub(r.started).Microseconds())
	fmt.Printf("STATION_PHYSICAL_GENERATION_RETIRE_TERMINAL %s %s %s %d %d\n", nonce, agent.leg, recipient.leg,
		agent.at.UnixMicro(), recipient.at.UnixMicro())
	fmt.Printf("STATION_PHYSICAL_GENERATION_RETIRE_CAUSES %s %s %s\n", nonce, agent.cause, recipient.cause)
	if reply := r.station.control(t, "open", r.station.boot, r.generation, "-"); reply != "-ERR station-retired" {
		t.Fatalf("signed reopen of the drained generation received unexpected authority: %q", reply)
	}
	fmt.Printf("STATION_PHYSICAL_GENERATION_RETIRE_REFUSED %s %s\n", nonce, r.generation.generation)
}
