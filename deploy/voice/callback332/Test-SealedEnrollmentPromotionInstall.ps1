[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $PreparationSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $PromotionSHA256
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
. (Join-Path $root 'deploy/local/CallbackSealedEnrollmentPromotionTransaction.ps1')
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'--request-timeout=35s')
$installed = 'projectpoutine-v2'
$suffix = [Guid]::NewGuid().ToString('N').Substring(0,12)
$namespace = "voice-enrollment-schema-$suffix"
$database = "ppv2_sealed_enrollment_qa_$suffix"
$image = 'docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$uid = ''

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped V2 sealed enrollment promotion rehearsal command failed.' }
}

function Invoke-EnrollmentPromotionSQL([string] $Statement, [string] $ExpectedError = '', [switch] $Maintenance) {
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
    if ($status -ne 0) { throw "Sealed EnrollmentPromotion Station scratch SQL failed: $body" }
    return $body
}

function Get-EnrollmentPromotionIdentity([string] $Namespace, [string] $Pod, [string] $Name) {
    Kube -n $Namespace exec $Pod '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d $Name -c `
        'SELECT (SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database())'
}

function Assert-EnrollmentPromotionDelta($Delta) {
    $tables = @('callback_enrollment_qa_authority','callback_enrollment_qa_receipts','callback_enrollment_qa_source_plans',
        'callback_enrollment_qa_promotions','callback_sealed_enrollment_promotion_install')
    $functions = @('preserve_callback_enrollment_qa','pilot_prepare_callback_station_enrollment',
        'pilot_lookup_callback_station_enrollment','pilot_promote_callback_station_enrollment','pilot_callback_browser_intent',
        'revoke_callback_enrollment_qa_promotion','preserve_callback_enrollment_qa_promoted_link')
    $local = 'v2_callback_enrollment_executor_local'
    $definer = 'v2_callback_enrollment_definer'
    $roles = @($local,$definer)
    $expectedACL = @{
        'schema/v2_voice' = @("$local=U","$definer=U")
        'schema/v2_identity' = @("$definer=U")
        'schema/v2_routing' = @("$definer=U")
        'function/v2_identity/lock_agent_session' = @("$definer=X")
        'function/v2_voice/callback_browser_intent' = @("$definer=X")
    }
    $groups = @(
        @{schema='v2_voice';table='bindings';columns=@('tenant_id','generation','queue_id','enabled','media_enabled','browser_enabled',
            'local_callback_offers','local_callback_reservations');privilege='r'},
        @{schema='v2_voice';table='bindings';columns=@('drained');privilege='rw'},
        @{schema='v2_voice';table='observations';columns=@('tenant_id','binding','queue_id','id','opened_at');privilege='r'},
        @{schema='v2_voice';table='observations';columns=@('retired_at');privilege='rw'},
        @{schema='v2_voice';table='callback_reservations';columns=@('tenant_id','attempt_id','interaction_id','binding','queue_id','agent_id',
            'session_hash','offer_revision','deadline','request_id');privilege='r'},
        @{schema='v2_voice';table='callback_reservations';columns=@('state');privilege='rw'},
        @{schema='v2_voice';table='callback_station_claims';columns=@('tenant_id','attempt_id');privilege='r'},
        @{schema='v2_voice';table='callback_requests';columns=@('tenant_id','id','binding','queue_id','callback_task','source_task','call_id',
            'recipient_kind','inbound_ended_at');privilege='r'},
        @{schema='v2_routing';table='interactions';columns=@('tenant_id','id','queue_id','state','revision','assigned_agent_id','work_kind',
            'callback_source_id','external_id');privilege='r'},
        @{schema='v2_routing';table='queue_members';columns=@('tenant_id','queue_id','agent_id');privilege='r'},
        @{schema='v2_routing';table='agent_state';columns=@('tenant_id','agent_id','available');privilege='r'},
        @{schema='v2_voice';table='callback_browser_link_epochs';columns=@('tenant_id','epoch','control_role_oid');privilege='r'},
        @{schema='v2_voice';table='callback_station_runtimes';columns=@('tenant_id','runtime_id','binding','queue_id','adapter_boot','switch_core',
            'observation_id');privilege='ar'},
        @{schema='v2_voice';table='callback_station_runtimes';columns=@('retired_at');privilege='rw'},
        @{schema='v2_voice';table='callback_station_runtimes';columns=@('drained_at');privilege='r'},
        @{schema='v2_voice';table='callback_station_runtimes';columns=@('opened_at');privilege='a'},
        @{schema='v2_voice';table='callback_station_service_intents';columns=@('tenant_id','attempt_id','runtime_id','request_id','token_digest',
            'enabled','evidence_version','claim_mode');privilege='a'},
        @{schema='v2_voice';table='callback_browser_station_links';columns=@('tenant_id','attempt_id','runtime_id','not_before','not_after');
            privilege='ar'},
        @{schema='v2_voice';table='callback_browser_station_links';columns=@('enabled');privilege='arw'},
        @{schema='v2_voice';table='callback_browser_station_links';columns=@('adapter_grant_id','adapter_boot','leaf_fingerprint');privilege='a'}
    )
    foreach ($group in $groups) {
        foreach ($column in $group.columns) {
            $expectedACL["column/$($group.schema)/$($group.table)/$column"] = @("$definer=$($group.privilege)")
        }
    }
    $before = @{}
    $after = @{}
    $rolesSeen = @()
    $tablesSeen = @()
    $functionsSeen = @()
    $policies = @('observations/enrollment_qa_read','observations/enrollment_qa_lock','callback_reservations/enrollment_qa_read',
        'callback_reservations/enrollment_qa_lock','callback_requests/enrollment_qa_read','callback_station_claims/enrollment_qa_read',
        'callback_station_runtimes/enrollment_promotion_read','callback_station_runtimes/enrollment_promotion_insert',
        'callback_station_runtimes/enrollment_promotion_runtime_lock','callback_browser_link_epochs/enrollment_promotion_read',
        'callback_browser_station_links/enrollment_promotion_read','callback_browser_station_links/enrollment_promotion_insert',
        'callback_browser_station_links/enrollment_promotion_disable_link','callback_station_service_intents/enrollment_promotion_insert')
    $policiesSeen = @()
    $guardSeen = $false
    foreach ($diff in $Delta) {
        $item = $diff.InputObject | ConvertFrom-Json
        $addition = $diff.SideIndicator -ceq '=>'
        if ($addition -and $item[0] -ceq 'role' -and $item[1] -cin $roles) {
            $rolesSeen += $item[1]
            continue
        }
        $voice = $item[1] -ceq 'v2_voice'
        if ($addition -and $voice -and $item[0] -ceq 'function' -and $item[2] -cin $functions) {
            $functionsSeen += $item[2]
            continue
        }
        if ($addition -and $voice -and $item[0] -cin @('relation','column','trigger','constraint','policy','index') -and
            (($item[2] -creplace '^v2_voice\.','') -cin $tables)) {
            if ($item[0] -ceq 'relation') { $tablesSeen += $item[2] }
            continue
        }
        if ($addition -and $voice -and $item[0] -ceq 'relation' -and $item[3] -ceq 'i' -and
            ($item[8] -creplace '^v2_voice\.','') -cin $tables) { continue }
        if ($addition -and $voice -and $item[0] -ceq 'policy' -and "$($item[2])/$($item[3])" -cin $policies) {
            $policiesSeen += "$($item[2])/$($item[3])"
            continue
        }
        if ($addition -and $voice -and $item[0] -ceq 'trigger' -and $item[2] -ceq 'callback_browser_station_links' -and
            $item[4] -cmatch '^CREATE TRIGGER preserve_callback_enrollment_promoted_link BEFORE UPDATE ') {
            $guardSeen = $true
            continue
        }
        $key = if ($item[0] -ceq 'schema') { "schema/$($item[1])" } elseif ($item[0] -ceq 'column') {
            "column/$($item[1])/$($item[2])/$($item[3])"
        } elseif ($item[0] -ceq 'function') {
            "function/$($item[1])/$($item[2])"
        }
        if (!$key -or !$expectedACL.ContainsKey($key)) { throw "Unexpected catalog change: $($diff.InputObject)" }
        if ($addition) { $after[$key] = $item } else { $before[$key] = $item }
    }
    if ($rolesSeen.Count -ne $roles.Count -or $tablesSeen.Count -ne $tables.Count -or $functionsSeen.Count -ne $functions.Count -or
        $policiesSeen.Count -ne $policies.Count -or !$guardSeen -or $before.Count -ne $expectedACL.Count -or
        $after.Count -ne $expectedACL.Count) { throw 'The enrollment promotion catalog additions were incomplete.' }
    foreach ($key in $expectedACL.Keys) {
        $index = if ($key.StartsWith('schema/')) { 3 } elseif ($key.StartsWith('function/')) { 5 } else { 6 }
        $oldACL = @($before[$key][$index] | Where-Object { $_ })
        $newACL = @($after[$key][$index] | Where-Object { $_ })
        $before[$key][$index] = $null
        $after[$key][$index] = $null
        $added = @($newACL | Where-Object { $_ -cnotin $oldACL } | ForEach-Object { ($_ -split '/')[0] })
        if (($oldACL | Where-Object { $_ -cnotin $newACL }) -or
            ($before[$key] | ConvertTo-Json -Compress) -cne ($after[$key] | ConvertTo-Json -Compress) -or
            (($added | Sort-Object) -join '|') -cne (($expectedACL[$key] | Sort-Object) -join '|')) {
            throw "Unexpected ACL or definition change for $key."
        }
    }
}

