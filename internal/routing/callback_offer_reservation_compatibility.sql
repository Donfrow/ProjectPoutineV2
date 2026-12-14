-- Rehearse the installed-shaped offer and reservation boundary without delivery authority.
-- The caller owns the transaction, target isolation, and replay marker.
DO $callback_routing_preflight$
BEGIN
    IF current_user <> 'v2_schema_owner' OR current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN
        RAISE EXCEPTION 'callback offer and reservation compatibility requires the disposable V2 schema owner';
    END IF;
    IF (SELECT count(*) FROM pg_catalog.pg_constraint
        WHERE conrelid='v2_routing.interactions'::regclass AND contype='c' AND convalidated
          AND conname IN ('interactions_state_check','interactions_check1','callback_work_link')
          AND strpos(pg_catalog.pg_get_constraintdef(oid),'callback_offered')=0)<>3
       OR pg_catalog.to_regclass('v2_voice.callback_reservations') IS NULL
       OR pg_catalog.to_regclass('v2_voice.callback_station_claims') IS NULL
       OR pg_catalog.to_regclass('v2_routing.agent_one_open_including_connecting') IS NULL
       OR pg_catalog.to_regclass('v2_routing.agent_one_open_with_callback_delivery') IS NOT NULL THEN
        RAISE EXCEPTION 'callback offer and reservation compatibility requires the original installed-shaped catalog';
    END IF;
END;
$callback_routing_preflight$;

ALTER TABLE v2_routing.interactions
    DROP CONSTRAINT interactions_state_check,
    ADD CONSTRAINT interactions_state_check CHECK (
        state IN ('pending','offered','connecting','active','wrap_up','completed','abandoned',
            'voice_timed_out','interrupted','transferred','callback_converted',
            'callback_waiting','callback_offered','callback_reserved')
    ),
    DROP CONSTRAINT interactions_check1,
    ADD CONSTRAINT interaction_offer_deadline CHECK (
        (state IN ('offered','callback_offered'))=(offer_expires_at IS NOT NULL)
    ),
    DROP CONSTRAINT callback_work_link,
    ADD CONSTRAINT callback_work_link CHECK (
        (work_kind='callback')=(callback_source_id IS NOT NULL)
        AND (work_kind='callback')=(state IN ('callback_waiting','callback_offered','callback_reserved'))
        AND (callback_source_id IS NULL OR callback_source_id<>id)
        AND (state<>'callback_converted' OR (work_kind='standard' AND voice_deadline IS NOT NULL AND voice_source_id IS NULL))
    );

CREATE INDEX callback_work_for_routing ON v2_routing.interactions (tenant_id)
    WHERE state IN ('callback_waiting','callback_offered','callback_reserved');
CREATE UNIQUE INDEX agent_one_open_with_callback_delivery
    ON v2_routing.interactions (tenant_id,assigned_agent_id)
    WHERE state IN ('offered','connecting','active','wrap_up','callback_offered','callback_reserved','callback_active','callback_wrap_up');

