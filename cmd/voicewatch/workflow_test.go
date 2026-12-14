package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestNativeWorkflowProjectionRetainsOnlySemanticInput(t *testing.T) {
	original := strings.NewReplacer("7002", "7003", eslObservationID, eslAdmissionID).Replace(testESLCallEvent("DTMF"))
	operation := testLeg(8)
	active := eslAdd(original, `"`+workflowMarkerHeader+`":"`+operation+`","DTMF-Source":"RTP"`)
	for _, input := range []struct{ digit, result string }{{"1", "chosen"}, {"2", "alternative"}, {"8", "invalid"}, {"#", "invalid"}} {
		e, err := decodeESLEvent([]byte(eslAdd(active, `"DTMF-Digit":"`+input.digit+`"`)))
		if err != nil || e.Kind != "workflow_effect" || e.WorkflowResult != input.result || e.WorkflowMarker != operation || !e.Admission {
			t.Fatalf("unexpected native semantic projection: %+v %v", e, err)
		}
	}
	for _, wrong := range []string{
		original,
		eslAdd(strings.Replace(active, "RTP", "APP", 1), `"DTMF-Digit":"1"`),
		eslAdd(strings.Replace(active, "7003", "7004", 1), `"DTMF-Digit":"1"`),
		eslAdd(active, `"DTMF-Digit":"1","DTMF-Digit":"1"`),
	} {
		if e, err := decodeESLEvent([]byte(wrong)); err != nil || e.Kind != "" {
			t.Fatalf("unexpected early, injected, wrong-leg or duplicate input: %+v %v", e, err)
		}
	}
	playback := strings.Replace(original, "DTMF", "PLAYBACK_STOP", 1)
	playback = eslAdd(playback, `"`+workflowMarkerHeader+`":"`+operation+
		`","Event-Calling-Function":"switch_ivr_play_file","Playback-File-Path":"`+workflowTone+
		`","Playback-File-Type":"tone_stream","Playback-Status":"done"`)
	if e, err := decodeESLEvent([]byte(playback)); err != nil || e.WorkflowResult != "played" {
		t.Fatalf("fixed completed tone not projected: %+v %v", e, err)
	}
	holdPlayback := strings.Replace(playback, workflowTone, workflowHoldTone, 1)
	if e, err := decodeESLEvent([]byte(holdPlayback)); err != nil || e.WorkflowResult != "elapsed" {
		t.Fatalf("fixed native hold treatment completion not projected: %+v %v", e, err)
	}
	for _, wrong := range []string{
		strings.Replace(playback, "440", "880", 1),
		strings.Replace(playback, "done", "break", 1),
	} {
		if e, err := decodeESLEvent([]byte(wrong)); err != nil || e.Kind != "" {
			t.Fatalf("unqualified playback completion entered the workflow: %+v %v", e, err)
		}
	}
}

func TestWorkflowOutcomesRemainScopedToTheExactEffectMode(t *testing.T) {
	for _, trial := range []struct {
		kind, input, want string
		two               bool
	}{
		{"audio", "elapsed", "", false},
		{"musicOnHold", "played", "", false},
		{"musicOnHold", "elapsed", "elapsed", false},
		{"menu", "elapsed", "", false},
		{"menu", "alternative", "invalid", false},
		{"menu", "alternative", "alternative", true},
		{"menu", "chosen", "chosen", true},
	} {
		command := voicewire.WorkflowCommand{Kind: trial.kind, TwoChoices: trial.two}
		if outcome := scopedWorkflowResult(command, trial.input); outcome != trial.want {
			t.Errorf("mode %q and input %q got %q, want %q", trial.kind, trial.input, outcome, trial.want)
		}
	}
}