$catalog = @'
WITH items AS (
    SELECT jsonb_build_array('relation',nspname,relname,relkind,pg_get_userbyid(relowner),relacl,relrowsecurity,
        relforcerowsecurity,i.indrelid::regclass::text)::text AS item
    FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
    LEFT JOIN pg_index i ON i.indexrelid=c.oid WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('schema',nspname,pg_get_userbyid(nspowner),nspacl)::text
    FROM pg_namespace WHERE nspname LIKE 'v2\_%'
    UNION ALL SELECT jsonb_build_array('column',nspname,relname,attname,format_type(atttypid,atttypmod),attnotnull,
        attacl,pg_get_expr(adbin,adrelid))::text
    FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid JOIN pg_namespace n ON n.oid=c.relnamespace
    LEFT JOIN pg_attrdef d ON (d.adrelid,d.adnum)=(a.attrelid,a.attnum)
    WHERE nspname LIKE 'v2\_%' AND c.relkind NOT IN ('i','I') AND attnum>0 AND NOT attisdropped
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
    UNION ALL SELECT jsonb_build_array('role',rolname,rolcanlogin,rolinherit,rolsuper,rolcreatedb,rolcreaterole,rolreplication,rolbypassrls,rolpassword IS NULL)::text
    FROM pg_authid WHERE rolname LIKE 'v2\_%' AND rolname<>'v2_bootstrap'
    UNION ALL SELECT jsonb_build_array('membership', r.rolname, m.rolname, a.admin_option,a.inherit_option,a.set_option)::text
    FROM pg_auth_members a JOIN pg_roles r ON r.oid=a.roleid JOIN pg_roles m ON m.oid=a.member
    WHERE r.rolname LIKE 'v2\_%' OR m.rolname LIKE 'v2\_%'
)
SELECT item FROM items ORDER BY item;
'@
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
$sourceIdentity = Get-EnrollmentPromotionIdentity $installed 'postgres-0' 'poutine_v2'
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
    ($sourceRoles -cmatch 'v2_callback_enrollment_(executor_(qa|local)|definer) ')) {
    throw 'Installed nonsecret role shape is outside the reviewed post-B baseline.'
}
$dump = @(Kube -n $installed exec postgres-0 '--' pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2)
if (!$dump -or ($dump -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE |\\(?!restrict |unrestrict ))')) {
    throw 'Installed schema dump contained an unexpected command.'
}

