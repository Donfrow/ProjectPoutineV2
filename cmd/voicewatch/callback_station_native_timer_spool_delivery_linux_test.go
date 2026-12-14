//go:build linux && amd64 && callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"

	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/wirejson"
)

const (
	timerObserverDeliveryFile = "/voice-runtime/delivery.json"
	timerObserverTLSLimit     = 32 << 10
)

type timerObserverDeliveryConfig struct {
	Typed  string `json:"typed"`
	Legacy string `json:"legacy"`
}

func readTimerObserverDeliveryConfig() (timerObserverDeliveryConfig, error) {
	var config timerObserverDeliveryConfig
	body, err := readTimerObserverControlFile(timerObserverDeliveryFile, 512)
	if err != nil || !wirejson.Decode(body, &config) || !timerObserverDeliveryAddress(config.Typed) ||
		!timerObserverDeliveryAddress(config.Legacy) || config.Typed == config.Legacy {
		return timerObserverDeliveryConfig{}, errors.New("timer observer delivery requires exact separate loopback endpoints")
	}
	return config, nil
}

func timerObserverDeliveryAddress(value string) bool {
	addr, err := netip.ParseAddrPort(value)
	return err == nil && addr.Addr() == netip.AddrFrom4([4]byte{127, 0, 0, 1}) && addr.Port() != 0 && addr.String() == value
}

func timerObserverDeliveryClient(lane, endpoint string) (*http.Client, []byte, error) {
	ca, err := readTimerObserverControlFile("/voice-runtime/"+lane+"-ca.pem", timerObserverTLSLimit)
	if err != nil {
		return nil, nil, errors.New("timer observer lacks its scoped delivery CA")
	}
	cert, err := readTimerObserverControlFile("/voice-runtime/"+lane+"-client.pem", timerObserverTLSLimit)
	if err != nil {
		return nil, nil, errors.New("timer observer lacks its scoped delivery certificate")
	}
	key, err := readTimerObserverControlFile("/voice-runtime/"+lane+"-client-key.pem", timerObserverTLSLimit)
	if err != nil {
		return nil, nil, errors.New("timer observer lacks its scoped delivery key")
	}
	identity, err := tls.X509KeyPair(cert, key)
	roots := x509.NewCertPool()
	if err != nil || len(identity.Certificate) == 0 || !roots.AppendCertsFromPEM(ca) {
		return nil, nil, errors.New("timer observer could not load exact scoped mTLS material")
	}
	client, err := callbackreceipt.NewClient(endpoint, identity, roots)
	if err != nil {
		return nil, nil, errors.New("timer observer could not configure exact loopback mTLS delivery")
	}
	return client, identity.Certificate[0], nil
}

func sendFirstTimerObserverDelivery(ctx context.Context, peer callbackreceipt.Receipt) error {
	config, err := readTimerObserverDeliveryConfig()
	if err != nil {
		return err
	}
	client, _, err := timerObserverDeliveryClient("typed", config.Typed)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	// A positive result in this phase invalidates the controlled loss. This
	// dispatch holds the writer lock without sending A or acknowledging B.
	if ack, err := callbackreceipt.Send(ctx, client, peer); err == nil || ack != (callbackreceipt.Ack{}) {
		return errors.New("first typed delivery unexpectedly obtained an acknowledgment")
	}
	return nil
}

func replayTimerObserverDelivery(ctx context.Context, request timerObserverRequest) error {
	if _, err := os.Lstat(timerObserverESLFile); !errors.Is(err, os.ErrNotExist) {
		return errors.New("timer observer replay requires its copied ESL credential to be absent")
	}
	if _, err := readTimerInspectorSpool(); err != nil {
		return err
	}
	spool, err := openCallbackReceiptSpool(timerObserverSpoolDir, request.Scope.SwitchCore)
	if err != nil {
		return errors.New("timer observer replay could not reopen the protected journal")
	}
	defer spool.Close()
	agent, recipient, err := timerObserverPendingPair(spool, request)
	if err != nil {
		return err
	}
	config, err := readTimerObserverDeliveryConfig()
	if err != nil {
		return err
	}
	typed, typedLeaf, err := timerObserverDeliveryClient("typed", config.Typed)
	if err != nil {
		return err
	}
	defer typed.CloseIdleConnections()
	legacy, legacyLeaf, err := timerObserverDeliveryClient("legacy", config.Legacy)
	if err != nil {
		return err
	}
	defer legacy.CloseIdleConnections()
	if bytes.Equal(typedLeaf, legacyLeaf) {
		return errors.New("timer observer replay requires distinct typed and ordinary witness identities")
	}
	if err := acknowledgeTimerObserverDelivery(ctx, spool, typed, recipient, "replayed"); err != nil {
		return err
	}
	if pending, err := spool.Pending(); err != nil || len(pending) != 1 || pending[0] != agent {
		return errors.New("timer observer typed acknowledgment changed the pending Agent receipt")
	}
	if err := acknowledgeTimerObserverDelivery(ctx, spool, legacy, agent, "stored"); err != nil {
		return err
	}
	if pending, err := spool.Pending(); err != nil || len(pending) != 0 {
		return errors.New("timer observer replay did not durably remove both acknowledged receipts from pending")
	}
	state, err := readCallbackReceiptState(timerObserverSpoolDir)
	if err != nil {
		return errors.New("timer observer replay did not retain one immutable v2 attempt")
	}
	if savedAgent, savedRecipient, err := timerObserverPairInState(state, request, true); err != nil || savedAgent != agent || savedRecipient != recipient {
		return errors.New("timer observer replay did not retain both exact acknowledged receipts")
	}
	fmt.Printf("TIMER_OBSERVER_DELIVERED %s %d %s %d %s %d %s\n", request.Nonce, os.Getpid(), request.Scope.SwitchCore,
		agent.Sequence, agent.Digest(), recipient.Sequence, recipient.Digest())
	return nil
}

func acknowledgeTimerObserverDelivery(ctx context.Context, spool *callbackReceiptSpool, client *http.Client, receipt callbackreceipt.Receipt, outcome string) error {
	ack, err := callbackreceipt.Send(ctx, client, receipt)
	if err != nil || !ack.Matches(receipt) || ack.Outcome != outcome {
		return errors.New("timer observer received an unexpected or mismatched durable acknowledgment")
	}
	if err := spool.Acknowledge(ack); err != nil {
		return errors.New("timer observer could not persist its exact matching acknowledgment")
	}
	return nil
}
