package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const voiceTLSDirectory = "/voice-receiver-tls"

func (app *application) voiceClientRoots(recipient *callbackRecipientActivation) (*x509.CertPool, error) {
	ca, err := os.ReadFile(voiceTLSDirectory + "/ca.crt")
	if err != nil {
		return nil, errors.New("voice client trust root is unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("voice client trust root is invalid")
	}
	var dedicated []*x509.Certificate
	if end := app.callbackPhysicalEndTransport; end != nil {
		if err := end.addClientCA(roots, ca); err != nil {
			return nil, err
		}
		dedicated = append(dedicated, end.clientCA)
	}
	if terminal := app.callbackPhysicalTerminalTransport; terminal != nil {
		if err := terminal.addClientCA(roots, ca, app.callbackPhysicalEndTransport); err != nil {
			return nil, err
		}
		dedicated = append(dedicated, terminal.clientCA)
	}
	if enrollment := app.callbackStationEnrollment; enrollment != nil {
		if err := enrollment.addInstalledClientCA(roots, ca, dedicated...); err != nil {
			return nil, err
		}
		dedicated = append(dedicated, enrollment.clientCA)
	}
	if park := app.callbackPhysicalParkTransport; park != nil {
		if err := park.addClientCA(roots, ca, dedicated...); err != nil {
			return nil, err
		}
		dedicated = append(dedicated, park.clientCA)
	}
	if delivery := app.callbackPhysicalDeliveryTransport; delivery != nil {
		if err := delivery.addClientCA(roots, ca, dedicated...); err != nil {
			return nil, err
		}
		dedicated = append(dedicated, delivery.clientCA)
	}
	if recipient != nil {
		if err := recipient.addClientCA(roots, ca, dedicated...); err != nil {
			return nil, err
		}
		dedicated = append(dedicated, recipient.clientCA)
	}
	if connected := app.callbackPhysicalConnectedTransport; connected != nil {
		if err := connected.addClientCA(roots, ca, dedicated...); err != nil {
			return nil, err
		}
		dedicated = append(dedicated, connected.clientCA)
	}
	if link := app.callbackBrowserLink; link != nil && link.activation != nil && link.activation.clientCA != nil {
		if err := addCallbackStationClientCA(roots, link.activation.clientCA, ca, dedicated); err != nil {
			return nil, err
		}
		dedicated = append(dedicated, link.activation.clientCA)
	}
	if station := app.callbackStation; station != nil && station.activation != nil && station.activation.clientCA != nil {
		if err := addCallbackStationClientCA(roots, station.activation.clientCA, ca, dedicated); err != nil {
			return nil, err
		}
		dedicated = append(dedicated, station.activation.clientCA)
	}
	if reports := app.callbackNoAnswerReceipts; reports != nil {
		if err := addCallbackStationClientCA(roots, reports.clientCA, ca, dedicated); err != nil {
			return nil, err
		}
	}
	return roots, nil
}

func serveVoice(ctx context.Context, app *application) (<-chan struct{}, error) {
	roots, err := app.voiceClientRoots(app.callbackRecipientActivation)
	if err != nil {
		return nil, err
	}
	keypair, err := tls.LoadX509KeyPair(voiceTLSDirectory+"/tls.crt", voiceTLSDirectory+"/tls.key")
	if err != nil {
		return nil, errors.New("voice receiver identity is unavailable")
	}
	listener, err := net.Listen("tcp", ":9443")
	if err != nil {
		return nil, errors.New("voice receiver could not bind")
	}
	server := &http.Server{
		Handler: app.voiceIngressHandler(), ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 4 * time.Second,
		WriteTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 4 << 10,
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{keypair},
			ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots,
			VerifyConnection: app.verifyPrivateVoiceTLS,
		},
	}
	go app.voice.Run(ctx)
	go app.browser.sweep(ctx)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
		}
	}()
	go func() {
		if err := server.ServeTLS(listener, "", ""); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal("voice receiver stopped")
		}
	}()
	return drained, nil
}

