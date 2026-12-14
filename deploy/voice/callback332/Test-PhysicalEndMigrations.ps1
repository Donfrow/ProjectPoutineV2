[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$kubectl = (Get-Command kubectl.exe).Source
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$config = Join-Path $runtime 'kubeconfig.yaml'
$scope = @('--kubeconfig', $config, '--context', 'k3d-projectpoutine-v2-dev')
$id = [Guid]::NewGuid().ToString('N')
$namespace = 'voice-end-schema-' + $id.Substring(0, 12)
$database = 'ppv2_offer_qa_end_release'
$container = 'postgres'
$image = 'docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'

function Invoke-EndMigrationKube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "Disposable V2 migration fixture command failed ($($args[0]))." }
}

function Invoke-EndMigrationSQL([string] $Sql) {
    $Sql | & $kubectl @scope -n $namespace exec -i $container '--' psql -XqAt -v ON_ERROR_STOP=1 -U v2_bootstrap -d $database
    if ($LASTEXITCODE -ne 0) { throw 'Disposable V2 PostgreSQL statement failed.' }
}

$platformModules = @('identity/schema','routing/schema','workflowauthor/schema','chat/schema','operations/schema',
    'operations/history_grants','quality/schema','sms/schema','voice/schema')
$voiceModules = @('callback_station_service','callback_browser_station_link_pilot','callback_recipient_eligibility_pilot',
    'callback_custody_transfer_pilot','callback_physical_park_proof_pilot','callback_physical_bridge_grant_pilot',
    'callback_physical_pickup_pilot','callback_physical_connected_lease_pilot','callback_physical_connected_broker_pilot',
    'callback_physical_end_pilot','callback_physical_terminal_wrap_pilot','callback_physical_connected_end_pilot',
    'callback_physical_end_dispatch_pilot','callback_physical_completion_pilot')
$catalogFingerprint = @'
WITH entries AS (
    SELECT jsonb_build_array('schema',nspname,pg_get_userbyid(nspowner),nspacl)::text AS item FROM pg_namespace WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('relation',nspname,relname,relkind,pg_get_userbyid(relowner),relacl,relrowsecurity,relforcerowsecurity)::text
        FROM pg_class c JOIN pg_namespace n ON c.relnamespace=n.oid WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('column',nspname,relname,attname,format_type(atttypid,atttypmod),attnotnull,attacl)::text
        FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid JOIN pg_namespace n ON n.oid=c.relnamespace
        WHERE nspname LIKE 'v2\_%' AND attnum>0 AND NOT attisdropped
    UNION ALL SELECT jsonb_build_array('procedure',nspname,proname,pg_get_function_identity_arguments(p.oid),pg_get_userbyid(proowner),proacl,prosecdef,proconfig,prosrc)::text
        FROM pg_proc p JOIN pg_namespace n ON p.pronamespace=n.oid WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('policy',schemaname,tablename,policyname,roles,cmd,qual,with_check)::text FROM pg_policies WHERE schemaname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('constraint',nspname,conname,pg_get_constraintdef(c.oid))::text
        FROM pg_constraint c JOIN pg_namespace n ON c.connamespace=n.oid WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('index',schemaname,tablename,indexname,indexdef)::text FROM pg_indexes WHERE schemaname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('role',rolname,rolcanlogin,rolinherit,rolsuper,rolcreatedb,rolcreaterole,rolreplication,rolbypassrls)::text
        FROM pg_roles WHERE rolname LIKE 'v2\_%'
)
SELECT encode(sha256(convert_to(string_agg(item,E'\n' ORDER BY item),'UTF8')),'hex') FROM entries;
'@
$businessFingerprint = @'
SELECT encode(sha256(convert_to(jsonb_build_array(
    (SELECT to_jsonb(t) FROM v2_identity.tenants t WHERE t.slug='end-migration-rehearsal'),
    (SELECT to_jsonb(q) FROM v2_routing.queues q WHERE q.name='End migration rehearsal'),
    (SELECT to_jsonb(c) FROM v2_chat.threads c WHERE c.id='10000000-0000-4000-8000-000000000003')
)::text,'UTF8')),'hex');
'@

