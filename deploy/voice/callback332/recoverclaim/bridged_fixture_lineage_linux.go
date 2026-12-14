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

func verifyBridgedFixtureLineage(ctx context.Context, tx *sql.Tx, target recoveryTarget) error {
	var parkBody, bridgeBody []byte
	pins := target.pins
	err := tx.QueryRowContext(ctx, `SELECT park.canonical_body,evidence.canonical_body
	FROM v2_voice.callback_reservations r
	JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task)=(r.tenant_id,r.interaction_id)
	JOIN v2_routing.interactions src ON (src.tenant_id,src.id)=(q.tenant_id,q.source_task)
	JOIN v2_voice.callback_physical_park_proofs park ON (park.tenant_id,park.attempt_id)=(r.tenant_id,r.attempt_id)
	JOIN v2_voice.callback_physical_bridge_grants g ON (g.tenant_id,g.attempt_id)=(r.tenant_id,r.attempt_id)
	JOIN v2_voice.callback_physical_pickup_evidence evidence ON (evidence.tenant_id,evidence.attempt_id,evidence.grant_id)=(g.tenant_id,g.attempt_id,g.grant_id)
	WHERE (r.tenant_id,r.attempt_id,r.interaction_id,q.recipient_kind)=($1,$2,$3,'local_fixture')
	  AND (q.id,q.call_id,q.source_task)=('063b26f5-1b24-4ff3-b380-be9732579c2f','4dcf7478-c395-86d5-8656-888fb56d2edb','9212c0c1-9054-44c4-a7a5-3931ab0bd737')
	  AND q.inbound_ended_at IS NOT NULL AND src.state='callback_converted' AND src.work_kind='standard'
	  AND (g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg)=(park.switch_core,$4,$5,$6)
	  AND (g.proof_digest,g.anchor_digest,g.v4_grant_digest,g.envelope_digest)=(park.digest,park.anchor_digest,park.grant_digest,park.envelope_digest)
	  AND g.grant_id='eb1dabbc-678d-4c12-8024-17267d36cf4d' AND evidence.kind='native_bridge'
	  AND evidence.bridge_sequence=650 AND evidence.switch_core=g.switch_core
	  AND evidence.commit_at='2026-12-14 01:08:45.535733+00'::timestamptz
	  AND evidence.observed_at='2026-12-14 01:08:45.552674+00'::timestamptz
	  AND evidence.recorded_at='2026-12-14 01:08:45.756263+00'::timestamptz
	  AND g.granted_at<=evidence.commit_at AND evidence.commit_at<g.execute_until`,
		pins["tenant"], pins["attempt"], pins["interaction"], pins["boot"], target.terminalLeg, target.recipientLeg).Scan(&parkBody, &bridgeBody)
	if err != nil || !pinnedHash(parkBody, "0a6a5bc469c048edc2764d7e31905f44a35fa190984a671fa2ff5213a556a207") ||
		!pinnedHash(bridgeBody, "5559deb81f59042fc85e6d91d5e4172b0533ebe305282c73bc8df8078eb6ae41") {
		return errors.New("the original local fixture Park or Bridge proof changed")
	}
	var envelope voicewire.CallbackPhysicalParkProofEnvelope
	if json.Unmarshal(parkBody, &envelope) != nil {
		return errors.New("unable to parse the exact native recipient Park proof")
	}
	key := envelope.Proof.AdmissionScope.ReceiptPublicKey
	if !pinnedHash([]byte(key), "472f882f48eab8dfdb0794320801cd690d3e2ebf30b3c613536a3c4eb1e77ab5") ||
		!envelope.VerifyPublicKey(key) || envelope.Proof.RecipientPark.Sequence != 634 ||
		envelope.Proof.Admission.NativeCommitUs != 1797210524827422 ||
		envelope.Proof.AdmissionScope.EffectiveDeadline.Format(time.RFC3339Nano) != "2026-12-14T01:08:45.149138Z" {
		return errors.New("the original synthetic recipient Park signature did not verify")
	}
	canonical, err := json.Marshal(envelope)
	if err != nil || !bytes.Equal(canonical, parkBody) {
		return errors.New("the original synthetic recipient Park proof is noncanonical")
	}
	var bridge voicewire.CallbackPhysicalPickupEvidence
	if json.Unmarshal(bridgeBody, &bridge) != nil || !bridge.Valid() || bridge.Kind != "native_bridge" ||
		bridge.BridgeSequence != 650 || bridge.SwitchCore != pins["core"] || bridge.Attempt != pins["attempt"] ||
		bridge.Station != target.terminalLeg || bridge.Recipient != target.recipientLeg || bridge.ProofDigest != envelope.ProofDigest {
		return errors.New("the original committed native Bridge proof did not verify")
	}
	return nil
}
