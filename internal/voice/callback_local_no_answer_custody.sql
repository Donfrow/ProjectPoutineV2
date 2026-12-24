-- The existing custody trigger protects the transfer for the lifetime of the call.
-- Run after the local physical no-answer receipts and apply catalogs, in one transaction.
GRANT SELECT (settlement_kind,settled_at,evidence_at,adapter_boot)
    ON v2_voice.callback_station_claims TO v2_callback_custody_definer;
GRANT SELECT (tenant_id,attempt_id,runtime_id,kind,station_leg,recipient_leg,sequence,terminal_raw_at,
    switch_core,adapter_boot,custody_digest,park_digest,readiness_nonce,ready_until,original_deadline,
    interaction_id,reserved_revision,role_oid,leaf_fingerprint,timer_at,progress_sequence,recorded_at)
    ON v2_voice.callback_local_no_answer_receipts TO v2_callback_custody_definer;
DROP POLICY IF EXISTS custody_terminal_pair_read ON v2_voice.callback_local_no_answer_receipts;
CREATE POLICY custody_terminal_pair_read ON v2_voice.callback_local_no_answer_receipts
    FOR SELECT TO v2_callback_custody_definer
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);

CREATE OR REPLACE FUNCTION v2_voice.guard_callback_custody_join() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path TO pg_catalog,pg_temp SET app.current_tenant TO ''
AS $guard$
BEGIN
    IF TG_OP<>'INSERT' THEN
        PERFORM set_config('app.current_tenant',OLD.tenant_id::text,true);
        -- The settlement function locks the claim and settles it immediately before the join.
        -- Only the original paired observations may fill the six empty terminal fields.
        IF TG_OP='UPDATE' AND NEW.final_outcome='no-bridge'
            AND num_nonnulls(OLD.bridge_claimed_at,OLD.bridge_seq,OLD.bridge_at,OLD.station_terminal_seq,
                OLD.station_terminal_at,OLD.recipient_terminal_seq,OLD.recipient_terminal_at,OLD.final_outcome,OLD.finalized_at)=0
            AND to_jsonb(OLD)-ARRAY['station_terminal_seq','station_terminal_at','recipient_terminal_seq',
                'recipient_terminal_at','final_outcome','finalized_at']
              = to_jsonb(NEW)-ARRAY['station_terminal_seq','station_terminal_at','recipient_terminal_seq',
                'recipient_terminal_at','final_outcome','finalized_at']
            AND EXISTS (
                SELECT FROM v2_voice.callback_custody_transfers m
                JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id,switch_core)
                JOIN v2_voice.callback_local_no_answer_receipts s USING (tenant_id,attempt_id,switch_core,runtime_id,adapter_boot)
                JOIN v2_voice.callback_local_no_answer_receipts b USING (tenant_id,attempt_id,switch_core,runtime_id,adapter_boot)
                WHERE (m.tenant_id,m.attempt_id,m.station_leg,m.recipient_leg,m.park_sequence,m.park_commit_at,m.transferred_at)
                    =(OLD.tenant_id,OLD.attempt_id,OLD.station_leg,OLD.recipient_leg,OLD.park_seq,OLD.park_at,OLD.claimed_at)
                  AND (c.settlement_kind,c.station_leg,c.settled_at,c.evidence_at)
                    =('station-terminal',OLD.station_leg,NEW.finalized_at,NEW.station_terminal_at)
                  AND (s.kind,s.station_leg,s.recipient_leg,s.sequence,s.terminal_raw_at,s.custody_digest,s.original_deadline)
                    =('station',OLD.station_leg,OLD.recipient_leg,NEW.station_terminal_seq,NEW.station_terminal_at,m.custody_digest,c.deadline)
                  AND (b.kind,b.station_leg,b.recipient_leg,b.sequence,b.terminal_raw_at,b.custody_digest,b.original_deadline)
                    =('recipient',OLD.station_leg,OLD.recipient_leg,NEW.recipient_terminal_seq,NEW.recipient_terminal_at,m.custody_digest,c.deadline)
                  AND (s.interaction_id,s.reserved_revision,s.park_digest,s.readiness_nonce,s.ready_until)
                    =(b.interaction_id,b.reserved_revision,b.park_digest,b.readiness_nonce,b.ready_until)
                  AND s.role_oid<>b.role_oid AND s.leaf_fingerprint<>b.leaf_fingerprint
                  AND s.sequence>b.progress_sequence AND s.sequence<>b.sequence AND s.terminal_raw_at>=b.timer_at
                  AND b.timer_at<=b.terminal_raw_at+interval '50 milliseconds' AND b.terminal_raw_at<b.ready_until
                  AND NEW.finalized_at>=greatest(c.deadline,s.recorded_at,b.recorded_at)
            ) THEN RETURN NEW;
        END IF;
        IF EXISTS (SELECT FROM v2_voice.callback_custody_transfers AS moved
            WHERE moved.tenant_id=OLD.tenant_id AND moved.attempt_id=OLD.attempt_id) THEN
            RAISE EXCEPTION 'transferred callback custody is retained' USING ERRCODE='23514';
        END IF;
        IF TG_OP='DELETE' THEN RETURN OLD; END IF;
    END IF;
    PERFORM set_config('app.current_tenant',NEW.tenant_id::text,true);
    IF EXISTS (SELECT FROM v2_voice.callback_station_service_intents AS intent
            WHERE intent.tenant_id=NEW.tenant_id AND intent.attempt_id=NEW.attempt_id AND intent.claim_mode='browser') THEN
        IF TG_OP<>'INSERT' OR NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfers AS moved
            WHERE (moved.tenant_id,moved.attempt_id,moved.station_leg,moved.recipient_leg,moved.park_sequence,
                moved.park_commit_at,moved.transferred_at)=(NEW.tenant_id,NEW.attempt_id,NEW.station_leg,NEW.recipient_leg,
                NEW.park_seq,NEW.park_at,NEW.claimed_at))
           OR num_nonnulls(NEW.bridge_claimed_at,NEW.bridge_seq,NEW.bridge_at,NEW.station_terminal_seq,NEW.station_terminal_at,
                NEW.recipient_terminal_seq,NEW.recipient_terminal_at,NEW.final_outcome,NEW.finalized_at)>0 THEN
            RAISE EXCEPTION 'browser callback join requires exact custody transfer' USING ERRCODE='23514';
        END IF;
    END IF;
    RETURN NEW;
END;
$guard$;
