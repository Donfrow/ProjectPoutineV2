package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/pion/webrtc/v4"
	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/localsip"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	callbackStationActorUID   = 65534
	callbackStationConfigUID  = 65532
	callbackStationConfigGID  = 65532
	callbackStationPlanDir    = "/station-sip-plan"
	callbackStationTLSDir     = "/station-browser-adapter-tls"
	protectedCallbackRTPPort  = 5080
	callbackStationReadyLimit = 5 * time.Second
)

type callbackStationPlan struct {
	Nonce          string    `json:"nonce"`
	Tenant         string    `json:"tenant"`
	Attempt        string    `json:"attempt"`
	Runtime        string    `json:"runtime"`
	Request        string    `json:"request"`
	Grant          string    `json:"grant"`
	AdapterBoot    string    `json:"adapterBoot"`
	Revision       int64     `json:"revision"`
	TokenDigest    string    `json:"tokenDigest"`
	Deadline       time.Time `json:"deadline"`
	ConnectedLease bool      `json:"connectedLease,omitempty"`
	SwitchCore     string    `json:"switchCore,omitempty"`
}

func (plan callbackStationPlan) scope() voicewire.CallbackBrowserLinkScope {
	return voicewire.CallbackBrowserLinkScope{
		Tenant: plan.Tenant, Attempt: plan.Attempt, Runtime: plan.Runtime, Request: plan.Request,
		Grant: plan.Grant, AdapterBoot: plan.AdapterBoot, Revision: plan.Revision,
	}
}

func (plan callbackStationPlan) handoff() stationrelay.HandoffScope {
	return stationrelay.HandoffScope{
		Nonce: plan.Nonce, Attempt: plan.Attempt, Generation: plan.AdapterBoot, TokenDigest: plan.TokenDigest, Deadline: plan.Deadline,
	}
}

func runCallbackStation(ctx context.Context) error {
	if os.Geteuid() != callbackStationActorUID {
		return errors.New("protected callback browser media requires its dedicated Unix identity")
	}
	plan, err := readCallbackStationPlan()
	if err != nil {
		return err
	}
	noAnswerClose, err := callbackStationNoAnswerMode(os.Getenv("V2_CALLBACK_STATION_NO_ANSWER_CLOSE"), plan)
	if err != nil {
		return err
	}
	return runStationMedia(ctx, plan, noAnswerClose, false)
}

func runPrivateStation(ctx context.Context) error {
	scope := voicewire.PrivatePlanRequest{Tenant: os.Getenv("V2_CALLBACK_PRIVATE_TENANT"), Runtime: os.Getenv("V2_CALLBACK_PRIVATE_RUNTIME")}
	if os.Geteuid() != callbackStationActorUID || !voicewire.IsUUID(scope.Tenant) || !voicewire.IsUUID(scope.Runtime) || os.Getenv("V2_CALLBACK_STATION_NO_ANSWER_CLOSE") != "" {
		return errors.New("private browser station scope is invalid")
	}
	client, err := stationClient(true)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	failures := 0
	tick := time.NewTicker(voicewire.PlanPollDelay(0))
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		var result voicewire.PrivateBrowserPlan
		status, e := postCallbackStationLink(ctx, client, voicewire.PrivateBrowserPlanPath, scope, &result)
		if errors.Is(e, voicewire.ErrPlanUnavailable) || voicewire.PlanUnavailable(status) {
			failures = min(failures+1, 5)
			tick.Reset(voicewire.PlanPollDelay(failures))
			continue
		}
		if failures > 0 {
			failures = 0
			tick.Reset(voicewire.PlanPollDelay(0))
		}
		if e == nil && status == http.StatusNoContent {
			continue
		}
		s := result.Browser
		if e != nil || status != http.StatusOK || !s.Valid() || s.Tenant != scope.Tenant || s.Runtime != scope.Runtime || !callbackStationToken(result.Digest) || !callbackStationClock(result.Deadline) {
			return errors.New("private browser station poll failed")
		}
		plan := callbackStationPlan{Tenant: s.Tenant, Attempt: s.Attempt, Runtime: s.Runtime, Request: s.Request, Grant: s.Grant, AdapterBoot: s.AdapterBoot, Revision: s.Revision, Nonce: s.Grant, TokenDigest: result.Digest, Deadline: result.Deadline, ConnectedLease: true}
		if runStationMedia(ctx, plan, false, true) != nil {
			return errors.New("private browser station stopped")
		}
	}
}

