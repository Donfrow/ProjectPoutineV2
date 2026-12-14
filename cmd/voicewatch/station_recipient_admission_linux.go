package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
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
	"projectpoutinev2/internal/wirejson"
)

const (
	recipientAdmissionPlanDir     = "/station-recipient-admission-plan/input"
	recipientAdmissionAuthDir     = "/station-recipient-admission-auth/input"
	recipientAdmissionEvidence    = "/station-recipient-admission-evidence"
	recipientAdmissionReceiptName = "receipt.json"
	recipientAdmissionSpentName   = ".spent"
	recipientAdmissionBrokerUID   = 65539
	recipientAdmissionInspector   = 65535
)

func loadPhysicalRecipientAdmissionScope() (stationrelay.RecipientAdmissionScope, error) {
	var scope stationrelay.RecipientAdmissionScope
	dir, err := openStationWitnessDirectory(recipientAdmissionPlanDir)
	if err != nil {
		return scope, err
	}
	defer unix.Close(dir)
	pub, err := readStationWitnessInput(dir, "public-key", 64)
	if err != nil || !readStationCanonicalScope(dir, &scope) || !scope.Valid() || string(pub) != scope.ReceiptPublicKey {
		return scope, errors.New("invalid exact recipient admission plan or verifier pin")
	}
	return scope, nil
}

func runPhysicalRecipientReader(ctx context.Context, out io.Writer) error {
	scope, err := loadPhysicalRecipientAdmissionScope()
	if err != nil {
		return err
	}
	err = stationrelay.ReadAndDrainRecipientAdmission(ctx, scope, func() {
		fmt.Fprintf(out, "STATION_RECIPIENT_ADMISSION_READER_READY %s\n", scope.Attempt)
	}, func(receipt stationrelay.RecipientAdmissionReceipt) error {
		return json.NewEncoder(out).Encode(receipt)
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "STATION_RECIPIENT_ADMISSION_DRAINED %s\n", scope.Attempt)
	return err
}

func runPhysicalRecipientParkReader(ctx context.Context, out io.Writer, bridgeMedia bool) error {
	peerBye := os.Getenv("V2_CALLBACK_PHYSICAL_RECIPIENT_BYE")
	if peerBye != "" && (peerBye != "1" || !bridgeMedia) {
		return errors.New("recipient peer BYE requires the exact physical bridge actor")
	}
	var scope stationrelay.RecipientAdmissionScope
	ready := func() {
		fmt.Fprintln(out, "STATION_RECIPIENT_PARK_READER_LISTENING")
	}
	receiveScope := func(ctx context.Context) (stationrelay.RecipientAdmissionScope, error) {
		var err error
		scope, err = awaitPhysicalRecipientParkScope(ctx)
		return scope, err
	}
	report := func(receipt stationrelay.RecipientAdmissionReceipt) error {
		return json.NewEncoder(out).Encode(receipt)
	}
	var err error
	if bridgeMedia {
		oneWay := os.Getenv("V2_CALLBACK_PHYSICAL_PICKUP_ONE_WAY")
		if oneWay != "" && oneWay != "1" {
			return errors.New("invalid physical pickup one-way fixture mode")
		}
		observed := func(frames int) {
			fmt.Fprintf(out, "STATION_PHYSICAL_RECIPIENT_RECIPROCAL %s %d\n", scope.Attempt, frames)
		}
		openReporter := func() (*stationrelay.PhysicalPickupMediaReporter, error) {
			return stationrelay.NewPhysicalPickupMediaReporter(stationrelay.PhysicalPickupRecipientMedia, out)
		}
		if peerBye == "1" {
			if oneWay != "" {
				return errors.New("recipient peer BYE requires reciprocal physical pickup")
			}
			err = stationrelay.ReadAndParkRecipientBridgeMediaWithPeerBye(ctx, ready, receiveScope, report, observed, openReporter, func(sequence uint32) {
				fmt.Fprintf(out, "STATION_PHYSICAL_RECIPIENT_BYE_ACK %s %s %d\n", scope.Attempt, scope.Recipient, sequence)
			})
		} else {
			err = stationrelay.ReadAndParkRecipientBridgeMedia(ctx, ready, receiveScope, report, observed, openReporter, oneWay == "1")
		}
	} else {
		err = stationrelay.ReadAndParkRecipientAdmission(ctx, ready, receiveScope, report)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "STATION_RECIPIENT_ADMISSION_DRAINED %s\n", scope.Attempt)
	return err
}

func awaitPhysicalRecipientParkScope(ctx context.Context) (stationrelay.RecipientAdmissionScope, error) {
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		scope, err := readPhysicalRecipientParkScope()
		if !errors.Is(err, unix.ENOENT) {
			return scope, err
		}
		select {
		case <-ctx.Done():
			return stationrelay.RecipientAdmissionScope{}, ctx.Err()
		case <-tick.C:
		}
	}
}

