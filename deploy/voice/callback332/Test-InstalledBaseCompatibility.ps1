[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig', (Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'), '--context', $context,
    '-n', $namespace, '--request-timeout=25s')
$database = 'ppv2_base_compat_qa_' + [Guid]::NewGuid().ToString('N').Substring(0, 12)
$oid = ''
$migrationPath = Join-Path $root 'internal/voice/callback_base_compatibility.sql'
$migration = Get-Content -LiteralPath $migrationPath -Raw -Encoding UTF8
$migrationHash = (Get-FileHash -LiteralPath $migrationPath -Algorithm SHA256).Hash.ToLowerInvariant()
if (!$migration -or $migration -match '(?im)^(?:\s*(?:BEGIN|COMMIT|ROLLBACK)\s*;|\s*\\)') {
    throw 'Expected transaction-local SQL without psql directives.'
}

function Invoke-CompatibilityKube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "V2 compatibility rehearsal kubectl command failed ($($args[0]))." }
}

function Invoke-CompatibilitySQL([string] $Name, [string] $Sql, [string] $ExpectedError = '') {
    if ($Name -cnotin @('postgres', 'poutine_v2', $database)) {
        throw 'Unexpected PostgreSQL database in compatibility rehearsal.'
    }
    $saved = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $result = @($Sql | & $kubectl @scope exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 `
            -v VERBOSITY=verbose -U v2_bootstrap -d $Name 2>&1)
        $exitCode = $LASTEXITCODE
    } finally { $ErrorActionPreference = $saved }
    $reply = ($result -join "`n").Trim()
    if ($ExpectedError) {
        if ($exitCode -eq 0 -or $reply -notmatch $ExpectedError) { throw "Unexpected compatibility rehearsal failure: $reply" }
        return
    }
    if ($exitCode -ne 0) { throw "Compatibility rehearsal SQL failed: $reply" }
    return $reply
}

function Assert-ScratchDatabase {
    if ($database -cnotmatch '^ppv2_base_compat_qa_[a-f0-9]{12}$' -or $oid -cnotmatch '^[1-9][0-9]*$' -or
        (Invoke-CompatibilityKube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUid -or
        (Invoke-CompatibilitySQL 'postgres' $databaseIdentity) -cne $oid) {
        throw 'The original scratch database or PostgreSQL pod identity changed.'
    }
}

$catalogFingerprint = @'
WITH entries AS (
    SELECT jsonb_build_array('schema',nspname,pg_get_userbyid(nspowner),
        CASE WHEN nspacl IS NOT NULL THEN ARRAY(SELECT x::text FROM unnest(nspacl) AS x ORDER BY x::text) END)::text AS item
        FROM pg_namespace WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('relation',nspname,relname,relkind,pg_get_userbyid(relowner),
        ARRAY(SELECT x::text FROM unnest(coalesce(relacl,acldefault((CASE WHEN relkind='S' THEN 's' ELSE 'r' END)::"char",relowner))) AS x ORDER BY x::text),
        relrowsecurity,relforcerowsecurity)::text
        FROM pg_class c JOIN pg_namespace n ON c.relnamespace=n.oid WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('column',nspname,relname,attname,format_type(atttypid,atttypmod),attnotnull,
        CASE WHEN attacl IS NOT NULL THEN ARRAY(SELECT x::text FROM unnest(attacl) AS x ORDER BY x::text) END,pg_get_expr(adbin,adrelid))::text
        FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid JOIN pg_namespace n ON n.oid=c.relnamespace
        LEFT JOIN pg_attrdef d ON (d.adrelid,d.adnum)=(a.attrelid,a.attnum)
        WHERE nspname LIKE 'v2\_%' AND attnum>0 AND NOT attisdropped
    UNION ALL SELECT jsonb_build_array('procedure',nspname,proname,pg_get_function_identity_arguments(p.oid),pg_get_userbyid(proowner),
        CASE WHEN proacl IS NOT NULL THEN ARRAY(SELECT x::text FROM unnest(proacl) AS x ORDER BY x::text) END,replace(pg_get_functiondef(p.oid),chr(13),''))::text
        FROM pg_proc p JOIN pg_namespace n ON p.pronamespace=n.oid WHERE nspname LIKE 'v2\_%' AND p.prokind IN ('f','p')
    UNION ALL SELECT jsonb_build_array('policy',schemaname,tablename,policyname,roles,cmd,qual,with_check)::text
        FROM pg_policies WHERE schemaname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('constraint',nspname,conname,pg_get_constraintdef(c.oid))::text
        FROM pg_constraint c JOIN pg_namespace n ON c.connamespace=n.oid WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('index',schemaname,tablename,indexname,indexdef)::text FROM pg_indexes WHERE schemaname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('trigger',nspname,relname,tgenabled,pg_get_triggerdef(t.oid))::text
        FROM pg_trigger t JOIN pg_class c ON t.tgrelid=c.oid JOIN pg_namespace n ON c.relnamespace=n.oid
        WHERE nspname LIKE 'v2\_%' AND NOT t.tgisinternal
)
SELECT encode(sha256(convert_to(string_agg(item,E'\n' ORDER BY item),'UTF8')),'hex') FROM entries;
'@

$seed = @'
INSERT INTO v2_identity.tenants (id,slug,name,provision_digest) VALUES
    ('10000000-0000-4000-8000-000000000001','compatibility-rehearsal','Synthetic compatibility rehearsal',sha256('rehearsal'::bytea));
INSERT INTO v2_identity.users (tenant_id,id,email,display_name,role,salt,password_hash) VALUES
    ('10000000-0000-4000-8000-000000000001','10000000-0000-4000-8000-000000000002','compatibility-agent@example.invalid',
        'Synthetic Agent','agent',sha256('salt'::bytea),sha256('unused'::bytea));
INSERT INTO v2_identity.sessions (tenant_id,user_id,token_hash,expires_at) VALUES
    ('10000000-0000-4000-8000-000000000001','10000000-0000-4000-8000-000000000002',sha256('fixture-session'::bytea),clock_timestamp()+interval '1 hour');
INSERT INTO v2_routing.queues (tenant_id,id,name) VALUES
    ('10000000-0000-4000-8000-000000000001','10000000-0000-4000-8000-000000000003','Synthetic compatibility queue');
INSERT INTO v2_routing.queue_members (tenant_id,queue_id,agent_id) VALUES
    ('10000000-0000-4000-8000-000000000001','10000000-0000-4000-8000-000000000003','10000000-0000-4000-8000-000000000002');
INSERT INTO v2_routing.interactions (tenant_id,id,queue_id,external_id,subject,state,revision,assigned_agent_id,offer_expires_at) VALUES
    ('10000000-0000-4000-8000-000000000001','10000000-0000-4000-8000-000000000004','10000000-0000-4000-8000-000000000003',
        'compatibility-open','Synthetic open offer','offered',2,'10000000-0000-4000-8000-000000000002',clock_timestamp()+interval '1 hour');
INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id) VALUES
    ('10000000-0000-4000-8000-000000000001','10000000-0000-4000-8000-000000000004',1,'interaction.enqueued',NULL),
    ('10000000-0000-4000-8000-000000000001','10000000-0000-4000-8000-000000000004',2,'interaction.offered','10000000-0000-4000-8000-000000000002');
INSERT INTO v2_chat.invites (tenant_id,digest,queue_id,expires_at)
    SELECT '10000000-0000-4000-8000-000000000001',sha256(convert_to('invite-'||n,'UTF8')),
        '10000000-0000-4000-8000-000000000003',clock_timestamp()+interval '1 hour' FROM generate_series(1,12) AS n;
INSERT INTO v2_chat.threads (tenant_id,queue_id,invite_digest,proof_digest,expires_at,next_attempt_at)
    SELECT tenant_id,queue_id,digest,sha256(digest),expires_at,'infinity'::timestamptz FROM v2_chat.invites;
'@

$businessFingerprint = @'
SELECT concat_ws('|',
    (SELECT count(*) FROM v2_identity.sessions WHERE expires_at>clock_timestamp()),
    (SELECT count(*) FROM v2_routing.interactions WHERE state='offered' AND offer_expires_at>clock_timestamp()),
    (SELECT count(*) FROM v2_chat.threads WHERE interaction_id IS NULL AND left_at IS NULL AND next_attempt_at='infinity'),
    (SELECT count(*) FROM v2_routing.outbox),
    encode(sha256(convert_to(jsonb_build_array(
        (SELECT jsonb_agg(to_jsonb(t) ORDER BY id) FROM v2_identity.tenants t),
        (SELECT jsonb_agg(to_jsonb(s) ORDER BY token_hash) FROM v2_identity.sessions s),
        (SELECT jsonb_agg(to_jsonb(q) ORDER BY id) FROM v2_routing.queues q),
        (SELECT jsonb_agg(to_jsonb(i) ORDER BY id) FROM v2_routing.interactions i),
        (SELECT jsonb_agg(to_jsonb(c) ORDER BY id) FROM v2_chat.threads c),
        (SELECT jsonb_agg(to_jsonb(o) ORDER BY id) FROM v2_routing.outbox o)
    )::text,'UTF8')),'hex'));
'@

$shape = @'
SELECT to_regprocedure('v2_identity.lock_agent_session(uuid,uuid,bytea)') IS NOT NULL
   AND has_function_privilege('v2_routing','v2_identity.lock_agent_session(uuid,uuid,bytea)','EXECUTE')
   AND NOT has_function_privilege('v2_chat','v2_identity.lock_agent_session(uuid,uuid,bytea)','EXECUTE')
   AND has_table_privilege('v2_routing','v2_voice.callback_reservations','SELECT')
   AND has_column_privilege('v2_routing','v2_voice.callback_station_claims','stop_reason','UPDATE')
   AND NOT has_table_privilege('v2_routing','v2_voice.callback_station_claims','INSERT')
   AND NOT has_table_privilege('v2_chat','v2_voice.callback_reservations','SELECT')
   AND (SELECT count(*)=2 AND bool_and(relrowsecurity AND relforcerowsecurity AND pg_get_userbyid(relowner)='v2_schema_owner')
        FROM pg_class WHERE oid IN ('v2_voice.callback_reservations'::regclass,'v2_voice.callback_station_claims'::regclass))
   AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations)
   AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims);