func TestNativeWorkflowDispatchAndProofFenceOldOrDuplicateEffects(t *testing.T) {
	spool, end, now := endFixture(t)
	if err := spool.acknowledge(voicewire.Receipt{ID: spool.state.Active.ID(), Outcome: "accepted"}); err != nil {
		t.Fatal(err)
	}
	if err := spool.observe(observationEvent{Kind: "park", CoreID: end.Core, LegID: end.Caller, At: now}, now); err != nil {
		t.Fatal(err)
	}
	if claim, ok := spool.workflowClaim(now); !ok || claim.Core != end.Core || claim.Observation != end.Observation {
		t.Fatalf("matching original park did not expose a workflow claim: %+v", claim)
	}
	cue := voicewire.WorkflowCommand{Operation: testLeg(6), Observation: end.Observation, Core: end.Core,
		Caller: end.Caller, Kind: "audio", Deadline: now.Add(3 * time.Second)}
	menu := cue
	menu.Operation, menu.Kind = testLeg(7), "menu"
	writes := 0
	dispatch := func(command voicewire.WorkflowCommand) {
		t.Helper()
		if err := spool.dispatchWorkflow(command, now, func() error {
			writes++
			disk, err := loadDeliverySpool(spool.dir)
			if err != nil || len(disk.state.WorkflowDispatches) != writes ||
				disk.state.WorkflowDispatches[writes-1].Command.Operation != command.Operation {
				t.Fatalf("workflow write lacked durable exact intent: %v", err)
			}
			return errors.New("native write result unknown")
		}); err != nil {
			t.Fatal(err)
		}
	}
	observe := func(command voicewire.WorkflowCommand, result string) {
		t.Helper()
		if err := spool.observe(observationEvent{Kind: "workflow_effect", CoreID: command.Core, LegID: command.Caller,
			At: now.Add(time.Millisecond), WorkflowMarker: command.Operation, WorkflowResult: result}, now); err != nil {
			t.Fatal(err)
		}
	}
	observe(menu, "chosen")
	short := cue
	short.Deadline = now.Add(500 * time.Millisecond)
	dispatch(short)
	dispatch(cue)
	dispatch(cue)
	dispatch(menu)
	observe(cue, "chosen")
	var proofs []voicewire.Event
	for _, e := range spool.state.Pending {
		if e.Kind == "workflow_effect" {
			proofs = append(proofs, e)
		}
	}
	if writes != 1 || len(proofs) != 0 {
		t.Fatalf("early menu, short cue, unknown replay or wrong result entered workflow: writes=%d proofs=%d", writes, len(proofs))
	}
	observe(cue, "played")
	observe(cue, "played")
	dispatch(menu)
	observe(cue, "invalid")
	observe(menu, "invalid")
	observe(menu, "chosen")
	for _, e := range spool.state.Pending {
		if e.Kind == "workflow_effect" {
			proofs = append(proofs, e)
		}
	}
	if writes != 2 || len(proofs) != 1 || proofs[0].Reason != "played" || proofs[0].Workflow != cue.Operation ||
		spool.state.WorkflowDispatches[1].Proven {
		t.Fatalf("unarmed menu consumed a proof or exact playback was lost: writes=%d proofs=%+v", writes, proofs)
	}
}

