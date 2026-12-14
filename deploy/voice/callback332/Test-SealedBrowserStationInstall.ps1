[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $IntentSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $LinkSHA256
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
. (Join-Path $root 'deploy/local/CallbackSealedBrowserStationTransaction.ps1')
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'--request-timeout=35s')
$installed = 'projectpoutine-v2'
$suffix = [Guid]::NewGuid().ToString('N').Substring(0,12)
$namespace = "voice-browser-schema-$suffix"
$database = "ppv2_sealed_browser_qa_$suffix"
$image = 'docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$uid = ''

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped V2 sealed Browser Station rehearsal command failed.' }
}

function Invoke-BrowserSQL([string] $Statement, [string] $ExpectedError = '', [switch] $Maintenance) {
    $target = if ($Maintenance) { 'postgres' } else { $database }
    $saved = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $reply = @($Statement | & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec `
            'export PGPASSWORD=$(cat /station-db/pg-password); exec psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d $1' `
            sh $target 2>&1)
        $status = $LASTEXITCODE
    } finally { $ErrorActionPreference = $saved }
    $body = ($reply -join "`n").Trim()
    if ($ExpectedError) {
        if ($status -eq 0 -or $body -notmatch $ExpectedError) { throw "Expected scratch SQL refusal failed: $body" }
        return
    }
    if ($status -ne 0) { throw "Sealed Browser Station scratch SQL failed: $body" }
    return $body
}

function Get-BrowserIdentity([string] $Namespace, [string] $Pod, [string] $Name) {
    Kube -n $Namespace exec $Pod '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d $Name -c `
        'SELECT (SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database())'
}

$catalog = @'
WITH items AS (
    SELECT jsonb_build_array('relation',nspname,relname,relkind,pg_get_userbyid(relowner),relacl,relrowsecurity,relforcerowsecurity)::text AS item
    FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('schema',nspname,pg_get_userbyid(nspowner),nspacl)::text
    FROM pg_namespace WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('column',nspname,relname,attname,format_type(atttypid,atttypmod),attnotnull,
        attacl,pg_get_expr(adbin,adrelid))::text
    FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid JOIN pg_namespace n ON n.oid=c.relnamespace
    LEFT JOIN pg_attrdef d ON (d.adrelid,d.adnum)=(a.attrelid,a.attnum)
    WHERE nspname LIKE 'v2\_%' AND attnum>0 AND NOT attisdropped
    UNION ALL SELECT jsonb_build_array('function',nspname,proname,pg_get_function_identity_arguments(p.oid),pg_get_userbyid(proowner),proacl,pg_get_functiondef(p.oid))::text
    FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE nspname LIKE 'v2\_%' AND p.prokind IN ('f','p')
    UNION ALL SELECT jsonb_build_array('policy',schemaname,tablename,policyname,roles,cmd,qual,with_check)::text
    FROM pg_policies WHERE schemaname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('trigger',nspname,relname,tgenabled,pg_get_triggerdef(t.oid))::text
    FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE nspname LIKE 'v2\_%' AND NOT t.tgisinternal
    UNION ALL SELECT jsonb_build_array('constraint',nspname,c.conrelid::regclass::text,conname,pg_get_constraintdef(c.oid))::text
    FROM pg_constraint c JOIN pg_namespace n ON n.oid=c.connamespace WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('index',schemaname,tablename,indexname,indexdef)::text
    FROM pg_indexes WHERE schemaname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('role',rolname,rolcanlogin,rolinherit,rolsuper,rolcreatedb,rolcreaterole,rolreplication,rolbypassrls)::text
    FROM pg_roles WHERE rolname LIKE 'v2\_%' AND rolname<>'v2_bootstrap'
)
SELECT encode(sha256(convert_to(string_agg(item,E'\n' ORDER BY item),'UTF8')),'hex') FROM items;
'@
$stableCatalog = $catalog.Replace(',relacl,',',NULL,').Replace(',proacl,',',NULL,').Replace(',nspacl)',',NULL)').
    Replace('attacl,pg_get_expr','NULL,pg_get_expr').Replace('FROM items;',@'
FROM items
WHERE NOT (
    (item::jsonb->>0 IN ('relation','column','index','trigger','constraint','policy')
        AND item::jsonb->>2 ~ '^(v2_voice\.)?callback_(browser_|sealed_browser_station_install)')
    OR (item::jsonb->>0='function' AND item::jsonb->>1='v2_voice' AND item::jsonb->>2 IN (
        'guard_callback_browser_intent','callback_browser_intent','preserve_callback_browser_link_epoch',
        'preserve_callback_browser_station_link','prevent_callback_browser_link_truncate',
        'callback_browser_link_physical_hold','callback_browser_link_physical_active',
        'callback_browser_station_link_current_scope','callback_browser_station_link_current',
        'advance_callback_browser_link_epoch','bind_callback_browser_station_link','callback_browser_station_link',
        'callback_browser_station_link_allows_claim'))
    OR (item::jsonb->>0='policy' AND item::jsonb->>1='v2_voice' AND item::jsonb->>3 IN (
        'callback_browser_intent_owner','callback_browser_link_read','callback_browser_link_update','callback_browser_link_lock'))
    OR (item::jsonb->>0='role' AND item::jsonb->>1 IN (
        'v2_callback_browser_link_control','v2_callback_browser_link_runtime','v2_callback_browser_link_definer'))
);
'@)
$rows = @'
SELECT encode(sha256(convert_to(jsonb_build_array(
    (SELECT to_jsonb(t) FROM v2_identity.tenants t WHERE t.slug='sealed-station-rehearsal'),
    (SELECT to_jsonb(i) FROM v2_routing.interactions i WHERE i.external_id='sealed-existing-work'),
    (SELECT to_jsonb(s) FROM v2_identity.sessions s WHERE s.token_hash=sha256('sealed-session'::bytea)),
    (SELECT to_jsonb(c) FROM v2_chat.threads c WHERE c.proof_digest=sha256('parked-chat'::bytea)),
    (SELECT jsonb_agg(to_jsonb(o) ORDER BY id) FROM v2_routing.outbox o)
)::text,'UTF8')),'hex');
'@

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $installed -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 context.'
}
$postgresUid = Kube -n $installed get pod postgres-0 -o 'jsonpath={.metadata.uid}'
$sourceIdentity = Get-BrowserIdentity $installed 'postgres-0' 'poutine_v2'
if ($postgresUid -cnotmatch '^[a-f0-9-]{36}$' -or $sourceIdentity -cnotmatch '^[1-9][0-9]{9,19}\|[1-9][0-9]{0,9}$') {
    throw 'Could not identify the installed PostgreSQL server.'
}
$sourceRoleSQL = @'
SELECT 'CREATE ROLE '||quote_ident(rolname)||CASE WHEN rolcanlogin THEN ' LOGIN' ELSE ' NOLOGIN' END||
        ' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;'
