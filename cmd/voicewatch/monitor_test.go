package main

import (
	"projectpoutinev2/internal/voicewire"
	"strings"
	"testing"
	"time"
)

func TestMonitorAudience(t *testing.T) {
	v := voicewire.MonitorCommand{BridgeCommand: voicewire.BridgeCommand{Attempt: newObservationID(), Observation: newObservationID(), Core: newObservationID(), Caller: newObservationID(), Station: newObservationID(), Deadline: time.Now().Add(time.Second)}, Observer: newObservationID(), Start: true}
	for _, mode := range []string{"listen", "coach", "barge"} {
		v.Mode = mode
		ops := monitorEffects(v)
		if len(ops) != 5 || !strings.HasPrefix(ops[0], "sched_hangup +10 "+v.Observer) || strings.HasSuffix(ops[2], "true") != (mode != "listen") || strings.HasSuffix(ops[3], "true") != (mode == "barge") || !strings.Contains(ops[4], "eavesdrop::"+v.Station+" ") {
			t.Fatal(mode, ops)
		}
	}
	v.Start = false
	if monitorEffects(v) != nil {
		t.Fatal("replayed")
	}
	v.Start = true
	v.Observer = v.Caller
	if monitorEffects(v) != nil {
		t.Fatal("caller used as supervisor")
	}
}

func TestMonitorRenewalRequiresSameAudienceAndPair(t *testing.T) {
	_, e, _ := endFixture(t)
	m := voicewire.MonitorCommand{BridgeCommand: e.BridgeCommand, Observer: testLeg(6), Mode: "listen", Start: true}
	renewed := m
	renewed.Start = false
	renewed.Deadline = renewed.Deadline.Add(time.Second)
	if !sameMonitor(m, renewed) {
		t.Fatal("valid renewal rejected")
	}
	for _, change := range []func(*voicewire.MonitorCommand){
		func(v *voicewire.MonitorCommand) { v.Mode = "coach" },
		func(v *voicewire.MonitorCommand) { v.Station = testLeg(7) },
		func(v *voicewire.MonitorCommand) { v.Observation = testLeg(7) },
		func(v *voicewire.MonitorCommand) { v.Observer = testLeg(7) },
	} {
		v := renewed
		change(&v)
		if sameMonitor(m, v) {
			t.Fatal("monitor scope changed without withdrawal")
		}
	}
}
