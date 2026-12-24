-- Candidate successor. Commissioning the installed database requires a separate reviewed migration.
DO $target$
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR CURRENT_USER<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR inet_server_addr() IS NOT NULL OR (SELECT system_identifier FROM pg_control_system())=7714077369538420775 THEN
        RAISE EXCEPTION 'No-answer installed cohort rehearsal requires a disposable local bootstrap socket';
    END IF;
END;
$target$;

CREATE TABLE v2_voice.callback_333_no_answer_installed_cohort (
    cohort_id uuid PRIMARY KEY CHECK (cohort_id<>'00000000-0000-0000-0000-000000000000'),
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    binding uuid NOT NULL,
    queue_id uuid NOT NULL,
    station_generation uuid NOT NULL,
    voice_pod uuid NOT NULL,
    switch_core uuid NOT NULL,
    adapter_boot uuid NOT NULL,
    station_leaf bytea NOT NULL CHECK (octet_length(station_leaf)=32 AND station_leaf<>decode(repeat('00',32),'hex')),
    recipient_leaf bytea NOT NULL CHECK (octet_length(recipient_leaf)=32 AND recipient_leaf<>decode(repeat('00',32),'hex')),
    apply_leaf bytea NOT NULL CHECK (octet_length(apply_leaf)=32 AND apply_leaf<>decode(repeat('00',32),'hex')),
    not_before timestamptz NOT NULL,
    not_after timestamptz NOT NULL,
    UNIQUE (tenant_id,attempt_id),
    UNIQUE (tenant_id,runtime_id),
    CHECK (station_leaf<>recipient_leaf AND station_leaf<>apply_leaf AND recipient_leaf<>apply_leaf),
    CHECK (isfinite(not_before) AND isfinite(not_after) AND not_before<not_after AND not_after<=not_before+interval '2 minutes'),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,runtime_id) REFERENCES v2_voice.callback_station_runtimes(tenant_id,runtime_id)
);
ALTER TABLE v2_voice.callback_333_no_answer_installed_cohort ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_333_no_answer_installed_cohort FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_333_no_answer_installed_cohort FROM PUBLIC;

CREATE TABLE v2_voice.callback_333_no_answer_cohort_acquisition (
    cohort_id uuid PRIMARY KEY REFERENCES v2_voice.callback_333_no_answer_installed_cohort(cohort_id),
    acquisition_token uuid NOT NULL UNIQUE REFERENCES v2_voice.callback_local_no_answer_actor_ownership(acquisition_token)
);
ALTER TABLE v2_voice.callback_333_no_answer_cohort_acquisition ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_333_no_answer_cohort_acquisition FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_333_no_answer_cohort_acquisition FROM PUBLIC;

CREATE FUNCTION v2_voice.keep_callback_333_no_answer_installed_cohort() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog,pg_temp AS $immutable$
BEGIN
    IF TG_OP='INSERT' THEN
        IF current_setting('transaction_isolation')<>'read committed' THEN
            RAISE EXCEPTION 'Cohort staging requires read committed isolation';
        END IF;
        PERFORM pg_advisory_xact_lock(963634);
        IF EXISTS (SELECT FROM v2_voice.callback_333_no_answer_installed_cohort c
            WHERE ARRAY[c.station_leaf,c.recipient_leaf,c.apply_leaf] && ARRAY[NEW.station_leaf,NEW.recipient_leaf,NEW.apply_leaf]) THEN
            RAISE EXCEPTION 'A no-answer leaf already belongs to a cohort';
        END IF;
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'The no-answer cohort is immutable';
END;
$immutable$;
REVOKE ALL ON FUNCTION v2_voice.keep_callback_333_no_answer_installed_cohort() FROM PUBLIC;
CREATE TRIGGER keep_callback_333_no_answer_installed_cohort BEFORE INSERT OR UPDATE OR DELETE
    ON v2_voice.callback_333_no_answer_installed_cohort FOR EACH ROW EXECUTE FUNCTION v2_voice.keep_callback_333_no_answer_installed_cohort();
CREATE TRIGGER keep_callback_333_no_answer_cohort_truncate BEFORE TRUNCATE
    ON v2_voice.callback_333_no_answer_installed_cohort FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.keep_callback_333_no_answer_installed_cohort();
CREATE TRIGGER keep_callback_333_no_answer_cohort_acquisition BEFORE UPDATE OR DELETE
    ON v2_voice.callback_333_no_answer_cohort_acquisition FOR EACH ROW EXECUTE FUNCTION v2_voice.keep_callback_333_no_answer_installed_cohort();
CREATE TRIGGER keep_callback_333_no_answer_acquisition_truncate BEFORE TRUNCATE
    ON v2_voice.callback_333_no_answer_cohort_acquisition FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.keep_callback_333_no_answer_installed_cohort();

CREATE FUNCTION v2_voice.acquire_installed_callback_no_answer_actors(p_cohort uuid,p_tenant uuid,p_attempt uuid,p_runtime uuid,
    p_nonce uuid,p_acquisition uuid,p_forward timestamptz,p_ready timestamptz,p_deadline timestamptz,p_capture timestamptz,p_apply timestamptz,
    p_station_leaf bytea,p_recipient_leaf bytea,p_apply_leaf bytea,p_station_scram text,p_recipient_scram text,p_apply_scram text)