func readPhysicalRecipientParkScope() (stationrelay.RecipientAdmissionScope, error) {
	var scope stationrelay.RecipientAdmissionScope
	dir, err := unix.Open(recipientAdmissionPlanDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return scope, err
	}
	defer unix.Close(dir)
	var info unix.Stat_t
	if unix.Fstat(dir, &info) != nil || info.Uid != 65532 || info.Gid != 65532 || info.Mode&0o7777 != 0o2750 {
		return scope, errors.New("physical recipient Park plan requires its exact private issuer directory")
	}
	if err := unix.Fstatat(dir, "scope.json", &unix.Stat_t{}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return scope, err
	}
	body, err := readRecipientAdmissionPrivateFile(dir, "scope.json", info.Uid, 0o440, 1536)
	public, pinErr := readRecipientAdmissionPrivateFile(dir, "public-key", info.Uid, 0o440, 64)
	if err != nil || pinErr != nil || !wirejson.Decode(body, &scope) || !scope.Valid() || string(public) != scope.ReceiptPublicKey {
		return stationrelay.RecipientAdmissionScope{}, errors.New("physical recipient Park plan did not match the exact verifier pin")
	}
	canonical, err := json.Marshal(scope)
	if err != nil || !bytes.Equal(body, canonical) {
		return stationrelay.RecipientAdmissionScope{}, errors.New("physical recipient Park plan is noncanonical")
	}
	return scope, nil
}

