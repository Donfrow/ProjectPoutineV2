package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalBridgeGrantAuditRoot = "/station-physical-bridge-grant-audit"
	physicalBridgeGrantAuditFile = "grant.json"
	physicalBridgeGrantAuditSize = 1536
)

func openPhysicalBridgeGrantAudit(readOnly bool) (int, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	root, err := unix.Open(physicalBridgeGrantAuditRoot, flags, 0)
	if err != nil {
		return -1, err
	}
	defer unix.Close(root)
	dir, err := unix.Openat(root, "input", flags, 0)
	if err != nil {
		return -1, errors.New("physical bridge grant audit input directory is unavailable")
	}
	var info unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(dir, &info) != nil || info.Uid != stationWitnessInputOwner || info.Gid != stationWitnessInputGroup ||
		info.Mode&07777 != 02770 || unix.Fstatfs(dir, &fs) != nil || (fs.Flags&unix.ST_RDONLY != 0) != readOnly {
		unix.Close(dir)
		return -1, errors.New("physical bridge grant audit has invalid ownership, mode or mount access")
	}
	return dir, nil
}

// Both readers derive their audit or socket binding from the same committed grant.
func publishPhysicalBridgeGrantAudit(dir int, grant voicewire.CallbackPhysicalBridgeGrantResponse) error {
	const staged = ".grant.next"
	body, err := json.Marshal(grant)
	if err != nil || len(body) > physicalBridgeGrantAuditSize {
		return errors.New("physical bridge grant exceeds the audit record bound")
	}
	if err := saveRecipientAdmissionEvidenceFile(dir, staged, 0440, body); err != nil {
		return err
	}
	defer unix.Unlinkat(dir, staged, 0)
	if unix.Renameat2(dir, staged, dir, physicalBridgeGrantAuditFile, unix.RENAME_NOREPLACE) != nil || unix.Fsync(dir) != nil {
		return errors.New("physical bridge grant audit publication was unconfirmed")
	}
	return nil
}

func readPhysicalBridgeGrantAudit(dir int) (voicewire.CallbackPhysicalBridgeGrantResponse, error) {
	var grant voicewire.CallbackPhysicalBridgeGrantResponse
	const flags = unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	fd, err := unix.Openat(dir, physicalBridgeGrantAuditFile, flags, 0)
	if err != nil {
		return grant, err
	}
	file := os.NewFile(uintptr(fd), physicalBridgeGrantAuditFile)
	defer file.Close()
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil || info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0440 ||
		info.Uid != stationrelay.PhysicalBridgeBrokerUID || info.Gid != stationWitnessInputGroup ||
		info.Nlink != 1 || info.Size < 1 || info.Size > physicalBridgeGrantAuditSize {
		return grant, errors.New("physical bridge grant audit is outside the trusted broker boundary")
	}
	body, err := io.ReadAll(io.LimitReader(file, physicalBridgeGrantAuditSize+1))
	if err != nil || int64(len(body)) != info.Size || !wirejson.Decode(body, &grant) {
		return grant, errors.New("physical bridge grant audit is incomplete")
	}
	canonical, err := json.Marshal(grant)
	request := voicewire.CallbackPhysicalBridgeGrantRequest{Tenant: grant.Tenant, Attempt: grant.Attempt, Runtime: grant.Runtime,
		Request: grant.Request, ProofDigest: grant.ProofDigest, AnchorDigest: grant.AnchorDigest,
		V4GrantDigest: grant.V4GrantDigest, EnvelopeDigest: grant.EnvelopeDigest}
	if err != nil || !bytes.Equal(body, canonical) || !grant.Matches(request) {
		return grant, errors.New("physical bridge grant audit is noncanonical or invalid")
	}
	return grant, nil
}

func physicalBridgeNativeBinding(grant voicewire.CallbackPhysicalBridgeGrantResponse) stationrelay.PhysicalPickupNativeBinding {
	return stationrelay.PhysicalPickupNativeBinding{Attempt: grant.Attempt, GrantID: grant.GrantID,
		ProofDigest: grant.ProofDigest, OriginalDeadline: *grant.OriginalDeadline}
}
