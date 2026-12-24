//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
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
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var err error
	target := seventhTarget
	args := os.Args[1:]
	if len(args) == 2 && args[1] == "eligible09" {
		target, args = eligible09, args[:1]
	}
	if len(args) == 2 && args[1] == "parked08" {
		target, args = parked08, args[:1]
	}
	if len(args) == 2 && args[1] == "prepark07" {
		target, args = prePark07, args[:1]
	}
	if len(args) == 1 && (args[0] == "native-no-answer-06" || args[0] == "native-no-answer-06-check" ||
		args[0] == "native-no-answer-07" || args[0] == "native-no-answer-07-check" ||
		args[0] == "native-no-answer-08" || args[0] == "native-no-answer-08-check" ||
		args[0] == "native-no-answer-09" || args[0] == "native-no-answer-09-check" ||
		args[0] == "native-no-answer-10" || args[0] == "native-no-answer-10-check" ||
		args[0] == "native-no-answer-11" || args[0] == "native-no-answer-11-check") {
		trial := strings.TrimSuffix(strings.TrimPrefix(args[0], "native-no-answer-"), "-check")
		if err := retireNoAnswer(ctx, os.Stdin, os.Stdout, trial, strings.HasSuffix(args[0], "-check")); err != nil {
			fmt.Fprintln(os.Stderr, "Exact native retirement did not verify.")
			os.Exit(1)
		}
		return
	}
	if len(args) == 2 && args[1] == "ninth" {
		target, args = ninthTarget, args[:1]
	}
	if len(args) == 2 && args[1] == "twelfth" {
		target, args = twelfthTarget, args[:1]
	}
	if len(args) == 2 && args[1] == "fourteenth" {
		target, args = fourteenthTarget, args[:1]
	}
	if len(args) == 2 && args[1] == "fifteenth" {
		target, args = fifteenthTarget, args[:1]
	}
	if len(args) == 2 && args[1] == "seventeenth" {
		target, args = seventeenthTarget, args[:1]
	}
	if len(args) == 2 && args[1] == "eighteenth" {
		target, args = eighteenthTarget, args[:1]
	}
	switch {
	case len(args) == 1 && args[0] == "admission-check" && target.admitted:
		err = verifyOriginalAdmission(ctx, target)
		if err == nil {
			fmt.Println(admissionChecked)
		}
	case len(args) == 1 && args[0] == "native":
		err = retireNative(ctx, target, false)
		if err == nil {
			fmt.Println(target.nativeReceipt())
		}
	case len(args) == 1 && args[0] == "native-check" && target.terminalLeg != "":
		err = retireNative(ctx, target, true)
		if err == nil {
			fmt.Println(target.nativeCheckReceipt())
		}
	case len(args) == 1 && (args[0] == "check" || args[0] == "settle"):
		err = recoverInstalled(ctx, target, args[0] == "check")
	default:
		err = errors.New("unexpected operation")
	}
	if err != nil {
		// Neither database diagnostics nor private ESL wire are safe to print.
		fmt.Fprintln(os.Stderr, "The exact expired Station claim recovery failed its gate.")
		os.Exit(1)
	}
}

func privateFile(dir, name string, mode uint32, size int) ([]byte, error) {
	return privateFileWithDirectoryMode(dir, name, 0700, mode, size)
}

func privateFileWithDirectoryMode(dir, name string, dirMode, mode uint32, size int) ([]byte, error) {
	return privateFileBounded(dir, name, dirMode, mode, size, size)
}

func privateFileBounded(dir, name string, dirMode, mode uint32, minSize, maxSize int) ([]byte, error) {
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Uid != 65532 || stat.Gid != 65532 || stat.Mode&07777 != dirMode {
		return nil, errors.New("invalid exact native directory")
	}
	file, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(file), "protected Station input")
	defer f.Close()
	if unix.Fstat(file, &stat) != nil || stat.Uid != 65532 || stat.Gid != 65532 || stat.Nlink != 1 ||
		stat.Mode != unix.S_IFREG|mode || stat.Size < int64(minSize) || stat.Size > int64(maxSize) {
		return nil, errors.New("invalid exact native file")
	}
	body, err := io.ReadAll(io.LimitReader(f, int64(maxSize)+1))
	if err != nil || int64(len(body)) != stat.Size {
		return nil, errors.New("invalid exact native input size")
	}
	return body, nil
}

func pinnedHash(body []byte, expected string) bool {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]) == expected
}