func publishPhysicalRecipientParkScope(ctx context.Context, scope stationrelay.RecipientAdmissionScope) error {
	if os.Geteuid() != 65532 || !scope.Valid() || ctx.Err() != nil || !time.Now().Before(scope.EffectiveDeadline) {
		return errors.New("original custody relay cannot publish a current recipient Park scope")
	}
	parent, err := unix.Open("/station-recipient-admission-plan", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	if err := unix.Mkdirat(parent, "input", 0o2750); err != nil {
		return err
	}
	dir, err := unix.Openat(parent, "input", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	var info unix.Stat_t
	if unix.Fstat(dir, &info) != nil || info.Uid != 65532 || info.Gid != 65532 || unix.Fchmod(dir, 0o2750) != nil {
		return errors.New("original custody relay recipient Park plan has the wrong ownership")
	}
	if err := saveRecipientAdmissionEvidenceFile(dir, "public-key", 0o440, []byte(scope.ReceiptPublicKey)); err != nil {
		return err
	}
	body, err := json.Marshal(scope)
	if err != nil {
		return err
	}
	const staging = ".scope.next"
	if err := saveRecipientAdmissionEvidenceFile(dir, staging, 0o440, body); err != nil {
		return err
	}
	if ctx.Err() != nil || !time.Now().Before(scope.EffectiveDeadline) {
		return errors.New("recipient Park plan expired before publication")
	}
	if err := unix.Renameat2(dir, staging, dir, "scope.json", unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return unix.Fsync(dir)
}

func runPhysicalRecipientAdmissionBroker(ctx context.Context, out io.Writer) error {
	return runRecipientAdmissionBrokerMode(ctx, out, false)
}

func runRecipientAdmissionBrokerMode(ctx context.Context, out io.Writer, park bool) error {
	if os.Geteuid() != recipientAdmissionBrokerUID {
		return errors.New("recipient admission broker requires its dedicated Unix identity")
	}
	var scope stationrelay.RecipientAdmissionScope
	if !park {
		var err error
		scope, err = loadPhysicalRecipientAdmissionScope()
		if err != nil {
			return err
		}
	}
	dir, err := openStationWitnessDirectory(recipientAdmissionAuthDir)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	key, err := readStationWitnessInput(dir, "admission-key", 64)
	if err != nil || !observerPassword.Match(key) {
		return errors.New("recipient admission broker key is unavailable")
	}
	var credentials stationrelay.RecipientAdmissionBrokerCredentials
	if n, err := hex.Decode(credentials.AdmissionKey[:], key); err != nil || n != len(credentials.AdmissionKey) {
		return errors.New("recipient admission broker key is invalid")
	}
	password, err := readStationWitnessInput(dir, "esl-password", 64)
	if err != nil || !observerPassword.Match(password) {
		return errors.New("recipient admission broker ESL credential is unavailable")
	}
	credentials.ESLPassword = string(password)
	store, err := stationrelay.OpenRecipientAdmissionBrokerDirectory(recipientAdmissionEvidence, "store", false)
	if err != nil {
		return err
	}
	directory := os.NewFile(uintptr(store), "recipient-admission-evidence")
	defer directory.Close()
	if !terminalCustodyNameAbsent(store, recipientAdmissionSpentName) || !terminalCustodyNameAbsent(store, recipientAdmissionReceiptName) {
		return errors.New("recipient admission evidence already spent this broker provision")
	}
	spend := func(digest [sha256.Size]byte) error {
		if err := saveRecipientAdmissionEvidenceFile(store, recipientAdmissionSpentName, 0600, []byte(hex.EncodeToString(digest[:]))); err != nil {
			return err
		}
		return directory.Sync()
	}
	persist := func(receipt stationrelay.RecipientAdmissionReceipt) error {
		body, err := json.Marshal(receipt)
		verified := receipt.Verify(scope)
		if park {
			verified = receipt.VerifyPark(scope)
		}
		if err != nil || !verified {
			return errors.New("recipient admission evidence did not carry the exact native signature")
		}
		const staging = ".receipt.next"
		if err := saveRecipientAdmissionEvidenceFile(store, staging, 0440, append(body, '\n')); err != nil {
			return err
		}
		if err := unix.Renameat2(store, staging, store, recipientAdmissionReceiptName, unix.RENAME_NOREPLACE); err != nil {
			return errors.New("recipient admission evidence publication is unconfirmed")
		}
		return directory.Sync()
	}
	if park {
		ctx, stop := context.WithTimeout(ctx, time.Minute)
		defer stop()
		return stationrelay.ServePreparedRecipientParkAdmissionBroker(ctx, credentials, func() {
			fmt.Fprintln(out, "STATION_RECIPIENT_PARK_BROKER_LISTENING")
		}, func(ctx context.Context) (stationrelay.RecipientAdmissionScope, error) {
			var err error
			scope, err = awaitPhysicalRecipientParkScope(ctx)
			return scope, err
		}, spend, persist)
	}
	return stationrelay.ServeRecipientAdmissionBroker(ctx, scope, credentials, func() {
		fmt.Fprintf(out, "STATION_RECIPIENT_ADMISSION_BROKER_READY %s\n", scope.Attempt)
	}, spend, persist)
}

func saveRecipientAdmissionEvidenceFile(dir int, name string, mode uint32, body []byte) error {
	fd, err := unix.Openat(dir, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, mode)
	if err != nil {
		return errors.New("recipient admission evidence file is unavailable")
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	if err := unix.Fchmod(fd, mode); err != nil {
		return err
	}
	if n, err := file.Write(body); err != nil || n != len(body) {
		return errors.New("recipient admission evidence write was unconfirmed")
	}
	if err := file.Sync(); err != nil {
		return err
	}
	return file.Close()
}

func inspectPhysicalRecipientAdmission(ctx context.Context, out io.Writer) error {
	return inspectRecipientAdmissionMode(ctx, out, false)
}

func inspectRecipientAdmissionMode(ctx context.Context, out io.Writer, park bool) error {
	if os.Geteuid() != recipientAdmissionInspector || ctx.Err() != nil {
		return errors.New("recipient admission inspector requires its dedicated Unix identity")
	}
	load := loadPhysicalRecipientAdmissionScope
	if park {
		load = readPhysicalRecipientParkScope
	}
	scope, err := load()
	if err != nil {
		return err
	}
	dir, err := stationrelay.OpenRecipientAdmissionBrokerDirectory(recipientAdmissionEvidence, "store", true)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	body, err := readRecipientAdmissionPrivateFile(dir, recipientAdmissionReceiptName, recipientAdmissionBrokerUID, 0440, 768)
	var receipt stationrelay.RecipientAdmissionReceipt
	if err != nil || !wirejson.Decode(body, &receipt) {
		return errors.New("recipient admission inspector could not decode a stored native receipt")
	}
	verified := receipt.Verify(scope)
	if park {
		verified = receipt.VerifyPark(scope)
	}
	if !verified {
		return errors.New("recipient admission inspector could not validate an exact stored native receipt")
	}
	canonical, err := json.Marshal(receipt)
	if err != nil || !bytes.Equal(append(canonical, '\n'), body) {
		return errors.New("recipient admission stored receipt is noncanonical")
	}
	_, err = out.Write(body)
	return err
}

func printPhysicalRecipientAdmissionPublicKey(out io.Writer) error {
	if os.Geteuid() != 65532 {
		return errors.New("native recipient receipt public key requires the switch identity")
	}
	dir, err := unix.Open("/voice-runtime", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	data, err := readRecipientAdmissionPrivateFile(dir, "station-recipient-receipt-signing-seed", 65532, 0400, 64)
	if err != nil || !observerPassword.Match(data) {
		return errors.New("native recipient receipt seed is unavailable")
	}
	seed, err := hex.DecodeString(string(data))
	if err != nil || len(seed) != ed25519.SeedSize {
		return errors.New("native recipient receipt seed is invalid")
	}
	privateKey := ed25519.NewKeyFromSeed(seed)
	defer clear(privateKey)
	defer clear(seed)
	_, err = fmt.Fprintf(out, "%x\n", privateKey.Public())
	return err
}

func readRecipientAdmissionPrivateFile(dir int, name string, owner, mode uint32, max int64) ([]byte, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil || info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|mode || info.Uid != owner ||
		info.Nlink != 1 || info.Size < 1 || info.Size > max {
		return nil, errors.New("recipient admission file is outside its private boundary")
	}
	body, err := io.ReadAll(io.LimitReader(file, max+1))
	if err != nil || int64(len(body)) != info.Size {
		return nil, errors.New("recipient admission file contents are unavailable")
	}
	return body, nil
}
