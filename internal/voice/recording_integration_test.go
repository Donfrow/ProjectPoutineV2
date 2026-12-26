package voice

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	rec "projectpoutinev2/internal/recordingevidence"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

func TestRecordingPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if os.Getenv("V2_NATIVE_CONTROLS_TEST") != "1" || dsn != "host=/var/run/postgresql dbname=ppv2_offer_qa_next user=postgres sslmode=disable" {
		t.Skip("requires isolated extended database")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, scenario := range []string{"playback", "withdrawal", "disconnect", "transfer"} {
		t.Run(scenario, func(t *testing.T) { testRecordingScenario(t, db, dsn, scenario) })
	}
}

func testRecordingScenario(t *testing.T, db *sql.DB, dsn, scenario string) {
	f := newSettlementFixture(t, db, 5*time.Second)
	f.receive("bridged", f.caller, f.station, f.dispatch, "accepted")
	f.exec("RESET ROLE")
	user, admin := settlementUUID(t), settlementUUID(t)
	tenant := f.b.tenant
	target := settlementUUID(t)
	var revision int64
	if scenario == "transfer" {
		f.exec("INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES ($1,$2,'Recording transfer')", tenant, target)
		f.exec("UPDATE v2_voice.bindings SET transfer_agent_id=$2,transfer_queue_id=$3 WHERE generation=$1", f.b.id, f.agent, target)
		f.scan("SELECT revision FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2", []any{tenant, f.interaction}, &revision)
	}
	f.exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
 VALUES ($1,$2,'review-recording@example.test','Review','quality',decode('00','hex'),decode('00','hex')),
 ($1,$3,'admin-recording@example.test','Admin','admin',decode('00','hex'),decode('00','hex'))`, tenant, user, admin)
	if err := f.tx.Commit(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.Exec(`UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp() WHERE generation=$1 AND enabled`, f.b.id); err != nil {
			t.Error(err)
		}
	}()
	restricted, err := sql.Open("pgx", dsn+" role=v2_routing")
	if err != nil {
		t.Fatal(err)
	}
	defer restricted.Close()
	s := New(restricted)
	if err := s.ConfigureVoicemail(strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	ctx := f.ctx
	if _, err = s.RecordingControl(ctx, tenant, user, f.interaction, "consent", 0); err == nil {
		t.Fatal("wrong owner")
	}
	a, err := s.RecordingControl(ctx, tenant, f.agent, f.interaction, "status", 0)
	if err != nil || a.Mode != "off" {
		t.Fatal(a, err)
	}
	r := rec.NativeReport{Claim: voicewire.Claim{Version: voicewire.Version, Binding: f.b.id, Observation: f.observation, Core: f.core}, Attempt: a.Attempt, Caller: f.caller, Station: f.station, State: "idle"}
	report := func(want string) {
		t.Helper()
		d, err := s.RecordingReport(ctx, r)
		if err != nil || d.Mode != want {
			t.Fatal("report", d, err, want)
		}
	}
	report("off")
	for i, action := range []string{"consent", "pause", "resume"} {
		status, err := s.RecordingControl(ctx, tenant, f.agent, f.interaction, action, int64(i))
		if err != nil || status.Revision != int64(i+1) {
			t.Fatal(action, status, err)
		}
		report(status.Mode)
		r.State, r.Revision = status.Mode, status.Revision
		report(status.Mode)
	}
	// REC-5. Neither delayed pause evidence nor a wrong-mode reply to the
	// current revision may acknowledge a new pause across a resume.
	pause, err := s.RecordingControl(ctx, tenant, f.agent, f.interaction, "pause", 3)
	if err != nil || pause.Revision != 4 {
		t.Fatal(pause, err)
	}
	for _, old := range []rec.NativeReport{
		{State: "paused", Revision: 2}, {State: "failed", Revision: 2},
		{State: "recording", Revision: 4},
	} {
		delayed := r
		delayed.State, delayed.Revision = old.State, old.Revision
		reply, err := s.RecordingReport(ctx, delayed)
		if err != nil || reply.Mode != "paused" || reply.Revision != 4 {
			t.Fatal("expected current command", reply, err)
		}
		status, err := s.RecordingControl(ctx, tenant, f.agent, f.interaction, "status", 0)
		if err != nil || status.State != "recording" || status.Mode != "paused" {
			t.Fatal("false pause confirmation", status, err)
		}
	}
	if _, err := s.RecordingControl(ctx, tenant, f.agent, f.interaction, "resume", 4); err == nil {
		t.Fatal("resume allowed before pause confirmation")
	}
	final := r
	final.In = bytes.Repeat([]byte{0x80}, 1600)
	final.Out = bytes.Repeat([]byte{0xff}, 1600)
	final.State = "final"
	if _, err := s.RecordingReport(ctx, final); !errors.Is(err, routing.ErrNotFound) {
		t.Fatal("active stale final", err)
	}
	if scenario == "disconnect" || scenario == "transfer" {
		if scenario == "transfer" {
			request := settlementUUID(t)
			if _, err := s.RequestTransfer(ctx, tenant, f.agent, f.interaction, revision, target, request); err != nil {
				t.Fatal(err)
			}
			status, err := s.RecordingControl(ctx, tenant, f.agent, f.interaction, "status", 0)
			if err != nil || !status.Transferring {
				t.Fatal("missing pending transfer", status, err)
			}
			if _, err := s.RecordingReport(ctx, final); !errors.Is(err, routing.ErrNotFound) {
				t.Fatal("unclaimed transfer allowed stale final", err)
			}
			cmd, err := s.ClaimTransfer(ctx, r.Claim)
			if err != nil || cmd.Request != request {
				t.Fatal("claim", err)
			}
		} else {
			if _, err = s.Receive(ctx, f.fact("end", f.caller, "", time.Now())); err != nil {
				t.Fatal(err)
			}
			report("stop")
		}
		r = final
		report("saved")
		report("saved")
		r.Revision++
		if _, err := s.RecordingReport(ctx, r); !errors.Is(err, routing.ErrNotFound) {
			t.Fatal("changed final revision", err)
		}
		return
	}
	r.State, r.Revision = "paused", 4
	report("paused")
	r = final
	r.Revision = 4
	report("saved")
	report("saved")
	if scenario == "withdrawal" {
		if _, err := s.RecordingControl(ctx, tenant, f.agent, f.interaction, "revoke", 4); err != nil {
			t.Fatal(err)
		}
		report("revoked")
		if _, err := s.RecordingControl(ctx, tenant, f.agent, f.interaction, "revoke", 5); err == nil {
			t.Fatal("repeat revoke must not advance the revision")
		}
		var erased bool
		if err := db.QueryRow(`SELECT recording_sealed IS NULL FROM v2_voice.media_attempts WHERE id=$1`, a.Attempt).Scan(&erased); err != nil || !erased {
			t.Fatal("revoked playback survived", err)
		}
		return
	}
	swapped := r
	swapped.In, swapped.Out = r.Out, r.In
	if _, err := s.RecordingReport(ctx, swapped); !errors.Is(err, routing.ErrNotFound) {
		t.Fatal("swapped channels despite identical mono mix", err)
	}
	r.In[0] = 0xff
	if _, err = s.RecordingReport(ctx, r); err == nil {
		t.Fatal("conflicting audio")
	}
	r.In[0] = 0x80
	if _, err = s.Receive(ctx, f.fact("end", f.caller, "", time.Now())); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PlayRecording(ctx, tenant, user, a.Attempt); err == nil {
		t.Fatal("missing grant")
	}
	if _, err := s.PlaybackGrants(ctx, tenant, f.agent); !errors.Is(err, routing.ErrNotFound) {
		t.Fatal("agent listed grants", err)
	}
	for _, set := range []func(context.Context, string, string, string, string, bool) error{s.RecordingGrant, s.SetVoicemailGrant} {
		for _, args := range [][4]string{{tenant, f.agent, user, f.b.queue}, {tenant, admin, f.agent, f.b.queue},
			{tenant, admin, user, settlementUUID(t)}, {settlementUUID(t), admin, user, f.b.queue}} {
			if err := set(ctx, args[0], args[1], args[2], args[3], true); !errors.Is(err, routing.ErrNotFound) {
				t.Fatal("invalid grant", err)
			}
		}
		for range 2 {
			if err := set(ctx, tenant, admin, user, f.b.queue, true); err != nil {
				t.Fatal(err)
			}
		}
		if err := set(ctx, tenant, f.agent, user, f.b.queue, false); !errors.Is(err, routing.ErrNotFound) {
			t.Fatal("agent revoked playback", err)
		}
	}
	grants, err := s.PlaybackGrants(ctx, tenant, admin)
	if err != nil || len(grants.Recording) != 1 || len(grants.Voicemail) != 1 {
		t.Fatal("missing grants", err)
	}
	if items, err := s.Recordings(ctx, tenant, user); err != nil || len(items) != 1 || items[0].Interaction != f.interaction {
		t.Fatal(items, err)
	}
	if wav, err := s.PlayRecording(ctx, tenant, user, a.Attempt); err != nil || !bytes.Equal(wav, recordingWave(r.In, r.Out)) {
		t.Fatal("playback", err)
	}
	// Race an authorization already in flight with the lifecycle writer.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::uuid::text,963634))`, tenant); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE v2_identity.users SET active=false WHERE tenant_id=$1 AND id=$2`, tenant, user); err != nil {
		t.Fatal(err)
	}
	attempt := make(chan error, 1)
	go func() { attempt <- s.RecordingGrant(ctx, tenant, admin, user, f.b.queue, true) }()
	for {
		var waiting bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE NOT granted AND locktype='advisory' AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-attempt; !errors.Is(err, routing.ErrNotFound) {
		t.Fatal("stale reviewer grant", err)
	}
	if _, err := s.PlayRecording(ctx, tenant, user, a.Attempt); !errors.Is(err, routing.ErrNotFound) {
		t.Fatal("inactive reviewer played audio", err)
	}
	for _, set := range []func(context.Context, string, string, string, string, bool) error{s.RecordingGrant, s.SetVoicemailGrant} {
		if err := set(ctx, tenant, admin, user, f.b.queue, false); err != nil {
			t.Fatal("inactive reviewer grant stuck", err)
		}
	}
	grants, err = s.PlaybackGrants(ctx, tenant, admin)
	if err != nil || len(grants.Recording)+len(grants.Voicemail) != 0 {
		t.Fatal("grant removal", err)
	}
	var changes int
	if err := db.QueryRow(`SELECT count(*) FROM v2_voice.recording_log WHERE tenant_id=$1 AND actor_id=$2 AND subject_id=$3`, tenant, admin, user).Scan(&changes); err != nil || changes != 4 {
		t.Fatal("grant audit count", changes, err)
	}
	if _, err := db.Exec(`UPDATE v2_identity.users SET active=(id=$2) WHERE tenant_id=$1 AND id IN ($2,$3)`, tenant, user, admin); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordingGrant(ctx, tenant, admin, user, f.b.queue, true); !errors.Is(err, routing.ErrNotFound) {
		t.Fatal("disabled admin granted playback", err)
	}
	if _, err = s.PlayRecording(ctx, tenant, user, a.Attempt); err == nil {
		t.Fatal("revoked")
	}
}