func runStationMedia(ctx context.Context, plan callbackStationPlan, noAnswerClose, private bool) error {
	now := time.Now()
	remaining := plan.Deadline.Sub(now)
	if remaining <= 0 || remaining > 30*time.Second {
		return errors.New("protected callback browser media setup window is invalid")
	}
	extended := private && plan.ConnectedLease && os.Getenv("V2_CALLBACK_CONNECTED_V2") == "true"
	horizon := now.Add(remaining)
	if extended {
		horizon = horizon.Add(15 * time.Minute)
	}
	lifetime, stop := context.WithDeadline(ctx, horizon)
	defer stop()
	// Setup, including peer negotiation and the SIP ACK, never borrows connected time.
	ctx, stopAdmission := context.WithDeadline(lifetime, now.Add(remaining))
	defer stopAdmission()
	client, err := callbackStationLinkClient()
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	var mediaReporter *stationrelay.PhysicalPickupMediaReporter
	if !noAnswerClose && !private {
		mediaReporter, err = stationrelay.NewPhysicalPickupMediaReporter(stationrelay.PhysicalPickupStationMedia, os.Stdout)
		if err != nil {
			return err
		}
	}
	api, closeListener, err := peerAPI(private)
	if err != nil {
		return err
	}
	defer closeListener()
	if !private {
		if _, err := fmt.Printf("STATION_BROWSER_ADAPTER_LISTENING %s\n", plan.Nonce); err != nil {
			return err
		}
	}
	scope := plan.scope()
	offer, err := checkoutCallbackBrowser(ctx, client, scope, plan.Deadline)
	if err != nil {
		return err
	}
	media := new(stationMedia)
	peer, err := newBrowserPeer(lifetime, api, media)
	if err != nil {
		return errors.New("protected callback browser peer could not be created")
	}
	defer peer.close()
	peer.private = private
	peer.pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if mediaReporter != nil {
			fmt.Printf("STATION_BROWSER_ADAPTER_PEER %s %s\n", plan.Nonce, state)
		}
		switch state {
		case webrtc.PeerConnectionStateDisconnected, webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			stop()
		}
	})
	answer := negotiateStation(ctx, peer.pc, offer.Offer, private)
	if answer == "" {
		return errors.New("protected callback browser answer was not negotiated")
	}
	answerRequest := voicewire.CallbackBrowserLinkAnswerRequest{CallbackBrowserLinkScope: scope, Lease: offer.Lease, Answer: answer}
	if status, err := postCallbackStationLink(ctx, client, voicewire.CallbackBrowserLinkAnswer, answerRequest, nil); err != nil || status != http.StatusNoContent {
		return errors.New("protected callback browser answer was not acknowledged")
	}
	if !waitForBrowserPeer(ctx, peer.ready, func() bool { return peerStopped(peer.pc) }, nil) || !peer.ready() || ctx.Err() != nil {
		return errors.New("protected callback browser did not select its exact ICE TCP pair")
	}
	rtp, err := net.ListenUDP("udp4", localAddress(protectedCallbackRTPPort))
	if err != nil {
		return errors.New("protected callback browser could not bind its fixed RTP endpoint")
	}
	defer rtp.Close()
	lease := voicewire.CallbackBrowserLinkLeaseRequest{CallbackBrowserLinkScope: scope, Lease: offer.Lease, Ready: true}
	var ready voicewire.CallbackBrowserLinkReady
	if !peer.ready() || !readCallbackStationLease(ctx, client, lease, plan.Deadline, &ready) ||
		ready.ReadyUntil.After(time.Now().Add(callbackStationReadyLimit)) {
		return errors.New("protected callback browser readiness was not acknowledged")
	}
	setup, stopSetup := context.WithDeadline(ctx, ready.ReadyUntil)
	defer stopSetup()
	if !peer.ready() || setup.Err() != nil {
		return errors.New("protected callback browser lost ICE before handoff")
	}
	if !private {
		if _, err := fmt.Printf("STATION_BROWSER_ADAPTER_READY %s %s %s %d %d\n", plan.Nonce, plan.Attempt, plan.AdapterBoot,
			plan.Deadline.UnixMicro(), ready.ReadyUntil.UnixMicro()); err != nil {
			return err
		}
	}
	capability, err := stationrelay.ReadHandoff(setup, plan.handoff())
	if err != nil {
		if mediaReporter != nil {
			fmt.Printf("STATION_BROWSER_ADAPTER_HANDOFF_ABORT %s peer=%s setup=%v original=%v\n", plan.Nonce,
				peer.pc.ConnectionState(), setup.Err(), ctx.Err())
		}
		return fmt.Errorf("protected callback browser did not receive its one-use station handoff: %w", err)
	}
	lease.Ready = false
	var current voicewire.CallbackBrowserLinkReady
	if !peer.ready() || !readCallbackStationLease(setup, client, lease, plan.Deadline, &current) ||
		!current.ReadyUntil.Equal(ready.ReadyUntil) || !peer.ready() || setup.Err() != nil {
		return errors.New("protected callback browser lost its selected peer or exact lease before SIP")
	}
	dialog, err := localsip.NewProtectedStationDialog(plan.AdapterBoot, plan.Attempt, capability)
	if err != nil {
		return errors.New("protected callback browser could not open its fixed SIP dialog")
	}
	defer dialog.CloseProtectedStation()
	if !noAnswerClose {
		defer dialog.Cleanup(lifetime)
	}
	if !peer.ready() || setup.Err() != nil || !ready.ReadyUntil.After(time.Now()) {
		return errors.New("protected callback browser setup closed before SIP INVITE")
	}
	port, err := dialog.Establish(setup, protectedCallbackRTPPort)
	stopSetup()
	if err != nil || !peer.ready() || ctx.Err() != nil {
		return errors.New("protected callback browser did not verify its exact SIP INVITE and ACK")
	}
	if !private {
		if _, err := fmt.Printf("STATION_BROWSER_ADAPTER_ESTABLISHED %s\n", plan.Nonce); err != nil {
			return err
		}
	}
	if noAnswerClose {
		return runCallbackStationNoAnswerClose(ctx, dialog, os.Stdin, os.Stdout, plan, peer.ready)
	}
	var heartbeat *callbackStationOwnerLease
	if mediaReporter != nil || plan.ConnectedLease {
		heartbeat = &callbackStationOwnerLease{client: client, peer: peer, request: lease, nonce: plan.Nonce,
			phase:   newCallbackStationMediaPhase(time.Now(), plan.Deadline, ready.ReadyUntil, plan.ConnectedLease),
			pending: make(chan struct{}, 1)}
	}
	if private {
		plan.Nonce = "private"
		heartbeat.nonce = "private"
		heartbeat.phase.allowExtended = extended
		if extended {
			heartbeat.phase.sampled = now
		}
	}
	if err := runProtectedCallbackAudio(lifetime, dialog, rtp, port, peer, media, plan, ready.ReadyUntil, mediaReporter, heartbeat); err != nil {
		return err
	}
	if private {
		return nil
	}
	_, err = fmt.Printf("STATION_BROWSER_ADAPTER_CLOSED %s\n", plan.Nonce)
	return err
}

