package voicewire

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net/http"
	"net/netip"
	"os"
)

const (
	callbackWorkerIngressEnv         = "V2_CALLBACK_WORKER_INGRESS"
	callbackWorkerServerPinEnv       = "V2_CALLBACK_WORKER_SERVER_SHA256"
	CallbackPhysicalTerminalPairName = "callback-physical-terminal-reporter.projectpoutine-v2.internal"
	CallbackPhysicalTerminalPairPath = "/internal/voice/v1/callback-recipient/physical-terminal-pair"
)

// ConfiguredCallbackWorkerClient applies the installed direct endpoint only
// when both parts are provisioned. The caller declares its own purpose.
func ConfiguredCallbackWorkerClient(identity tls.Certificate, roots *x509.CertPool, purpose string) (*http.Client, error) {
	address, pin := os.Getenv(callbackWorkerIngressEnv), os.Getenv(callbackWorkerServerPinEnv)
	if address == "" && pin == "" {
		return NewCallbackStationPrivateClient(identity, roots)
	}
	return newCallbackWorkerClient(identity, roots, purpose, address, pin)
}

func newCallbackWorkerClient(identity tls.Certificate, roots *x509.CertPool, purpose, address, pin string) (*http.Client, error) {
	endpoint, err := netip.ParseAddrPort(address)
	if err != nil || !endpoint.Addr().Is4() || !endpoint.Addr().IsPrivate() || endpoint.Port() != 9443 || endpoint.String() != address {
		return nil, errors.New("invalid installed callback worker endpoint")
	}
	rawPin, err := hex.DecodeString(pin)
	pinBytes := [sha256.Size]byte{}
	if err != nil || len(rawPin) != len(pinBytes) || hex.EncodeToString(rawPin) != pin {
		return nil, errors.New("invalid installed callback worker server pin")
	}
	copy(pinBytes[:], rawPin)
	if pinBytes == ([sha256.Size]byte{}) {
		return nil, errors.New("invalid installed callback worker server pin")
	}
	return newPinnedCallbackWorkerClient(identity, roots, purpose, endpoint.String(), pinBytes)
}

func newPinnedCallbackWorkerClient(identity tls.Certificate, roots *x509.CertPool, purpose, address string,
	pinBytes [sha256.Size]byte) (*http.Client, error) {
	paths := callbackWorkerPaths(purpose)
	if roots == nil || len(identity.Certificate) != 1 || identity.PrivateKey == nil || len(paths) == 0 {
		return nil, errors.New("invalid installed callback worker credentials")
	}
	leaf, err := x509.ParseCertificate(identity.Certificate[0])
	if err != nil || !CallbackStationLeafHasPurpose(leaf, purpose) || leaf.IsCA || len(leaf.ExtKeyUsage) != 1 ||
		leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || len(leaf.UnknownExtKeyUsage) != 0 {
		return nil, errors.New("installed callback worker certificate does not match its purpose")
	}
	config := &tls.Config{
		MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13,
		ServerName: ServerName, RootCAs: roots, Certificates: []tls.Certificate{identity},
		NextProtos: []string{"http/1.1"},
		VerifyConnection: func(state tls.ConnectionState) error {
			return verifyCallbackWorkerServer(&state, pinBytes)
		},
	}
	return newCallbackStationHTTPClient(newCallbackStationDirectTransport(config, leaf, address, paths)), nil
}

func verifyCallbackWorkerServer(state *tls.ConnectionState, pin [sha256.Size]byte) error {
	if !verifiedStationClaimTLS(state) || !CallbackStationLeafHasPurpose(state.PeerCertificates[0], ServerName) ||
		state.PeerCertificates[0].IsCA || sha256.Sum256(state.PeerCertificates[0].Raw) != pin {
		return errors.New("installed callback worker server certificate did not match")
	}
	return nil
}

func callbackWorkerPaths(purpose string) []string {
	switch purpose {
	case CallbackStationExecutorDNS:
		return []string{CallbackStationClaimV2Path}
	case CallbackStationWitnessDNS:
		return []string{CallbackStationPairPath}
	case CallbackNoAnswerStationName:
		return []string{CallbackNoAnswerStationPath}
	case CallbackNoAnswerRecipientName:
		return []string{CallbackNoAnswerRecipientPath}
	case CallbackNoAnswerApplyName:
		return []string{CallbackNoAnswerApplyPath}
	case CallbackBrowserLinkAdapterName:
		return []string{CallbackBrowserLinkCheckout, CallbackBrowserLinkAnswer, CallbackBrowserLinkLease, CallbackBrowserLinkOwnerLease}
	case CallbackStationParkWitnessName:
		return []string{CallbackStationParkCheckpointPath}
	case CallbackRecipientEligibilityName:
		return []string{CallbackRecipientEligibilityPath}
	case CallbackPhysicalCustodyWitnessName:
		return []string{CallbackCustodyAttestationPath}
	case CallbackPhysicalCustodyTransferName:
		return []string{CallbackPhysicalCustodyTransferPath}
	case CallbackPhysicalParkProofName:
		return []string{CallbackPhysicalParkProofPath}
	case CallbackPhysicalBridgeGrantName:
		return []string{CallbackPhysicalBridgeGrantPath}
	case CallbackPhysicalPickupNativeName, CallbackPhysicalPickupStationName, CallbackPhysicalPickupRecipientName:
		return []string{CallbackPhysicalPickupEvidencePath}
	case CallbackPhysicalConnectedBrokerName:
		return []string{CallbackPhysicalConnectedClaimPath, CallbackPhysicalConnectedConfirmPath}
	case CallbackPhysicalTerminalPairName:
		return []string{CallbackPhysicalTerminalPairPath}
	default:
		return nil
	}
}
