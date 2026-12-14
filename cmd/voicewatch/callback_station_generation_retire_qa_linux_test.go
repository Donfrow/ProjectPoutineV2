//go:build linux && amd64 && callbackstationqa

package main

import (
	"fmt"
	"testing"
	"time"
)

const (
	stationGenerationRetirementEnv  = "V2_CALLBACK_PHYSICAL_GENERATION_RETIRE_QA"
	stationGenerationRetirementGate = "generation-retire"
	stationRetirementMinimumRunway  = 5 * time.Second
	stationRetirementTerminalBudget = 3 * time.Second
)

type stationGenerationRetirementObservation struct {
	station    *stationQualification
	generation stationPermitWitness
	cutoff     time.Time
	started    time.Time
}

func (r *stationGenerationRetirementObservation) retire(t *testing.T, station *stationQualification, permit stationPermitWitness, nonce, agent, recipient string) {
	t.Helper()
	waitStationRelayFixtureBarrier(t, station.ctx, stationSIPControlDirectory+"/"+stationGenerationRetirementGate,
		nonce, time.Until(permit.cutoff.Add(-stationRetirementMinimumRunway)))
	conn, reader, err := qaESL(station.ctx, station.password)
	if err != nil {
		t.Fatal("authenticate exact generation retirement:", err)
	}
	defer conn.Close()
	requireStationRelayLegVisibility(t, station, agent, true, recipient)
	r.station = station
	r.generation = stationPermitWitness{generation: permit.generation}
	r.cutoff = permit.cutoff
	command := station.controlCommand("retire", station.boot, r.generation, "-")
	fmt.Printf("STATION_PHYSICAL_GENERATION_RETIRE_LIVE %s %s %s %s %s %d\n", nonce, station.boot, permit.generation,
		agent, recipient, permit.cutoff.UnixMicro())
	r.started = time.Now()
	if permit.cutoff.Sub(r.started) < stationRetirementMinimumRunway {
		t.Fatal("the exact native generation did not have five seconds left before its original cutoff")
	}
	reply, err := boundedESLAPI(conn, reader, command)
	acknowledged := time.Now()
	if err != nil || reply != "+OK station-ok" || acknowledged.Sub(r.started) > stationRetirementTerminalBudget {
		t.Fatalf("original signed native generation retirement was not acknowledged in its observation window: %q, %v", reply, err)
	}
	fmt.Printf("STATION_PHYSICAL_GENERATION_RETIRE_ACK %s %s %d %d\n", nonce, permit.generation,
		r.started.UnixMicro(), acknowledged.UnixMicro())
}

func (r *stationGenerationRetirementObservation) verifyTerminals(t *testing.T, nonce string, agent, recipient qaCallbackNative) {
	t.Helper()
	if r.started.IsZero() || agent.leg == recipient.leg || agent.cause == "" || recipient.cause == "" {
		t.Fatal("missing exact paired terminal evidence for signed generation retirement")
	}
	for _, terminal := range []qaCallbackNative{agent, recipient} {
		if terminal.at.UnixMicro() < r.started.UnixMicro() || !terminal.at.Before(r.cutoff) ||
			terminal.at.Sub(r.started) > stationRetirementTerminalBudget {
			t.Fatal("original native terminal fell outside the signed generation retirement observation window")
		}
	}
	fmt.Printf("STATION_PHYSICAL_GENERATION_RETIRE_TERMINAL %s %s %s %d %d\n", nonce, agent.leg, recipient.leg,
		agent.at.UnixMicro(), recipient.at.UnixMicro())
	fmt.Printf("STATION_PHYSICAL_GENERATION_RETIRE_CAUSES %s %s %s\n", nonce, agent.cause, recipient.cause)
	if reply := r.station.control(t, "open", r.station.boot, r.generation, "-"); reply != "-ERR station-retired" {
		t.Fatalf("signed reopen of the drained generation received unexpected authority: %q", reply)
	}
	fmt.Printf("STATION_PHYSICAL_GENERATION_RETIRE_REFUSED %s %s\n", nonce, r.generation.generation)
}
