package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestNoAnswerEleventhRetirementScope(t *testing.T) {
	const tenant = "a5de83dc-eb7d-436d-afa0-ffff366c56c3"
	const runtime = "a16590e0-d0a2-412b-bdd0-5fddfa3dda13"
	if !matchesRetirementTrial("11", tenant, runtime) ||
		matchesRetirementTrial("11", tenant, "f1974792-7431-457b-b944-8ae40d493f79") ||
		matchesRetirementTrial("11", "50026b51-5001-4a3b-a9db-000a928e09f6", runtime) ||
		matchesRetirementTrial("10", tenant, runtime) || matchesRetirementTrial("12", tenant, runtime) {
		t.Fatal("11 must never inherit recovered 10 identity")
	}
	var proof noAnswer06Proof
	proof.Station.Tenant, proof.Recipient.Tenant = tenant, tenant
	wire, err := json.Marshal(proof)
	wire = append(wire, '\n')
	if err != nil || !readCanonicalNoAnswer06(wire, &noAnswer06Proof{}, true) {
		t.Fatal("canonical embedded no-answer scope refused")
	}
	for _, changed := range []string{`"Tenant":`, `"tenant":"duplicate","tenant":`, `"unexpected":1,"tenant":`, ` "tenant":`} {
		if readCanonicalNoAnswer06(bytes.Replace(wire, []byte(`"tenant":`), []byte(changed), 1), &noAnswer06Proof{}, true) {
			t.Fatal("noncanonical embedded scope accepted")
		}
	}
}

func TestNoAnswerTenthRetirementScope(t *testing.T) {
	const tenant = "50026b51-5001-4a3b-a9db-000a928e09f6"
	const runtime = "f1974792-7431-457b-b944-8ae40d493f79"
	if !matchesRetirementTrial("10", tenant, runtime) ||
		matchesRetirementTrial("10", tenant, eligible09.pins["runtime"]) ||
		matchesRetirementTrial("10", eligible09.pins["tenant"], runtime) ||
		matchesRetirementTrial("09", tenant, runtime) || matchesRetirementTrial("11", tenant, runtime) {
		t.Fatal("tenth no-answer retirement must reject stale and mixed pins")
	}
}

func TestEligible09Gate(t *testing.T) {
	gate := gateForTarget(eligible09)
	for _, fact := range []string{eligible09.terminalLeg, eligible09.pins["tenant"], eligible09.pins["recipient"],
		"37bfe701d366856b691aaf368e68f6f349dc309321ef71d44ccd6a556d775b03",
		"a12ad6eb-3cab-43dc-9af4-3d4df553c70b", "AND z.digest=sha256(z.canonical_body)",
		"AND z.expires_at<clock_timestamp()", "AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_attestations",
		"AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfers", "AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts"} {
		if !strings.Contains(gate, fact) {
			t.Errorf("missing 09 gate condition %s", fact)
		}
	}
	if strings.Contains(gate, parked08.pins["tenant"]) ||
		strings.Contains(gate, "NOT EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints") ||
		strings.Contains(gate, "NOT EXISTS (SELECT FROM v2_voice.callback_recipient_eligibilities") ||
		!strings.HasSuffix(gate, "FOR UPDATE OF a,l,v,c,i,r,pe,pc,w,agent\n") {
		t.Fatal("stale pre-eligibility predicate or missing settlement locks")
	}
}

func TestNoAnswerNinthRetirementScope(t *testing.T) {
	const tenant = "c0992620-b20f-491d-9cc2-783e89778a4e"
	const runtime = "8f309fc0-c0c8-4d42-821d-10e6a987d5da"
	if !matchesRetirementTrial("09", tenant, runtime) ||
		matchesRetirementTrial("09", tenant, parked08.pins["runtime"]) ||
		matchesRetirementTrial("09", parked08.pins["tenant"], runtime) ||
		matchesRetirementTrial("08", tenant, runtime) || matchesRetirementTrial("10", tenant, runtime) {
		t.Fatal("ninth no-answer retirement must reject stale and mixed pins")
	}
}

func TestParked08Gate(t *testing.T) {
	gate := gateForTarget(parked08)
	for _, fact := range []string{parked08.terminalLeg, parked08.pins["tenant"], "eb7bc7193b663285366328abc133039691fa6535aff93c016f104e1c05e09db6", "AND z.digest=sha256(z.canonical_body)", "AND NOT EXISTS (SELECT FROM v2_voice.callback_recipient_eligibilities", "pe.recipient_id='f25fd9b1-55d9-40fc-9bd9-a08e79e9844e'"} {
		if !strings.Contains(gate, fact) {
			t.Errorf("missing 08 gate condition %s", fact)
		}
	}
	if strings.Contains(gate, prePark07.pins["tenant"]) || strings.Contains(gate, "NOT EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints") || !strings.HasSuffix(gate, "FOR UPDATE OF a,l,v,c,i,r,pe,pc,w,agent\n") {
		t.Fatal("stale pre-Park predicate or missing settlement locks")
	}
}

func TestNoAnswerRetryRetirementScope(t *testing.T) {
	const tenant = "f4a62238-19d4-418c-9228-cf6876564821"
	const runtime = "0975fa9e-4ad2-4131-b470-39b14d312fb9"
	if !matchesRetirementTrial("08", tenant, runtime) ||
		matchesRetirementTrial("08", tenant, prePark07.pins["runtime"]) ||
		matchesRetirementTrial("08", prePark07.pins["tenant"], runtime) ||
		matchesRetirementTrial("07", tenant, runtime) || matchesRetirementTrial("09", tenant, runtime) {
		t.Fatal("retry must never authorize a different tenant, runtime or trial")
	}
}

func TestNoAnswerSuccessorRetirementScope(t *testing.T) {
	const tenant = "c7f6483a-b1a1-42fe-8e0e-823160274055"
	const runtime = "96fc19eb-f513-4bf6-af0b-70aa1b6ee287"
	const oldTenant = "a98956e3-ae77-4dae-b490-ace2946ead01"
	const oldRuntime = "d62fd12f-eaba-4136-bcfb-a235d316ca7a"
	if !matchesRetirementTrial("07", tenant, runtime) || !matchesRetirementTrial("06", oldTenant, oldRuntime) ||
		matchesRetirementTrial("07", tenant, oldRuntime) || matchesRetirementTrial("06", tenant, runtime) ||
		matchesRetirementTrial("07", oldTenant, oldRuntime) || matchesRetirementTrial("08", tenant, runtime) {
		t.Fatal("retirement must bind the trial to one exact tenant and runtime")
	}
}