func runProtectedCallbackAudio(ctx context.Context, dialog *localsip.Dialog, rtp *net.UDPConn, port int, peer *browserPeer, media *stationMedia,
	plan callbackStationPlan, readyUntil time.Time, reporter *stationrelay.PhysicalPickupMediaReporter, heartbeat *callbackStationOwnerLease) error {
	sipDeadline := time.Now().Add(8 * time.Second)
	if plan.ConnectedLease {
		sipDeadline = plan.Deadline
	}
	extended := heartbeat != nil && heartbeat.phase != nil && heartbeat.phase.allowExtended
	if extended {
		sipDeadline = heartbeat.phase.ceiling()
	}
	callDeadline := sipDeadline
	sip := ctx
	if heartbeat != nil && !plan.ConnectedLease && readyUntil.Before(callDeadline) {
		callDeadline = readyUntil
	}
	if heartbeat != nil {
		if !extended && plan.Deadline.Before(sipDeadline) {
			sipDeadline = plan.Deadline
		}
		// Exact switch BYE can arrive after media authority closes. Keep only
		// the original SIP dialog's bounded teardown available in that window.
		var cancelSIP context.CancelFunc
		sip, cancelSIP = context.WithDeadline(context.WithoutCancel(ctx), sipDeadline)
		defer cancelSIP()
	}
	call, stop := context.WithDeadline(ctx, callDeadline)
	defer stop()
	var observed func(uint16, uint32, uint32, []byte, time.Time)
	var reportResult, leaseResult chan error
	if heartbeat != nil {
		if !heartbeat.check(call, "initial") {
			return errors.New("protected callback browser lost its exact continuing owner lease")
		}
		leaseResult = make(chan error, 1)
		go func() {
			leaseResult <- heartbeat.keep(call, stop)
		}()
		if plan.ConnectedLease {
			go heartbeat.phase.expire(call, func(connected bool, remaining time.Duration) {
				stop()
				fmt.Printf("STATION_BROWSER_ADAPTER_MEDIA_EXPIRED %s connected=%t remaining_ms=%d\n",
					plan.Nonce, connected, remaining.Milliseconds())
			})
		}
	}
	if reporter != nil {
		reportResult = make(chan error, 1)
		go func() {
			reportResult <- reporter.Run(call, stationrelay.PhysicalPickupMediaScope{
				Tenant: plan.Tenant, Attempt: plan.Attempt, Runtime: plan.Runtime, AdapterBoot: plan.AdapterBoot,
				Deadline: readyUntil,
			}, func(ctx context.Context) bool { return heartbeat.check(ctx, "evidence") })
		}()
		observed = func(sequence uint16, timestamp, ssrc uint32, payload []byte, arrival time.Time) {
			if call.Err() == nil && peer.pc.ConnectionState() == webrtc.PeerConnectionStateConnected {
				reporter.Observe(sequence, timestamp, ssrc, payload, arrival)
			}
		}
	}
	media.attach(peer)
	stopRTP := context.AfterFunc(call, func() {
		_ = rtp.Close()
		media.attach(nil)
		if plan.ConnectedLease {
			peer.close()
		}
	})
	defer stopRTP()
	sent, received := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(sent)
		sendPCMU(call, rtp, localAddress(port), media)
	}()
	go func() {
		defer close(received)
		receiveObservedPCMU(call, rtp, localAddress(port), media, observed)
	}()
	defer func() {
		stop()
		media.attach(nil)
		_ = rtp.Close()
		<-sent
		<-received
	}()
	if heartbeat == nil || extended {
		sip = call
	}
	await := dialog.AwaitRemoteBye
	if extended {
		await = dialog.AwaitPrivateConnectedBye
	}
	err := await(sip)
	stop()
	closed := err == nil
	if err != nil {
		err = errors.New("protected callback browser did not verify a matching switch BYE")
	}
	if heartbeat != nil {
		err = errors.Join(err, <-leaseResult)
	}
	if reporter != nil {
		reportErr := <-reportResult
		if closed && (errors.Is(reportErr, context.Canceled) || errors.Is(reportErr, context.DeadlineExceeded)) {
			// A no-sample reporter can be canceled by a real BYE, including the
			// intentional one-way qualification. It has submitted no evidence.
			reportErr = nil
		}
		err = errors.Join(err, reportErr)
	}
	return err
}

