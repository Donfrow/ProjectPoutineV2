//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

const (
	stationRelayFixtureInput     = "/station-relay-control/input"
	stationRelayFixtureSocket    = "/station-relay-control/ipc/control/station.sock"
	stationRelayFixtureUID       = 65532
	stationRelayDispatchBarrier  = "/voice-runtime/station-relay-dispatch"
	stationRelayHangupBarrier    = "/voice-runtime/station-relay-hangup"
	stationRelayRejectedBarrier  = "/voice-runtime/station-relay-rejected"
	stationRelayDeliveredBarrier = "/voice-runtime/station-relay-delivered"
)

func TestNativeCallbackStationRelayQualification(t *testing.T) {
	mode := os.Getenv("V2_VOICE_CALLBACK_STATION_RELAY_MODE")
	if mode == "" {
		t.Skip("requires the disposable station relay fixture")
	}
	if os.Geteuid() != stationRelayFixtureUID {
		t.Fatal("requires the disposable switch UID")
	}
	if mode == "wrong-peer" {
		requireStationRelayWrongPeerDenied(t)
		return
	}
	executorMode := mode == "executor-delivery" || mode == "executor-stale-ready" || mode == "browser-delivery" || mode == "browser-stale-ready"
	if !executorMode && mode != "positive" && mode != "bad-password" && mode != "bad-mac" && mode != "kill-after-park" && mode != "pair-delivery" {
		t.Fatal("unknown station relay fixture mode")
	}
	budget := 35 * time.Second
	if mode == "pair-delivery" || executorMode {
		budget = 65 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	t.Cleanup(cancel)
	if executorMode {
		observeStationExecutorFixture(t, ctx, mode)
		return
	}
	station := newStationQualification(t, ctx)
	watch := &qaCallbackTrial{t: t, ctx: ctx, password: station.password,
		events: qaCallbackNativeEvents(t, ctx, station.password)}
	permit := newStationPermitWitness(t, qaCallbackUUID(t))
	nonce := qaCallbackUUID(t)
	tenant := qaCallbackUUID(t)
	issuedAt := time.Now().UTC().Truncate(time.Microsecond)
	permit.cutoff = issuedAt.Add(22 * time.Second)
	if mode == "pair-delivery" {
		claim, err := claimStationPairFixture(ctx, station, permit, nonce)
		if err != nil {
			t.Fatal(err)
		}
		tenant, issuedAt, permit.cutoff = claim.Tenant, claim.IssuedAt, claim.Deadline
	}
	command := station.controlCommand("status", station.boot, permit, "-")
	_, mac, ok := strings.Cut(command, " 0 - ")
	if !ok {
		t.Fatal("could not extract the exact pre-signed read-only status token")
	}
	password := station.password
	if mode == "bad-mac" {
		mac = flipStationRelayNibble(mac)
	}
	if mode == "bad-password" {
		password = flipStationRelayNibble(password)
	}
	scope := stationrelay.Scope{Tenant: tenant, Attempt: permit.attempt, Runtime: station.runtime,
		Core: station.boot, Generation: permit.generation, Digest: permit.digest, StatusMAC: mac,
		IssuedAt: issuedAt, Deadline: permit.cutoff}
	if err := publishStationRelayFixture(scope, password); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("STATION_RELAY_PROVISIONED %s\n", nonce)
	if mode == "bad-password" {
		waitStationRelayFixtureBarrier(t, ctx, stationRelayRejectedBarrier, nonce, 14*time.Second)
		qaWait(t, ctx, 125*time.Millisecond)
		assertStationRelayNativeEvents(t, watch, station.boot, "")
		if station.api(t, "global_getvar core_uuid") != station.boot || station.api(t, "show channels count") != "0 total." {
			t.Fatal("the authentication-denied run did not leave the original switch empty")
		}
		fmt.Printf("STATION_RELAY_NO_DISPATCH %s\n", nonce)
		return
	}

	waitStationRelayFixtureBarrier(t, ctx, stationRelayDispatchBarrier, nonce, 14*time.Second)
	if mode == "pair-delivery" {
		if station.api(t, "global_getvar core_uuid") != scope.Core || !time.Now().Before(permit.cutoff) {
			t.Fatal("committed station claim lost its switch boot or deadline before arm")
		}
	}
	generation := stationPermitWitness{generation: permit.generation}
	station.requireOK(t, station.control(t, "open", station.boot, generation, "-"))
	t.Cleanup(func() { station.requireOK(t, station.control(t, "retire", station.boot, generation, "-")) })
	station.requireOK(t, station.control(t, "arm", station.boot, permit, "ready"))
	if mode == "pair-delivery" {
		fmt.Printf("STATION_PAIR_ARMED %s\n", nonce)
	}
	call := station.establish(t, permit, false)
	observeStationRelayFacts(t, station, watch, permit, scope.IssuedAt, call.status, nonce, mode == "pair-delivery", func() {
		waitStationRelayFixtureBarrier(t, ctx, stationRelayHangupBarrier, nonce, 3*time.Second)
		endStationRelayFixtureCall(t, station, call)
	}, nil)
}

func observeStationRelayFacts(t *testing.T, station *stationQualification, watch *qaCallbackTrial, permit stationPermitWitness,
	issuedAt time.Time, status stationGuardStatus, nonce string, waitDelivered bool, hangup func(),
	verifyConnectedTeardown func(*testing.T, string, qaCallbackNative, qaCallbackNative), recipient ...string) {
	t.Helper()
	ctx, leg, boot := station.ctx, status.channel, station.boot
	watch.request = qaCallbackRequest{Attempt: permit.attempt, Core: boot, Agent: leg, Deadline: permit.cutoff}
	if len(recipient) > 0 {
		watch.request.Recipient = recipient[0]
	}
	park := watch.await("independent protected station raw Park", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_PARK" && e.leg == leg && e.core == boot && e.context == "voice-callback-station" && e.direction == "inbound"
	})
	if park.sequence == 0 || park.at.Before(issuedAt) || !park.at.Before(permit.cutoff) || status.commit.Before(issuedAt) ||
		!status.commit.Before(permit.cutoff) {
		t.Fatal("native Park and its separate signed Answer commit are outside the original setup window")
	}
	requireStationRelayLegVisibility(t, station, leg, true)
	fmt.Printf("STATION_RELAY_PARKED %s %s %s %d %d %d\n", nonce, boot, leg, park.sequence, park.at.UnixMicro(), status.commit.UnixMicro())
	if hangup != nil {
		hangup()
	}
	bridgeMode := os.Getenv(physicalBridgeNativeModeEnv)
	terminalBudget := 5 * time.Second
	if verifyConnectedTeardown != nil {
		terminalBudget = time.Until(permit.cutoff.Add(3 * time.Second))
	}
	terminal := watch.awaitFor("independent protected station raw HangupComplete", terminalBudget, func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_HANGUP_COMPLETE" && e.leg == leg && e.core == boot &&
			e.context == "voice-callback-station" && e.direction == "inbound" &&
			(e.cause == "NORMAL_CLEARING" || ((verifyConnectedTeardown != nil || bridgeMode == "hold" || bridgeMode == "revoke") && e.cause != ""))
	})
	var peer qaCallbackNative
	if bridgeMode == "live" && len(recipient) == 1 {
		if verifyConnectedTeardown == nil {
			peer = watch.hangupRecipient()
		} else {
			peer = watch.awaitFor("exact recipient hangup after connected teardown", time.Until(permit.cutoff.Add(3*time.Second)), func(e qaCallbackNative) bool {
				return e.kind == "CHANNEL_HANGUP_COMPLETE" && watch.nativeRecipient(e)
			})
		}
		fmt.Printf("STATION_PHYSICAL_RECIPIENT_TERMINAL %s %s %d %d\n", nonce, peer.leg, peer.sequence, peer.at.UnixMicro())
	}
	station.requireTerminal(t, permit, status)
	station.awaitTerminalEvent(t, permit, leg, recipient...)
	if terminal.sequence <= park.sequence || terminal.at.Before(issuedAt) || terminal.at.After(time.Now()) {
		t.Fatal("native terminal did not have a later sequence and an admissible original raw clock")
	}
	qaWait(t, ctx, 125*time.Millisecond)
	assertStationRelayNativeEvents(t, watch, station.boot, leg, recipient...)
	requireStationRelayLegVisibility(t, station, leg, false, recipient...)
	if verifyConnectedTeardown != nil {
		verifyConnectedTeardown(t, nonce, terminal, peer)
	}
	fmt.Printf("STATION_RELAY_EXPECTED %s %s %s %d %d %d %d %d\n", nonce, boot, leg, park.sequence,
		park.at.UnixMicro(), status.commit.UnixMicro(), terminal.sequence, terminal.at.UnixMicro())
	if waitDelivered {
		waitStationRelayFixtureBarrier(t, ctx, stationRelayDeliveredBarrier, nonce, 18*time.Second)
		station.requireTerminal(t, permit, status)
		assertStationRelayNativeEvents(t, watch, station.boot, leg, recipient...)
		requireStationRelayLegVisibility(t, station, leg, false, recipient...)
		fmt.Printf("STATION_PAIR_NATIVE_DRAINED %s\n", nonce)
	}
}

