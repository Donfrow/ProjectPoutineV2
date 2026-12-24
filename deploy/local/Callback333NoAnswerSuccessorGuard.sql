-- 06 reached neither Browser Ready nor receipt acquisition. Preserve its immutable
-- commission while rejecting any attempt to reuse that generation or actor trust.
CREATE FUNCTION v2_voice.check_callback_333_07_predecessor() RETURNS trigger
LANGUAGE plpgsql SECURITY INVOKER SET search_path TO pg_catalog,pg_temp AS $check$
DECLARE
    prior v2_voice.callback_333_06_live_commission%ROWTYPE;
BEGIN
    SELECT * INTO STRICT prior FROM v2_voice.callback_333_06_live_commission WHERE scope='333dec1606';
    IF NOT v2_voice.callback_333_07_live_target()
       OR prior.not_after>=least(clock_timestamp(),NEW.not_before)
       OR prior.cohort_id=NEW.cohort_id OR prior.tenant_id=NEW.tenant_id
       OR prior.binding=NEW.binding OR prior.runtime_id=NEW.runtime_id OR prior.generation=NEW.generation
       OR prior.voice_pod=NEW.voice_pod OR prior.platform_pod=NEW.platform_pod OR prior.core=NEW.core
       OR prior.leaves && NEW.leaves
       OR EXISTS (SELECT FROM v2_voice.callback_333_06_live_intake) THEN
        RAISE EXCEPTION 'The expired 06 commission or successor isolation changed';
    END IF;
    IF __LIVE__ AND (
        (prior.tenant_id,prior.runtime_id,prior.generation,prior.core)<>
          ('a98956e3-ae77-4dae-b490-ace2946ead01','d62fd12f-eaba-4136-bcfb-a235d316ca7a',
           '7d2573b1-9d64-4fb8-8ba4-3ad8603a5417','425d1ff6-2828-4e52-a70e-1e564eb83d34')
        OR NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE
            (tenant_id,runtime_id,switch_core,binding,queue_id)=(prior.tenant_id,prior.runtime_id,prior.core,prior.binding,prior.queue_id)
            AND retired_at IS NOT NULL AND drained_at IS NOT NULL)
        OR NOT EXISTS (SELECT FROM v2_voice.callback_reservations r JOIN v2_routing.interactions i
            ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
            WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.state,i.state,i.revision,i.callback_source_id,i.enqueued_at)=
            (prior.tenant_id,'a85d3895-d28f-4a64-b724-d86e7c164b49','3c7cff24-983f-4590-8b50-6515d4f7b148',
            'expired','callback_waiting',4,'2b003a22-cafe-416f-85b1-9a7cd1588e0e','2026-12-17T15:57:37.014885Z'))
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE tenant_id=prior.tenant_id AND enabled)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_station_links WHERE tenant_id=prior.tenant_id AND ready_at IS NOT NULL)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE tenant_id=prior.tenant_id)
        OR EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipts WHERE tenant_id=prior.tenant_id)
        OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes WHERE tenant_id=prior.tenant_id)
    ) THEN
        RAISE EXCEPTION 'The archived failed 06 reservation was not safely retired';
    END IF;
    RETURN NEW;
END;
$check$;
REVOKE ALL ON FUNCTION v2_voice.check_callback_333_07_predecessor() FROM PUBLIC;
CREATE TRIGGER verify_predecessor BEFORE INSERT ON v2_voice.callback_333_07_live_commission
    FOR EACH ROW EXECUTE FUNCTION v2_voice.check_callback_333_07_predecessor();
