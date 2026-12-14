[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$renderer = Join-Path $root 'deploy/local/Get-CallbackStationActivationSQL.ps1'
$wrapper = Join-Path $root 'internal/voice/callback_local_station_activation_install.sql'
$installed = 'projectpoutine-v2'
$context = 'k3d-projectpoutine-v2-dev'
$kubectl = (Get-Command kubectl.exe).Source
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'--request-timeout=35s')
$image = 'docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$nonce = [guid]::NewGuid().ToString('N').Substring(0,12)
$namespace = "voice-station-catalog-$nonce"
$label = 'projectpoutine.qa/station-activation-catalog'
$uid = $null
$summary = $null

function Invoke-Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped Station activation rehearsal Kubernetes command failed.' }
}

function New-CloneObject($Definition) {
    $reply = @($Definition | ConvertTo-Json -Depth 30 -Compress | & $kubectl @scope create -f - -o json)
    if ($LASTEXITCODE -ne 0) { throw 'Could not create exact Station activation rehearsal resource.' }
    ($reply -join "`n") | ConvertFrom-Json
}

function Get-InstalledCloneInputs {
    $source = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Get-InstalledProjectorCloneInputs.ps1'))
    $before = 'to_regclass(''v2_routing.callback_delivery_compatibility_install'') IS NULL'
    $after = '(to_regclass(''v2_routing.callback_delivery_compatibility_install'') IS NOT NULL AND to_regclass(''v2_voice.callback_sealed_station_activation_install'') IS NULL)'
    $source = $source.Replace($before,$after).
        Replace('pinned pre-compatibility installed database','pinned pre-activation installed database').
        Replace('''v2_voice.callback_sealed_browser_binding_install'')','''v2_voice.callback_sealed_browser_binding_install'', ''v2_routing.callback_delivery_compatibility_install'')')
    $source = $source.Replace('$root = (Resolve-Path (Join-Path $PSScriptRoot ''../../..'')).Path',
        ('$root = ''' + $root.Replace("'","''") + ''''))
    & ([scriptblock]::Create($source))
}

function Invoke-CloneSQL([string] $Statement, [string] $ExpectedError = '', [switch] $Maintenance) {
    $target = if ($Maintenance) { 'postgres' } else { 'poutine_v2' }
    $saved = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $reply = @($Statement | & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec `
            'export PGPASSWORD=$(cat /probe/owner.password); exec psql -XqAtw -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d $1' `
            sh $target 2>&1)
        $status = $LASTEXITCODE
    } finally { $ErrorActionPreference = $saved }
    $body = ($reply -join "`n").Trim()
    if ($ExpectedError) {
        if (!$status -or $body -cnotmatch $ExpectedError) { throw "Expected Station activation clone refusal failed. $body" }
        return
    }
    if ($status) { throw "Station activation clone SQL failed. $body" }
    $body
}

function Assert-ActivationLockRefusal([string] $Statement) {
    $payload = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Statement))
    $locked = @'
set -eu
export PGPASSWORD="$(cat /probe/owner.password)"
sql() { psql -XqAtw -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d poutine_v2 "$@"; }
sql -c 'BEGIN; SELECT pg_advisory_xact_lock(332040); SELECT pg_sleep(4); ROLLBACK;' >/dev/null &
holder=$!
trap 'kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :' EXIT
attempt=0
until test "$(sql -c "SELECT EXISTS (SELECT FROM pg_locks WHERE locktype='advisory' AND classid=0 AND objid=332040 AND granted)")" = t; do
    attempt=$((attempt+1))
    test "$attempt" -lt 30
    sleep .05
done
if reply=$(printf %s __SQL__ | base64 -d | sql 2>&1); then exit 1; fi
printf '%s\n' "$reply" | grep -q '55P03:' || { printf '%s\n' "$reply" >&2; exit 1; }
wait "$holder"
'@
    $locked.Replace('__SQL__',$payload).Replace("`r`n","`n") | & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -se
    if ($LASTEXITCODE -ne 0) { throw 'The held Station activation migration lock did not cause the expected refusal.' }
}

$catalog = @'
WITH items AS (
    SELECT jsonb_build_array('relation',nspname,relname,relkind,pg_get_userbyid(relowner),relacl,relrowsecurity,relforcerowsecurity)::text AS item
    FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('schema',nspname,pg_get_userbyid(nspowner),nspacl)::text
    FROM pg_namespace WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('column',nspname,relname,attname,format_type(atttypid,atttypmod),attnotnull,attacl,pg_get_expr(adbin,adrelid))::text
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
    UNION ALL SELECT jsonb_build_array('role',rolname,rolcanlogin,rolinherit,rolsuper,rolcreatedb,rolcreaterole,rolreplication,rolbypassrls,rolpassword)::text
    FROM pg_authid WHERE rolname LIKE 'v2\_%' AND rolname<>'v2_bootstrap'
)
SELECT encode(sha256(convert_to(string_agg(item,E'\n' ORDER BY item),'UTF8')),'hex') FROM items;
'@

$rows = @'
SELECT encode(sha256(convert_to(jsonb_build_array(
    (SELECT jsonb_agg(to_jsonb(t) ORDER BY id) FROM v2_identity.tenants t),
    (SELECT jsonb_agg(to_jsonb(i) ORDER BY id) FROM v2_routing.interactions i),
    (SELECT jsonb_agg(to_jsonb(s) ORDER BY token_hash) FROM v2_identity.sessions s),
    (SELECT jsonb_agg(to_jsonb(c) ORDER BY id) FROM v2_chat.threads c),
    (SELECT jsonb_agg(to_jsonb(o) ORDER BY id) FROM v2_routing.outbox o)
)::text,'UTF8')),'hex');
'@

$fences = @'
SELECT concat_ws('|',
    (SELECT count(*) FROM pg_authid WHERE rolname IN
       ('v2_callback_station_service_executor','v2_callback_station_witness','v2_callback_browser_link_runtime')
       AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls) AND rolpassword IS NULL),
    (SELECT count(*) FROM v2_voice.callback_station_service_grants),
    (SELECT count(*) FROM v2_voice.callback_station_claims),
    (SELECT count(*) FROM v2_voice.callback_browser_station_links),
    (SELECT count(*) FROM v2_voice.callback_local_station_native_arms),
    (SELECT count(*) FROM v2_voice.callback_local_station_native_escrows),
    has_function_privilege('v2_callback_browser_link_runtime',
       'v2_voice.pilot_activate_callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea,uuid,bytea,uuid)','EXECUTE'),
    has_function_privilege('v2_callback_browser_link_runtime',
       'v2_voice.callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea)','EXECUTE'),
    (SELECT count(*) FROM pg_proc p CROSS JOIN LATERAL aclexplode(p.proacl) a WHERE a.grantee=0 AND p.oid IN (
       'v2_voice.prepare_local_callback_station_native_escrow(uuid,uuid,uuid)'::regprocedure,
       'v2_voice.arm_local_callback_station_native_escrow(uuid,uuid,uuid)'::regprocedure,
       'v2_voice.pilot_activate_callback_browser_station_link(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea,uuid,bytea,uuid)'::regprocedure)));
'@

$wrapperSha = (Get-FileHash -LiteralPath $wrapper -Algorithm SHA256).Hash.ToLowerInvariant()
$rendererSha = (Get-FileHash -LiteralPath $renderer -Algorithm SHA256).Hash.ToLowerInvariant()
$source = Get-InstalledCloneInputs
try {
    $created = New-CloneObject @{apiVersion='v1';kind='Namespace';metadata=@{name=$namespace;labels=@{$label=$nonce}}}
    if ($created.metadata.name -cne $namespace -or $created.metadata.labels.$label -cne $nonce -or
        $created.metadata.uid -cnotmatch '^[0-9a-f-]{36}$') { throw 'Unexpected disposable Station activation namespace identity.' }
    $uid = $created.metadata.uid
    $null = New-CloneObject @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name='deny-all';namespace=$namespace};
        spec=@{podSelector=@{};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    $start = @'
set -eu
umask 077
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' >/probe/owner.password
test "$(wc -c </probe/owner.password)" -eq 64
initdb -D /probe/data -U v2_bootstrap --auth-local=scram-sha-256 --auth-host=reject --pwfile=/probe/owner.password --no-locale >/dev/null
exec postgres -D /probe/data -c listen_addresses= -c shared_buffers=32MB -k /probe
'@
    $pod = New-CloneObject @{apiVersion='v1';kind='Pod';metadata=@{name='postgres';namespace=$namespace};spec=@{
        automountServiceAccountToken=$false;enableServiceLinks=$false;restartPolicy='Never';activeDeadlineSeconds=360;
        securityContext=@{fsGroup=999;seccompProfile=@{type='RuntimeDefault'}};
        volumes=@(@{name='database';emptyDir=@{sizeLimit='256Mi'}});containers=@(@{
            name='postgres';image=$image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$start.Replace("`r`n","`n"));
            env=@(@{name='PGHOST';value='/probe'},@{name='HOME';value='/probe'});
            securityContext=@{runAsUser=999;runAsGroup=999;runAsNonRoot=$true;allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}};
            resources=@{requests=@{memory='128Mi';cpu='100m'};limits=@{memory='448Mi';cpu='2'}};
            readinessProbe=@{exec=@{command=@('pg_isready','-U','v2_bootstrap','-d','postgres')};periodSeconds=1};
            volumeMounts=@(@{name='database';mountPath='/probe'})})}}
    Invoke-Kube -n $namespace wait --for=condition=Ready pod/postgres --timeout=45s | Out-Null
    $current = Invoke-Kube -n $namespace get pod postgres -o json | ConvertFrom-Json
    if ($current.metadata.uid -cne $pod.metadata.uid -or $current.spec.hostNetwork -or
        $current.status.containerStatuses[0].imageID -cne $image.Replace(':16.16-bookworm@','@')) { throw 'Disposable Station activation server identity changed.' }
    Invoke-CloneSQL $source.Roles -Maintenance | Out-Null
    Invoke-CloneSQL 'CREATE DATABASE station_activation_identity_guard OWNER v2_bootstrap; CREATE DATABASE poutine_v2 OWNER v2_bootstrap; GRANT CREATE ON DATABASE poutine_v2 TO v2_schema_owner;' -Maintenance | Out-Null
    $identity = Invoke-CloneSQL "SELECT concat_ws('|',system_identifier,current_setting('listen_addresses'),session_user,(SELECT oid FROM pg_database WHERE datname=current_database())) FROM pg_control_system();"
    if ($identity -cnotmatch '^([1-9][0-9]{9,19})\|\|v2_bootstrap\|([1-9][0-9]{0,9})$' -or
        $Matches[1] -ceq '7714077369538420775' -or $Matches[2] -ceq '16384') { throw 'Expected a distinct connection-isolated PostgreSQL target.' }
    $system = $Matches[1]
    $oid = [uint32]$Matches[2]
    Invoke-CloneSQL ("BEGIN;`n" + $source.Schema + "`nCOMMIT;") | Out-Null
    Invoke-CloneSQL $source.Receipts | Out-Null
    Invoke-CloneSQL @'
BEGIN;
INSERT INTO v2_identity.tenants (id,slug,name,provision_digest) VALUES
    ('20000000-0000-4000-8000-000000000001','station-activation-rehearsal','Synthetic Station rehearsal',sha256('station activation'::bytea));
INSERT INTO v2_identity.users (tenant_id,id,email,display_name,role,salt,password_hash) VALUES
    ('20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000002','station-rehearsal@example.invalid',
     'Synthetic Agent','agent',sha256('salt'::bytea),sha256('unused'::bytea));
INSERT INTO v2_identity.sessions (tenant_id,user_id,token_hash,expires_at) VALUES
    ('20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000002',sha256('station-activation-session'::bytea),clock_timestamp()+interval '1 hour');
INSERT INTO v2_routing.queues (tenant_id,id,name) VALUES
    ('20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000003','Existing synthetic activation queue');
INSERT INTO v2_routing.interactions (tenant_id,queue_id,external_id,subject) VALUES
    ('20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000003','existing-activation-work','Existing synthetic work');
INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind)
    SELECT tenant_id,id,revision,'interaction.enqueued' FROM v2_routing.interactions WHERE external_id='existing-activation-work';
INSERT INTO v2_chat.invites (tenant_id,digest,queue_id,expires_at) VALUES
    ('20000000-0000-4000-8000-000000000001',sha256('invite'::bytea),'20000000-0000-4000-8000-000000000003',clock_timestamp()+interval '1 hour');
INSERT INTO v2_chat.threads (tenant_id,queue_id,invite_digest,proof_digest,expires_at,next_attempt_at)
    SELECT tenant_id,queue_id,digest,sha256('parked-chat'::bytea),expires_at,'infinity'::timestamptz FROM v2_chat.invites;
COMMIT;
'@ | Out-Null
    $catalogBefore = Invoke-CloneSQL $catalog
    $businessBefore = Invoke-CloneSQL $rows
    $parameters = @{WrapperSHA256=$wrapperSha;SystemIdentifier=$system;DatabaseOID=$oid;DisposableQA=$true}
    $transaction = & $renderer @parameters
    $wrongSystem = @{WrapperSHA256=$wrapperSha;SystemIdentifier=(([decimal]$system)+1).ToString();DatabaseOID=$oid;DisposableQA=$true}
    $wrongOID = @{WrapperSHA256=$wrapperSha;SystemIdentifier=$system;DatabaseOID=([uint32]($oid+1));DisposableQA=$true}
    Invoke-CloneSQL (& $renderer @wrongSystem) 'P0001:'
    Invoke-CloneSQL (& $renderer @wrongOID) 'P0001:'
    Invoke-CloneSQL ("SET ROLE v2_schema_owner;`n"+$transaction) 'P0001:'
    Assert-ActivationLockRefusal $transaction
    Invoke-CloneSQL (& $renderer @parameters -InjectLateFailure) '22012:'
    if ((Invoke-CloneSQL $catalog) -cne $catalogBefore -or (Invoke-CloneSQL $rows) -cne $businessBefore -or
        (Invoke-CloneSQL "SELECT to_regclass('v2_voice.callback_sealed_station_activation_install') IS NULL;") -cne 't') {
        throw 'Rejected transactions changed the catalog, source rows or immutable release receipt.'
    }
    Write-Output 'Independent clone refused wrong system, OID, actor and held lock. The late fault rolled back catalog, roles and receipts.'
    $applied = Invoke-CloneSQL $transaction
    if ($applied -cnotmatch '^([a-f0-9]{64})\|([a-f0-9]{64})\|([a-f0-9]{64})$' -or $Matches[1] -cne $wrapperSha) {
        throw "Unexpected Station activation apply receipt. $applied"
    }
    $inputsSha = $Matches[2]
    $catalogAfter = Invoke-CloneSQL $catalog
    if ((Invoke-CloneSQL (& $renderer @parameters -Readback)) -cne $applied -or
        (Invoke-CloneSQL $transaction) -cne $applied -or (Invoke-CloneSQL $catalog) -cne $catalogAfter -or
        (Invoke-CloneSQL $rows) -cne $businessBefore -or (Invoke-CloneSQL $fences) -cne '3|0|0|0|0|0|t|f|0') {
        throw 'Station activation replay, catalog preservation or dormant effective privileges did not match.'
    }
    if ((Get-InstalledCloneInputs).Fingerprint -cne $source.Fingerprint -or
        (Get-FileHash -LiteralPath $renderer -Algorithm SHA256).Hash.ToLowerInvariant() -cne $rendererSha) {
        throw 'Installed source catalog or candidate renderer changed during the independent rehearsal.'
    }
    Write-Output "Exact activation receipt $applied matched independent SystemIdentifier $system OID $oid. Source fingerprint $($source.Fingerprint) unchanged."
    $summary = "Station activation catalog clone passed $rendererSha $wrapperSha $inputsSha"
} finally {
    if ($uid) {
        $current = Invoke-Kube get namespace $namespace -o json | ConvertFrom-Json
        if ($current.metadata.uid -cne $uid -or $current.metadata.labels.$label -cne $nonce) {
            throw 'Disposable Station activation namespace identity changed.'
        }
        @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$uid}} | ConvertTo-Json -Compress |
            & $kubectl @scope delete --raw "/api/v1/namespaces/$namespace" -f - | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Exact disposable Station activation namespace deletion failed.' }
        Invoke-Kube wait --for=delete "namespace/$namespace" --timeout=60s | Out-Null
        Write-Output "Removed disposable Station activation namespace $namespace by UID."
    }
}
if ($summary) { Write-Output $summary }