func requireStationRelayLegVisibility(t *testing.T, station *stationQualification, leg string, live bool, recipient ...string) {
	t.Helper()
	conn, reader, err := qaESL(station.ctx, station.password)
	if err != nil {
		t.Fatal("could not authenticate the native Park visibility check")
	}
	defer conn.Close()
	visibilityLimit := 350 * time.Millisecond
	phase := "Park"
	if live && len(recipient) == 1 {
		phase = "paired bridge"
	}
	if !live {
		visibilityLimit = 750 * time.Millisecond
		phase = "terminal drain"
	}
	ctx, cancel := context.WithTimeout(station.ctx, visibilityLimit)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		t.Fatal("could not bound the native Park visibility check")
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	bootLabel, countLabel, existsLabel := "unavailable", "unavailable", "unavailable"
	bridgeLabel := "not requested"
	maxCount := uint64(1)
	if len(recipient) == 1 {
		maxCount = 2
	}
	for ctx.Err() == nil {
		boot, bootErr := boundedESLAPI(conn, reader, "global_getvar core_uuid")
		if bootErr != nil {
			break
		}
		if boot != station.boot {
			bootLabel = "mismatched"
			break
		}
		bootLabel = "matched"
		reply, countErr := boundedESLAPI(conn, reader, "show channels count")
		count, validCount := stationRelayChannelCount(reply)
		if countErr != nil {
			break
		}
		countLabel = "malformed"
		if validCount {
			countLabel = strconv.FormatUint(count, 10)
		}
		existsLabel = "unavailable"
		exists, existsErr := boundedESLAPI(conn, reader, "uuid_exists "+leg)
		if existsErr != nil {
			break
		}
		existsLabel = "malformed"
		if exists == "true" || exists == "false" {
			existsLabel = exists
		}
		if !validCount || count > maxCount || existsLabel == "malformed" {
			break
		}
		recipientMatches := true
		if len(recipient) == 1 {
			recipientExists, err := boundedESLAPI(conn, reader, "uuid_exists "+recipient[0])
			if err != nil || (recipientExists != "true" && recipientExists != "false") {
				break
			}
			recipientMatches = recipientExists == strconv.FormatBool(live)
			if live && recipientMatches && count == maxCount && exists == "true" {
				bridgeLabel = "unavailable"
				agentPeer, agentErr := boundedESLAPI(conn, reader, "uuid_getvar "+leg+" bridge_uuid")
				recipientPeer, recipientErr := boundedESLAPI(conn, reader, "uuid_getvar "+recipient[0]+" bridge_uuid")
				if agentErr != nil || recipientErr != nil {
					break
				}
				recipientMatches = agentPeer == recipient[0] && recipientPeer == leg
				bridgeLabel = "mismatched"
				if recipientMatches {
					bridgeLabel = "matched"
				}
			}
		}
		if ctx.Err() == nil && recipientMatches && ((live && count == maxCount && exists == "true") || (!live && count == 0 && exists == "false")) {
			return
		}
		// The inventory and UUID lookup can briefly lag Park or termination.
		select {
		case <-ticker.C:
		case <-ctx.Done():
		}
	}
	t.Fatalf("exact native %s visibility check failed: switch_boot=%s channel_count=%s uuid_exists=%s bridge=%s", phase, bootLabel, countLabel, existsLabel, bridgeLabel)
}

