package main

import (
	"net/http"

	"projectpoutinev2/internal/voicewire"
)

const (
	callbackStationServicePairPath = voicewire.CallbackStationPairPath
	callbackStationServicePairProc = "v2_voice.record_callback_station_pair(bytea,uuid,uuid,uuid,uuid,uuid,uuid,uuid,timestamptz,bigint,timestamptz,bigint,timestamptz,bytea)"
)

type callbackStationServicePair = voicewire.CallbackStationPair
type callbackStationServicePairFact = voicewire.CallbackStationPairFact

func (service *callbackStationService) evidencePair(w http.ResponseWriter, r *http.Request, fingerprint [32]byte) {
	var input callbackStationServicePair
	body := readCallbackStationServiceRequest(w, r, callbackStationServicePairPath, &input)
	if body == nil {
		return
	}
	if !input.Valid() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if service.activation != nil && !service.activation.allowsScope(input.Tenant, input.Runtime) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	service.recordEvidence(w, r, body,
		`SELECT outcome,digest,recorded_at FROM v2_voice.record_callback_station_pair($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		fingerprint[:], input.Tenant, input.Attempt, input.Runtime, input.SwitchCore, input.AdapterBoot, input.ObservationID,
		input.Leg, input.CommitAt, input.Park.Sequence, input.Park.RawAt, input.Terminal.Sequence, input.Terminal.RawAt, body)
}
