package main

import (
	"errors"
	"net/http"
	"testing"
)

func TestCallbackCheckoutFailureUsesFixedDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		status int
		err    error
		want   string
	}{
		{0, errors.New("private callback browser request was not acknowledged"), "transport failed"},
		{0, errors.New("noncanonical private callback browser response"), "response was invalid"},
		{0, errors.New("secret error detail"), "request was invalid"},
		{http.StatusServiceUnavailable, nil, "returned HTTP 503"},
		{http.StatusForbidden, nil, "returned HTTP 403"},
		{999, nil, "returned an unexpected status"},
	} {
		want := "protected callback browser checkout " + tc.want
		if got := callbackCheckoutFailure(tc.status, tc.err).Error(); got != want {
			t.Errorf("classification for status %d = %q, want %q", tc.status, got, want)
		}
	}
}
