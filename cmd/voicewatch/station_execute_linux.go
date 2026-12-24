package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	stationExecutorUID         = 65532
	stationExecutorGID         = 65532
	stationExecutorDirectory   = "/station-executor"
	stationExecutorTLS         = "/station-pair-executor"
	stationExecutorRelayTarget = "/station-relay-control/input"
	stationExecutorFaultEnv    = "V2_CALLBACK_STATION_PREFLIGHT_FAULT"
	stationExecutorRingingEnv  = "V2_CALLBACK_STATION_PHYSICAL_RINGING"
)

type stationExecutorProvision struct {
	Nonce                string    `json:"nonce"`
	Tenant               string    `json:"tenant"`
	Attempt              string    `json:"attempt"`
	Runtime              string    `json:"runtime"`
	Request              string    `json:"request"`
	Binding              string    `json:"binding"`
	Queue                string    `json:"queue"`
	SwitchCore           string    `json:"switchCore"`
	AdapterBoot          string    `json:"adapterBoot"`
	ObservationID        string    `json:"observationId"`
	TokenDigest          string    `json:"tokenDigest"`
	Deadline             time.Time `json:"deadline"`
	BrowserLinked        bool      `json:"browserLinked,omitempty"`
	WindowedRecipient    bool      `json:"windowedRecipient,omitempty"`
	RecipientParkReceipt bool      `json:"recipientParkReceipt,omitempty"`
	PhysicalBridgeMode   string    `json:"physicalBridgeMode,omitempty"`
}

func executeStationOnce(ctx context.Context, out io.Writer) error {
	if os.Geteuid() != stationExecutorUID {
		return errors.New("station executor requires its dedicated Unix identity")
	}
	dir, err := openStationExecutorDirectory(stationExecutorDirectory, 0700)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	var provision stationExecutorProvision
	data, err := readStationExecutorFile(dir, "provision.json", 0400, 1536)
	if err != nil || !wirejson.Decode(data, &provision) || !voicewire.IsUUID(provision.Nonce) {
		return errors.New("station executor provision is invalid")
	}
	canonical, err := json.Marshal(provision)
	if err != nil || !bytes.Equal(data, canonical) {
		return errors.New("station executor provision is noncanonical")
	}
	now := time.Now()
	remaining := provision.Deadline.Sub(now)
	if remaining <= 0 || remaining > 30*time.Second {
		return errors.New("station executor provision has no open original deadline")
	}
	ctx, cancel := context.WithDeadline(ctx, now.Add(remaining))
	defer cancel()
	credentials, err := stationExecutorCredentials(dir)
	if err != nil {
		return err
	}
	scope := stationrelay.ExecutorScope{
		Tenant: provision.Tenant, Attempt: provision.Attempt, Runtime: provision.Runtime, Request: provision.Request,
		Binding: provision.Binding, Queue: provision.Queue, SwitchCore: provision.SwitchCore, AdapterBoot: provision.AdapterBoot,
		ObservationID: provision.ObservationID, TokenDigest: provision.TokenDigest, Deadline: provision.Deadline, BrowserLinked: provision.BrowserLinked,
		WindowedRecipient: provision.WindowedRecipient, RecipientParkReceipt: provision.RecipientParkReceipt,
		PhysicalBridgeMode: provision.PhysicalBridgeMode,
	}
	switch faultMode := os.Getenv(stationExecutorFaultEnv); faultMode {
	case "1", "only":
		if provision.PhysicalBridgeMode != "live" || !provision.BrowserLinked || !provision.WindowedRecipient ||
			!provision.RecipientParkReceipt {
			return errors.New("station fault preflight requires the protected physical Browser scope")
		}
		scope.ReportMissingRecipientProfile = true
		scope.RequireMissingRecipientProfile = faultMode == "only"
	case "":
	default:
		return errors.New("station fault preflight configuration is invalid")
	}
	switch os.Getenv(stationExecutorRingingEnv) {
	case "1":
		if provision.PhysicalBridgeMode != "live" || !provision.BrowserLinked || !provision.WindowedRecipient ||
			!provision.RecipientParkReceipt || scope.RequireMissingRecipientProfile {
			return errors.New("station physical ringing requires the protected physical Browser scope")
		}
		scope.ProvePhysicalNoAnswer = true
	case "":
	default:
		return errors.New("station physical ringing configuration is invalid")
	}
	var handoff stationrelay.HandoffScope
	var handoffClock time.Time
	handoffWall := provision.Deadline
	err = stationrelay.Execute(ctx, scope, credentials, func(ctx context.Context, claim voicewire.CallbackStationClaimV2Response) error {
		relayScope := stationExecutorRelayScope(claim, credentials.SigningKey)
		digest, err := publishStationExecutorRelay(relayScope, credentials.ESLPassword)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "STATION_EXECUTOR_RELAY_SCOPE %s %x\n", provision.Nonce, digest); err != nil {
			return err
		}
		if err := waitStationExecutorReady(ctx, dir, provision.Nonce, digest); err != nil {
			return err
		}
		handoff = stationrelay.HandoffScope{Nonce: provision.Nonce, Attempt: claim.Attempt, Generation: claim.AdapterBoot,
			TokenDigest: claim.TokenDigest, Deadline: *claim.Deadline}
		handoffClock, _ = ctx.Deadline()
		if claim.BrowserReadyUntil != nil {
			handoffWall = *claim.BrowserReadyUntil
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Execute cancels the callback context on return. Preserve its projected
	// monotonic deadline in a sibling context across the handoff.
	handoffCtx, cancelHandoff := context.WithDeadline(ctx, handoffClock)
	defer cancelHandoff()
	if handoffCtx.Err() != nil || !handoffWall.After(time.Now()) {
		return errors.New("station executor original deadline closed before handoff")
	}
	if _, err := fmt.Fprintf(out, "STATION_EXECUTOR_ARMED %s\n", provision.Nonce); err != nil {
		return err
	}
	if err := stationrelay.ServeHandoff(handoffCtx, handoff, credentials.Capability, handoffWall); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "STATION_EXECUTOR_HANDOFF %s\n", provision.Nonce)
	return err
}

func openStationExecutorDirectory(path string, mode uint32) (int, error) {
	dir, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, errors.New("station executor private directory is unavailable")
	}
	var info unix.Stat_t
	if err := unix.Fstat(dir, &info); err != nil || info.Uid != stationExecutorUID || info.Gid != stationExecutorGID || info.Mode&07777 != mode {
		_ = unix.Close(dir)
		return -1, errors.New("station executor private directory has unexpected permissions")
	}
	return dir, nil
}

