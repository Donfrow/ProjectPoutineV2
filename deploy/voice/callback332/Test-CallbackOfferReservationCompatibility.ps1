[CmdletBinding()]
param([Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $MigrationSHA256)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$scope = @('--kubeconfig',(Join-Path $runtime 'kubeconfig.yaml'),'--context',$context,'--request-timeout=90s')
$installed = 'projectpoutine-v2'
$suffix = [Guid]::NewGuid().ToString('N').Substring(0,12)
$namespace = "callback-offer-schema-$suffix"
$database = "ppv2_offer_qa_release_$suffix"
$image = 'docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$uid = ''
$build = Join-Path $runtime "callback-offer-schema-$suffix"
$suites = @(
    @{Name='routing-test'; Package='./internal/routing'; Patterns=@(
        'TestCallbackOffersPostgres',
        'TestCallbackReservationsPostgres$/(exact_session_race_and_durable_cancellation|expiry|binding_withdrawal|membership_withdrawal)',
        'TestCallbackStationClaimsPostgres$/(exact_issue_and_role_fences|expiry_holds_capacity_until_proof|binding_withdrawal_holds_capacity_until_proof|explicit_cancellation_holds_capacity_until_proof|logout_holds_capacity_until_proof)')},
    @{Name='platform-test'; Package='./cmd/platform'; Patterns=@('TestCallbackReservationHTTPPostgres')},
    @{Name='voice-test'; Package='./internal/voice'; Patterns=@('TestQueueCallbackPostgres')}
)
$migrationPath = Join-Path $root 'internal/routing/callback_offer_reservation_compatibility.sql'
$migration = [Text.UTF8Encoding]::new($false,$true).GetString([IO.File]::ReadAllBytes($migrationPath))
if ((Get-FileHash -LiteralPath $migrationPath -Algorithm SHA256).Hash.ToLowerInvariant() -cne $MigrationSHA256 -or
    $migration -match '(?im)^(?:\s*(?:BEGIN|COMMIT|ROLLBACK)\s*;|\s*\\)') {
    throw 'Expected the exact reviewed transaction-local routing migration.'
}

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "Scoped callback offer rehearsal command failed ($($args[0]))." }
}

function Invoke-RoutingSQL([string] $Sql, [string] $ExpectedError = '', [switch] $Maintenance, [switch] $Source) {
    $command = if ($Source) { @('-n',$installed,'exec','-i','postgres-0','--','psql','-XqAt','-w','-v','ON_ERROR_STOP=1','-U','v2_bootstrap','-d','poutine_v2') }
        else {
            $target = if ($Maintenance) { 'postgres' } else { $database }
            @('-n',$namespace,'exec','-i','postgres','--','/bin/sh','-ec',
                'export PGPASSWORD=$(cat /routing-db/pg-password); exec psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d $1','sh',$target)
        }
    if ($Source) { $Sql = "BEGIN READ ONLY; SET LOCAL lock_timeout='1s';`n$Sql`nROLLBACK;" }
    $saved = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $reply = @($Sql | & $kubectl @scope @command 2>&1)
        $status = $LASTEXITCODE
    } finally { $ErrorActionPreference = $saved }
    $body = ($reply -join "`n").Trim()
    if ($ExpectedError) {
        if ($status -eq 0 -or $body -notmatch $ExpectedError) { throw "Expected routing SQL refusal failed: $body" }
        return
    }
    if ($status -ne 0) { throw "Routing compatibility SQL failed: $body" }
    return $body
}

