package stationrelay

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	PhysicalPickupStationMedia   = "station_media"
	PhysicalPickupRecipientMedia = "recipient_media"
	physicalPickupAuditDir       = "/station-physical-pickup-audit/input"
	physicalPickupTLSDir         = "/station-physical-pickup-media-tls/input"
	physicalPickupMinimumFrames  = 12
)

type PhysicalPickupMediaScope struct {
	Tenant, Attempt, Runtime, SwitchCore, AdapterBoot, Station, Recipient, Nonce string
	Deadline                                                                     time.Time
}

type PhysicalPickupMediaReporter struct {
	kind, sourceID string
	client         *http.Client
	output         io.Writer
	scope          PhysicalPickupMediaScope
	anchor         chan voicewire.CallbackPhysicalPickupAnchor
	bridge         voicewire.CallbackPhysicalPickupAnchor
	evidence       chan voicewire.CallbackPhysicalPickupEvidence
	stream         physicalPickupRTPStream
}

// NewPhysicalPickupMediaReporter is opt-in on the two existing physical RTP
// actors. It never observes the generic browser or SIP media paths.
func NewPhysicalPickupMediaReporter(kind string, output io.Writer) (*PhysicalPickupMediaReporter, error) {
	enabled := os.Getenv("V2_CALLBACK_PHYSICAL_PICKUP_MEDIA")
	if enabled == "" {
		return nil, nil
	}
	if enabled != "1" || os.Geteuid() != 65534 || output == nil {
		return nil, errors.New("physical pickup media authority is invalid")
	}
	var purpose string
	switch kind {
	case PhysicalPickupStationMedia:
		purpose = voicewire.CallbackPhysicalPickupStationName
	case PhysicalPickupRecipientMedia:
		purpose = voicewire.CallbackPhysicalPickupRecipientName
	default:
		return nil, errors.New("invalid physical pickup media purpose")
	}
	client, sourceID, err := physicalPickupClient(purpose)
	if err != nil {
		return nil, err
	}
	return &PhysicalPickupMediaReporter{kind: kind, sourceID: sourceID, client: client, output: output,
		anchor: make(chan voicewire.CallbackPhysicalPickupAnchor, 1), evidence: make(chan voicewire.CallbackPhysicalPickupEvidence, 1)}, nil
}

// Run waits for exact native bridge provenance off the RTP receive goroutine.
// The reporter only accepts samples after it has loaded that immutable anchor.
func (r *PhysicalPickupMediaReporter) Run(ctx context.Context, scope PhysicalPickupMediaScope, ownerLease func(context.Context) bool) error {
	defer r.client.CloseIdleConnections()
	ctx, cancel := context.WithDeadline(ctx, scope.Deadline)
	defer cancel()
	r.scope = scope
	bridge, err := awaitPhysicalPickupBridge(ctx, scope)
	if err != nil {
		return err
	}
	r.anchor <- bridge
	select {
	case <-ctx.Done():
		return ctx.Err()
	case evidence := <-r.evidence:
		submit, stop := context.WithDeadline(ctx, bridge.CommitAt.Add(2*time.Second))
		defer stop()
		if ownerLease != nil && !ownerLease(submit) {
			return errors.New("physical pickup media lost its exact owner lease")
		}
		return r.submit(submit, evidence)
	}
}

// Observe is called by only the original verified RTP receive path. Arrival is
// captured there before audio analysis or handoff to another goroutine.
func (r *PhysicalPickupMediaReporter) Observe(rawSequence uint16, timestamp, ssrc uint32, samples []byte, arrival time.Time) {
	if r.stream.packets >= physicalPickupMinimumFrames || len(samples) != bridgeMediaSamples {
		return
	}
	if r.bridge.BridgeSequence == 0 {
		select {
		case r.bridge = <-r.anchor:
		default:
			return
		}
	}
	bridge := r.bridge
	arrival = arrival.UTC().Truncate(time.Microsecond)
	if arrival.Before(bridge.CommitAt) || !arrival.Before(r.scope.Deadline) || arrival.After(bridge.CommitAt.Add(2*time.Second)) {
		return
	}
	frequency := 440.0
	if r.kind == PhysicalPickupStationMedia {
		frequency = 880
	}
	if !isBridgePeerTone(samples, frequency) || !r.stream.observe(rawSequence, timestamp, ssrc, arrival) {
		return
	}
	if r.stream.packets == physicalPickupMinimumFrames {
		r.evidence <- voicewire.CallbackPhysicalPickupEvidence{
			Tenant: bridge.Tenant, Attempt: bridge.Attempt, Runtime: bridge.Runtime, SwitchCore: bridge.SwitchCore,
			AdapterBoot: bridge.AdapterBoot, Station: bridge.Station, Recipient: bridge.Recipient, GrantID: bridge.GrantID,
			Nonce: bridge.Nonce, ProofDigest: bridge.ProofDigest, Kind: r.kind, SourceID: r.sourceID,
			BridgeSequence: bridge.BridgeSequence, CommitAt: bridge.CommitAt,
			FirstSequence: r.stream.first, LastSequence: r.stream.last, Packets: int64(r.stream.packets),
			FirstRawAt: r.stream.firstAt, LastRawAt: r.stream.lastAt, ObservedAt: time.Now().UTC().Truncate(time.Microsecond),
		}
	}
}