type callbackStationOwnerLease struct {
	client  *http.Client
	peer    *browserPeer
	request voicewire.CallbackBrowserLinkLeaseRequest
	nonce   string
	phase   *callbackStationMediaPhase
	pending chan struct{}
}

func (lease *callbackStationOwnerLease) check(ctx context.Context, phase string) bool {
	started := time.Now()
	check, cancel := context.WithTimeout(ctx, min(800*time.Millisecond, lease.phase.remaining(started)))
	defer cancel()
	var status int
	reject := func(reason string) bool {
		fmt.Printf("STATION_BROWSER_ADAPTER_OWNER_LEASE_ABORT %s phase=%s reason=%s http=%d peer=%s elapsed_ms=%d remaining_ms=%d\n",
			lease.nonce, phase, reason, status, lease.peer.pc.ConnectionState(), time.Since(started).Milliseconds(),
			lease.phase.remaining(time.Now()).Milliseconds())
		return false
	}
	select {
	case lease.pending <- struct{}{}:
		defer func() { <-lease.pending }()
	case <-check.Done():
		return reject("waiting_for_read")
	}
	if check.Err() != nil || lease.phase.remaining(time.Now()) <= 0 {
		return reject("cutoff")
	}
	if !lease.peer.ready() {
		return reject("peer_before_read")
	}
	var response callbackStationOwnerLeaseResponse
	status, err := postCallbackStationLink(check, lease.client, voicewire.CallbackBrowserLinkOwnerLease, lease.request, &response)
	if status == http.StatusServiceUnavailable && err == nil && check.Err() == nil && lease.peer.ready() {
		status, err = postCallbackStationLink(check, lease.client, voicewire.CallbackBrowserLinkOwnerLease, lease.request, &response)
	}
	if err != nil {
		if check.Err() != nil {
			return reject("read_deadline")
		}
		return reject("unconfirmed_response")
	}
	if status != http.StatusOK {
		return reject("denied")
	}
	if !lease.peer.ready() {
		return reject("peer_after_read")
	}
	if check.Err() != nil || !lease.phase.accept(time.Now(), response) {
		return reject("lease_scope")
	}
	if phase != "heartbeat" {
		fmt.Printf("STATION_BROWSER_ADAPTER_OWNER_LEASE_ACK %s phase=%s elapsed_ms=%d remaining_ms=%d\n",
			lease.nonce, phase, time.Since(started).Milliseconds(), lease.phase.remaining(time.Now()).Milliseconds())
	}
	return true
}

