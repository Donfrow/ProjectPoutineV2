package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	deliveryName        = "delivery.json"
	deliveryStagingName = ".delivery.next"
	deliveryPort        = "9443"
	deliveryTLSDir      = "/voice-ingress-tls"
	maxDeliveryBytes    = 512 << 10
	maxPendingDelivery  = 512
	// The switch has at most eight live legs. Preserve space for their ends,
	// terminal-first events and retirement when the receiver is unavailable.
	deliveryParkLimit = maxPendingDelivery - 32
)

var errInvalidDelivery = errors.New("voice delivery spool is invalid")

type deliveryState struct {
	Version       int               `json:"version"`
	Active        *voicewire.Event  `json:"active,omitempty"`
	Pending       []voicewire.Event `json:"pending"`
	LastOutcome   string            `json:"lastOutcome,omitempty"`
	LastPressure  *time.Time        `json:"lastPressure,omitempty"`
	Dispatches    []bridgeDispatch  `json:"dispatches,omitempty"`
	EndDispatches []endDispatch     `json:"endDispatches,omitempty"`
}

type deliverySpool struct {
	dir       string
	mu        sync.Mutex
	state     deliveryState
	wakeup    chan struct{}
	parked    map[string]parkedLeg
	connected map[string]connectedPair
}

func loadDeliverySpool(dir string) (*deliverySpool, error) {
	filename := filepath.Join(dir, deliveryName)
	info, err := os.Lstat(filename)
	if errors.Is(err, os.ErrNotExist) {
		return &deliverySpool{dir: dir, state: deliveryState{Version: 1, Pending: []voicewire.Event{}}, wakeup: make(chan struct{}, 1)}, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxDeliveryBytes {
		return nil, errInvalidDelivery
	}
	file, err := os.Open(filename)
	if err != nil {
		return nil, errInvalidDelivery
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxDeliveryBytes+1))
	var state deliveryState
	if err != nil || len(data) > maxDeliveryBytes || !wirejson.Decode(data, &state) || !state.valid() {
		return nil, errInvalidDelivery
	}
	return &deliverySpool{dir: dir, state: state, wakeup: make(chan struct{}, 1)}, nil
}

func (s deliveryState) valid() bool {
	if s.Version != 1 || s.Pending == nil || len(s.Pending) > maxPendingDelivery || len(s.Dispatches) > maxBridgeDispatches ||
		len(s.EndDispatches) > maxEndDispatches ||
		(s.Active != nil && (s.Active.Kind != "open" || !s.Active.Valid() || len(s.Pending) >= maxPendingDelivery)) {
		return false
	}
	seen := make(map[string]struct{}, len(s.Pending))
	for _, event := range s.Pending {
		if !event.Valid() {
			return false
		}
		id := event.ID()
		if _, exists := seen[id]; exists {
			return false
		}
		seen[id] = struct{}{}
	}
	dispatched := make(map[string]struct{}, len(s.Dispatches))
	for _, dispatch := range s.Dispatches {
		command := dispatch.Command
		if _, seen := dispatched[command.Attempt]; seen || !command.Valid() || dispatch.At.IsZero() || dispatch.At.After(command.Deadline) {
			return false
		}
		dispatched[command.Attempt] = struct{}{}
	}
	endRequests := make(map[string]struct{}, len(s.EndDispatches))
	for _, dispatch := range s.EndDispatches {
		command := dispatch.Command
		if _, seen := endRequests[command.Request]; seen || !command.Valid() || dispatch.At.IsZero() || dispatch.At.After(command.Deadline) {
			return false
		}
		endRequests[command.Request] = struct{}{}
	}
	return s.LastOutcome == "" || durableOutcome(s.LastOutcome)
}

func newObservationID() string {
	var buf [16]byte
	_, _ = rand.Read(buf[:])
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", buf[0:4], buf[4:6], buf[6:8], buf[8:10], buf[10:16])
}

func (s *deliverySpool) persist(next deliveryState) error {
	if !next.valid() {
		return errInvalidDelivery
	}
	if err := persistState(s.dir, deliveryName, deliveryStagingName, next); err != nil {
		return errors.New("voice delivery spool cannot be committed")
	}
	if next.Active == nil {
		clear(s.parked)
		clear(s.connected)
	}
	s.state = next
	select {
	case s.wakeup <- struct{}{}:
	default:
	}
	return nil
}

func (s *deliverySpool) open(binding string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Active != nil {
		return nil
	}
	if len(s.state.Pending) >= deliveryParkLimit {
		return s.markPressure(now)
	}
	event := voicewire.Event{Version: voicewire.Version, Kind: "open", Binding: binding, Observation: newObservationID(), At: now.UTC().Truncate(time.Microsecond)}
	next := s.state
	next.Active = &event
	next.Pending = append(slices.Clone(next.Pending), event)
	return s.persist(next)
}

func (s *deliverySpool) retire(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Active == nil {
		return nil
	}
	return s.persist(s.state.afterRetirement(now))
}

func (s deliveryState) afterRetirement(now time.Time) deliveryState {
	if s.Active != nil {
		event := *s.Active
		event.Kind, event.At = "retire", now.UTC().Truncate(time.Microsecond)
		s.Active = nil
		s.Pending = append(slices.Clone(s.Pending), event)
	}
	return s
}

func (s *deliverySpool) markPressure(now time.Time) error {
	next := s.state.afterRetirement(now)
	if s.state.Active == nil && next.LastPressure != nil && now.Sub(*next.LastPressure) < time.Second {
		return nil
	}
	at := now.UTC()
	next.LastPressure = &at
	return s.persist(next)
}