FROM pg_roles WHERE rolname LIKE 'v2\_%' AND rolname<>'v2_bootstrap'
    AND NOT (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls)
ORDER BY rolname;
'@
$sourceRoles = @($sourceRoleSQL | & $kubectl @scope -n $installed exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2)
if ($LASTEXITCODE -ne 0 -or !$sourceRoles -or
    ($sourceRoles -cnotmatch '^CREATE ROLE v2_[a-z0-9_]+ (LOGIN|NOLOGIN) NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;$') -or
    ($sourceRoles -cmatch 'v2_callback_browser_link_(control|runtime|definer) ')) {
    throw 'Installed nonsecret role shape is outside the reviewed pre-install baseline.'
}
$dump = @(Kube -n $installed exec postgres-0 '--' pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2)
if (!$dump -or ($dump -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE |\\(?!restrict |unrestrict ))')) {
    throw 'Installed schema dump contained an unexpected command.'
}

try {
    $definition = @{apiVersion='v1';kind='Namespace';metadata=@{name=$namespace;labels=@{'projectpoutine.qa/sealed-browser'=$suffix}}}
    $created = ($definition | ConvertTo-Json -Depth 8 -Compress | & $kubectl @scope create -f - -o json) | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0 -or $created.metadata.name -cne $namespace -or $created.metadata.labels.'projectpoutine.qa/sealed-browser' -cne $suffix -or
        $created.metadata.uid -cnotmatch '^[0-9a-f-]{36}$') { throw 'Could not create exact disposable Station namespace.' }
    $uid = $created.metadata.uid
    $start = @'