func (lease *callbackStationOwnerLease) keep(ctx context.Context, stop context.CancelFunc) error {
	tick := time.NewTicker(175 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if !lease.check(ctx, "heartbeat") && ctx.Err() == nil {
				stop()
				return errors.New("protected callback browser lost its exact continuing owner lease")
			}
		}
	}
}

func checkoutCallbackBrowser(ctx context.Context, client *http.Client, scope voicewire.CallbackBrowserLinkScope, deadline time.Time) (voicewire.CallbackBrowserLinkOffer, error) {
	poll := time.NewTicker(125 * time.Millisecond)
	defer poll.Stop()
	for ctx.Err() == nil {
		var offer voicewire.CallbackBrowserLinkOffer
		status, err := postCallbackStationLink(ctx, client, voicewire.CallbackBrowserLinkCheckout, scope, &offer)
		if err != nil {
			return voicewire.CallbackBrowserLinkOffer{}, callbackCheckoutFailure(0, err)
		}
		if status != http.StatusOK && status != http.StatusNotFound {
			return voicewire.CallbackBrowserLinkOffer{}, callbackCheckoutFailure(status, nil)
		}
		if status == http.StatusOK {
			if !callbackStationToken(offer.Lease) || !voicewire.BrowserSDP(offer.Offer, false) || !offer.Deadline.Equal(deadline) ||
				!callbackStationClock(offer.Deadline) || !deadline.After(time.Now()) || ctx.Err() != nil {
				return voicewire.CallbackBrowserLinkOffer{}, errors.New("protected callback browser received an invalid checkout")
			}
			return offer, nil
		}
		select {
		case <-ctx.Done():
		case <-poll.C:
		}
	}
	return voicewire.CallbackBrowserLinkOffer{}, errors.New("protected callback browser checkout exceeded the original cutoff")
}

