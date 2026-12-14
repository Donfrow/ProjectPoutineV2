//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const physicalConnectedLeaseFixtureMode = "V2_CALLBACK_PHYSICAL_CONNECTED_LEASE_QA"

type physicalConnectedLeaseFixture struct {
	mode, observation, core string
	scope                   voicewire.CallbackBrowserLinkScope
	attempt                 stationServiceAttemptFixture
	epoch                   int64
	session, leaf, offer    [32]byte
	first                   string
	broker                  *physicalConnectedBrokerFixture
	setupUntil              time.Time
}

func newPhysicalConnectedLeaseFixture(t *testing.T, pickup *physicalPickupFixture, scope voicewire.CallbackBrowserLinkScope,
	attempt stationServiceAttemptFixture, start physicalBrowserHTTP, adapter tls.Certificate,
	observation, core string, epoch int64) *physicalConnectedLeaseFixture {
	t.Helper()
	mode := os.Getenv(physicalConnectedLeaseFixtureMode)
	switch mode {
	case "":
		return nil
	case "live", "absent", "disabled", "short":
	default:
		t.Fatal("invalid connected lease mint fixture mode")
	}
	var input browserIntentFixtureStart
	if !pickup.projects() || !wirejson.Decode(start.request, &input) || !voicewire.BrowserSDP(input.SDP, false) ||
		input.AttemptID != scope.Attempt || input.InteractionID != attempt.task || input.Revision != scope.Revision ||
		!voicewire.IsUUID(input.RequestID) || !voicewire.IsUUID(observation) || !voicewire.IsUUID(core) ||
		start.session == ([32]byte{}) || len(adapter.Certificate) != 1 || epoch < 1 {
		t.Fatal("connected lease mint requires the exact signed-in physical pickup scope")
	}
	scope.Request = input.RequestID
	return &physicalConnectedLeaseFixture{mode: mode, scope: scope, attempt: attempt, epoch: epoch,
		observation: observation, core: core, session: start.session, leaf: sha256.Sum256(adapter.Certificate[0]),
		offer: sha256.Sum256([]byte(input.SDP))}
}