func TestMenuArmPrecedesSemanticProofAndNeverOutranksCallerEnd(t *testing.T) {
	spool, end, now := endFixture(t)
	if err := spool.acknowledge(voicewire.Receipt{ID: spool.state.Active.ID(), Outcome: "accepted"}); err != nil {
		t.Fatal(err)
	}
	if err := spool.observe(observationEvent{Kind: "park", CoreID: end.Core, LegID: end.Caller, At: now}, now); err != nil {
		t.Fatal(err)
	}
	menu := voicewire.WorkflowCommand{Operation: testLeg(6), Observation: end.Observation, Core: end.Core,
		Caller: end.Caller, Kind: "menu", Deadline: now.Add(3 * time.Second)}
	if err := spool.dispatchWorkflow(menu, now, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	disk, err := loadDeliverySpool(spool.dir)
	if err != nil || len(disk.state.WorkflowDispatches) != 1 {
		t.Fatalf("cannot reload armed dispatch: %v", err)
	}
	armed := disk.state.WorkflowDispatches[0]
	if !armed.Armed || armed.ArmedAt == nil || len(disk.state.Pending) != 2 || disk.state.Pending[1].Kind != "workflow_armed" ||
		!armed.ArmedAt.Equal(disk.state.Pending[1].At) {
		t.Fatalf("arm receipt and timestamp did not survive together: %+v", armed)
	}
	input := observationEvent{Kind: "workflow_effect", CoreID: end.Core, LegID: end.Caller,
		At: armed.ArmedAt.Add(-time.Microsecond), WorkflowMarker: menu.Operation, WorkflowResult: "chosen"}
	if err := spool.observe(input, *armed.ArmedAt); err != nil {
		t.Fatal(err)
	}
	if spool.state.WorkflowDispatches[0].Proven || len(spool.state.Pending) != len(disk.state.Pending) {
		t.Fatal("pre-arm native timestamp consumed the menu proof")
	}
	input.At = *armed.ArmedAt
	if err := spool.observe(input, *armed.ArmedAt); err != nil {
		t.Fatal(err)
	}
	ended := armed.ArmedAt.Add(time.Millisecond)
	if err := spool.observe(observationEvent{Kind: "hangup", CoreID: end.Core, LegID: end.Caller, At: ended,
		EndReason: "caller_hangup"}, ended); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"end", "workflow_armed", "workflow_effect"} {
		e, ok := spool.next()
		if !ok || e.Kind != kind {
			t.Fatalf("wrong terminal/arm/effect order: got %+v, want %s", e, kind)
		}
		if err := spool.acknowledge(voicewire.Receipt{ID: e.ID(), Outcome: "accepted"}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMenuSilenceRequiresArmedContinuousParkAndLosesToCapturedInput(t *testing.T) {
	for _, trial := range []struct {
		name, proof string
		armed       bool
		transition  string
	}{
		{"armed silence", "no_input", true, ""},
		{"timely input captured after deadline", "chosen", true, "late-receipt"},
		{"legacy armed journal", "no_input", true, "legacy"},
		{"unknown arm", "", false, ""},
		{"retired observation", "", true, "retire"},
		{"terminal caller", "", true, "hangup"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			spool, end, now := endFixture(t)
			if err := spool.observe(observationEvent{Kind: "park", CoreID: end.Core, LegID: end.Caller, At: now}, now); err != nil {
				t.Fatal(err)
			}
			menu := voicewire.WorkflowCommand{Operation: testLeg(6), Observation: end.Observation, Core: end.Core,
				Caller: end.Caller, Kind: "menu", Deadline: now.Add(2 * time.Second)}
			if err := spool.dispatchWorkflow(menu, now, func() error {
				if !trial.armed {
					return errors.New("unknown native marker outcome")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := spool.expireWorkflowMenus(menu.Deadline.Add(workflowInputGrace - time.Microsecond)); err != nil {
				t.Fatal(err)
			}
			for _, event := range spool.state.Pending {
				if event.Kind == "workflow_effect" {
					t.Fatal("observer finalized silence before the grace finished")
				}
			}
			switch trial.transition {
			case "late-receipt":
				if err := spool.observe(observationEvent{Kind: "workflow_effect", CoreID: end.Core, LegID: end.Caller,
					At: menu.Deadline, WorkflowMarker: menu.Operation, WorkflowResult: "chosen"},
					menu.Deadline.Add(50*time.Millisecond)); err != nil {
					t.Fatal(err)
				}
			case "legacy":
				spool.state.WorkflowDispatches[0].ArmedAt = nil
				if err := spool.persist(spool.state); err != nil {
					t.Fatal(err)
				}
				legacy, err := loadDeliverySpool(spool.dir)
				if err != nil {
					t.Fatal(err)
				}
				legacy.parked = spool.parked
				spool = legacy
				at := menu.Deadline.Add(-time.Millisecond)
				if err := spool.observe(observationEvent{Kind: "workflow_effect", CoreID: end.Core, LegID: end.Caller,
					At: at, WorkflowMarker: menu.Operation, WorkflowResult: "chosen"}, at); err != nil {
					t.Fatal(err)
				}
			case "retire":
				if err := spool.retire(menu.Deadline); err != nil {
					t.Fatal(err)
				}
			case "hangup":
				if err := spool.observe(observationEvent{Kind: "hangup", CoreID: end.Core, LegID: end.Caller,
					At: menu.Deadline, EndReason: "caller_hangup"}, menu.Deadline); err != nil {
					t.Fatal(err)
				}
			}
			for repeat := range 2 {
				if err := spool.expireWorkflowMenus(menu.Deadline.Add(workflowInputGrace + time.Duration(repeat)*time.Millisecond)); err != nil {
					t.Fatal(err)
				}
			}
			var outcomes []string
			for _, event := range spool.state.Pending {
				if event.Kind == "workflow_effect" {
					outcomes = append(outcomes, event.Reason)
				}
			}
			if len(outcomes) > 1 || strings.Join(outcomes, ",") != trial.proof {
				t.Fatalf("outcome=%v want %q", outcomes, trial.proof)
			}
		})
	}
}
