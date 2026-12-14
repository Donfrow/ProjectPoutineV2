//go:build linux && amd64 && callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	stationPairControlDirectory = "/station-pair-control"
	stationPairExecutorIdentity = "/station-pair-executor"
	stationPairExecutorSAN      = "callback-station-executor.projectpoutine-v2.internal"
)

type stationPairNative struct {
	Nonce       string `json:"nonce"`
	Attempt     string `json:"attempt"`
	Runtime     string `json:"runtime"`
	SwitchCore  string `json:"switchCore"`
	AdapterBoot string `json:"adapterBoot"`
	TokenDigest string `json:"tokenDigest"`
}

type stationPairOwnerRecord struct {
	Nonce         string     `json:"nonce"`
	Tenant        string     `json:"tenant"`
	Attempt       string     `json:"attempt"`
	Runtime       string     `json:"runtime"`
	SwitchCore    string     `json:"switchCore"`
	AdapterBoot   string     `json:"adapterBoot"`
	ObservationID string     `json:"observationId"`
	TokenDigest   string     `json:"tokenDigest"`
	Request       string     `json:"request"`
	Binding       string     `json:"binding,omitempty"`
	Queue         string     `json:"queue,omitempty"`
	IssuedAt      *time.Time `json:"issuedAt,omitempty"`
	Deadline      *time.Time `json:"deadline,omitempty"`
}

type stationPairCommitted struct {
	Tenant   string
	IssuedAt time.Time
	Deadline time.Time
}

func claimStationPairFixture(ctx context.Context, station *stationQualification, permit stationPermitWitness, nonce string) (stationPairCommitted, error) {
	dir, err := openStationPairFixtureDirectory()
	if err != nil {
		return stationPairCommitted{}, err
	}
	defer unix.Close(dir)
	setup, err := awaitStationPairSetup(ctx, dir, station, permit, nonce, false)
	if err != nil {
		return stationPairCommitted{}, err
	}
	if setup.Deadline != nil || setup.Binding != "" || setup.Queue != "" {
		return stationPairCommitted{}, errors.New("station pair setup does not identify the exact native attempt")
	}
	client, err := stationPairExecutorClient()
	if err != nil {
		return stationPairCommitted{}, err
	}
	defer client.CloseIdleConnections()
	deadline, err := postStationPairClaim(ctx, client, setup)
	if err != nil {
		return stationPairCommitted{}, err
	}
	fmt.Printf("STATION_PAIR_CLAIM_STORED %s %d\n", nonce, deadline.UnixMicro())

	var ownerRecord stationPairOwnerRecord
	if err := awaitStationPairOwnerFile(ctx, dir, "committed.json", &ownerRecord, 8*time.Second); err != nil {
		return stationPairCommitted{}, err
	}
	issuedAt, ownerDeadline := ownerRecord.IssuedAt, ownerRecord.Deadline
	ownerRecord.IssuedAt, ownerRecord.Deadline = nil, nil
	now := time.Now()
	if ownerRecord != setup || issuedAt == nil || ownerDeadline == nil || !stationPairExactUTC(*issuedAt) ||
		!stationPairExactUTC(*ownerDeadline) || !ownerDeadline.Equal(deadline) || !issuedAt.Before(*ownerDeadline) ||
		issuedAt.After(now) || !ownerDeadline.After(now) || ownerDeadline.Sub(now) > 30*time.Second {
		return stationPairCommitted{}, errors.New("station pair readback does not identify the exact committed claim and its open cutoff")
	}
	fmt.Printf("STATION_PAIR_COMMITTED %s %d %d\n", nonce, issuedAt.UnixMicro(), ownerDeadline.UnixMicro())
	return stationPairCommitted{Tenant: ownerRecord.Tenant, IssuedAt: *issuedAt, Deadline: *ownerDeadline}, nil
}

func openStationPairFixtureDirectory() (int, error) {
	dir, err := unix.Open(stationPairControlDirectory, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, errors.New("station pair control directory is unavailable")
	}
	var directory unix.Stat_t
	if err := unix.Fstat(dir, &directory); err != nil || directory.Gid != stationRelayFixtureUID || directory.Mode&0o007 != 0 {
		_ = unix.Close(dir)
		return -1, errors.New("station pair control directory is outside the private fixture group")
	}
	return dir, nil
}

func awaitStationPairSetup(ctx context.Context, dir int, station *stationQualification, permit stationPermitWitness, nonce string,
	browserAttempt bool) (stationPairOwnerRecord, error) {
	native := stationPairNative{Nonce: nonce, Attempt: permit.attempt, Runtime: station.runtime,
		SwitchCore: station.boot, AdapterBoot: permit.generation, TokenDigest: permit.digest}
	if err := publishStationPairNative(dir, native); err != nil {
		return stationPairOwnerRecord{}, err
	}
	fmt.Printf("STATION_PAIR_NATIVE_READY %s\n", nonce)

	var setup stationPairOwnerRecord
	if err := awaitStationPairOwnerFile(ctx, dir, "setup.json", &setup, 15*time.Second); err != nil {
		return stationPairOwnerRecord{}, err
	}
	if setup.Nonce != native.Nonce || !voicewire.IsUUID(setup.Attempt) || (!browserAttempt && setup.Attempt != native.Attempt) || setup.Runtime != native.Runtime ||
		setup.SwitchCore != native.SwitchCore || setup.AdapterBoot != native.AdapterBoot || setup.TokenDigest != native.TokenDigest ||
		!voicewire.IsUUID(setup.Tenant) || !voicewire.IsUUID(setup.ObservationID) || !voicewire.IsUUID(setup.Request) || setup.IssuedAt != nil {
		return stationPairOwnerRecord{}, errors.New("station pair setup does not identify the exact native attempt")
	}
	return setup, nil
}

