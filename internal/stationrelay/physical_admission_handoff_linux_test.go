package stationrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestPhysicalAdmissionGrantHandoff(t *testing.T) {
	path, uid, gid := stationRelayTestDir(t)
	dir, err := openControlDir(path, uid, gid)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	listener, err := listenHandoff(dir, uid, gid)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	defer unix.Unlinkat(dir, socketName, 0)
	provision, grant, _, _ := physicalAdmissionTestPlan()
	scope := provision.CallbackPhysicalTransferScope
	request := physicalAdmissionHandoffRequest(scope)
	body, err := json.Marshal(grant)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	served := make(chan bool, 2)
	go func() {
		for range 2 {
			conn, err := listener.AcceptUnix()
			if err != nil {
				return
			}
			spent, err := sendAdmissionGrant(ctx, conn, uid, *grant.ExecuteUntil, request, body, func() {
				_ = listener.Close()
				_ = unix.Unlinkat(dir, socketName, 0)
			})
			served <- spent && err == nil
		}
	}()
	first, err := connectHandoff(ctx, dir, uid, gid)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if err := first.SetDeadline(packetDeadline(ctx)); err != nil {
		t.Fatal(err)
	}
	wrong := scope
	wrong.ReadinessNonce = scope.Attempt
	if _, err := first.Write(physicalAdmissionHandoffRequest(wrong)); err != nil || first.CloseWrite() != nil {
		t.Fatal("could not submit changed handoff scope", err)
	}
	if _, err := readHandoffPacket(first, maxPacket, uid); err == nil {
		t.Fatal("changed preparation received executable grant data")
	}
	first.Close()
	select {
	case spent := <-served:
		if spent {
			t.Fatal("changed preparation consumed the grant")
		}
	case <-ctx.Done():
		t.Fatal("handoff did not reject changed preparation")
	}
	second, err := connectHandoff(ctx, dir, uid, gid)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := second.SetDeadline(packetDeadline(ctx)); err != nil {
		t.Fatal(err)
	}
	if _, err := second.Write(request); err != nil || second.CloseWrite() != nil {
		t.Fatal("could not submit exact handoff request", err)
	}
	data, err := readHandoffPacket(second, maxPacket, uid)
	if err != nil || !bytes.Equal(data, body) || !handoffEOF(second, uid) {
		t.Fatal("exact prepare scope did not receive one canonical grant", err)
	}
	select {
	case spent := <-served:
		if !spent {
			t.Fatal("exact grant did not spend its one offer")
		}
	case <-ctx.Done():
		t.Fatal("handoff did not close the spent grant")
	}
	if _, err := socketIdentity(dir, uid, gid); err == nil {
		t.Fatal("handoff left executable scope accessible afterward")
	}
}