set -eu
umask 077
mkdir -m 0700 /station-db/data
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' >/station-db/pg-password
test "$(wc -c </station-db/pg-password)" = 64
initdb -D /station-db/data -U v2_bootstrap --auth-local=scram-sha-256 --auth-host=reject --pwfile=/station-db/pg-password --no-locale >/dev/null
exec postgres -D /station-db/data -c listen_addresses= -c shared_buffers=32MB -k /station-db
'@
    $policy = @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name='deny';namespace=$namespace};
        spec=@{podSelector=@{};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    $pod = @{apiVersion='v1';kind='Pod';metadata=@{name='postgres';namespace=$namespace};spec=@{
        automountServiceAccountToken=$false;enableServiceLinks=$false;restartPolicy='Never';activeDeadlineSeconds=240;
        securityContext=@{fsGroup=999;seccompProfile=@{type='RuntimeDefault'}};
        volumes=@(@{name='database';emptyDir=@{sizeLimit='256Mi'}});containers=@(@{
            name='postgres';image=$image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$start.Replace("`r`n","`n"));
            env=@(@{name='PGHOST';value='/station-db'},@{name='HOME';value='/station-db'});
            securityContext=@{runAsUser=999;runAsGroup=999;runAsNonRoot=$true;allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}};
            resources=@{requests=@{memory='128Mi';cpu='100m'};limits=@{memory='448Mi';cpu='2'}};
            readinessProbe=@{exec=@{command=@('pg_isready','-U','v2_bootstrap','-d','postgres')};periodSeconds=1};
            volumeMounts=@(@{name='database';mountPath='/station-db'})})}}
    $policy | ConvertTo-Json -Depth 15 -Compress | & $kubectl @scope -n $namespace create -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not deny disposable server network access.' }
    $pod | ConvertTo-Json -Depth 20 -Compress | & $kubectl @scope -n $namespace create -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not start independent disposable Station PostgreSQL.' }
    Kube -n $namespace wait --for=condition=Ready pod/postgres --timeout=40s | Out-Null
    $actualPod = (Kube -n $namespace get pod postgres -o json) | ConvertFrom-Json
    $runtimeImage = $image.Replace(':16.16-bookworm@','@')
    if (@($actualPod.status.containerStatuses).Count -ne 1 -or $actualPod.spec.containers[0].image -cne $image -or
        $actualPod.status.containerStatuses[0].imageID -cne $runtimeImage -or
        $actualPod.metadata.uid -ceq $postgresUid) { throw 'Independent PostgreSQL pod identity or image differed.' }
    Invoke-BrowserSQL ($sourceRoles -join "`n") -Maintenance | Out-Null
    Invoke-BrowserSQL "CREATE DATABASE $database OWNER v2_bootstrap;" -Maintenance | Out-Null
    Invoke-BrowserSQL "GRANT CREATE ON DATABASE $database TO v2_schema_owner;" -Maintenance | Out-Null
    $identity = (Invoke-BrowserSQL 'SELECT (SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database());') -split '\|'
    if ($identity.Count -ne 2 -or $identity[0] -ceq ($sourceIdentity -split '\|')[0]) { throw 'The release rehearsal server is not independent.' }
    Invoke-BrowserSQL ("BEGIN;`n" + ($dump -join "`n") + "`nCOMMIT;") | Out-Null
    Invoke-BrowserSQL @'
BEGIN;
INSERT INTO v2_voice.callback_base_compatibility_install(version,sha256)
    VALUES (1,'aad96a17a972804f636bf194b1e51c51aa2c4c7ed842ad0bc7c60fc8e362020d');
INSERT INTO v2_voice.callback_sealed_station_install(version,wrapper_sha256,module_sha256)
    VALUES (1,'b96b856e6e592a55b3b17822ea3d74013089572d7d0045b8ce0bd93e95a37783',
        'bffebc2d71dce14124c1c18e51f5218b5a4777fbf35e6c575aec5bb0e2816b8d');
INSERT INTO v2_identity.tenants (id,slug,name,provision_digest) VALUES
    ('20000000-0000-4000-8000-000000000001','sealed-station-rehearsal','Synthetic Station rehearsal',sha256('sealed'::bytea));
INSERT INTO v2_identity.users (tenant_id,id,email,display_name,role,salt,password_hash) VALUES
    ('20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000002','station-rehearsal@example.invalid',
        'Synthetic Agent','agent',sha256('salt'::bytea),sha256('unused'::bytea));
INSERT INTO v2_identity.sessions (tenant_id,user_id,token_hash,expires_at) VALUES
    ('20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000002',sha256('sealed-session'::bytea),clock_timestamp()+interval '1 hour');
