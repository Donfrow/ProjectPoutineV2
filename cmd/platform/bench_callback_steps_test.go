package main

import "testing"

func TestWorkbenchCallbackLimits(t *testing.T) {
	for _, tc := range []struct {
		state, previous, action string
		customer, platform      int
		want                    string
		delay                   int
	}{
		{"callback_reserved", "pickup", "fault", 2, 2, "callback_deferred", 3},
		{"callback_reserved", "pickup", "fault", 0, 3, "callback_platform_exhausted", 0},
		{"callback_reserved", "pickup", "noanswer", 1, 3, "callback_deferred", 5},
		{"callback_reserved", "pickup", "noanswer", 2, 0, "callback_exhausted", 0},
		{"callback_reserved", "unknown", "unanswered", 2, 0, "callback_exhausted", 0},
		{"callback_reserved", "unknown", "noanswer", 0, 0, "", 0},
		{"callback_wrap_up", "end", "later", 1, 0, "callback_deferred", 5},
		{"callback_wrap_up", "end", "later", 2, 0, "", 0},
		{"callback_completed", "complete", "pickup", 0, 0, "", 0},
	} {
		d := benchDelivery{State: tc.state, Outcome: tc.previous, Attempts: tc.customer, Faults: tc.platform}
		if state, delay := d.transition(tc.action); state != tc.want || delay != tc.delay {
			t.Errorf("%+v got %s %d", tc, state, delay)
		}
	}
}
