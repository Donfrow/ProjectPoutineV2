package stationrelay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

// RetireExpiredPhysicalNoAnswer verifies the exact original live core and the
// authenticated evidence for its recipient INVITE that ended during ringing.
func RetireExpiredPhysicalNoAnswer(ctx context.Context, scope Scope, password string, key [32]byte,
	station voicewire.CallbackNoAnswerStation, recipient voicewire.CallbackNoAnswerRecipient,
	admissionScope RecipientAdmissionScope, admission RecipientAdmissionReceipt, checkOnly bool) error {
	if !scope.Valid() || !validHex(password) || key == ([32]byte{}) || time.Now().Before(scope.Deadline) ||
		!station.Valid() || !recipient.Valid() || !admission.VerifyPark(admissionScope) {
		return errors.New("invalid expired physical no-answer retirement evidence")
	}
	identity := voicewire.CallbackNoAnswerScope{Tenant: scope.Tenant, Runtime: scope.Runtime,
		Attempt: scope.Attempt, SwitchCore: scope.Core, AdapterBoot: scope.Generation}
	if station.CallbackNoAnswerScope != identity || recipient.CallbackNoAnswerScope != identity ||
		station.Park.Leg != recipient.Station || station.Terminal.Sequence <= recipient.Terminal.Sequence ||
		station.Terminal.RawAt.UnixMicro() < recipient.TimerUTCMicros ||
		station.CommitAt.Before(scope.IssuedAt) || !station.CommitAt.Before(scope.Deadline) ||
		!recipient.OriginalDeadline.Equal(scope.Deadline) || admissionScope.SwitchCore != scope.Core ||
		admissionScope.Runtime != scope.Runtime || admissionScope.AdapterBoot != scope.Generation || admissionScope.Attempt != scope.Attempt ||
		admissionScope.CapabilityDigest != scope.Digest || admissionScope.Nonce != recipient.ReadinessNonce ||
		admissionScope.Station != recipient.Station || admissionScope.Recipient != recipient.Recipient ||
		!admissionScope.OriginalDeadline.Equal(scope.Deadline) || admission.NativeCommitUs > recipient.NativeProgressUTCMicros ||
		admission.Branch != recipient.Branch || admission.CSeq != recipient.CSeq {
		return errors.New("physical no-answer retirement evidence changed original scope")
	}
	source := nativeSource{scope: scope, password: password, dial: func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
	}}
	request := strings.Join([]string{"physical-no-answer", scope.Core, scope.Runtime, scope.Generation, scope.Attempt,
		scope.Digest, recipient.Station, recipient.Recipient, recipient.ReadinessNonce}, " ")
	mac := hmac.New(sha256.New, key[:])
	_, _ = mac.Write([]byte("station-v2 " + request))
	command := "poutine_station_guard " + request + " " + hex.EncodeToString(mac.Sum(nil))
	proofScope := PhysicalNoAnswerRecipientScope{CallbackNoAnswerScope: identity, Station: recipient.Station, Recipient: recipient.Recipient,
		ReadinessNonce: recipient.ReadinessNonce, OriginalDeadline: scope.Deadline, ReadyUntil: recipient.ReadyUntil}
	verify := func(ctx context.Context) bool {
		read, stop := context.WithTimeout(ctx, nativeAPILimit)
		defer stop()
		conn, reader, err := source.connect(read)
		if err != nil {
			return false
		}
		defer conn.Close()
		abort := context.AfterFunc(read, func() { _ = conn.Close() })
		defer abort()
		raw, err := nativeAPIRequest(read, conn, reader, command, 512, nil)
		if err != nil {
			return false
		}
		actual, err := parsePhysicalNoAnswerRecipient(raw, proofScope, recipient.Progress, recipient.Terminal, recipient.ObservedAt)
		return err == nil && actual == recipient
	}
	terminal := "+OK station-status terminal " + station.Terminal.Leg + " " + strconv.FormatInt(station.CommitAt.UnixMicro(), 10)
	return retireStationWithProof(ctx, source, key, terminal, station.Terminal.Leg, checkOnly, "+OK sent", verify, recipient.Recipient)
}