INSERT INTO v2_routing.queues (tenant_id,id,name) VALUES
    ('20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000003','Existing Station rehearsal queue');
INSERT INTO v2_routing.interactions (tenant_id,queue_id,external_id,subject) VALUES
    ('20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000003','sealed-existing-work','Existing synthetic work');
INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind)
    SELECT tenant_id,id,revision,'interaction.enqueued' FROM v2_routing.interactions WHERE external_id='sealed-existing-work';
INSERT INTO v2_chat.invites (tenant_id,digest,queue_id,expires_at) VALUES
    ('20000000-0000-4000-8000-000000000001',sha256('invite'::bytea),'20000000-0000-4000-8000-000000000003',clock_timestamp()+interval '1 hour');
INSERT INTO v2_chat.threads (tenant_id,queue_id,invite_digest,proof_digest,expires_at,next_attempt_at)
    SELECT tenant_id,queue_id,digest,sha256('parked-chat'::bytea),expires_at,'infinity'::timestamptz FROM v2_chat.invites;
COMMIT;
'@ | Out-Null
    $baseline = Invoke-BrowserSQL $catalog
    $untouched = Invoke-BrowserSQL $stableCatalog
    $business = Invoke-BrowserSQL $rows
    $arguments = @{Root=$root;Database=$database;DatabaseOID=$identity[1];SystemIdentifier=$identity[0];
        WrapperSHA256=$WrapperSHA256;IntentSHA256=$IntentSHA256;LinkSHA256=$LinkSHA256}
    $transaction = Get-SealedBrowserStationTransaction @arguments
    Invoke-BrowserSQL (Get-SealedBrowserStationTransaction @arguments -InjectLateFailure) 'P0001: injected sealed Browser Station late failure'
    if ((Invoke-BrowserSQL $catalog) -cne $baseline -or (Invoke-BrowserSQL $rows) -cne $business) {
        throw 'The late error changed the original catalog, global roles or synthetic business rows.'
    }
    Write-Output 'A late failure rolled back the complete Browser Station schema and all three Browser roles.'

    $locked = @'
set -eu
export PGPASSWORD="$(cat /station-db/pg-password)"
sql() { psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d __DATABASE__ "$@"; }
sql -c 'BEGIN; LOCK TABLE v2_voice.callback_requests IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep(6); ROLLBACK;' >/dev/null &
holder=$!
trap 'kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :' EXIT
count=0
until test "$(sql -c "SELECT EXISTS(SELECT FROM pg_locks WHERE relation='v2_voice.callback_requests'::regclass AND mode='AccessExclusiveLock' AND granted)")" = t; do
    count=$((count+1))
    test "$count" -lt 25
    sleep .1
done
if reply=$(printf %s __TRANSACTION__ | base64 -d | sql 2>&1); then exit 1; fi
printf '%s\n' "$reply" | grep -q '55P03:.*lock timeout' || { printf '%s\n' "$reply" >&2; exit 1; }
wait "$holder"
'@
    $payload = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($transaction))
    $locked.Replace('__DATABASE__',$database).Replace('__TRANSACTION__',$payload).Replace("`r`n","`n") |
        & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -se
    if ($LASTEXITCODE -ne 0 -or (Invoke-BrowserSQL $catalog) -cne $baseline -or (Invoke-BrowserSQL $rows) -cne $business) {
        throw 'A held callback-requests table lock did not refuse the release while preserving its preimage.'
    }
    Invoke-BrowserSQL $transaction | Out-Null
    $sealed = Invoke-BrowserSQL $catalog
    if ((Invoke-BrowserSQL $stableCatalog) -cne $untouched) {
        throw 'The migration changed existing definitions outside the approved Browser Station objects and policies.'
    }
    $authenticate = @'