$identitySQL = 'SELECT (SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database());'
$catalog = @'
WITH items AS (
    SELECT jsonb_build_array('relation',nspname,relname,relkind,pg_get_userbyid(relowner),relacl,relrowsecurity,relforcerowsecurity)::text AS item
    FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('function',nspname,proname,pg_get_function_identity_arguments(p.oid),pg_get_userbyid(proowner),proacl,pg_get_functiondef(p.oid))::text
    FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE nspname LIKE 'v2\_%' AND p.prokind IN ('f','p')
    UNION ALL SELECT jsonb_build_array('policy',schemaname,tablename,policyname,roles,cmd,qual,with_check)::text FROM pg_policies WHERE schemaname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('trigger',nspname,relname,tgenabled,pg_get_triggerdef(t.oid))::text
    FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE nspname LIKE 'v2\_%' AND NOT t.tgisinternal
    UNION ALL SELECT jsonb_build_array('constraint',nspname,conname,pg_get_constraintdef(c.oid))::text
    FROM pg_constraint c JOIN pg_namespace n ON n.oid=c.connamespace WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('index',schemaname,tablename,indexname,indexdef)::text FROM pg_indexes WHERE schemaname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('role',rolname,rolcanlogin,rolinherit,rolsuper,rolcreatedb,rolcreaterole,rolreplication,rolbypassrls)::text
    FROM pg_roles WHERE rolname LIKE 'v2\_%' AND rolname<>'v2_bootstrap'
)
SELECT encode(sha256(convert_to(string_agg(item,E'\n' ORDER BY item),'UTF8')),'hex') FROM items;
'@
$seedFingerprint = @'
SELECT encode(sha256(convert_to(jsonb_build_array(
    (SELECT to_jsonb(t) FROM v2_identity.tenants t WHERE t.slug='routing-schema-rehearsal'),
    (SELECT to_jsonb(s) FROM v2_identity.sessions s WHERE s.token_hash=sha256('routing-schema-session'::bytea)),
    (SELECT to_jsonb(i) FROM v2_routing.interactions i WHERE i.external_id='existing-routing-schema-work'),
    (SELECT to_jsonb(c) FROM v2_chat.threads c WHERE c.proof_digest=sha256('routing-schema-parked-chat'::bytea)),
    (SELECT to_jsonb(o) FROM v2_routing.outbox o WHERE o.tenant_id='30000000-0000-4000-8000-000000000001')
)::text,'UTF8')),'hex');
'@

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $installed -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 context.'
}
$sourceUID = Kube -n $installed get pod postgres-0 -o 'jsonpath={.metadata.uid}'
$sourceIdentity = Invoke-RoutingSQL $identitySQL -Source
$sourceCatalog = Invoke-RoutingSQL $catalog -Source
if ($sourceUID -cnotmatch '^[a-f0-9-]{36}$' -or $sourceIdentity -cnotmatch '^[1-9][0-9]{9,19}\|[1-9][0-9]{0,9}$' -or
    $sourceCatalog -cnotmatch '^[a-f0-9]{64}$' -or
    (Invoke-RoutingSQL 'SELECT to_regclass(''v2_voice.callback_sealed_station_install'') IS NOT NULL AND NOT EXISTS (SELECT FROM pg_roles WHERE rolname IN (''v2_callback_station_service_executor'',''v2_callback_station_witness'') AND rolcanlogin);' -Source) -cne 't') {
    throw 'The rehearsal requires the installed sealed Station baseline.'
}
$roles = (Invoke-RoutingSQL @'
SELECT 'CREATE ROLE '||quote_ident(rolname)||CASE WHEN rolcanlogin THEN ' LOGIN' ELSE ' NOLOGIN' END||
       ' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;'
FROM pg_roles WHERE rolname LIKE 'v2\_%' AND rolname<>'v2_bootstrap'
    AND NOT (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls) ORDER BY rolname;
'@ -Source) -split "`n"
if (!$roles -or ($roles -cnotmatch '^CREATE ROLE v2_[a-z0-9_]+ (LOGIN|NOLOGIN) NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;$')) {
    throw 'Installed nonsecret role shape is outside the reviewed baseline.'
}
$dump = @(Kube -n $installed exec postgres-0 '--' pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2)
if (!$dump -or ($dump -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE |\\(?!restrict |unrestrict ))')) {
    throw 'Installed schema dump contained an unexpected command.'
}

try {
    [void](New-Item -ItemType Directory -Path $build -ErrorAction Stop)
    $go = (Get-Command go.exe).Source
    $goSettings = @{GOOS='linux';GOARCH='amd64';CGO_ENABLED='0';GOPROXY='off';
        GOCACHE=(Join-Path $runtime 'go-cache');GOMODCACHE=(Join-Path $runtime 'go-module-cache')}
    $previousGo = @{}
    foreach ($name in $goSettings.Keys) {
        $previousGo[$name] = [Environment]::GetEnvironmentVariable($name)
        [Environment]::SetEnvironmentVariable($name,$goSettings[$name])
    }
    Push-Location $root
    try {
        foreach ($suite in $suites) {
            & $go test -c -o (Join-Path $build $suite.Name) $suite.Package
            if ($LASTEXITCODE -ne 0) { throw "Could not build the untagged Linux tests in $($suite.Package)." }
        }
    } finally {
        Pop-Location
        foreach ($name in $previousGo.Keys) { [Environment]::SetEnvironmentVariable($name,$previousGo[$name]) }
    }

    $definition = @{apiVersion='v1';kind='Namespace';metadata=@{name=$namespace;labels=@{'projectpoutine.qa/offer-schema'=$suffix}}}
    $created = ($definition | ConvertTo-Json -Depth 8 -Compress | & $kubectl @scope create -f - -o json) | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0 -or $created.metadata.name -cne $namespace -or $created.metadata.labels.'projectpoutine.qa/offer-schema' -cne $suffix -or
        $created.metadata.uid -cnotmatch '^[a-f0-9-]{36}$') { throw 'Could not create exact disposable routing namespace.' }
    $uid = $created.metadata.uid
    $start = @'
set -eu
umask 077
mkdir -m 0700 /routing-db/data
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' >/routing-db/pg-password
test "$(wc -c </routing-db/pg-password)" = 64
initdb -D /routing-db/data -U v2_bootstrap --auth=scram-sha-256 --pwfile=/routing-db/pg-password --no-locale >/dev/null
exec postgres -D /routing-db/data -c listen_addresses=127.0.0.1 -c shared_buffers=32MB -k /routing-db
'@
    $policy = @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name='deny';namespace=$namespace};
        spec=@{podSelector=@{};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    $pod = @{apiVersion='v1';kind='Pod';metadata=@{name='postgres';namespace=$namespace};spec=@{
        automountServiceAccountToken=$false;enableServiceLinks=$false;restartPolicy='Never';activeDeadlineSeconds=240;
        securityContext=@{fsGroup=999;seccompProfile=@{type='RuntimeDefault'}};
        volumes=@(@{name='database';emptyDir=@{sizeLimit='256Mi'}});containers=@(@{
            name='postgres';image=$image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$start.Replace("`r`n","`n"));
            env=@(@{name='PGHOST';value='/routing-db'},@{name='HOME';value='/routing-db'});
            securityContext=@{runAsUser=999;runAsGroup=999;runAsNonRoot=$true;allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}};
            resources=@{requests=@{memory='128Mi';cpu='100m'};limits=@{memory='448Mi';cpu='2'}};
            readinessProbe=@{exec=@{command=@('pg_isready','-U','v2_bootstrap','-d','postgres')};periodSeconds=1};
            volumeMounts=@(@{name='database';mountPath='/routing-db'})})}}
    $policy | ConvertTo-Json -Depth 16 -Compress | & $kubectl @scope -n $namespace create -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not deny disposable server network access.' }
    $pod | ConvertTo-Json -Depth 20 -Compress | & $kubectl @scope -n $namespace create -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not start independent disposable routing PostgreSQL.' }
    Kube -n $namespace wait --for=condition=Ready pod/postgres --timeout=40s | Out-Null
    $ready = (Kube -n $namespace get pod postgres -o json) | ConvertFrom-Json
    if ($ready.metadata.uid -ceq $sourceUID -or $ready.status.containerStatuses[0].imageID -cne $image.Replace(':16.16-bookworm@','@')) {
        throw 'Independent PostgreSQL pod identity or image differed.'
    }
    Invoke-RoutingSQL ($roles -join "`n") -Maintenance | Out-Null
    Invoke-RoutingSQL "CREATE DATABASE $database OWNER v2_bootstrap;" -Maintenance | Out-Null
    Invoke-RoutingSQL "GRANT CREATE ON DATABASE $database TO v2_schema_owner;" -Maintenance | Out-Null
    $identity = (Invoke-RoutingSQL $identitySQL) -split '\|'
    if ($identity.Count -ne 2 -or $identity[0] -ceq ($sourceIdentity -split '\|')[0] -or $identity[0] -cnotmatch '^[1-9][0-9]{9,19}$' -or
        $identity[1] -cnotmatch '^[1-9][0-9]{0,9}$') { throw 'The release rehearsal server is not independent.' }
    Invoke-RoutingSQL ("BEGIN;`n" + ($dump -join "`n") + "`nCOMMIT;") | Out-Null
    Invoke-RoutingSQL @'