func (f *physicalConnectedLeaseFixture) prepare(ctx context.Context, owner *sql.DB, grant voicewire.CallbackPhysicalTransferResponse) error {
	if f == nil {
		return nil
	}
	if grant.Outcome != "stored" || grant.Tenant != f.scope.Tenant || grant.Attempt != f.scope.Attempt ||
		grant.Runtime != f.scope.Runtime || grant.AdapterBoot != f.scope.AdapterBoot || grant.SwitchCore != f.core ||
		grant.OriginalDeadline == nil || !grant.OriginalDeadline.Equal(f.attempt.deadline) {
		return errors.New("connected lease enrollment escaped the first exact physical transfer")
	}
	if f.mode != "absent" {
		result, err := owner.ExecContext(ctx, `INSERT INTO v2_voice.callback_physical_connected_enrollments
			(tenant_id,attempt_id,enabled,connected_limit)
			SELECT tenant_id,attempt_id,$3,CASE WHEN $4 THEN ready_until ELSE $5::timestamptz END
			FROM v2_voice.callback_browser_station_links
			WHERE (tenant_id,attempt_id,runtime_id,browser_request_id,adapter_grant_id,adapter_boot,bound_epoch)
			    =($1,$2,$6,$7,$8,$9,$10) AND ready_until IS NOT NULL`, f.scope.Tenant, f.scope.Attempt,
			f.mode != "disabled", f.mode == "short", grant.OriginalDeadline, f.scope.Runtime, f.scope.Request,
			f.scope.Grant, f.scope.AdapterBoot, f.epoch)
		if err != nil {
			return fmt.Errorf("prepare disposable connected lease enrollment: %w", err)
		}
		if rows, err := result.RowsAffected(); err != nil || rows != 1 {
			return fmt.Errorf("connected lease enrollment did not match the exact live browser link: rows=%d, err=%v", rows, err)
		}
	}
	var absent bool
	if err := owner.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM v2_voice.callback_physical_connected_leases
		WHERE (tenant_id,attempt_id)=($1,$2))`, f.scope.Tenant, f.scope.Attempt).Scan(&absent); err != nil || !absent {
		return fmt.Errorf("connected lease existed before physical pickup: %v", err)
	}
	return f.broker.bind(ctx, owner, f.scope, *grant.OriginalDeadline)
}

func (f *physicalConnectedLeaseFixture) readback(ctx context.Context, pickup *physicalPickupFixture) (string, error) {
	grant := pickup.bridge
	native := pickup.receipts["native_bridge"].proof
	var snapshot string
	var match, enrollment, projected bool
	err := pickup.audit.QueryRowContext(ctx, `SELECT coalesce(to_jsonb(m)::text,''),
		coalesce((m.tenant_id,m.attempt_id,m.agent_id,m.session_hash,m.browser_request_id,m.browser_revision,m.browser_epoch,
			m.offer_digest,m.answer_digest,m.adapter_grant_id,m.adapter_boot,m.adapter_leaf,m.adapter_lease_digest,
			m.runtime_id,m.switch_core,m.observation_id,m.physical_grant_id,m.station_leg,m.recipient_leg,m.pickup_event_id,
			m.pickup_revision,m.bridge_sequence,m.bridge_commit_at,m.setup_until,m.connected_until)
		   =(r.tenant_id,r.attempt_id,r.agent_id,r.session_hash,l.browser_request_id,l.browser_revision,l.bound_epoch,
			l.offer_digest,l.answer_digest,l.adapter_grant_id,l.adapter_boot,l.leaf_fingerprint,l.lease_digest,
			c.runtime_id,c.switch_core,c.observation_id,p.grant_id,g.station_leg,g.recipient_leg,p.event_id,
			p.revision,p.bridge_sequence,p.commit_at,l.ready_until,least(e.connected_limit,r.deadline,g.original_deadline,l.not_after))
			AND m.capability_digest=c.token_digest AND m.scope_digest<>decode(repeat('00',32),'hex')
			AND m.minted_at>=p.projected_at AND m.minted_at<m.setup_until AND m.setup_until<m.connected_until
			AND EXISTS (SELECT FROM v2_identity.sessions s JOIN v2_identity.users a ON (a.tenant_id,a.id)=(s.tenant_id,s.user_id)
				WHERE (s.tenant_id,s.user_id,s.token_hash)=(m.tenant_id,m.agent_id,m.session_hash)
				AND s.expires_at>m.minted_at AND a.active AND a.role='agent'),false),
		coalesce(CASE $20::text WHEN 'absent' THEN e.tenant_id IS NULL
			WHEN 'disabled' THEN e.enabled=false AND e.connected_limit=g.original_deadline
			WHEN 'short' THEN e.enabled AND e.connected_limit=l.ready_until
			ELSE e.enabled AND e.connected_limit=g.original_deadline END,false),
		p.revision=l.browser_revision+1 AND r.state='connected' AND i.state='callback_active'
		AND (r.agent_id,r.session_hash,l.browser_request_id,l.browser_revision,l.bound_epoch,l.offer_digest,l.adapter_grant_id,
			l.adapter_boot,l.leaf_fingerprint,c.runtime_id,c.switch_core,c.observation_id) = ($3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		AND (g.grant_id,g.station_leg,g.recipient_leg,p.bridge_sequence,p.commit_at)=($15,$16,$17,$18,$19)
		AND l.answer_digest IS NOT NULL AND l.lease_digest IS NOT NULL AND p.projected_at<l.ready_until
		FROM v2_voice.callback_physical_pickups p
		JOIN v2_voice.callback_physical_bridge_grants g USING (tenant_id,attempt_id,grant_id)
		JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.revision)=(p.tenant_id,p.interaction_id,p.revision)
		LEFT JOIN v2_voice.callback_physical_connected_enrollments e ON (e.tenant_id,e.attempt_id)=(p.tenant_id,p.attempt_id)
		LEFT JOIN v2_voice.callback_physical_connected_leases m ON (m.tenant_id,m.attempt_id)=(p.tenant_id,p.attempt_id)
		WHERE (p.tenant_id,p.attempt_id)=($1,$2)`, f.scope.Tenant, f.scope.Attempt, f.attempt.agent, f.session[:],
		f.scope.Request, f.scope.Revision, f.epoch, f.offer[:], f.scope.Grant, f.scope.AdapterBoot, f.leaf[:],
		f.scope.Runtime, f.core, f.observation, grant.GrantID, grant.Station, grant.Recipient, native.BridgeSequence,
		native.CommitAt, f.mode).Scan(&snapshot, &match, &enrollment, &projected)
	if err != nil || !enrollment || !projected || match != (f.mode == "live") || (snapshot != "") != (f.mode == "live") {
		return "", fmt.Errorf("connected lease independent audit: enrollment=%t, physical pickup=%t, matching lease=%t, err=%v",
			enrollment, projected, match, err)
	}
	return snapshot, nil
}

func (f *physicalConnectedLeaseFixture) observe(ctx context.Context, pickup *physicalPickupFixture, r *http.Request, body []byte) error {
	if f == nil {
		return nil
	}
	before, err := f.readback(ctx, pickup)
	if err != nil {
		return err
	}
	if pickup.requests != 1 {
		if before != f.first {
			return errors.New("physical pickup wire replay changed the original connected lease")
		}
		return nil
	}
	f.first = before
	// Send the same verified physical caller and exact body through the real production
	// projector. Bypass only the fixture's transport tracing and intentional reply loss.
	replay := r.Clone(ctx)
	replay.Body = io.NopCloser(bytes.NewReader(body))
	reply := httptest.NewRecorder()
	pickup.handler.ServeHTTP(reply, replay)
	if reply.Code != http.StatusOK || reply.Body.String() != "{\"outcome\":\"replayed\"}\n" {
		return fmt.Errorf("exact physical pickup replay returned HTTP %d instead of the redacted replay", reply.Code)
	}
	after, err := f.readback(ctx, pickup)
	if err != nil || before != after {
		return fmt.Errorf("exact physical pickup replay changed connected lease lineage: %v", err)
	}
	if f.mode == "live" {
		if err := f.confirmImmutability(ctx, pickup.audit); err != nil {
			return err
		}
	}
	fmt.Printf("STATION_BROWSER_PHYSICAL_CONNECTED_LEASE_VERIFIED %s %s %s\n", pickup.nonce, f.scope.Attempt, f.mode)
	return nil
}

func (f *physicalConnectedLeaseFixture) confirmImmutability(ctx context.Context, audit *sql.DB) error {
	for _, table := range []string{"callback_physical_connected_enrollments", "callback_physical_connected_leases"} {
		tx, err := audit.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE v2_voice.`+table+` SET attempt_id=attempt_id WHERE (tenant_id,attempt_id)=($1,$2)`,
			f.scope.Tenant, f.scope.Attempt)
		_ = tx.Rollback()
		var postgres *pgconn.PgError
		if !errors.As(err, &postgres) || postgres.Code != "23514" {
			return fmt.Errorf("connected lease audit did not reject modification of %s: %v", table, err)
		}
	}
	return nil
}