set -eu
db=__DATABASE__
control=v2_callback_browser_link_control
runtime=v2_callback_browser_link_runtime
routing=v2_routing
bootstrap() { PGPASSWORD=$(cat /station-db/pg-password) psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d "$db" "$@"; }
actor() { PGPASSWORD=$2 psql -XqAt -w -v ON_ERROR_STOP=1 -U "$1" -d "$db" -c "$3"; }
fresh() { od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n'; }
control_password=$(fresh)
runtime_password=$(fresh)
routing_password=$(fresh)
test "$control_password" != "$runtime_password"
test "${#control_password}:${#runtime_password}:${#routing_password}" = 64:64:64
seal() { bootstrap -c "ALTER ROLE $control NOLOGIN PASSWORD NULL; ALTER ROLE $runtime NOLOGIN PASSWORD NULL; ALTER ROLE $routing PASSWORD NULL;" >/dev/null; }
trap seal EXIT
printf "ALTER ROLE %s LOGIN PASSWORD '%s';\nALTER ROLE %s LOGIN PASSWORD '%s';\nALTER ROLE %s PASSWORD '%s';\n" \
    "$control" "$control_password" "$runtime" "$runtime_password" "$routing" "$routing_password" | bootstrap
test "$(actor "$control" "$control_password" "SELECT session_user=current_user AND session_user='$control'")" = t
test "$(actor "$runtime" "$runtime_password" "SELECT session_user=current_user AND session_user='$runtime'")" = t
test "$(actor "$routing" "$routing_password" "SELECT session_user=current_user AND session_user='$routing'")" = t
tenant=20000000-0000-4000-8000-000000000001
advance="SELECT * FROM v2_voice.advance_callback_browser_link_epoch('$tenant')"
lease="SELECT * FROM v2_voice.callback_browser_station_link(sha256('not-enrolled'::bytea),
    '$tenant','20000000-0000-4000-8000-000000000010','20000000-0000-4000-8000-000000000011',
    '20000000-0000-4000-8000-000000000012',1,'20000000-0000-4000-8000-000000000013',
    '20000000-0000-4000-8000-000000000014',1,'checkout',NULL,NULL)"
intent="SELECT * FROM v2_voice.callback_browser_intent('metadata','$tenant',
    '20000000-0000-4000-8000-000000000002','20000000-0000-4000-8000-000000000010',
    sha256('sealed-session'::bytea),NULL,NULL,NULL,NULL)"
test -z "$(actor "$control" "$control_password" "$advance")"
test -z "$(actor "$runtime" "$runtime_password" "$lease")"
if wrong=$(actor "$runtime" "$runtime_password" "$advance" 2>&1); then exit 1; fi
printf '%s' "$wrong" | grep -q 'permission denied for function'
if wrong=$(actor "$control" "$control_password" "$lease" 2>&1); then exit 1; fi
printf '%s' "$wrong" | grep -q 'permission denied for function'
if wrong=$(actor "$routing" "$routing_password" "$intent" 2>&1); then exit 1; fi
printf '%s' "$wrong" | grep -q 'permission denied for function'
seal
trap - EXIT
if actor "$control" "$control_password" 'SELECT 1' >/dev/null 2>&1 || actor "$runtime" "$runtime_password" 'SELECT 1' >/dev/null 2>&1; then exit 1; fi
'@
    $authenticate.Replace('__DATABASE__',$database) | & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
    if ($LASTEXITCODE -ne 0) { throw 'Separate Browser control/runtime authentication and resealing failed.' }
    Write-Output 'Independent SCRAM logins verified control/runtime purpose separation, routing denial and empty enrollment. The sealed Browser logins refused both original passwords.'
    Invoke-BrowserSQL $transaction | Out-Null
    if ($sealed -ceq $baseline -or (Invoke-BrowserSQL $catalog) -cne $sealed -or (Invoke-BrowserSQL $rows) -cne $business) {
        throw 'Station apply or no-op replay changed synthetic data or sealed authority shape.'
    }
    Write-Output "Sealed Browser Station independent-server rehearsal passed. Wrapper $WrapperSHA256 intent $IntentSHA256 link $LinkSHA256. Callback-requests table lock refusal, receipt replay, exact role ACLs, and existing business fingerprints verified."
} finally {
    if ($uid) {
        $object = (Kube get namespace $namespace -o json) | ConvertFrom-Json
        if ($object.metadata.uid -cne $uid -or $object.metadata.labels.'projectpoutine.qa/sealed-browser' -cne $suffix) {
            throw 'Disposable namespace identity changed. Cleanup was refused.'
        }
        $delete = @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$uid}} | ConvertTo-Json -Compress
        $delete | & $kubectl @scope delete --raw "/api/v1/namespaces/$namespace" -f - | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Could not remove the exact disposable namespace.' }
        Kube wait --for=delete "namespace/$namespace" --timeout=65s | Out-Null
    }
    if ((Get-BrowserIdentity $installed 'postgres-0' 'poutine_v2') -cne $sourceIdentity -or
        (Kube -n $installed get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUid) {
        throw 'Installed PostgreSQL identity changed during the independent release rehearsal.'
    }
}