try {
    $definition = @{apiVersion='v1';kind='Namespace';metadata=@{name=$namespace;labels=@{'projectpoutine.qa/sealed-enrollment'=$suffix}}}
    $created = ($definition | ConvertTo-Json -Depth 8 -Compress | & $kubectl @scope create -f - -o json) | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0 -or $created.metadata.name -cne $namespace -or $created.metadata.labels.'projectpoutine.qa/sealed-enrollment' -cne $suffix -or
        $created.metadata.uid -cnotmatch '^[0-9a-f-]{36}$') { throw 'Could not create exact disposable enrollment namespace.' }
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
    if ($LASTEXITCODE -ne 0) { throw 'Could not start independent disposable enrollment PostgreSQL.' }
    Kube -n $namespace wait --for=condition=Ready pod/postgres --timeout=40s | Out-Null
    $actualPod = (Kube -n $namespace get pod postgres -o json) | ConvertFrom-Json
    $runtimeImage = $image.Replace(':16.16-bookworm@','@')
    if (@($actualPod.status.containerStatuses).Count -ne 1 -or $actualPod.spec.containers[0].image -cne $image -or
        $actualPod.status.containerStatuses[0].imageID -cne $runtimeImage -or
        $actualPod.metadata.uid -ceq $postgresUid) { throw 'Independent PostgreSQL pod identity or image differed.' }
    Invoke-EnrollmentPromotionSQL ($sourceRoles -join "`n") -Maintenance | Out-Null
    Invoke-EnrollmentPromotionSQL "CREATE DATABASE $database OWNER v2_bootstrap;" -Maintenance | Out-Null
    Invoke-EnrollmentPromotionSQL "GRANT CREATE ON DATABASE $database TO v2_schema_owner;" -Maintenance | Out-Null
    $identity = (Invoke-EnrollmentPromotionSQL 'SELECT (SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database());') -split '\|'
    if ($identity.Count -ne 2 -or $identity[0] -ceq ($sourceIdentity -split '\|')[0]) { throw 'The release rehearsal server is not independent.' }
    Invoke-EnrollmentPromotionSQL ("BEGIN;`n" + ($dump -join "`n") + "`nCOMMIT;") | Out-Null
    $receiptSource = @'