func callbackCheckoutFailure(status int, err error) error {
	if err != nil {
		switch err.Error() {
		case "private callback browser request was not acknowledged":
			return errors.New("protected callback browser checkout transport failed")
		case "invalid private callback browser response", "invalid private callback browser response body",
			"noncanonical private callback browser response", "unexpected private callback browser response body":
			return errors.New("protected callback browser checkout response was invalid")
		default:
			return errors.New("protected callback browser checkout request was invalid")
		}
	}
	switch status {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusMethodNotAllowed,
		http.StatusConflict, http.StatusUnsupportedMediaType, http.StatusInternalServerError, http.StatusBadGateway,
		http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return fmt.Errorf("protected callback browser checkout returned HTTP %d", status)
	default:
		return errors.New("protected callback browser checkout returned an unexpected status")
	}
}

func readCallbackStationLease(ctx context.Context, client *http.Client, request voicewire.CallbackBrowserLinkLeaseRequest,
	deadline time.Time, result *voicewire.CallbackBrowserLinkReady) bool {
	status, err := postCallbackStationLink(ctx, client, voicewire.CallbackBrowserLinkLease, request, result)
	return err == nil && status == http.StatusOK && ctx.Err() == nil && callbackStationClock(result.Deadline) &&
		callbackStationClock(result.ReadyUntil) && result.Deadline.Equal(deadline) && !result.ReadyUntil.After(deadline) &&
		result.ReadyUntil.After(time.Now())
}