CREATE FUNCTION v2_routing.guard_callback_offer_reservation_work()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        IF current_user='v2_routing' AND OLD.work_kind='callback' THEN
            RAISE EXCEPTION 'callback work is retained' USING ERRCODE='42501';
        END IF;
        RETURN OLD;
    END IF;
    IF current_user<>'v2_routing' THEN RETURN NEW; END IF;
    IF TG_OP='INSERT' THEN
        IF NEW.work_kind='callback' AND (NEW.state<>'callback_waiting' OR NEW.revision<>1) THEN
            RAISE EXCEPTION 'callback work must start waiting at its original revision' USING ERRCODE='23514';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.work_kind<>'callback' AND NEW.work_kind<>'callback' THEN RETURN NEW; END IF;

    IF (OLD.tenant_id,OLD.id,OLD.queue_id,OLD.external_id,OLD.subject,OLD.work_kind,OLD.callback_source_id,OLD.enqueued_at)
       IS DISTINCT FROM (NEW.tenant_id,NEW.id,NEW.queue_id,NEW.external_id,NEW.subject,NEW.work_kind,NEW.callback_source_id,NEW.enqueued_at) THEN
        RAISE EXCEPTION 'callback work lineage is immutable' USING ERRCODE='23514';
    END IF;
    IF (OLD.state,OLD.revision,OLD.assigned_agent_id,OLD.offer_expires_at)
       IS NOT DISTINCT FROM (NEW.state,NEW.revision,NEW.assigned_agent_id,NEW.offer_expires_at) THEN RETURN NEW; END IF;
    IF NEW.revision<>OLD.revision+1 OR
       (OLD.state,NEW.state) NOT IN (('callback_waiting','callback_offered'),('callback_offered','callback_reserved'),
          ('callback_offered','callback_waiting'),('callback_reserved','callback_waiting'))
       OR (NEW.state='callback_reserved' AND (NEW.assigned_agent_id<>OLD.assigned_agent_id OR OLD.offer_expires_at<=clock_timestamp())) THEN
        RAISE EXCEPTION 'invalid callback offer or reservation transition' USING ERRCODE='23514';
    END IF;
    IF NEW.state='callback_waiting' THEN
        IF OLD.state='callback_reserved' AND EXISTS (
            SELECT FROM v2_voice.callback_reservations r JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
            WHERE (r.tenant_id,r.interaction_id,r.offer_revision)=(OLD.tenant_id,OLD.id,OLD.revision-1)
              AND c.settled_at IS NULL
        ) THEN
            RAISE EXCEPTION 'unsettled callback station retains routing capacity' USING ERRCODE='42501';
        END IF;
        RETURN NEW;
    END IF;

    IF (NEW.state='callback_offered' AND (NEW.offer_expires_at<=clock_timestamp()
            OR NEW.offer_expires_at>clock_timestamp()+interval '30 seconds'))
       OR NOT EXISTS (
        SELECT FROM v2_voice.callback_requests q
        JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(q.tenant_id,q.binding,q.queue_id)
        JOIN v2_routing.interactions s ON (s.tenant_id,s.id,s.queue_id)=(q.tenant_id,q.source_task,q.queue_id)
        JOIN v2_routing.queue_members m ON (m.tenant_id,m.queue_id,m.agent_id)=(q.tenant_id,q.queue_id,NEW.assigned_agent_id)
        JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(m.tenant_id,m.agent_id)
        JOIN v2_identity.users u ON (u.tenant_id,u.id)=(m.tenant_id,m.agent_id)
        WHERE (q.tenant_id,q.callback_task,q.queue_id,q.source_task)=(NEW.tenant_id,NEW.id,NEW.queue_id,NEW.callback_source_id)
          AND NEW.external_id='callback:'||q.id::text AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
          AND s.state='callback_converted' AND s.external_id='voice:'||q.call_id::text
          AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers
          AND (NEW.state<>'callback_reserved' OR b.local_callback_reservations)
          AND u.active AND u.role='agent' AND a.available
        FOR SHARE OF b
    ) THEN
        RAISE EXCEPTION 'callback offer or reservation lacks its original enabled scope' USING ERRCODE='42501';
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION v2_voice.guard_callback_reservation_lineage()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        IF current_user='v2_routing' THEN RAISE EXCEPTION 'callback reservations are retained' USING ERRCODE='42501'; END IF;
        RETURN OLD;
    END IF;
    IF current_user<>'v2_routing' THEN RETURN NEW; END IF;
    IF TG_OP='INSERT' THEN
        IF NEW.state<>'reserved' OR NOT isfinite(NEW.deadline) OR NEW.deadline<=clock_timestamp()
           OR NOT v2_identity.lock_agent_session(NEW.tenant_id,NEW.agent_id,NEW.session_hash) THEN
            RAISE EXCEPTION 'callback reservation lacks its original live session and cutoff' USING ERRCODE='23514';
        END IF;
        IF NOT EXISTS (
            SELECT FROM v2_voice.callback_requests q
            WHERE (q.tenant_id,q.callback_task,q.binding,q.queue_id)=(NEW.tenant_id,NEW.interaction_id,NEW.binding,NEW.queue_id)
        ) THEN
            RAISE EXCEPTION 'callback reservation does not match the original request binding' USING ERRCODE='23514';
        END IF;
        RETURN NEW;
    END IF;
    IF (OLD.tenant_id,OLD.attempt_id,OLD.interaction_id,OLD.binding,OLD.queue_id,OLD.agent_id,OLD.offer_revision,
            OLD.request_id,OLD.session_hash,OLD.deadline)
       IS DISTINCT FROM (NEW.tenant_id,NEW.attempt_id,NEW.interaction_id,NEW.binding,NEW.queue_id,NEW.agent_id,NEW.offer_revision,
            NEW.request_id,NEW.session_hash,NEW.deadline) THEN
        RAISE EXCEPTION 'callback reservation lineage is immutable' USING ERRCODE='23514';
    END IF;
    IF NEW.state<>OLD.state AND (OLD.state<>'reserved' OR NEW.state NOT IN ('cancelled','expired','withdrawn')) THEN
        RAISE EXCEPTION 'invalid callback reservation release transition' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;