$created = $false
try {
    Invoke-EndMigrationKube create namespace $namespace | Out-Null
    $created = $true
    $uid = Invoke-EndMigrationKube get namespace $namespace -o 'jsonpath={.metadata.uid}'
    if ($uid -cnotmatch '^[a-f0-9-]{36}$') { throw 'The disposable migration namespace did not have its expected identity.' }
    $postgresScript = @'
set -eu
umask 077
mkdir -m 0700 /migration-db/data
initdb -D /migration-db/data -U v2_bootstrap --auth-local=trust --auth-host=reject --no-locale >/dev/null
exec postgres -D /migration-db/data -c listen_addresses= -c shared_buffers=32MB -k /migration-db
'@
    $objects = @(
        @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name='deny';namespace=$namespace};
            spec=@{podSelector=@{};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}},
        @{apiVersion='v1';kind='Pod';metadata=@{name=$container;namespace=$namespace};spec=@{
            automountServiceAccountToken=$false;restartPolicy='Never';activeDeadlineSeconds=180;securityContext=@{fsGroup=999};
            volumes=@(@{name='database';emptyDir=@{sizeLimit='256Mi'}});containers=@(@{
                name=$container;image=$image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$postgresScript.Replace("`r`n","`n"));
                env=@(@{name='PGHOST';value='/migration-db'},@{name='HOME';value='/migration-db'},
                    @{name='PGOPTIONS';value='-c client_min_messages=warning'});
                securityContext=@{runAsUser=999;runAsGroup=999;runAsNonRoot=$true;allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}};
                resources=@{requests=@{memory='128Mi';cpu='100m'};limits=@{memory='448Mi';cpu='2'}};
                readinessProbe=@{exec=@{command=@('pg_isready','-U','v2_bootstrap','-d','postgres')};periodSeconds=1};
                volumeMounts=@(@{name='database';mountPath='/migration-db'})})}}
    )
    @{apiVersion='v1';kind='List';items=$objects} | ConvertTo-Json -Depth 20 -Compress | & $kubectl @scope -n $namespace apply -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not start disposable V2 PostgreSQL.' }
    try { Invoke-EndMigrationKube -n $namespace wait --for=condition=Ready pod/postgres --timeout=35s | Out-Null }
    catch {
        Invoke-EndMigrationKube -n $namespace logs pod/postgres --tail=25
        throw
    }
    Invoke-EndMigrationKube -n $namespace exec $container '--' createdb -U v2_bootstrap $database | Out-Null

    $base = @'
BEGIN;
CREATE ROLE v2_schema_owner NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;
DO $$
DECLARE login text;
BEGIN
    IF current_database()<>'ppv2_offer_qa_end_release' OR SESSION_USER<>'v2_bootstrap' THEN RAISE EXCEPTION 'invalid rehearsal target'; END IF;
    FOREACH login IN ARRAY ARRAY['v2_operator','v2_identity','v2_routing','v2_workflow','v2_chat','v2_ops_scope','v2_ops_supervisor','v2_ops_reporting','v2_quality','v2_sms'] LOOP
        EXECUTE format('CREATE ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',login);
    END LOOP;
END;
$$;
GRANT CREATE ON DATABASE ppv2_offer_qa_end_release TO v2_schema_owner;
SET LOCAL ROLE v2_schema_owner;
'@
    $seed = @'
RESET ROLE;
INSERT INTO v2_identity.tenants (id,slug,name,provision_digest)
VALUES ('10000000-0000-4000-8000-000000000001','end-migration-rehearsal','Synthetic End Migration',sha256('rehearsal'::bytea));
INSERT INTO v2_routing.queues (tenant_id,id,name)
VALUES ('10000000-0000-4000-8000-000000000001','10000000-0000-4000-8000-000000000002','End migration rehearsal');
INSERT INTO v2_chat.invites (tenant_id,digest,queue_id,expires_at)
VALUES ('10000000-0000-4000-8000-000000000001',sha256('invite'::bytea),'10000000-0000-4000-8000-000000000002',clock_timestamp()+interval '1 hour');
INSERT INTO v2_chat.threads (tenant_id,id,queue_id,invite_digest,proof_digest,expires_at)
VALUES ('10000000-0000-4000-8000-000000000001','10000000-0000-4000-8000-000000000003','10000000-0000-4000-8000-000000000002',sha256('invite'::bytea),sha256('parked'::bytea),clock_timestamp()+interval '1 hour');
COMMIT;
'@
    $baseSQL = $platformModules | ForEach-Object { Get-Content -LiteralPath (Join-Path $root "internal/$_.sql") -Raw -Encoding UTF8 }
    Invoke-EndMigrationSQL ((@($base) + $baseSQL + @($seed)) -join "`n") | Out-Null
    $before = Invoke-EndMigrationSQL $catalogFingerprint
    $existing = Invoke-EndMigrationSQL $businessFingerprint
    $contention = @'
set -eu
db=ppv2_offer_qa_end_release
psql -XqAt -v ON_ERROR_STOP=1 -U v2_bootstrap -d "$db" -c 'SELECT pg_advisory_lock(332031); SELECT pg_sleep(4)' >/dev/null &
holder=$!
checks=0
while [ "$(psql -XqAt -U v2_bootstrap -d "$db" -c "SELECT EXISTS(SELECT FROM pg_locks WHERE locktype='advisory' AND classid=0 AND objid=332031 AND granted)")" != t ]; do
    checks=$((checks + 1))
    test "$checks" -lt 15
    sleep .1
done
test "$(psql -XqAt -U v2_bootstrap -d "$db" -c 'SELECT pg_try_advisory_xact_lock(332031)')" = f
wait "$holder"
'@
    $encodedContention = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($contention.Replace("`r`n","`n")))
    Invoke-EndMigrationKube -n $namespace exec $container '--' sh -ec "printf %s $encodedContention | base64 -d | sh -se" | Out-Null
    Write-Output 'A concurrent database session could not take the migration lock.'

    $preflight = @'
