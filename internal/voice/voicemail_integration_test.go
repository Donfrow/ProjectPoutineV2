package voice

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/workflow"
)

func TestVoicemailExpiryPostgres(t *testing.T) {
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an isolated V2 database with the voice route disabled")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := newSettlementFixture(t, db, 5*time.Second)
	id := settlementUUID(t)
	f.exec(`INSERT INTO v2_voice.voicemail_assets
		(tenant_id,id,call_id,binding,queue_id,observation_id,digest,nonce,sealed,recorded_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,clock_timestamp())`, f.b.tenant, id, f.call, f.b.id, f.b.queue,
		f.observation, bytes.Repeat([]byte{0x34}, 32), bytes.Repeat([]byte{0x56}, 12), make([]byte, 16060))
	item, err := routing.EnqueueVoicemail(f.ctx, f.tx, f.b.tenant, f.b.queue, id)
	if err != nil || item.Channel != "voicemail" || item.State != "pending" || item.VoiceCanAnswer {
		t.Fatalf("archive did not create asynchronous voicemail: %v", err)
	}
	f.exec(`UPDATE v2_voice.voicemail_assets SET interaction_id=$3 WHERE tenant_id=$1 AND id=$2`, f.b.tenant, id, item.ID)
	f.exec("RESET ROLE")
	f.exec(`UPDATE v2_voice.voicemail_assets SET expires_at=clock_timestamp()-interval '1 second' WHERE tenant_id=$1 AND id=$2`, f.b.tenant, id)
	f.exec("SET LOCAL ROLE v2_routing")
	for range 2 {
		if err := routing.ExpireVoicemail(f.ctx, f.tx, f.b.tenant); err != nil {
			t.Fatal(err)
		}
	}
	var state string
	var retired int
	f.scan(`SELECT state FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, []any{f.b.tenant, item.ID}, &state)
	f.scan(`SELECT count(*) FROM v2_routing.outbox WHERE tenant_id=$1 AND interaction_id=$2 AND event_kind='interaction.abandoned'`,
		[]any{f.b.tenant, item.ID}, &retired)
	if state != "abandoned" || retired != 1 {
		t.Fatalf("expired work settled as %q with %d events", state, retired)
	}
}

func TestVoicemailExactUploadPostgres(t *testing.T) {
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an isolated V2 database with the voice route disabled")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := newSettlementFixture(t, db, 5*time.Second)
	f.exec(`UPDATE v2_voice.calls SET interaction_id=NULL WHERE tenant_id=$1 AND id=$2`, f.b.tenant, f.call)
	f.exec("RESET ROLE")
	f.exec(`DELETE FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, f.b.tenant, f.interaction)
	queue, _ := json.Marshal(map[string]string{"queueId": f.b.queue})
	pinWorkflowFixture(t, f, workflow.Graph{Revision: "1", Channel: "voice", Role: "standard", Nodes: []workflow.Node{
		{ID: "start", Kind: "start", Exits: map[string]string{"next": "cue"}},
		{ID: "cue", Kind: "audio", Config: json.RawMessage(`{}`), Exits: map[string]string{"next": "record"}},
		{ID: "record", Kind: "voicemail", Config: queue},
	}}, true)
	f.exec(`UPDATE v2_voice.workflow_bindings SET voicemail_enabled=true WHERE binding=$1`, f.b.id)
	f.exec("SET LOCAL ROLE v2_routing")
	f.advance()
	var cue string
	f.scan(`UPDATE v2_voice.workflow_effects SET claimed_at=clock_timestamp() WHERE tenant_id=$1 AND call_id=$2
		AND node_id='cue' RETURNING operation`, []any{f.b.tenant, f.call}, &cue)
	played := f.fact("workflow_effect", f.caller, "", f.clock())
	played.Workflow, played.Reason = cue, "played"
	if status, err := receiveFact(f.ctx, f.tx, f.b, true, played, f.clock()); status != "accepted" || err != nil {
		t.Fatalf("cue completion %q, %v", status, err)
	}
	f.advance()
	var operation string
	f.scan(`UPDATE v2_voice.workflow_effects SET claimed_at=clock_timestamp()-interval '2 seconds'
		WHERE tenant_id=$1 AND call_id=$2 AND node_id='record' RETURNING operation`, []any{f.b.tenant, f.call}, &operation)
	archive := New(db)
	if err := archive.ConfigureVoicemail(strings.Repeat("15", 32)); err != nil {
		t.Fatal(err)
	}
	property := voicewire.VoicemailUpload{Binding: f.b.id, Observation: f.observation, Core: f.core,
		Caller: f.caller, Operation: operation, At: f.clock(), PCMU: bytes.Repeat([]byte{0x8f, 0x0f}, 4000)}
	wav, _ := voicemailWAV(property.PCMU)
	verify := func(proof voicewire.VoicemailUpload, plain []byte, want string) {
		t.Helper()
		result, err := archive.receiveVoicemailTx(f.ctx, f.tx, f.b, proof, f.call, plain, sha256.Sum256(plain))
		if err != nil || result != want {
			t.Fatalf("archive result %q, %v, want %q", result, err, want)
		}
	}
	verify(property, wav, "accepted")
	verify(property, wav, "accepted")
	altered := property
	altered.At = altered.At.Add(time.Millisecond)
	verify(altered, wav, "conflict")
	altered = property
	altered.Observation = settlementUUID(t)
	verify(altered, wav, "conflict")
	different, _ := voicemailWAV(bytes.Repeat([]byte{0x89, 0x09}, 4000))
	verify(property, different, "conflict")
	var interaction string
	var sealed []byte
	f.scan(`SELECT interaction_id,sealed FROM v2_voice.voicemail_assets WHERE tenant_id=$1 AND id=$2`, []any{f.b.tenant, operation}, &interaction, &sealed)
	if len(sealed) != len(wav)+16 || bytes.Contains(sealed, wav[:44]) {
		t.Fatal("recorded audio was not stored as a sealed body")
	}
	f.exec(`UPDATE v2_voice.voicemail_assets SET sealed=NULL,purged_at=clock_timestamp() WHERE tenant_id=$1 AND id=$2`, f.b.tenant, operation)
	verify(property, wav, "retired")
	var tasks int
	f.scan(`SELECT count(*) FROM v2_routing.interactions WHERE tenant_id=$1 AND work_kind='voicemail'`, []any{f.b.tenant}, &tasks)
	if tasks != 1 {
		t.Fatalf("archive created %d tasks", tasks)
	}
}