-- The CTE can touch either row first. At statement/transaction end, lock and
-- validate the final pair. The existing live-reservation uniqueness covers
-- absence races, and the interaction row serializes both directions.
CREATE FUNCTION v2_routing.check_callback_reservation_pair()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
DECLARE
    task_id uuid;
    task v2_routing.interactions%ROWTYPE;
    live v2_voice.callback_reservations%ROWTYPE;
    accepted v2_voice.callback_reservations%ROWTYPE;
    has_live boolean;
BEGIN
    IF current_user<>'v2_routing' THEN RETURN NULL; END IF;
    IF TG_TABLE_SCHEMA='v2_routing' THEN task_id := NEW.id;
    ELSE task_id := NEW.interaction_id;
    END IF;

    SELECT i.* INTO task FROM v2_routing.interactions i
    WHERE (i.tenant_id,i.id)=(NEW.tenant_id,task_id) FOR NO KEY UPDATE OF i;
    IF NOT FOUND OR task.work_kind<>'callback' THEN
        RAISE EXCEPTION 'reservation work is not the original callback' USING ERRCODE='23514';
    END IF;
    SELECT r.* INTO live FROM v2_voice.callback_reservations r
    WHERE (r.tenant_id,r.interaction_id)=(NEW.tenant_id,task_id) AND r.state='reserved' FOR SHARE OF r;
    has_live := FOUND;
    IF (task.state='callback_reserved')<>has_live OR (has_live AND
        (live.agent_id,live.queue_id,live.offer_revision) IS DISTINCT FROM (task.assigned_agent_id,task.queue_id,task.revision-1)) THEN
        RAISE EXCEPTION 'callback task and live reservation disagree' USING ERRCODE='23514';
    END IF;

    IF TG_TABLE_SCHEMA='v2_routing' THEN
        IF TG_OP='INSERT' THEN
            -- Conversion inserts the waiting task before inserting the bound request.
            IF NOT EXISTS (
                SELECT FROM v2_voice.callback_requests q
                JOIN v2_routing.interactions s ON (s.tenant_id,s.id,s.queue_id)=(q.tenant_id,q.source_task,q.queue_id)
                WHERE (q.tenant_id,q.callback_task,q.queue_id,q.source_task)=(NEW.tenant_id,task_id,NEW.queue_id,NEW.callback_source_id)
                  AND NEW.external_id='callback:'||q.id::text AND s.external_id='voice:'||q.call_id::text
                  AND s.state='callback_converted' AND s.enqueued_at=NEW.enqueued_at
            ) THEN
                RAISE EXCEPTION 'waiting callback lacks the original conversion and queue rank' USING ERRCODE='23514';
            END IF;
        ELSIF OLD.state='callback_offered' AND NEW.state='callback_reserved' THEN
            SELECT r.* INTO accepted FROM v2_voice.callback_reservations r
            WHERE (r.tenant_id,r.interaction_id,r.offer_revision)=(NEW.tenant_id,task_id,OLD.revision) FOR SHARE OF r;
            IF NOT FOUND OR (accepted.agent_id,accepted.queue_id,accepted.deadline)
               IS DISTINCT FROM (OLD.assigned_agent_id,OLD.queue_id,OLD.offer_expires_at) THEN
                RAISE EXCEPTION 'callback reservation did not retain the original offer and cutoff' USING ERRCODE='23514';
            END IF;
        END IF;
    ELSIF TG_OP='INSERT' AND (NOT has_live OR live.attempt_id<>NEW.attempt_id) THEN
        RAISE EXCEPTION 'new callback reservation has no matching reserved work' USING ERRCODE='23514';
    END IF;
    RETURN NULL;
