[CmdletBinding()]
param([switch] $Apply)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$kube = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2')
$pg = @('exec','-i','postgres-0','--','psql','-XqAtw','-v','ON_ERROR_STOP=1','-U','v2_bootstrap','-d','poutine_v2')
$digest = '61f15321c79e4ec4662577190a7545437ffd351d61edc0e73592c2c40f83bec5'
$source = [IO.File]::ReadAllText((Join-Path $root 'internal/voice/callback_local_manual_deferral_settlement.sql')).Replace("`r`n","`n")
$hash = [Security.Cryptography.SHA256]::Create()
try { $actual = [BitConverter]::ToString($hash.ComputeHash([Text.Encoding]::UTF8.GetBytes($source))).Replace('-','').ToLowerInvariant() }
finally { $hash.Dispose() }
if ($actual -cne $digest) { throw 'Expected the reviewed manual settlement migration.' }

function Invoke-PinnedKube {
    & kubectl @kube @args
    if ($LASTEXITCODE) { throw 'The pinned V2 operation failed.' }
}

function Read-HealthyDarkRuntime {
    if ((Invoke-PinnedKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472') {
        throw 'Expected the local V2 Kubernetes API.'
    }
    $db = Invoke-PinnedKube get pod postgres-0 -o json | ConvertFrom-Json
    if ($db.metadata.uid -cne '36740ce8-b923-4849-82e0-903180fd8c94' -or $db.metadata.deletionTimestamp -or
        $db.status.containerStatuses.Count -ne 1 -or !$db.status.containerStatuses[0].ready -or
        $db.status.containerStatuses[0].imageID -cne 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37') {
        throw 'Unexpected installed PostgreSQL Pod.'
    }
    $deployments = (Invoke-PinnedKube get deployment voice-switch platform-tenant platform-system callback-deferral -o json | ConvertFrom-Json).items
    if ($deployments.Count -ne 4 -or @($deployments.spec.template.spec.containers.env |
            Where-Object name -CMatch '^V2_CALLBACK_(CALL_LATER|PLATFORM_PREFLIGHT|NO_ANSWER)').Count) {
        throw 'A 3.33 callback-producing feature is configured.'
    }
    $worker = @($deployments | Where-Object { $_.metadata.name -ceq 'callback-deferral' })
    if ($worker.Count -ne 1 -or $worker[0].status.readyReplicas -ne 1 -or
        $worker[0].spec.template.spec.containers[0].image -cne 'docker.io/projectpoutine-v2/callback-deferral@sha256:0a10a829ca973df37782b8a7edd9afbde89a4df19ba28e065b4d400a5c3e99f4') {
        throw 'The reviewed due worker is not Ready.'
    }
    $check = @('exec','deployment/callback-deferral','-c','worker','--','/callbackdeferral','--check')
    Invoke-PinnedKube @check | Out-Null
    ($deployments | Sort-Object { $_.metadata.name } | ForEach-Object { "$($_.metadata.uid):$($_.metadata.generation)" }) -join '|'
}

$before = Read-HealthyDarkRuntime
$guard = @'
DO $guard$
BEGIN
    IF session_user<>'v2_bootstrap' OR current_database()<>'poutine_v2' OR inet_server_addr() IS NOT NULL
       OR (SELECT system_identifier::text FROM pg_control_system())<>'7714077369538420775'
       OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384
       OR obj_description('v2_voice.callback_local_deferral_install'::regclass) IS DISTINCT FROM
          '3.33 reviewed catalog e00a57dfa8082ad900826c324bd6e68b67fdd2f8d7028e2d21b2923ec8d3e4bd'
       OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy)
       OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
       OR EXISTS (SELECT FROM v2_voice.callback_local_manual_deferral_receipts)
       OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
       OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
       OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
       OR (SELECT count(DISTINCT usename) FROM pg_stat_activity WHERE datname='poutine_v2' AND
           usename IN ('v2_callback_deferral_scan_runtime','v2_callback_deferral_mutate_runtime'))<>2
    THEN RAISE EXCEPTION 'The pinned V2 catalog is not idle with the due worker authenticated'; END IF;