SELECT format('INSERT INTO v2_routing.callback_offer_reservation_install (version,wrapper_sha256,module_sha256,catalog_sha256) VALUES (1,%L,%L,%L);',
    wrapper_sha256,module_sha256,catalog_sha256)
FROM v2_routing.callback_offer_reservation_install WHERE version=1;
'@
    $routingReceipt = @($receiptSource | & $kubectl @scope -n $installed exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2)
    if ($LASTEXITCODE -ne 0 -or $routingReceipt.Count -ne 1 -or
        $routingReceipt[0] -cnotmatch "^INSERT INTO v2_routing.callback_offer_reservation_install \(version,wrapper_sha256,module_sha256,catalog_sha256\) VALUES \(1,'[a-f0-9]{64}','[a-f0-9]{64}','[a-f0-9]{64}'\);$") {
        throw 'Installed routing receipt was outside the exact shape.'
    }
    Invoke-EnrollmentPromotionSQL $routingReceipt[0] | Out-Null
    Invoke-EnrollmentPromotionSQL @'
BEGIN;
INSERT INTO v2_voice.callback_base_compatibility_install(version,sha256)
    VALUES (1,'aad96a17a972804f636bf194b1e51c51aa2c4c7ed842ad0bc7c60fc8e362020d');
INSERT INTO v2_voice.callback_sealed_station_install(version,wrapper_sha256,module_sha256)
    VALUES (1,'b96b856e6e592a55b3b17822ea3d74013089572d7d0045b8ce0bd93e95a37783',
        'bffebc2d71dce14124c1c18e51f5218b5a4777fbf35e6c575aec5bb0e2816b8d');
INSERT INTO v2_voice.callback_sealed_browser_station_install(version,wrapper_sha256,intent_sha256,link_sha256) VALUES
    (1,'f260dc097bdfa1d64fcf48a870dc07ef05e1037cdeee5e319ae5062fc5f81e96',
        'fb1564d749150db673eb0df78188e12e32a87a6114566f942dcf036c57fe4720',
        '91dc45372036719199e4a12ea7436e0b517f8b09dabd0097efdd34c36e6c7ace');
INSERT INTO v2_voice.callback_sealed_recipient_custody_install(version,wrapper_sha256,recipient_sha256,custody_sha256) VALUES
    (1,'2ccf6b50225fb870a0dce4d12084190afe1834fbfd2c12d61272484947a68170',
        'ac7f36c7c1f99b7702062d1d44d0085569dc7809137516fe5dd1fb0610026d1c',
        'bfecc05c52f9e01b32b69dc62efcf03014a1913eb5877083643670aa7479ba65');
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
    $baseline = Invoke-EnrollmentPromotionSQL $catalog
    $business = Invoke-EnrollmentPromotionSQL $rows
    $arguments = @{Root=$root;Database=$database;DatabaseOID=$identity[1];SystemIdentifier=$identity[0];
        WrapperSHA256=$WrapperSHA256;PreparationSHA256=$PreparationSHA256;PromotionSHA256=$PromotionSHA256}
    $transaction = Get-SealedEnrollmentPromotionTransaction @arguments
    Invoke-EnrollmentPromotionSQL (Get-SealedEnrollmentPromotionTransaction @arguments -InjectLateFailure) 'P0001: injected sealed enrollment promotion late failure'
    if ((Invoke-EnrollmentPromotionSQL $catalog) -cne $baseline -or (Invoke-EnrollmentPromotionSQL $rows) -cne $business) {
        throw 'The late error changed the original catalog, two global roles or synthetic business rows.'
    }
    Write-Output 'A late failure rolled back the complete enrollment promotion schema and both new roles.'

    $locked = @'
