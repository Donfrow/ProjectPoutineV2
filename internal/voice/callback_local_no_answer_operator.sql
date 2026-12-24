-- Additive, bootstrap-only control of an isolated no-answer actor acquisition.
DO $target$
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR CURRENT_USER<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR (SELECT system_identifier FROM pg_control_system())=7714077369538420775 THEN
        RAISE EXCEPTION 'No-answer actor ownership requires an isolated bootstrap database';
    END IF;
END;
$target$;
CREATE TABLE v2_voice.callback_local_no_answer_actor_ownership (
    tenant_id uuid NOT NULL,
    attempt_id uuid NOT NULL,
    runtime_id uuid NOT NULL,
    nonce uuid NOT NULL,
    acquisition_token uuid NOT NULL UNIQUE,
    role_oids oid[] NOT NULL CHECK (cardinality(role_oids)=3),
    leaves bytea[] NOT NULL CHECK (cardinality(leaves)=3),
    verifier_hashes bytea[] NOT NULL CHECK (cardinality(verifier_hashes)=3),
    acquired_at timestamptz NOT NULL,
    capture_until timestamptz NOT NULL,
    apply_until timestamptz NOT NULL,
    closed_at timestamptz,
    PRIMARY KEY (tenant_id,attempt_id),
    CHECK (acquired_at<capture_until AND capture_until<apply_until AND (closed_at IS NULL OR acquired_at<=closed_at)),
    FOREIGN KEY (tenant_id,attempt_id) REFERENCES v2_voice.callback_reservations(tenant_id,attempt_id),
    FOREIGN KEY (tenant_id,runtime_id) REFERENCES v2_voice.callback_station_runtimes(tenant_id,runtime_id)
);
CREATE UNIQUE INDEX callback_no_answer_one_open_actor_owner ON v2_voice.callback_local_no_answer_actor_ownership ((true)) WHERE closed_at IS NULL;
ALTER TABLE v2_voice.callback_local_no_answer_actor_ownership ENABLE ROW LEVEL SECURITY;
ALTER TABLE v2_voice.callback_local_no_answer_actor_ownership FORCE ROW LEVEL SECURITY;
REVOKE ALL ON v2_voice.callback_local_no_answer_actor_ownership FROM PUBLIC;

CREATE FUNCTION v2_voice.keep_callback_no_answer_actor_owner() RETURNS trigger
LANGUAGE plpgsql SET search_path TO pg_catalog AS $keep$
BEGIN
    IF TG_OP='UPDATE' AND OLD.closed_at IS NULL AND NEW.closed_at IS NOT NULL
        AND (to_jsonb(OLD)-'closed_at')=(to_jsonb(NEW)-'closed_at') THEN RETURN NEW; END IF;
    RAISE EXCEPTION 'The callback no-answer acquisition is immutable';
END;
$keep$;
REVOKE ALL ON FUNCTION v2_voice.keep_callback_no_answer_actor_owner() FROM PUBLIC;
CREATE TRIGGER keep_callback_no_answer_actor_owner BEFORE UPDATE OR DELETE
    ON v2_voice.callback_local_no_answer_actor_ownership FOR EACH ROW EXECUTE FUNCTION v2_voice.keep_callback_no_answer_actor_owner();
CREATE TRIGGER keep_callback_no_answer_actor_owner_truncate BEFORE TRUNCATE
    ON v2_voice.callback_local_no_answer_actor_ownership FOR EACH STATEMENT EXECUTE FUNCTION v2_voice.keep_callback_no_answer_actor_owner();

CREATE FUNCTION v2_voice.acquire_callback_no_answer_actors(p_tenant uuid,p_attempt uuid,p_runtime uuid,p_nonce uuid,p_acquisition uuid,
    p_forward timestamptz,p_ready timestamptz,p_deadline timestamptz,p_capture timestamptz,p_apply timestamptz,
    p_station_leaf bytea,p_recipient_leaf bytea,p_apply_leaf bytea,p_station_scram text,p_recipient_scram text,p_apply_scram text)