RETURNS boolean LANGUAGE plpgsql SECURITY INVOKER SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' AS $acquire$
DECLARE
    instant timestamptz;
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR CURRENT_USER<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR inet_server_addr() IS NOT NULL OR (SELECT system_identifier FROM pg_control_system())=7714077369538420775
        OR current_setting('transaction_isolation')<>'read committed' OR p_tenant IS NULL THEN RETURN false; END IF;
    PERFORM pg_advisory_xact_lock(963634);
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    instant:=clock_timestamp();
    IF NOT EXISTS (
        SELECT FROM v2_voice.callback_333_no_answer_installed_cohort c
        JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.binding,r.queue_id)=(c.tenant_id,c.attempt_id,c.binding,c.queue_id)
        JOIN v2_voice.callback_enrollment_qa_promotions m ON (m.tenant_id,m.station_generation,m.attempt_id,m.runtime_id,m.deadline)
          =(c.tenant_id,c.station_generation,c.attempt_id,c.runtime_id,r.deadline)
        JOIN v2_voice.callback_enrollment_qa_authority a ON (a.tenant_id,a.station_generation,a.binding,a.queue_id,a.voice_pod,a.switch_core,a.adapter_boot)
          =(c.tenant_id,c.station_generation,c.binding,c.queue_id,c.voice_pod,c.switch_core,c.adapter_boot)
        WHERE (c.cohort_id,c.tenant_id,c.attempt_id,c.runtime_id,c.station_leaf,c.recipient_leaf,c.apply_leaf)
          =(p_cohort,p_tenant,p_attempt,p_runtime,p_station_leaf,p_recipient_leaf,p_apply_leaf)
          AND c.not_before<=instant AND instant<p_forward AND p_apply<=c.not_after
    ) THEN RETURN false; END IF;
    IF NOT v2_voice.acquire_callback_no_answer_actors(p_tenant,p_attempt,p_runtime,p_nonce,p_acquisition,
        p_forward,p_ready,p_deadline,p_capture,p_apply,p_station_leaf,p_recipient_leaf,p_apply_leaf,p_station_scram,p_recipient_scram,p_apply_scram)
        THEN RETURN false; END IF;
    INSERT INTO v2_voice.callback_333_no_answer_cohort_acquisition VALUES(p_cohort,p_acquisition);
    RETURN true;
END;
$acquire$;

CREATE FUNCTION v2_voice.read_installed_callback_no_answer_actor_ownership(p_cohort uuid,p_tenant uuid,p_attempt uuid,p_runtime uuid)
RETURNS TABLE(tenant uuid,attempt uuid,runtime uuid,nonce uuid,acquisition_token uuid,closed_at timestamptz)
LANGUAGE sql STABLE SECURITY INVOKER SET search_path TO pg_catalog,pg_temp AS $read$
    SELECT o.* FROM v2_voice.callback_333_no_answer_installed_cohort c
    JOIN v2_voice.callback_333_no_answer_cohort_acquisition k USING (cohort_id)
    CROSS JOIN LATERAL v2_voice.read_callback_no_answer_actor_ownership(c.tenant_id,c.attempt_id,c.runtime_id) o
    WHERE (c.cohort_id,c.tenant_id,c.attempt_id,c.runtime_id)=(p_cohort,p_tenant,p_attempt,p_runtime)
      AND k.acquisition_token=o.acquisition_token
      AND SESSION_USER='v2_bootstrap' AND CURRENT_USER='v2_bootstrap' AND current_database()='poutine_v2'
      AND inet_server_addr() IS NULL AND (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
$read$;

CREATE FUNCTION v2_voice.close_installed_callback_no_answer_actors(p_cohort uuid,p_tenant uuid,p_attempt uuid,p_runtime uuid,p_nonce uuid,p_acquisition uuid)
RETURNS boolean LANGUAGE plpgsql SECURITY INVOKER SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' AS $close$
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR CURRENT_USER<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR inet_server_addr() IS NOT NULL OR (SELECT system_identifier FROM pg_control_system())=7714077369538420775 THEN RETURN false; END IF;
    IF NOT EXISTS (SELECT FROM v2_voice.callback_333_no_answer_installed_cohort c
        JOIN v2_voice.callback_333_no_answer_cohort_acquisition k USING (cohort_id)
        WHERE (c.cohort_id,c.tenant_id,c.attempt_id,c.runtime_id,k.acquisition_token)=(p_cohort,p_tenant,p_attempt,p_runtime,p_acquisition))
        THEN RETURN false; END IF;
    RETURN v2_voice.close_callback_no_answer_actors(p_tenant,p_attempt,p_runtime,p_nonce,p_acquisition);
END;
$close$;

REVOKE ALL ON FUNCTION v2_voice.acquire_installed_callback_no_answer_actors(uuid,uuid,uuid,uuid,uuid,uuid,
    timestamptz,timestamptz,timestamptz,timestamptz,timestamptz,bytea,bytea,bytea,text,text,text),
    v2_voice.read_installed_callback_no_answer_actor_ownership(uuid,uuid,uuid,uuid),
    v2_voice.close_installed_callback_no_answer_actors(uuid,uuid,uuid,uuid,uuid,uuid) FROM PUBLIC;