func stationRelayChannelCount(reply string) (uint64, bool) {
	countText, ok := strings.CutSuffix(reply, " total.")
	if !ok {
		return 0, false
	}
	count, err := strconv.ParseUint(countText, 10, 64)
	return count, err == nil && strconv.FormatUint(count, 10) == countText
}

func TestStationRelayChannelCountParsesExactly(t *testing.T) {
	for _, test := range []struct {
		reply string
		count uint64
		valid bool
	}{
		{"0 total.", 0, true},
		{"1 total.", 1, true},
		{"11 total.", 11, true},
		{"01 total.", 0, false},
		{"prefix 1 total.", 0, false},
		{"1 total. extra", 0, false},
	} {
		count, valid := stationRelayChannelCount(test.reply)
		if valid != test.valid || (valid && count != test.count) {
			t.Errorf("channel count %q yielded %d, %v", test.reply, count, valid)
		}
	}
}

func endStationRelayFixtureCall(t *testing.T, station *stationQualification, call stationConfirmedDialog) {
	t.Helper()
	branch := qaCallbackUUID(t)
	bye := call.dialog.request("BYE", call.target, branch, call.to, 2, "", "")
	station.writeSIP(t, call.dialog, bye)
	reply := station.final(t, call.dialog, "BYE", branch, 2, 450*time.Millisecond)
	if reply.code == 0 {
		station.writeSIP(t, call.dialog, bye)
		reply = station.final(t, call.dialog, "BYE", branch, 2, 750*time.Millisecond)
	}
	if reply.code != 200 || qaCallbackSIPParameter(reply.to, "tag") != qaCallbackSIPParameter(call.to, "tag") {
		t.Fatalf("protected station BYE did not end the confirmed exact dialog: SIP %d", reply.code)
	}
}

