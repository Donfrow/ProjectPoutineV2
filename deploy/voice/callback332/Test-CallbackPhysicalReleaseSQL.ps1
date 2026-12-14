[CmdletBinding()]
param(
    [switch] $EndReadiness, [switch] $ReceiverReadiness, [switch] $BrowserBindingEpoch, [switch] $BrowserBindingRelease,
    [scriptblock] $ComposedBrowserBind
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
. (Join-Path $root 'deploy/local/CallbackSealedRecipientCustodyTransaction.ps1')
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'--request-timeout=35s')
$installed = 'projectpoutine-v2'
$suffix = [Guid]::NewGuid().ToString('N').Substring(0,12)
$namespace = if ($ComposedBrowserBind) { "voice-bind-qa-$suffix" } else { "voice-physical-schema-$suffix" }
$database = "poutine_v2"
$image = 'docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$uid = ''

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped V2 sealed physical release rehearsal command failed.' }
}

function Get-PhysicalBytesDigest([byte[]] $Bytes) {
    $hasher = [Security.Cryptography.SHA256]::Create()
    try { return ([BitConverter]::ToString($hasher.ComputeHash($Bytes))).Replace('-','').ToLowerInvariant() }
    finally { $hasher.Dispose() }
}

function Set-PhysicalSQLFile([string] $Statement) {
    $bytes = [Text.Encoding]::UTF8.GetBytes($Statement)
    $expected = Get-PhysicalBytesDigest $bytes
    $transfer = "umask 077; tr -d '\015\012' | base64 -d > /station-db/qualification.sql; sha256sum /station-db/qualification.sql | cut -d ' ' -f1"
    $actual = [Convert]::ToBase64String($bytes) | & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec $transfer
    if ($LASTEXITCODE -ne 0 -or $actual -cne $expected) {
        throw 'Could not stage the exact transaction bytes on the independent PostgreSQL server.'
    }
}

function Invoke-PhysicalSQL([string] $Statement, [string] $ExpectedError = '', [switch] $Maintenance) {
    $target = if ($Maintenance) { 'postgres' } else { $database }
    $saved = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $arguments = @('-XqAt','-w','-v','ON_ERROR_STOP=1','-v','VERBOSITY=verbose','-U','v2_bootstrap','-d',$target)
        if ($Statement.Length -gt 60000) {
            # The first failing SQL statement can close psql before it reads its stdin.
            Set-PhysicalSQLFile $Statement
            $reply = @(& $kubectl @scope -n $namespace exec postgres '--' /bin/sh -ec `
                'export PGPASSWORD=$(cat /station-db/pg-password); exec psql "$@"' sh @arguments '-f' '/station-db/qualification.sql' 2>&1)
        } else {
            $reply = @($Statement | & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec `
                'export PGPASSWORD=$(cat /station-db/pg-password); exec psql "$@"' sh @arguments 2>&1)
        }
        $status = $LASTEXITCODE
    } finally { $ErrorActionPreference = $saved }
    $body = ($reply -join "`n").Trim()
    if ($ExpectedError) {
        if ($status -eq 0 -or $body -notmatch $ExpectedError) { throw "Expected scratch SQL refusal failed: $body" }
        return
    }
    if ($status -ne 0) { throw "Sealed physical release scratch SQL failed: $body" }
    return $body
}

function Get-PhysicalIdentity([string] $Namespace, [string] $Pod, [string] $Name) {
    Kube -n $Namespace exec $Pod '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d $Name -c `
        'SELECT (SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database())'
}

function Get-InstalledPhysicalCatalog {
    $statement = "BEGIN READ ONLY; SET LOCAL lock_timeout='500ms'; SET LOCAL statement_timeout='5s';`n$catalog`nROLLBACK;"
    $digest = $statement | & $kubectl @scope -n $installed exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
    if ($LASTEXITCODE -ne 0 -or $digest -cnotmatch '^[a-f0-9]{64}$') {
        throw 'The installed catalog could not be fingerprinted read-only.'
    }
    return $digest
}

function Get-ComposedInstalledReceipt {
    $statement = @'
BEGIN READ ONLY;
SET LOCAL statement_timeout='5s';
SELECT concat_ws('|',m.wrapper_sha256,m.inputs_sha256,m.catalog_sha256)
FROM v2_voice.callback_sealed_physical_install m
WHERE m.version=1
    AND m.wrapper_sha256='4b4b5cf26be7249c91e7843e157daeb8305eedefb991959abd4950f6b0e0e0e4'
    AND m.inputs_sha256='18007f018ccbaa077fe5091cbbd81ce374b0889ce25f463bbfe1b6f0fdaf20c4'
    AND (SELECT count(*) FROM v2_voice.bindings
        WHERE enabled OR NOT drained OR disabled_at IS NULL OR local_callback_offers OR local_callback_reservations)=1
    AND EXISTS (SELECT FROM v2_voice.bindings b JOIN v2_identity.tenants t ON t.id=b.tenant_id
        WHERE (b.tenant_id,b.queue_id,b.generation)=('f5bbc6f9-e004-477e-8953-0788632f00cc',
            '8583d7d5-420e-4197-bc1e-b9dedc099f26','1a53a236-fce9-4d4c-a41f-c4651cf9450d')
        AND t.slug ~ '^callback332-[0-9a-f]{20}$'
        AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled
        AND b.local_callback_offers AND b.local_callback_reservations)
    AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
    AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
    AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_operator_plans)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled);
ROLLBACK;
'@
    $receipt = $statement | & $kubectl @scope -n $installed exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
    if ($LASTEXITCODE -ne 0 -or $receipt -cnotmatch '^[a-f0-9]{64}\|[a-f0-9]{64}\|[a-f0-9]{64}$') {
        throw 'Expected the exact installed receipt and an idle synthetic callback binding.'
    }
    return $receipt
}

function Test-PhysicalReceiverReadiness([string] $PhysicalReceipt, [string] $EnrollmentReceipt) {
    $chunks = $PhysicalReceipt -split '\|'
    $enrollmentChunks = if ($EnrollmentReceipt) { $EnrollmentReceipt -split '\|' } else { @('','','') }
    if ($chunks.Count -ne 3 -or @($chunks -cnotmatch '^[a-f0-9]{64}$').Count -or
        ($EnrollmentReceipt -and ($enrollmentChunks.Count -ne 3 -or @($enrollmentChunks -cnotmatch '^[a-f0-9]{64}$').Count))) {
        throw 'The receiver probes require exact verified receipts from the independent PostgreSQL clone.'
    }
    $modules = @(@{Name='end'; SHA='0c5f54ccd19832ff9e91be18c7dcfa5f28b5fdf50a60635437b0a856f0ab25dc'})
    if ($EnrollmentReceipt) {
        $modules += @(
            @{Name='terminal'; SHA='cfc83c313991f32d55094d2c9856d474ef089cf3dab07005d70f0a6876838674'},
            @{Name='enrollment'; SHA='95f4976d304881d71e89a4ec4462c3707b169443db40312d29c1cc400d71ea69'}
        )
    }
    $readinessSQL = foreach ($module in $modules) {
        $path = Join-Path $root "internal/voice/callback_local_$($module.Name)_receiver_readiness.sql"
        $bytes = [IO.File]::ReadAllBytes($path)
        if ((Get-PhysicalBytesDigest $bytes) -cne $module.SHA) {
            throw "The $($module.Name) readiness module does not match the separately reviewed file."
        }
        [Text.Encoding]::UTF8.GetString($bytes)
    }
    Invoke-PhysicalSQL ("BEGIN; SET LOCAL lock_timeout='500ms'; SET LOCAL statement_timeout='5s';`n" +
        ($readinessSQL -join "`n") + "`nCOMMIT;") | Out-Null
    $actor = @'
set -eu
owner() { PGPASSWORD="$(cat /station-db/pg-password)" psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d poutine_v2 "$@"; }
worker() { PGPASSWORD="$worker_password" psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U "$role" -d poutine_v2 "$@"; }
reseal() {
    case "$role" in
        v2_routing) owner -c 'ALTER ROLE v2_routing PASSWORD NULL;' >/dev/null ;;
        v2_callback_*_local) owner -c "ALTER ROLE $role NOLOGIN PASSWORD NULL;" >/dev/null ;;
    esac
}

