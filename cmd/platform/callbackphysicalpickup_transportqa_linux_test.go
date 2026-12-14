//go:build callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

type physicalPickupTransportQA struct {
	server         *httptest.Server
	project        *http.Client
	wrongSigner    *http.Client
	dbPIDs         map[*sql.DB]int32
	projectElapsed time.Duration
}

func newPhysicalPickupTransportQA(t *testing.T, ctx context.Context, trust, dedicated browserLinkFixturePKI,
	pickup *physicalPickupFixture, transport *callbackPhysicalDeliveryTransport,
) *physicalPickupTransportQA {
	t.Helper()
	qa := &physicalPickupTransportQA{
		server:      startBrowserLinkFixturePrivate(t, trust, transport.privateHandler(http.NotFoundHandler()), nil, nil),
		project:     trust.client(t, pickup.lanes[3].leaf),
		wrongSigner: trust.client(t, dedicated.issue(voicewire.CallbackPhysicalPickupProjectName, x509.ExtKeyUsageClientAuth)),
		dbPIDs:      make(map[*sql.DB]int32, len(pickup.dbs)),
	}
	for _, db := range pickup.dbs {
		var mode string
		var pid int32
		if err := db.QueryRowContext(ctx, `SELECT current_setting('join_collapse_limit'),pg_backend_pid()`).Scan(&mode, &pid); err != nil || mode != "8" {
			t.Fatalf("the dedicated Pickup fixture did not start on the installed default planning setting: %v", err)
		}
		qa.dbPIDs[db] = pid
	}
	return qa
}

func pickupEvidenceLane(kind string) int {
	switch kind {
	case "native_bridge":
		return 0
	case "station_media":
		return 1
	default:
		return 2
	}
}

func (qa *physicalPickupTransportQA) confirmSetting(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()
	if err := qa.confirmDefault(ctx, db); err != nil {
		t.Error(err)
	}
}

func (qa *physicalPickupTransportQA) confirmDefault(ctx context.Context, db *sql.DB) error {
	var mode string
	var pid int32
	if err := db.QueryRowContext(ctx, `SELECT current_setting('join_collapse_limit'),pg_backend_pid()`).Scan(&mode, &pid); err != nil || mode != "8" || pid != qa.dbPIDs[db] {
		return fmt.Errorf("the Pickup transaction did not restore the default on its original pooled backend: %v", err)
	}
	return nil
}

func (qa *physicalPickupTransportQA) replayAndDeny(ctx context.Context, f *physicalPickupFixture, request voicewire.CallbackPhysicalPickupRequest) error {
	requestReply := func(client *http.Client, scope voicewire.CallbackPhysicalPickupRequest, status int, body string) error {
		got, err := browserLinkFixturePost(ctx, client, qa.server, voicewire.ServerName, voicewire.CallbackPhysicalPickupProjectPath, nil, scope, false)
		if err != nil || got.code != status || string(got.body) != body {
			return fmt.Errorf("dedicated Pickup wire check returned HTTP %d, expected %d: %v", got.code, status, err)
		}
		return nil
	}
	if err := requestReply(qa.project, request, http.StatusOK, "{\"outcome\":\"replayed\"}\n"); err != nil {
		return err
	}
	foreign := request
	foreign.Tenant = "00000000-0000-4000-8000-000000000001"
	missing := request
	missing.GrantID = "00000000-0000-4000-8000-000000000002"
	if err := requestReply(qa.project, foreign, http.StatusForbidden, ""); err != nil {
		return err
	}
	if err := requestReply(qa.wrongSigner, request, http.StatusForbidden, ""); err != nil {
		return err
	}
	if err := requestReply(qa.project, missing, http.StatusForbidden, ""); err != nil {
		return err
	}
	if err := qa.confirmDefault(ctx, f.dbs[3]); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.auditProjection(ctx); err != nil {
		return err
	}
	fmt.Printf("Pickup protected authenticated projection elapsed: %s\n", qa.projectElapsed.Round(time.Microsecond))
	fmt.Println("Protected Pickup exact replay, unrelated tenant, unpinned same-purpose signer, and absent grant verified; original pooled commit and rollback setting restored.")
	return nil
}