RETURNS boolean LANGUAGE plpgsql SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' AS $acquire$
DECLARE
    names constant text[]:=ARRAY['v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply'];
    leaves constant bytea[]:=ARRAY[p_station_leaf,p_recipient_leaf,p_apply_leaf];
    passwords constant text[]:=ARRAY[p_station_scram,p_recipient_scram,p_apply_scram];
    role_oids oid[];
    hashes bytea[];
    instant timestamptz;
    lane integer;
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR CURRENT_USER<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR (SELECT system_identifier FROM pg_control_system())=7714077369538420775
        OR current_setting('transaction_isolation')<>'read committed' OR '00000000-0000-0000-0000-000000000000'::uuid=ANY(ARRAY[p_tenant,p_attempt,p_runtime,p_nonce,p_acquisition])
        OR num_nonnulls(p_tenant,p_attempt,p_runtime,p_nonce,p_acquisition,p_forward,p_ready,p_deadline,p_capture,p_apply)<>10
        OR NOT (isfinite(p_forward) AND isfinite(p_ready) AND isfinite(p_deadline) AND isfinite(p_capture) AND isfinite(p_apply))
        OR NOT (p_forward<=p_ready AND p_ready<=p_deadline AND p_deadline<=p_capture AND p_capture<=p_deadline+interval '30 seconds'
            AND p_capture<p_apply AND p_apply<=p_deadline+interval '60 seconds')
        OR (SELECT count(DISTINCT f) FROM unnest(leaves) f WHERE octet_length(f)=32 AND f<>decode(repeat('00',32),'hex'))<>3
        OR (SELECT count(DISTINCT pwd) FROM unnest(passwords) pwd
            WHERE pwd ~ '^SCRAM-SHA-256\$4096:[A-Za-z0-9+/]{22}==\$[A-Za-z0-9+/]{43}=:[A-Za-z0-9+/]{43}=$')<>3 THEN RETURN false; END IF;
    PERFORM pg_advisory_xact_lock(963634);
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    instant:=clock_timestamp();
    IF instant>=p_forward OR p_deadline>instant+interval '45 seconds' OR EXISTS (
        SELECT FROM v2_voice.callback_local_no_answer_actor_ownership o
        WHERE o.closed_at IS NULL OR (o.tenant_id,o.attempt_id)=(p_tenant,p_attempt) OR o.acquisition_token=p_acquisition)
        THEN RETURN false; END IF;

    IF NOT EXISTS (
        SELECT FROM v2_voice.callback_reservations r
        JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.revision)
            =(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id,r.offer_revision+1)
        JOIN v2_voice.callback_enrollment_qa_promotions m ON (m.tenant_id,m.attempt_id,m.runtime_id,m.deadline)
            =(r.tenant_id,r.attempt_id,p_runtime,r.deadline)
        JOIN v2_voice.callback_enrollment_qa_authority a ON (a.tenant_id,a.station_generation,a.binding,a.queue_id)
            =(m.tenant_id,m.station_generation,r.binding,r.queue_id)
        JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.binding,v.queue_id,v.switch_core,v.adapter_boot,v.observation_id)
            =(m.tenant_id,m.runtime_id,r.binding,r.queue_id,a.switch_core,a.adapter_boot,a.observation_id)
        JOIN v2_voice.callback_local_station_native_arms h ON (h.tenant_id,h.station_generation,h.attempt_id,h.runtime_id,h.deadline)
            =(m.tenant_id,m.station_generation,m.attempt_id,m.runtime_id,m.deadline)
        JOIN v2_voice.callback_station_service_intents n ON (n.tenant_id,n.attempt_id,n.runtime_id)=(m.tenant_id,m.attempt_id,m.runtime_id)
        JOIN v2_voice.callback_station_service_grants k ON (k.tenant_id,k.attempt_id,k.runtime_id,k.role_oid,k.leaf_fingerprint,k.purpose)
            =(n.tenant_id,n.attempt_id,n.runtime_id,h.claim_role,a.claim_leaf,'claim')
        JOIN v2_voice.callback_browser_station_links l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot,l.leaf_fingerprint,l.browser_revision)
            =(m.tenant_id,m.attempt_id,m.runtime_id,a.adapter_boot,a.adapter_leaf,i.revision)
        JOIN v2_voice.callback_browser_link_epochs e ON (e.tenant_id,e.epoch)=(l.tenant_id,l.bound_epoch)
        JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(r.tenant_id,r.binding,r.queue_id)
        WHERE (r.tenant_id,r.attempt_id,r.deadline,l.ready_until)=(p_tenant,p_attempt,p_deadline,p_ready)
            AND r.state='reserved' AND i.state='callback_reserved' AND i.work_kind='callback'
            AND a.enabled AND instant>=a.not_before AND instant<a.not_after AND h.claim_leaf=a.claim_leaf
            AND h.claim_role='v2_callback_station_service_executor'::regrole AND h.witness_role='v2_callback_station_witness'::regrole
            AND h.witness_leaf=a.witness_leaf AND v.retired_at IS NULL AND v.drained_at IS NULL
            AND n.enabled AND n.claim_mode='browser' AND n.evidence_version=2 AND n.claimed_at IS NULL
            AND k.enabled AND instant>=k.not_before AND p_forward<=k.not_after AND k.not_after<=r.deadline
            AND l.enabled AND l.ready_at<=instant AND l.claim_proof_digest IS NOT NULL AND l.not_after=r.deadline
            AND e.control_role_oid='v2_callback_browser_link_control'::regrole
            AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
            AND NOT (leaves && ARRAY[a.launcher_leaf,a.adapter_leaf,a.claim_leaf,a.witness_leaf])
            AND EXISTS (SELECT FROM v2_identity.sessions s JOIN v2_identity.users u ON (u.tenant_id,u.id)=(s.tenant_id,s.user_id)
                WHERE (s.tenant_id,s.user_id,s.token_hash)=(r.tenant_id,r.agent_id,r.session_hash) AND s.expires_at>instant AND u.active AND u.role='agent')
            AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(r.tenant_id,r.attempt_id))
            AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
            AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants j WHERE (j.tenant_id,j.attempt_id)=(r.tenant_id,r.attempt_id))
            AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry z WHERE (z.tenant_id,z.attempt_id)=(r.tenant_id,r.attempt_id))
            AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry z WHERE (z.tenant_id,z.attempt_id)=(r.tenant_id,r.attempt_id))
    ) THEN RETURN false; END IF;
    SELECT array_agg(r.oid ORDER BY n.ord) INTO role_oids FROM unnest(names) WITH ORDINALITY n(name,ord) JOIN pg_authid r ON r.rolname=n.name
        WHERE NOT (r.rolcanlogin OR r.rolsuper OR r.rolinherit OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls)
            AND r.rolpassword IS NULL AND NOT EXISTS (SELECT FROM pg_auth_members z WHERE r.oid IN (z.roleid,z.member))
            AND NOT EXISTS (SELECT FROM pg_stat_activity z WHERE z.usesysid=r.oid);
    instant:=clock_timestamp();
    IF cardinality(role_oids) IS DISTINCT FROM 3 OR instant>=p_forward THEN RETURN false; END IF;
    SELECT array_agg(sha256(convert_to(s.pwd,'UTF8')) ORDER BY s.ord) INTO hashes FROM unnest(passwords) WITH ORDINALITY s(pwd,ord);
    INSERT INTO v2_voice.callback_local_no_answer_actor_ownership (tenant_id,attempt_id,runtime_id,nonce,acquisition_token,role_oids,
        leaves,verifier_hashes,acquired_at,capture_until,apply_until)
    VALUES(p_tenant,p_attempt,p_runtime,p_nonce,p_acquisition,role_oids,leaves,hashes,instant,p_capture,p_apply);
    INSERT INTO v2_voice.callback_local_no_answer_receipt_registry(tenant_id,attempt_id,runtime_id,kind,role_oid,leaf_fingerprint,
        enabled,not_before,capture_until,not_after)
    VALUES(p_tenant,p_attempt,p_runtime,'station',role_oids[1],leaves[1],true,instant,p_capture,p_capture),
        (p_tenant,p_attempt,p_runtime,'recipient',role_oids[2],leaves[2],true,instant,p_capture,p_capture);
    INSERT INTO v2_voice.callback_local_no_answer_apply_registry(tenant_id,attempt_id,runtime_id,role_oid,leaf_fingerprint,
        enabled,not_before,not_after)
    VALUES(p_tenant,p_attempt,p_runtime,role_oids[3],leaves[3],true,instant,p_apply);
    FOR lane IN 1..3 LOOP
        EXECUTE format('ALTER ROLE %I LOGIN PASSWORD %L VALID UNTIL %L',names[lane],passwords[lane],CASE WHEN lane=3 THEN p_apply ELSE p_capture END);
    END LOOP;
    RETURN true;