func (app *application) voiceIngressHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+voicewire.Path, voiceEventHandler(app.voice))
	mux.HandleFunc("POST "+voicewire.RegistrationsPath, registrationHandler(app.voice))
	mux.HandleFunc("POST "+voicewire.MonitorPath, app.monitorIngress)
	mux.HandleFunc("POST /internal/voice/v1/position", app.ivrPosition)
	mux.HandleFunc("POST "+voicewire.ClaimPath, voiceClaimHandler(app.voice))
	mux.HandleFunc("POST "+voicewire.EndClaimPath, voiceEndClaimHandler(app.voice))
	mux.HandleFunc("POST "+voicewire.TransferClaimPath, transferClaimHandler(app.voice))
	mux.HandleFunc("POST "+voicewire.HoldClaimPath, holdClaimHandler(app.voice))
	app.recordingIngress(mux)
	mux.HandleFunc("POST "+voicewire.WorkflowClaimPath, workflowEffectClaimHandler(app.voice))
	mux.HandleFunc("POST "+voicewire.VoicemailUploadPath, voicemailUploadHandler(app.voice))
	app.privateReturnRoutes(mux)
	for _, path := range []string{voicewire.BrowserClaimPath, voicewire.BrowserResultPath, voicewire.BrowserLeasePath} {
		mux.HandleFunc("POST "+path, app.browserSidecar(path))
	}
	for _, path := range []string{voicewire.BrowserRecoveryLostPath, voicewire.BrowserRecoveryClaimPath,
		voicewire.BrowserRecoveryResultPath, voicewire.BrowserRecoveryAttachPath} {
		mux.HandleFunc("POST "+path, app.browserRecoverySidecar(path))
	}
	return app.privateVoiceHandler(mux)
}

func (app *application) privateVoiceHandler(mux http.Handler) http.Handler {
	var handler http.Handler = voiceRoleHandler(mux)
	if app.callbackStation != nil {
		handler = app.callbackStation.privateHandler(handler)
	}
	if app.callbackBrowserLink != nil {
		handler = app.callbackBrowserLink.privateHandler(handler)
	}
	if app.callbackRecipientEligibility != nil {
		handler = app.callbackRecipientEligibility.privateHandler(handler)
	}
	if app.callbackCustodyTransfer != nil {
		handler = app.callbackCustodyTransfer.privateHandler(handler)
	}
	if app.callbackPhysicalEndTransport != nil {
		handler = app.callbackPhysicalEndTransport.privateHandler(handler)
	}
	if app.callbackPhysicalTerminalTransport != nil {
		handler = app.callbackPhysicalTerminalTransport.privateHandler(handler)
	}
	if app.callbackStationEnrollment != nil {
		handler = app.callbackStationEnrollment.privateHandler(handler)
	}
	if app.callbackPhysicalParkTransport != nil {
		handler = app.callbackPhysicalParkTransport.privateHandler(handler)
	}
	if app.callbackPhysicalDeliveryTransport != nil {
		handler = app.callbackPhysicalDeliveryTransport.privateHandler(handler)
	}
	if app.callbackRecipientActivation != nil {
		handler = app.callbackRecipientActivation.privateHandler(handler)
	}
	if app.callbackPhysicalConnectedTransport != nil {
		handler = app.callbackPhysicalConnectedTransport.privateHandler(handler)
	}
	if app.callbackNoAnswerReceipts != nil {
		handler = app.callbackNoAnswerReceipts.privateHandler(handler)
	}
	return handler
}