func physicalPickupBaselineProjection(ctx context.Context, db *sql.DB, leaf tls.Certificate, scope voicewire.CallbackPhysicalPickupRequest) (time.Duration, error) {
	start := time.Now()
	tx, err := beginCallbackStationServiceTransaction(ctx, db, callbackPhysicalDeliveryLanes[4].role)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var setting string
	if err := tx.QueryRowContext(ctx, `SHOW join_collapse_limit`).Scan(&setting); err != nil || setting != "8" {
		return 0, errors.New("the Pickup baseline must use the installed join setting")
	}
	var outcome string
	fingerprint := sha256.Sum256(leaf.Certificate[0])
	err = tx.QueryRowContext(ctx, `SELECT outcome FROM v2_voice.pilot_project_callback_physical_pickup($1,$2,$3,$4,$5)`,
		fingerprint[:], scope.Tenant, scope.Attempt, scope.Runtime, scope.GrantID).Scan(&outcome)
	if err != nil || outcome != "stored" {
		return 0, fmt.Errorf("default-planner projection did not reach equivalent stored result: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		return 0, err
	}
	return time.Since(start), nil
}

func TestProtectedPickupProjectionReplayAndExpiryPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_PICKUP_EXACT_REPLAY_QA") != "1" {
		t.Skip("requires isolated exact-catalog PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	owner, config := deliveryProjectionFixtureDB(t, ctx)
	role := callbackPhysicalDeliveryLanes[4].role
	db := deliveryProjectionFixtureLogin(t, ctx, owner, config, role)
	db.SetMaxOpenConns(1)
	pki := newBrowserLinkFixturePKI(t)
	leaf := pki.issue(voicewire.CallbackPhysicalPickupProjectName, x509.ExtKeyUsageClientAuth)
	tenant, runtime := stationServiceFixtureUUID(t), stationServiceFixtureUUID(t)
	transport := &callbackPhysicalDeliveryTransport{clientCA: pki.issuer, scope: callbackPhysicalEndScope{tenant: tenant, runtime: runtime}}
	transport.pins[4] = sha256.Sum256(leaf.Certificate[0])
	transport.dbs[4] = db
	if !callbackPhysicalDeliveryRoleReady(ctx, db, role) {
		t.Fatal("exact installed projector role or release receipt is unavailable")
	}
	protected := startBrowserLinkFixturePrivate(t, pki, transport.privateHandler(http.NotFoundHandler()), nil, nil)
	defaultHandler := callbackPhysicalPickupHandler(nil, nil, nil, db, [4]string{"", "", "", role})
	baseline := startBrowserLinkFixturePrivate(t, pki, defaultHandler, nil, nil)
	client := pki.client(t, leaf)
	seedReplay := func(expired bool) voicewire.CallbackPhysicalPickupRequest {
		t.Helper()
		in := voicewire.CallbackPhysicalPickupRequest{Tenant: tenant, Runtime: runtime,
			Attempt: stationServiceFixtureUUID(t), GrantID: stationServiceFixtureUUID(t)}
		tx, err := owner.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		// Supply only the committed replay branch's three fixture rows. Other
		// FK parents are exercised by the signed Browser/native live fixture.
		for _, seed := range []struct {
			sql  string
			args []any
		}{
			{`SET LOCAL session_replication_role=replica`, nil},
			{`INSERT INTO v2_voice.callback_physical_pickup_registry
				(tenant_id,attempt_id,runtime_id,kind,source_id,role_oid,leaf_fingerprint,enabled,not_before,not_after)
				VALUES ($1,$2,$3,'project',gen_random_uuid(),$4::regrole::oid,$5,true,
					clock_timestamp()-interval '2 minutes',
					clock_timestamp()+CASE WHEN $6 THEN interval '-1 second' ELSE interval '1 minute' END)`,
				[]any{tenant, in.Attempt, runtime, role, transport.pins[4][:], expired}},
			{`INSERT INTO v2_voice.callback_physical_bridge_grants
				(tenant_id,attempt_id,grant_id,runtime_id,request_id,switch_core,adapter_boot,station_leg,recipient_leg,
					proof_digest,anchor_digest,v4_grant_digest,envelope_digest,granted_at,original_deadline,execute_until)
				SELECT $1,$2,$3,$4,gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),
					sha256('p'::bytea),sha256('a'::bytea),sha256('g'::bytea),sha256('e'::bytea),
					now()-interval '30 seconds',now()+CASE WHEN $5 THEN interval '-1 second' ELSE interval '1 minute' END,
					now()-interval '29 seconds'`,
				[]any{tenant, in.Attempt, in.GrantID, runtime, expired}},
			{`INSERT INTO v2_voice.callback_physical_pickups
				(tenant_id,attempt_id,grant_id,interaction_id,revision,event_id,native_digest,station_digest,recipient_digest,
					bridge_sequence,commit_at,projected_at)
				SELECT $1,$2,$3,gen_random_uuid(),3,gen_random_uuid(),sha256('n'::bytea),sha256('s'::bytea),sha256('r'::bytea),
					10,now()-interval '30 seconds',now()-interval '29 seconds'`,
				[]any{tenant, in.Attempt, in.GrantID}},
		} {
			if _, err := tx.ExecContext(ctx, seed.sql, seed.args...); err != nil {
				t.Fatal("seed isolated replay projection:", err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return in
	}
	active, expired := seedReplay(false), seedReplay(true)
	probe := func(server *httptest.Server, input voicewire.CallbackPhysicalPickupRequest, status int, body string) time.Duration {
		t.Helper()
		started := time.Now()
		reply, err := browserLinkFixturePost(ctx, client, server, voicewire.ServerName, voicewire.CallbackPhysicalPickupProjectPath, nil, input, false)
		if err != nil || reply.code != status || string(reply.body) != body {
			t.Fatalf("protected real PostgreSQL projector reply %d, expected %d: %v", reply.code, status, err)
		}
		return time.Since(started)
	}
	for _, cold := range []bool{false, true} {
		if cold {
			db.SetMaxIdleConns(0)
		}
		var measures [2][]time.Duration
		servers := []*httptest.Server{baseline, protected}
		for i := range 10 {
			for _, lane := range []int{i % 2, (i + 1) % 2} {
				elapsed := probe(servers[lane], active, http.StatusOK, "{\"outcome\":\"replayed\"}\n")
				measures[lane] = append(measures[lane], elapsed)
				var setting string
				if err := db.QueryRowContext(ctx, "SHOW join_collapse_limit").Scan(&setting); err != nil || setting != "8" {
					t.Fatalf("original PostgreSQL setting did not survive the exact replay: %v", err)
				}
			}
		}
		for i := range measures {
			slices.Sort(measures[i])
		}
		t.Logf("real mTLS replay: fresh_db=%t samples=10 default8 median=%s protected-local1 median=%s", cold,
			measures[0][5].Round(time.Microsecond), measures[1][5].Round(time.Microsecond))
	}
	probe(protected, expired, http.StatusForbidden, "")
	probe(protected, active, http.StatusOK, "{\"outcome\":\"replayed\"}\n")
	t.Log("expired exact signed projector was denied while an independently authorized active attempt replayed")
}
