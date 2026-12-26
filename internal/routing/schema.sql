CREATE SCHEMA IF NOT EXISTS v2_routing AUTHORIZATION v2_schema_owner;

CREATE TABLE IF NOT EXISTS v2_routing.queues (
    tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS queue_name_unique ON v2_routing.queues (tenant_id, lower(name));

CREATE TABLE IF NOT EXISTS v2_routing.queue_members (
    tenant_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    PRIMARY KEY (tenant_id, queue_id, agent_id),
    FOREIGN KEY (tenant_id, queue_id) REFERENCES v2_routing.queues(tenant_id, id),
    FOREIGN KEY (tenant_id, agent_id) REFERENCES v2_identity.users(tenant_id, id)
);

-- ACD-1/3/6. Defaults retain strict FIFO, all skills and one shared slot.
-- Configuration belongs to the existing queue and membership, so removing
-- either removes its policy without leaving orphaned associations.
ALTER TABLE v2_routing.queues
    ADD COLUMN IF NOT EXISTS policy_revision bigint NOT NULL DEFAULT 1 CHECK (policy_revision>0),
    ADD COLUMN IF NOT EXISTS required_skill text NOT NULL DEFAULT '' CHECK (required_skill='' OR required_skill ~ '^[a-z][a-z0-9_-]{0,31}$'),
    ADD COLUMN IF NOT EXISTS overflow_seconds integer NOT NULL DEFAULT 0 CHECK (overflow_seconds BETWEEN 0 AND 86400);
ALTER TABLE v2_routing.queue_members
    ADD COLUMN IF NOT EXISTS routing_skills text[] NOT NULL DEFAULT '{}' CHECK (cardinality(routing_skills)<=8),
    ADD COLUMN IF NOT EXISTS reserve_agent boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS dispatch_priority smallint NOT NULL DEFAULT 0 CHECK (dispatch_priority BETWEEN 0 AND 9),
    ADD COLUMN IF NOT EXISTS slot_enabled boolean NOT NULL DEFAULT true;

CREATE TABLE IF NOT EXISTS v2_routing.agent_state (
    tenant_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    available boolean NOT NULL,
    idle_since timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, agent_id),
    FOREIGN KEY (tenant_id, agent_id) REFERENCES v2_identity.users(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_routing.interactions (
    tenant_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    queue_id uuid NOT NULL,
    external_id text NOT NULL CHECK (length(external_id) BETWEEN 1 AND 128),
    subject text NOT NULL CHECK (length(subject) BETWEEN 1 AND 256),
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'offered', 'active', 'wrap_up', 'completed')),
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    enqueued_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    assigned_agent_id uuid,
    offer_expires_at timestamptz,
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, external_id),
    FOREIGN KEY (tenant_id, queue_id) REFERENCES v2_routing.queues(tenant_id, id),
    FOREIGN KEY (tenant_id, assigned_agent_id) REFERENCES v2_identity.users(tenant_id, id),
    CHECK ((state = 'pending') = (assigned_agent_id IS NULL)),
    CHECK ((state = 'offered') = (offer_expires_at IS NOT NULL))
);
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS interactions_state_check;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT interactions_state_check
    CHECK (state IN ('pending', 'offered', 'connecting', 'active', 'wrap_up', 'completed', 'abandoned', 'voice_timed_out',
        'interrupted', 'transferred', 'callback_converted', 'callback_waiting', 'callback_offered', 'callback_reserved',
        'callback_active','callback_wrap_up','callback_completed'));
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS interactions_check;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT interactions_check
    CHECK ((state IN ('pending', 'abandoned', 'voice_timed_out', 'interrupted', 'callback_converted', 'callback_waiting')) =
        (assigned_agent_id IS NULL));
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS interactions_check1;
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS interaction_offer_deadline;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT interaction_offer_deadline
    CHECK ((state IN ('offered', 'callback_offered')) = (offer_expires_at IS NOT NULL));
