package stationrelay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/wirejson"
)

const recipientAdmissionBrokerRoot = "/station-recipient-admission"
const maxRecipientAdmissionPacket = 6144

type recipientAdmissionPacket struct {
	Version     int    `json:"version"`
	ScopeDigest string `json:"scopeDigest"`
	KernelRxNs  int64  `json:"kernelRxNs"`
	Datagram    []byte `json:"datagram"`
}

// OpenRecipientAdmissionBrokerDirectory pins the private broker-owned child
// of a shared root-owned volume. A verifier can only use its read-only mount.
func OpenRecipientAdmissionBrokerDirectory(root, child string, readOnly bool) (int, error) {
	if (!readOnly && os.Geteuid() != recipientAdmissionBrokerUID) ||
		(root != recipientAdmissionBrokerRoot || child != "control") &&
			(root != "/station-recipient-admission-evidence" || child != "store") {
		return -1, errors.New("invalid recipient admission broker directory")
	}
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	parent, err := unix.Open(root, flags, 0)
	if err != nil {
		return -1, err
	}
	defer unix.Close(parent)
	var info unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(parent, &info) != nil || info.Uid != 0 || info.Gid != relayGID || info.Mode&unix.S_ISGID == 0 ||
		unix.Fstatfs(parent, &fs) != nil || (fs.Flags&unix.ST_RDONLY != 0) != readOnly {
		return -1, errors.New("recipient admission mount has unexpected boundary")
	}
	created := false
	if !readOnly {
		err := unix.Mkdirat(parent, child, 0750)
		if err != nil && !errors.Is(err, unix.EEXIST) {
			return -1, err
		}
		created = err == nil
	}
	dir, err := unix.Openat(parent, child, flags, 0)
	if err != nil {
		return -1, err
	}
	if created && unix.Fchmod(dir, 02750) != nil {
		unix.Close(dir)
		return -1, errors.New("recipient admission broker directory permissions could not be staged")
	}
	if unix.Fstat(dir, &info) != nil || info.Uid != recipientAdmissionBrokerUID || info.Gid != relayGID || info.Mode&07777 != 02750 {
		unix.Close(dir)
		return -1, errors.New("recipient admission broker directory has unexpected owner or mode")
	}
	return dir, nil
}

func exactRecipientAdmissionJSON(data []byte, target any) bool {
	if !wirejson.Decode(data, target) {
		return false
	}
	canonical, err := json.Marshal(target)
	return err == nil && bytes.Equal(data, canonical)
}

func recipientAdmissionScopeDigest(scope RecipientAdmissionScope) string {
	canonical, _ := json.Marshal(scope)
	hash := sha256.Sum256(canonical)
	return hex.EncodeToString(hash[:])
}

// ServeRecipientAdmissionBroker allows one exact writer attempt from the
// fixed reader UID. Marking the spend precedes native mutation and the
// verified receipt is persisted before it is sent back to the reader.
func ServeRecipientAdmissionBroker(ctx context.Context, scope RecipientAdmissionScope, credentials RecipientAdmissionBrokerCredentials,
	ready func(), spend func([sha256.Size]byte) error, persist func(RecipientAdmissionReceipt) error) error {
	return serveRecipientAdmissionBroker(ctx, scope, credentials, ready, spend, persist, 1, recipientAdmissionDomain)
}

func ServeRecipientParkAdmissionBroker(ctx context.Context, scope RecipientAdmissionScope, credentials RecipientAdmissionBrokerCredentials,
	ready func(), spend func([sha256.Size]byte) error, persist func(RecipientAdmissionReceipt) error) error {
	return serveRecipientAdmissionBroker(ctx, scope, credentials, ready, spend, persist, 2, recipientParkDomain)
}