func assertStationRelayNativeEvents(t *testing.T, watch *qaCallbackTrial, boot, leg string, recipient ...string) {
	t.Helper()
	bridged := os.Getenv(physicalBridgeNativeModeEnv) == "live" && len(recipient) == 1
	if !bridged {
		watch.assertNoBridge()
	} else {
		for collecting := true; collecting; {
			select {
			case event, ok := <-watch.events:
				if !ok {
					t.Fatal("native event stream closed during physical bridge teardown")
				}
				watch.seen = append(watch.seen, event)
			default:
				collecting = false
			}
		}
	}
	counts := map[string]int{}
	sequences := map[string]uint64{}
	peerCounts := map[string]int{}
	peerSequences := map[string]uint64{}
	var bridgeSequence uint64
	for _, event := range watch.seen {
		if event.kind == "CHANNEL_BRIDGE" && bridged {
			if bridgeSequence != 0 || event.core != boot || event.first != leg || event.second != recipient[0] ||
				event.bridgeCommit != watch.request.Attempt || !voicewire.IsUUID(event.bridgeGrant) || event.sequence == 0 {
				t.Fatal("physical native stream reported an unrelated or repeated bridge")
			}
			bridgeSequence = event.sequence
			continue
		}
		if len(recipient) > 0 && event.leg == recipient[0] && watch.nativeRecipient(event) {
			if event.kind == "CHANNEL_BRIDGE" {
				t.Fatal("independent native subscription observed a bridge for the prepared recipient")
			}
			peerCounts[event.kind]++
			peerSequences[event.kind] = event.sequence
			continue
		}
		if leg == "" || event.core != boot || event.leg != leg || event.kind == "CHANNEL_BRIDGE" {
			t.Fatal("independent native subscription observed another leg, bridge or boot")
		}
		counts[event.kind]++
		sequences[event.kind] = event.sequence
	}
	answer, park, terminal := sequences["CHANNEL_ANSWER"], sequences["CHANNEL_PARK"], sequences["CHANNEL_HANGUP_COMPLETE"]
	if leg != "" && (counts["CHANNEL_ANSWER"] != 1 || counts["CHANNEL_PARK"] != 1 || counts["CHANNEL_HANGUP_COMPLETE"] != 1 ||
		answer == 0 || answer >= park || park >= terminal) {
		t.Fatal("independent native subscription did not prove one exact Answer, Park and terminal")
	}
	if len(recipient) > 0 && (peerCounts["CHANNEL_ANSWER"] != 1 || peerCounts["CHANNEL_PARK"] != 1 || peerCounts["CHANNEL_HANGUP_COMPLETE"] != 1) {
		t.Fatal("independent native subscription did not prove one exact recipient Answer, Park and terminal")
	}
	if bridged && (bridgeSequence <= park || bridgeSequence <= peerSequences["CHANNEL_PARK"] ||
		bridgeSequence >= terminal || bridgeSequence >= peerSequences["CHANNEL_HANGUP_COMPLETE"]) {
		t.Fatal("physical native history did not place the one bridge between both Parks and both terminals")
	}
}

func flipStationRelayNibble(value string) string {
	last := byte('0')
	if value[len(value)-1] == last {
		last = '1'
	}
	return value[:len(value)-1] + string(last)
}

func publishStationRelayFixture(scope stationrelay.Scope, password string) error {
	body, err := json.Marshal(scope)
	if err != nil || len(body) > 1536 || !scope.Valid() || !eslValidPassword(password) {
		return errors.New("invalid private station relay provision scope or credential")
	}
	var dir unix.Stat_t
	if err := unix.Lstat(stationRelayFixtureInput, &dir); err != nil || dir.Uid != stationRelayFixtureUID ||
		dir.Mode&(unix.S_IFMT|0o7777) != unix.S_IFDIR|0o700 {
		return errors.New("station relay fixture input directory is outside the private boundary")
	}
	if err := installStationRelayFixtureFile("scope.json", body); err != nil {
		return err
	}
	if err := installStationRelayFixtureFile("esl-password", []byte(password)); err != nil {
		return err
	}
	return syncObservationDirectory(stationRelayFixtureInput)
}

