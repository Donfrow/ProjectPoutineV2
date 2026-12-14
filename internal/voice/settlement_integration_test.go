package voice

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

// V2_VOICE_TEST_DSN points to the isolated, schema-initialized V2 database.
// The actual voice route must be disabled.
func TestVoiceSettlementPostgres(t *testing.T) {
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn == "" {
		t.Skip("set V2_VOICE_TEST_DSN to the isolated V2 database")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open the isolated V2 database")
	}
	defer db.Close()

	t.Run("receipt-late proof and retired disabled hold", func(t *testing.T) {
		f := newSettlementFixture(t, db, 24*time.Second)
		before := f.snapshot()
		f.receive("bridged", f.caller, f.station, f.dispatch, "retired")
		f.advance()
		f.receive("retire", "", "", f.now, "accepted")
		f.disable()
		f.advance()
		f.receive("bridged", f.caller, f.station, f.dispatch, "retired")
		after := f.snapshot()
		if before != after || after.state != "parked" || after.work != "connecting" || after.capacity || after.events != 0 {
			t.Fatalf("late proof or retirement disturbed hold: before %+v, after %+v", before, after)
		}
	})
	t.Run("native cutoff releases capacity once", func(t *testing.T) {
		f := newSettlementFixture(t, db, 49*time.Second)
		f.receive("retire", "", "", f.now, "accepted")
		f.disable()
		f.advance()
		f.advance()
		f.receive("bridged", f.caller, f.station, f.dispatch, "retired")
		f.receive("end", f.caller, "", f.now, "retired")
		f.assertClosed("interrupted", "bridge_unconfirmed", "interaction.interrupted")
	})
	t.Run("trusted retired caller and wrong observation", func(t *testing.T) {
		f := newSettlementFixture(t, db, 24*time.Second)
		f.receive("retire", "", "", f.now, "accepted")
		original := f.observation
		f.observation = settlementUUID(t)
		f.receive("open", "", "", f.now, "accepted")
		f.receive("end", f.caller, "", f.now, "accepted")
		f.observation = original
		f.disable()
		f.receive("end", settlementUUID(t), "", f.now, "retired")
		f.receive("station_end", settlementUUID(t), "", f.now, "retired")
		f.receive("bridged", f.caller, settlementUUID(t), f.dispatch, "retired")
		if s := f.snapshot(); s.work != "connecting" || s.stationEnded.Valid || s.events != 0 || s.capacity {
			t.Fatalf("wrong leg or epoch affected hold: %+v", s)
		}
		f.receive("end", f.caller, "", f.now, "retired")
		f.advance()
		f.assertClosed("abandoned", "caller_hangup", "interaction.abandoned")
	})
	for _, v := range []struct {
		name, work, outcome, event string
		offset                     time.Duration
	}{
		{"caller before station", "abandoned", "caller_hangup", "interaction.abandoned", -time.Millisecond},
		{"caller equal to station", "abandoned", "caller_hangup", "interaction.abandoned", 0},
		{"caller after station", "interrupted", "connection_failed", "interaction.voice_connect_failed", time.Millisecond},
	} {
		t.Run(v.name, func(t *testing.T) {
			f := newSettlementFixture(t, db, 5*time.Second)
			before := f.clock()
			f.receive("station_end", f.station, "", f.now, "accepted")
			first := f.snapshot()
			if !first.stationEnded.Valid || !first.stationSettle.Valid || !first.stationEnded.Time.Equal(f.now) ||
				first.stationSettle.Time.Before(before.Add(time.Second)) ||
				first.stationSettle.Time.After(f.clock().Add(time.Second)) || first.work != "connecting" || first.capacity {
				t.Fatalf("station did not start one-second settlement: %+v", first)
			}
			f.receive("station_end", f.station, "", f.now.Add(time.Millisecond), "accepted")
			if second := f.snapshot(); first != second {
				t.Fatalf("duplicate station end changed settlement: before %+v, after %+v", first, second)
			}
			f.receive("bridged", f.caller, f.station, f.dispatch, "retired")
			f.receive("end", f.caller, "", f.now.Add(v.offset), "accepted")
			f.advance()
			f.assertClosed(v.work, v.outcome, v.event)
		})
	}
	t.Run("station settlement expires and late caller cannot relabel", func(t *testing.T) {
		f := newSettlementFixture(t, db, 5*time.Second)
		f.receive("station_end", f.station, "", f.now, "accepted")
		f.exec(`UPDATE v2_voice.media_attempts SET station_settle_at=clock_timestamp()-interval '1 millisecond'
			WHERE tenant_id=$1 AND call_id=$2`, f.b.tenant, f.call)
		f.advance()
		f.receive("end", f.caller, "", f.now.Add(-time.Millisecond), "accepted")
		f.advance()
		f.assertClosed("interrupted", "connection_failed", "interaction.voice_connect_failed")
	})
	t.Run("exact live proof creates one active segment", func(t *testing.T) {
		f := newSettlementFixture(t, db, 5*time.Second)
		f.receive("bridged", f.caller, settlementUUID(t), f.dispatch, "retired")
		f.receive("bridged", f.caller, f.station, f.dispatch, "accepted")
		f.receive("bridged", f.caller, f.station, f.dispatch, "retired")
		f.advance()
		s := f.snapshot()
		if s.state != "bridged" || s.work != "active" || !s.confirmed || s.finished ||
			s.capacity || s.events != 1 || s.event != "interaction.voice_bridged" ||
			!s.mediaDeadline.Valid || !s.mediaDeadline.Time.Equal(f.park.Add(voicewire.MediaLimit)) {
			t.Fatalf("native proof did not create exactly one active segment: %+v", s)
		}
	})
}