ALTER TABLE v2_routing.interactions ADD COLUMN IF NOT EXISTS voice_deadline timestamptz;
ALTER TABLE v2_routing.interactions ADD COLUMN IF NOT EXISTS voice_can_answer boolean NOT NULL DEFAULT false;
ALTER TABLE v2_routing.interactions ADD COLUMN IF NOT EXISTS voice_browser_media boolean NOT NULL DEFAULT false;
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS voice_route_browser_media;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT voice_route_browser_media CHECK (
    NOT voice_browser_media OR (voice_can_answer AND voice_deadline IS NOT NULL)
);
ALTER TABLE v2_routing.interactions ADD COLUMN IF NOT EXISTS voice_end_pending boolean NOT NULL DEFAULT false;
ALTER TABLE v2_routing.interactions ADD COLUMN IF NOT EXISTS voice_call_id uuid;
ALTER TABLE v2_routing.interactions ADD COLUMN IF NOT EXISTS voice_source_id uuid;
ALTER TABLE v2_routing.interactions ADD COLUMN IF NOT EXISTS callback_source_id uuid;
ALTER TABLE v2_routing.interactions ADD COLUMN IF NOT EXISTS work_kind text NOT NULL DEFAULT 'standard';
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS voicemail_work_kind;
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS interaction_work_kind;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT interaction_work_kind CHECK (
    work_kind='standard' OR (work_kind='voicemail' AND voice_deadline IS NULL AND subject='Local voicemail'
      AND external_id COLLATE "C" ~ '^voicemail:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$')
    OR (work_kind='callback' AND voice_deadline IS NULL AND subject='Local queue callback'
      AND external_id COLLATE "C" ~ '^callback:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'));
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS callback_work_link;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT callback_work_link CHECK (
    (work_kind='callback') = (callback_source_id IS NOT NULL)
    AND (work_kind='callback') = (state IN ('callback_waiting','callback_offered','callback_reserved',
        'callback_active','callback_wrap_up','callback_completed'))
    AND (callback_source_id IS NULL OR callback_source_id<>id)
    AND (state<>'callback_converted' OR (work_kind='standard' AND voice_deadline IS NOT NULL AND voice_source_id IS NULL))
);
DO $voice_source_link$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid = 'v2_routing.interactions'::regclass
        AND conname = 'voice_source_task_fk') THEN
        ALTER TABLE v2_routing.interactions ADD CONSTRAINT voice_source_task_fk
            FOREIGN KEY (tenant_id, voice_source_id) REFERENCES v2_routing.interactions(tenant_id, id);
    END IF;
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid = 'v2_routing.interactions'::regclass
        AND conname = 'callback_source_task_fk') THEN
        ALTER TABLE v2_routing.interactions ADD CONSTRAINT callback_source_task_fk
            FOREIGN KEY (tenant_id, callback_source_id) REFERENCES v2_routing.interactions(tenant_id, id);
    END IF;
