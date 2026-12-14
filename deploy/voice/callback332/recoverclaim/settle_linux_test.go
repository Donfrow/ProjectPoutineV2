package main

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

func TestExactClaimRecoveryPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_CLAIM_RECOVERY_CLONE_DSN")
	if dsn == "" {
		t.Skip("requires exact isolated claim recovery catalog")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Host != "/scratch" || cfg.Port != 5439 || cfg.Database != "poutine_v2" || cfg.User != "v2_bootstrap" {
		t.Fatal("unknown claim recovery clone")
	}
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	ctx := t.Context()
	var identity bool
	if err := db.QueryRowContext(ctx, `SELECT inet_server_addr() IS NULL AND current_setting('port')='5439'
		AND (SELECT system_identifier FROM pg_control_system())<>7714077369538420775`).Scan(&identity); err != nil || !identity {
		t.Fatal("unknown or installed claim recovery database")
	}
	target := seventhTarget
	planPath := "/scratch/seventh-plan.json"
	if os.Getenv("V2_CALLBACK_CLAIM_RECOVERY_TARGET") == "ninth" {
		target, planPath = ninthTarget, "/scratch/ninth-plan.json"
	}
	if os.Getenv("V2_CALLBACK_CLAIM_RECOVERY_TARGET") == "twelfth" {
		target, planPath = twelfthTarget, "/scratch/twelfth-plan.json"
	}
	if os.Getenv("V2_CALLBACK_CLAIM_RECOVERY_TARGET") == "fourteenth" {
		target, planPath = fourteenthTarget, "/scratch/fourteenth-plan.json"
	}
	if os.Getenv("V2_CALLBACK_CLAIM_RECOVERY_TARGET") == "fifteenth" {
		target, planPath = fifteenthTarget, "/scratch/fifteenth-plan.json"
	}
	if os.Getenv("V2_CALLBACK_CLAIM_RECOVERY_TARGET") == "seventeenth" {
		target, planPath = seventeenthTarget, "/scratch/seventeenth-plan.json"
	}
	if os.Getenv("V2_CALLBACK_CLAIM_RECOVERY_TARGET") == "eighteenth" {
		target, planPath = eighteenthTarget, "/scratch/eighteenth-plan.json"
	}
	plan, err := os.ReadFile(planPath)
	if err != nil || len(plan) > 4096 || !json.Valid(plan) {
		t.Fatal("missing exact clone plan")
	}
	input := recoveryInput{Plan: plan, Verifiers: make(map[string]string), Native: target.nativeReceipt(), target: target}
	for _, role := range workerRoles {
		if _, err := db.ExecContext(ctx, "ALTER ROLE "+role+" LOGIN PASSWORD 'isolated-claim-recovery-fixture'"); err != nil {
			t.Fatal("could not seed disposable worker verifier", err)
		}
		var verifier string
		if err := db.QueryRowContext(ctx, `SELECT rolpassword FROM pg_authid WHERE rolname=$1`, role).Scan(&verifier); err != nil ||
			!workerVerifier.MatchString(verifier) {
			t.Fatal("disposable worker verifier shape did not match")
		}
		input.Verifiers[role] = verifier
	}

	ledger := func() string {
		t.Helper()
		var value string
		if err := db.QueryRowContext(ctx, `SELECT concat_ws('|',r.state,w.state,w.revision,w.assigned_agent_id IS NOT NULL,
			c.stop_reason,c.settled_at IS NOT NULL,v.drained_at IS NOT NULL,l.enabled,i.enabled,pe.enabled,pc.enabled,
			(SELECT count(*) FROM pg_authid WHERE rolname=ANY($2::text[]) AND rolcanlogin AND rolpassword IS NOT NULL),
			encode(sha256(convert_to((to_jsonb(l)-'enabled')::text,'UTF8')),'hex'))
			FROM v2_voice.callback_reservations r JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
			JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
			JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
			JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
			JOIN v2_voice.callback_recipient_eligibility_preparations pe USING (tenant_id,attempt_id,runtime_id)
			JOIN v2_voice.callback_custody_preparations pc USING (tenant_id,attempt_id,runtime_id)
			JOIN v2_routing.interactions w ON (w.tenant_id,w.id)=(r.tenant_id,r.interaction_id)
			WHERE r.attempt_id=$1`, target.pins["attempt"], workerRoles).Scan(&value); err != nil {
			t.Fatal("could not read isolated ledger", err)
		}
		return value
	}
	original := ledger()
	otherWork := func() string {
		t.Helper()
		var fingerprint string
		if err := db.QueryRowContext(ctx, `SELECT encode(sha256(convert_to(coalesce(jsonb_agg(to_jsonb(i) ORDER BY i.id)::text,'[]'),'UTF8')),'hex')
			FROM v2_routing.interactions i WHERE i.id<>$1`, target.pins["interaction"]).Scan(&fingerprint); err != nil {
			t.Fatal(err)
		}
		return fingerprint
	}
	originalOtherWork := otherWork()
	if !strings.HasPrefix(original, "reserved|callback_reserved|3|t|expired|f|f|t|t|t|t|7|") {
		t.Fatal("did not reproduce the held exact pre-drain claim")
	}
	if target.admitted {
		if err := readInitialGate(ctx, db, input); err == nil {
			t.Fatal("preflight accepted missing signed admission")
		}
		if _, err := settleRecovery(ctx, db, input, nil); err == nil || ledger() != original {
			t.Fatal("settlement accepted missing signed admission")
		}
		input.Admission = admissionChecked
	}
	if err := readInitialGate(ctx, db, input); err != nil || ledger() != original {
		t.Fatal("the exact read-only preflight did not preserve the held claim", err)
	}
	originalPlan := input.Plan
	input.Plan = json.RawMessage("{}")
	if _, err := settleRecovery(ctx, db, input, nil); err == nil || ledger() != original {
		t.Fatal("foreign signed plan changed the held claim")
	}
	if err := readInitialGate(ctx, db, input); err == nil {
		t.Fatal("read-only preflight accepted a foreign signed plan")
	}
	input.Plan = originalPlan
	originalVerifier := input.Verifiers[workerRoles[0]]
	input.Verifiers[workerRoles[0]] = input.Verifiers[workerRoles[1]]
	if _, err := settleRecovery(ctx, db, input, nil); err == nil || ledger() != original {
		t.Fatal("foreign worker verifier changed the held claim")
	}
	input.Verifiers[workerRoles[0]] = originalVerifier
	if target.preparedCustody {
		workerConfig := cfg.Copy()
		workerConfig.User = workerRoles[0]
		worker, err := pgx.ConnectConfig(ctx, workerConfig)
		if err != nil {
			t.Fatal("could not open disposable original worker session:", err)
		}
		if err := readInitialGate(ctx, db, input); err == nil {
			t.Fatal("readback accepted an active original worker")
		}
		if _, err := settleRecovery(ctx, db, input, nil); err == nil || ledger() != original {
			t.Fatal("settlement accepted an active original worker")
		}
		if _, err := worker.Exec(ctx, "SELECT 1"); err != nil {
			t.Fatal("recovery interrupted the original worker session:", err)
		}
		if err := worker.Close(ctx); err != nil {
			t.Fatal("could not close the disposable original worker:", err)
		}
		for _, trial := range []struct{ name, change, restore string }{
			{"changed original Park", "UPDATE v2_voice.callback_station_park_checkpoints SET sequence=607", "UPDATE v2_voice.callback_station_park_checkpoints SET sequence=606"},
			{"changed original eligibility", "UPDATE v2_voice.callback_recipient_eligibilities SET request_id='aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa'", "UPDATE v2_voice.callback_recipient_eligibilities SET request_id='c95a9178-d093-41c1-bde6-045600b89d0d'"},
			{"changed original attestation", "UPDATE v2_voice.callback_custody_attestations SET recorded_at=recorded_at+interval '1 microsecond'", "UPDATE v2_voice.callback_custody_attestations SET recorded_at=recorded_at-interval '1 microsecond'"},
			{"added transfer leg", "INSERT INTO v2_voice.callback_custody_transfer_legs VALUES ('" + target.pins["tenant"] + "','" + target.pins["attempt"] + "','" + target.pins["core"] + "','" + target.recipientLeg + "')", "DELETE FROM v2_voice.callback_custody_transfer_legs"},
		} {
			mutate := func(statement string) {
				t.Helper()
				if _, err := db.ExecContext(ctx, "BEGIN; SET LOCAL session_replication_role='replica'; "+statement+"; COMMIT;"); err != nil {
					t.Fatal("cannot change disposable prepared custody:", err)
				}
			}
			mutate(trial.change)
			if err := readInitialGate(ctx, db, input); err == nil {
				t.Fatal("readback accepted", trial.name)
			}
			if _, err := settleRecovery(ctx, db, input, nil); err == nil || ledger() != original {
				t.Fatal("settlement accepted", trial.name)
			}
			mutate(trial.restore)
		}
		t.Log("both gates refused an active original worker, altered Park/eligibility/attestation, and an unexpected downstream transfer")
	}
	if target.recipientLeg != "" && !target.preparedCustody {
		for _, expression := range []string{"bridge_claimed_at=claimed_at", "park_seq=park_seq+1"} {
			mutate := func(update string) {
				t.Helper()
				if _, err := db.ExecContext(ctx, "BEGIN; SET LOCAL session_replication_role='replica'; UPDATE v2_voice.callback_joined_attempts SET "+update+"; COMMIT;"); err != nil {
					t.Fatal("cannot inject altered isolated transfer", err)
				}
			}
			mutate(expression)
			if err := readInitialGate(ctx, db, input); err == nil {
				t.Fatal("readback accepted altered joined custody", expression)
			}
			if _, err := settleRecovery(ctx, db, input, nil); err == nil || ledger() != original {
				t.Fatal("settlement accepted altered joined custody", expression)
			}
			parkSequence := "625"
			if target.admitted {
				parkSequence = "582"
			}
			if target.bridgedFixture {
				parkSequence = "600"
			}
			if target.reciprocalFixture {
				parkSequence = "583"
			}
			mutate("bridge_claimed_at=NULL,park_seq=" + parkSequence)
		}
		t.Log("altered transfer and bridge authorization both rejected before and inside settlement")
	}
	if target.bridgedFixture {
		edits := []string{
			"DELETE FROM v2_voice.callback_physical_pickup_evidence",
			"DELETE FROM v2_voice.callback_physical_pickup_evidence WHERE kind='station_media'; UPDATE v2_voice.callback_physical_pickup_evidence SET kind='station_media' WHERE kind='native_bridge'",
			"DELETE FROM v2_voice.callback_physical_park_proofs",
			"UPDATE v2_voice.callback_requests SET inbound_ended_at=NULL",
		}
		if target.reciprocalFixture {
			edits = append(edits,
				"DELETE FROM v2_voice.callback_physical_pickup_evidence WHERE kind='station_media'",
				"DELETE FROM v2_voice.callback_physical_pickup_evidence WHERE kind='recipient_media'",
				"UPDATE v2_voice.callback_physical_pickup_registry SET leaf_fingerprint=sha256('wrong leaf'::bytea) WHERE kind='station_media'",
				"UPDATE v2_voice.callback_physical_pickup_registry SET source_id=gen_random_uuid() WHERE kind='recipient_media'",
				"UPDATE v2_voice.callback_physical_pickup_evidence SET canonical_body=convert_to('{}','UTF8'),digest=sha256('{}'::bytea) WHERE kind='recipient_media'",
				`INSERT INTO v2_voice.callback_physical_pickups
				 SELECT e.tenant_id,e.attempt_id,e.grant_id,r.interaction_id,4,gen_random_uuid(),e.digest,e.digest,e.digest,
					e.bridge_sequence,e.commit_at,e.recorded_at
				 FROM v2_voice.callback_physical_pickup_evidence e JOIN v2_voice.callback_reservations r USING(tenant_id,attempt_id)
				 WHERE e.kind='native_bridge'`)
		}
		for _, edit := range edits {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.ExecContext(ctx, "SET LOCAL session_replication_role='replica'; "+edit); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
			if err := protectSQLLogging(ctx, tx); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
			if err := verifyTransferredLineage(ctx, tx, target); err == nil {
				_ = tx.Rollback()
				t.Fatal("trusted fB gate accepted removed or changed fixture evidence", edit)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
		}
		t.Log("removed/altered native Bridge, missing Park and incomplete local fixture all denied")
		if target.reciprocalFixture {
			t.Log("missing reciprocal witnesses, altered authenticated source/leaf/body and projected Pickup all denied")
		}
	}
	injected := errors.New("injected late recovery exception")
	if _, err := settleRecovery(ctx, db, input, func() error { return injected }); !errors.Is(err, injected) || ledger() != original {
		t.Fatalf("late transaction failure did not roll back the exact claim, routing, grant and worker changes: %v", err)
	}
	stamp, err := settleRecovery(ctx, db, input, nil)
	if err != nil {
		t.Fatal("exact native-backed claim could not settle", err)
	}
	if got := ledger(); !strings.HasPrefix(got, "expired|callback_waiting|4|f|expired|t|t|f|f|f|f|0|") ||
		strings.Split(got, "|")[12] != strings.Split(original, "|")[12] {
		t.Fatal("claim recovery did not release exact capacity or preserve Browser proof")
	}
	replay, err := settleRecovery(ctx, db, input, nil)
	if err != nil || !replay.Equal(stamp) {
		t.Fatal("recovery replay changed the original evidence", err)
	}
	if otherWork() != originalOtherWork {
		t.Fatal("recovery changed another interaction")
	}
	t.Log("foreign plan/verifier denied, late full rollback, real routing runtime-drained settlement and immutable replay passed")
}
