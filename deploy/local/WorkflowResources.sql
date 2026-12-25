-- WF, SCH, MLB, REF-5. Optional after Workflow Author, Schedule and Media Library.
-- Rehearsals keep immutable copies. The references identify the exact versions
-- used for review and never prevent safe retirement of a source.
BEGIN;
SET LOCAL search_path=pg_catalog;
SET LOCAL ROLE v2_schema_owner;
CREATE TABLE IF NOT EXISTS v2_workflow.rehearsals (
    tenant_id uuid NOT NULL,
    request_id uuid NOT NULL,
    workflow_id uuid NOT NULL,
    revision bigint NOT NULL,
    actor_id uuid NOT NULL,
    inputs jsonb NOT NULL CHECK(jsonb_typeof(inputs)='object'),
    calendar jsonb NOT NULL CHECK(jsonb_typeof(calendar)='object'),
    decision jsonb NOT NULL CHECK(jsonb_typeof(decision)='object'),
    audio bytea NOT NULL CHECK(octet_length(audio) BETWEEN 46 AND 1048576),
    audio_digest text GENERATED ALWAYS AS (encode(sha256(audio),'hex')) STORED,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id,request_id),
    FOREIGN KEY (tenant_id,workflow_id,revision)
        REFERENCES v2_workflow.publications(tenant_id,workflow_id,number),
    FOREIGN KEY (tenant_id,actor_id) REFERENCES v2_identity.users(tenant_id,id)
);
CREATE TABLE IF NOT EXISTS v2_workflow.rehearsal_steps (
    tenant_id uuid NOT NULL,
    request_id uuid NOT NULL,
    sequence integer NOT NULL CHECK(sequence BETWEEN 1 AND 16),
    node_id text NOT NULL CHECK(length(node_id) BETWEEN 1 AND 64),
    outcome text NOT NULL CHECK(outcome IN ('reviewed','chosen','alternative','invalid','no_input')),
    PRIMARY KEY (tenant_id,request_id,sequence),
    UNIQUE (tenant_id,request_id,node_id),
    FOREIGN KEY (tenant_id,request_id) REFERENCES v2_workflow.rehearsals(tenant_id,request_id) ON DELETE CASCADE
);
-- Fetching the saved cue is a prerequisite for marking it reviewed.
-- This records delivery preparation, never a claim of audible playback.
CREATE TABLE IF NOT EXISTS v2_workflow.rehearsal_cues (
    tenant_id uuid NOT NULL,
    request_id uuid NOT NULL,
    requested_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id,request_id),
    FOREIGN KEY (tenant_id,request_id) REFERENCES v2_workflow.rehearsals(tenant_id,request_id) ON DELETE CASCADE
);
DO $$
DECLARE rel text;
BEGIN
    FOREACH rel IN ARRAY ARRAY['rehearsals','rehearsal_steps','rehearsal_cues'] LOOP
        EXECUTE format('ALTER TABLE v2_workflow.%I ENABLE ROW LEVEL SECURITY',rel);
        EXECUTE format('ALTER TABLE v2_workflow.%I FORCE ROW LEVEL SECURITY',rel);
        EXECUTE format('DROP POLICY IF EXISTS rehearsal_scope ON v2_workflow.%I',rel);
        EXECUTE format('CREATE POLICY rehearsal_scope ON v2_workflow.%I TO v2_workflow,v2_schema_owner
          USING (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)
          WITH CHECK (tenant_id=nullif(current_setting(''app.current_tenant'',true),'''')::uuid)',rel);
    END LOOP;
END $$;
REVOKE ALL ON v2_workflow.rehearsals,v2_workflow.rehearsal_steps,v2_workflow.rehearsal_cues FROM PUBLIC,v2_workflow;
GRANT SELECT,INSERT ON v2_workflow.rehearsals,v2_workflow.rehearsal_steps,v2_workflow.rehearsal_cues TO v2_workflow;

-- Keep active workspace proof through each write and review. The runtime
-- login receives no directory or media-library table grants.
CREATE OR REPLACE FUNCTION v2_workflow.rehearsal_access(actor uuid) RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='1s' AS $$
DECLARE tenant uuid := nullif(current_setting('app.current_tenant',true),'')::uuid;
BEGIN
    PERFORM FROM v2_identity.tenants WHERE id=tenant AND active FOR SHARE;
    IF NOT FOUND THEN RETURN false; END IF;
    PERFORM FROM v2_identity.users WHERE tenant_id=tenant AND id=actor AND active AND role='admin' FOR SHARE;
    RETURN FOUND;
END $$;

CREATE OR REPLACE FUNCTION v2_workflow.rehearsal_inputs(actor uuid,calendar_id uuid,asset_id uuid)
RETURNS TABLE(definition jsonb,calendar_version bigint,audio bytea,asset_version bigint)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path=pg_catalog SET lock_timeout='1s' AS $$
DECLARE tenant uuid := nullif(current_setting('app.current_tenant',true),'')::uuid;
BEGIN
    IF NOT v2_workflow.rehearsal_access(actor) THEN RETURN; END IF;
    RETURN QUERY SELECT c.definition,c.version,a.audio,a.version
        FROM v2_schedule.calendars c JOIN v2_media_library.assets a USING (tenant_id)
        WHERE c.tenant_id=tenant AND c.id=calendar_id AND a.id=asset_id FOR SHARE OF c,a;
END $$;
REVOKE ALL ON FUNCTION v2_workflow.rehearsal_access(uuid), v2_workflow.rehearsal_inputs(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_workflow.rehearsal_access(uuid), v2_workflow.rehearsal_inputs(uuid,uuid,uuid) TO v2_workflow;

CREATE OR REPLACE FUNCTION v2_workflow.purge_rehearsals(target uuid)
RETURNS void LANGUAGE plpgsql SECURITY INVOKER SET search_path=pg_catalog AS $$
BEGIN
    IF target IS NULL OR target IS DISTINCT FROM nullif(current_setting('app.current_tenant',true),'')::uuid THEN
        RAISE EXCEPTION 'Purge requires matching owner scope';
    END IF;
    PERFORM FROM v2_identity.tenants WHERE id=target AND NOT active FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'Purge requires a suspended tenant'; END IF;
    DELETE FROM v2_workflow.rehearsals WHERE tenant_id=target;
END $$;
REVOKE ALL ON FUNCTION v2_workflow.purge_rehearsals(uuid) FROM PUBLIC,v2_workflow;
COMMIT;
