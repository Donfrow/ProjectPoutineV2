package stationrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

// RecipientAdmissionParkProof joins one native admission receipt to the exact
// recipient Answer and Park from the original custody subscription.
type RecipientAdmissionParkProof struct {
	StationPark    ParkCheckpoint            `json:"stationPark"`
	AdmissionScope RecipientAdmissionScope   `json:"admissionScope"`
	Admission      RecipientAdmissionReceipt `json:"admission"`
	Answer         Fact                      `json:"answer"`
	RecipientPark  Fact                      `json:"recipientPark"`
	ObservedAt     time.Time                 `json:"observedAt"`
}

// Verify checks the public verifier pin and every scope coordinate against the
// independent station anchor and the original V4 grant.
func (proof RecipientAdmissionParkProof) Verify(anchor ParkCheckpoint, grant voicewire.CallbackPhysicalTransferResponse, expected RecipientAdmissionScope) bool {
	return proof.StationPark == anchor && proof.AdmissionScope == expected && proof.Admission.VerifyPark(expected) &&
		grant.Outcome == "stored" && grant.Tenant == anchor.Tenant && grant.Attempt == anchor.Attempt &&
		grant.Runtime == anchor.Runtime && grant.SwitchCore == anchor.Core && grant.AdapterBoot == anchor.Generation &&
		grant.Station == anchor.Park.Leg && grant.Recipient == expected.Recipient &&
		grant.ReadinessNonce == expected.Nonce && grant.OriginalDeadline != nil && grant.ExecuteUntil != nil &&
		grant.OriginalDeadline.Equal(expected.OriginalDeadline) && grant.ExecuteUntil.Equal(expected.EffectiveDeadline) &&
		expected.Attempt == anchor.Attempt && expected.Runtime == anchor.Runtime && expected.SwitchCore == anchor.Core &&
		expected.AdapterBoot == anchor.Generation && expected.Station == anchor.Park.Leg &&
		anchor.Park.Sequence > 0 && validSocketTime(anchor.Park.RawAt) && validSocketTime(anchor.CommitAt) &&
		proof.Answer.Leg == grant.Recipient && proof.RecipientPark.Leg == grant.Recipient &&
		proof.Answer.Sequence > anchor.Park.Sequence && proof.RecipientPark.Sequence > proof.Answer.Sequence &&
		validSocketTime(proof.Answer.RawAt) && validSocketTime(proof.RecipientPark.RawAt) && validSocketTime(proof.ObservedAt) &&
		!proof.ObservedAt.Before(anchor.Park.RawAt) && !proof.ObservedAt.Before(anchor.CommitAt) &&
		!proof.ObservedAt.Before(proof.Answer.RawAt) && !proof.ObservedAt.Before(proof.RecipientPark.RawAt) &&
		proof.Admission.NativeCommitUs <= proof.ObservedAt.UnixMicro() && proof.ObservedAt.Before(expected.OriginalDeadline)
}

type observedRecipientPark struct {
	answer     Fact
	park       Fact
	observedAt time.Time
}

// ReadRecipientParkAdmissionEvidence reads the broker's published proof over
// the original observer's read-only mount, using its independent public pin.
func ReadRecipientParkAdmissionEvidence(ctx context.Context, expected RecipientAdmissionScope) (RecipientAdmissionReceipt, error) {
	var receipt RecipientAdmissionReceipt
	if os.Geteuid() != relayUID || !expected.Valid() || ctx.Err() != nil {
		return receipt, errors.New("recipient Park receipt reader requires its scoped relay identity")
	}
	dir, err := OpenRecipientAdmissionBrokerDirectory("/station-recipient-admission-evidence", "store", true)
	if err != nil {
		return receipt, err
	}
	defer unix.Close(dir)
	fd, err := unix.Openat(dir, "receipt.json", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return receipt, errors.New("recipient Park broker receipt is unavailable")
	}
	file := os.NewFile(uintptr(fd), "recipient Park admission receipt")
	defer file.Close()
	const maxReceipt = 768
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil || info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0440 ||
		info.Uid != recipientAdmissionBrokerUID || info.Gid != relayGID || info.Nlink != 1 || info.Size < 1 || info.Size > maxReceipt {
		return receipt, errors.New("recipient Park broker receipt is outside its private boundary")
	}
	body, err := io.ReadAll(io.LimitReader(file, maxReceipt+1))
	if err != nil || int64(len(body)) != info.Size || !wirejson.Decode(body, &receipt) || !receipt.VerifyPark(expected) || ctx.Err() != nil {
		return RecipientAdmissionReceipt{}, errors.New("recipient Park broker receipt did not verify against the prepared scope")
	}
	canonical, err := json.Marshal(receipt)
	if err != nil || !bytes.Equal(body, append(canonical, '\n')) {
		return RecipientAdmissionReceipt{}, errors.New("recipient Park broker receipt is noncanonical")
	}
	return receipt, nil
}