set -eu
export PGPASSWORD="$(cat /station-db/pg-password)"
sql() { psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d __DATABASE__ "$@"; }
sql -c 'BEGIN; LOCK TABLE v2_voice.callback_browser_station_links IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep(6); ROLLBACK;' >/dev/null &
holder=$!
trap 'kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :' EXIT
count=0
until test "$(sql -c "SELECT EXISTS(SELECT FROM pg_locks WHERE relation='v2_voice.callback_browser_station_links'::regclass AND mode='AccessExclusiveLock' AND granted)")" = t; do
    count=$((count+1))
    test "$count" -lt 25
    sleep .1
done
if reply=$(printf %s __TRANSACTION__ | base64 -d | sql 2>&1); then exit 1; fi
printf '%s\n' "$reply" | grep -q '55P03:.*could not obtain lock' || { printf '%s\n' "$reply" >&2; exit 1; }
wait "$holder"
'@
    $payload = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($transaction))
    $locked.Replace('__DATABASE__',$database).Replace('__TRANSACTION__',$payload).Replace("`r`n","`n") |
        & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
    if ($LASTEXITCODE -ne 0 -or (Invoke-EnrollmentPromotionSQL $catalog) -cne $baseline -or (Invoke-EnrollmentPromotionSQL $rows) -cne $business) {
        throw 'A held Browser link table lock did not refuse the release while preserving its preimage.'
    }
    Invoke-EnrollmentPromotionSQL $transaction | Out-Null
    $sealed = Invoke-EnrollmentPromotionSQL $catalog
    $delta = @(
        Compare-Object -ReferenceObject ($baseline -split "`n") -DifferenceObject ($sealed -split "`n") -CaseSensitive
    )
    Assert-EnrollmentPromotionDelta $delta
    $receipt = Invoke-EnrollmentPromotionSQL (Get-SealedEnrollmentPromotionReadback $transaction)
    if ($receipt -cne "$WrapperSHA256|$PreparationSHA256|$PromotionSHA256") { throw 'Fresh connection could not verify the full receipt.' }
    Invoke-EnrollmentPromotionSQL @'
SET ROLE v2_routing;
SELECT v2_voice.pilot_callback_browser_intent(NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL);
'@ '42501: permission denied for function'
    Invoke-EnrollmentPromotionSQL @'
SET ROLE v2_routing;
SELECT v2_voice.callback_browser_intent(NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL,NULL);
'@ '42501: permission denied for function'
    $empty = Invoke-EnrollmentPromotionSQL @'
SET SESSION AUTHORIZATION v2_callback_enrollment_executor_local;
SELECT count(*) FROM v2_voice.pilot_lookup_callback_station_enrollment(sha256('not-enrolled'::bytea),
    '20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000010',
    '20000000-0000-4000-8000-000000000011','20000000-0000-4000-8000-000000000012','20000000-0000-4000-8000-000000000013');
'@
    if ($empty -cne '0') { throw 'The exact local executor unexpectedly resolved an unenrolled attempt.' }
    Invoke-EnrollmentPromotionSQL $transaction | Out-Null
    if ($sealed -ceq $baseline -or (Invoke-EnrollmentPromotionSQL $catalog) -cne $sealed -or (Invoke-EnrollmentPromotionSQL $rows) -cne $business) {
        throw 'Apply or no-op replay changed protected business rows or the sealed catalog.'
    }
    Write-Output "Sealed enrollment promotion verified on an independent post-custody server. Wrapper $WrapperSHA256 preparation $PreparationSHA256 promotion $PromotionSHA256."
    Write-Output 'Browser link lock refusal, two-role rollback, exact catalog delta, fresh receipt, routing denials, empty authority and protected business rows passed.'
} finally {
    if ($uid) {
        $object = (Kube get namespace $namespace -o json) | ConvertFrom-Json
        if ($object.metadata.uid -cne $uid -or $object.metadata.labels.'projectpoutine.qa/sealed-enrollment' -cne $suffix) {
            throw 'Disposable namespace identity changed. Cleanup was refused.'
        }
        $delete = @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$uid}} | ConvertTo-Json -Compress
        $delete | & $kubectl @scope delete --raw "/api/v1/namespaces/$namespace" -f - | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Could not remove the exact disposable namespace.' }
        Kube wait --for=delete "namespace/$namespace" --timeout=65s | Out-Null
    }
    if ((Get-EnrollmentPromotionIdentity $installed 'postgres-0' 'poutine_v2') -cne $sourceIdentity -or
        (Kube -n $installed get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUid) {
        throw 'Installed PostgreSQL identity changed during the independent release rehearsal.'
    }
}