END;
$$;

CREATE FUNCTION v2_routing.guard_callback_offer_reservation_output()
RETURNS trigger LANGUAGE plpgsql SET search_path TO pg_catalog AS $$
BEGIN
    IF current_user<>'v2_routing' THEN RETURN NEW; END IF;
    IF TG_TABLE_NAME='outbox' THEN
        IF NEW.event_kind IN ('interaction.callback_queued','interaction.callback_converted') THEN
            IF NEW.agent_id IS NOT NULL OR NOT EXISTS (
                SELECT FROM v2_routing.interactions i
                WHERE (i.tenant_id,i.id,i.revision)=(NEW.tenant_id,NEW.interaction_id,NEW.revision)
                  AND ((NEW.event_kind='interaction.callback_queued' AND i.work_kind='callback' AND i.state='callback_waiting')
                    OR (NEW.event_kind='interaction.callback_converted' AND i.work_kind='standard' AND i.state='callback_converted'))
            ) THEN
                RAISE EXCEPTION 'callback conversion event does not match its interaction' USING ERRCODE='42501';
            END IF;
        ELSIF NEW.event_kind IN ('interaction.callback_bridged','interaction.callback_wrap_up','interaction.callback_completed')
             OR EXISTS (
                SELECT FROM v2_routing.interactions i
                WHERE (i.tenant_id,i.id)=(NEW.tenant_id,NEW.interaction_id) AND i.work_kind='callback'
           ) THEN
            RAISE EXCEPTION 'callback delivery event is outside offer and reservation authority' USING ERRCODE='42501';
        END IF;
    ELSIF EXISTS (
        SELECT FROM v2_routing.interactions i
        WHERE (i.tenant_id,i.id)=(NEW.tenant_id,NEW.interaction_id) AND i.work_kind='callback'
    ) THEN
        RAISE EXCEPTION 'callback completion is outside offer and reservation authority' USING ERRCODE='42501';
    END IF;
    RETURN NEW;
END;
$$;

REVOKE ALL ON FUNCTION v2_routing.guard_callback_offer_reservation_work(),
    v2_voice.guard_callback_reservation_lineage(),v2_routing.check_callback_reservation_pair(),
    v2_routing.guard_callback_offer_reservation_output() FROM PUBLIC;

CREATE TRIGGER guard_callback_offer_reservation_work
    BEFORE INSERT OR UPDATE OR DELETE ON v2_routing.interactions
    FOR EACH ROW EXECUTE FUNCTION v2_routing.guard_callback_offer_reservation_work();
CREATE TRIGGER guard_callback_reservation_lineage
    BEFORE INSERT OR UPDATE OR DELETE ON v2_voice.callback_reservations
    FOR EACH ROW EXECUTE FUNCTION v2_voice.guard_callback_reservation_lineage();
CREATE CONSTRAINT TRIGGER check_callback_reserved_work
    AFTER INSERT OR UPDATE ON v2_routing.interactions
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.work_kind='callback')
    EXECUTE FUNCTION v2_routing.check_callback_reservation_pair();
CREATE CONSTRAINT TRIGGER check_callback_live_reservation
    AFTER INSERT OR UPDATE ON v2_voice.callback_reservations
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
    EXECUTE FUNCTION v2_routing.check_callback_reservation_pair();
CREATE TRIGGER guard_callback_offer_reservation_event
    BEFORE INSERT ON v2_routing.outbox
    FOR EACH ROW EXECUTE FUNCTION v2_routing.guard_callback_offer_reservation_output();
CREATE TRIGGER guard_callback_offer_reservation_completion
    BEFORE INSERT ON v2_routing.completion_receipts
    FOR EACH ROW EXECUTE FUNCTION v2_routing.guard_callback_offer_reservation_output();
