package interactiontools

import (
	"reflect"
	"testing"
	"time"
)

func TestDurableSurveyRecovery(t *testing.T) {
	for _, exit := range []string{"complete", "abandoned", "timeout", "uncertain", "failed", "ineligible"} {
		t.Run(exit, func(t *testing.T) {
			f := finished()
			f.Completion.DurableSurvey = true
			now := time.Now().UTC()
			dir := t.TempDir()
			o := lab(t, dir, &f, &now)
			p, err := o.Complete(actor)
			if err != nil || p.Survey != "held" || p.Finalized || len(p.Runs) != 1 || !p.Deadline.Equal(now.Add(10*time.Minute)) || !p.ReleaseDeadline.Equal(now.Add(15*time.Minute)) {
				t.Fatal(p, err)
			}
			if o.Answer(actor, p.Runs[0].Operation, "rating", "1") != ErrConflict {
				t.Fatal("unclaimed")
			}
			r, err := o.ClaimNext(actor)
			if err != nil {
				t.Fatal(err)
			}
			if o.EndSurvey(actor, "timeout") != ErrConflict {
				t.Fatal("early timeout")
			}
			if o.Answer(actor, r.Operation, "rating", "9") != ErrDenied || o.Answer(actor, "wrong", "rating", "4") != ErrConflict {
				t.Fatal("invalid answer")
			}
			for range 2 {
				if err := o.Answer(actor, r.Operation, "rating", "4"); err != nil {
					t.Fatal(err)
				}
			}
			if o.Answer(actor, r.Operation, "rating", "2") != ErrConflict {
				t.Fatal("overwrite")
			}
			if err := o.Close(); err != nil {
				t.Fatal(err)
			}
			now = now.Add(5 * time.Minute)
			f.Completion.Layers[1].Near = nil
			o = lab(t, dir, &f, &now)
			recovered, err := o.Complete(actor)
			if err != nil || !recovered.Deadline.Equal(p.Deadline) || recovered.Answers["rating"] != "4" || recovered.Finalized {
				t.Fatal("recovery", recovered, err)
			}
			if _, err := o.ClaimNext(actor); err != ErrConflict {
				t.Fatal("replayed claim")
			}
			switch exit {
			case "complete", "failed":
				err = o.Finish(actor, r.Operation, exit)
			case "timeout":
				now = p.Deadline
			case "ineligible":
				f.Completion.Consent = false
			case "abandoned":
				f.Completion.CallerPresent = false
			default:
				err = o.EndSurvey(actor, exit)
			}
			if err != nil {
				t.Fatal(err)
			}
			if o.Answer(actor, r.Operation, "other", "1") != ErrConflict {
				t.Fatal("late answer")
			}
			final, err := o.Complete(actor)
			if err != nil || !final.Finalized || final.Reason != exit || final.Answers["rating"] != "4" || len(final.Runs) != 3 || final.Runs[1].Workflow.ID != "followup" || final.Runs[2].Trigger != "wrap" {
				t.Fatal(final, err)
			}
			f.Completion.CallerPresent = true
			f.Completion.Consent = true
			replay, err := o.Complete(actor)
			if err != nil || !reflect.DeepEqual(final, replay) {
				t.Fatal("terminal replay")
			}
			for _, trigger := range []string{"near_end", "wrap"} {
				run, err := o.ClaimNext(actor)
				if err != nil || run.Trigger != trigger || o.Finish(actor, run.Operation, "complete") != nil {
					t.Fatal(run, err)
				}
			}
			if _, err := o.ClaimNext(actor); err != ErrDenied {
				t.Fatal("duplicate post work")
			}
		})
	}
}

func TestDurableSurveyTombstone(t *testing.T) {
	f := finished()
	f.Completion.DurableSurvey = true
	now := time.Now()
	o := lab(t, t.TempDir(), &f, &now)
	for range 2 {
		if err := o.EndSurvey(actor, "uncertain"); err != nil {
			t.Fatal(err)
		}
	}
	if p, err := o.Complete(actor); err != nil || !p.Finalized || p.Survey != "ended" {
		t.Fatal(p, err)
	}
	if r, err := o.ClaimNext(actor); err != nil || r.Trigger != "near_end" {
		t.Fatal(r, err)
	}
}

func TestEndBeforeSurveyWithMissingCaller(t *testing.T) {
	f := finished()
	f.Completion.DurableSurvey = true
	f.Completion.CallerPresent = false
	now := time.Now()
	o := lab(t, t.TempDir(), &f, &now)
	if err := o.EndSurvey(actor, "abandoned"); err != nil {
		t.Fatal(err)
	}
	f.Completion.CallerPresent = true
	if p, err := o.Complete(actor); err != nil || p.Reason != "abandoned" || !p.Finalized || p.Runs[0].Trigger != "near_end" {
		t.Fatal(p, err)
	}
}
