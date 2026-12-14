package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalTerminalPairReporterUID  = 65544
	physicalTerminalPairSourceUID    = 65533
	physicalTerminalPairSourcePath   = "/station-physical-terminal-pair-source/input"
	physicalTerminalPairSourceName   = "terminal-custody-v6.json"
	physicalTerminalPairPlanPath     = "/station-physical-terminal-pair-plan/input"
	physicalTerminalPairTLSPath      = "/station-physical-terminal-pair-tls/input"
	physicalTerminalPairPinPath      = "/station-recipient-park-pins/input"
	physicalTerminalPairPurpose      = "callback-physical-terminal-reporter.projectpoutine-v2.internal"
	physicalTerminalPairBusinessPath = "/internal/voice/v1/callback-recipient/physical-terminal-pair"
	physicalTerminalPairMaxBody      = 8192
)

type physicalTerminalPairReporterScope struct {
	Pickup       stationrelay.PhysicalTerminalCustodyV6Pickup `json:"pickup"`
	CaptureUntil time.Time                                    `json:"captureUntil"`
}

func (scope physicalTerminalPairReporterScope) valid() bool {
	return scope.Pickup.Anchor.Valid() && voicewire.IsUUID(scope.Pickup.InteractionID) &&
		voicewire.IsUUID(scope.Pickup.EventID) && scope.Pickup.Revision >= 3 && terminalCustodyClock(scope.Pickup.ProjectedAt) &&
		terminalCustodyClock(scope.CaptureUntil) && !scope.Pickup.ProjectedAt.Before(scope.Pickup.Anchor.CommitAt) &&
		scope.Pickup.ProjectedAt.Before(scope.Pickup.Anchor.CommitAt.Add(2*time.Second)) &&
		scope.CaptureUntil.After(scope.Pickup.ProjectedAt) && scope.CaptureUntil.Sub(scope.Pickup.ProjectedAt) <= time.Minute
}

type physicalTerminalPairAck struct {
	Outcome    string    `json:"outcome"`
	Digest     string    `json:"digest"`
	RecordedAt time.Time `json:"recordedAt"`
}

func submitPhysicalTerminalPair(ctx context.Context, out io.Writer) error {
	return runPhysicalTerminalPairReporter(ctx, out, false)
}

func replayPhysicalTerminalPair(ctx context.Context, out io.Writer) error {
	return runPhysicalTerminalPairReporter(ctx, out, true)
}

func runPhysicalTerminalPairReporter(ctx context.Context, out io.Writer, replay bool) error {
	if os.Geteuid() != physicalTerminalPairReporterUID {
		return errors.New("physical terminal pair requires its separate reporter identity")
	}
	dir, err := openStationWitnessDirectory(physicalTerminalPairPlanPath)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	var scope physicalTerminalPairReporterScope
	if !readStationCanonicalScope(dir, &scope) || !scope.valid() {
		return errors.New("physical terminal pair reporter scope is invalid")
	}
	pins, err := openStationWitnessDirectory(physicalTerminalPairPinPath)
	if err != nil {
		return err
	}
	defer unix.Close(pins)
	pin, err := readStationWitnessInput(pins, "public-key", 64)
	if err != nil || !validTerminalCustodyDigest(string(pin)) {
		return errors.New("physical terminal pair requires the independent native public key pin")
	}
	tlsDir, err := openStationWitnessDirectory(physicalTerminalPairTLSPath)
	if err != nil {
		return err
	}
	defer unix.Close(tlsDir)
	identity, roots, err := stationWitnessTLS(tlsDir, physicalTerminalPairPurpose)
	if err != nil {
		return err
	}
	client, err := voicewire.ConfiguredCallbackWorkerClient(identity, roots, physicalTerminalPairPurpose)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()

	spool, err := openPhysicalTerminalPairSpool(replay)
	if err != nil {
		return err
	}
	defer spool.close()
	var record physicalTerminalPairSpoolRecord
	if replay {
		record, err = spool.replay(scope)
	} else {
		record, err = spool.capture(ctx, scope, string(pin), out)
	}
	if err != nil {
		return err
	}
	state, err := decodePhysicalTerminalPair(record.Body, scope, string(pin))
	if err != nil {
		return err
	}
	if !replay {
		fmt.Fprintf(out, "STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_SYNCED %s %s\n", scope.Pickup.Anchor.Attempt, record.Digest)
	}
	request, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	observed := state.Station.Receipt.ObservedAt
	if state.Recipient.Receipt.ObservedAt.After(observed) {
		observed = state.Recipient.Receipt.ObservedAt
	}
	ack, err := postPhysicalTerminalPair(request, client, record, observed)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_ACK %s %s %s\n", scope.Pickup.Anchor.Attempt, ack.Outcome, ack.Digest)
	return json.NewEncoder(out).Encode(ack)
}

