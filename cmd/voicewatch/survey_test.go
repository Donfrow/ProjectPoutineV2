package main

import (
	"strings"
	"testing"
	"time"
)

func TestSurveyEndRequiresDispatchAndExactCaller(t *testing.T) {
	for _, mode := range []string{"ordinary", "survey", "wrong_leg", "wrong_core"} {
		t.Run(mode, func(t *testing.T) {
			s, c, now := endFixture(t)
			if endEffect(c) != "uuid_kill "+c.Caller+" NORMAL_CLEARING" {
				t.Fatal("ordinary end changed")
			}
			c.Survey = mode != "ordinary"
			if c.Survey && endEffect(c) != "uuid_transfer "+c.Caller+" 9358 XML poutine-survey" {
				t.Fatal("wrong caller or context")
			}
			writes := 0
			for i := 0; i < 2; i++ {
				if err := s.dispatchEnd(c, now, func() error { writes++; return nil }); err != nil {
					t.Fatal(err)
				}
			}
			if writes != 1 {
				t.Fatal("duplicate survey")
			}
			at := now.Add(time.Second)
			e := observationEvent{Admission: true, Kind: "hangup", CoreID: c.Core, LegID: c.Caller, EndReason: "unknown_hangup", At: at, Survey: "1"}
			if mode == "wrong_leg" {
				e.LegID = testLeg(4)
			}
			if mode == "wrong_core" {
				e.CoreID = testLeg(5)
			}
			if err := s.observe(e, at); err != nil {
				t.Fatal(err)
			}
			got := s.state.Pending[len(s.state.Pending)-1]
			if !got.Valid() || got.Kind != "end" || (got.Survey == "1") != (mode == "survey") {
				t.Fatalf("unexpected event %+v", got)
			}
		})
	}
}

func TestSurveyResultProjection(t *testing.T) {
	base := strings.NewReplacer("voice-switch", "poutine-survey", "7002", "9358", eslObservationID, "v2-survey").Replace(testESLCallEvent("CHANNEL_HANGUP_COMPLETE"))
	const done = `"variable_poutine_survey_finished":"true"`
	const answer = `"variable_poutine_survey_answer":"1"`
	for extra, want := range map[string]string{
		done + "," + answer:                            "1",
		done + `,"variable_poutine_survey_answer":"2"`: "2",
		done:                               "timeout",
		done + "," + answer + "," + answer: "failed",
		done + `,"variable_poutine_survey_answer":"9"`: "failed",
		`"variable_sip_hangup_disposition":"recv_bye"`: "abandoned",
		`"Hangup-Cause":"ALLOTTED_TIMEOUT"`:            "timeout",
		answer:                                         "failed",
	} {
		e, err := decodeESLEvent([]byte(strings.TrimSuffix(base, "}") + "," + extra + "}"))
		if err != nil || e.Kind != "hangup" || !e.Admission || e.Survey != want {
			t.Fatalf("%s got %+v %v", extra, e, err)
		}
	}
	for _, bad := range []string{strings.Replace(base, "9358", "9359", 1), strings.Replace(base, "inbound", "outbound", 1), strings.Replace(base, "v2-survey", eslAdmissionID, 1), strings.Replace(base, "CHANNEL_HANGUP_COMPLETE", "CHANNEL_PARK", 1)} {
		e, err := decodeESLEvent([]byte(bad))
		if err != nil || e.Kind != "" {
			t.Fatal("untrusted survey event")
		}
	}
}