func postCallbackStationLink(ctx context.Context, client *http.Client, path string, value, result any) (int, error) {
	body, err := json.Marshal(value)
	if err != nil || len(body) > maxSignalBytes {
		return 0, errors.New("invalid private callback browser request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+voicewire.ServerName+path, bytes.NewReader(body))
	if err != nil {
		return 0, errors.New("could not construct private callback browser request")
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		if path == voicewire.PrivateBrowserPlanPath {
			return 0, voicewire.ErrPlanUnavailable
		}
		return 0, errors.New("private callback browser request was not acknowledged")
	}
	defer res.Body.Close()
	if path == voicewire.PrivateBrowserPlanPath && voicewire.PlanUnavailable(res.StatusCode) {
		return res.StatusCode, voicewire.ErrPlanUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxSignalBytes+1))
	if err != nil || len(data) > maxSignalBytes || ctx.Err() != nil || res.TLS == nil ||
		res.TLS.Version != tls.VersionTLS13 || res.TLS.ServerName != voicewire.ServerName || len(res.TLS.VerifiedChains) == 0 ||
		res.Header.Get("Content-Encoding") != "" {
		return 0, errors.New("invalid private callback browser response")
	}
	if res.StatusCode == http.StatusOK {
		if result == nil || len(res.Header.Values("Content-Type")) != 1 || res.Header.Get("Content-Type") != "application/json" ||
			!wirejson.Decode(data, result) {
			return 0, errors.New("invalid private callback browser response body")
		}
		canonical, err := json.Marshal(result)
		if err != nil || !bytes.Equal(data, append(canonical, '\n')) {
			return 0, errors.New("noncanonical private callback browser response")
		}
	} else if len(data) != 0 {
		return 0, errors.New("unexpected private callback browser response body")
	}
	return res.StatusCode, nil
}

func callbackStationToken(value string) bool {
	raw, err := hex.DecodeString(value)
	var zero [32]byte
	return err == nil && len(raw) == len(zero) && !bytes.Equal(raw, zero[:]) && hex.EncodeToString(raw) == value
}

func readCallbackStationPlan() (callbackStationPlan, error) {
	var plan callbackStationPlan
	dir, err := openCallbackStationConfig(callbackStationPlanDir)
	if err != nil {
		return plan, err
	}
	defer unix.Close(dir)
	body, err := readCallbackStationConfig(dir, "browser.json", 1536)
	if err != nil || !wirejson.Decode(body, &plan) || !voicewire.IsUUID(plan.Nonce) || !plan.scope().Valid() ||
		!callbackStationToken(plan.TokenDigest) || !callbackStationClock(plan.Deadline) {
		return plan, errors.New("invalid protected callback browser provision")
	}
	canonical, err := json.Marshal(plan)
	if err != nil || !bytes.Equal(body, canonical) {
		return plan, errors.New("noncanonical protected callback browser provision")
	}
	return plan, nil
}

func callbackStationLinkClient() (*http.Client, error) {
	return stationClient(false)
}

func stationClient(planOnly bool) (*http.Client, error) {
	dir, err := openCallbackStationConfig(callbackStationTLSDir)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	ca, errCA := readCallbackStationConfig(dir, "ca.crt", 16<<10)
	cert, errCert := readCallbackStationConfig(dir, "tls.crt", 16<<10)
	key, errKey := readCallbackStationConfig(dir, "tls.key", 16<<10)
	if errCA != nil || errCert != nil || errKey != nil {
		return nil, errors.New("private callback browser adapter credentials are unavailable")
	}
	identity, err := tls.X509KeyPair(cert, key)
	roots := x509.NewCertPool()
	if err != nil || len(identity.Certificate) == 0 || !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("private callback browser adapter credentials are invalid")
	}
	leaf, err := x509.ParseCertificate(identity.Certificate[0])
	if err != nil || len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != voicewire.CallbackBrowserLinkAdapterName ||
		len(leaf.IPAddresses) != 0 || len(leaf.EmailAddresses) != 0 || len(leaf.URIs) != 0 {
		return nil, errors.New("private callback browser adapter certificate has the wrong purpose")
	}
	if planOnly {
		return voicewire.PrivatePlanClient(identity, roots, voicewire.CallbackBrowserLinkAdapterName)
	}
	return voicewire.ConfiguredCallbackWorkerClient(identity, roots, voicewire.CallbackBrowserLinkAdapterName)
}

func openCallbackStationConfig(path string) (int, error) {
	dir, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, errors.New("protected callback browser configuration mount is unavailable")
	}
	var info unix.Stat_t
	var filesystem unix.Statfs_t
	if err := unix.Fstat(dir, &info); err != nil || info.Uid != callbackStationConfigUID || info.Gid != callbackStationConfigGID ||
		info.Mode&07777 != 02750 || unix.Fstatfs(dir, &filesystem) != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
		_ = unix.Close(dir)
		return -1, errors.New("protected callback browser configuration mount is not private and read-only")
	}
	return dir, nil
}

func readCallbackStationConfig(dir int, name string, limit int64) ([]byte, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("protected callback browser input is unavailable")
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0440 ||
		info.Uid != callbackStationConfigUID || info.Gid != callbackStationConfigGID || info.Nlink != 1 || info.Size < 1 || info.Size > limit {
		return nil, errors.New("protected callback browser input is not a bounded private file")
	}
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(body)) != info.Size {
		return nil, errors.New("could not read exact protected callback browser input")
	}
	return body, nil
}
