package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/callbacksignal"
)

func TestCallbackCheckoutFailureCodeKeepsRawDiagnosticsPrivate(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{sql.ErrNoRows, ""},
		{callbacksignal.ErrUnavailable, ""},
		{context.DeadlineExceeded, "request-ended"},
		{&pgconn.PgError{Code: "28P01", Message: "credentials unavailable"}, "database-authentication"},
		{&pgconn.PgError{Code: "42501", Message: "private grant"}, "database-privilege"},
		{&pgconn.PgError{Code: "55P03", Message: "private lock"}, "database-contention"},
		{&pgconn.PgError{Code: "XX000", Message: "private detail"}, "database-error"},
		{&net.OpError{Op: "dial", Err: errors.New("private address")}, "database-network"},
		{errors.New("private application context"), "internal-error"},
	} {
		if got := callbackCheckoutFailureCode(fmt.Errorf("outer private message: %w", tc.err)); got != tc.want {
			t.Errorf("classification for %T = %q, want %q", tc.err, got, tc.want)
		}
	}
}
