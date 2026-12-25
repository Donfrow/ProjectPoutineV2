package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"

	"projectpoutinev2/internal/schedule"
	"projectpoutinev2/internal/workflow"
	"projectpoutinev2/internal/workflowauthor"
)

// SCH-3, REF-5, INV-3. Rehearse against the actual published graph through
// the tenant gateway. Deleting mutable sources cannot alter an admitted run.
func testWorkflowResources(t *testing.T, f coreFixture) {
	t.Helper()
	encode := func(v any) string { b, err := json.Marshal(v); coreCheck(t, err); return string(b) }
	const graph = `{"channel":"voice","role":"standard","nodes":[
        {"id":"start","kind":"start","exits":{"next":"hours"}},
        {"id":"hours","kind":"schedule","config":{"mode":"weekly","zone":"UTC","checkAtVariable":"instant","intervals":[]},
         "exits":{"open":"welcome","closed":"done","otherwise":"done"}},
        {"id":"welcome","kind":"audio","config":{},"exits":{"next":"menu"}},
        {"id":"menu","kind":"menu","config":{"digit":"1"},"exits":{"digit:1":"done","error":"done","noInput":"done"}},
        {"id":"done","kind":"disconnect"}]}`
	var def workflowauthor.Detail
	f.call(f.admin, "admin/workflows", `{"name":"Rehearsal","graph":`+graph+"}", 201, &def)
	base := "admin/workflows/" + def.ID
	f.call(f.admin, base+"/publish-voice", `{"expectedHead":1,"expectedActive":0}`, 200, nil)
	var scheduleRef schedule.Definition
	f.call(f.admin, "admin/schedules", `{"name":"Rehearsal hours","zone":"America/Toronto","weekly":[{"day":7,"start":"01:00","end":"02:00"}],"exceptions":[]}`, 200, &scheduleRef)
	wave := mediaFixtureWAV()
	var asset mediaAsset
	f.call(f.admin, "admin/media-library/upload", encode(map[string]any{"name": "Rehearsal cue", "audio": wave}), 200, &asset)
	start := workflowauthor.RehearsalInput{RequestID: "ab400000-0000-4000-8000-000000000001", ExpectedActive: 1,
		At: "2026-11-01T05:15:00Z", ScheduleID: scheduleRef.ID, ScheduleVersion: 1, PromptID: asset.ID, PromptVersion: 1}
	launch := base + "/rehearsals"
	saved := launch + "/" + start.RequestID
	step := saved + "/advance"
	f.call(f.member, launch, encode(start), 403, nil)
	f.call(f.admin+"; "+f.foreign, launch, encode(start), 401, nil)
	f.call(f.foreign, launch, encode(start), 404, nil)
	invalid := start
	invalid.PromptID = f.task
	f.call(f.admin, launch, encode(invalid), 404, nil)
	invalid = start
	invalid.ScheduleVersion = 2
	f.call(f.admin, launch, encode(invalid), 409, nil)
	invalid = start
	invalid.PromptVersion = 2
	f.call(f.admin, launch, encode(invalid), 409, nil)
	var run workflowauthor.Rehearsal
	f.call(f.admin, launch, encode(start), 200, &run)
	if !run.Decision.Open || run.Status != "prompt_review" || run.Sequence != 1 || run.PromptDigest != asset.Digest || run.NodeID != "welcome" {
		t.Fatal("rehearsal failed to use the pinned calendar and prompt")
	}
	var library workflowauthor.RehearsalLibrary
	f.call(f.admin, "admin/rehearsals", "", 200, &library)
	if len(library.Workflows) == 0 || len(library.Saved) != 1 || library.Saved[0].RequestID != start.RequestID {
		t.Fatal("saved rehearsal absent from library")
	}
	f.call(f.foreign, saved, "", 404, nil)
	f.call(f.foreign, saved+"/prompt", "", 404, nil)
	f.call(f.member, saved+"/prompt", "", 403, nil)
	// A known digest alone cannot bypass the cue request.
	f.call(f.admin, step, encode(workflowauthor.RehearsalStep{Sequence: 1, NodeID: "welcome", Outcome: workflow.VoiceReviewed, PromptDigest: run.PromptDigest}), 409, nil)

	// Replace the active publication and retire both input records.
	f.call(f.admin, base+"/save", `{"expectedHead":1,"graph":`+graph+"}", 200, nil)
	f.call(f.admin, base+"/publish-voice", `{"expectedHead":2,"expectedActive":1}`, 200, nil)
	f.call(f.admin, "admin/schedules/remove", fmt.Sprintf(`{"id":%q,"version":1}`, scheduleRef.ID), 200, nil)
	f.call(f.admin, "admin/media-library/remove", fmt.Sprintf(`{"id":%q,"version":1}`, asset.ID), 200, nil)
	f.call(f.admin, launch, encode(start), 200, nil)
	invalid = start
	invalid.RequestID = "ab400000-0000-4000-8000-000000000002"
	f.call(f.admin, launch, encode(invalid), 409, nil)
	invalid.ExpectedActive = 2
	f.call(f.admin, launch, encode(invalid), 404, nil)
	var cue struct {
		Audio  []byte
		SHA256 string
	}
	f.call(f.admin, saved+"/prompt", "", 200, &cue)
	if !bytes.Equal(cue.Audio, wave) || cue.SHA256 != fmt.Sprintf("%x", sha256.Sum256(wave)) {
		t.Fatal("retired prompt lost or changed")
	}
	ack := workflowauthor.RehearsalStep{Sequence: 1, NodeID: "welcome", Outcome: workflow.VoiceReviewed}
	f.call(f.admin, step, encode(ack), 409, nil)
	ack.PromptDigest = cue.SHA256
	f.call(f.foreign, step, encode(ack), 404, nil)
	f.call(f.admin, step, encode(ack), 200, nil)
	f.call(f.admin, step, encode(ack), 200, nil)
	f.call(f.admin, saved+"/prompt", "", 409, nil)
	var resumed workflowauthor.Rehearsal
	f.call(f.admin, saved, "", 200, &resumed)
	if resumed.Sequence != 2 || resumed.Status != "menu_choice" || resumed.ExpectedActive != 1 || !resumed.Decision.Open {
		t.Fatal("resume changed a pinned input")
	}
	choice := workflowauthor.RehearsalStep{Sequence: 2, NodeID: "menu", Outcome: workflow.VoiceAlternative}
	f.call(f.admin, step, encode(choice), 422, nil)
	// Conflicting replies on different gateway requests must never append twice.
	results := make(chan int, 2)
	for _, outcome := range []workflow.VoiceOutcome{workflow.VoiceChosen, workflow.VoiceNoInput} {
		choice.Outcome = outcome
		body := encode(choice)
		go func() {
			resp, err := f.client.Do(coreQARequest(f.base, f.admin, step, body))
			if err != nil {
				results <- 0
				return
			}
			resp.Body.Close()
			results <- resp.StatusCode
		}()
	}
	a, b := <-results, <-results
	if !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatalf("choice race returned %d and %d", a, b)
	}
	var done workflowauthor.Rehearsal
	f.call(f.admin, saved, "", 200, &done)
	if done.Status != "completed" || len(done.Trace) != 5 || done.Trace[2].Exit != "reviewed" {
		t.Fatal("saved outcome not recovered")
	}
	var count int
	coreCheck(t, f.db.QueryRowContext(t.Context(), "SELECT count(*) FROM v2_workflow.rehearsal_steps WHERE tenant_id=$1 AND request_id=$2", f.tenant, start.RequestID).Scan(&count))
	if count != 2 {
		t.Fatalf("expected two checkpoints, got %d", count)
	}
	t.Log("IVR rehearsal passed immutable inputs, safe retirement, authorized review, idempotent resume and conflicting menu outcomes")
}