BEGIN;
INSERT INTO v2_identity.tenants (id,slug,name,provision_digest) VALUES
    ('30000000-0000-4000-8000-000000000001','routing-schema-rehearsal','Synthetic routing rehearsal',sha256('routing'::bytea));
INSERT INTO v2_identity.users (tenant_id,id,email,display_name,role,salt,password_hash) VALUES
    ('30000000-0000-4000-8000-000000000001','30000000-0000-4000-8000-000000000002','routing-rehearsal@example.invalid','Synthetic Agent','agent',sha256('salt'::bytea),sha256('unused'::bytea));
INSERT INTO v2_identity.sessions (tenant_id,user_id,token_hash,expires_at) VALUES
    ('30000000-0000-4000-8000-000000000001','30000000-0000-4000-8000-000000000002',sha256('routing-schema-session'::bytea),clock_timestamp()+interval '1 hour');
INSERT INTO v2_routing.queues (tenant_id,id,name) VALUES
    ('30000000-0000-4000-8000-000000000001','30000000-0000-4000-8000-000000000003','Existing routing rehearsal queue');
INSERT INTO v2_routing.interactions (tenant_id,queue_id,external_id,subject) VALUES
    ('30000000-0000-4000-8000-000000000001','30000000-0000-4000-8000-000000000003','existing-routing-schema-work','Existing synthetic work');
INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind)
    SELECT tenant_id,id,revision,'interaction.enqueued' FROM v2_routing.interactions WHERE external_id='existing-routing-schema-work';
INSERT INTO v2_chat.invites (tenant_id,digest,queue_id,expires_at) VALUES
    ('30000000-0000-4000-8000-000000000001',sha256('invite'::bytea),'30000000-0000-4000-8000-000000000003',clock_timestamp()+interval '1 hour');
INSERT INTO v2_chat.threads (tenant_id,queue_id,invite_digest,proof_digest,expires_at,next_attempt_at)
    SELECT tenant_id,queue_id,digest,sha256('routing-schema-parked-chat'::bytea),expires_at,'infinity'::timestamptz FROM v2_chat.invites;
COMMIT;
'@ | Out-Null
    $baseline = Invoke-RoutingSQL $catalog
    $business = Invoke-RoutingSQL $seedFingerprint
    $transaction = @"
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL synchronous_commit=on;
DO 'BEGIN IF current_database()<>''$database'' OR SESSION_USER<>''v2_bootstrap'' OR
    (SELECT system_identifier FROM pg_control_system())<>$($identity[0]) OR
    NOT EXISTS (SELECT FROM pg_database WHERE datname=current_database() AND oid=$($identity[1]))
    THEN RAISE EXCEPTION ''invalid routing schema rehearsal target''; END IF; END';
SET LOCAL ROLE v2_schema_owner;
$migration
"@
    Invoke-RoutingSQL "$transaction`nDO 'BEGIN RAISE EXCEPTION ''injected routing schema late failure''; END';`nCOMMIT;" 'P0001: injected routing schema late failure'
    if ((Invoke-RoutingSQL $catalog) -cne $baseline -or (Invoke-RoutingSQL $seedFingerprint) -cne $business) {
        throw 'The injected late failure changed existing schema, privileges or business rows.'
    }
    $locked = @'
set -eu
export PGPASSWORD=$(cat /routing-db/pg-password)
sql() { psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d __DATABASE__ "$@"; }
sql -c 'BEGIN; LOCK TABLE v2_routing.interactions IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep(5); ROLLBACK;' >/dev/null &
holder=$!
trap 'kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :' EXIT
count=0
until test "$(sql -c "SELECT EXISTS(SELECT FROM pg_locks WHERE relation='v2_routing.interactions'::regclass AND mode='AccessExclusiveLock' AND granted)")" = t; do
    count=$((count+1)); test "$count" -lt 25; sleep .1