expect_denial() {
    reason=$1
    shift
    if reply=$("$@" 2>&1); then
        printf 'Unexpected success for %s on %s\n' "$role" "$reason" >&2
        exit 1
    fi
    if ! printf '%s\n' "$reply" | grep -q "42501: permission denied for $reason"; then
        printf 'Expected privilege refusal for %s on %s\n' "$role" "$reason" >&2
        exit 1
    fi
}
role=''
trap reseal EXIT
physical_args="'__WRAPPER__','__INPUTS__'"
enrollment_args="'__ENROLLMENT_WRAPPER__','__PREPARATION__','__PROMOTION__'"
receivers=end
if test '__ALL_RECEIVERS__' = yes; then receivers='end terminal-report terminal-wrap enrollment'; fi
for receiver in $receivers; do
    case "$receiver" in
        end) role=v2_callback_physical_end_worker_local; kind=end ;;
        terminal-report) role=v2_callback_physical_terminal_report_runtime_local; kind=terminal ;;
        terminal-wrap) role=v2_callback_physical_terminal_wrap_runtime_local; kind=terminal ;;
        enrollment) role=v2_callback_enrollment_executor_local; kind=enrollment ;;
    esac
    worker_password=$(od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n')
    test "${#worker_password}" = 64
    printf "ALTER ROLE %s LOGIN PASSWORD '%s';\n" "$role" "$worker_password" | owner
    probe="v2_voice.callback_local_${kind}_receiver_ready"
    if test "$kind" = enrollment; then
        matched=$(worker -c "SELECT session_user='$role', $probe($enrollment_args),
            $probe(repeat('0',64),'__PREPARATION__','__PROMOTION__'),
            $probe('__ENROLLMENT_WRAPPER__',repeat('0',64),'__PROMOTION__'),
            $probe('__ENROLLMENT_WRAPPER__','__PREPARATION__',repeat('0',64));")
        test "$matched" = 't|t|f|f|f'
    else
        matched=$(worker -c "SELECT session_user='$role', $probe($physical_args),
            $probe(repeat('0',64),'__INPUTS__'), $probe('__WRAPPER__',repeat('0',64));")
        test "$matched" = 't|t|f|f'
    fi
    expect_denial 'table callback_sealed_physical_install' worker -c 'SELECT count(*) FROM v2_voice.callback_sealed_physical_install;'
    expect_denial 'table callback_sealed_enrollment_promotion_install' worker -c 'SELECT count(*) FROM v2_voice.callback_sealed_enrollment_promotion_install;'
    if test '__ALL_RECEIVERS__' = yes; then
        for other in end terminal enrollment; do
            if test "$other" = "$kind"; then continue; fi
            args=$physical_args
            if test "$other" = enrollment; then args=$enrollment_args; fi
            other_probe="callback_local_${other}_receiver_ready"
            expect_denial "function $other_probe" worker -c "SELECT v2_voice.$other_probe($args);"
        done
    fi
    reseal
    printf 'Receiver %s verified exact hashes, rejected changed hashes and unauthorized reads, and resealed.\n' "$receiver"
    role=''
done
probes=end
if test '__ALL_RECEIVERS__' = yes; then probes='end terminal enrollment'; fi
test "$(owner -c "SELECT rolcanlogin AND rolpassword IS NULL FROM pg_authid WHERE rolname='v2_routing';")" = t
role=v2_routing
worker_password=$(od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n')
test "${#worker_password}" = 64
printf "ALTER ROLE v2_routing PASSWORD '%s';\n" "$worker_password" | owner
test "$(worker -c "SELECT session_user='v2_routing';")" = t
for kind in $probes; do
    args=$physical_args
    if test "$kind" = enrollment; then args=$enrollment_args; fi
    probe="callback_local_${kind}_receiver_ready"
    expect_denial "function $probe" worker -c "SELECT v2_voice.$probe($args);"
done
reseal
role=''
trap - EXIT
'@
    $mode = if ($EnrollmentReceipt) { 'yes' } else { 'no' }
    $actor.Replace('__WRAPPER__',$chunks[0]).Replace('__INPUTS__',$chunks[1]).
        Replace('__ENROLLMENT_WRAPPER__',$enrollmentChunks[0]).Replace('__PREPARATION__',$enrollmentChunks[1]).
        Replace('__PROMOTION__',$enrollmentChunks[2]).Replace('__ALL_RECEIVERS__',$mode).Replace("`r`n","`n") |
        & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
    if ($LASTEXITCODE -ne 0) { throw 'Disposable readiness authentication or access check failed.' }
    $sealed = Invoke-PhysicalSQL @'
SELECT count(*)=4 AND bool_and(NOT rolcanlogin AND rolpassword IS NULL AND NOT
    (rolinherit OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls))
FROM pg_authid WHERE rolname IN ('v2_callback_physical_end_worker_local','v2_callback_physical_terminal_report_runtime_local',
    'v2_callback_physical_terminal_wrap_runtime_local','v2_callback_enrollment_executor_local');
'@
    if ($sealed -cne 't') { throw 'The scratch readiness actors were not resealed.' }
    foreach ($module in $modules) { Write-Output "Readiness SQL $($module.Name) SHA-256 $($module.SHA)." }
    Write-Output 'Separate readiness passed on the independent clone. Routing could not execute any probe.'
}

function Test-PhysicalBrowserBindingEpoch {
    $path = Join-Path $root 'internal/voice/callback_local_browser_binding_epoch.sql'
    $expectedSHA = '80fea577c308d93fcdd13ad5c39becca6dedc8f7dae468d8f9dd412653c56c4d'
    $bytes = [IO.File]::ReadAllBytes($path)
    if ((Get-PhysicalBytesDigest $bytes) -cne $expectedSHA) {
        throw 'The Browser binding epoch module does not match the reviewed source.'
    }
    Invoke-PhysicalSQL ("BEGIN; SET LOCAL lock_timeout='500ms'; SET LOCAL statement_timeout='5s';`n" +
        [Text.Encoding]::UTF8.GetString($bytes) + "`nCOMMIT;") | Out-Null
    $probe = @'
set -eu
owner() { PGPASSWORD="$(cat /station-db/pg-password)" psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d poutine_v2 "$@"; }
control() { PGPASSWORD="$control_password" psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_callback_browser_link_control -d poutine_v2 "$@"; }
reseal() { owner -c 'ALTER ROLE v2_callback_browser_link_control NOLOGIN PASSWORD NULL;' >/dev/null; }
tenant=20000000-0000-4000-8000-000000000001
agent=20000000-0000-4000-8000-000000000002
queue=20000000-0000-4000-8000-000000000003
binding=20100000-0000-4000-8000-000000000001
observation=20100000-0000-4000-8000-000000000002
workflow=20100000-0000-4000-8000-000000000003
source=20100000-0000-4000-8000-000000000004
callback=20100000-0000-4000-8000-000000000005
request=20100000-0000-4000-8000-000000000006
runtime=20100000-0000-4000-8000-000000000007
attempt=20100000-0000-4000-8000-000000000008
generation=20100000-0000-4000-8000-000000000009
boot=20100000-0000-4000-8000-00000000000a
core=20100000-0000-4000-8000-00000000000b
wrong_generation=20100000-0000-4000-8000-00000000000c
owner -v tenant="$tenant" -v agent="$agent" -v queue="$queue" -v binding="$binding" +    -v observation="$observation" -v workflow="$workflow" -v source="$source" -v callback="$callback" +    -v request="$request" -v runtime="$runtime" -v attempt="$attempt" -v boot="$boot" -v core="$core" <<'SQL'
BEGIN;
INSERT INTO v2_voice.bindings (tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled)
VALUES (:'tenant',:'queue',:'binding',true,true,true);
INSERT INTO v2_workflow.workflows (tenant_id,id,name,channel,role,head,active)
VALUES (:'tenant',:'workflow','Scratch Browser epoch','voice','standard',1,1);
INSERT INTO v2_workflow.revisions (tenant_id,workflow_id,number,digest,snapshot,author_id)
VALUES (:'tenant',:'workflow',1,repeat('a',64),'{"channel":"voice"}'::bytea,:'agent');
INSERT INTO v2_workflow.publications (tenant_id,workflow_id,number,previous,author_id)
VALUES (:'tenant',:'workflow',1,0,:'agent');
INSERT INTO v2_voice.workflow_bindings (tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled)
VALUES (:'tenant',:'binding',:'queue',:'workflow',1,repeat('a',64),'{"channel":"voice"}'::bytea,true,true);
INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at)
VALUES (:'tenant',:'binding',:'queue',:'observation',clock_timestamp()-interval '1 minute');
INSERT INTO v2_voice.calls (tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
VALUES (:'tenant',:'binding',:'queue',:'observation',:'observation','parked',
    transaction_timestamp()+interval '1 minute',:'core',gen_random_uuid());
INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,enqueued_at,voice_deadline)
VALUES (:'tenant',:'queue',:'source','voice:'||:'observation','Local voice call','callback_converted',
    clock_timestamp()-interval '1 minute',transaction_timestamp()+interval '1 minute');
INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,work_kind,callback_source_id,enqueued_at)
SELECT tenant_id,queue_id,:'callback','callback:'||:'request','Local queue callback','callback_waiting','callback',id,enqueued_at
FROM v2_routing.interactions WHERE (tenant_id,id)=(:'tenant',:'source');
INSERT INTO v2_voice.callback_requests (tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at)
VALUES (:'tenant',:'request',:'observation',:'binding',:'queue',:'source',:'callback','local_fixture',
    clock_timestamp()-interval '40 seconds',clock_timestamp()-interval '20 seconds');
UPDATE v2_voice.calls SET state='closed',closed_at=clock_timestamp(),outcome='caller_hangup',
    switched_end_at=clock_timestamp(),switched_end_reason='caller_hangup'
WHERE (tenant_id,id)=(:'tenant',:'observation');
INSERT INTO v2_voice.callback_reservations (tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,
    offer_revision,request_id,session_hash,deadline,state)
VALUES (:'tenant',:'attempt',:'callback',:'binding',:'queue',:'agent',1,gen_random_uuid(),sha256('epoch fixture session'::bytea),
    clock_timestamp()-interval '1 second','cancelled');
INSERT INTO v2_voice.callback_station_runtimes (tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id)
VALUES (:'tenant',:'runtime',:'binding',:'queue',:'boot',:'core',:'observation');
INSERT INTO v2_voice.callback_station_service_intents (tenant_id,attempt_id,runtime_id,request_id,token_digest,evidence_version,claim_mode)
VALUES (:'tenant',:'attempt',:'runtime',gen_random_uuid(),sha256('epoch fixture token'::bytea),2,'browser');
INSERT INTO v2_voice.callback_browser_link_epochs(tenant_id,epoch) VALUES (:'tenant',0);
INSERT INTO v2_voice.callback_browser_station_links (tenant_id,attempt_id,runtime_id,adapter_grant_id,adapter_boot,leaf_fingerprint,not_before,not_after)
VALUES (:'tenant',:'attempt',:'runtime',gen_random_uuid(),:'boot',sha256('epoch fixture leaf'::bytea),
    clock_timestamp()-interval '2 minutes',clock_timestamp()-interval '1 minute');
COMMIT;
SQL
links() {
    owner -c "SELECT count(*)||'|'||encode(sha256(convert_to(jsonb_agg(to_jsonb(l) ORDER BY tenant_id,attempt_id)::text,'UTF8')),'hex')
        FROM v2_voice.callback_browser_station_links l;"
}
epoch() {
    owner -c "SELECT epoch,control_role_oid='v2_callback_browser_link_control'::regrole::oid
        FROM v2_voice.callback_browser_link_epochs WHERE tenant_id='$tenant';"
}
claim() {
    control -c "SELECT coalesce(v2_voice.claim_callback_browser_binding_epoch('$tenant','$1')::text,'none');"
}
links_before=$(links)
test "${links_before#1|}" != "$links_before"
test "$(epoch)" = '0|t'
trap reseal EXIT
control_password=$(od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n')
test "${#control_password}" = 64
printf "ALTER ROLE v2_callback_browser_link_control LOGIN PASSWORD '%s';\n" "$control_password" | owner
test "$(control -c "SELECT session_user='v2_callback_browser_link_control' AND current_user=session_user;")" = t
if prior=$(control -c "SELECT v2_voice.advance_callback_browser_link_epoch('$tenant');" 2>&1); then exit 1; fi
printf '%s\n' "$prior" | grep -q '42501: permission denied for function advance_callback_browser_link_epoch'
test "$(claim "$generation")" = none
test "$(epoch)" = '0|t'
owner -v tenant="$tenant" -v binding="$binding" -v queue="$queue" -v observation="$observation" +    -v generation="$generation" -v boot="$boot" -v core="$core" <<'SQL'
INSERT INTO v2_voice.callback_enrollment_qa_authority (tenant_id,binding,queue_id,observation_id,station_generation,
    voice_pod,switch_core,adapter_boot,launcher_leaf,adapter_leaf,claim_leaf,witness_leaf,not_before,not_after,enabled)
VALUES (:'tenant',:'binding',:'queue',:'observation',:'generation',gen_random_uuid(),:'core',:'boot',
    sha256('epoch proof launcher'::bytea),sha256('epoch proof adapter'::bytea),sha256('epoch proof claim'::bytea),
    sha256('epoch proof witness'::bytea),clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute',true);
SQL
test "$(claim "$wrong_generation")" = none
test "$(epoch)" = '0|t'
claim "$generation" >/station-db/epoch-first & first=$!
claim "$generation" >/station-db/epoch-second & second=$!
wait "$first"
wait "$second"
test "$(sort /station-db/epoch-first /station-db/epoch-second | paste -sd '|' -)" = '1|none'
test "$(epoch)" = '1|t'
test "$(claim "$generation")" = none
test "$(epoch)" = '1|t'
test "$(links)" = "$links_before"
reseal
trap - EXIT
test "$(owner -c "SELECT NOT rolcanlogin AND rolpassword IS NULL AND NOT rolsuper FROM pg_authid
    WHERE rolname='v2_callback_browser_link_control';")" = t
test "$(owner -c "SELECT NOT has_function_privilege('v2_routing','v2_voice.claim_callback_browser_binding_epoch(uuid,uuid)','EXECUTE')
    AND NOT has_schema_privilege('v2_callback_browser_link_definer','v2_voice','CREATE');")" = t
'@
    $probe.Replace("`r`n","`n") | & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
    if ($LASTEXITCODE -ne 0) { throw 'Browser binding epoch scratch authentication, race, or link invariants failed.' }
    Write-Output "Browser binding epoch SQL SHA-256 $expectedSHA passed. Prior advance, no authority, wrong generation, and repeat claim were refused. Two authenticated concurrent contenders produced one 0-to-1 claim; the existing link and controller OID were unchanged and the actor resealed."
}
function Invoke-BrowserBindingRoutingQualification {
    $runtime = Join-Path $root 'bin/projectpoutine-v2'
    $work = Join-Path $runtime $namespace
    New-Item -ItemType Directory -Path $work | Out-Null
    try {
        $moduleFile = Join-Path $work 'test.mod'
        $sumFile = Join-Path $work 'test.sum'
        $binary = Join-Path $work 'binding-release-test'
        Copy-Item -LiteralPath (Join-Path $root 'go.mod') -Destination $moduleFile
        Copy-Item -LiteralPath (Join-Path $root 'go.sum') -Destination $sumFile
        $settings = @{GOOS='linux';GOARCH='amd64';CGO_ENABLED='0';GOCACHE=(Join-Path $runtime 'go-cache');
            GOMODCACHE=(Join-Path $runtime 'go-module-cache');GOTOOLCHAIN='local';GOPROXY='off';GOSUMDB='off';GOENV='off';GOWORK='off';GOFLAGS=''}
        $previous = @{}
        foreach ($name in $settings.Keys) { $previous[$name] = [Environment]::GetEnvironmentVariable($name) }
        Push-Location $root
        try {
            foreach ($name in $settings.Keys) { [Environment]::SetEnvironmentVariable($name,$settings[$name]) }
            & go.exe test -mod=mod "-modfile=$moduleFile" -c -trimpath -tags callbackenrollmentqa -o $binary ./internal/routing
            if ($LASTEXITCODE -ne 0) { throw 'Could not compile the isolated Browser binding routing qualification.' }
            $binaryDigest = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
            Kube -n $namespace cp "bin/projectpoutine-v2/$namespace/binding-release-test" 'postgres:/station-db/binding-release-test' --no-preserve=true | Out-Null
        } finally {
            foreach ($name in $previous.Keys) { [Environment]::SetEnvironmentVariable($name,$previous[$name]) }
            Pop-Location
        }
        $probe = @'
set -eu
test "$(sha256sum /station-db/binding-release-test | cut -d ' ' -f1)" = '__BINARY__'
chmod 0500 /station-db/binding-release-test
export PGPASSWORD=$(cat /station-db/pg-password)
export V2_BROWSER_BINDING_RELEASE_QA_SYSTEM_ID=__SYSTEM__
exec /station-db/binding-release-test -test.run '^TestCallbackBrowserBindingReleasePostgres$' -test.v -test.timeout 57s
'@
        Write-Output "Browser binding routing test binary SHA-256 $binaryDigest."
        $probe.Replace('__BINARY__',$binaryDigest).Replace('__SYSTEM__',$identity[0]).Replace("`r`n","`n") |
            & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
        if ($LASTEXITCODE -ne 0) { throw 'Actual routing and control role Browser binding qualification failed.' }
    } finally {
        foreach ($file in @('test.mod','test.sum','binding-release-test')) {
            $path = Join-Path $work $file
            if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Force }
        }
        Remove-Item -LiteralPath $work
    }
}

function Test-SealedBrowserBindingRelease([string] $PhysicalReceipt) {
    $readinessWrapper = '9b500e1454be9182e14262f4161f594c799ede5b7a8543e290b15d524a811afa'
    $readinessDefs = '468cfe79f471be24812d25bfc833a9c739bddda8f2c85290718aa00c59c34ce2'
    $physicalCatalog = ($PhysicalReceipt -split '\|')[2]
    $readinessSQL = "SELECT concat_ws('|',wrapper_sha256,defs_sha256) FROM v2_voice.callback_sealed_receiver_readiness_install WHERE version=1;"
    $liveReceipt = Kube -n $installed exec postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $readinessSQL
    if ($liveReceipt -cne "$readinessWrapper|$readinessDefs") { throw 'Installed receiver readiness receipt differs from the reviewed prerequisite.' }
    Invoke-PhysicalSQL "INSERT INTO v2_voice.callback_sealed_receiver_readiness_install(version,wrapper_sha256,defs_sha256)
        VALUES (1,'$readinessWrapper','$readinessDefs');" | Out-Null
    $readyRenderer = Join-Path $root 'deploy/local/Get-CallbackReceiverReadinessSQL.ps1'
    $readyReadback = & $readyRenderer -Readback -WrapperSHA256 $readinessWrapper -SystemIdentifier $identity[0] -DatabaseOID $identity[1]
    if ((Invoke-PhysicalSQL $readyReadback) -cne $liveReceipt) { throw 'Receiver readiness prerequisite failed fresh clone readback.' }
    $renderer = Join-Path $root 'deploy/local/Get-CallbackBrowserBindingSQL.ps1'
    $wrapper = Join-Path $root 'internal/voice/callback_sealed_browser_binding.sql'
    $wrapperDigest = (Get-FileHash -LiteralPath $wrapper -Algorithm SHA256).Hash.ToLowerInvariant()
    $rendererDigest = (Get-FileHash -LiteralPath $renderer -Algorithm SHA256).Hash.ToLowerInvariant()
    $parameters = @{WrapperSHA256=$wrapperDigest; PhysicalCatalogSHA256=$physicalCatalog; SystemIdentifier=$identity[0]; DatabaseOID=$identity[1]}
    $apply = & $renderer @parameters
    $readback = & $renderer @parameters -Readback
    $streamDigest = Get-PhysicalBytesDigest ([Text.Encoding]::UTF8.GetBytes($apply))
    Write-Output "Exact Browser binding renderer SHA-256 $rendererDigest, wrapper $wrapperDigest, scratch transaction $streamDigest."
    $before = Invoke-PhysicalSQL $catalog
    $businessBefore = Invoke-PhysicalSQL $rows
    Invoke-PhysicalSQL $apply 'P0001: sealed Browser binding target did not match' -Maintenance
    Invoke-PhysicalSQL $readback 'P0001: sealed Browser binding receipt is absent'
    $lock = @'
set -eu
export PGPASSWORD="$(cat /station-db/pg-password)"
sql() { psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d poutine_v2 "$@"; }
sql -c 'BEGIN; LOCK TABLE v2_voice.callback_browser_link_epochs IN ACCESS EXCLUSIVE MODE; SELECT pg_sleep(4); ROLLBACK;' >/dev/null &
holder=$!
trap 'kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :' EXIT
count=0
until test "$(sql -c "SELECT EXISTS(SELECT FROM pg_locks WHERE relation='v2_voice.callback_browser_link_epochs'::regclass
            AND mode='AccessExclusiveLock' AND granted)")" = t; do
    count=$((count+1))
    test "$count" -lt 25
    sleep .1
done
if reply=$(sql -f /station-db/qualification.sql 2>&1); then exit 1; fi
printf '%s\n' "$reply" | grep -q '55P03:'
kill -0 "$holder"
wait "$holder"
'@
    Set-PhysicalSQLFile $apply
    $lock.Replace("`r`n","`n") | & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
    if ($LASTEXITCODE -ne 0 -or (Invoke-PhysicalSQL $catalog) -cne $before) { throw 'The held Browser epoch table lock did not refuse the migration.' }
    Invoke-PhysicalSQL (& $renderer @parameters -LateFault) 'P0001: Browser binding late rollback probe'
    if ((Invoke-PhysicalSQL $catalog) -cne $before -or (Invoke-PhysicalSQL $rows) -cne $businessBefore) {
        throw 'The exact Browser binding late fault changed protected rows, roles, functions, or ACLs.'
    }
    $receipt = Invoke-PhysicalSQL $apply
    $after = Invoke-PhysicalSQL $catalog
    if ($receipt -cnotmatch "^$wrapperDigest\|80fea577c308d93fcdd13ad5c39becca6dedc8f7dae468d8f9dd412653c56c4d\|[a-f0-9]{64}$" -or
        $after -ceq $before -or (Invoke-PhysicalSQL $readback) -cne $receipt -or (Invoke-PhysicalSQL $readyReadback) -cne $liveReceipt) {
        throw 'Fresh Browser and receiver readiness receipt or ACL readback did not match.'
    }
    if ((Invoke-PhysicalSQL $apply) -cne $receipt -or (Invoke-PhysicalSQL $readback) -cne $receipt -or
        (Invoke-PhysicalSQL $catalog) -cne $after -or (Invoke-PhysicalSQL $rows) -cne $businessBefore) {
        throw 'Exact Browser binding replay changed the catalog, receipt, or protected rows.'
    }
    Write-Output "Exact Browser binding lock refusal, late rollback, fresh ACL/catalog and no-op replay passed. Receipt $receipt."
    Invoke-BrowserBindingRoutingQualification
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
SELECT encode(sha256(convert_to(string_agg(item,E'\n' ORDER BY item),'UTF8')),'hex') FROM items;
'@
$rows = @'
SELECT encode(sha256(convert_to(jsonb_build_array(
    (SELECT to_jsonb(t) FROM v2_identity.tenants t WHERE t.slug='sealed-station-rehearsal'),
    (SELECT to_jsonb(u) FROM v2_identity.users u WHERE u.email='station-rehearsal@example.invalid'),
    (SELECT to_jsonb(q) FROM v2_routing.queues q WHERE q.name='Existing Station rehearsal queue'),
    (SELECT to_jsonb(i) FROM v2_routing.interactions i WHERE i.external_id='sealed-existing-work'),
    (SELECT to_jsonb(s) FROM v2_identity.sessions s WHERE s.token_hash=sha256('sealed-session'::bytea)),
    (SELECT to_jsonb(invite) FROM v2_chat.invites invite WHERE invite.digest=sha256('invite'::bytea)),
    (SELECT to_jsonb(c) FROM v2_chat.threads c WHERE c.proof_digest=sha256('parked-chat'::bytea)),
    (SELECT jsonb_agg(to_jsonb(o) ORDER BY id) FROM v2_routing.outbox o),
    (SELECT jsonb_agg(to_jsonb(b) ORDER BY generation) FROM v2_voice.bindings b),
    (SELECT jsonb_agg(to_jsonb(observation) ORDER BY tenant_id,binding,id) FROM v2_voice.observations observation),
    (SELECT jsonb_agg(to_jsonb(call) ORDER BY tenant_id,id) FROM v2_voice.calls call)
)::text,'UTF8')),'hex');
'@

$readback = @'
BEGIN READ ONLY;
DO $acceptance$
DECLARE
    actors constant text[] := ARRAY['v2_callback_connected_broker_local','v2_callback_physical_bridge_grant_runtime_local',
        'v2_callback_physical_end_worker_local','v2_callback_physical_park_proof_runtime_local',
        'v2_callback_physical_terminal_report_runtime_local','v2_callback_physical_terminal_wrap_runtime_local',
        'v2_callback_pickup_native_witness_local','v2_callback_pickup_physical_runtime_local',
        'v2_callback_pickup_recipient_media_local','v2_callback_pickup_station_media_local'];
    definers constant text[] := ARRAY['v2_callback_connected_broker_definer','v2_callback_physical_bridge_grant_definer',
        'v2_callback_physical_completion_definer','v2_callback_physical_end_definer','v2_callback_physical_park_proof_definer',
        'v2_callback_physical_pickup_definer','v2_callback_physical_terminal_report_definer','v2_callback_physical_terminal_wrap_definer'];
    ledger text;
    rows_present boolean;
BEGIN
    IF (SELECT count(*) FROM pg_authid WHERE rolname=ANY(actors||definers) AND NOT
        (rolcanlogin OR rolinherit OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)
        AND rolpassword IS NULL)<>18 OR EXISTS(SELECT FROM pg_auth_members m JOIN pg_roles r ON r.oid IN (m.roleid,m.member)
            WHERE r.rolname=ANY(actors||definers)) THEN
        RAISE EXCEPTION 'physical actors or definers did not remain sealed';
    END IF;
    FOREACH ledger IN ARRAY ARRAY[
        'callback_physical_park_proof_preparations','callback_physical_park_proofs','callback_physical_park_proof_sequences',
        'callback_physical_bridge_grant_preparations','callback_physical_bridge_grants',
        'callback_physical_pickup_registry','callback_physical_pickup_evidence','callback_physical_pickups',
        'callback_physical_connected_enrollments','callback_physical_connected_leases',
        'callback_connected_broker_workers','callback_connected_broker_claims','callback_connected_broker_confirmations',
        'callback_physical_end_pilot_workers','callback_physical_end_pilot_intents','callback_physical_end_pilot_claims',
        'callback_physical_terminal_pilot_registry','callback_physical_terminal_pilot_receipts',
        'callback_physical_terminal_pilot_sequences','callback_physical_terminal_pilot_wraps','callback_physical_completions'
    ] LOOP
        IF NOT EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
                       WHERE n.nspname='v2_voice' AND c.relname=ledger AND c.relkind='r' AND c.relrowsecurity
                           AND c.relforcerowsecurity=(ledger NOT IN ('callback_physical_park_proof_preparations',
                               'callback_physical_park_proofs','callback_physical_park_proof_sequences'))) THEN
            RAISE EXCEPTION 'missing or unprotected physical ledger: %',ledger;
        END IF;
        EXECUTE format('SELECT EXISTS (SELECT FROM v2_voice.%I)',ledger) INTO rows_present;
        IF rows_present THEN RAISE EXCEPTION 'sealed physical ledger contained rows: %',ledger; END IF;
        IF EXISTS(SELECT FROM unnest(actors) AS actor WHERE has_table_privilege(actor,format('v2_voice.%I',ledger),
            'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER')
            OR has_any_column_privilege(actor,format('v2_voice.%I',ledger),'SELECT,INSERT,UPDATE,REFERENCES')) THEN
            RAISE EXCEPTION 'sealed physical actor can access ledger directly: %',ledger;
        END IF;
    END LOOP;
    IF EXISTS(SELECT FROM pg_authid WHERE rolname LIKE 'v2_callback\_%\_qa' ESCAPE '\') THEN
        RAISE EXCEPTION 'scratch actor survived the physical release rendering';
    END IF;
    IF has_function_privilege('v2_routing','v2_voice.pilot_claim_callback_physical_connected_end(bytea,uuid,uuid,uuid,uuid)','EXECUTE')
       OR has_function_privilege('v2_routing','v2_voice.pilot_next_callback_physical_end(bytea,uuid,uuid,uuid)','EXECUTE')
       OR has_function_privilege('v2_routing','v2_voice.pilot_record_callback_physical_terminal_pair(bytea,bytea,bytea)','EXECUTE')
       OR EXISTS (SELECT FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace
           CROSS JOIN LATERAL aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) AS acl
           WHERE n.nspname='v2_voice' AND p.proname IN ('pilot_claim_callback_physical_connected_end',
               'pilot_next_callback_physical_end','pilot_record_callback_physical_terminal_pair')
               AND acl.grantee=0 AND acl.privilege_type='EXECUTE') THEN
        RAISE EXCEPTION 'untrusted role can execute a private physical authority';
    END IF;
END;
$acceptance$;
SELECT concat_ws('|',version,wrapper_sha256,inputs_sha256,catalog_sha256,installed_at)
FROM v2_voice.callback_sealed_physical_install WHERE version=1;
ROLLBACK;
'@

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $installed -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 context.'
}
$postgresUid = Kube -n $installed get pod postgres-0 -o 'jsonpath={.metadata.uid}'
$sourceIdentity = Get-PhysicalIdentity $installed 'postgres-0' 'poutine_v2'
if ($postgresUid -cnotmatch '^[a-f0-9-]{36}$' -or $sourceIdentity -cnotmatch '^[1-9][0-9]{9,19}\|[1-9][0-9]{0,9}$') {
    throw 'Could not identify the installed PostgreSQL server.'
}
$sourceCatalog = Get-InstalledPhysicalCatalog
$composedSourceReceipt = if ($ComposedBrowserBind) {
    $statement = 'SELECT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained OR disabled_at IS NULL OR local_callback_offers OR local_callback_reservations);'
    $active = Kube -n $installed exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $statement
    if ($active -cnotin @('t','f')) { throw 'Could not determine the installed callback binding state.' }
    if ($active -ceq 't') { Get-ComposedInstalledReceipt }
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
    ($sourceRoles -cnotmatch '^CREATE ROLE v2_[a-z0-9_]+ (LOGIN|NOLOGIN) NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;$')) {
    throw 'Installed nonsecret role shape is outside the reviewed post-B baseline.'
}
$composedSealedActors = @(
    'v2_callback_browser_link_control', 'v2_callback_connected_broker_local', 'v2_callback_enrollment_executor_local',
    'v2_callback_physical_bridge_grant_runtime_local', 'v2_callback_physical_end_worker_local',
    'v2_callback_physical_park_proof_runtime_local', 'v2_callback_physical_terminal_report_runtime_local',
    'v2_callback_physical_terminal_wrap_runtime_local', 'v2_callback_pickup_native_witness_local',
    'v2_callback_pickup_physical_runtime_local', 'v2_callback_pickup_recipient_media_local', 'v2_callback_pickup_station_media_local'
)
$dump = @(Kube -n $installed exec postgres-0 '--' pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2)
if (!$dump -or ($dump -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE |\\(?!restrict |unrestrict ))')) {
    throw 'Installed schema dump contained an unexpected command.'
}

try {
    $definition = @{apiVersion='v1';kind='Namespace';metadata=@{name=$namespace;labels=@{'projectpoutine.qa/sealed-physical'=$suffix}}}
    $created = ($definition | ConvertTo-Json -Depth 8 -Compress | & $kubectl @scope create -f - -o json) | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0 -or $created.metadata.name -cne $namespace -or $created.metadata.labels.'projectpoutine.qa/sealed-physical' -cne $suffix -or
        $created.metadata.uid -cnotmatch '^[0-9a-f-]{36}$') { throw 'Could not create exact disposable physical release namespace.' }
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
    if ($ComposedBrowserBind) {
        # Keep host authentication denied until the one verified Platform IP is known.
        $start = $start.Replace('listen_addresses= -c','listen_addresses=0.0.0.0 -c')
    }
    $policy = @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name='deny';namespace=$namespace};
        spec=@{podSelector=@{};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    $pod = @{apiVersion='v1';kind='Pod';metadata=@{name='postgres';namespace=$namespace;labels=@{'projectpoutine.qa/bind-actor'='postgres'}};spec=@{
        automountServiceAccountToken=$false;enableServiceLinks=$false;restartPolicy='Never';activeDeadlineSeconds=360;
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
    if ($LASTEXITCODE -ne 0) { throw 'Could not start independent disposable physical release PostgreSQL.' }
    Kube -n $namespace wait --for=condition=Ready pod/postgres --timeout=40s | Out-Null
    $actualPod = (Kube -n $namespace get pod postgres -o json) | ConvertFrom-Json
    $runtimeImage = $image.Replace(':16.16-bookworm@','@')
    if (@($actualPod.status.containerStatuses).Count -ne 1 -or $actualPod.spec.containers[0].image -cne $image -or
        $actualPod.status.containerStatuses[0].imageID -cne $runtimeImage -or
        $actualPod.metadata.uid -ceq $postgresUid) { throw 'Independent PostgreSQL pod identity or image differed.' }
    # Consume the first available database OID before creating the exact release-name clone.
    Invoke-PhysicalSQL 'CREATE DATABASE physical_release_identity_guard OWNER v2_bootstrap;' -Maintenance | Out-Null
    Invoke-PhysicalSQL "CREATE DATABASE $database OWNER v2_bootstrap;" -Maintenance | Out-Null
    $identity = (Invoke-PhysicalSQL 'SELECT (SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database());') -split '\|'
    $installedIdentity = $sourceIdentity -split '\|'
    if ($identity.Count -ne 2 -or $identity[0] -ceq $installedIdentity[0] -or $identity[1] -ceq $installedIdentity[1]) {
        throw 'The release rehearsal requires different server and database identities.'
    }
    $listen = if ($ComposedBrowserBind) { '0.0.0.0' } else { '' }
    $isolated = Invoke-PhysicalSQL "SELECT current_setting('listen_addresses')='$listen'
        AND NOT EXISTS (SELECT FROM pg_hba_file_rules WHERE type LIKE 'host%' AND auth_method<>'reject')
        AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE client_addr IS NOT NULL);"
    if ($isolated -cne 't') { throw 'The independent PostgreSQL server was reachable over TCP.' }
    $cloneRoles = $sourceRoles
    if ($composedSourceReceipt) {
        # Replay the sealed prerequisites before the composition installs its own credentials.
        $actorPattern = '^CREATE ROLE (' + ($composedSealedActors -join '|') + ') LOGIN '
        $cloneRoles = @($sourceRoles -creplace $actorPattern, 'CREATE ROLE $1 NOLOGIN ')
    }
    Invoke-PhysicalSQL ($cloneRoles -join "`n") -Maintenance | Out-Null
    if ($composedSourceReceipt) {
        $actorNames = ($composedSealedActors | ForEach-Object { "'$_'" }) -join ','
        $sealed = Invoke-PhysicalSQL "SELECT count(*) FROM pg_authid WHERE rolname IN ($actorNames) AND NOT rolcanlogin AND rolpassword IS NULL;"
        if ($sealed -cne [string]$composedSealedActors.Count) { throw 'The disposable composed Browser actors are not sealed.' }
    }
    Invoke-PhysicalSQL "GRANT CREATE ON DATABASE $database TO v2_schema_owner;" -Maintenance | Out-Null
    Invoke-PhysicalSQL ("BEGIN;`n" + ($dump -join "`n") + "`nCOMMIT;") | Out-Null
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
    Invoke-PhysicalSQL $routingReceipt[0] | Out-Null
    $baselineSQL = @'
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
INSERT INTO v2_identity.tenants (id,slug,name,provision_digest) VALUES
    ('20000000-0000-4000-8000-000000000001','sealed-station-rehearsal','Synthetic Station rehearsal',sha256('sealed'::bytea));
INSERT INTO v2_identity.users (tenant_id,id,email,display_name,role,salt,password_hash) VALUES
    ('20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000002','station-rehearsal@example.invalid',
        'Synthetic Agent','agent',sha256('salt'::bytea),sha256('unused'::bytea));
INSERT INTO v2_identity.sessions (tenant_id,user_id,token_hash,expires_at) VALUES
    ('20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000002',sha256('sealed-session'::bytea),clock_timestamp()+interval '1 hour');
INSERT INTO v2_routing.queues (tenant_id,id,name) VALUES
    ('20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000003','Existing Station rehearsal queue');
INSERT INTO v2_voice.bindings (generation,tenant_id,queue_id,enabled,disabled_at,drained,media_enabled,browser_enabled)
    SELECT gen_random_uuid(),'20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000003',
        false,clock_timestamp()-interval '1 day',true,generation<=52,generation<=35
    FROM generate_series(1,66) AS generation;
INSERT INTO v2_routing.interactions (tenant_id,queue_id,external_id,subject) VALUES
    ('20000000-0000-4000-8000-000000000001','20000000-0000-4000-8000-000000000003','sealed-existing-work','Existing synthetic work');
INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind)
    SELECT tenant_id,id,revision,'interaction.enqueued' FROM v2_routing.interactions WHERE external_id='sealed-existing-work';
INSERT INTO v2_chat.invites (tenant_id,digest,queue_id,expires_at) VALUES
    ('20000000-0000-4000-8000-000000000001',sha256('invite'::bytea),'20000000-0000-4000-8000-000000000003',clock_timestamp()+interval '1 hour');
INSERT INTO v2_chat.threads (tenant_id,queue_id,invite_digest,proof_digest,expires_at,next_attempt_at)
    SELECT tenant_id,queue_id,digest,sha256('parked-chat'::bytea),expires_at,'infinity'::timestamptz FROM v2_chat.invites;
COMMIT;
'@
    if ($ComposedBrowserBind) {
        $seedStart = $baselineSQL.IndexOf('INSERT INTO v2_identity.tenants (id,slug,name,provision_digest)',[StringComparison]::Ordinal)
        if ($seedStart -lt 0) { throw 'The scratch-only baseline seed boundary is unavailable.' }
        $baselineSQL = $baselineSQL.Substring(0,$seedStart) + 'COMMIT;'
    }
    Invoke-PhysicalSQL $baselineSQL | Out-Null

    $custodyModules = @{
        Root=$root; Database=$database; DatabaseOID=$identity[1]; SystemIdentifier=$identity[0]
        WrapperSHA256='2ccf6b50225fb870a0dce4d12084190afe1834fbfd2c12d61272484947a68170'
        RecipientSHA256='ac7f36c7c1f99b7702062d1d44d0085569dc7809137516fe5dd1fb0610026d1c'
        CustodySHA256='bfecc05c52f9e01b32b69dc62efcf03014a1913eb5877083643670aa7479ba65'
    }
    $custodyTransaction = Get-SealedRecipientCustodyTransaction @custodyModules
    if ((Invoke-PhysicalSQL "SELECT to_regclass('v2_voice.callback_sealed_recipient_custody_install') IS NULL;") -ceq 't') {
        Invoke-PhysicalSQL $custodyTransaction | Out-Null
        Write-Output 'Restored the exact post-B catalog and installed reviewed sealed recipient custody on the disposable server.'
    } else {
        $receiptSelect = @'
SELECT concat_ws('|',wrapper_sha256,recipient_sha256,custody_sha256)
FROM v2_voice.callback_sealed_recipient_custody_install WHERE version=1;
'@
        $receipt = Kube -n $installed exec postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $receiptSelect
        $expected = "$($custodyModules.WrapperSHA256)|$($custodyModules.RecipientSHA256)|$($custodyModules.CustodySHA256)"
        if ($receipt -cne $expected) { throw 'Installed custody prerequisite receipt does not match the reviewed modules.' }
        Invoke-PhysicalSQL "INSERT INTO v2_voice.callback_sealed_recipient_custody_install (version,wrapper_sha256,recipient_sha256,custody_sha256)
            VALUES (1,'$($custodyModules.WrapperSHA256)','$($custodyModules.RecipientSHA256)','$($custodyModules.CustodySHA256)');" | Out-Null
        Write-Output 'Restored the exact installed recipient custody catalog and verified its sealed receipt.'
    }
    $custody = Invoke-PhysicalSQL (Get-SealedRecipientCustodyReadback $custodyTransaction)
    if ($custody -cne "$($custodyModules.WrapperSHA256)|$($custodyModules.RecipientSHA256)|$($custodyModules.CustodySHA256)") {
        throw 'Reviewed custody prerequisite did not pass exact fresh readback.'
    }
    $enrollmentHashes = @{
        WrapperSHA256='fdbba140f1304bce8482c2be2bb91db609c8280626fb806286ac4fafc58c3084'
        PreparationSHA256='14fce908220055e92a08a9bcfb8492849287187d39e53952048e01ed048a2c71'
        PromotionSHA256='adfedc6387679e58df4e87f867ae853e759f19b647040176ff83cc46774107fc'
    }
    $enrollmentReceipt = @'
SELECT concat_ws('|',wrapper_sha256,preparation_sha256,promotion_sha256)
FROM v2_voice.callback_sealed_enrollment_promotion_install WHERE version=1;
'@
    $sourceEnrollment = Kube -n $installed exec postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $enrollmentReceipt
    $expectedEnrollment = "$($enrollmentHashes.WrapperSHA256)|$($enrollmentHashes.PreparationSHA256)|$($enrollmentHashes.PromotionSHA256)"
    if ($sourceEnrollment -cne $expectedEnrollment) { throw 'Post-enrollment rehearsal requires the exact installed enrollment receipt.' }
    Invoke-PhysicalSQL "INSERT INTO v2_voice.callback_sealed_enrollment_promotion_install (version,wrapper_sha256,preparation_sha256,promotion_sha256)
        VALUES (1,'$($enrollmentHashes.WrapperSHA256)','$($enrollmentHashes.PreparationSHA256)','$($enrollmentHashes.PromotionSHA256)');" | Out-Null
    . (Join-Path $root 'deploy/local/CallbackSealedEnrollmentPromotionTransaction.ps1')
    $enrollment = Get-SealedEnrollmentPromotionTransaction -Root $root -Database $database -DatabaseOid $identity[1] -SystemIdentifier $identity[0] @enrollmentHashes
    $enrollmentReadback = Get-SealedEnrollmentPromotionReadback $enrollment
    if ($ComposedBrowserBind) {
        # Isolate the predecessor check from the successor's exact routing grant.
        # The shared final ROLLBACK restores the clone ACL before Browser verification.
        $enrollmentReadback = $enrollmentReadback.Replace('BEGIN READ ONLY;', ("BEGIN;`n" +
            'REVOKE EXECUTE ON FUNCTION v2_voice.pilot_callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea) FROM v2_routing;'))
    }
    if ((Invoke-PhysicalSQL $enrollmentReadback) -cne $expectedEnrollment) {
        throw 'The independent PostgreSQL enrollment prerequisite did not pass exact fresh readback.'
    }
    Write-Output 'Exact installed enrollment catalog and sealed prerequisite receipt verified on the clone.'
    $baseline = Invoke-PhysicalSQL $catalog
    $business = Invoke-PhysicalSQL $rows
    $distribution = Invoke-PhysicalSQL @'
SELECT count(*) FILTER (WHERE NOT media_enabled AND NOT browser_enabled),
       count(*) FILTER (WHERE media_enabled AND NOT browser_enabled),
       count(*) FILTER (WHERE media_enabled AND browser_enabled),
       count(*) FILTER (WHERE enabled OR NOT drained OR disabled_at IS NULL OR local_callback_offers OR local_callback_reservations)
FROM v2_voice.bindings;
'@
    $expectedDistribution = if ($ComposedBrowserBind) { '0|0|0|0' } else { '14|17|35|0' }
    if ($distribution -cne $expectedDistribution) { throw 'Historical binding fixture does not match its expected idle state.' }
    $renderer = Join-Path $root 'deploy/local/Get-CallbackPhysicalReleaseSQL.ps1'
    if ((Invoke-PhysicalSQL "SELECT to_regclass('v2_voice.callback_sealed_physical_install') IS NOT NULL;") -ceq 't') {
        if (!$EndReadiness -and !$ReceiverReadiness -and !$BrowserBindingEpoch -and !$BrowserBindingRelease -and !$ComposedBrowserBind) {
            throw 'Full dark release rehearsal requires a clone without a physical receipt.'
        }
        $receiptSQL = 'SELECT concat_ws(''|'',wrapper_sha256,inputs_sha256,catalog_sha256)
            FROM v2_voice.callback_sealed_physical_install WHERE version=1;'
        $liveReceipt = Kube -n $installed exec postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $receiptSQL
        $pins = $liveReceipt -split '\|'
        if ($pins.Count -ne 3 -or @($pins -cnotmatch '^[a-f0-9]{64}$').Count) {
            throw 'The cloned installed physical authority did not have a compatible sealed receipt.'
        }
        if ($composedSourceReceipt) {
            if ($liveReceipt -cne $composedSourceReceipt) { throw 'The installed composed fixture receipt changed.' }
        } else {
            $sourceReadback = & $renderer -Readback -InstalledDark -DatabaseOid $installedIdentity[1] -SystemIdentifier $installedIdentity[0] -CustodyWrapperSHA256 $custodyModules.WrapperSHA256
            $verifiedSource = $sourceReadback | & $kubectl @scope -n $installed exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
            if ($LASTEXITCODE -ne 0 -or $verifiedSource -cne $liveReceipt) {
                throw 'The installed physical receipt did not pass the exact source readback.'
            }
        }
        $existingReadback = & $renderer -Readback -DatabaseOid $identity[1] -SystemIdentifier $identity[0] -CustodyWrapperSHA256 $custodyModules.WrapperSHA256
        $catalogQuery = [regex]::Match($existingReadback,'(?ms)^WITH relations AS \(.*?(?=^\\gset\s*$)')
        if (!$catalogQuery.Success) { throw 'The exact physical catalog fingerprint query was not found.' }
        # The catalog includes numeric policy role OIDs, so a schema-only restore needs its own fingerprint.
        $cloneFingerprint = Invoke-PhysicalSQL ("BEGIN READ ONLY; SET LOCAL search_path TO pg_catalog,pg_temp;`n" +
            $catalogQuery.Value.TrimEnd() + ";`nROLLBACK;")
        if ($cloneFingerprint -cnotmatch '^[a-f0-9]{64}$') { throw 'The cloned physical catalog fingerprint was invalid.' }
        Invoke-PhysicalSQL "INSERT INTO v2_voice.callback_sealed_physical_install(version,wrapper_sha256,inputs_sha256,catalog_sha256)
            VALUES (1,'$($pins[0])','$($pins[1])','$cloneFingerprint');" | Out-Null
        $cloneReceipt = "$($pins[0])|$($pins[1])|$cloneFingerprint"
        if ((Invoke-PhysicalSQL $existingReadback) -cne $cloneReceipt) {
            throw 'Existing physical release did not match the fresh scratch structural readback and fingerprint.'
        }
        if ($composedSourceReceipt) {
            Write-Output 'Installed physical receipt and synthetic binding verified read-only. The clone passed the exact sealed structural checks.'
        } else {
            Write-Output 'Installed physical receipt verified read-only. Source and clone passed the exact structural checks with their own catalog fingerprints.'
        }
        if ($EndReadiness -or $ReceiverReadiness) {
            $receiverEnrollment = if ($ReceiverReadiness) { $expectedEnrollment } else { '' }
            Test-PhysicalReceiverReadiness $cloneReceipt $receiverEnrollment
        }
        if ($BrowserBindingEpoch) { Test-PhysicalBrowserBindingEpoch }
        if ($BrowserBindingRelease) { Test-SealedBrowserBindingRelease $cloneReceipt }
        if ($ComposedBrowserBind) { & $ComposedBrowserBind $cloneReceipt $expectedEnrollment }
        return
    }
    $transaction = & $renderer -DatabaseOid $identity[1] -SystemIdentifier $identity[0] -CustodyWrapperSHA256 $custodyModules.WrapperSHA256
    if ($transaction -isnot [string] -or $transaction -notmatch '(?im)^BEGIN\b' -or
        [regex]::Matches($transaction,'(?im)^COMMIT;\s*$').Count -ne 1) {
        throw 'Physical renderer output is not a single bounded SQL transaction.'
    }
    $streamDigest = Get-PhysicalBytesDigest ([Text.Encoding]::UTF8.GetBytes($transaction))
    $rendererDigest = (Get-FileHash -LiteralPath $renderer -Algorithm SHA256).Hash.ToLowerInvariant()
    Write-Output "Renderer SHA-256 $rendererDigest. Exact rendered transaction SHA-256 $streamDigest."

    $installedMode = & $renderer -InstalledDark -DatabaseOid $installedIdentity[1] -SystemIdentifier $installedIdentity[0] -CustodyWrapperSHA256 $custodyModules.WrapperSHA256
    $targetBlock = '(?ms)^DO \$physical_target\$.*?^\$physical_target\$;'
    if (($transaction -creplace $targetBlock,'') -cne ($installedMode -creplace $targetBlock,'')) {
        throw 'The installed SQL body differs from the independently rehearsed SQL body.'
    }
    Write-Output 'Installed and rehearsal streams are byte-identical outside the explicit database target block. The pinned previous 10-module body digest matched.'
    $targetError = 'P0001: physical callback target does not match the audited V2 database and mode'
    Invoke-PhysicalSQL $transaction $targetError -Maintenance
    Invoke-PhysicalSQL $installedMode $targetError
    $installedRefused = $false
    try {
        & $renderer -DatabaseOid $installedIdentity[1] -SystemIdentifier $installedIdentity[0] -CustodyWrapperSHA256 $custodyModules.WrapperSHA256 | Out-Null
    } catch {
        if ($_.Exception.Message -cnotmatch 'requires independent PostgreSQL') { throw }
        $installedRefused = $true
    }
    if (!$installedRefused) { throw 'The qualification renderer accepted the installed server identifier.' }
    $wrongIdentity = & $renderer -DatabaseOid $identity[1] -SystemIdentifier '1000000000000000000' -CustodyWrapperSHA256 $custodyModules.WrapperSHA256
    Invoke-PhysicalSQL $wrongIdentity $targetError
    $wrongOid = & $renderer -DatabaseOid $installedIdentity[1] -SystemIdentifier $identity[0] -CustodyWrapperSHA256 $custodyModules.WrapperSHA256
    Invoke-PhysicalSQL $wrongOid $targetError
    if ((Invoke-PhysicalSQL $catalog) -cne $baseline) { throw 'An identity refusal left changes behind.' }

    $bindingRefusal = 'P0001: physical callback release requires disabled and drained voice bindings with callback delivery off'
    $authorityRefusal = 'P0001: physical callback qualification requires exact idle custody and routing authority'
    $tenant = '20000000-0000-4000-8000-000000000001'
    $queue = '20000000-0000-4000-8000-000000000003'
    $insertBinding = "INSERT INTO v2_voice.bindings(generation,tenant_id,queue_id,enabled,disabled_at,drained,local_callback_offers,local_callback_reservations)
        VALUES(gen_random_uuid(),'$tenant','$queue',"
    Invoke-PhysicalSQL ($insertBinding + 'false,NULL,true,false,false);') '23514:.*bindings_check'
    $negative = @(
        @{Name='enabled binding'; SQL=$insertBinding + 'true,NULL,false,false,false);'; Error=$bindingRefusal},
        @{Name='disabled but undrained binding'; SQL=$insertBinding + 'false,clock_timestamp(),false,false,false);'; Error=$bindingRefusal},
        @{Name='disabled binding missing disable timestamp';
            SQL='ALTER TABLE v2_voice.bindings DROP CONSTRAINT bindings_check;' + $insertBinding + 'false,NULL,true,false,false);'; Error=$bindingRefusal},
        @{Name='callback offers on a retired generation'; SQL=$insertBinding + 'false,clock_timestamp(),true,true,false);'; Error=$bindingRefusal},
        @{Name='callback reservations on a retired generation'; SQL=$insertBinding + 'false,clock_timestamp(),true,true,true);'; Error=$bindingRefusal},
        @{Name='open observation on a retired generation'; Error=$authorityRefusal; SQL=@'
INSERT INTO v2_voice.observations (tenant_id,binding,queue_id,id,opened_at)
SELECT tenant_id,generation,queue_id,gen_random_uuid(),clock_timestamp()
FROM v2_voice.bindings ORDER BY generation LIMIT 1;
'@},
        @{Name='open call with retired observation and generation'; Error=$authorityRefusal; SQL=@'
WITH voice_binding AS (
    SELECT tenant_id,generation,queue_id FROM v2_voice.bindings ORDER BY generation LIMIT 1
), observation AS (
    INSERT INTO v2_voice.observations (tenant_id,binding,queue_id,id,opened_at,retired_at)
    SELECT tenant_id,generation,queue_id,gen_random_uuid(),clock_timestamp()-interval '1 minute',clock_timestamp()
    FROM voice_binding RETURNING tenant_id,binding,queue_id,id
)
INSERT INTO v2_voice.calls (tenant_id,binding,queue_id,id,observation,state,deadline)
SELECT tenant_id,binding,queue_id,gen_random_uuid(),id,'parked',clock_timestamp()+interval '1 minute'
FROM observation;
'@}
    )
    $targetEnd = '$physical_target$;'
    foreach ($probe in $negative) {
        $probeStream = $transaction.Replace($targetEnd,$targetEnd + "`n" + $probe.SQL)
        Invoke-PhysicalSQL $probeStream $probe.Error
        if ((Invoke-PhysicalSQL $catalog) -cne $baseline -or (Invoke-PhysicalSQL $rows) -cne $business) {
            throw "Rollback after $($probe.Name) changed the scratch catalog or rows."
        }
        Write-Output "Refused and rolled back $($probe.Name)."
    }

    $lockProbe = @'
set -eu
export PGPASSWORD="$(cat /station-db/pg-password)"
sql() { psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d poutine_v2 "$@"; }
sql -c 'BEGIN; __LOCK_HOLDER__; SELECT pg_sleep(6); ROLLBACK;' >/dev/null &
holder=$!
trap 'kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :' EXIT
count=0
until test "$(sql -c "SELECT EXISTS(SELECT FROM pg_locks WHERE __LOCK_READY__ AND granted)")" = t; do
    count=$((count+1))
    test "$count" -lt 25
    sleep .1
done
if reply=$(sql -f /station-db/qualification.sql 2>&1); then exit 1; fi
printf '%s\n' "$reply" | grep -q '55P03:' || { printf '%s\n' "$reply" >&2; exit 1; }
kill -0 "$holder"
wait "$holder"
'@
    Set-PhysicalSQLFile $transaction
    $locks = @(
        @{Statement='SELECT pg_advisory_xact_lock(332033)'; Ready="locktype='advisory' AND classid=0 AND objid=332033"},
        @{Statement='LOCK TABLE v2_routing.interactions IN ACCESS EXCLUSIVE MODE'; Ready="relation='v2_routing.interactions'::regclass AND mode='AccessExclusiveLock'"}
    )
    foreach ($lock in $locks) {
        $lockProbe.Replace('__LOCK_HOLDER__',$lock.Statement).Replace('__LOCK_READY__',$lock.Ready).Replace("`r`n","`n") |
            & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
        if ($LASTEXITCODE -ne 0 -or (Invoke-PhysicalSQL $catalog) -cne $baseline -or (Invoke-PhysicalSQL $rows) -cne $business) {
            throw "A real held lock did not refuse the migration and preserve its preimage: $($lock.Statement)"
        }
    }
    Write-Output 'Installed renderer target and wrong database, server, and OID were refused. Real custody advisory and routing table locks refused the transaction while held.'

    $fault = [regex]::Replace($transaction,'(?im)^COMMIT;\s*$',"SELECT 1/0;`nCOMMIT;")
    Invoke-PhysicalSQL $fault '22012:'
    if ((Invoke-PhysicalSQL $catalog) -cne $baseline -or (Invoke-PhysicalSQL $rows) -cne $business) {
        throw 'A late injected SQL fault changed the preimage or left a global role behind.'
    }
    Write-Output 'A late injected SQL fault rolled back the complete catalog and global-role changes.'

    Invoke-PhysicalSQL $transaction | Out-Null
    $sealed = Invoke-PhysicalSQL $catalog
    $physicalReceipt = Invoke-PhysicalSQL $readback
    $freshRendererSQL = & $renderer -Readback -DatabaseOid $identity[1] -SystemIdentifier $identity[0] -CustodyWrapperSHA256 $custodyModules.WrapperSHA256
    $freshRenderedReceipt = Invoke-PhysicalSQL $freshRendererSQL
    if ($sealed -ceq $baseline -or (Invoke-PhysicalSQL $rows) -cne $business -or
        $physicalReceipt -cnotmatch '^1\|[a-f0-9]{64}\|[a-f0-9]{64}\|[a-f0-9]{64}\|[^|]+$' -or
        $freshRenderedReceipt -cne (($physicalReceipt -split '\|')[1..3] -join '|')) {
        throw 'The sealed schema did not commit or changed protected business rows.'
    }
    Invoke-PhysicalSQL $transaction | Out-Null
    if ((Invoke-PhysicalSQL $catalog) -cne $sealed -or (Invoke-PhysicalSQL $rows) -cne $business -or
        (Invoke-PhysicalSQL $readback) -cne $physicalReceipt -or (Invoke-PhysicalSQL $freshRendererSQL) -cne $freshRenderedReceipt) {
        throw 'The exact renderer replay changed the sealed catalog or business rows.'
    }
    Write-Output "Exact commit, private ACL checks, 21 empty RLS-protected ledgers, 66 unchanged retired bindings (14 neither, 17 media, 35 media/browser), and no-op replay passed. Sealed catalog SHA-256 $sealed."
    if ($EndReadiness -or $ReceiverReadiness) {
        $receiverEnrollment = if ($ReceiverReadiness) { $expectedEnrollment } else { '' }
        Test-PhysicalReceiverReadiness $freshRenderedReceipt $receiverEnrollment
    }
    if ($BrowserBindingEpoch) { Test-PhysicalBrowserBindingEpoch }
} finally {
    if ($uid) {
        $object = (Kube get namespace $namespace -o json) | ConvertFrom-Json
        if ($object.metadata.uid -cne $uid -or $object.metadata.labels.'projectpoutine.qa/sealed-physical' -cne $suffix) {
            throw 'Disposable namespace identity changed. Cleanup was refused.'
        }
        $delete = @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$uid}} | ConvertTo-Json -Compress
        $delete | & $kubectl @scope delete --raw "/api/v1/namespaces/$namespace" -f - | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Could not remove the exact disposable namespace.' }
        Kube wait --for=delete "namespace/$namespace" --timeout=65s | Out-Null
        Write-Output "Removed exact disposable physical release namespace $namespace by UID."
    }
    if ((Get-PhysicalIdentity $installed 'postgres-0' 'poutine_v2') -cne $sourceIdentity -or
        (Kube -n $installed get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUid -or
        (Get-InstalledPhysicalCatalog) -cne $sourceCatalog -or
        ($composedSourceReceipt -and (Get-ComposedInstalledReceipt) -cne $composedSourceReceipt)) {
        throw 'Installed PostgreSQL identity or catalog changed during the independent release rehearsal.'
    }
    Write-Output "Installed PostgreSQL identity and catalog SHA-256 $sourceCatalog matched before and after the rehearsal."
}
