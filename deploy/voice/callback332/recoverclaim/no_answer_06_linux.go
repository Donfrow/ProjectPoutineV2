package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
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
	"projectpoutinev2/internal/wirejson"
)

const noAnswer06ExecutorDir = "/station-executor"

type noAnswer06Proof struct {
	Station        voicewire.CallbackNoAnswerStation      `json:"station"`
	Recipient      voicewire.CallbackNoAnswerRecipient    `json:"recipient"`
	AdmissionScope stationrelay.RecipientAdmissionScope   `json:"admissionScope"`
	Admission      stationrelay.RecipientAdmissionReceipt `json:"admission"`
}

func readCanonicalNoAnswer06(data []byte, dst any, newline bool) bool {
	// The terminal DTOs flatten embedded CallbackNoAnswerScope fields. Scan
	// recursively for duplicates, then require the typed canonical bytes to
	// match exactly, including every flattened key, its case and ordering.
	var frame json.RawMessage
	if !wirejson.Decode(data, &frame) || json.Unmarshal(frame, dst) != nil {
		return false
	}
	canonical, err := json.Marshal(dst)
	if newline {
		canonical = append(canonical, '\n')
	}
	return err == nil && bytes.Equal(canonical, data)
}

func matchesRetirementTrial(trial, tenant, runtime string) bool {
	switch trial {
	case "06":
		return tenant == "a98956e3-ae77-4dae-b490-ace2946ead01" && runtime == "d62fd12f-eaba-4136-bcfb-a235d316ca7a"
	case "07":
		return tenant == "c7f6483a-b1a1-42fe-8e0e-823160274055" && runtime == "96fc19eb-f513-4bf6-af0b-70aa1b6ee287"
	case "08":
		return tenant == "f4a62238-19d4-418c-9228-cf6876564821" && runtime == "0975fa9e-4ad2-4131-b470-39b14d312fb9"
	case "09":
		return tenant == "c0992620-b20f-491d-9cc2-783e89778a4e" && runtime == "8f309fc0-c0c8-4d42-821d-10e6a987d5da"
	case "10":
		return tenant == "50026b51-5001-4a3b-a9db-000a928e09f6" && runtime == "f1974792-7431-457b-b944-8ae40d493f79"
	case "11":
		return tenant == "a5de83dc-eb7d-436d-afa0-ffff366c56c3" && runtime == "a16590e0-d0a2-412b-bdd0-5fddfa3dda13"
	}
	return false
}

func retireNoAnswer(ctx context.Context, input io.Reader, output io.Writer, trial string, checkOnly bool) error {
	if os.Geteuid() != 65532 || os.Getegid() != 65532 {
		return errors.New("unexpected native retirement identity")
	}
	var evidence noAnswer06Proof
	const maxEvidence = 4096
	body, err := io.ReadAll(io.LimitReader(input, maxEvidence+1))
	if err != nil || len(body) > maxEvidence || !readCanonicalNoAnswer06(body, &evidence, true) {
		return errors.New("invalid exact retirement receipt frame")
	}
	original, err := privateFileBounded("/station-relay-control/input", "scope.json", 0700, 0400, 1, 1536)
	if trial == "10" && (!pinnedHash(original, "42727fcebd53ecbc9b60decd16a5adbe7eb2ae8b6160f66a3bb42bfd303ebcbf") ||
		!pinnedHash(body, "c6b47aa09a5bfa355af8f5ae5cd4a825985e6cad4b46367a7abee533bb218e40")) {
		return errors.New("unexpected recovered 10 native scope or original pair")
	}
	var scope stationrelay.Scope
	if err != nil || !readCanonicalNoAnswer06(original, &scope, false) ||
		!matchesRetirementTrial(trial, scope.Tenant, scope.Runtime) ||
		!scope.Valid() || time.Now().Before(scope.Deadline) || !evidence.matchesOriginalScope(scope) {
		return errors.New("invalid exact expired 06 relay scope")
	}
	if !trustedNoAnswer06AdmissionKey(evidence.AdmissionScope.ReceiptPublicKey) {
		return errors.New("invalid original native admission verifier")
	}
	password, err := privateFile(noAnswer06ExecutorDir, "esl-password", 0400, 64)
	defer clear(password)
	signing, signingErr := privateFile(noAnswer06ExecutorDir, "signing-key", 0400, 64)
	defer clear(signing)
	var key [32]byte
	defer clear(key[:])
	n, decodeErr := hex.Decode(key[:], signing)
	if err != nil || signingErr != nil || decodeErr != nil || n != len(key) || hex.EncodeToString(key[:]) != string(signing) {
		return errors.New("invalid exact native 06 keys")
	}
	verify := func(check bool) error {
		return stationrelay.RetireExpiredPhysicalNoAnswer(ctx, scope, string(password), key, evidence.Station, evidence.Recipient,
			evidence.AdmissionScope, evidence.Admission, check)
	}
	result := "STATION_NO_ANSWER_" + trial + "_RETIRE_READY"
	digest := sha256.Sum256(body)
	if checkOnly {
		if err := verify(true); err != nil {
			return err
		}
	} else {
		seal := sha256.New()
		_, _ = seal.Write(original)
		_, _ = seal.Write(digest[:])
		var bound [sha256.Size]byte
		copy(bound[:], seal.Sum(nil))
		if err := sealNativeNoAnswer06(noAnswer06ExecutorDir, scope.Attempt, bound, verify); err != nil {
			return err
		}
		result = "STATION_NO_ANSWER_" + trial + "_RETIRED"
	}
	_, err = fmt.Fprintf(output, "%s %s %x\n", result, scope.Attempt, digest)
	return err
}