done
if reply=$(printf %s __TRANSACTION__ | base64 -d | sql 2>&1); then exit 1; fi
printf '%s\n' "$reply" | grep -q '55P03:.*lock timeout' || { printf '%s\n' "$reply" >&2; exit 1; }
wait "$holder"
'@
    $payload = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes("$transaction`nCOMMIT;"))
    $locked.Replace('__DATABASE__',$database).Replace('__TRANSACTION__',$payload) |
        & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
    if ($LASTEXITCODE -ne 0 -or (Invoke-RoutingSQL $catalog) -cne $baseline -or (Invoke-RoutingSQL $seedFingerprint) -cne $business) {
        throw 'Contended routing DDL did not fail safely on the original schema and data.'
    }
    Invoke-RoutingSQL "$transaction`nCOMMIT;" | Out-Null
    $applied = Invoke-RoutingSQL $catalog
    if ($applied -ceq $baseline -or (Invoke-RoutingSQL $seedFingerprint) -cne $business) {
        throw 'Successful migration did not preserve the existing nonempty business rows.'
    }

    foreach ($suite in $suites) {
        $name = $suite.Name
        $binary = Join-Path $build $name
        $sha = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
        Push-Location $build
        try { Kube -n $namespace cp $name "postgres:/routing-db/$name" | Out-Null } finally { Pop-Location }
        Kube -n $namespace exec postgres '--' chmod 0550 "/routing-db/$name" | Out-Null
        $actual = Kube -n $namespace exec postgres '--' sha256sum "/routing-db/$name"
        if (($actual -split '\s+')[0] -cne $sha) { throw 'The disposable Go test binary SHA-256 changed.' }
        foreach ($pattern in $suite.Patterns) {
            $result = @(Kube -n $namespace exec postgres '--' /bin/sh -ec `
                'export V2_CALLBACK_OFFER_TEST_DSN=postgres://v2_bootstrap:$(cat /routing-db/pg-password)@127.0.0.1:5432/$1?sslmode=disable; export V2_VOICE_TEST_DSN=$V2_CALLBACK_OFFER_TEST_DSN; exec /routing-db/$2 -test.run ^$3$ -test.v -test.timeout 55s' `
                sh $database $name $pattern)
            $result | Write-Output
            if ($result -cnotcontains 'PASS' -or -not ($result -cmatch '^=== RUN\s+Test') -or $result -cmatch '(^--- SKIP:|^testing: warning: no tests to run)') {
                throw "The exact untagged integration suite did not run ($pattern)."
            }
        }
    }
    $direct = @'
BEGIN;
DO $$
DECLARE sample record;
BEGIN
    SELECT r.tenant_id,r.interaction_id,r.binding,r.agent_id,s.token_hash INTO STRICT sample
    FROM v2_voice.callback_reservations r JOIN v2_identity.tenants t ON t.id=r.tenant_id
    JOIN v2_identity.sessions s ON (s.tenant_id,s.user_id)=(r.tenant_id,r.agent_id)
    WHERE t.slug LIKE 'hqa-%' AND r.state='cancelled' AND s.expires_at>clock_timestamp() LIMIT 1;
    PERFORM set_config('app.current_tenant',sample.tenant_id::text,true),set_config('qa.task',sample.interaction_id::text,true),
        set_config('qa.binding',sample.binding::text,true),set_config('qa.agent',sample.agent_id::text,true),
        set_config('qa.session',encode(sample.token_hash,'hex'),true),set_config('qa.cutoff',(clock_timestamp()+interval '25 seconds')::text,true);
END; $$;
UPDATE v2_voice.bindings SET enabled=true,disabled_at=NULL,drained=false
WHERE generation=current_setting('qa.binding')::uuid AND tenant_id=current_setting('app.current_tenant')::uuid;
UPDATE v2_routing.agent_state SET available=true
WHERE agent_id=current_setting('qa.agent')::uuid AND tenant_id=current_setting('app.current_tenant')::uuid;
UPDATE v2_routing.interactions SET state='callback_offered',revision=revision+1,assigned_agent_id=current_setting('qa.agent')::uuid,
    offer_expires_at=current_setting('qa.cutoff')::timestamptz
