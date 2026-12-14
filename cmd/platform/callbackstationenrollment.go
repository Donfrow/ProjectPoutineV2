package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	callbackStationEnrollmentPath        = "/internal/voice/v1/callback-station/enrollment/prepare"
	callbackStationEnrollmentLookupPath  = "/internal/voice/v1/callback-station/enrollment/lookup"
	callbackStationEnrollmentPromotePath = "/internal/voice/v1/callback-station/enrollment/promote"
	callbackStationEnrollmentName        = "callback-station-enrollment.projectpoutine-v2.internal"
	callbackStationEnrollmentRole        = "v2_callback_enrollment_executor_qa"
)

type callbackStationEnrollmentLookup struct {
	Tenant      string `json:"tenant"`
	Generation  string `json:"generation"`
	Pod         string `json:"pod"`
	Core        string `json:"core"`
	AdapterBoot string `json:"adapterBoot"`
}

type callbackStationEnrollmentRequest struct {
	Tenant      string `json:"tenant"`
	Attempt     string `json:"attempt"`
	Request     string `json:"request"`
	Generation  string `json:"generation"`
	Pod         string `json:"pod"`
	Core        string `json:"core"`
	AdapterBoot string `json:"adapterBoot"`
}

func (input callbackStationEnrollmentRequest) valid() bool {
	return voicewire.IsUUID(input.Tenant) && voicewire.IsUUID(input.Attempt) && voicewire.IsUUID(input.Request) &&
		voicewire.IsUUID(input.Generation) && voicewire.IsUUID(input.Pod) && voicewire.IsUUID(input.Core) &&
		voicewire.IsUUID(input.AdapterBoot)
}

type callbackStationEnrollmentTransport struct {
	db             *sql.DB
	clientCA       *x509.Certificate
	leaf           [sha256.Size]byte
	tenant         string
	generation     string
	allowPromotion bool
	role           string
}

func (transport *callbackStationEnrollmentTransport) executorRole() string {
	if transport.role != "" {
		return transport.role
	}
	return callbackStationEnrollmentRole
}

func (transport *callbackStationEnrollmentTransport) verifyConnection(state tls.ConnectionState) error {
	denied := errors.New("callback Station enrollment client identity is invalid")
	leaf := callbackStationVerifiedLeaf(&state, callbackStationEnrollmentName)
	if transport.clientCA == nil || len(transport.clientCA.Raw) == 0 || leaf == nil || leaf.IsCA ||
		len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth ||
		len(leaf.UnknownExtKeyUsage) != 0 || sha256.Sum256(leaf.Raw) != transport.leaf {
		return denied
	}
	for _, chain := range state.VerifiedChains {
		if len(chain) < 2 || chain[len(chain)-1] == nil ||
			!bytes.Equal(chain[len(chain)-1].Raw, transport.clientCA.Raw) {
			return denied
		}
	}
	return nil
}

func (transport *callbackStationEnrollmentTransport) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if transport.db == nil || r.TLS == nil || transport.verifyConnection(*r.TLS) != nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	path := r.URL.EscapedPath()
	if path != callbackStationEnrollmentPath &&
		(!transport.allowPromotion || (path != callbackStationEnrollmentLookupPath && path != callbackStationEnrollmentPromotePath)) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if path == callbackStationEnrollmentLookupPath {
		transport.lookup(w, r)
		return
	}
	var input callbackStationEnrollmentRequest
	if readBoundedCallbackStationServiceRequest(w, r, path, &input, 1024) == nil {
		return
	}
	if !input.valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if input.Tenant != transport.tenant || input.Generation != transport.generation {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, transport.db, transport.executorRole())
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	var outcome string
	query := `SELECT outcome FROM v2_voice.pilot_prepare_callback_station_enrollment($1,$2,$3,$4,$5,$6,$7,$8)`
	firstOutcome := "stored"
	if path == callbackStationEnrollmentPromotePath {
		query = `SELECT outcome FROM v2_voice.pilot_promote_callback_station_enrollment($1,$2,$3,$4,$5,$6,$7,$8)`
		firstOutcome = "promoted"
	}
	err = tx.QueryRowContext(ctx, query,
		transport.leaf[:], input.Tenant, input.Attempt, input.Request, input.Generation, input.Pod, input.Core, input.AdapterBoot).Scan(&outcome)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if err != nil || (outcome != firstOutcome && outcome != "replayed") || tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, struct {
		Outcome string `json:"outcome"`
	}{Outcome: outcome})
}

func (transport *callbackStationEnrollmentTransport) lookup(w http.ResponseWriter, r *http.Request) {
	var input callbackStationEnrollmentLookup
	if readBoundedCallbackStationServiceRequest(w, r, callbackStationEnrollmentLookupPath, &input, 1024) == nil {
		return
	}
	if !voicewire.IsUUID(input.Tenant) || !voicewire.IsUUID(input.Generation) || !voicewire.IsUUID(input.Pod) ||
		!voicewire.IsUUID(input.Core) || !voicewire.IsUUID(input.AdapterBoot) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if input.Tenant != transport.tenant || input.Generation != transport.generation {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	tx, err := beginCallbackStationServiceTransaction(ctx, transport.db, transport.executorRole())
	if err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	defer tx.Rollback()
	var attempt string
	err = tx.QueryRowContext(ctx, `SELECT attempt_id FROM v2_voice.pilot_lookup_callback_station_enrollment($1,$2,$3,$4,$5,$6)`,
		transport.leaf[:], input.Tenant, input.Generation, input.Pod, input.Core, input.AdapterBoot).Scan(&attempt)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if err != nil || !voicewire.IsUUID(attempt) || tx.Commit() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	write(w, http.StatusOK, struct {
		Attempt string `json:"attempt"`
	}{Attempt: attempt})
}