func (app *application) verifyPrivateVoiceTLS(state tls.ConnectionState) error {
	if reports := app.callbackNoAnswerReceipts; reports != nil {
		lane, belongs := reports.clientLane(&state)
		if belongs {
			if lane >= 0 {
				return nil
			}
			return errors.New("callback no-answer witness has the wrong trust root or purpose")
		}
	}
	if belongs, err := app.verifyDedicatedCallbackStationClient(state); belongs {
		return err
	}
	if connected := app.callbackPhysicalConnectedTransport; connected != nil {
		allowed, belongs := connected.privateClient(&state)
		if belongs {
			if allowed {
				return nil
			}
			return errors.New("physical callback connected broker client has the wrong trust root or purpose")
		}
	}
	if recipient := app.callbackRecipientActivation; recipient != nil {
		index, belongs := recipient.clientLane(&state)
		if belongs {
			if index >= 0 {
				return nil
			}
			return errors.New("callback recipient client does not match its installed activation identity")
		}
	}
	if delivery := app.callbackPhysicalDeliveryTransport; delivery != nil {
		index, belongs := delivery.clientLane(&state)
		if belongs {
			if index >= 0 {
				return nil
			}
			return errors.New("physical callback delivery client identity has the wrong trust root or purpose")
		}
	}
	if park := app.callbackPhysicalParkTransport; park != nil {
		verified, belongs := park.privateClient(&state)
		if belongs {
			if verified {
				return nil
			}
			return errors.New("physical callback Park client identity has the wrong trust root or purpose")
		}
	}
	if enrollment := app.callbackStationEnrollment; enrollment != nil && enrollment.matchesClient(&state) {
		return enrollment.verifyConnection(state)
	}
	if transport := app.callbackPhysicalTerminalTransport; transport != nil {
		path, belongs := transport.clientPath(&state)
		if belongs {
			if path != "" {
				return nil
			}
			return errors.New("physical callback terminal client identity has the wrong trust root or purpose")
		}
	}
	if transport := app.callbackPhysicalEndTransport; transport != nil {
		end, legacy := transport.clientChains(&state)
		worker := callbackPhysicalEndLeaf(&state) != nil
		if end || worker {
			if end && !legacy && worker {
				return nil
			}
			return errors.New("physical callback End client identity has the wrong trust root or role")
		}
	}
	if link := app.callbackBrowserLink; link != nil && callbackStationVerifiedLeaf(&state, voicewire.CallbackBrowserLinkAdapterName) != nil {
		if link.activation == nil || link.activation.verifyAdapter(&state) {
			return nil
		}
		return errors.New("callback Browser adapter does not match its installed activation identity")
	}
	if station := app.callbackStation; station != nil && station.activation != nil {
		allowed, belongs := station.activation.verifyStationTLS(state)
		if belongs {
			if allowed {
				return nil
			}
			return errors.New("callback Station client does not match its installed activation identity")
		}
	}
	if app.callbackRecipientEligibility != nil &&
		(callbackStationVerifiedLeaf(&state, voicewire.CallbackStationParkWitnessName) != nil ||
			callbackStationVerifiedLeaf(&state, voicewire.CallbackRecipientEligibilityName) != nil) {
		return nil
	}
	if custody := app.callbackCustodyTransfer; custody != nil {
		if custody.witness != nil && callbackStationVerifiedLeaf(&state, voicewire.CallbackCustodyWitnessName) != nil ||
			custody.transfer != nil && callbackStationVerifiedLeaf(&state, voicewire.CallbackCustodyTransferName) != nil ||
			custody.physicalWitness != nil && callbackStationVerifiedLeaf(&state, voicewire.CallbackPhysicalCustodyWitnessName) != nil ||
			custody.physicalTransfer != nil && callbackStationVerifiedLeaf(&state, voicewire.CallbackPhysicalCustodyTransferName) != nil {
			return nil
		}
	}
	return voiceTLSVerify(state, app.callbackStation != nil)
}

func voiceTLSVerify(state tls.ConnectionState, stationEnabled bool) error {
	invalid := errors.New("private voice client identity is invalid")
	if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 || state.PeerCertificates[0] == nil {
		return invalid
	}
	names := state.PeerCertificates[0].DNSNames
	if len(names) != 1 {
		return invalid
	}
	switch names[0] {
	case voicewire.SwitchName, voicewire.BrowserName:
		return nil
	case callbackStationServiceExecutorName, callbackStationServiceWitnessName:
		if stationEnabled && callbackStationVerifiedLeaf(&state, names[0]) != nil {
			return nil
		}
	}
	return invalid
}

func voiceRoleHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 || len(r.TLS.PeerCertificates[0].DNSNames) != 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		name := r.TLS.PeerCertificates[0].DNSNames[0]
		expected := voicewire.SwitchName
		if strings.HasPrefix(r.URL.Path, "/internal/voice/v1/browser/") {
			expected = voicewire.BrowserName
		}
		if name != expected {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (app *application) ivrPosition(w http.ResponseWriter, r *http.Request) {
	var leg routing.PositionLeg
	if !voiceRequest(w, r, "/internal/voice/v1/position", &leg) {
		return
	}
	result, err := app.router.IVRPosition(r.Context(), leg)
	switch {
	case errors.Is(err, routing.ErrNotFound):
		w.WriteHeader(http.StatusNotFound)
	case err != nil:
		w.WriteHeader(http.StatusServiceUnavailable)
	default:
		write(w, http.StatusOK, result)
	}
}

func voiceEventHandler(store *voice.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var event voicewire.Event
		if !voiceRequest(w, r, voicewire.Path, &event) {
			return
		}
		if !event.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		receipt, err := store.Receive(ctx, event)
		switch {
		case errors.Is(err, voice.ErrUnknownBinding):
			w.WriteHeader(http.StatusNotFound)
		case err != nil:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			if receipt.Outcome == "conflict" {
				log.Printf("local voice event conflict id=%s", receipt.ID)
			}
			write(w, http.StatusOK, receipt)
		}
	}
}