func awaitPhysicalPickupBridge(ctx context.Context, scope PhysicalPickupMediaScope) (voicewire.CallbackPhysicalPickupAnchor, error) {
	var bridge voicewire.CallbackPhysicalPickupAnchor
	dir, err := openPhysicalPickupDirectory(physicalPickupAuditDir)
	if err != nil {
		return bridge, err
	}
	defer unix.Close(dir)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for ctx.Err() == nil {
		body, err := readPhysicalPickupInput(dir, "bridge.json", 1536)
		if err == nil {
			if !wirejson.Decode(body, &bridge) || !physicalPickupBridgeMatches(bridge, scope) {
				break
			}
			canonical, err := json.Marshal(bridge)
			if err == nil && bytes.Equal(body, canonical) {
				return bridge, nil
			}
			break
		}
		if !errors.Is(err, unix.ENOENT) {
			break
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	return voicewire.CallbackPhysicalPickupAnchor{}, errors.New("physical pickup media lacked exact native bridge provenance")
}

func physicalPickupBridgeMatches(bridge voicewire.CallbackPhysicalPickupAnchor, scope PhysicalPickupMediaScope) bool {
	return bridge.Valid() && bridge.Attempt == scope.Attempt && bridge.Runtime == scope.Runtime &&
		bridge.AdapterBoot == scope.AdapterBoot && (scope.Tenant == "" || bridge.Tenant == scope.Tenant) &&
		(scope.SwitchCore == "" || bridge.SwitchCore == scope.SwitchCore) && (scope.Station == "" || bridge.Station == scope.Station) &&
		(scope.Recipient == "" || bridge.Recipient == scope.Recipient) && (scope.Nonce == "" || bridge.Nonce == scope.Nonce) &&
		bridge.CommitAt.Before(scope.Deadline) && !bridge.CommitAt.After(time.Now())
}

func (r *PhysicalPickupMediaReporter) submit(ctx context.Context, evidence voicewire.CallbackPhysicalPickupEvidence) error {
	ack, err := voicewire.SubmitCallbackPhysicalPickupEvidence(ctx, r.client, evidence)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(r.output, "STATION_PHYSICAL_PICKUP_MEDIA_ACK %s %s %s\n", evidence.Attempt, evidence.Kind, ack.Digest)
	return err
}

func physicalPickupClient(purpose string) (*http.Client, string, error) {
	dir, err := openPhysicalPickupDirectory(physicalPickupTLSDir)
	if err != nil {
		return nil, "", err
	}
	defer unix.Close(dir)
	ca, errCA := readPhysicalPickupInput(dir, "ca.crt", 16<<10)
	cert, errCert := readPhysicalPickupInput(dir, "tls.crt", 16<<10)
	key, errKey := readPhysicalPickupInput(dir, "tls.key", 16<<10)
	sourceID, errSource := readPhysicalPickupInput(dir, "source-id", 36)
	if errCA != nil || errCert != nil || errKey != nil || errSource != nil || !voicewire.IsUUID(string(sourceID)) {
		return nil, "", errors.New("physical pickup media credentials are unavailable")
	}
	identity, err := tls.X509KeyPair(cert, key)
	roots := x509.NewCertPool()
	if err != nil || len(identity.Certificate) == 0 || !roots.AppendCertsFromPEM(ca) {
		return nil, "", errors.New("physical pickup media credentials are invalid")
	}
	leaf, err := x509.ParseCertificate(identity.Certificate[0])
	if err != nil || !voicewire.CallbackStationLeafHasPurpose(leaf, purpose) {
		return nil, "", errors.New("physical pickup media certificate has the wrong purpose")
	}
	client, err := voicewire.ConfiguredCallbackWorkerClient(identity, roots, purpose)
	return client, string(sourceID), err
}

func openPhysicalPickupDirectory(path string) (int, error) {
	dir, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	var info unix.Stat_t
	var filesystem unix.Statfs_t
	if unix.Fstat(dir, &info) != nil || info.Uid != 65532 || info.Gid != 65532 || info.Mode&07777 != 02750 ||
		unix.Fstatfs(dir, &filesystem) != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
		_ = unix.Close(dir)
		return -1, errors.New("physical pickup media directory is not private and read-only")
	}
	return dir, nil
}

func readPhysicalPickupInput(dir int, name string, limit int64) ([]byte, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var info unix.Stat_t
	if unix.Fstat(fd, &info) != nil || info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0440 ||
		info.Uid != 65532 || info.Gid != 65532 || info.Nlink != 1 || info.Size < 1 || info.Size > limit {
		return nil, errors.New("physical pickup media input is not a bounded read-only file")
	}
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(body)) != info.Size {
		return nil, errors.New("could not read exact physical pickup media input")
	}
	return body, nil
}
