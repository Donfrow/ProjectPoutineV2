package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

var eighteenthTarget = recoveryTarget{
	pins: map[string]string{
		"tenant":             "7b6416af-d990-4052-a2c2-e1312a18bcad",
		"attempt":            "f84b001b-1e64-4ab3-8783-0c1175e4b218",
		"interaction":        "b2ef859b-f584-4535-8e24-2fc5e16d2f49",
		"generation":         "8a44d429-8271-4729-8d59-679f7a7480b9",
		"runtime":            "8e01c5b2-db34-4228-98b7-275f8c3586d4",
		"core":               "0fedbbad-06c9-4bba-a10a-63999ec3e6ff",
		"boot":               "294989cf-88a6-43e7-819c-68581ad84f7d",
		"observation":        "5912752e-c246-4f48-a274-9683652d81d2",
		"voicePod":           "7401fede-456c-4ed9-9154-bb2eef8fe1a1",
		"binding":            "08f0bc49-b99c-42a0-b0a6-245a9c7eaeb4",
		"queue":              "4b9add8d-a88f-45c8-b39d-ad54d8ec568b",
		"agent":              "722b48ac-1af5-44c9-a89e-b9728e642a94",
		"reserveRequest":     "e7a0e736-7348-4d2f-a0ac-b86db93f6c1f",
		"browserRequest":     "102769e4-2911-4edd-be04-6e057b693b5c",
		"tokenDigest":        "4627f3cc433f4f4682987d7cfef60db74c23aab996323927f4501a34283558d1",
		"planDigest":         "dce405206130198c9b69984f522555ade3c2cbb66d0659cbca915e8b1fab7ac0",
		"checkoutAt":         "2026-12-14 02:26:51.210828+00",
		"leaseDigest":        "a41b33ae0b3462f22217247abb6b883e30b58d63826192567d6c725201ecf908",
		"answerAt":           "2026-12-14 02:26:51.578839+00",
		"answerDigest":       "efdc25a303560de445844705b2b69d42c2b618f0314ad87772fc854058c71c8a",
		"readyAt":            "2026-12-14 02:26:52.025584+00",
		"readyUntil":         "2026-12-14 02:26:57.025584+00",
		"claimProof":         "c9803bca87a8bd1e0cc3a2387e4df6a4018ee9dc3c23cb26254779bb11b0e89c",
		"issuedAt":           "2026-12-14 02:26:52.79988+00",
		"deadline":           "2026-12-14 02:27:06.034943+00",
		"challenge":          "07336664-5df1-45c4-8980-9b8c9725b574",
		"recipient":          "54128d37-5b67-46d6-90e4-236242ca05cf",
		"preparationRequest": "c95a9178-d093-41c1-bde6-045600b89d0d",
		"preparationAt":      "2026-12-14 02:26:49.706441+00",
		"custodyDigest":      "1e2a28f4e8eeddb2461998539ba246e0db33df5830f1c80a713409e360b4cba5",
	},
	planIssued: "2026-12-14T02:26:52.79988Z", planDeadline: "2026-12-14T02:27:06.034943Z", relaySize: 481,
	relayHash:   "8ea3b3e5a4e17b710d1758db6d52b533706f6a8564243475d3f58b42b73f596e",
	readyHash:   "bc2dcb36440df5ad1adebe9a7efa778511f53b91c644499cca8af3bdda5a3133",
	terminalLeg: "dab46052-bda7-40f5-9bb8-b5591c0085f8", terminalMicro: 1797215213989331,
	recipientLeg: "54128d37-5b67-46d6-90e4-236242ca05cf", preparedCustody: true,
}

var preparedCustodyLineage = []struct{ table, digest string }{
	{"callback_station_park_checkpoints", "a99527b3a631854463566f8eec9dc12154ee7eb2ecc2714b7f3e9bd005910086"},
	{"callback_recipient_eligibilities", "20500bd4d37ad9a8021d6cd159a118ccfb73e45be7e5a245314af37e8f83ef5a"},
	{"callback_custody_attestations", "e95cc9cffde768f7b61dc4f4647ce84cda7d6ca42bbdb26b0bebf3e1991fe121"},
}

func verifyPreparedCustodyLineage(ctx context.Context, tx *sql.Tx, target recoveryTarget) error {
	pins := target.pins
	var exact bool
	if err := tx.QueryRowContext(ctx, `SELECT current_setting('TimeZone')='UTC' AND EXISTS (
		SELECT FROM v2_voice.callback_reservations r
		JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task)=(r.tenant_id,r.interaction_id)
		JOIN v2_routing.interactions src ON (src.tenant_id,src.id)=(q.tenant_id,q.source_task)
		JOIN v2_voice.callback_station_park_checkpoints p ON (p.tenant_id,p.attempt_id)=(r.tenant_id,r.attempt_id)
		JOIN v2_voice.callback_recipient_eligibilities e ON (e.tenant_id,e.attempt_id)=(r.tenant_id,r.attempt_id)
		JOIN v2_voice.callback_custody_attestations a ON (a.tenant_id,a.attempt_id)=(r.tenant_id,r.attempt_id)
		WHERE (r.tenant_id,r.attempt_id,r.interaction_id,q.recipient_kind)=($1,$2,$3,'local_fixture')
		  AND (q.id,q.call_id,q.source_task)=('a0b6d71a-703a-4894-85c1-123b15e9add3','fccd76c4-0d83-832a-892e-d32357e9d2d4','fa60a94b-cac0-408b-8580-cd577b87e131')
		  AND q.inbound_ended_at IS NOT NULL AND src.state='callback_converted' AND src.work_kind='standard'
		  AND (p.switch_core,p.station_leg,e.recipient_id)=($4,$5,$6)
		  AND (a.eligibility_id,a.park_digest,a.station_leg,a.park_sequence,a.park_commit_at)=
		      (e.eligibility_id,p.digest,p.station_leg,p.sequence,p.commit_at)
		  AND e.park_digest=p.digest AND e.eligibility_id='1275256b-c582-440d-a7eb-6b0cc9c120f0'
		  AND p.sequence=606 AND p.commit_at='2026-12-14 02:26:53.989331+00'
		  AND a.recorded_at='2026-12-14 02:26:55.250662+00'
		  AND a.digest=decode('aa30c9381fcd2ce54f92c5e83ca8c84a0eb168786e5b4fa7b53c20e70fcf8b3e','hex')
		  AND p.commit_at<=e.issued_at AND e.issued_at<=a.recorded_at AND a.recorded_at<r.deadline
		  AND clock_timestamp()>greatest(r.deadline,e.expires_at,a.expires_at))`,
		pins["tenant"], pins["attempt"], pins["interaction"], pins["core"], target.terminalLeg, target.recipientLeg).Scan(&exact); err != nil || !exact {
		return errors.New("the original synthetic custody preparation changed")
	}
	for _, entry := range preparedCustodyLineage {
		if err := tx.QueryRowContext(ctx, `SELECT count(*)=1 AND
			coalesce(encode(sha256(convert_to(jsonb_agg(row ORDER BY row::text)::text,'UTF8')),'hex')=$3,false)
			FROM (SELECT to_jsonb(z)-ARRAY['enabled','role_oid','grant_role_oid','proof_role_oid'] AS row
			      FROM v2_voice.`+entry.table+` z WHERE (z.tenant_id,z.attempt_id)=($1,$2)) exact_rows`,
			pins["tenant"], pins["attempt"], entry.digest).Scan(&exact); err != nil || !exact {
			return fmt.Errorf("the original %s ledger changed", entry.table)
		}
	}
	return verifyNoSpend(ctx, tx, target)
}