func installStationRelayFixtureFile(name string, body []byte) error {
	stage, err := os.CreateTemp(stationRelayFixtureInput, ".provision-*")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())
	defer stage.Close()
	if _, err := stage.Write(body); err != nil {
		return err
	}
	if err := stage.Chmod(0400); err != nil {
		return err
	}
	if err := stage.Sync(); err != nil {
		return err
	}
	if err := stage.Close(); err != nil {
		return err
	}
	return unix.Renameat2(unix.AT_FDCWD, stage.Name(), unix.AT_FDCWD, filepath.Join(stationRelayFixtureInput, name), unix.RENAME_NOREPLACE)
}

func waitStationRelayFixtureBarrier(t *testing.T, parent context.Context, path, nonce string, limit time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err == nil {
			if err := consumeStationRelayFixtureBarrier(file, path, nonce); err != nil {
				t.Fatalf("read station relay fixture barrier %s: %v", filepath.Base(path), err)
			}
			return
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
		}
	}
	t.Fatalf("station relay fixture barrier %s expired", filepath.Base(path))
}

func consumeStationRelayFixtureBarrier(file *os.File, path, nonce string) error {
	defer file.Close()
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil || stat.Uid != stationRelayFixtureUID ||
		stat.Mode&(unix.S_IFMT|0o7777) != unix.S_IFREG|0o600 {
		return errors.New("station relay fixture barrier has an unexpected owner or mode")
	}
	body, err := io.ReadAll(io.LimitReader(file, int64(len(nonce)+2)))
	if err != nil || string(body) != nonce+"\n" {
		return errors.New("station relay fixture barrier has the wrong nonce")
	}
	var current unix.Stat_t
	if err := unix.Lstat(path, &current); err != nil || current.Dev != stat.Dev || current.Ino != stat.Ino {
		return errors.New("station relay fixture barrier changed during verification")
	}
	return os.Remove(path)
}

func requireStationRelayWrongPeerDenied(t *testing.T) {
	t.Helper()
	var entry unix.Stat_t
	if err := unix.Lstat(stationRelayFixtureSocket, &entry); err != nil || entry.Uid != stationRelayFixtureUID ||
		entry.Mode&(unix.S_IFMT|0o7777) != unix.S_IFSOCK|0o660 {
		t.Fatal("wrong-peer probe requires the published live relay socket")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unixpacket", stationRelayFixtureSocket)
	if err != nil {
		t.Fatalf("wrong-peer probe could not connect to the live socket: %v", err)
	}
	defer conn.Close()
	var connected unix.Stat_t
	if err := unix.Lstat(stationRelayFixtureSocket, &connected); err != nil || entry.Dev != connected.Dev || entry.Ino != connected.Ino {
		t.Fatal("wrong-peer probe did not retain the published relay socket")
	}
	socket := conn.(*net.UnixConn)
	raw, err := socket.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var credential *unix.Ucred
	var credErr error
	if err := raw.Control(func(fd uintptr) {
		credential, credErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil || credErr != nil || credential == nil || credential.Uid != stationRelayFixtureUID {
		t.Fatal("wrong-peer probe did not connect to the expected relay identity")
	}
	deadline, _ := ctx.Deadline()
	if err := socket.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if n, err := socket.Write([]byte("station-relay/1\n")); (err == nil && n != len("station-relay/1\n")) ||
		(err != nil && !errors.Is(err, unix.EPIPE) && !errors.Is(err, unix.ECONNRESET)) {
		t.Fatal("wrong-peer probe could not send its exact fixed packet")
	}
	if err := socket.CloseWrite(); err != nil && !errors.Is(err, unix.ENOTCONN) && !errors.Is(err, unix.EPIPE) && !errors.Is(err, unix.ECONNRESET) {
		t.Fatal(err)
	}
	var response [1]byte
	if n, err := socket.Read(response[:]); n != 0 || (!errors.Is(err, io.EOF) && !errors.Is(err, unix.ECONNRESET)) {
		t.Fatalf("wrong connected UID did not receive a clean no-evidence denial: bytes=%d error=%v", n, err)
	}
	fmt.Println("STATION_RELAY_WRONG_PEER_DENIED")
}