func (s *deliverySpool) observe(event observationEvent, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Active == nil {
		return nil
	}
	if s.parked == nil {
		s.parked = make(map[string]parkedLeg)
	}
	s.pruneConnected(event, now)
	s.observeLeg(event, now)
	if event.Kind == "unbridged" {
		return nil
	}
	var connected connectedPair
	if event.Kind == "bridged" {
		connected = s.provenBridge(event)
		if connected.command.Attempt == "" {
			return nil
		}
		delete(s.parked, event.LegID)
		delete(s.parked, event.PeerID)
	}
	next := s.state
	if ((event.Kind == "park" || event.Kind == "station") && len(next.Pending) >= deliveryParkLimit) ||
		len(next.Pending) >= maxPendingDelivery-1 {
		return s.markPressure(now)
	}
	record := *next.Active
	record.Kind, record.Core, record.Leg, record.At = event.Kind, event.CoreID, event.LegID, event.At
	record.Peer, record.TokenDigest = event.PeerID, event.TokenDigest
	if event.Kind == "hangup" {
		record.Kind, record.Reason = "end", event.EndReason
	}
	for _, pending := range next.Pending {
		if pending.ID() == record.ID() {
			return nil
		}
	}
	next.Pending = append(slices.Clone(next.Pending), record)
	if err := s.persist(next); err != nil {
		return err
	}
	if connected.command.Attempt != "" {
		if s.connected == nil {
			s.connected = make(map[string]connectedPair)
		}
		s.connected[connected.command.Attempt] = connected
	}
	return nil
}

func (s *deliverySpool) next() (voicewire.Event, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A retired generation or an already-ended queued call cannot create a
	// new offer while recovering the receiver. The receiver fences both cases.
	for _, kind := range []string{"retire", "open", "bridged", "end", "station_end", "park", "station"} {
		for _, event := range s.state.Pending {
			if event.Kind == kind {
				return event, true
			}
		}
	}
	return voicewire.Event{}, false
}

func (s *deliverySpool) acknowledge(receipt voicewire.Receipt) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, event := range s.state.Pending {
		if event.ID() != receipt.ID {
			continue
		}
		next := s.state
		next.Pending = slices.Delete(slices.Clone(next.Pending), i, i+1)
		next.LastOutcome = receipt.Outcome
		// The receiver has permanently declined this generation. Fence all
		// its queued events before allowing a replacement stream to open.
		if next.Active != nil && next.Active.ID() == event.ID() &&
			(receipt.Outcome == "stale" || receipt.Outcome == "retired" || receipt.Outcome == "conflict") {
			next = next.afterRetirement(time.Now())
		}
		return s.persist(next)
	}
	return nil
}

func durableOutcome(outcome string) bool {
	switch outcome {
	case "accepted", "retired", "stale", "conflict", "disabled":
		return true
	default:
		return false
	}
}

func clientForVoiceIngress(address, directory string) (*http.Client, error) {
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		return nil, errors.New("invalid V2 voice ingress address")
	}
	ca, err := os.ReadFile(filepath.Join(directory, "ca.crt"))
	if err != nil {
		return nil, errors.New("V2 voice ingress CA is unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid V2 voice ingress CA")
	}
	identity, err := tls.LoadX509KeyPair(filepath.Join(directory, "tls.crt"), filepath.Join(directory, "tls.key"))
	if err != nil {
		return nil, errors.New("V2 voice ingress client identity is unavailable")
	}
	dialer := net.Dialer{Timeout: time.Second}
	hostPort := net.JoinHostPort(voicewire.ServerName, deliveryPort)
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, target string) (net.Conn, error) {
			if network != "tcp" || target != hostPort {
				return nil, errors.New("unexpected voice ingress dial target")
			}
			return dialer.DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), deliveryPort))
		},
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12, ServerName: voicewire.ServerName, RootCAs: roots, Certificates: []tls.Certificate{identity},
		},
		TLSHandshakeTimeout: time.Second,
		IdleConnTimeout:     10 * time.Second,
		MaxIdleConns:        1,
	}
	return &http.Client{Transport: transport, Timeout: 1500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

func deliverVoiceEvent(ctx context.Context, client *http.Client, event voicewire.Event) (voicewire.Receipt, error) {
	var receipt voicewire.Receipt
	body, err := json.Marshal(event)
	if err != nil {
		return receipt, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+net.JoinHostPort(voicewire.ServerName, deliveryPort)+voicewire.Path, bytes.NewReader(body))
	if err != nil {
		return receipt, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return receipt, errors.New("voice ingress delivery failed")
	}
	defer resp.Body.Close()
	const maxReceipt = 512
	contents, err := io.ReadAll(io.LimitReader(resp.Body, maxReceipt+1))
	if err != nil || len(contents) > maxReceipt || resp.StatusCode != http.StatusOK || !wirejson.Decode(contents, &receipt) ||
		receipt.ID != event.ID() || !durableOutcome(receipt.Outcome) {
		return voicewire.Receipt{}, errors.New("voice ingress did not confirm durable receipt")
	}
	return receipt, nil
}

func (s *deliverySpool) drain(ctx context.Context, client *http.Client) error {
	for ctx.Err() == nil {
		event, available := s.next()
		if !available {
			select {
			case <-ctx.Done():
			case <-s.wakeup:
			}
			continue
		}
		receipt, err := deliverVoiceEvent(ctx, client, event)
		if err == nil {
			if err := s.acknowledge(receipt); err != nil {
				return err
			}
			continue
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
		case <-s.wakeup:
		case <-timer.C:
		}
		timer.Stop()
	}
	return nil
}