BEGIN;
SET LOCAL lock_timeout='2s';
DO $$
BEGIN
    IF current_database()<>'ppv2_offer_qa_end_release' OR SESSION_USER<>'v2_bootstrap' OR CURRENT_USER<>'v2_bootstrap' THEN
        RAISE EXCEPTION 'invalid physical End migration scope';
    END IF;
    IF NOT pg_try_advisory_xact_lock(332031) THEN RAISE EXCEPTION 'physical End migration is already running'; END IF;
END;
$$;
CREATE SCHEMA IF NOT EXISTS v2_end_migration_rehearsal AUTHORIZATION v2_schema_owner;
CREATE TABLE IF NOT EXISTS v2_end_migration_rehearsal.modules (ordinal integer PRIMARY KEY, name text UNIQUE NOT NULL, sha256 text NOT NULL);
REVOKE ALL ON SCHEMA v2_end_migration_rehearsal FROM PUBLIC;
'@
    $statements = @($preflight)
    for ($index=0; $index -lt $voiceModules.Count; $index++) {
        $module = $voiceModules[$index]
        $path = Join-Path $root "internal/voice/$module.sql"
        $hash = (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant()
        $ordinal = $index+1
        $statements += Get-Content -LiteralPath $path -Raw -Encoding UTF8
        $statements += "INSERT INTO v2_end_migration_rehearsal.modules VALUES ($ordinal,'$module','$hash') ON CONFLICT DO NOTHING;"
        $statements += "SELECT 1/(count(*)::integer) FROM v2_end_migration_rehearsal.modules WHERE (ordinal,name,sha256)=($ordinal,'$module','$hash');"
        Write-Output "$ordinal $module $hash"
    }
    $transaction = $statements -join "`n"
    $errorSetting = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $failed = "$transaction`nDO 'BEGIN RAISE EXCEPTION ''injected End migration rollback''; END';`nCOMMIT;" | & $kubectl @scope -n $namespace exec -i $container '--' psql -XqAt -v ON_ERROR_STOP=1 -U v2_bootstrap -d $database 2>&1
        $exitCode = $LASTEXITCODE
    } finally { $ErrorActionPreference = $errorSetting }
    if ($exitCode -eq 0 -or ($failed -join "`n") -notmatch 'ERROR:\s+injected End migration rollback' -or
        (Invoke-EndMigrationSQL $catalogFingerprint) -cne $before -or (Invoke-EndMigrationSQL $businessFingerprint) -cne $existing) {
        throw 'Injected late failure changed the original catalog or synthetic rows.'
    }
    Write-Output 'Injected late failure rolled back the full ordered migration.'

    Invoke-EndMigrationSQL "$transaction`nCOMMIT;" | Out-Null
    $first = Invoke-EndMigrationSQL $catalogFingerprint
    Invoke-EndMigrationSQL "$transaction`nCOMMIT;" | Out-Null
    if ($first -ceq $before -or (Invoke-EndMigrationSQL $catalogFingerprint) -cne $first -or (Invoke-EndMigrationSQL $businessFingerprint) -cne $existing) {
        throw 'Migration replay changed the installed-style catalog or the original synthetic rows.'
    }
    $privileges = Invoke-EndMigrationSQL @'
SELECT count(*)=14 FROM v2_end_migration_rehearsal.modules;
SELECT pg_get_userbyid(relowner)='v2_schema_owner' FROM pg_class WHERE oid='v2_voice.callback_physical_end_pilot_intents'::regclass;
SELECT has_function_privilege('v2_callback_physical_end_worker_qa','v2_voice.pilot_next_callback_physical_end(bytea,uuid,uuid,uuid)','EXECUTE')
   AND NOT has_function_privilege('v2_routing','v2_voice.pilot_next_callback_physical_end(bytea,uuid,uuid,uuid)','EXECUTE')
   AND NOT has_any_column_privilege('v2_callback_physical_end_worker_qa','v2_voice.callback_physical_end_pilot_intents','SELECT,INSERT,UPDATE')
   AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_workers);
'@
    if (($privileges -join '|') -cne 't|t|t') { throw 'Disposable migration ledger, ownership or worker privileges did not match.' }
    Write-Output 'Both applications preserved the synthetic tenant, queue and parked Chat. The 14-module ledger and exact End worker grants matched.'
} finally {
    if ($created) {
        $liveUID = Invoke-EndMigrationKube get namespace $namespace -o 'jsonpath={.metadata.uid}'
        if ($uid -and $liveUID -ceq $uid -and $namespace -cmatch '^voice-end-schema-[a-f0-9]{12}$') {
            Invoke-EndMigrationKube delete namespace $namespace --wait=true --timeout=60s | Out-Null
        } else { throw 'The disposable migration namespace identity could not be verified for cleanup.' }
    }
}