type settlementFixture struct {
	t                                                            *testing.T
	tx                                                           *sql.Tx
	ctx                                                          context.Context
	b                                                            binding
	agent, interaction, observation, core, caller, station, call string
	now, park, dispatch                                          time.Time
	enabled                                                      bool
}

func newSettlementFixture(t *testing.T, db *sql.DB, age time.Duration) *settlementFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	t.Cleanup(cancel)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal("cannot start the rollback-only V2 test transaction")
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	id := func() string { return settlementUUID(t) }
	f := &settlementFixture{t: t, tx: tx, ctx: ctx, enabled: true,
		b:     binding{id: id(), tenant: id(), queue: id()},
		agent: id(), interaction: id(), observation: id(), core: id(), caller: id(), station: id()}
	var active bool
	f.scan(`SELECT EXISTS(SELECT FROM v2_voice.bindings WHERE enabled)`, nil, &active)
	if active {
		t.Fatal("disable the isolated V2 route before running the fixture")
	}
	f.now = f.clock()
	f.park = f.now.Add(-age)
	f.dispatch = f.park.Add(3 * time.Second)
	f.exec(`INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES ($1,$2,$2,decode('00','hex'))`,
		f.b.tenant, "voice-settlement-"+f.b.tenant)
	f.exec(`SELECT set_config('app.current_tenant',$1,true)`, f.b.tenant)
	f.exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
		VALUES ($1,$2,'settlement@example.test','Settlement fixture','agent',decode('00','hex'),decode('00','hex'))`, f.b.tenant, f.agent)
	f.exec(`INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES ($1,$2,'Settlement fixture')`, f.b.tenant, f.b.queue)
	f.exec(`INSERT INTO v2_routing.agent_state(tenant_id,agent_id,available) VALUES ($1,$2,true)`, f.b.tenant, f.agent)
	f.exec(`INSERT INTO v2_voice.bindings(generation,tenant_id,queue_id,enabled,media_enabled) VALUES ($1,$2,$3,true,true)`,
		f.b.id, f.b.tenant, f.b.queue)
	f.exec(`SET LOCAL ROLE v2_routing`)
	f.receive("open", "", "", f.park.Add(-time.Second), "accepted")
	parked := f.now.Add(-5 * time.Second)
	f.receive("park", f.caller, "", parked, "accepted")
	f.call = f.fact("park", f.caller, "", parked).CallID()
	// The enqueue guard requires a live call. Seed it first, then age the
	// switch timestamps just once for expired scenarios.
	f.exec(`INSERT INTO v2_routing.interactions
		(tenant_id,id,queue_id,external_id,subject,state,revision,assigned_agent_id,voice_can_answer,voice_deadline)
		VALUES ($1,$2,$3,$4,'Local voice call','connecting',2,$5,true,$6)`,
		f.b.tenant, f.interaction, f.b.queue, "voice:"+f.call, f.agent, parked.Add(voicewire.ParkLimit))
	f.exec(`UPDATE v2_voice.calls SET interaction_id=$3,deadline=$4 WHERE tenant_id=$1 AND id=$2`,
		f.b.tenant, f.call, f.interaction, f.park.Add(voicewire.ParkLimit))
	stationDeadline := f.park.Add(time.Second + voicewire.StationParkLimit)
	f.exec(`INSERT INTO v2_voice.media_attempts
		(tenant_id,binding,queue_id,call_id,agent_id,offered_revision,code_digest,requested_at,
		 station_leg,station_deadline,dispatched_at,dispatch_deadline)
		VALUES ($1,$2,$3,$4,$5,1,$6,$7,$8,$9,$10,$11)`,
		f.b.tenant, f.b.id, f.b.queue, f.call, f.agent, strings.Repeat("b", 64), f.park, f.station,
		stationDeadline, f.dispatch, stationDeadline.Add(-500*time.Millisecond))
	return f
}

func settlementUUID(t *testing.T) string {
	t.Helper()
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		t.Fatal(err)
	}
	data[6] = data[6]&0x0f | 0x40
	data[8] = data[8]&0x3f | 0x80
	id := hex.EncodeToString(data[:])
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}

func (f *settlementFixture) fact(kind, leg, peer string, at time.Time) voicewire.Event {
	event := voicewire.Event{Version: voicewire.Version, Kind: kind, Binding: f.b.id, Observation: f.observation, Leg: leg, Peer: peer, At: at}
	if leg != "" {
		event.Core = f.core
	}
	if kind == "end" {
		event.Reason = "caller_hangup"
	}
	return event
}

func (f *settlementFixture) receive(kind, leg, peer string, at time.Time, want string) {
	f.t.Helper()
	got, err := receiveFact(f.ctx, f.tx, f.b, f.enabled, f.fact(kind, leg, peer, at), f.clock())
	if err != nil || got != want {
		f.t.Fatalf("%s: got %q, %v, want %q", kind, got, err, want)
	}
}

func (f *settlementFixture) disable() {
	f.t.Helper()
	f.exec(`RESET ROLE`)
	f.exec(`UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
		WHERE tenant_id=$1 AND generation=$2`, f.b.tenant, f.b.id)
	f.exec(`SET LOCAL ROLE v2_routing`)
	f.enabled = false
}

func (f *settlementFixture) advance() {
	f.t.Helper()
	if err := advance(f.ctx, f.tx, f.b); err != nil {
		f.t.Fatal(err)
	}
}

func (f *settlementFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.tx.ExecContext(f.ctx, query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *settlementFixture) scan(query string, args []any, out ...any) {
	f.t.Helper()
	if err := f.tx.QueryRowContext(f.ctx, query, args...).Scan(out...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *settlementFixture) clock() time.Time {
	f.t.Helper()
	var now time.Time
	f.scan(`SELECT clock_timestamp()`, nil, &now)
	return now.UTC()
}

type settlementSnapshot struct {
	state, work, outcome, event                   string
	revision, events                              int
	confirmed, finished, capacity                 bool
	callerDeadline, stationDeadline, dispatchTime time.Time
	stationEnded, stationSettle, mediaDeadline    sql.NullTime
}

func (f *settlementFixture) snapshot() settlementSnapshot {
	f.t.Helper()
	var s settlementSnapshot
	f.scan(`SELECT c.state,i.state,coalesce(c.outcome,''),i.revision,
		m.confirmed_at IS NOT NULL,m.finished_at IS NOT NULL,
		a.available AND NOT EXISTS (SELECT FROM v2_routing.interactions open_work
			WHERE open_work.tenant_id=a.tenant_id AND open_work.assigned_agent_id=a.agent_id
			AND open_work.state IN ('offered','connecting','active','wrap_up')),
		c.deadline,m.station_deadline,m.dispatched_at,m.station_ended_at,m.station_settle_at,c.media_deadline,
		(SELECT count(*) FROM v2_routing.outbox o WHERE o.tenant_id=i.tenant_id AND o.interaction_id=i.id),
		coalesce((SELECT min(event_kind) FROM v2_routing.outbox o
			WHERE o.tenant_id=i.tenant_id AND o.interaction_id=i.id),'')
		FROM v2_voice.calls c
		JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
		JOIN v2_voice.media_attempts m ON m.tenant_id=c.tenant_id AND m.call_id=c.id
		JOIN v2_routing.agent_state a ON a.tenant_id=m.tenant_id AND a.agent_id=m.agent_id
		WHERE c.tenant_id=$1 AND c.id=$2`, []any{f.b.tenant, f.call}, &s.state, &s.work, &s.outcome, &s.revision,
		&s.confirmed, &s.finished, &s.capacity, &s.callerDeadline, &s.stationDeadline, &s.dispatchTime,
		&s.stationEnded, &s.stationSettle, &s.mediaDeadline, &s.events, &s.event)
	return s
}

func (f *settlementFixture) assertClosed(work, outcome, event string) {
	f.t.Helper()
	s := f.snapshot()
	if s.state != "closed" || s.work != work || s.outcome != outcome || s.event != event ||
		s.revision != 3 || !s.finished || !s.capacity || s.confirmed || s.events != 1 {
		f.t.Fatalf("want %s/%s/%s and one capacity release: %+v", work, outcome, event, s)
	}
}