END;
$voice_source_link$;
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS voice_transfer_link;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT voice_transfer_link CHECK (
    (voice_call_id IS NULL) = (voice_source_id IS NULL)
    AND (voice_source_id IS NULL OR (voice_source_id <> id AND voice_can_answer AND voice_deadline IS NOT NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS voice_transfer_destination ON v2_routing.interactions (tenant_id, voice_source_id)
    WHERE voice_source_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS callback_destination ON v2_routing.interactions (tenant_id, callback_source_id)
    WHERE callback_source_id IS NOT NULL;
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS voice_route_end_pending;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT voice_route_end_pending CHECK (
    NOT voice_end_pending OR (voice_can_answer AND state = 'active')
);
ALTER TABLE v2_routing.interactions DROP CONSTRAINT IF EXISTS voice_route_source;
ALTER TABLE v2_routing.interactions ADD CONSTRAINT voice_route_source CHECK (
    (voice_deadline IS NULL AND NOT voice_can_answer AND state NOT IN ('connecting', 'voice_timed_out', 'interrupted', 'transferred')) OR
    (voice_deadline IS NOT NULL AND external_id COLLATE "C" ~ '^voice:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
        AND subject = 'Local voice call' AND (voice_can_answer OR state NOT IN ('connecting', 'active', 'wrap_up', 'completed', 'transferred'))
        AND (offer_expires_at IS NULL OR offer_expires_at <= voice_deadline))
);
CREATE INDEX IF NOT EXISTS pending_order ON v2_routing.interactions (tenant_id, enqueued_at, id) WHERE state = 'pending';
CREATE INDEX IF NOT EXISTS offer_deadline ON v2_routing.interactions (tenant_id, offer_expires_at) WHERE state = 'offered';
CREATE INDEX IF NOT EXISTS recent_interactions ON v2_routing.interactions (tenant_id, enqueued_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS live_work_including_connecting ON v2_routing.interactions (tenant_id)
WHERE state IN ('pending', 'offered', 'connecting', 'active', 'wrap_up');
CREATE INDEX IF NOT EXISTS callback_work_for_routing ON v2_routing.interactions (tenant_id)
WHERE state IN ('callback_waiting','callback_offered','callback_reserved');
-- CAP-1/2. Classify trusted routing identities once for dispatch, admission,
-- Agent snapshots and Queue Position. No subject or customer data is used.
CREATE OR REPLACE FUNCTION v2_routing.task_channel(kind text, deadline timestamptz, external_key text)
RETURNS text LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $channel$
    SELECT CASE WHEN kind='callback' OR deadline IS NOT NULL THEN 'voice'
        WHEN kind='voicemail' THEN 'voicemail'
        WHEN external_key LIKE 'chat:%' THEN 'chat'
        WHEN external_key LIKE 'sms:%' THEN 'sms'
        WHEN external_key LIKE 'mailbox:%' THEN 'email'
        WHEN external_key LIKE 'whatsapp:%' THEN 'whatsapp'
        WHEN external_key LIKE 'customapi:%' THEN 'customapi'
        ELSE 'synthetic' END
$channel$;
CREATE OR REPLACE FUNCTION v2_routing.default_channel_limits() RETURNS jsonb
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $defaults$
    SELECT '{"chat":{"ready":true,"max":4},"sms":{"ready":true,"max":4},
             "email":{"ready":true,"max":4},"whatsapp":{"ready":true,"max":4},
             "customapi":{"ready":true,"max":4},"synthetic":{"ready":true,"max":4}}'::jsonb
$defaults$;
-- Callback owners update only available or idle_since. A CHECK calling a
-- private helper would also require those roles to execute that helper on
-- every release. Validate at the policy write boundary instead.
CREATE OR REPLACE FUNCTION v2_routing.validate_channel_limits() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $valid$
BEGIN
    IF jsonb_typeof(NEW.channel_limits) IS DISTINCT FROM 'object' THEN
        RAISE EXCEPTION 'expected a channel policy' USING ERRCODE='23514';
    END IF;
    IF NOT (SELECT count(*)=6 AND bool_and((
            v2_routing.default_channel_limits() ? key AND
            jsonb_typeof(value->'ready')='boolean' AND jsonb_typeof(value->'max')='number' AND
            value->>'max' IN ('1','2','3','4') AND
            value=jsonb_build_object('ready',value->'ready','max',value->'max')
        ) IS TRUE) FROM jsonb_each(NEW.channel_limits)) THEN
        RAISE EXCEPTION 'invalid channel policy' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$valid$;
CREATE OR REPLACE FUNCTION v2_routing.channel_open(limits jsonb, channel text, occupied text[]) RETURNS boolean
LANGUAGE sql IMMUTABLE PARALLEL SAFE AS $open$
    SELECT ((limits->channel->>'ready')::boolean
        AND cardinality(array_positions(occupied,channel)) < (limits->channel->>'max')::integer) IS TRUE
$open$;
REVOKE ALL ON FUNCTION v2_routing.task_channel(text,timestamptz,text), v2_routing.default_channel_limits(),
    v2_routing.validate_channel_limits(), v2_routing.channel_open(jsonb,text,text[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_routing.task_channel(text,timestamptz,text), v2_routing.default_channel_limits(),
    v2_routing.channel_open(jsonb,text,text[]) TO v2_routing;

-- CAP-1/2, ACD-3/5. The occupied rows are authoritative, including after a
-- capacity reduction. Allocate a physical slot only when acquiring new work.
-- This applies equally to leased dispatch, manual and direct writer paths.
CREATE OR REPLACE FUNCTION v2_routing.allocate_channel_slot() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $slots$
DECLARE
    scope uuid := nullif(current_setting('app.current_tenant',true),'')::uuid;
    ceiling integer;
    used integer[];
    exclusive_work boolean;
    limits jsonb;
    assigned_channels text[];
    channel text := v2_routing.task_channel(NEW.work_kind,NEW.voice_deadline,NEW.external_id);
BEGIN
    -- Never accept a tenant selected by the row in place of a caller scope.
    -- Only an unrestricted bootstrap actor may populate a pristine fixture.
    IF scope IS DISTINCT FROM NEW.tenant_id AND (scope IS NOT NULL
        OR current_setting('role') NOT IN ('none',session_user::text)
        OR NOT EXISTS (SELECT FROM pg_roles WHERE rolname=session_user AND rolsuper)) THEN
        RAISE EXCEPTION 'slot admission requires matching tenant scope' USING ERRCODE='42501';
    END IF;
    IF TG_OP='UPDATE' AND OLD.state IN ('offered','connecting','active','wrap_up','callback_offered','callback_reserved','callback_active','callback_wrap_up') THEN
        IF channel IS DISTINCT FROM v2_routing.task_channel(OLD.work_kind,OLD.voice_deadline,OLD.external_id)
           OR NEW.work_kind IS DISTINCT FROM OLD.work_kind THEN
            RAISE EXCEPTION 'occupied work cannot change channels' USING ERRCODE='23514';
        END IF;
        IF OLD.tenant_id=NEW.tenant_id AND OLD.assigned_agent_id=NEW.assigned_agent_id THEN
            NEW.slot_number := OLD.slot_number;
            RETURN NEW;
        END IF;
    END IF;
    -- A frozen snapshot cannot safely re-check another writer after waiting.
    IF current_setting('transaction_isolation') IN ('repeatable read','serializable') THEN
        RAISE EXCEPTION 'use current occupancy for slot admission' USING ERRCODE='40001';
    END IF;
    IF scope IS NULL THEN
        PERFORM set_config('app.current_tenant',NEW.tenant_id::text,true);
    END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant_id::text,963634));
    SELECT digital_max,channel_limits INTO ceiling,limits FROM v2_routing.agent_state
       WHERE tenant_id=NEW.tenant_id AND agent_id=NEW.assigned_agent_id FOR SHARE;
    IF NOT FOUND THEN
        ceiling := 1;
        limits := v2_routing.default_channel_limits();
    END IF;
    SELECT coalesce(array_agg(slot_number),'{}'),bool_or(voice_deadline IS NOT NULL OR work_kind<>'standard'),
           coalesce(array_agg(v2_routing.task_channel(work_kind,voice_deadline,external_id)),'{}')
      INTO used,exclusive_work,assigned_channels FROM v2_routing.interactions
      WHERE tenant_id=NEW.tenant_id AND assigned_agent_id=NEW.assigned_agent_id AND id<>NEW.id
        AND state IN ('offered','connecting','active','wrap_up','callback_offered','callback_reserved','callback_active','callback_wrap_up');
    IF cardinality(used)>=ceiling OR exclusive_work
       OR (NEW.voice_deadline IS NULL AND NEW.work_kind='standard'
           AND NOT v2_routing.channel_open(limits,channel,assigned_channels))
       OR (cardinality(used)>0 AND (NEW.voice_deadline IS NOT NULL OR NEW.work_kind<>'standard')) THEN
        RAISE EXCEPTION 'agent capacity exhausted' USING ERRCODE='23505';
    END IF;
    SELECT min(n) INTO NEW.slot_number FROM generate_series(1,4) n WHERE n<>ALL(used);
    IF scope IS NULL THEN
        PERFORM set_config('app.current_tenant','',true);
    END IF;
    RETURN NEW;
END;
$slots$;
REVOKE ALL ON FUNCTION v2_routing.allocate_channel_slot() FROM PUBLIC;

-- D-19. Preserve the callback compatibility index name and predicate. Replace
-- its original single-slot key and install the guard in one transaction.
DO $routing_slots$
BEGIN
    PERFORM pg_advisory_xact_lock(38210,6147);
    ALTER TABLE v2_routing.agent_state
        ADD COLUMN IF NOT EXISTS digital_max smallint NOT NULL DEFAULT 1 CHECK (digital_max BETWEEN 1 AND 4),
        ADD COLUMN IF NOT EXISTS channel_limits jsonb NOT NULL DEFAULT v2_routing.default_channel_limits(),
        ADD COLUMN IF NOT EXISTS capacity_revision bigint NOT NULL DEFAULT 1 CHECK (capacity_revision>0);
    CREATE OR REPLACE TRIGGER validate_channel_limits BEFORE INSERT OR UPDATE OF channel_limits ON v2_routing.agent_state
        FOR EACH ROW EXECUTE FUNCTION v2_routing.validate_channel_limits();
    ALTER TABLE v2_routing.interactions
        ADD COLUMN IF NOT EXISTS slot_number smallint NOT NULL DEFAULT 1 CHECK (slot_number BETWEEN 1 AND 4);
    IF NOT EXISTS (SELECT FROM pg_index WHERE indexrelid=to_regclass('v2_routing.agent_one_open_with_callback_delivery')
       AND indisunique AND indisvalid AND indnkeyatts=3 AND pg_get_indexdef(indexrelid,3,false)='slot_number') THEN
        DROP INDEX IF EXISTS v2_routing.agent_one_open_with_callback_delivery;
        CREATE UNIQUE INDEX agent_one_open_with_callback_delivery ON v2_routing.interactions (tenant_id, assigned_agent_id, slot_number)
        WHERE state IN ('offered', 'connecting', 'active', 'wrap_up', 'callback_offered', 'callback_reserved', 'callback_active', 'callback_wrap_up');
    END IF;
    DROP TRIGGER IF EXISTS allocate_slot ON v2_routing.interactions;
    CREATE TRIGGER allocate_slot BEFORE INSERT OR UPDATE ON v2_routing.interactions
        FOR EACH ROW WHEN (NEW.state IN ('offered','connecting','active','wrap_up','callback_offered','callback_reserved','callback_active','callback_wrap_up'))
        EXECUTE FUNCTION v2_routing.allocate_channel_slot();
END;
$routing_slots$;
DROP INDEX IF EXISTS v2_routing.agent_one_open_with_callback_reservation;
DROP INDEX IF EXISTS v2_routing.dormant_callback_work;
DROP INDEX IF EXISTS v2_routing.agent_one_open_including_connecting;
DROP INDEX IF EXISTS v2_routing.callback_work_by_tenant;
DROP INDEX IF EXISTS v2_routing.agent_one_open_with_callback;
DROP INDEX IF EXISTS v2_routing.live_work_by_tenant;
DROP INDEX IF EXISTS v2_routing.agent_one_open_interaction;

CREATE TABLE IF NOT EXISTS v2_routing.outbox (
    tenant_id uuid NOT NULL,
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    interaction_id uuid NOT NULL,
    revision bigint NOT NULL,
    event_kind text NOT NULL,
    agent_id uuid,
    occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (tenant_id, id),
    UNIQUE (tenant_id, interaction_id, revision),
    FOREIGN KEY (tenant_id, interaction_id) REFERENCES v2_routing.interactions(tenant_id, id),
    FOREIGN KEY (tenant_id, agent_id) REFERENCES v2_identity.users(tenant_id, id)
);
-- INT-5: only the intake receipt can publish the revision-zero observation.
DO $lifecycle_event$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='v2_routing.outbox'::regclass
        AND conname='outbox_lifecycle_event') THEN
        ALTER TABLE v2_routing.outbox ADD CONSTRAINT outbox_lifecycle_event
            CHECK (revision > 0 AND event_kind <> 'task.received');
    END IF;
END;
$lifecycle_event$;

-- HRP-5. Seek only within the signed-in agent's actual handling events.
CREATE INDEX IF NOT EXISTS handled_by_agent ON v2_routing.outbox
    (tenant_id,agent_id,occurred_at DESC,interaction_id DESC,revision DESC)
    WHERE event_kind IN ('offer.accepted','interaction.voice_bridged','interaction.callback_bridged');

CREATE TABLE IF NOT EXISTS v2_routing.dispositions (
    tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
    id text NOT NULL CHECK (id COLLATE "C" ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,99}$' AND lower(id COLLATE "C") NOT LIKE 'dgrp-%'),
    label text NOT NULL CHECK (length(label) BETWEEN 1 AND 100),
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS disposition_label_unique ON v2_routing.dispositions (tenant_id, lower(label));

CREATE TABLE IF NOT EXISTS v2_routing.disposition_groups (
    tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
    id text NOT NULL DEFAULT ('dgrp-' || replace(gen_random_uuid()::text, '-', ''))
        CHECK (id COLLATE "C" ~ '^dgrp-[0-9a-f]{32}$'),
    name text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    PRIMARY KEY (tenant_id, id)
);
CREATE UNIQUE INDEX IF NOT EXISTS disposition_group_name_unique ON v2_routing.disposition_groups (tenant_id, lower(name));

CREATE TABLE IF NOT EXISTS v2_routing.disposition_group_members (
    tenant_id uuid NOT NULL,
    group_id text NOT NULL,
    disposition_id text NOT NULL,
    PRIMARY KEY (tenant_id, group_id, disposition_id),
    FOREIGN KEY (tenant_id, group_id) REFERENCES v2_routing.disposition_groups(tenant_id, id),
    FOREIGN KEY (tenant_id, disposition_id) REFERENCES v2_routing.dispositions(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_routing.queue_disposition_groups (
    tenant_id uuid NOT NULL,
    queue_id uuid NOT NULL,
    group_id text NOT NULL,
    PRIMARY KEY (tenant_id, queue_id, group_id),
    FOREIGN KEY (tenant_id, queue_id) REFERENCES v2_routing.queues(tenant_id, id),
    FOREIGN KEY (tenant_id, group_id) REFERENCES v2_routing.disposition_groups(tenant_id, id)
);

CREATE TABLE IF NOT EXISTS v2_routing.completion_receipts (
    tenant_id uuid NOT NULL,
    interaction_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    request_id uuid NOT NULL,
    from_revision bigint NOT NULL CHECK (from_revision > 0),
    disposition_id text,
    disposition_label text CHECK (length(disposition_label) BETWEEN 1 AND 100),
    PRIMARY KEY (tenant_id, request_id),
    UNIQUE (tenant_id, interaction_id),
    FOREIGN KEY (tenant_id, interaction_id) REFERENCES v2_routing.interactions(tenant_id, id),
    FOREIGN KEY (tenant_id, agent_id) REFERENCES v2_identity.users(tenant_id, id),
    FOREIGN KEY (tenant_id, disposition_id) REFERENCES v2_routing.dispositions(tenant_id, id),
    CHECK ((disposition_id IS NULL) = (disposition_label IS NULL))
);

DO $routing_rls$
DECLARE table_name text;
BEGIN
    FOREACH table_name IN ARRAY ARRAY[
        'queues', 'queue_members', 'agent_state', 'interactions', 'outbox', 'dispositions', 'completion_receipts',
        'disposition_groups', 'disposition_group_members', 'queue_disposition_groups'
    ] LOOP
        EXECUTE format('ALTER TABLE v2_routing.%I ENABLE ROW LEVEL SECURITY', table_name);
        EXECUTE format('ALTER TABLE v2_routing.%I FORCE ROW LEVEL SECURITY', table_name);
        EXECUTE format('DROP POLICY IF EXISTS tenant_scope ON v2_routing.%I', table_name);
        EXECUTE format(
            'CREATE POLICY tenant_scope ON v2_routing.%I USING (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid) WITH CHECK (tenant_id = nullif(current_setting(''app.current_tenant'', true), '''')::uuid)',
            table_name
        );
    END LOOP;
END;
$routing_rls$;

REVOKE ALL ON SCHEMA v2_routing FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA v2_routing FROM PUBLIC;
GRANT USAGE ON SCHEMA v2_routing TO v2_routing;
GRANT SELECT, INSERT ON v2_routing.queues, v2_routing.queue_members TO v2_routing;
GRANT UPDATE(policy_revision,required_skill,overflow_seconds) ON v2_routing.queues TO v2_routing;
GRANT UPDATE(routing_skills,reserve_agent,dispatch_priority,slot_enabled) ON v2_routing.queue_members TO v2_routing;
-- EVT-3: both sources share a broker message-ID namespace. Keep lifecycle
-- IDs database-generated so an ordinary writer cannot reuse a receipt ID.
REVOKE INSERT ON v2_routing.outbox FROM v2_routing;
GRANT SELECT, INSERT(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
    ON v2_routing.outbox TO v2_routing;
GRANT SELECT, INSERT ON v2_routing.dispositions, v2_routing.completion_receipts TO v2_routing;
GRANT SELECT, INSERT ON v2_routing.disposition_groups, v2_routing.disposition_group_members TO v2_routing;
GRANT SELECT, INSERT, DELETE ON v2_routing.queue_disposition_groups TO v2_routing;
GRANT SELECT, INSERT, UPDATE ON v2_routing.agent_state, v2_routing.interactions TO v2_routing;

CREATE OR REPLACE FUNCTION v2_routing.guard_callback_delivery_authority()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
    IF current_user = 'v2_routing' THEN
        IF TG_TABLE_NAME = 'interactions' THEN
            IF NEW.state IN ('callback_active','callback_wrap_up','callback_completed') OR
               (TG_OP='UPDATE' AND OLD.state IN ('callback_active','callback_wrap_up','callback_completed')) THEN
                RAISE EXCEPTION 'callback delivery lifecycle requires fixture authority' USING ERRCODE='42501';
            END IF;
        ELSIF TG_TABLE_NAME = 'outbox' THEN
            IF NEW.event_kind IN ('interaction.callback_bridged','interaction.callback_wrap_up','interaction.callback_completed') OR
               (NEW.event_kind IN ('offer.accepted','interaction.voice_bridged','interaction.wrap_up','interaction.completed') AND EXISTS (
                   SELECT FROM v2_routing.interactions i WHERE i.tenant_id=NEW.tenant_id AND i.id=NEW.interaction_id AND i.work_kind='callback')) THEN
                RAISE EXCEPTION 'callback delivery event requires fixture authority' USING ERRCODE='42501';
            END IF;
        ELSIF TG_TABLE_NAME = 'completion_receipts' AND EXISTS (
            SELECT FROM v2_routing.interactions i WHERE i.tenant_id=NEW.tenant_id AND i.id=NEW.interaction_id AND i.work_kind='callback') THEN
            RAISE EXCEPTION 'callback completion requires fixture authority' USING ERRCODE='42501';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION v2_routing.guard_callback_delivery_authority() FROM PUBLIC;
DROP TRIGGER IF EXISTS guard_callback_delivery_interactions ON v2_routing.interactions;
CREATE TRIGGER guard_callback_delivery_interactions BEFORE INSERT OR UPDATE ON v2_routing.interactions
    FOR EACH ROW EXECUTE FUNCTION v2_routing.guard_callback_delivery_authority();
DROP TRIGGER IF EXISTS guard_callback_delivery_outbox ON v2_routing.outbox;
CREATE TRIGGER guard_callback_delivery_outbox BEFORE INSERT ON v2_routing.outbox
    FOR EACH ROW EXECUTE FUNCTION v2_routing.guard_callback_delivery_authority();
DROP TRIGGER IF EXISTS guard_callback_delivery_completion ON v2_routing.completion_receipts;
CREATE TRIGGER guard_callback_delivery_completion BEFORE INSERT ON v2_routing.completion_receipts
    FOR EACH ROW EXECUTE FUNCTION v2_routing.guard_callback_delivery_authority();

-- PostgreSQL coalesces identical hints per transaction. Lost notifications
-- are harmless because the daemon also rescans committed work and deadlines.
CREATE OR REPLACE FUNCTION v2_routing.wake_router() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
    -- LISTEN has no per-role ACL. Never put tenant or work identifiers here.
    PERFORM pg_notify('v2_router_wake', '');
    RETURN NULL;
END;
$$;
REVOKE ALL ON FUNCTION v2_routing.wake_router() FROM PUBLIC;
DROP TRIGGER IF EXISTS task_router_work ON v2_routing.interactions;
CREATE TRIGGER task_router_work AFTER INSERT OR UPDATE OF state,queue_id ON v2_routing.interactions
    FOR EACH ROW EXECUTE FUNCTION v2_routing.wake_router();
DROP TRIGGER IF EXISTS task_router_available ON v2_routing.agent_state;
CREATE TRIGGER task_router_available AFTER INSERT OR UPDATE OF available,digital_max,channel_limits ON v2_routing.agent_state
    FOR EACH ROW WHEN (NEW.available) EXECUTE FUNCTION v2_routing.wake_router();
DROP TRIGGER IF EXISTS task_router_membership ON v2_routing.queue_members;
CREATE TRIGGER task_router_membership AFTER INSERT ON v2_routing.queue_members
    FOR EACH ROW EXECUTE FUNCTION v2_routing.wake_router();

-- A base install has no private station service. Defer resolving its
-- eligibility function until a private recipient actually needs it.
CREATE OR REPLACE FUNCTION v2_routing.private_recipient(t uuid,b uuid,q uuid)
RETURNS boolean LANGUAGE plpgsql SECURITY INVOKER SET search_path TO pg_catalog AS $$
BEGIN
    IF to_regprocedure('v2_voice.callback_service_recipient(uuid,uuid,uuid)') IS NULL THEN
        RETURN false;
    END IF;
    RETURN v2_voice.callback_service_recipient(t,b,q);
END;
$$;
REVOKE ALL ON FUNCTION v2_routing.private_recipient(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_routing.private_recipient(uuid,uuid,uuid) TO v2_routing;

-- Standard admin intake. The immutable receipt doubles as the local
-- task.received event. Delivery metadata is the only mutable portion.
CREATE TABLE IF NOT EXISTS v2_routing.intake_outbox (
    tenant_id uuid NOT NULL REFERENCES v2_identity.tenants(id),
    id uuid NOT NULL DEFAULT gen_random_uuid(),
    event_id uuid NOT NULL DEFAULT gen_random_uuid(),
    event_kind text NOT NULL DEFAULT 'task.received' CHECK (event_kind='task.received'),
    external_id text NOT NULL CHECK (length(external_id) BETWEEN 1 AND 120),
    queue_id uuid NOT NULL,
    subject text NOT NULL CHECK (length(subject) BETWEEN 1 AND 200),
    received_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    dispatch_after timestamptz DEFAULT clock_timestamp(),
    delivered_at timestamptz,
    pending_queue uuid GENERATED ALWAYS AS (CASE WHEN delivered_at IS NULL THEN queue_id END) STORED,
    CHECK ((dispatch_after IS NULL) <> (delivered_at IS NULL)),
    PRIMARY KEY (tenant_id,id),
    UNIQUE (tenant_id,event_id),
    UNIQUE (tenant_id,external_id),
    FOREIGN KEY (tenant_id,pending_queue) REFERENCES v2_routing.queues(tenant_id,id)
);
-- INT-4, EVT-3: routing handoff and history publication are independent.
-- Old receipts and adopted legacy interactions have no new event to publish.
ALTER TABLE v2_routing.intake_outbox ADD COLUMN IF NOT EXISTS history_required boolean NOT NULL DEFAULT false;
ALTER TABLE v2_routing.intake_outbox ADD COLUMN IF NOT EXISTS history_sequence bigint
    CHECK (history_sequence IS NULL OR (history_required AND history_sequence > 0));
CREATE INDEX IF NOT EXISTS intake_history_pending ON v2_routing.intake_outbox(tenant_id,received_at,event_id)
    WHERE history_required AND history_sequence IS NULL;
CREATE INDEX IF NOT EXISTS intake_pending ON v2_routing.intake_outbox(tenant_id,queue_id,received_at,id)
    WHERE delivered_at IS NULL;
ALTER TABLE v2_routing.intake_outbox ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_routing.intake_outbox FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_scope ON v2_routing.intake_outbox;
CREATE POLICY tenant_scope ON v2_routing.intake_outbox TO v2_routing
    USING (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid)
    WITH CHECK (tenant_id=nullif(current_setting('app.current_tenant',true),'')::uuid);
-- Replace the old table-wide INSERT grant. The database generates the event
-- identity and only the history relay may set its broker sequence.
REVOKE INSERT ON v2_routing.intake_outbox FROM v2_routing;
GRANT SELECT, INSERT(tenant_id,id,queue_id,external_id,subject,received_at,dispatch_after,delivered_at,history_required),
    UPDATE(dispatch_after,delivered_at) ON v2_routing.intake_outbox TO v2_routing;

DROP POLICY IF EXISTS intake_discovery ON v2_routing.intake_outbox;
CREATE POLICY intake_discovery ON v2_routing.intake_outbox FOR SELECT TO v2_schema_owner
    USING (delivered_at IS NULL);
CREATE OR REPLACE FUNCTION v2_routing.intake_due(after_id uuid)
RETURNS TABLE(id uuid) LANGUAGE sql STABLE SECURITY DEFINER SET search_path TO pg_catalog AS $$
    SELECT DISTINCT head.tenant_id FROM (
        SELECT DISTINCT ON (o.tenant_id,o.queue_id) o.tenant_id,o.dispatch_after
        FROM v2_routing.intake_outbox o JOIN v2_identity.tenants t ON t.id=o.tenant_id
        WHERE t.active AND o.delivered_at IS NULL AND (after_id IS NULL OR o.tenant_id>after_id)
        ORDER BY o.tenant_id,o.queue_id,o.received_at,o.id
    ) head WHERE head.dispatch_after<=statement_timestamp() ORDER BY head.tenant_id LIMIT 64
$$;
REVOKE ALL ON FUNCTION v2_routing.intake_due(uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_routing.intake_due(uuid) TO v2_routing;

-- Older routers may still be running during a rolling upgrade. They take
-- the same tenant lock, but cannot mint a second ID for a reserved receipt.
CREATE OR REPLACE FUNCTION v2_routing.guard_intake_id() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
    IF EXISTS (SELECT FROM v2_routing.intake_outbox o WHERE o.tenant_id=NEW.tenant_id
        AND o.external_id=NEW.external_id AND o.id<>NEW.id) THEN
        RAISE EXCEPTION 'reserved intake identifier' USING ERRCODE='23505';
    END IF;
    RETURN NEW;
END;
$$;
REVOKE ALL ON FUNCTION v2_routing.guard_intake_id() FROM PUBLIC;
DROP TRIGGER IF EXISTS guard_intake_id ON v2_routing.interactions;
CREATE TRIGGER guard_intake_id BEFORE INSERT ON v2_routing.interactions
    FOR EACH ROW WHEN (current_user='v2_routing') EXECUTE FUNCTION v2_routing.guard_intake_id();
