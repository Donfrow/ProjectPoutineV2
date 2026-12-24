package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Keep the full original custody transfer and its completion registrations.
// Catalog-local role OIDs are validated separately from portable row hashes.
var transferredLineage = []struct {
	table, digest string
}{
	{"callback_station_park_checkpoints", "90609780169524528893093ed652b4881468b03d9d436d2b8f355e49320ba2a3"},
	{"callback_recipient_eligibilities", "ffe535e14cc64f7187384422de7aa67b430c7a09a7e858700ea18dbcf4d9d48d"},
	{"callback_custody_attestations", "df0cb86a57a7594b4016142b7e26142ac63e1042ea8ff223df245aa0965a6242"},
	{"callback_custody_transfers", "bbdbea96da34219359e98a11eed98c5a3de794408f6af417875f328a579d31f7"},
	{"callback_custody_transfer_legs", "093ddf5113148bc7169d83e0a8033ba9503305bac668dee7b94c0e5a4d217839"},
	{"callback_custody_execution_grants", "a5e3ea707e201a6a98f2b621d23a04dd0f3f23e6d13fe3f0875309322b7613bc"},
	{"callback_joined_attempts", "be20ada70676ae4b5e5316fe2e582130f40dcfb503b5fcbd46b444b2d0f9bb61"},
	{"callback_physical_bridge_grant_preparations", "9134285a35afd18896cd11fc5cd2499865d50c6fdc392ad38cd9e0858c2fbe04"},
	{"callback_physical_park_proof_preparations", "ad23ace8ba5b8516c2856e8360c94bfa73dcb63506f3f8fa9489b89f47503bd8"},
	{"callback_physical_connected_enrollments", "56cadea5605309fd9f0d8d3b920d50c81011af4eb9cc4fcffd7795f5d6d81d6d"},
	{"callback_connected_broker_workers", "b4668ae27dfd7ee7ebd4c49f8c0638abb5b703ff84d47bc02898d1c35be2d0f0"},
	{"callback_physical_end_pilot_workers", "409acf3eafb3addf8e93952be9a8c8946f834e34bb945d96c51144606350e650"},
	{"callback_physical_pickup_registry", "8108ad252d7f4581fa5f92f5014afcdf9810a0e5b451f8b4b5ebbd90ffe492f6"},
	{"callback_physical_terminal_pilot_registry", "0a22d8c6bb191368d9c3e3f568c2d2a15c36558a138fd049073dc768f2d71c9d"},
}

var transferredNoSpend = []string{
	"callback_physical_bridge_grants", "callback_physical_park_proofs", "callback_physical_park_proof_sequences",
	"callback_physical_pickups", "callback_physical_pickup_evidence", "callback_physical_connected_leases",
	"callback_connected_broker_claims", "callback_connected_broker_confirmations", "callback_physical_end_pilot_intents",
	"callback_physical_end_pilot_claims", "callback_physical_terminal_pilot_receipts", "callback_physical_terminal_pilot_sequences",
	"callback_physical_terminal_pilot_wraps", "callback_physical_completions", "callback_station_service_evidence",
}

var transferredRegistrationPredicates = map[string]string{
	"callback_physical_bridge_grant_preparations": "z.enabled AND z.grant_role_oid='v2_callback_physical_bridge_grant_runtime_local'::regrole::oid",
	"callback_physical_park_proof_preparations":   "z.enabled AND z.proof_role_oid='v2_callback_physical_park_proof_runtime_local'::regrole::oid",
	"callback_physical_connected_enrollments":     "z.enabled",
	"callback_connected_broker_workers":           "z.role_oid='v2_callback_connected_broker_local'::regrole::oid",
	"callback_physical_end_pilot_workers":         "z.enabled AND z.role_oid='v2_callback_physical_end_worker_local'::regrole::oid",
	"callback_physical_pickup_registry": `z.enabled AND z.role_oid=(CASE z.kind
		WHEN 'native_bridge' THEN 'v2_callback_pickup_native_witness_local'
		WHEN 'project' THEN 'v2_callback_pickup_physical_runtime_local'
		WHEN 'recipient_media' THEN 'v2_callback_pickup_recipient_media_local'
		WHEN 'station_media' THEN 'v2_callback_pickup_station_media_local' END)::regrole::oid`,
	"callback_physical_terminal_pilot_registry": `z.enabled AND z.role_oid=(CASE z.purpose
		WHEN 'report' THEN 'v2_callback_physical_terminal_report_runtime_local'
		WHEN 'wrap' THEN 'v2_callback_physical_terminal_wrap_runtime_local' END)::regrole::oid`,
}

