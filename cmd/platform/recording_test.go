package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	rec "projectpoutinev2/internal/recordingevidence"
	"projectpoutinev2/internal/voicewire"
)

func TestRecordingIngressIdentityAndBound(t *testing.T) {
	report := rec.NativeReport{State: "final", Revision: 1, In: make([]byte, rec.NativeLimit), Out: make([]byte, rec.NativeLimit)}
	payload, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	h := voiceRoleHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got rec.NativeReport
		if voiceRequest(w, r, rec.NativePath, &got) {
			if len(got.In) != rec.NativeLimit || len(got.Out) != rec.NativeLimit {
				t.Fatal("truncated report")
			}
			w.WriteHeader(204)
		}
	}))
	for _, c := range []struct {
		name   string
		data   []byte
		status int
	}{
		{voicewire.SwitchName, payload, 204},
		{voicewire.BrowserName, payload, 403},
		{voicewire.SwitchName, bytes.Repeat([]byte(" "), 1<<20+1), 400},
	} {
		req := httptest.NewRequest("POST", "https://"+voicewire.ServerName+rec.NativePath, bytes.NewReader(c.data))
		req.Header.Set("Content-Type", "application/json")
		req.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{DNSNames: []string{c.name}}}}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != c.status {
			t.Fatal(c.name, w.Code, c.status)
		}
	}
}
