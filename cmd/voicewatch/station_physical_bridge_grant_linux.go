package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

const (
	physicalBridgePlanRoot = "/station-physical-bridge-plan"
	physicalBridgeTLSDir   = "/station-physical-bridge-tls/input"
	physicalBridgeAuthDir  = "/station-physical-bridge-native/input"
	physicalBridgeSpool    = "/station-physical-bridge-spool"
	physicalBridgeStarted  = ".started.json"
	physicalBridgeSpent    = ".native-spent"
)

func loadPhysicalBridgeScope() (stationrelay.PhysicalBridgeScope, error) {
	var scope stationrelay.PhysicalBridgeScope
	dir, err := openStationWitnessDirectory(physicalBridgePlanRoot + "/input")
	if err != nil {
		return scope, err
	}
	defer unix.Close(dir)
	if !readStationCanonicalScope(dir, &scope) || !scope.Valid() {
		return scope, errors.New("physical bridge broker provision is invalid")
	}
	return scope, nil
}

func optionalPhysicalBridgeReporterScope(proof voicewire.CallbackPhysicalParkProofScope) (*stationrelay.PhysicalBridgeScope, error) {
	info, err := os.Lstat(physicalBridgePlanRoot)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, errors.New("physical bridge reporter plan is unavailable")
	}
	scope, err := loadPhysicalBridgeScope()
	if err != nil || scope.Proof != proof {
		return nil, errors.New("physical bridge reporter scope does not match the Park proof plan")
	}
	if err := stationrelay.PreparePhysicalBridgeProofHandoff(); err != nil {
		return nil, err
	}
	return &scope, nil
}

func executeStationPhysicalBridgeGrant(ctx context.Context, out io.Writer) error {
	return runStationPhysicalBridgeGrant(ctx, out, stationrelay.ExecutePhysicalBridge)
}

type physicalBridgeExecutor func(context.Context, stationrelay.PhysicalBridgeScope, stationrelay.PhysicalBridgeProof,
	voicewire.CallbackPhysicalBridgeGrantResponse, stationrelay.PhysicalBridgeCredentials, func() error) error

