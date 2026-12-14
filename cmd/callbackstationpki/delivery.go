package main

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"projectpoutinev2/internal/voicewire"
)

type deliveryIdentities struct {
	ServerSHA256 string                               `json:"serverSha256"`
	Groups       map[string]deliveryIdentitiesByGroup `json:"groups"`
}

type deliveryIdentitiesByGroup struct {
	Issuer     string                    `json:"issuer"`
	Identities map[string]workerIdentity `json:"identities"`
}

func generateDelivery(in io.Reader, out io.Writer, now time.Time) error {
	input, serverPin, err := readIngress(in, now)
	if err != nil {
		return err
	}
	profiles := []struct {
		group    string
		issuer   string
		purposes map[string]string
	}{
		{"recipient", "Local V2 Callback Recipient Workers", map[string]string{
			"checkpoint":       voicewire.CallbackStationParkWitnessName,
			"eligibility":      voicewire.CallbackRecipientEligibilityName,
			"custodyWitness":   voicewire.CallbackPhysicalCustodyWitnessName,
			"physicalTransfer": voicewire.CallbackPhysicalCustodyTransferName,
		}},
		{"delivery", "Local V2 Callback Physical Delivery Workers", map[string]string{
			"bridge":    voicewire.CallbackPhysicalBridgeGrantName,
			"native":    voicewire.CallbackPhysicalPickupNativeName,
			"station":   voicewire.CallbackPhysicalPickupStationName,
			"recipient": voicewire.CallbackPhysicalPickupRecipientName,
			"project":   voicewire.CallbackPhysicalPickupProjectName,
		}},
		{"park", "Local V2 Callback Park Worker", map[string]string{
			"proof": voicewire.CallbackPhysicalParkProofName,
		}},
		{"connected", "Local V2 Callback Connected Worker", map[string]string{
			"broker": voicewire.CallbackPhysicalConnectedBrokerName,
		}},
		{"end", "Local V2 Callback End Worker", map[string]string{
			"worker": voicewire.CallbackPhysicalEndWorkerName,
		}},
		{"terminal", "Local V2 Callback Terminal Workers", map[string]string{
			"reporter":  voicewire.CallbackPhysicalTerminalPairName,
			"projector": voicewire.CallbackPhysicalWrapName,
		}},
	}
	groups := make(map[string]deliveryIdentitiesByGroup, len(profiles))
	for _, profile := range profiles {
		issuer, err := newIssuer(profile.issuer, now)
		if err != nil {
			return fmt.Errorf("%s issuer: %w", profile.group, err)
		}
		identities := make(map[string]workerIdentity, len(profile.purposes))
		for name, purpose := range profile.purposes {
			identity, err := issuer.issue(purpose, input.CA)
			if err != nil {
				return fmt.Errorf("%s %s identity: %w", profile.group, name, err)
			}
			identities[name] = identity
		}
		groups[profile.group] = deliveryIdentitiesByGroup{Issuer: issuer.pem, Identities: identities}
	}
	return json.NewEncoder(out).Encode(deliveryIdentities{ServerSHA256: serverPin, Groups: groups})
}