func ServePreparedRecipientParkAdmissionBroker(ctx context.Context, credentials RecipientAdmissionBrokerCredentials,
	ready func(), receiveScope func(context.Context) (RecipientAdmissionScope, error), spend func([sha256.Size]byte) error,
	persist func(RecipientAdmissionReceipt) error) error {
	return servePreparedRecipientAdmissionBroker(ctx, credentials, ready, receiveScope, spend, persist, 2, recipientParkDomain)
}

func serveRecipientAdmissionBroker(ctx context.Context, scope RecipientAdmissionScope, credentials RecipientAdmissionBrokerCredentials,
	ready func(), spend func([sha256.Size]byte) error, persist func(RecipientAdmissionReceipt) error, version int, domain string) error {
	if !scope.Valid() || !time.Now().Before(scope.EffectiveDeadline) {
		return errors.New("recipient admission broker scope is unavailable")
	}
	ctx, cancel := context.WithDeadline(ctx, scope.EffectiveDeadline)
	defer cancel()
	return servePreparedRecipientAdmissionBroker(ctx, credentials, ready, func(context.Context) (RecipientAdmissionScope, error) {
		return scope, nil
	}, spend, persist, version, domain)
}

func servePreparedRecipientAdmissionBroker(ctx context.Context, credentials RecipientAdmissionBrokerCredentials, ready func(),
	receiveScope func(context.Context) (RecipientAdmissionScope, error), spend func([sha256.Size]byte) error,
	persist func(RecipientAdmissionReceipt) error, version int, domain string) error {
	if os.Geteuid() != recipientAdmissionBrokerUID || !credentials.valid() || ready == nil || receiveScope == nil || spend == nil || persist == nil {
		return errors.New("recipient admission broker prerequisites are unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	dir, err := OpenRecipientAdmissionBrokerDirectory(recipientAdmissionBrokerRoot, "control", false)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	listener, err := listenHandoff(dir, recipientAdmissionBrokerUID, relayGID)
	if err != nil {
		return err
	}
	defer listener.Close()
	defer unix.Unlinkat(dir, socketName, 0)
	ready()
	scope, err := receiveScope(ctx)
	if err != nil || !scope.Valid() || ctx.Err() != nil || !time.Now().Before(scope.EffectiveDeadline) {
		return errors.New("recipient admission broker scope is unavailable")
	}
	ctx, cancelAdmission := context.WithDeadline(ctx, scope.EffectiveDeadline)
	defer cancelAdmission()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	conn, err := listener.AcceptUnix()
	if err != nil {
		return err
	}
	defer conn.Close()
	closeConn := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer closeConn()
	if !peerUID(conn, recipientAdmissionReaderUID) || conn.SetDeadline(packetDeadline(ctx)) != nil {
		return errors.New("recipient admission connection has the wrong reader identity")
	}
	body, err := readHandoffPacket(conn, maxRecipientAdmissionPacket, recipientAdmissionReaderUID)
	var request recipientAdmissionPacket
	if err != nil || !handoffEOF(conn, recipientAdmissionReaderUID) || !exactRecipientAdmissionJSON(body, &request) ||
		request.Version != version || request.ScopeDigest != recipientAdmissionScopeDigest(scope) || !validRecipientKernelTime(scope, request.KernelRxNs) {
		return errors.New("recipient admission broker rejected the exact prepared packet")
	}
	invite, err := parseRecipientAdmissionSIP(scope, request.Datagram)
	if err != nil || invite.method != "INVITE" {
		return errors.New("recipient admission broker rejected the original SIP INVITE")
	}
	// Remove the one-use endpoint before spending native authority.
	_ = listener.Close()
	_ = unix.Unlinkat(dir, socketName, 0)
	if err := spend(sha256.Sum256(body)); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	receipt, err := admitRecipientWithNativeReceipt(ctx, scope, credentials, invite, request.Datagram, request.KernelRxNs, recipientAdmissionNativeDial, domain)
	if err != nil {
		return err
	}
	if err := persist(receipt); err != nil {
		return err
	}
	reply, err := json.Marshal(receipt)
	if err != nil || ctx.Err() != nil {
		return errors.New("recipient admission broker receipt could not be confirmed")
	}
	if n, err := conn.Write(reply); err != nil || n != len(reply) {
		return errors.New("recipient admission broker receipt delivery is unconfirmed")
	}
	return nil
}

func submitRecipientAdmissionPacket(ctx context.Context, scope RecipientAdmissionScope, invite recipientAdmissionSIP,
	datagram []byte, kernelNS int64, version int, domain string) (RecipientAdmissionReceipt, error) {
	var empty RecipientAdmissionReceipt
	dir, err := OpenRecipientAdmissionBrokerDirectory(recipientAdmissionBrokerRoot, "control", true)
	if err != nil {
		return empty, err
	}
	defer unix.Close(dir)
	conn, err := connectHandoff(ctx, dir, recipientAdmissionBrokerUID, relayGID)
	if err != nil {
		return empty, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	body, err := json.Marshal(recipientAdmissionPacket{Version: version, ScopeDigest: recipientAdmissionScopeDigest(scope),
		KernelRxNs: kernelNS, Datagram: datagram})
	if err != nil || len(body) > maxRecipientAdmissionPacket || conn.SetDeadline(packetDeadline(ctx)) != nil {
		return empty, errors.New("recipient admission reader packet is unavailable")
	}
	if n, err := conn.Write(body); err != nil || n != len(body) || conn.CloseWrite() != nil {
		return empty, errors.New("recipient admission reader request was unconfirmed")
	}
	reply, err := readHandoffPacket(conn, maxRecipientAdmissionReply, recipientAdmissionBrokerUID)
	digest := sha256.Sum256(datagram)
	var receipt RecipientAdmissionReceipt
	if err != nil || !handoffEOF(conn, recipientAdmissionBrokerUID) || !exactRecipientAdmissionJSON(reply, &receipt) ||
		!receipt.verify(scope, domain) || receipt.KernelRxNs != kernelNS || receipt.CSeq != invite.cseq || receipt.Branch != invite.branch ||
		receipt.WireDigest != hex.EncodeToString(digest[:]) || ctx.Err() != nil {
		return empty, errors.New("recipient admission reader did not get exact native signed receipt")
	}
	return receipt, nil
}

// ReadAndDrainRecipientAdmission is the sole fixed UDP recipient for this
// protocol. It can send an interim response and complete cancellation only.
func ReadAndDrainRecipientAdmission(ctx context.Context, scope RecipientAdmissionScope, ready func(),
	report func(RecipientAdmissionReceipt) error) error {
	if os.Geteuid() != recipientAdmissionReaderUID || !scope.Valid() || ready == nil || report == nil ||
		!time.Now().Before(scope.EffectiveDeadline) {
		return errors.New("recipient admission reader scope is unavailable")
	}
	conn, err := openTimestampedRecipientSocket()
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	admission, cancel := context.WithDeadline(ctx, scope.EffectiveDeadline)
	defer cancel()
	if err := conn.SetDeadline(scope.EffectiveDeadline); err != nil {
		return err
	}
	ready()
	packet, ns, err := readTimestampedRecipientDatagram(conn)
	if err != nil || admission.Err() != nil || !validRecipientKernelTime(scope, ns) {
		return errors.New("recipient admission lacked a timely loopback datagram")
	}
	invite, err := parseRecipientAdmissionSIP(scope, packet)
	if err != nil || invite.method != "INVITE" {
		return errors.New("recipient submission is outside the original INVITE scope")
	}
	receipt, err := submitRecipientAdmissionPacket(admission, scope, invite, packet, ns, 1, recipientAdmissionDomain)
	if err != nil {
		return err
	}
	if err := writeRecipientSIP(conn, invite, "100 Trying", invite.to); err != nil {
		return err
	}
	cancel()
	if err := report(receipt); err != nil {
		return err
	}
	return drainRecipientSIP(ctx, conn, scope, invite, packet)
}