func retireNative(ctx context.Context, target recoveryTarget, checkOnly bool) error {
	if os.Geteuid() != 65532 || os.Getegid() != 65532 {
		return errors.New("invalid native worker identity")
	}
	relay, err := privateFile("/station-relay-control/input", "scope.json", 0400, target.relaySize)
	if err != nil || !pinnedHash(relay, target.relayHash) {
		return errors.New("invalid exact native relay scope")
	}
	ready, err := privateFile("/station-executor", "ready.consumed", 0600, 102)
	if err != nil || !pinnedHash(ready, target.readyHash) {
		return errors.New("invalid exact native readiness proof")
	}
	var scope stationrelay.Scope
	pins := target.pins
	if json.Unmarshal(relay, &scope) != nil || scope.Tenant != pins["tenant"] || scope.Attempt != pins["attempt"] ||
		scope.Runtime != pins["runtime"] || scope.Core != pins["core"] || scope.Generation != pins["boot"] || scope.Digest != pins["tokenDigest"] ||
		scope.IssuedAt.Format(time.RFC3339Nano) != target.planIssued || scope.Deadline.Format(time.RFC3339Nano) != target.planDeadline {
		return errors.New("invalid exact native claim")
	}
	canonical, err := json.Marshal(scope)
	if err != nil || !bytes.Equal(canonical, relay) {
		return errors.New("noncanonical native input")
	}
	password, err := privateFile("/station-executor", "esl-password", 0400, 64)
	if err != nil {
		return err
	}
	defer clear(password)
	if checkOnly && target.terminalLeg != "" {
		if target.pins["attempt"] == parked08.pins["attempt"] || target.pins["attempt"] == eligible09.pins["attempt"] {
			return stationrelay.CheckExpiredPreparedCustodyTerminal(ctx, scope, string(password), target.terminalLeg,
				target.pins["recipient"], time.UnixMicro(target.terminalMicro).UTC())
		}
		if target.preparedCustody {
			return stationrelay.CheckExpiredPreparedCustodyTerminal(ctx, scope, string(password), target.terminalLeg,
				target.recipientLeg, time.UnixMicro(target.terminalMicro).UTC())
		}
		if target.bridgedFixture {
			return stationrelay.CheckExpiredBridgedFixtureTerminal(ctx, scope, string(password), target.terminalLeg,
				target.recipientLeg, time.UnixMicro(target.terminalMicro).UTC())
		}
		if target.admitted {
			return stationrelay.CheckExpiredAdmittedTerminal(ctx, scope, string(password), target.terminalLeg,
				target.recipientLeg, time.UnixMicro(target.terminalMicro).UTC())
		}
		if target.recipientLeg != "" {
			return stationrelay.CheckExpiredTransferredTerminal(ctx, scope, string(password), target.terminalLeg,
				target.recipientLeg, time.UnixMicro(target.terminalMicro).UTC())
		}
		return stationrelay.CheckExpiredTerminal(ctx, scope, strings.Clone(string(password)), target.terminalLeg, time.UnixMicro(target.terminalMicro).UTC())
	}
	encodedKey, err := privateFile("/station-executor", "signing-key", 0400, 64)
	if err != nil {
		return err
	}
	defer clear(encodedKey)
	var key [32]byte
	defer clear(key[:])
	if n, err := hex.Decode(key[:], encodedKey); err != nil || n != len(key) ||
		hex.EncodeToString(key[:]) != string(encodedKey) {
		return errors.New("invalid private Station key")
	}
	if target.terminalLeg != "" {
		if target.pins["attempt"] == parked08.pins["attempt"] || target.pins["attempt"] == eligible09.pins["attempt"] {
			return stationrelay.RetireExpiredPreparedCustodyTerminal(ctx, scope, string(password), key, target.terminalLeg,
				target.pins["recipient"], time.UnixMicro(target.terminalMicro).UTC())
		}
		if target.preparedCustody {
			return stationrelay.RetireExpiredPreparedCustodyTerminal(ctx, scope, string(password), key, target.terminalLeg,
				target.recipientLeg, time.UnixMicro(target.terminalMicro).UTC())
		}
		if target.bridgedFixture {
			return stationrelay.RetireExpiredBridgedFixtureTerminal(ctx, scope, string(password), key, target.terminalLeg,
				target.recipientLeg, time.UnixMicro(target.terminalMicro).UTC())
		}
		if target.admitted {
			return stationrelay.RetireExpiredAdmittedTerminal(ctx, scope, string(password), key, target.terminalLeg,
				target.recipientLeg, time.UnixMicro(target.terminalMicro).UTC())
		}
		if target.recipientLeg != "" {
			return stationrelay.RetireExpiredTransferredTerminal(ctx, scope, string(password), key, target.terminalLeg,
				target.recipientLeg, time.UnixMicro(target.terminalMicro).UTC())
		}
		return stationrelay.RetireExpiredTerminal(ctx, scope, strings.Clone(string(password)), key,
			target.terminalLeg, time.UnixMicro(target.terminalMicro).UTC())
	}
	return stationrelay.RetireExpiredUncommitted(ctx, scope, strings.Clone(string(password)), key)
}