func decodePhysicalTerminalPair(body []byte, scope physicalTerminalPairReporterScope, pin string) (stationrelay.PhysicalTerminalCustodyV6State, error) {
	var state stationrelay.PhysicalTerminalCustodyV6State
	if len(body) > physicalTerminalPairMaxBody || !wirejson.Decode(body, &state) || !scope.valid() ||
		!state.Complete(pin) || state.Anchor.Pickup != scope.Pickup || !state.Anchor.CaptureUntil.Equal(scope.CaptureUntil) {
		return state, errors.New("physical terminal pair is incomplete, disputed or mismatched to the original pickup")
	}
	now := time.Now()
	if state.Station.Receipt.ObservedAt.After(now) || state.Recipient.Receipt.ObservedAt.After(now) {
		return state, errors.New("physical terminal pair observations are outside the current clock")
	}
	canonical, err := json.Marshal(state)
	if err != nil || !bytes.Equal(body, canonical) {
		return state, errors.New("physical terminal pair is not the exact canonical V6 body")
	}
	return state, nil
}

func awaitPhysicalTerminalPairSource(ctx context.Context, cutoff time.Time) ([]byte, error) {
	const directoryFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	ctx, cancel := context.WithDeadline(ctx, cutoff)
	defer cancel()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		dir, err := unix.Open(physicalTerminalPairSourcePath, directoryFlags, 0)
		if err == nil {
			defer unix.Close(dir)
			var info unix.Stat_t
			var fs unix.Statfs_t
			if unix.Fstat(dir, &info) != nil || info.Uid != physicalTerminalPairSourceUID || info.Gid != stationWitnessInputGroup ||
				info.Mode&07777 != 02750 || unix.Fstatfs(dir, &fs) != nil || fs.Flags&unix.ST_RDONLY == 0 {
				return nil, errors.New("physical terminal pair source is outside its read-only boundary")
			}
			for terminalCustodyNameAbsent(dir, physicalTerminalPairSourceName) {
				select {
				case <-ctx.Done():
					return nil, errors.New("original physical terminal pair was not sealed in its capture window")
				case <-tick.C:
				}
			}
			body, err := readRecipientAdmissionPrivateFile(dir, physicalTerminalPairSourceName, physicalTerminalPairSourceUID, 0440,
				physicalTerminalPairMaxBody+1)
			if err != nil || len(body) < 2 || body[len(body)-1] != '\n' || ctx.Err() != nil || !cutoff.After(time.Now()) {
				return nil, errors.New("physical terminal pair source did not supply its sealed V6 body")
			}
			return body[:len(body)-1], nil
		}
		if !errors.Is(err, unix.ENOENT) {
			return nil, errors.New("physical terminal pair source directory is unavailable")
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("original physical terminal pair source did not become available")
		case <-tick.C:
		}
	}
}

func physicalTerminalPairBodyDigest(body []byte) string {
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}

func postPhysicalTerminalPair(ctx context.Context, client *http.Client, record physicalTerminalPairSpoolRecord,
	lastObservation time.Time) (physicalTerminalPairAck, error) {
	var empty physicalTerminalPairAck
	const ackLimit = 512
	unacknowledged := errors.New("physical terminal pair did not receive its exact durable acknowledgement")
	if client == nil || len(record.Body) > physicalTerminalPairMaxBody || record.Digest != physicalTerminalPairBodyDigest(record.Body) {
		return empty, unacknowledged
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://"+voicewire.ServerName+physicalTerminalPairBusinessPath, bytes.NewReader(record.Body))
	if err != nil {
		return empty, unacknowledged
	}
	request.GetBody = nil
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return empty, unacknowledged
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK || response.TLS == nil || response.TLS.Version != tls.VersionTLS13 ||
		response.TLS.ServerName != voicewire.ServerName || len(response.TLS.VerifiedChains) == 0 ||
		len(response.Header.Values("Content-Type")) != 1 || response.Header.Get("Content-Type") != "application/json" ||
		response.Header.Get("Content-Encoding") != "" {
		return empty, unacknowledged
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, ackLimit+1))
	var ack physicalTerminalPairAck
	if err != nil || ctx.Err() != nil || len(body) > ackLimit || !wirejson.Decode(body, &ack) ||
		(ack.Outcome != "stored" && ack.Outcome != "replayed") || ack.Digest != record.Digest ||
		!terminalCustodyClock(ack.RecordedAt) || ack.RecordedAt.Before(lastObservation) || ack.RecordedAt.After(time.Now()) {
		return empty, unacknowledged
	}
	canonical, err := json.Marshal(ack)
	if err != nil || !bytes.Equal(body, append(canonical, '\n')) {
		return empty, unacknowledged
	}
	return ack, nil
}