END;
$guard$;
'@
$preserve = @'
DO $history$
BEGIN
    PERFORM set_config('app.current_tenant','f11a134e-a45b-4e7c-b30e-dd50bade68f1',true);
    IF NOT EXISTS (SELECT FROM v2_voice.callback_reservations AS r
        JOIN LATERAL v2_voice.callback_physical_completion_scope(r.tenant_id,r.agent_id,r.attempt_id,r.session_hash) AS s ON true
        JOIN LATERAL v2_voice.callback_physical_completion_receipt(r.tenant_id,r.agent_id,r.attempt_id,
            s.linked_interaction,s.original_queue,s.wrap_revision,s.pickup_event,s.wrap_event,s.receipt_digest) AS h ON true
        WHERE r.attempt_id='2593a43f-6d51-496d-ba2f-7525ece6fb5f' AND r.state='completed' AND s.work_state='callback_completed'
            AND s.receipt_digest=decode('185be9bfab2a631a299bdeaaac0eca39d83af6b474d135413dfc428d24b497bc','hex')
            AND h.request_id='9a50dae1-f06f-43bb-b134-582e8b02347a' AND h.revision=6)
    THEN RAISE EXCEPTION 'The retired 3.32 completion history changed'; END IF;
END;
$history$;
'@
$acl = @'
SELECT encode(sha256(convert_to(prosrc,'UTF8')),'hex') FROM pg_proc
WHERE oid='v2_voice.installed_apply_callback_call_later(uuid,uuid,uuid,uuid,uuid,bigint,bytea,uuid)'::regprocedure
  AND proowner='v2_callback_deferral_source_definer'::regrole AND prosecdef
  AND ARRAY(SELECT pg_get_userbyid(x.grantee)::text FROM aclexplode(proacl) AS x WHERE x.privilege_type='EXECUTE' ORDER BY 1)=
      ARRAY['v2_callback_deferral_source_definer','v2_routing'];
'@
$base = '60b95979f17c766f7f88baed5eac0f6988e02d4b2b2abe1e213ef8ac866e349f'
$expected = 'ebc574a6f970cbcb482fac5b749efc944d202a782d3c2c991600a0fdc15b84c3'
$pre = "BEGIN READ ONLY;`n$guard`n$preserve`n$acl`nROLLBACK;" | & kubectl @kube @pg
if ($LASTEXITCODE -or $pre -cnotin @($base,$expected)) { throw 'The original installed Call Later catalog or grants do not match.' }
if (!$Apply) { Write-Output 'Verified the dark installed V2 manual-settlement target.'; return }

$begin = @'
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
SET LOCAL synchronous_commit=on;
SET LOCAL client_min_messages=warning;
SELECT pg_advisory_xact_lock(963634) AS global_lock \gset
SELECT pg_advisory_xact_lock(hashtextextended('f11a134e-a45b-4e7c-b30e-dd50bade68f1',963634)) AS tenant_lock \gset
'@
if ($pre -ceq $base) {
    "$begin`n$guard`n$preserve`n$source`n$guard`n$preserve`nCOMMIT;" | & kubectl @kube @pg | Out-Null
    if ($LASTEXITCODE) { throw 'Manual settlement did not commit.' }
}
$after = "BEGIN READ ONLY;`n$guard`n$preserve`n$acl`nROLLBACK;" | & kubectl @kube @pg
if ($LASTEXITCODE -or $after -cne $expected -or (Read-HealthyDarkRuntime) -cne $before) {
    throw 'Installed manual settlement or unchanged runtime readback failed.'
}
Write-Output 'Manual Call Later settlement installed. Verified exact SQL, legacy Complete replay, dark features and the authenticated due worker.'
