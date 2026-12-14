package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"projectpoutinev2/internal/voicewire"
)

type reciprocalWitnessPin struct {
	kind, source, role, leaf, digest string
}

var reciprocalWitnessPins = []reciprocalWitnessPin{
	{"native_bridge", "9512f0be-b153-4f2a-93be-68db32baa35f", "v2_callback_pickup_native_witness_local",
		"30630c548f26a2ac5e234351bf418759db1d4bdc8f2f15ff46a780234257d2de", "b106ac150078ccff5e9dbf20410a4c2f461aa0033e21a29cd5c22fdb040e9162"},
	{"recipient_media", "6dd96871-9d14-412b-88da-42a380f81a67", "v2_callback_pickup_recipient_media_local",
		"68d2d95ae26ae5a980720d9b8ad641f3fca78bb7747f5ce6273b01726ed1072f", "d3acec41d62e73b0fac33bcf86742e396aee5eaa7955ae202eeea836c5570206"},
	{"station_media", "a2e3924f-4df6-4431-9441-a5211c5554d7", "v2_callback_pickup_station_media_local",
		"c693975d6dbd1ea3f3d9405b717fa19d6da56371d145317842641aa58fea2283", "a4fd02664c1ce4cb03475849a1aaa548b6e3844bc1ffb6ea8dc1175384d7b490"},
}

func verifyReciprocalFixtureLineage(ctx context.Context, tx *sql.Tx, target recoveryTarget) error {
	const grantID = "89b4a2c9-f1ff-4d0f-8b72-da3242cebbf5"
	var parkBody []byte
	pins := target.pins
	err := tx.QueryRowContext(ctx, `SELECT park.canonical_body
	FROM v2_voice.callback_reservations r
	JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task)=(r.tenant_id,r.interaction_id)
	JOIN v2_routing.interactions src ON (src.tenant_id,src.id)=(q.tenant_id,q.source_task)
	JOIN v2_voice.callback_physical_park_proofs park ON (park.tenant_id,park.attempt_id)=(r.tenant_id,r.attempt_id)
	JOIN v2_voice.callback_physical_bridge_grants g ON (g.tenant_id,g.attempt_id)=(r.tenant_id,r.attempt_id)
	WHERE (r.tenant_id,r.attempt_id,r.interaction_id,q.recipient_kind)=($1,$2,$3,'local_fixture')
	  AND (q.id,q.call_id,q.source_task)=('98bc651a-87ef-4885-b2c7-2b7075aa3e79','b767a6b1-1c6a-85f2-81c7-f68182fd9e3a','c495cb59-6093-49d7-ad1f-888bd4b878e0')
	  AND q.inbound_ended_at IS NOT NULL AND src.state='callback_converted' AND src.work_kind='standard'
	  AND (g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg)=(park.switch_core,$4,$5,$6)
	  AND (g.proof_digest,g.anchor_digest,g.v4_grant_digest,g.envelope_digest)=(park.digest,park.anchor_digest,park.grant_digest,park.envelope_digest)
	  AND g.grant_id=$7 AND g.granted_at='2026-12-14 01:56:08.943242+00'::timestamptz
	  AND g.execute_until='2026-12-14 01:56:09.399167+00'::timestamptz`,
		pins["tenant"], pins["attempt"], pins["interaction"], pins["boot"], target.terminalLeg, target.recipientLeg, grantID).Scan(&parkBody)
	if err != nil || !pinnedHash(parkBody, "0ba99a70c00c22d22b6144f83b3227ad504aeb19fbffbe8dcff46aeb83104230") {
		return errors.New("the original reciprocal fixture Park grant changed")
	}
	var envelope voicewire.CallbackPhysicalParkProofEnvelope
	if json.Unmarshal(parkBody, &envelope) != nil {
		return errors.New("unable to parse the original reciprocal fixture Park proof")
	}
	key := envelope.Proof.AdmissionScope.ReceiptPublicKey
	if !pinnedHash([]byte(key), "472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5") ||
		!envelope.VerifyPublicKey(key) || envelope.Proof.RecipientPark.Sequence != 616 ||
		envelope.Proof.Admission.NativeCommitUs != 1797213368378647 ||
		envelope.Proof.AdmissionScope.EffectiveDeadline.Format(time.RFC3339Nano) != "2026-12-14T01:56:08.633851Z" {
		return errors.New("the original reciprocal fixture native Ed25519 proof did not verify")
	}
	canonical, err := json.Marshal(envelope)
	if err != nil || !bytes.Equal(canonical, parkBody) {
		return errors.New("the original reciprocal fixture Park proof is noncanonical")
	}
	for _, pin := range reciprocalWitnessPins {
		var body []byte
		// The authenticated ingress binds each purpose to a distinct mTLS leaf,
		// database role and source. The evidence body has no embedded signature.
		err := tx.QueryRowContext(ctx, `SELECT e.canonical_body
		FROM v2_voice.callback_physical_pickup_evidence e
		JOIN v2_voice.callback_physical_pickup_registry r USING (tenant_id,attempt_id,kind)
		WHERE (e.tenant_id,e.attempt_id,e.kind,e.grant_id,e.switch_core,e.bridge_sequence)=($1,$2,$3,$4,$5,632)
		  AND e.commit_at='2026-12-14 01:56:08.999766+00'::timestamptz
		  AND e.commit_at<=e.observed_at AND e.observed_at<=e.recorded_at AND e.recorded_at<e.commit_at+interval '2 seconds'
		  AND (r.source_id,r.role_oid,r.leaf_fingerprint)=($6,($7::text)::regrole::oid,decode($8,'hex'))
		  AND r.enabled AND r.not_before<=e.recorded_at AND e.recorded_at<r.not_after
		  AND e.digest=decode($9,'hex')`, pins["tenant"], pins["attempt"], pin.kind, grantID, pins["core"],
			pin.source, pin.role, pin.leaf, pin.digest).Scan(&body)
		if err != nil || !pinnedHash(body, pin.digest) {
			return errors.New("an original authenticated reciprocal fixture witness changed")
		}
		var witness voicewire.CallbackPhysicalPickupEvidence
		if json.Unmarshal(body, &witness) != nil || !witness.Valid() || witness.Kind != pin.kind || witness.SourceID != pin.source ||
			witness.Tenant != pins["tenant"] || witness.Attempt != pins["attempt"] || witness.Runtime != pins["runtime"] ||
			witness.SwitchCore != pins["core"] || witness.AdapterBoot != pins["boot"] || witness.Station != target.terminalLeg ||
			witness.Recipient != target.recipientLeg || witness.GrantID != grantID || witness.ProofDigest != envelope.ProofDigest ||
			witness.BridgeSequence != 632 || witness.CommitAt.UnixMicro() != 1797213368999766 {
			return errors.New("a reciprocal fixture witness did not match the original native Bridge")
		}
		canonical, err := json.Marshal(witness)
		if err != nil || !bytes.Equal(canonical, body) {
			return errors.New("an original reciprocal fixture witness is noncanonical")
		}
	}
	return nil
}