'@

if ((Invoke-CompatibilityKube config current-context) -cne $context -or
    (Invoke-CompatibilityKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Invoke-CompatibilityKube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Invoke-CompatibilityKube get pod postgres-0 -o 'jsonpath={.metadata.ownerReferences[0].kind}/{.metadata.ownerReferences[0].name}') -cne 'StatefulSet/postgres') {
    throw 'Expected the installed V2 namespace and PostgreSQL pod.'
}
$postgresUid = Invoke-CompatibilityKube get pod postgres-0 -o 'jsonpath={.metadata.uid}'
if ($postgresUid -cnotmatch '^[0-9a-f-]{36}$' -or $database -cnotmatch '^ppv2_base_compat_qa_[a-f0-9]{12}$') {
    throw 'Could not identify the exact installed PostgreSQL pod or disposable database name.'
}

$databaseIdentity = "SELECT oid FROM pg_database WHERE datname='$database' AND datdba='v2_bootstrap'::regrole;"
$installedBefore = Invoke-CompatibilitySQL 'poutine_v2' "BEGIN READ ONLY; SET LOCAL lock_timeout='500ms'; $catalogFingerprint COMMIT;"
if ($installedBefore -cnotmatch '^[0-9a-f]{64}$') { throw 'Could not fingerprint the installed catalog.' }
# A logical restore regroups the three AND predicates of this unchanged check.
$cloneFingerprint = $catalogFingerprint.Replace('pg_get_constraintdef(c.oid))::text', @'
CASE WHEN nspname='v2_quality' AND conname='evaluations_check'
    THEN translate(pg_get_constraintdef(c.oid),'()','') ELSE pg_get_constraintdef(c.oid) END)::text