func voiceClaimHandler(store *voice.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var claim voicewire.Claim
		if !voiceRequest(w, r, voicewire.ClaimPath, &claim) {
			return
		}
		if !claim.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		command, err := store.Claim(ctx, claim)
		switch {
		case errors.Is(err, voice.ErrUnknownBinding):
			w.WriteHeader(http.StatusNotFound)
		case err != nil:
			w.WriteHeader(http.StatusServiceUnavailable)
		case command.Attempt == "":
			w.WriteHeader(http.StatusNoContent)
		default:
			write(w, http.StatusOK, command)
		}
	}
}

func voiceEndClaimHandler(store *voice.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var claim voicewire.Claim
		if !voiceRequest(w, r, voicewire.EndClaimPath, &claim) {
			return
		}
		if !claim.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		command, err := store.ClaimEnd(ctx, claim)
		switch {
		case errors.Is(err, voice.ErrUnknownBinding):
			w.WriteHeader(http.StatusNotFound)
		case err != nil:
			w.WriteHeader(http.StatusServiceUnavailable)
		case command.Request == "":
			w.WriteHeader(http.StatusNoContent)
		default:
			write(w, http.StatusOK, command)
		}
	}
}

func voiceRequest(w http.ResponseWriter, r *http.Request, path string, destination any) bool {
	w.Header().Set("Cache-Control", "no-store")
	if (r.Host != voicewire.ServerName && r.Host != voicewire.ServerName+":9443") ||
		r.URL.EscapedPath() != path || r.URL.RawQuery != "" || r.URL.ForceQuery {
		w.WriteHeader(http.StatusNotFound)
		return false
	}
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return false
	}
	limit := int64(2048)
	if path == voicewire.RegistrationsPath {
		limit = 192 << 10
	}
	if path == "/internal/voice/v1/recordings" {
		limit = 1 << 20
	}
	if path == voicewire.BrowserResultPath || path == voicewire.BrowserRecoveryResultPath {
		limit = 16 << 10
	}
	if path == voicewire.VoicemailUploadPath {
		limit = 36 << 10
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || !utf8.Valid(body) || !wirejson.Decode(body, destination) {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	return true
}

func (app *application) voiceAnswer(w http.ResponseWriter, r *http.Request, session identity.Session) {
	if app.voice == nil {
		writeError(w, errAccess)
		return
	}
	var input struct {
		ID          string `json:"id"`
		Revision    int64  `json:"revision"`
		StationCode string `json:"stationCode"`
	}
	if !decodeBounded(w, r, &input, 1024) {
		return
	}
	digest, valid := voicewire.StationDigest(input.StationCode)
	if !valid || !ids(input.ID) || input.Revision < 1 {
		writeError(w, errInput)
		return
	}
	if err := app.voice.Answer(r.Context(), session.TenantID, session.UserID, input.ID, input.Revision, digest); err != nil {
		writeError(w, err)
		return
	}
	app.writeVoiceAgentSnapshot(w, r, session)
}

func (app *application) voiceEnd(w http.ResponseWriter, r *http.Request, session identity.Session) {
	if app.voice == nil {
		writeError(w, errAccess)
		return
	}
	var input struct {
		SurveyConsent bool   `json:"surveyConsent"`
		ID            string `json:"id"`
		Revision      int64  `json:"revision"`
		RequestID     string `json:"requestId"`
	}
	if !decodeBounded(w, r, &input, 1024) {
		return
	}
	if !ids(input.ID) || !voicewire.IsUUID(input.RequestID) || input.Revision < 1 {
		writeError(w, errInput)
		return
	}
	if err := app.voice.EndWithSurvey(r.Context(), session.TenantID, session.UserID, input.ID, input.Revision, input.RequestID, input.SurveyConsent); err != nil {
		writeError(w, err)
		return
	}
	app.writeVoiceAgentSnapshot(w, r, session)
}

func (app *application) writeVoiceAgentSnapshot(w http.ResponseWriter, r *http.Request, session identity.Session) {
	snapshot, err := app.router.Agent(r.Context(), session.TenantID, session.UserID)
	if err != nil {
		writeError(w, err)
		return
	}
	app.writeAgentTransferSnapshot(w, r, session, snapshot)
}
