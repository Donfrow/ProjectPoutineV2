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
	"time"
	"unicode/utf8"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const voiceTLSDirectory = "/voice-receiver-tls"

func serveVoice(ctx context.Context, store *voice.Store) error {
	ca, err := os.ReadFile(voiceTLSDirectory + "/ca.crt")
	if err != nil {
		return errors.New("voice client trust root is unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		return errors.New("voice client trust root is invalid")
	}
	keypair, err := tls.LoadX509KeyPair(voiceTLSDirectory+"/tls.crt", voiceTLSDirectory+"/tls.key")
	if err != nil {
		return errors.New("voice receiver identity is unavailable")
	}
	listener, err := net.Listen("tcp", ":9443")
	if err != nil {
		return errors.New("voice receiver could not bind")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+voicewire.Path, voiceEventHandler(store))
	mux.HandleFunc("POST "+voicewire.ClaimPath, voiceClaimHandler(store))
	mux.HandleFunc("POST "+voicewire.EndClaimPath, voiceEndClaimHandler(store))
	server := &http.Server{
		Handler: mux, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 4 * time.Second,
		WriteTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 4 << 10,
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{keypair},
			ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots,
			VerifyConnection: func(state tls.ConnectionState) error {
				if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
					return errors.New("voice switch identity is invalid")
				}
				names := state.PeerCertificates[0].DNSNames
				if len(names) != 1 || names[0] != voicewire.SwitchName {
					return errors.New("voice switch identity is invalid")
				}
				return nil
			},
		},
	}
	go store.Run(ctx)
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}()
	go func() {
		if err := server.ServeTLS(listener, "", ""); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal("voice receiver stopped")
		}
	}()
	return nil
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
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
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
		ID        string `json:"id"`
		Revision  int64  `json:"revision"`
		RequestID string `json:"requestId"`
	}
	if !decodeBounded(w, r, &input, 1024) {
		return
	}
	if !ids(input.ID) || !voicewire.IsUUID(input.RequestID) || input.Revision < 1 {
		writeError(w, errInput)
		return
	}
	if err := app.voice.End(r.Context(), session.TenantID, session.UserID, input.ID, input.Revision, input.RequestID); err != nil {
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
	write(w, http.StatusOK, snapshot)
}