END;
$acquire$;

CREATE FUNCTION v2_voice.read_callback_no_answer_actor_ownership(p_tenant uuid,p_attempt uuid,p_runtime uuid)
RETURNS TABLE(tenant uuid,attempt uuid,runtime uuid,nonce uuid,acquisition_token uuid,closed_at timestamptz)
LANGUAGE sql STABLE SET search_path TO pg_catalog,pg_temp AS $owner$
    SELECT o.tenant_id,o.attempt_id,o.runtime_id,o.nonce,o.acquisition_token,o.closed_at
    FROM v2_voice.callback_local_no_answer_actor_ownership o WHERE (o.tenant_id,o.attempt_id,o.runtime_id)=(p_tenant,p_attempt,p_runtime)
        AND SESSION_USER='v2_bootstrap' AND CURRENT_USER='v2_bootstrap' AND current_database()='poutine_v2'
        AND (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
$owner$;

CREATE FUNCTION v2_voice.close_callback_no_answer_actors(p_tenant uuid,p_attempt uuid,p_runtime uuid,p_nonce uuid,p_acquisition uuid)
RETURNS boolean LANGUAGE plpgsql SET search_path TO pg_catalog,pg_temp SET lock_timeout TO '250ms' AS $close$
DECLARE
    names constant text[]:=ARRAY['v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply'];
    owner v2_voice.callback_local_no_answer_actor_ownership%ROWTYPE;
    lane integer;
BEGIN
    IF SESSION_USER<>'v2_bootstrap' OR CURRENT_USER<>'v2_bootstrap' OR current_database()<>'poutine_v2'
        OR (SELECT system_identifier FROM pg_control_system())=7714077369538420775
        OR current_setting('transaction_isolation')<>'read committed' OR p_tenant IS NULL THEN RETURN false; END IF;
    PERFORM pg_advisory_xact_lock(963634);
    PERFORM pg_advisory_xact_lock(hashtextextended(p_tenant::text,963634));
    SELECT o.* INTO owner FROM v2_voice.callback_local_no_answer_actor_ownership o
        WHERE (o.tenant_id,o.attempt_id,o.runtime_id,o.nonce,o.acquisition_token)=(p_tenant,p_attempt,p_runtime,p_nonce,p_acquisition) FOR UPDATE;
    IF NOT FOUND THEN RETURN false; END IF;
    IF (SELECT count(*) FROM unnest(names) WITH ORDINALITY n(name,ord) JOIN pg_authid r ON r.rolname=n.name
            WHERE r.oid=owner.role_oids[n.ord] AND NOT (r.rolsuper OR r.rolinherit OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls)
              AND NOT EXISTS (SELECT FROM pg_auth_members z WHERE r.oid IN (z.roleid,z.member))
              AND ((owner.closed_at IS NULL AND r.rolcanlogin AND sha256(convert_to(r.rolpassword,'UTF8'))=owner.verifier_hashes[n.ord]
                    AND r.rolvaliduntil=(CASE WHEN n.ord=3 THEN owner.apply_until ELSE owner.capture_until END))
                   OR (owner.closed_at IS NOT NULL AND NOT r.rolcanlogin AND r.rolpassword IS NULL AND r.rolvaliduntil='infinity')))<>3
       OR (SELECT count(*) FROM v2_voice.callback_local_no_answer_receipt_registry r
           WHERE (r.tenant_id,r.attempt_id,r.runtime_id,r.enabled,r.not_before,r.capture_until,r.not_after)
                =(p_tenant,p_attempt,p_runtime,owner.closed_at IS NULL,owner.acquired_at,owner.capture_until,owner.capture_until)
             AND (r.kind,r.role_oid,r.leaf_fingerprint) IN (('station',owner.role_oids[1],owner.leaves[1]),('recipient',owner.role_oids[2],owner.leaves[2])))<>2
       OR NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry r
           WHERE (r.tenant_id,r.attempt_id,r.runtime_id,r.role_oid,r.leaf_fingerprint,r.enabled,r.not_before,r.not_after)
                =(p_tenant,p_attempt,p_runtime,owner.role_oids[3],owner.leaves[3],owner.closed_at IS NULL,owner.acquired_at,owner.apply_until))
       THEN RETURN false; END IF;
    IF owner.closed_at IS NOT NULL THEN RETURN true; END IF;
    UPDATE v2_voice.callback_local_no_answer_receipt_registry SET enabled=false
        WHERE (tenant_id,attempt_id,runtime_id)=(p_tenant,p_attempt,p_runtime);
    UPDATE v2_voice.callback_local_no_answer_apply_registry SET enabled=false
        WHERE (tenant_id,attempt_id,runtime_id)=(p_tenant,p_attempt,p_runtime);
    FOR lane IN 1..3 LOOP
        EXECUTE format('ALTER ROLE %I NOLOGIN PASSWORD NULL VALID UNTIL %L',names[lane],'infinity');
    END LOOP;
    UPDATE v2_voice.callback_local_no_answer_actor_ownership SET closed_at=clock_timestamp()
        WHERE (tenant_id,attempt_id)=(p_tenant,p_attempt);
    RETURN true;
END;
$close$;

REVOKE ALL ON FUNCTION v2_voice.acquire_callback_no_answer_actors(uuid,uuid,uuid,uuid,uuid,timestamptz,timestamptz,timestamptz,
    timestamptz,timestamptz,bytea,bytea,bytea,text,text,text),v2_voice.read_callback_no_answer_actor_ownership(uuid,uuid,uuid),
    v2_voice.close_callback_no_answer_actors(uuid,uuid,uuid,uuid,uuid) FROM PUBLIC;
