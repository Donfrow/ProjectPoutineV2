package main

import "testing"

func TestPrivateConnectedReconciliation(t *testing.T) {
	for mode, want := range map[string]string{"": "v2_voice.callback_service_reconcile", "false": "v2_voice.callback_service_reconcile", "true": "v2_voice.connected_reconcile_v2", "TRUE": "", "1": ""} {
		t.Setenv("V2_CALLBACK_CONNECTED_V2", mode)
		if got, err := reconciliation(); got != want || (err != nil) != (want == "") {
			t.Fatal(mode, got, err)
		}
	}
}
