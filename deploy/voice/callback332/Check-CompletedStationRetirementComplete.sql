BEGIN;
SET LOCAL SESSION AUTHORIZATION v2_routing;
SELECT set_config('app.current_tenant',tenant_id::text,true),set_config('qa.retire_expected',:'expected_outcome',true)
FROM station_retirement_qa.input \gset
DO $completion$
DECLARE
    i station_retirement_qa.input%ROWTYPE;
    result record;
BEGIN
    SELECT * INTO STRICT i FROM station_retirement_qa.input;
    IF EXISTS(SELECT FROM v2_voice.installed_complete_callback_physical_wrap_up(i.tenant_id,i.runtime_id,i.agent_id,
        i.attempt_id,i.interaction_id,5,decode(repeat('04',32),'hex'),i.request_id,NULL)) THEN
        RAISE EXCEPTION 'Sibling session obtained the completed reservation';
    END IF;
    IF EXISTS(SELECT FROM v2_voice.installed_complete_callback_physical_wrap_up(
        '333a0000-0000-0000-0000-000000000090',i.runtime_id,i.agent_id,i.attempt_id,i.interaction_id,5,i.session_hash,i.request_id,NULL)) THEN
        RAISE EXCEPTION 'Foreign tenant could complete the reservation';
    END IF;
    SELECT * INTO STRICT result FROM v2_voice.installed_complete_callback_physical_wrap_up(i.tenant_id,i.runtime_id,i.agent_id,
        i.attempt_id,i.interaction_id,5,i.session_hash,i.request_id,NULL);
    IF result.outcome IS DISTINCT FROM current_setting('qa.retire_expected') OR result.interaction_id<>i.interaction_id
        OR result.revision<>6 OR result.completed_at IS NULL OR result.disposition_id IS NOT NULL THEN
        RAISE EXCEPTION 'Wrong exact Complete result %',result;
    END IF;
    SELECT * INTO STRICT result FROM v2_voice.installed_complete_callback_physical_wrap_up(i.tenant_id,i.runtime_id,i.agent_id,
        i.attempt_id,i.interaction_id,5,i.session_hash,'333a0000-0000-0000-0000-000000000091',NULL);
    IF result.outcome<>'conflict' OR result.interaction_id IS NOT NULL OR result.completed_at IS NOT NULL THEN
        RAISE EXCEPTION 'Changed request did not conflict';
    END IF;
END;
$completion$;
COMMIT;
