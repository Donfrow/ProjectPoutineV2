package voicewire

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	CallbackPhysicalParkProofName     = "callback-physical-recipient-park-proof.projectpoutine-v2.internal"
	CallbackPhysicalParkProofPath     = "/internal/voice/v1/callback-recipient/physical-park-proof"
	CallbackPhysicalParkProofVersion  = 1
	MaxCallbackPhysicalParkProofBytes = 3072
)

var callbackPhysicalParkBranch = regexp.MustCompile(`^z9hG4bK[A-Za-z0-9._-]{1,121}$`)

type CallbackPhysicalParkProofFact struct {
	Leg      string    `json:"leg"`
	Sequence int64     `json:"sequence"`
	RawAt    time.Time `json:"rawAt"`
}

type CallbackPhysicalParkProofAnchor struct {
	Tenant     string                        `json:"tenant"`
	Attempt    string                        `json:"attempt"`
	Runtime    string                        `json:"runtime"`
	Core       string                        `json:"core"`
	Generation string                        `json:"generation"`
	Park       CallbackPhysicalParkProofFact `json:"park"`
	CommitAt   time.Time                     `json:"commitAt"`
}

type CallbackPhysicalParkAdmissionScope struct {
	Nonce             string    `json:"nonce"`
	SwitchCore        string    `json:"switchCore"`
	Runtime           string    `json:"runtime"`
	AdapterBoot       string    `json:"adapterBoot"`
	Attempt           string    `json:"attempt"`
	CapabilityDigest  string    `json:"capabilityDigest"`
	Station           string    `json:"station"`
	Recipient         string    `json:"recipient"`
	OriginalDeadline  time.Time `json:"originalDeadline"`
	EffectiveDeadline time.Time `json:"effectiveDeadline"`
	ReceiptPublicKey  string    `json:"receiptPublicKey"`
}

type CallbackPhysicalParkNativeAdmission struct {
	Branch         string `json:"branch"`
	CSeq           uint32 `json:"cseq"`
	NativeSentUs   int64  `json:"nativeSentUs"`
	KernelRxNs     int64  `json:"kernelRxNs"`
	NativeCommitUs int64  `json:"nativeCommitUs"`
	WireDigest     string `json:"wireDigest"`
	Signature      string `json:"signature"`
}

// CallbackPhysicalParkProof preserves the compact V5 recorder field order.
type CallbackPhysicalParkProof struct {
	StationPark    CallbackPhysicalParkProofAnchor     `json:"stationPark"`
	AdmissionScope CallbackPhysicalParkAdmissionScope  `json:"admissionScope"`
	Admission      CallbackPhysicalParkNativeAdmission `json:"admission"`
	Answer         CallbackPhysicalParkProofFact       `json:"answer"`
	RecipientPark  CallbackPhysicalParkProofFact       `json:"recipientPark"`
	ObservedAt     time.Time                           `json:"observedAt"`
}

// Valid checks structural and timestamp consistency. Receipt authority comes
// from VerifyPublicKey with the independently provisioned Ed25519 pin.
func (proof CallbackPhysicalParkProof) Valid() bool {
	anchor, scope, receipt := proof.StationPark, proof.AdmissionScope, proof.Admission
	for _, id := range []string{anchor.Tenant, anchor.Attempt, anchor.Runtime, anchor.Core, anchor.Generation,
		anchor.Park.Leg, scope.Nonce, scope.Recipient} {
		if !IsUUID(id) {
			return false
		}
	}
	if scope.Attempt != anchor.Attempt || scope.Runtime != anchor.Runtime || scope.SwitchCore != anchor.Core ||
		scope.AdapterBoot != anchor.Generation || scope.Station != anchor.Park.Leg || scope.Station == scope.Attempt ||
		scope.Recipient == scope.Attempt || scope.Recipient == scope.Station ||
		proof.Answer.Leg != scope.Recipient || proof.RecipientPark.Leg != scope.Recipient ||
		anchor.Park.Sequence <= 0 || proof.Answer.Sequence <= anchor.Park.Sequence || proof.RecipientPark.Sequence <= proof.Answer.Sequence {
		return false
	}
	for _, digest := range []string{scope.CapabilityDigest, scope.ReceiptPublicKey, receipt.WireDigest} {
		if _, ok := callbackCustodyDigest(digest); !ok {
			return false
		}
	}
	for _, clock := range []time.Time{scope.OriginalDeadline, scope.EffectiveDeadline, anchor.Park.RawAt, anchor.CommitAt,
		proof.Answer.RawAt, proof.RecipientPark.RawAt, proof.ObservedAt} {
		if !validPrivateCallbackStationClock(clock) {
			return false
		}
	}
	if scope.EffectiveDeadline.After(scope.OriginalDeadline) || !proof.ObservedAt.Before(scope.OriginalDeadline) ||
		proof.ObservedAt.Before(anchor.Park.RawAt) || proof.ObservedAt.Before(anchor.CommitAt) ||
		proof.ObservedAt.Before(proof.Answer.RawAt) || proof.ObservedAt.Before(proof.RecipientPark.RawAt) {
		return false
	}
	signature, err := hex.DecodeString(receipt.Signature)
	return err == nil && len(signature) == ed25519.SignatureSize && hex.EncodeToString(signature) == receipt.Signature &&
		callbackPhysicalParkBranch.MatchString(receipt.Branch) && receipt.CSeq != 0 && receipt.CSeq <= 2147483647 &&
		receipt.NativeSentUs > 0 && receipt.KernelRxNs > 0 && receipt.NativeSentUs <= receipt.KernelRxNs/1000 &&
		receipt.KernelRxNs/1000 <= receipt.NativeCommitUs && receipt.NativeCommitUs < scope.EffectiveDeadline.UnixMicro() &&
		receipt.NativeCommitUs <= proof.ObservedAt.UnixMicro()
}