func readStationExecutorFile(dir int, name string, mode uint32, limit int64) ([]byte, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("station executor private input is unavailable")
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || info.Mode&unix.S_IFMT != unix.S_IFREG ||
		info.Uid != stationExecutorUID || info.Gid != stationExecutorGID || info.Mode&07777 != mode ||
		info.Nlink != 1 || info.Size < 1 || info.Size > limit {
		return nil, errors.New("station executor private input has invalid metadata")
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) != info.Size {
		return nil, errors.New("could not read the exact station executor private input")
	}
	return data, nil
}

func stationExecutorCredentials(dir int) (stationrelay.ExecutorCredentials, error) {
	var result stationrelay.ExecutorCredentials
	password, errorPassword := readStationExecutorFile(dir, "esl-password", 0400, 64)
	capability, errorCapability := readStationExecutorFile(dir, "capability", 0400, 64)
	signing, errorSigning := readStationExecutorFile(dir, "signing-key", 0400, 64)
	if errorPassword != nil || errorCapability != nil || errorSigning != nil || !observerPassword.Match(password) ||
		!observerPassword.Match(capability) || !observerPassword.Match(signing) {
		return result, errors.New("station executor native credentials are unavailable")
	}
	if size, err := hex.Decode(result.SigningKey[:], signing); err != nil || size != len(result.SigningKey) {
		return result, errors.New("station executor signing key is invalid")
	}
	result.ESLPassword, result.Capability = string(password), string(capability)
	tlsDir, err := openStationExecutorDirectory(stationExecutorTLS, 02750)
	if err != nil {
		return result, err
	}
	defer unix.Close(tlsDir)
	var filesystem unix.Statfs_t
	if err := unix.Fstatfs(tlsDir, &filesystem); err != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
		return result, errors.New("station executor TLS files require a read-only mount")
	}
	ca, errorCA := readStationExecutorFile(tlsDir, "ca.crt", 0440, 16<<10)
	cert, errorCert := readStationExecutorFile(tlsDir, "tls.crt", 0440, 16<<10)
	key, errorKey := readStationExecutorFile(tlsDir, "tls.key", 0440, 16<<10)
	if errorCA != nil || errorCert != nil || errorKey != nil {
		return result, errors.New("station executor TLS credentials are unavailable")
	}
	result.Identity, err = tls.X509KeyPair(cert, key)
	result.Roots = x509.NewCertPool()
	if err != nil || !result.Roots.AppendCertsFromPEM(ca) {
		return result, errors.New("station executor TLS credentials are invalid")
	}
	return result, nil
}