func gateForTarget(target recoveryTarget) string {
	if target.pins["attempt"] == eligible09.pins["attempt"] {
		return eligible09Gate()
	}
	if target.pins["attempt"] == parked08.pins["attempt"] {
		return parked08Gate()
	}
	if target.sealedPrePark {
		return prePark07Gate()
	}
	if target.recipientLeg == "" {
		return claimGateSQL
	}
	const original = "  AND NOT EXISTS (SELECT FROM v2_voice.%s z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))\n"
	gate := claimGateSQL
	lineage := transferredLineage
	if target.bridgedFixture {
		lineage = bridgedFixtureLineage
	}
	if target.reciprocalFixture {
		lineage = reciprocalFixtureLineage
	}
	if target.preparedCustody {
		lineage = preparedCustodyLineage
	}
	for _, entry := range lineage {
		gate = strings.Replace(gate, fmt.Sprintf(original, entry.table), "", 1)
	}
	return gate
}

func verifyTransferredLineage(ctx context.Context, tx *sql.Tx, target recoveryTarget) error {
	if target.preparedCustody {
		return verifyPreparedCustodyLineage(ctx, tx, target)
	}
	pins := target.pins
	lineage := transferredLineage
	capture, parkAt, claimedAt, executeUntil := "2026-12-13 23:45:31.239008+00", "2026-12-13 23:44:30.846845+00",
		"2026-12-13 23:44:32.234671+00", "2026-12-13 23:44:32.812335+00"
	parkSeq := 625
	if target.admitted {
		lineage = admittedLineage
		capture, parkAt, claimedAt, executeUntil = "2026-12-14 00:40:40.282455+00", "2026-12-14 00:39:41.063009+00",
			"2026-12-14 00:39:42.426589+00", "2026-12-14 00:39:42.75706+00"
		parkSeq = 582
	}
	if target.reciprocalFixture {
		lineage = reciprocalFixtureLineage
		capture, parkAt, claimedAt, executeUntil = "2026-12-14 01:57:07.273934+00", "2026-12-14 01:56:07.007753+00",
			"2026-12-14 01:56:08.160726+00", "2026-12-14 01:56:08.633851+00"
		parkSeq = 583
		if err := verifyReciprocalFixtureLineage(ctx, tx, target); err != nil {
			return err
		}
	} else if target.bridgedFixture {
		lineage = bridgedFixtureLineage
		capture, parkAt, claimedAt, executeUntil = "2026-12-14 01:09:40.654481+00", "2026-12-14 01:08:43.492067+00",
			"2026-12-14 01:08:44.623447+00", "2026-12-14 01:08:45.149138+00"
		parkSeq = 600
		if err := verifyBridgedFixtureLineage(ctx, tx, target); err != nil {
			return err
		}
	}
	var exact bool
	if err := tx.QueryRowContext(ctx, `SELECT current_setting('TimeZone')='UTC'
		AND clock_timestamp()>$5::text::timestamptz
		AND EXISTS (SELECT FROM v2_voice.callback_joined_attempts j
		  JOIN v2_voice.callback_custody_execution_grants g USING (tenant_id,attempt_id)
		  WHERE (j.tenant_id,j.attempt_id)=($1,$2) AND (j.station_leg,j.recipient_leg)=($3,$4)
		    AND j.park_seq=$6 AND j.park_at=$7::text::timestamptz
		    AND j.claimed_at=$8::text::timestamptz
		    AND g.execute_until=$9::text::timestamptz
		    AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
		        j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0)`,
		pins["tenant"], pins["attempt"], target.terminalLeg, target.recipientLeg, capture, parkSeq, parkAt, claimedAt, executeUntil).Scan(&exact); err != nil || !exact {
		return errors.New("the original custody transfer or its cutoff changed")
	}
	for _, entry := range lineage {
		registration := transferredRegistrationPredicates[entry.table]
		if registration == "" {
			registration = "true"
		}
		if err := tx.QueryRowContext(ctx, `SELECT bool_and(registration_ok IS TRUE)
			AND coalesce(encode(sha256(convert_to(jsonb_agg(row ORDER BY row::text)::text,'UTF8')),'hex')=$3,false)
			FROM (SELECT (`+registration+`) AS registration_ok,
			             to_jsonb(z)-ARRAY['enabled','role_oid','grant_role_oid','proof_role_oid'] AS row
			      FROM v2_voice.`+entry.table+` z WHERE (z.tenant_id,z.attempt_id)=($1,$2)) exact_rows`,
			pins["tenant"], pins["attempt"], entry.digest).Scan(&exact); err != nil || !exact {
			return fmt.Errorf("the original %s ledger changed", entry.table)
		}
	}
	return verifyNoSpend(ctx, tx, target)
}

func verifyNoSpend(ctx context.Context, tx *sql.Tx, target recoveryTarget) error {
	for _, table := range transferredNoSpend {
		if target.bridgedFixture && (table == "callback_physical_bridge_grants" || table == "callback_physical_park_proofs" ||
			table == "callback_physical_park_proof_sequences" || table == "callback_physical_pickup_evidence") {
			continue
		}
		var exact bool
		if err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT FROM v2_voice.`+table+` z
			WHERE (z.tenant_id,z.attempt_id)=($1,$2))`, target.pins["tenant"], target.pins["attempt"]).Scan(&exact); err != nil || !exact {
			return fmt.Errorf("the original %s no-spend ledger changed", table)
		}
	}
	return nil
}
