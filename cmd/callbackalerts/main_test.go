package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const tenant = "00000000-0000-4000-8000-000000000001"

func TestCallbackNextAlertCLI(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated Test-CallbackNext fixture")
	}
	if dsn != fixtureDSN || os.Getenv("PGSERVICE") != "" || os.Getenv("PGSERVICEFILE") != "" {
		t.Fatal("expected fixture socket")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn+" port=5432")
	if err != nil {
		t.Fatal("fixture connection failed")
	}
	defer conn.Close(ctx)
	var id string
	err = conn.QueryRow(ctx, `INSERT INTO v2_identity.tenants (id,slug,name,provision_digest)
		SELECT gen_random_uuid(),'alerts-'||gen_random_uuid()::text,'Local alert CLI',decode('00','hex')
		WHERE current_database()='ppv2_offer_qa_next' AND inet_server_addr() IS NULL
		AND current_setting('listen_addresses')='' RETURNING id`).Scan(&id)
	if err != nil {
		t.Fatal("could not create isolated alert tenant")
	}
	var out bytes.Buffer
	if err := run(ctx, []string{"--once"}, id, dsn, &out); err != nil || out.String() != "CALLBACK_ALERT_SWEEP checked=0 failed=false\n" {
		t.Fatalf("one-shot fixture failed: %v", err)
	}
	if err := run(ctx, []string{"--once"}, tenant, dsn, io.Discard); err != unavailable {
		t.Fatal("unknown tenant should fail startup")
	}
}

func TestFixtureOnly(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		id, dsn string
	}{
		{nil, tenant, "host=localhost dbname=ppv2_offer_qa_next"},
		{nil, tenant, fixtureDSN + " password=private"},
		{nil, tenant, strings.Replace(fixtureDSN, "ppv2_offer_qa_next", "poutine_v2", 1)},
		{nil, tenant + ",other", fixtureDSN},
		{nil, "", fixtureDSN},
		{[]string{"--installed"}, tenant, fixtureDSN},
	} {
		if err := run(context.Background(), tc.args, tc.id, tc.dsn, io.Discard); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("invalid inputs not safely rejected")
		}
	}
}

func TestSweepBoundsAndPrivacy(t *testing.T) {
	var out bytes.Buffer
	err := loop(context.Background(), tenant, true, &out, func(ctx context.Context, id string, limit int) (int, error) {
		if _, ok := ctx.Deadline(); !ok || id != tenant || limit != 8 {
			t.Fatal("unexpected batch")
		}
		return 1, errors.New("private")
	})
	if err != unavailable || out.String() != "CALLBACK_ALERT_SWEEP checked=1 failed=true\n" {
		t.Fatal("unsafe reporting")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := loop(ctx, tenant, false, &out, func(context.Context, string, int) (int, error) { cancel(); return 0, context.Canceled }); err != nil {
		t.Fatal(err)
	}
}
