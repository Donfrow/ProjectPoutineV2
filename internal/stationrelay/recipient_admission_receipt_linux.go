package stationrelay

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	recipientAdmissionBrokerUID = 65539
	recipientAdmissionReaderUID = 65534
	maxRecipientSIPDatagram     = 4096
	maxRecipientAdmissionReply  = 512
	recipientAdmissionDomain    = "recipient-admission-receipt"
	recipientParkDomain         = "recipient-admission-park-receipt"
)

var recipientAdmissionBranch = regexp.MustCompile(`^z9hG4bK[A-Za-z0-9._-]{1,121}$`)

type RecipientAdmissionScope struct {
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

func (scope RecipientAdmissionScope) Valid() bool {
	return voicewire.IsUUID(scope.Nonce) && voicewire.IsUUID(scope.SwitchCore) && voicewire.IsUUID(scope.Runtime) &&
		voicewire.IsUUID(scope.AdapterBoot) && voicewire.IsUUID(scope.Attempt) && voicewire.IsUUID(scope.Station) &&
		voicewire.IsUUID(scope.Recipient) && scope.Station != scope.Recipient && scope.Station != scope.Attempt &&
		scope.Recipient != scope.Attempt && validHex(scope.CapabilityDigest) && validHex(scope.ReceiptPublicKey) &&
		validSocketTime(scope.OriginalDeadline) && validSocketTime(scope.EffectiveDeadline) &&
		!scope.EffectiveDeadline.After(scope.OriginalDeadline)
}

type RecipientAdmissionReceipt struct {
	Branch         string `json:"branch"`
	CSeq           uint32 `json:"cseq"`
	NativeSentUs   int64  `json:"nativeSentUs"`
	KernelRxNs     int64  `json:"kernelRxNs"`
	NativeCommitUs int64  `json:"nativeCommitUs"`
	WireDigest     string `json:"wireDigest"`
	Signature      string `json:"signature"`
}

func (scope RecipientAdmissionScope) nativeFields() []string {
	return []string{scope.SwitchCore, scope.Runtime, scope.AdapterBoot, scope.Attempt, scope.CapabilityDigest,
		scope.Station, scope.Recipient, strconv.FormatInt(scope.OriginalDeadline.UnixMicro(), 10),
		strconv.FormatInt(scope.EffectiveDeadline.UnixMicro(), 10)}
}

func (receipt RecipientAdmissionReceipt) Verify(scope RecipientAdmissionScope) bool {
	return receipt.verify(scope, recipientAdmissionDomain)
}

func (receipt RecipientAdmissionReceipt) VerifyPark(scope RecipientAdmissionScope) bool {
	return receipt.verify(scope, recipientParkDomain)
}

func (receipt RecipientAdmissionReceipt) verify(scope RecipientAdmissionScope, domain string) bool {
	if !scope.Valid() || !recipientAdmissionBranch.MatchString(receipt.Branch) || receipt.CSeq == 0 || receipt.CSeq > 2147483647 ||
		!validHex(receipt.WireDigest) || receipt.NativeSentUs <= 0 || receipt.KernelRxNs <= 0 ||
		receipt.NativeSentUs > receipt.KernelRxNs/1000 || receipt.KernelRxNs/1000 > receipt.NativeCommitUs ||
		receipt.NativeCommitUs >= scope.EffectiveDeadline.UnixMicro() || len(receipt.Signature) != 2*ed25519.SignatureSize {
		return false
	}
	key, keyErr := hex.DecodeString(scope.ReceiptPublicKey)
	signature, sigErr := hex.DecodeString(receipt.Signature)
	if keyErr != nil || sigErr != nil || hex.EncodeToString(signature) != receipt.Signature {
		return false
	}
	fields := append(scope.nativeFields(), receipt.Branch, strconv.FormatUint(uint64(receipt.CSeq), 10),
		strconv.FormatInt(receipt.NativeSentUs, 10), strconv.FormatInt(receipt.KernelRxNs, 10),
		strconv.FormatInt(receipt.NativeCommitUs, 10), receipt.WireDigest)
	return ed25519.Verify(ed25519.PublicKey(key), []byte("station-v2 "+domain+" "+strings.Join(fields, " ")), signature)
}

type RecipientAdmissionBrokerCredentials struct {
	ESLPassword  string
	AdmissionKey [sha256.Size]byte
}

func (credentials RecipientAdmissionBrokerCredentials) valid() bool {
	return validHex(credentials.ESLPassword) && credentials.AdmissionKey != ([sha256.Size]byte{})
}

func recipientAdmissionNativeCommand(credentials RecipientAdmissionBrokerCredentials, scope RecipientAdmissionScope, verb string, extras ...string) string {
	fields := append(scope.nativeFields(), extras...)
	payload := verb + " " + strings.Join(fields, " ")
	mac := hmac.New(sha256.New, credentials.AdmissionKey[:])
	_, _ = io.WriteString(mac, "station-v2 "+payload)
	return "poutine_station_guard " + payload + " " + hex.EncodeToString(mac.Sum(nil))
}

func admitRecipientWithNativeReceipt(ctx context.Context, scope RecipientAdmissionScope, credentials RecipientAdmissionBrokerCredentials,
	invite recipientAdmissionSIP, packet []byte, kernelNS int64, dial nativeDial, domain string) (RecipientAdmissionReceipt, error) {
	var empty RecipientAdmissionReceipt
	if !scope.Valid() || !credentials.valid() || !validRecipientKernelTime(scope, kernelNS) {
		return empty, errors.New("recipient admission native window is unavailable")
	}
	native := nativeSource{password: credentials.ESLPassword, dial: dial}
	ctx, cancel := context.WithDeadline(ctx, scope.EffectiveDeadline)
	defer cancel()
	sum := sha256.Sum256(packet)
	wireDigest := hex.EncodeToString(sum[:])
	write := recipientAdmissionNativeCommand(credentials, scope, "recipient-admit-receipt",
		invite.branch, strconv.FormatUint(uint64(invite.cseq), 10), strconv.FormatInt(kernelNS, 10), wireDigest)
	reply, err := recipientAdmissionNativeAPI(ctx, native, write)
	if err != nil || reply != "+OK recipient-admitted" {
		return empty, errors.New("recipient admission did not receive its first exact native acknowledgement")
	}
	read := recipientAdmissionNativeCommand(credentials, scope, "recipient-admission-status")
	reply, err = recipientAdmissionNativeAPI(ctx, native, read)
	if err != nil {
		return empty, errors.New("recipient admission did not receive a native signed receipt")
	}
	r, err := parseNativeRecipientReceipt(reply, domain)
	if err != nil || r.Branch != invite.branch || r.CSeq != invite.cseq || r.KernelRxNs != kernelNS ||
		r.WireDigest != wireDigest || !r.verify(scope, domain) {
		return empty, errors.New("recipient admission signed receipt does not match the exact wire datagram")
	}
	return r, nil
}

func parseNativeRecipientAdmissionReceipt(reply string) (RecipientAdmissionReceipt, error) {
	return parseNativeRecipientReceipt(reply, recipientAdmissionDomain)
}

func parseNativeRecipientReceipt(reply, domain string) (RecipientAdmissionReceipt, error) {
	fields := strings.Split(reply, " ")
	if len(fields) == 9 && fields[0] == "+OK" && fields[1] == domain {
		cseq, validCSeq := nativeInteger(fields[3])
		sent, validSent := nativeInteger(fields[4])
		rx, validRx := nativeInteger(fields[5])
		commit, validCommit := nativeInteger(fields[6])
		if validCSeq && cseq <= 2147483647 && validSent && validRx && validCommit {
			return RecipientAdmissionReceipt{
				Branch: fields[2], CSeq: uint32(cseq), NativeSentUs: sent, KernelRxNs: rx, NativeCommitUs: commit,
				WireDigest: fields[7], Signature: fields[8],
			}, nil
		}
	}
	return RecipientAdmissionReceipt{}, errors.New("invalid native recipient admission receipt")
}

func recipientAdmissionNativeAPI(ctx context.Context, native nativeSource, command string) (string, error) {
	conn, reader, err := native.connect(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	wire := "api " + command + "\n\n"
	if n, err := io.WriteString(conn, wire); err != nil || n != len(wire) {
		return "", errors.New("recipient admission native request was unconfirmed")
	}
	frame, err := readNativeFrame(reader)
	if err != nil || frame.kind != "api/response" || frame.reply != "" || len(frame.body) > maxRecipientAdmissionReply || ctx.Err() != nil {
		return "", errors.New("invalid recipient admission native response")
	}
	return strings.TrimSuffix(strings.TrimSuffix(string(frame.body), "\n"), "\r"), nil
}

func recipientAdmissionNativeDial(ctx context.Context) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
}
