package voice

import (
	"bytes"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	rec "projectpoutinev2/internal/recordingevidence"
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
	f := newSettlementFixture(t, db, 5*time.Second)
	f.receive("bridged", f.caller, f.station, f.dispatch, "accepted")
	f.exec("RESET ROLE")
	user := settlementUUID(t)
	tenant := f.b.tenant
	f.exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
 VALUES ($1,$2,'review-recording@example.test','Review','quality',decode('00','hex'),decode('00','hex'))`, tenant, user)
	if err = f.tx.Commit(); err != nil {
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
	r.In = bytes.Repeat([]byte{0x80}, 1600)
	r.Out = bytes.Repeat([]byte{0xff}, 1600)
	r.State = "final"
	report("saved")
	report("saved")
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
	if err = s.RecordingGrant(ctx, tenant, f.agent, user, f.b.queue, true); err != nil {
		t.Fatal(err)
	}
	if items, err := s.Recordings(ctx, tenant, user); err != nil || len(items) != 1 || items[0].Interaction != f.interaction {
		t.Fatal(items, err)
	}
	if wav, err := s.PlayRecording(ctx, tenant, user, a.Attempt); err != nil || !bytes.Equal(wav, recordingWave(r.In, r.Out)) {
		t.Fatal("playback", err)
	}
	if err = s.RecordingGrant(ctx, tenant, f.agent, user, f.b.queue, false); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PlayRecording(ctx, tenant, user, a.Attempt); err == nil {
		t.Fatal("revoked")
	}
}
