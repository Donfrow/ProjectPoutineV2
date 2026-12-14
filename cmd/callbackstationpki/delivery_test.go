package main

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestGenerateDelivery(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	ingress, serverPin := testIngress(t, now, voicewire.ServerName)
	var input ingressIdentity
	if err := json.Unmarshal(ingress, &input); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run([]string{"delivery"}, bytes.NewReader(ingress), &out, now); err != nil {
		t.Fatal(err)
	}
	var result deliveryIdentities
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ServerSHA256 != serverPin {
		t.Fatal("delivery bundles have the wrong ingress pin")
	}
	want := map[string]map[string]string{
		"recipient": {
			"checkpoint": voicewire.CallbackStationParkWitnessName, "eligibility": voicewire.CallbackRecipientEligibilityName,
			"custodyWitness": voicewire.CallbackPhysicalCustodyWitnessName, "physicalTransfer": voicewire.CallbackPhysicalCustodyTransferName,
		},
		"delivery": {
			"bridge": voicewire.CallbackPhysicalBridgeGrantName, "native": voicewire.CallbackPhysicalPickupNativeName,
			"station": voicewire.CallbackPhysicalPickupStationName, "recipient": voicewire.CallbackPhysicalPickupRecipientName,
			"project": voicewire.CallbackPhysicalPickupProjectName,
		},
		"park":      {"proof": voicewire.CallbackPhysicalParkProofName},
		"connected": {"broker": voicewire.CallbackPhysicalConnectedBrokerName},
		"end":       {"worker": voicewire.CallbackPhysicalEndWorkerName},
		"terminal":  {"reporter": voicewire.CallbackPhysicalTerminalPairName, "projector": voicewire.CallbackPhysicalWrapName},
	}
	if len(result.Groups) != len(want) {
		t.Fatalf("got %d delivery groups, want %d", len(result.Groups), len(want))
	}
	roots := make(map[string]*x509.Certificate, len(want))
	keys := make(map[string]string)
	checkKey := func(t *testing.T, cert *x509.Certificate, identity string) {
		t.Helper()
		key := string(cert.RawSubjectPublicKeyInfo)
		if prior := keys[key]; prior != "" {
			t.Fatalf("%s reused the key of %s", identity, prior)
		}
		keys[key] = identity
	}
	for group := range want {
		root := testPublicCA(t, result.Groups[group].Issuer)
		checkKey(t, root, group+" issuer")
		roots[group] = root
	}
	for name, purposes := range want {
		t.Run(name, func(t *testing.T) {
			group := result.Groups[name]
			if len(group.Identities) != len(purposes) {
				t.Fatalf("got %d identities, want %d", len(group.Identities), len(purposes))
			}
			for identity, purpose := range purposes {
				t.Run(identity, func(t *testing.T) {
					leaf := testWorkerLeaf(t, group.Identities[identity], purpose, input.CA)
					checkKey(t, leaf, purpose)
					for rootName, root := range roots {
						err := verifyLeaf(leaf, root, now, x509.ExtKeyUsageClientAuth)
						if (err == nil) != (rootName == name) {
							t.Fatalf("unexpected validation of %s under the %s root: %v", purpose, rootName, err)
						}
					}
					if err := verifyLeaf(leaf, roots[name], now, x509.ExtKeyUsageServerAuth); err == nil {
						t.Fatal("worker certificate was accepted for server authentication")
					}
				})
			}
		})
	}
}
