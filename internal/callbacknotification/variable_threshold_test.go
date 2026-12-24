package callbacknotification

import "testing"

func TestVariableThresholdWinsOverLiteralAndRestarts(t *testing.T) {
	waiting, metrics, rule := notificationFixture(Position, 1)
	if !rule.variableThreshold([]byte("8"), 0) || rule.OriginalThreshold != 8 || rule.CurrentThreshold != 8 {
		t.Fatal("literal capped the variable threshold")
	}
	rule.Watermark.OriginalThreshold, rule.Watermark.EffectiveThreshold = 8, 8
	metrics.Position = 8
	if len(Eligible(waiting, metrics, []Rule{rule}, nil, testNow)) != 1 {
		t.Fatal("variable threshold did not fire at position eight")
	}
	if !rule.variableThreshold([]byte("2"), 8) || rule.OriginalThreshold != 8 || rule.CurrentThreshold != 2 {
		t.Fatal("restart lost original variable threshold")
	}
	rule.ContinueAfterPause = true
	if !rule.variableThreshold([]byte("2"), 8) || rule.OriginalThreshold != 2 {
		t.Fatal("continuation discarded lower threshold")
	}
	for _, invalid := range []string{"0", "10001", "1.5", `"8"`, `{"secure":true}`} {
		if rule.variableThreshold([]byte(invalid), 0) {
			t.Fatal("accepted invalid variable")
		}
	}
}