WHERE id=current_setting('qa.task')::uuid AND tenant_id=current_setting('app.current_tenant')::uuid;
SET LOCAL ROLE v2_routing;
'@
    $unauthorizedWork = @'
UPDATE v2_routing.interactions SET state='callback_reserved',revision=revision+1,offer_expires_at=NULL
WHERE id=current_setting('qa.task')::uuid AND tenant_id=current_setting('app.current_tenant')::uuid;
'@
    $unauthorizedReservation = @'
INSERT INTO v2_voice.callback_reservations (tenant_id,interaction_id,binding,queue_id,agent_id,offer_revision,request_id,session_hash,deadline)
SELECT tenant_id,id,current_setting('qa.binding')::uuid,queue_id,assigned_agent_id,revision,gen_random_uuid(),
       decode(current_setting('qa.session'),'hex'),offer_expires_at __CUTOFF__
FROM v2_routing.interactions WHERE id=current_setting('qa.task')::uuid AND tenant_id=current_setting('app.current_tenant')::uuid;
'@
    Invoke-RoutingSQL "$direct`n$unauthorizedWork`nSET CONSTRAINTS ALL IMMEDIATE;`nCOMMIT;" '23514: callback task and live reservation disagree'
    Invoke-RoutingSQL "$direct`n$($unauthorizedReservation.Replace('__CUTOFF__',''))`nSET CONSTRAINTS ALL IMMEDIATE;`nCOMMIT;" '23514: callback task and live reservation disagree'
    Invoke-RoutingSQL "$direct`n$($unauthorizedReservation.Replace('__CUTOFF__',"+interval '1 second'"))`n$unauthorizedWork`nSET CONSTRAINTS ALL IMMEDIATE;`nCOMMIT;" `
        '23514: callback reservation did not retain the original offer and cutoff'
    Invoke-RoutingSQL @"
$direct
INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id)
SELECT tenant_id,id,revision+100,'interaction.callback_completed',assigned_agent_id
FROM v2_routing.interactions WHERE id=current_setting('qa.task')::uuid AND tenant_id=current_setting('app.current_tenant')::uuid;
COMMIT;
"@ '42501: callback delivery event is outside offer and reservation authority'
    Write-Output 'Direct routing writes could not reserve either half alone, change the offer cutoff, or forge callback completion.'
    if ((Invoke-RoutingSQL $catalog) -cne $applied -or (Invoke-RoutingSQL $seedFingerprint) -cne $business) {
        throw 'Routing qualification changed the original synthetic data or the reviewed catalog.'
    }
    Write-Output "Independent routing compatibility rehearsal passed for SHA-256 $MigrationSHA256. Existing work, session, parked Chat, and outbox survived lock contention, rollback, and ordinary routing tests."
} finally {
    if ($uid) {
        $object = (Kube get namespace $namespace -o json) | ConvertFrom-Json
        if ($object.metadata.uid -cne $uid -or $object.metadata.labels.'projectpoutine.qa/offer-schema' -cne $suffix) {
            throw 'Disposable routing namespace identity changed. Cleanup was refused.'
        }
        $delete = @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$uid}} | ConvertTo-Json -Compress
        $delete | & $kubectl @scope delete --raw "/api/v1/namespaces/$namespace" -f - | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Could not remove the exact disposable routing namespace.' }
        Kube wait --for=delete "namespace/$namespace" --timeout=65s | Out-Null
    }
    foreach ($name in $suites.Name) {
        if (Test-Path -LiteralPath (Join-Path $build $name)) { Remove-Item -LiteralPath (Join-Path $build $name) }
    }
    if ((Test-Path -LiteralPath $build) -and @(Get-ChildItem -LiteralPath $build -Force).Count -eq 0) { Remove-Item -LiteralPath $build }
    if ((Invoke-RoutingSQL $identitySQL -Source) -cne $sourceIdentity -or (Invoke-RoutingSQL $catalog -Source) -cne $sourceCatalog -or
        (Kube -n $installed get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $sourceUID) {
        throw 'Installed PostgreSQL identity, privileges or catalog changed during the rehearsal.'
    }
}
