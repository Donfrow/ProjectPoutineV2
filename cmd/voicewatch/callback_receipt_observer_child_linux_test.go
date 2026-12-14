//go:build linux && amd64 && callbackstationqa

package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/callbackstationqa"
	"projectpoutinev2/internal/wirejson"
)

const (
	receiptObserverDirectory = "/voice-runtime/receipt-observer"
	receiptObserverPEMLimit  = 32 << 10
)

func TestCallbackReceiptObserverChild(t *testing.T) {
	if os.Getenv("V2_CALLBACK_RECEIPT_OBSERVER_CHILD") != "1" {
		t.Skip("requires disposable callback receipt observer command pipes")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	requests := make(chan callbackstationqa.ReceiptObserverRequest, 1)
	go func() { requests <- readReceiptObserverRequest(os.Stdin) }()
	var request callbackstationqa.ReceiptObserverRequest
	select {
	case request = <-requests:
	case <-ctx.Done():
		t.Fatal("observer configuration pipe did not close")
	}
	if os.Geteuid() == 0 || !validReceiptObserverRequest(request) || !privateReceiptObserverDirectory() {
		t.Fatal("invalid disposable callback receipt observer configuration")
	}
	emit := json.NewEncoder(os.Stdout).Encode
	if err := runReceiptObserverChild(ctx, request, func(message callbackstationqa.ReceiptObserverMessage) error {
		return emit(message)
	}); err != nil {
		t.Fatal(err)
	}
}

func readReceiptObserverRequest(input io.Reader) callbackstationqa.ReceiptObserverRequest {
	reader := bufio.NewReaderSize(input, callbackstationqa.MaxReceiptObserverFrameBytes+1)
	line, err := reader.ReadSlice('\n')
	var request callbackstationqa.ReceiptObserverRequest
	if err != nil || len(line) > callbackstationqa.MaxReceiptObserverFrameBytes || !wirejson.Decode(line[:len(line)-1], &request) {
		return callbackstationqa.ReceiptObserverRequest{}
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		return callbackstationqa.ReceiptObserverRequest{}
	}
	return request
}

func validReceiptObserverRequest(request callbackstationqa.ReceiptObserverRequest) bool {
	if !request.Scope.Valid() {
		return false
	}
	switch request.Mode {
	case "capture", "replay":
		endpoint, err := netip.ParseAddrPort(request.Address)
		return err == nil && endpoint.Addr().Is4() && endpoint.Addr().IsLoopback() && endpoint.Port() != 0
	case "probe", "inspect":
		return request.Address == ""
	}
	return false
}

func privateReceiptObserverDirectory() bool {
	info, err := os.Lstat(receiptObserverDirectory)
	if err != nil || !info.IsDir() || info.Mode() != os.ModeDir|0700 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}

func runReceiptObserverChild(ctx context.Context, request callbackstationqa.ReceiptObserverRequest, emit func(callbackstationqa.ReceiptObserverMessage) error) error {
	switch request.Mode {
	case "probe":
		return probeReceiptObserverWriter(request.Scope.SwitchCore, emit)
	case "inspect":
		count, err := inspectReceiptObserverPending(request.Scope)
		if err != nil {
			return err
		}
		return emit(callbackstationqa.ReceiptObserverMessage{Kind: "inspected", Pending: count})
	}

	spool, err := openCallbackReceiptSpool(receiptObserverDirectory, request.Scope.SwitchCore)
	if err != nil {
		return errors.New("observer could not open the protected receipt spool")
	}
	defer spool.Close()
	client, err := receiptObserverTLSClient(request.Address)
	if err != nil {
		return errors.New("observer could not configure receipt mTLS")
	}
	defer client.CloseIdleConnections()
	if request.Mode == "capture" {
		if len(spool.state.Attempts) != 0 {
			return errors.New("observer capture requires a fresh receipt spool")
		}
		if err := captureReceiptObserverFacts(ctx, request.Scope, spool, emit); err != nil {
			return err
		}
	}
	if len(spool.state.Attempts) != 1 || spool.state.Attempts[0].Scope != request.Scope {
		return errors.New("observer spool lacks the exact registered scope")
	}
	if request.Mode == "replay" {
		pending, err := spool.Pending()
		if err != nil {
			return err
		}
		if err := emit(callbackstationqa.ReceiptObserverMessage{Kind: "ready", Pending: len(pending)}); err != nil {
			return err
		}
	}
	return deliverReceiptObserverFacts(ctx, spool, client, emit)
}

func captureReceiptObserverFacts(ctx context.Context, scope callbackreceipt.Scope, spool *callbackReceiptSpool, emit func(callbackstationqa.ReceiptObserverMessage) error) error {
	if err := spool.Register(scope); err != nil {
		return errors.New("observer could not register the exact receipt scope")
	}
	witness, err := callbackstationqa.OpenReceiptObserver(ctx, scope)
	if err != nil {
		return errors.New("observer could not establish the native event subscription")
	}
	defer witness.Close()
	if err := emit(callbackstationqa.ReceiptObserverMessage{Kind: "ready"}); err != nil {
		return err
	}
	count := 0
	if err := witness.Capture(ctx, func(receipt callbackreceipt.Receipt) error {
		if err := spool.Append(receipt); err != nil {
			return err
		}
		count++
		if receipt.Kind == "bridge" {
			return emit(callbackstationqa.ReceiptObserverMessage{Kind: "bridge_saved", Pending: count})
		}
		return nil
	}); err != nil {
		return errors.New("observer could not save exact native receipt evidence")
	}
	pending, err := spool.Pending()
	if err != nil || count != 3 || len(pending) != count {
		return errors.New("observer did not durably save all three native receipts")
	}
	return emit(callbackstationqa.ReceiptObserverMessage{Kind: "all_saved", Pending: count})
}

func deliverReceiptObserverFacts(ctx context.Context, spool *callbackReceiptSpool, client *http.Client, emit func(callbackstationqa.ReceiptObserverMessage) error) error {
	pending, err := spool.Pending()
	if err != nil {
		return errors.New("observer could not read pending receipts")
	}
	for index, receipt := range pending {
		ack, err := callbackreceipt.Send(ctx, client, receipt)
		if err != nil {
			return errors.New("observer receipt delivery lacked an exact positive acknowledgment")
		}
		if err := spool.Acknowledge(ack); err != nil {
			return errors.New("observer could not durably acknowledge the exact receipt")
		}
		if err := emit(callbackstationqa.ReceiptObserverMessage{Kind: "ack", Ack: ack, Pending: len(pending) - index - 1}); err != nil {
			return err
		}
	}
	return emit(callbackstationqa.ReceiptObserverMessage{Kind: "complete"})
}

func probeReceiptObserverWriter(boot string, emit func(callbackstationqa.ReceiptObserverMessage) error) error {
	if !hasObservationWriter(receiptObserverDirectory) {
		return errors.New("observer probe found no live writer")
	}
	spool, err := openCallbackReceiptSpool(receiptObserverDirectory, boot)
	if err == nil {
		_ = spool.Close()
		return errors.New("observer probe acquired a second writer")
	}
	if !hasObservationWriter(receiptObserverDirectory) {
		return errors.New("observer probe could not confirm the live writer lock")
	}
	return emit(callbackstationqa.ReceiptObserverMessage{Kind: "blocked"})
}

func inspectReceiptObserverPending(scope callbackreceipt.Scope) (int, error) {
	lockName := filepath.Join(receiptObserverDirectory, observationLockName)
	lock, err := os.OpenFile(lockName, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 0, errors.New("observer inspection could not open the existing lock")
	}
	defer lock.Close()
	info, err := lock.Stat()
	if err != nil || !privateCallbackReceiptFile(info) || syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil {
		return 0, errors.New("observer inspection requires a private unlocked spool")
	}
	state, err := readCallbackReceiptState(receiptObserverDirectory)
	if err != nil || len(state.Attempts) != 1 || state.Attempts[0].Scope != scope {
		return 0, errors.New("observer inspection lacks the exact registered scope")
	}
	count := 0
	for _, record := range state.Attempts[0].Records {
		if !record.Acknowledged {
			count++
		}
	}
	return count, nil
}

func receiptObserverTLSClient(address string) (*http.Client, error) {
	ca, err := readReceiptObserverPEM("ca.pem")
	if err != nil {
		return nil, err
	}
	cert, err := readReceiptObserverPEM("client.pem")
	if err != nil {
		return nil, err
	}
	key, err := readReceiptObserverPEM("client-key.pem")
	if err != nil {
		return nil, err
	}
	identity, err := tls.X509KeyPair(cert, key)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(ca) {
		return nil, errors.New("invalid observer TLS material")
	}
	return callbackreceipt.NewClient(address, identity, roots)
}

func readReceiptObserverPEM(name string) ([]byte, error) {
	file, err := os.OpenFile(filepath.Join(receiptObserverDirectory, name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("observer TLS file is unavailable")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !privateCallbackReceiptFile(info) {
		return nil, errors.New("observer TLS file must be private")
	}
	data, err := io.ReadAll(io.LimitReader(file, receiptObserverPEMLimit+1))
	if err != nil || len(data) == 0 || len(data) > receiptObserverPEMLimit {
		return nil, errors.New("observer TLS file size is invalid")
	}
	return data, nil
}
