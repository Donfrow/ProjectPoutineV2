package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"projectpoutinev2/internal/callbacksignal"
	"projectpoutinev2/internal/routing"
)

func TestCallbackBrowserActiveConfiguration(t *testing.T) {
	for _, test := range []struct {
		value             string
		link, enabled, ok bool
	}{
		{"", true, false, true},
		{"false", false, false, true},
		{"true", true, true, true},
		{"true", false, false, false},
		{"TRUE", true, false, false},
	} {
		got, err := configuredCallbackBrowserActive(test.value, test.link)
		if got != test.enabled || (err == nil) != test.ok {
			t.Fatalf("active config %q with link %t returned %t, %v", test.value, test.link, got, err)
		}
	}
}

func TestCallbackBrowserOwnerLeasePreservesExactReadiness(t *testing.T) {
	ready := time.Now().Add(3 * time.Second).UTC()
	slot := &callbackBrowserLinkSlot{
		intent: callbacksignal.Intent{Cutoff: ready.Add(time.Second)},
		lease:  callbacksignal.Lease{4}, readyUntil: ready,
		adapter: callbacksignal.Adapter{Leaf: [32]byte{7}},
	}
	for _, test := range []struct {
		name   string
		result time.Time
		err    error
		want   bool
	}{
		{name: "exact timestamp", result: ready, want: true},
		{name: "shortened timestamp", result: ready.Add(-time.Microsecond)},
		{name: "extended timestamp", result: ready.Add(time.Microsecond)},
		{name: "denied", err: errors.New("lease denied")},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			got := callbackBrowserReadiness(t.Context(), slot, "owner-lease", func(_ context.Context, candidate *callbackBrowserLinkSlot,
				leaf [32]byte, operation string, lease, digest []byte) (time.Time, error) {
				calls++
				if candidate != slot || leaf != slot.adapter.Leaf || operation != "owner-lease" || !bytes.Equal(lease, slot.lease[:]) || digest != nil {
					t.Fatal("owner lease scope changed")
				}
				return test.result, test.err
			})
			if calls != 1 || (!got.IsZero()) != test.want || test.want && !got.Equal(ready) {
				t.Fatalf("owner lease accepted unexpected readiness: %s", got)
			}
		})
	}
}

func TestCallbackBrowserOwnerReadKeepsAdapterAndInitialPolicy(t *testing.T) {
	ready := time.Now().Add(3 * time.Second).UTC()
	slot := &callbackBrowserLinkSlot{
		intent: callbacksignal.Intent{Cutoff: ready.Add(time.Second)},
		lease:  callbacksignal.Lease{1}, readyUntil: ready,
	}
	for _, test := range []struct {
		name     string
		access   callbacksignal.Action
		read     *callbackBrowserOwnerRead
		want     bool
		wantAuth bool
	}{
		{"exact owner read", callbacksignal.ReadAnswer, &callbackBrowserOwnerRead{slot, ready, callbacksignal.ReadAnswer}, true, false},
		{"changed authorized timestamp", callbacksignal.ReadAnswer, &callbackBrowserOwnerRead{slot, ready.Add(time.Microsecond), callbacksignal.ReadAnswer}, false, false},
		{"initial owner read", callbacksignal.ReadAnswer, nil, true, true},
		{"adapter checkout", callbacksignal.Checkout, &callbackBrowserOwnerRead{slot, ready, callbacksignal.ReadAnswer}, true, true},
		{"adapter answer", callbacksignal.StoreAnswer, &callbackBrowserOwnerRead{slot, ready, callbacksignal.ReadAnswer}, true, true},
		{"ordinary lease", callbacksignal.CheckLease, &callbackBrowserOwnerRead{slot, ready, callbacksignal.ReadAnswer}, true, true},
		{"exact continuing adapter lease", callbacksignal.CheckLease, &callbackBrowserOwnerRead{slot, ready, callbacksignal.CheckLease}, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			if test.read != nil {
				ctx = context.WithValue(ctx, callbackBrowserOwnerReadKey{}, test.read)
			}
			calls := 0
			got, err := authorizeCallbackBrowserLinkAccess(ctx, slot, callbacksignal.Access{Action: test.access},
				func(_ context.Context, _ *callbackBrowserLinkSlot, _ [32]byte, operation string, lease, digest []byte) (time.Time, error) {
					calls++
					if operation != "authorize" || lease != nil || digest != nil {
						t.Fatal("legacy authorization was widened")
					}
					return time.Time{}, nil
				})
			if err != nil || got != test.want || calls > 1 || (calls == 1) != test.wantAuth {
				t.Fatalf("authorization: allowed=%t calls=%d error=%v", got, calls, err)
			}
		})
	}
}

func TestCallbackBrowserActiveScopeRejectsOtherOwners(t *testing.T) {
	const tenant, agent = "tenant", "agent"
	request := routing.CallbackBrowserRequest{AttemptID: "attempt", InteractionID: "interaction", RequestID: "request", Revision: 2}
	session := [32]byte{1}
	link := &callbackBrowserLinkService{active: true, tenant: tenant, slot: &callbackBrowserLinkSlot{intent: callbacksignal.Intent{
		Tenant: tenant, Agent: agent, Session: session, Attempt: request.AttemptID, Interaction: request.InteractionID,
		Request: request.RequestID, Revision: request.Revision,
	}}}
	changed := request
	changed.Revision++
	for _, test := range []struct {
		tenant, agent string
		session       [32]byte
		request       routing.CallbackBrowserRequest
	}{
		{"other", agent, session, request},
		{tenant, "other", session, request},
		{tenant, agent, [32]byte{2}, request},
		{tenant, agent, session, changed},
	} {
		if result, ok := link.activeOwnerSignal(t.Context(), test.tenant, test.agent, test.session, test.request, true); ok ||
			result != (callbackBrowserPollResponse{}) {
			t.Fatal("active callback leaked signaling to a mismatched owner or request")
		}
	}
}

func TestCallbackBrowserActiveResponseKeepsPendingWireShape(t *testing.T) {
	receipt := routing.CallbackBrowserIntent{AttemptID: "attempt", InteractionID: "interaction", RequestID: "request", Revision: 2,
		Deadline: time.Date(2026, time.December, 8, 19, 0, 15, 0, time.UTC), State: "pending"}
	baseline, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	withoutSignal, err := json.Marshal(callbackBrowserPollResponse{CallbackBrowserIntent: receipt})
	if err != nil || !bytes.Equal(withoutSignal, baseline) {
		t.Fatal("pending callback wire changed without active signaling")
	}
	readyUntil := receipt.Deadline.Add(-time.Second)
	withSignal, err := json.Marshal(callbackBrowserPollResponse{CallbackBrowserIntent: receipt, Answer: "answer", ReadyUntil: &readyUntil})
	if err != nil || !bytes.Contains(withSignal, []byte(`"state":"pending","answer":"answer","readyUntil":"2026-12-08T19:00:14Z"`)) {
		t.Fatal("active signaling changed pending state or lost its exact readiness cutoff")
	}
}