func (proof CallbackPhysicalParkProof) VerifyPublicKey(publicKey string) bool {
	if !proof.Valid() || proof.AdmissionScope.ReceiptPublicKey != publicKey {
		return false
	}
	scope, receipt := proof.AdmissionScope, proof.Admission
	key, _ := hex.DecodeString(publicKey)
	signature, _ := hex.DecodeString(receipt.Signature)
	fields := []string{"station-v2", "recipient-admission-park-receipt", scope.SwitchCore, scope.Runtime, scope.AdapterBoot,
		scope.Attempt, scope.CapabilityDigest, scope.Station, scope.Recipient, strconv.FormatInt(scope.OriginalDeadline.UnixMicro(), 10),
		strconv.FormatInt(scope.EffectiveDeadline.UnixMicro(), 10), receipt.Branch, strconv.FormatUint(uint64(receipt.CSeq), 10),
		strconv.FormatInt(receipt.NativeSentUs, 10), strconv.FormatInt(receipt.KernelRxNs, 10), strconv.FormatInt(receipt.NativeCommitUs, 10),
		receipt.WireDigest}
	return ed25519.Verify(ed25519.PublicKey(key), []byte(strings.Join(fields, " ")), signature)
}

type CallbackPhysicalParkProofEnvelope struct {
	Version       int                       `json:"version"`
	Proof         CallbackPhysicalParkProof `json:"proof"`
	ProofDigest   string                    `json:"proofDigest"`
	AnchorDigest  string                    `json:"anchorDigest"`
	V4GrantDigest string                    `json:"v4GrantDigest"`
}

func (envelope CallbackPhysicalParkProofEnvelope) Valid() bool {
	if envelope.Version != CallbackPhysicalParkProofVersion || !envelope.Proof.Valid() {
		return false
	}
	_, anchor := callbackCustodyDigest(envelope.AnchorDigest)
	_, grant := callbackCustodyDigest(envelope.V4GrantDigest)
	body, err := json.Marshal(envelope.Proof)
	digest := sha256.Sum256(body)
	return anchor && grant && err == nil && hex.EncodeToString(digest[:]) == envelope.ProofDigest
}

func (envelope CallbackPhysicalParkProofEnvelope) VerifyPublicKey(publicKey string) bool {
	return envelope.Valid() && envelope.Proof.VerifyPublicKey(publicKey)
}

type CallbackPhysicalParkProofResponse struct {
	Outcome    string     `json:"outcome"`
	Digest     string     `json:"digest"`
	RecordedAt *time.Time `json:"recordedAt"`
}

// CallbackPhysicalParkProofScope is the immutable reporter provision. It is
// installed independently of the one-use V5 envelope.
type CallbackPhysicalParkProofScope struct {
	Tenant           string    `json:"tenant"`
	Attempt          string    `json:"attempt"`
	Runtime          string    `json:"runtime"`
	SwitchCore       string    `json:"switchCore"`
	AdapterBoot      string    `json:"adapterBoot"`
	Recipient        string    `json:"recipient"`
	CapabilityDigest string    `json:"capabilityDigest"`
	Nonce            string    `json:"nonce"`
	ReceiptPublicKey string    `json:"receiptPublicKey"`
	OriginalDeadline time.Time `json:"originalDeadline"`
}

func (scope CallbackPhysicalParkProofScope) Valid() bool {
	_, digest := callbackCustodyDigest(scope.CapabilityDigest)
	_, pin := callbackCustodyDigest(scope.ReceiptPublicKey)
	return IsUUID(scope.Tenant) && IsUUID(scope.Attempt) && IsUUID(scope.Runtime) && IsUUID(scope.SwitchCore) &&
		IsUUID(scope.AdapterBoot) && IsUUID(scope.Recipient) && scope.Recipient != scope.Attempt && IsUUID(scope.Nonce) &&
		digest && pin && validPrivateCallbackStationClock(scope.OriginalDeadline)
}

func (scope CallbackPhysicalParkProofScope) Matches(envelope CallbackPhysicalParkProofEnvelope) bool {
	station, native := envelope.Proof.StationPark, envelope.Proof.AdmissionScope
	return scope.Valid() && envelope.VerifyPublicKey(scope.ReceiptPublicKey) && station.Tenant == scope.Tenant &&
		native.Attempt == scope.Attempt && native.Runtime == scope.Runtime && native.SwitchCore == scope.SwitchCore &&
		native.AdapterBoot == scope.AdapterBoot && native.Recipient == scope.Recipient && native.Nonce == scope.Nonce &&
		native.CapabilityDigest == scope.CapabilityDigest && native.OriginalDeadline.Equal(scope.OriginalDeadline)
}

func SubmitPhysicalCallbackParkProof(ctx context.Context, client *http.Client,
	envelope CallbackPhysicalParkProofEnvelope) (CallbackPhysicalParkProofResponse, error) {
	var response CallbackPhysicalParkProofResponse
	if !envelope.Valid() {
		return response, errCallbackEligibilityUnacknowledged
	}
	_, err := postCallbackEligibility(ctx, client, CallbackPhysicalParkProofName, CallbackPhysicalParkProofPath, envelope, &response)
	if err != nil || (response.Outcome != "stored" && response.Outcome != "replayed") || response.Digest != envelope.ProofDigest ||
		response.RecordedAt == nil || !validPrivateCallbackStationClock(*response.RecordedAt) ||
		response.RecordedAt.Before(envelope.Proof.ObservedAt) || !response.RecordedAt.Before(envelope.Proof.AdmissionScope.OriginalDeadline) {
		return CallbackPhysicalParkProofResponse{}, errCallbackEligibilityUnacknowledged
	}
	return response, nil
}