func (evidence noAnswer06Proof) matchesOriginalScope(scope stationrelay.Scope) bool {
	identity := voicewire.CallbackNoAnswerScope{Tenant: scope.Tenant, Runtime: scope.Runtime,
		Attempt: scope.Attempt, SwitchCore: scope.Core, AdapterBoot: scope.Generation}
	return evidence.Station.CallbackNoAnswerScope == identity && evidence.Recipient.CallbackNoAnswerScope == identity &&
		evidence.AdmissionScope.Runtime == scope.Runtime && evidence.AdmissionScope.SwitchCore == scope.Core &&
		evidence.AdmissionScope.Attempt == scope.Attempt && evidence.AdmissionScope.AdapterBoot == scope.Generation
}

func trustedNoAnswer06AdmissionKey(public string) bool {
	dir, err := unix.Open("/voice-runtime", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	defer unix.Close(dir)
	fd, err := unix.Openat(dir, "station-recipient-receipt-signing-seed", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return false
	}
	file := os.NewFile(uintptr(fd), "native admission receipt seed")
	defer file.Close()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Uid != 65532 || stat.Mode != unix.S_IFREG|0400 || stat.Nlink != 1 || stat.Size != 64 {
		return false
	}
	encoded, err := io.ReadAll(io.LimitReader(file, 65))
	defer clear(encoded)
	var seed [ed25519.SeedSize]byte
	defer clear(seed[:])
	n, decodeErr := hex.Decode(seed[:], encoded)
	if err != nil || decodeErr != nil || n != len(seed) {
		return false
	}
	private := ed25519.NewKeyFromSeed(seed[:])
	defer clear(private)
	return public == hex.EncodeToString(private.Public().(ed25519.PublicKey))
}

func sealNativeNoAnswer06(directory, attempt string, hash [32]byte, verify func(bool) error) error {
	if !voicewire.IsUUID(attempt) {
		return errors.New("invalid original 06 retirement receipt identity")
	}
	dir, err := unix.Open(directory, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	var stat unix.Stat_t
	if unix.Fstat(dir, &stat) != nil || stat.Uid != 65532 || stat.Gid != 65532 || stat.Mode&07777 != 0700 ||
		unix.Flock(dir, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return errors.New("original 06 worker already has a retirement owner")
	}
	defer unix.Flock(dir, unix.LOCK_UN)
	prefix := "no-answer-retirement-" + attempt
	started := []byte(fmt.Sprintf("started sha256:%x\n", hash))
	confirmed := []byte(fmt.Sprintf("confirmed sha256:%x\n", hash))
	for _, receipt := range []struct {
		name string
		body []byte
	}{{prefix + ".started", started}, {prefix + ".confirmed", confirmed}} {
		exists := unix.Fstatat(dir, receipt.name, &stat, unix.AT_SYMLINK_NOFOLLOW)
		if exists == nil {
			data, err := privateFile(directory, receipt.name, 0400, len(receipt.body))
			if err != nil || !bytes.Equal(data, receipt.body) || unix.Fsync(dir) != nil {
				return errors.New("original 06 native retirement receipt differs")
			}
			if receipt.name == prefix+".confirmed" {
				return verify(true)
			}
			continue
		}
		if !errors.Is(exists, unix.ENOENT) {
			return exists
		}
		if receipt.name == prefix+".confirmed" {
			if err := verify(false); err != nil {
				return err
			}
		} else {
			if unix.Fstatat(dir, prefix+".confirmed", &stat, unix.AT_SYMLINK_NOFOLLOW) != unix.ENOENT {
				return errors.New("original 06 native retirement has a confirmation without a starting receipt")
			}
			if err := verify(true); err != nil {
				return err
			}
		}
		if err := persistNoAnswer06Receipt(dir, receipt.name, receipt.body); err != nil {
			return err
		}
	}
	return nil
}

func persistNoAnswer06Receipt(dir int, name string, data []byte) error {
	temporary := ".no-answer-retirement-" + rand.Text()
	fd, err := unix.Openat(dir, temporary, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0400)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(dir, temporary, 0)
	file := os.NewFile(uintptr(fd), temporary)
	written, writeErr := file.Write(data)
	modeErr, syncErr, closeErr := file.Chmod(0400), file.Sync(), file.Close()
	if written != len(data) || errors.Join(writeErr, modeErr, syncErr, closeErr) != nil ||
		unix.Renameat2(dir, temporary, dir, name, unix.RENAME_NOREPLACE) != nil || unix.Fsync(dir) != nil {
		return errors.New("original 06 native retirement receipt could not be persisted")
	}
	return nil
}
