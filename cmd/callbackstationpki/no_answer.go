package main

import (
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func generateNoAnswer(in io.Reader, out io.Writer, now time.Time) error {
	input, serverPin, err := readIngress(in, now)
	if err != nil {
		return err
	}
	issuer, err := newIssuer("Local V2 Callback No-Answer Workers", now, x509.ExtKeyUsageClientAuth)
	if err != nil {
		return fmt.Errorf("no-answer issuer: %w", err)
	}
	purposes := map[string]string{
		"station":   voicewire.CallbackNoAnswerStationName,
		"recipient": voicewire.CallbackNoAnswerRecipientName,
		"apply":     voicewire.CallbackNoAnswerApplyName,
	}
	identities := make(map[string]workerIdentity, len(purposes))
	for lane, purpose := range purposes {
		identity, err := issuer.issue(purpose, input.CA)
		if err != nil {
			return fmt.Errorf("no-answer %s identity: %w", lane, err)
		}
		identities[lane] = identity
	}
	return json.NewEncoder(out).Encode(deliveryIdentities{
		ServerSHA256: serverPin,
		Groups: map[string]deliveryIdentitiesByGroup{
			"no-answer": {Issuer: issuer.pem, Identities: identities},
		},
	})
}