'@)
$installedClone = Invoke-CompatibilitySQL 'poutine_v2' "BEGIN READ ONLY; SET LOCAL lock_timeout='500ms'; $cloneFingerprint COMMIT;"
try {
    if ((Invoke-CompatibilitySQL 'postgres' "SELECT count(*) FROM pg_database WHERE datname='$database';") -cne '0') {
        throw 'Unexpected database already occupies the disposable name.'
    }
    Invoke-CompatibilitySQL 'postgres' "CREATE DATABASE $database WITH TEMPLATE template0 OWNER v2_bootstrap ALLOW_CONNECTIONS false;" | Out-Null
    $oid = Invoke-CompatibilitySQL 'postgres' $databaseIdentity
    Assert-ScratchDatabase
    Invoke-CompatibilitySQL 'postgres' "REVOKE CONNECT ON DATABASE $database FROM PUBLIC; GRANT CREATE ON DATABASE $database TO v2_schema_owner; ALTER DATABASE $database ALLOW_CONNECTIONS true;" | Out-Null
    $schema = @(Invoke-CompatibilityKube exec postgres-0 '--' pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2)
    if (!$schema -or ($schema -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE |\\(?!restrict |unrestrict ))')) {
        throw 'Installed schema-only export contained an unexpected database, data or psql command.'
    }
    Assert-ScratchDatabase
    $schema | & $kubectl @scope exec -i postgres-0 '--' psql -Xq -w -1 -v ON_ERROR_STOP=1 -U v2_bootstrap -d $database | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Installed schema-only restore failed in the audited scratch database.' }
    if ((Invoke-CompatibilitySQL $database $cloneFingerprint) -cne $installedClone) {
        throw 'Restored objects differ from the installed catalog or ACL fingerprint.'
    }
    $scratchBefore = Invoke-CompatibilitySQL $database $catalogFingerprint

    $guard = @"
DO 'BEGIN
    IF current_database()<>''$database'' OR SESSION_USER<>''v2_bootstrap'' OR NOT EXISTS (
        SELECT FROM pg_database WHERE datname=current_database() AND oid=$oid AND datdba=''v2_bootstrap''::regrole) THEN
        RAISE EXCEPTION ''invalid compatibility database identity'';
    END IF;
END';
"@
    Assert-ScratchDatabase
    Invoke-CompatibilitySQL $database "BEGIN; $guard $seed COMMIT;" | Out-Null
    $existing = Invoke-CompatibilitySQL $database $businessFingerprint
    if ($existing -cnotmatch '^1\|1\|12\|2\|[0-9a-f]{64}$') { throw 'Scratch fixture is missing original work, session, parked Chat or outbox.' }
    $transaction = @"
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL idle_in_transaction_session_timeout='10s';
SET LOCAL synchronous_commit=on;
$guard
DO 'BEGIN IF NOT pg_try_advisory_xact_lock(332032) THEN RAISE EXCEPTION ''compatibility migration already running''; END IF; END';
SET LOCAL ROLE v2_schema_owner;
$migration
"@
    Assert-ScratchDatabase
    Invoke-CompatibilitySQL $database "$transaction`nDO 'BEGIN RAISE EXCEPTION ''injected compatibility rollback''; END';`nCOMMIT;" 'ERROR:\s+P0001: injected compatibility rollback'
    if ((Invoke-CompatibilitySQL $database $catalogFingerprint) -cne $scratchBefore -or
        (Invoke-CompatibilitySQL $database $businessFingerprint) -cne $existing) {
        throw 'Late rollback did not preserve the complete original catalog and synthetic data.'
    }

    $contention = @'
set -eu
db=__DATABASE__
sql() { psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d "$db" "$@"; }
sql -c 'BEGIN; LOCK TABLE v2_identity.users IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep(8); ROLLBACK;' >/dev/null &
holder=$!
trap 'kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :' EXIT
count=0
until test "$(sql -c "SELECT EXISTS(SELECT FROM pg_locks WHERE relation='v2_identity.users'::regclass AND mode='AccessExclusiveLock' AND granted)")" = t; do
    count=$((count+1))
    test "$count" -lt 30
    sleep .1
done
if result=$(printf %s __PAYLOAD__ | base64 -d | sql 2>&1); then
    echo 'Compatibility apply unexpectedly acquired a locked existing table.' >&2
    exit 1
fi
if ! printf '%s\n' "$result" | grep -q '55P03:.*lock timeout'; then
    printf '%s\n' "$result" >&2
    exit 1
fi
wait "$holder"
'@
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes("$transaction`nCOMMIT;"))
    $command = $contention.Replace('__DATABASE__', $database).Replace('__PAYLOAD__', $encoded).Replace("`r`n", "`n")
    Assert-ScratchDatabase
    $command | & $kubectl @scope exec -i postgres-0 '--' sh -se | Out-Null
    if ($LASTEXITCODE -ne 0 -or (Invoke-CompatibilitySQL $database $catalogFingerprint) -cne $scratchBefore -or
        (Invoke-CompatibilitySQL $database $businessFingerprint) -cne $existing) {
        throw 'Lock contention did not safely refuse migration and preserve the original catalog and data.'
    }

    Assert-ScratchDatabase
    Invoke-CompatibilitySQL $database "$transaction`nCOMMIT;" | Out-Null
    $after = Invoke-CompatibilitySQL $database $catalogFingerprint
    if ($after -ceq $scratchBefore -or $after -cnotmatch '^[0-9a-f]{64}$' -or
        (Invoke-CompatibilitySQL $database $shape) -cne 't') {
        throw 'Committed scratch compatibility schema or grants are incomplete.'
    }
    Assert-ScratchDatabase
    Invoke-CompatibilitySQL $database "$transaction`nCOMMIT;" 'ERROR:\s+P0001: base callback compatibility requires the original pre-migration schema'
    if ((Invoke-CompatibilitySQL $database $catalogFingerprint) -cne $after -or
        (Invoke-CompatibilitySQL $database $businessFingerprint) -cne $existing) {
        throw 'Refusing a repeated apply changed the verified catalog or original synthetic rows.'
    }
    Write-Output "Compatibility rehearsal passed for SQL $migrationHash. Lock refusal, rollback and replay preserved one session, one open offer, 12 parked Chat threads and two outbox records."
} finally {
    if ($oid) {
        Assert-ScratchDatabase
        Invoke-CompatibilitySQL 'postgres' "DROP DATABASE $database;" | Out-Null
        if ((Invoke-CompatibilitySQL 'postgres' $databaseIdentity) -ne '') { throw 'Audited scratch database still exists after cleanup.' }
    }
    if ((Invoke-CompatibilitySQL 'poutine_v2' "BEGIN READ ONLY; SET LOCAL lock_timeout='500ms'; $catalogFingerprint COMMIT;") -cne $installedBefore) {
        throw 'The installed catalog changed during the disposable verification.'
    }
}