func stationExecutorRelayScope(claim voicewire.CallbackStationClaimV2Response, key [32]byte) stationrelay.Scope {
	status := strings.Join([]string{"station-v2", "status", claim.SwitchCore, claim.Runtime, claim.AdapterBoot,
		claim.Attempt, claim.TokenDigest, "0", "-"}, " ")
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte(status))
	return stationrelay.Scope{Tenant: claim.Tenant, Attempt: claim.Attempt, Runtime: claim.Runtime, Core: claim.SwitchCore,
		Generation: claim.AdapterBoot, Digest: claim.TokenDigest, StatusMAC: hex.EncodeToString(mac.Sum(nil)),
		IssuedAt: *claim.IssuedAt, Deadline: *claim.Deadline}
}

func publishStationExecutorRelay(scope stationrelay.Scope, password string) ([32]byte, error) {
	var digest [32]byte
	body, err := json.Marshal(scope)
	if err != nil || !scope.Valid() || len(body) > 1536 || !observerPassword.MatchString(password) {
		return digest, errors.New("station executor could not form the exact relay scope")
	}
	dir, err := openStationExecutorDirectory(stationExecutorRelayTarget, 0700)
	if err != nil {
		return digest, err
	}
	defer unix.Close(dir)
	if err := stageStationExecutorFile(dir, "scope.json", body); err != nil {
		return digest, err
	}
	if err := stageStationExecutorFile(dir, "esl-password", []byte(password)); err != nil {
		return digest, err
	}
	if err := unix.Fsync(dir); err != nil {
		return digest, errors.New("could not commit station relay inputs")
	}
	return sha256.Sum256(body), nil
}

func stageStationExecutorFile(dir int, name string, body []byte) error {
	stage := "." + name + ".next"
	fd, err := unix.Openat(dir, stage, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0400)
	if err != nil {
		return errors.New("could not stage station relay input")
	}
	defer unix.Unlinkat(dir, stage, 0)
	file := os.NewFile(uintptr(fd), stage)
	defer file.Close()
	if n, err := file.Write(body); err != nil || n != len(body) {
		return errors.New("could not write exact station relay input")
	}
	if file.Chmod(0400) != nil || file.Sync() != nil || file.Close() != nil ||
		unix.Renameat2(dir, stage, dir, name, unix.RENAME_NOREPLACE) != nil {
		return errors.New("could not publish station relay input exclusively")
	}
	return nil
}

func waitStationExecutorReady(ctx context.Context, dir int, nonce string, digest [32]byte) error {
	const ready, consumed = "ready", "ready.consumed"
	expected := fmt.Sprintf("%s %x\n", nonce, digest)
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		err := unix.Renameat2(dir, ready, dir, consumed, unix.RENAME_NOREPLACE)
		if err == nil {
			body, err := readStationExecutorFile(dir, consumed, 0600, int64(len(expected)))
			if err != nil || string(body) != expected || ctx.Err() != nil {
				return errors.New("station executor relay readiness did not match its one-use challenge")
			}
			return nil
		}
		if !errors.Is(err, unix.ENOENT) {
			return errors.New("station executor could not adopt relay readiness exclusively")
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return errors.New("station executor relay readiness exceeded the original window")
}