func runStationPhysicalBridgeGrant(ctx context.Context, out io.Writer, execute physicalBridgeExecutor) error {
	if os.Geteuid() != stationrelay.PhysicalBridgeBrokerUID {
		return errors.New("physical bridge grant requires its dedicated broker identity")
	}
	scope, err := loadPhysicalBridgeScope()
	if err != nil {
		return err
	}
	remaining := time.Until(scope.Proof.OriginalDeadline)
	if remaining <= 0 || remaining > time.Minute {
		return errors.New("physical bridge original window is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	tlsDir, err := openStationWitnessDirectory(physicalBridgeTLSDir)
	if err != nil {
		return err
	}
	defer unix.Close(tlsDir)
	identity, roots, err := stationWitnessTLS(tlsDir, voicewire.CallbackPhysicalBridgeGrantName)
	if err != nil {
		return err
	}
	client, err := voicewire.ConfiguredCallbackWorkerClient(identity, roots, voicewire.CallbackPhysicalBridgeGrantName)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	auth, err := openStationWitnessDirectory(physicalBridgeAuthDir)
	if err != nil {
		return err
	}
	defer unix.Close(auth)
	var creds stationrelay.PhysicalBridgeCredentials
	for _, name := range []string{"bridge-key", "esl-password"} {
		value, err := readStationWitnessInput(auth, name, 64)
		if err != nil || len(value) != 64 {
			return errors.New("physical bridge native credentials are unavailable")
		}
		decoded, err := hex.DecodeString(string(value))
		if err != nil || hex.EncodeToString(decoded) != string(value) {
			return errors.New("physical bridge native credentials are invalid")
		}
		if name == "bridge-key" {
			copy(creds.SigningKey[:], decoded)
		} else {
			creds.ESLPassword = string(value)
		}
	}
	spool, lock, err := openPhysicalBridgeSpool()
	if err != nil {
		return err
	}
	defer spool.Close()
	defer lock.Close()
	audit, err := openPhysicalBridgeGrantAudit(false)
	if err != nil && (os.Getenv(physicalPickupNativeRelayEnv) == "1" || !errors.Is(err, unix.ENOENT)) {
		return err
	}
	if audit >= 0 {
		defer unix.Close(audit)
		if !terminalCustodyNameAbsent(audit, physicalBridgeGrantAuditFile) {
			return errors.New("physical bridge grant audit already exists")
		}
	}
	fmt.Fprintf(out, "STATION_PHYSICAL_BRIDGE_GRANT_WAITING %s\n", scope.Proof.Attempt)
	proof, err := stationrelay.ReadPhysicalBridgeProof(ctx, scope)
	if err != nil {
		return err
	}
	request, valid := voicewire.NewCallbackPhysicalBridgeGrantRequest(scope.Request, proof.Envelope)
	if !valid {
		return errors.New("physical bridge proof grant request is invalid")
	}
	ctx, cancelProof := context.WithDeadline(ctx, proof.Envelope.Proof.ObservedAt.Add(time.Second))
	defer cancelProof()
	body, err := json.Marshal(request)
	if err != nil || ctx.Err() != nil || saveRecipientAdmissionEvidenceFile(int(spool.Fd()), physicalBridgeStarted, 0400, body) != nil ||
		spool.Sync() != nil || ctx.Err() != nil || !scope.Proof.OriginalDeadline.After(time.Now()) {
		return errors.New("physical bridge grant request could not be spent durably")
	}
	fmt.Fprintf(out, "STATION_PHYSICAL_BRIDGE_GRANT_REQUEST_DURABLE %s %s\n", scope.Proof.Attempt, request.EnvelopeDigest)
	grant, err := voicewire.RequestCallbackPhysicalBridgeGrant(ctx, client, request)
	if err != nil {
		return err
	}
	if grant.Outcome != "stored" {
		return errors.New("physical bridge broker has no fresh acknowledged grant")
	}
	if err := execute(ctx, scope, proof, grant, creds, func() error {
		if err := saveRecipientAdmissionEvidenceFile(int(spool.Fd()), physicalBridgeSpent, 0400, []byte(request.EnvelopeDigest)); err != nil {
			return err
		}
		if err := spool.Sync(); err != nil {
			return err
		}
		if audit >= 0 {
			if err := publishPhysicalBridgeGrantAudit(audit, grant); err != nil {
				return err
			}
			fmt.Fprintf(out, "STATION_PHYSICAL_BRIDGE_GRANT_AUDIT_PUBLISHED %s %s\n", scope.Proof.Attempt, grant.GrantID)
		}
		return nil
	}); err != nil {
		return err
	}
	fmt.Fprintf(out, "STATION_PHYSICAL_BRIDGE_QUEUED %s %s\n", scope.Proof.Attempt, grant.GrantID)
	return nil
}

func openPhysicalBridgeSpool() (*os.File, *os.File, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	root, err := unix.Open(physicalBridgeSpool, flags, 0)
	if err != nil {
		return nil, nil, err
	}
	defer unix.Close(root)
	var info unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(root, &info) != nil || info.Uid != 0 || info.Gid != stationWitnessInputGroup || info.Mode&unix.S_ISGID == 0 ||
		unix.Fstatfs(root, &fs) != nil || fs.Flags&unix.ST_RDONLY != 0 {
		return nil, nil, errors.New("physical bridge broker spool volume is unavailable")
	}
	err = unix.Mkdirat(root, "store", 0700)
	if err != nil && !errors.Is(err, unix.EEXIST) {
		return nil, nil, err
	}
	created := err == nil
	dir, err := unix.Openat(root, "store", flags, 0)
	if err != nil {
		return nil, nil, err
	}
	spool := os.NewFile(uintptr(dir), "physical bridge broker spool")
	opened := false
	defer func() {
		if !opened {
			spool.Close()
		}
	}()
	if (created && (unix.Fchmod(dir, 0700) != nil || unix.Fsync(root) != nil)) ||
		unix.Fstat(dir, &info) != nil || info.Uid != stationrelay.PhysicalBridgeBrokerUID ||
		info.Gid != stationWitnessInputGroup || info.Mode&07777 != 0700 {
		return nil, nil, errors.New("physical bridge broker spool directory is invalid")
	}
	fd, err := unix.Openat(dir, ".writer.lock", unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, nil, err
	}
	lock := os.NewFile(uintptr(fd), "physical bridge broker lock")
	if unix.Fstat(fd, &info) != nil || info.Uid != stationrelay.PhysicalBridgeBrokerUID || info.Gid != stationWitnessInputGroup ||
		info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0600 || info.Nlink != 1 || info.Size != 0 ||
		unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil ||
		!terminalCustodyNameAbsent(dir, physicalBridgeStarted) || !terminalCustodyNameAbsent(dir, physicalBridgeSpent) {
		lock.Close()
		return nil, nil, errors.New("physical bridge broker spool is locked or already spent")
	}
	opened = true
	return spool, lock, nil
}
