package routing

import (
	"context"
	"database/sql"
)

func verifyBridgedFixtureDrain(ctx context.Context, tx *sql.Tx, tenant, attempt string, proof CallbackStationProof) error {
	interaction, bridgeGrant, bridgeDigest := "76137a8e-9846-420c-b642-3566c869de94",
		"eb1dabbc-678d-4c12-8024-17267d36cf4d", "5559deb81f59042fc85e6d91d5e4172b0533ebe305282c73bc8df8078eb6ae41"
	sequence := 650
	mediaDigests := []string{}
	if attempt == "04d1072d-5605-49b3-9dcf-93a4c35f8447" {
		interaction = "e80f41c8-1a24-4750-b664-940379007143"
		bridgeGrant = "89b4a2c9-f1ff-4d0f-8b72-da3242cebbf5"
		bridgeDigest = "b106ac150078ccff5e9dbf20410a4c2f461aa0033e21a29cd5c22fdb040e9162"
		sequence = 632
		mediaDigests = []string{"d3acec41d62e73b0fac33bcf86742e396aee5eaa7955ae202eeea836c5570206",
			"a4fd02664c1ce4cb03475849a1aaa548b6e3844bc1ffb6ea8dc1175384d7b490"}
	}
	var exact bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT FROM v2_voice.callback_joined_attempts j
		JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task)=(r.tenant_id,r.interaction_id)
		JOIN v2_voice.callback_physical_bridge_grants b ON (b.tenant_id,b.attempt_id)=(j.tenant_id,j.attempt_id)
		JOIN v2_voice.callback_physical_pickup_evidence e ON (e.tenant_id,e.attempt_id,e.grant_id,e.switch_core)=(b.tenant_id,b.attempt_id,b.grant_id,b.switch_core)
		JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id)=(j.tenant_id,b.runtime_id)
		WHERE (j.tenant_id,j.attempt_id,b.runtime_id,v.retired_at,v.drained_at)=($1,$2,$3,$4,$4)
		  AND r.interaction_id=$5 AND q.recipient_kind='local_fixture'
		  AND q.inbound_ended_at IS NOT NULL AND b.execute_until<=$4
		  AND b.grant_id=$6
		  AND (b.station_leg,b.recipient_leg)=(j.station_leg,j.recipient_leg)
		  AND e.kind='native_bridge' AND e.bridge_sequence=$7
		  AND e.digest=decode($8,'hex')
		  AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
		                   j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0
		  AND (SELECT coalesce(array_agg(encode(other.digest,'hex') ORDER BY other.kind),'{}'::text[])
		      FROM v2_voice.callback_physical_pickup_evidence other
		      WHERE (other.tenant_id,other.attempt_id)=(j.tenant_id,j.attempt_id) AND other.kind<>'native_bridge')=$9::text[]
		  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickups d WHERE (d.tenant_id,d.attempt_id)=(j.tenant_id,j.attempt_id))
		FOR UPDATE OF j,b,e)`, tenant, attempt, proof.Scope.RuntimeID, proof.At, interaction, bridgeGrant, sequence, bridgeDigest, mediaDigests).Scan(&exact)
	if err != nil {
		return err
	}
	if !exact {
		return ErrConflict
	}
	return nil
}