func stationPairExecutorClient() (*http.Client, error) {
	ca, err := os.ReadFile(filepath.Join(stationPairExecutorIdentity, "ca.crt"))
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("station pair executor trust is unavailable")
	}
	identity, err := tls.LoadX509KeyPair(filepath.Join(stationPairExecutorIdentity, "tls.crt"), filepath.Join(stationPairExecutorIdentity, "tls.key"))
	if err != nil || len(identity.Certificate) == 0 {
		return nil, errors.New("station pair executor identity is unavailable")
	}
	leaf, err := x509.ParseCertificate(identity.Certificate[0])
	if err != nil || len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != stationPairExecutorSAN ||
		len(leaf.IPAddresses) != 0 || len(leaf.EmailAddresses) != 0 || len(leaf.URIs) != 0 {
		return nil, errors.New("station pair executor identity has an unexpected certificate scope")
	}
	return voicewire.NewCallbackStationPrivateClient(identity, roots)
}

func postStationPairClaim(ctx context.Context, client *http.Client, setup stationPairOwnerRecord) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	claim := struct {
		Tenant  string `json:"tenant"`
		Attempt string `json:"attempt"`
		Runtime string `json:"runtime"`
		Request string `json:"request"`
	}{Tenant: setup.Tenant, Attempt: setup.Attempt, Runtime: setup.Runtime, Request: setup.Request}
	body, err := json.Marshal(claim)
	if err != nil {
		return time.Time{}, errors.New("could not encode the exact station pair claim")
	}
	const path = "/internal/voice/v1/callback-station/claim"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+voicewire.ServerName+path, bytes.NewReader(body))
	if err != nil {
		return time.Time{}, errors.New("could not construct the private station pair claim")
	}
	request.GetBody = nil
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return time.Time{}, errors.New("station pair executor did not receive a committed first claim response")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return time.Time{}, fmt.Errorf("station pair executor claim returned HTTP %d", response.StatusCode)
	}
	if len(response.Header.Values("Content-Type")) != 1 || response.Header.Get("Content-Type") != "application/json" ||
		response.Header.Get("Content-Encoding") != "" {
		return time.Time{}, errors.New("station pair executor claim has an unexpected response format")
	}
	var ack struct {
		Outcome  string    `json:"outcome"`
		Deadline time.Time `json:"deadline"`
	}
	ackBody, err := io.ReadAll(io.LimitReader(response.Body, 1025))
	if err != nil || len(ackBody) > 1024 || !wirejson.Decode(ackBody, &ack) || ack.Outcome != "stored" ||
		!stationPairExactUTC(ack.Deadline) || !ack.Deadline.After(time.Now()) {
		return time.Time{}, errors.New("station pair executor claim lacks the first executable cutoff")
	}
	return ack.Deadline, nil
}

func stationPairExactUTC(at time.Time) bool {
	return at.UnixMicro() > 0 && at.Year() <= 9999 && at == at.UTC().Truncate(time.Microsecond)
}

func publishStationPairNative(dir int, native stationPairNative) error {
	body, err := json.Marshal(native)
	if err != nil || len(body) > 1024 {
		return errors.New("could not encode the station pair native identity")
	}
	stage, err := os.CreateTemp(stationPairControlDirectory, ".native-")
	if err != nil {
		return errors.New("could not stage the station pair native identity")
	}
	defer os.Remove(stage.Name())
	defer stage.Close()
	if err := stage.Chown(-1, stationRelayFixtureUID); err != nil {
		return err
	}
	if err := stage.Chmod(0640); err != nil {
		return err
	}
	if _, err := stage.Write(body); err != nil {
		return err
	}
	if err := stage.Sync(); err != nil {
		return err
	}
	if err := stage.Close(); err != nil {
		return err
	}
	if err := unix.Renameat2(dir, filepath.Base(stage.Name()), dir, "native.json", unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return syncObservationDirectory(stationPairControlDirectory)
}

func awaitStationPairOwnerFile(parent context.Context, dir int, name string, destination any, limit time.Duration) error {
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err == nil {
			return readStationPairOwnerFile(dir, fd, name, destination)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("station pair owner could not supply %s", name)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
		}
	}
	return fmt.Errorf("station pair owner did not supply %s before the fixture deadline", name)
}

func readStationPairOwnerFile(dir, fd int, name string, destination any) error {
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil || stat.Uid != stationRelayFixtureUID || stat.Gid != stationRelayFixtureUID ||
		stat.Mode&(unix.S_IFMT|0o7777) != unix.S_IFREG|0o640 || stat.Nlink != 1 || stat.Size < 1 || stat.Size > 1536 {
		return fmt.Errorf("station pair owner file %s has an invalid identity or size", name)
	}
	body, err := io.ReadAll(io.LimitReader(file, 1537))
	if err != nil || int64(len(body)) != stat.Size || !wirejson.Decode(body, destination) {
		return fmt.Errorf("station pair owner file %s has an invalid body", name)
	}
	var current unix.Stat_t
	if err := unix.Fstatat(dir, name, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil || current.Dev != stat.Dev || current.Ino != stat.Ino {
		return fmt.Errorf("station pair owner file %s changed while being read", name)
	}
	return nil
}
