[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string]$Attempt,
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string]$Runtime,
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string]$CallLaterRequest,
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string]$VoicePodUID,
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string]$Core,
    [Parameter(Mandatory)][string]$PlanPath,
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:[a-f0-9]{64})\z')][string]$TerminalDigest,
    [ValidateSet('333dec1601','333dec1602','333dec1603')][string]$AcceptanceScope = '333dec1601',
    [switch]$Apply
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$profiles = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
$pins = @($profiles.manual333,$profiles.manual333Retry,$profiles.manual333Next) | Where-Object scope -CEQ $AcceptanceScope
$tenant = $pins.tenant
$queue = $pins.queue
$binding = $pins.binding
$postgresUID = '36740ce8-b923-4849-82e0-903180fd8c94'
$uuid = '\A(?-i:(?!00000000-0000-0000-0000-000000000000)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z'
$kube = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2','--request-timeout=20s')
if ($pins.scope -cne $AcceptanceScope -or @(@($tenant,$queue,$binding) -cnotmatch $uuid).Count -or
    ($pins.runtime -and $pins.runtime -cne $Runtime) -or $pins.rollout -cnotmatch '\A[a-f0-9]{10}\z' -or
    $pins.voice -cnotmatch '^docker\.io/projectpoutine-v2/voice@sha256:[a-f0-9]{64}$' -or
    $pins.voicewatchSHA256 -cnotmatch '^[a-f0-9]{64}$') { throw 'The exact manual acceptance release pins changed.' }
$planDir = Get-Item -LiteralPath (Join-Path $root '.cache') -Force
$planFile = Get-Item -LiteralPath $PlanPath -Force
if ($planFile.PSIsContainer -or $planFile.Length -lt 1 -or $planFile.Length -gt 4096 -or
    ($planFile.Attributes -band [IO.FileAttributes]::ReparsePoint) -or ($planDir.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
    $planFile.DirectoryName -cne $planDir.FullName) { throw 'The exact local acceptance plan file is unavailable.' }
$planBytes = [IO.File]::ReadAllBytes($planFile.FullName)
if ($planBytes.Length -ne $planFile.Length) { throw 'The local acceptance plan changed while reading.' }
$planText = [Text.UTF8Encoding]::new($false,$true).GetString($planBytes)
$plan = $planText | ConvertFrom-Json
$keys = 'tenant|binding|queue|observation|generation|voicePod|switchCore|adapterBoot|launcherLeaf|adapterLeaf|claimLeaf|witnessLeaf|interaction|agent|sessionFingerprint|reserveRequest|prepareRequest|runtime|nativeRequest|adapterGrant|tokenDigest|offerRevision'
if (($plan.PSObject.Properties.Name -join '|') -cne $keys -or ($plan | ConvertTo-Json -Compress) -cne $planText -or
    $plan.interaction -cnotmatch $uuid -or $planFile.Name -cne "installed-callback332-$($plan.interaction).json" -or
    $plan.tenant -cne $tenant -or $plan.binding -cne $binding -or $plan.queue -cne $queue -or $plan.runtime -cne $Runtime -or
    $plan.voicePod -cne $VoicePodUID -or $plan.switchCore -cne $Core) { throw 'The original canonical Station plan does not match the manual retirement scope.' }

function Invoke-ManualTarget {
    $result = & kubectl @kube @args
    if ($LASTEXITCODE) { throw 'The exact manual acceptance Kubernetes read failed.' }
    return $result
}

function Assert-ManualRetirementWorkloads {
    if ((Invoke-ManualTarget config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472') {
        throw 'The local V2 Kubernetes endpoint changed.'
    }
    $db = Invoke-ManualTarget get pod postgres-0 -o json | ConvertFrom-Json
    $pods = (Invoke-ManualTarget get pod -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items
    $voice = @($pods | Where-Object { $_.metadata.uid -ceq $VoicePodUID })
    if ($db.metadata.uid -cne $postgresUID -or $db.metadata.deletionTimestamp -or !$db.status.containerStatuses[0].ready -or
        $db.status.containerStatuses[0].imageID -cne 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37' -or
        @($pods).Count -ne 1 -or $voice.Count -ne 1 -or $voice[0].metadata.deletionTimestamp -or
        $voice[0].metadata.annotations.'projectpoutine.station-physical-rollout' -cne $pins.rollout) {
        throw 'The pinned PostgreSQL or Voice target changed.'
    }
    $spec = @($voice[0].spec.containers | Where-Object name -CEQ 'voice-switch')
    $status = @($voice[0].status.containerStatuses | Where-Object name -CEQ 'voice-switch')
    $uid = $spec[0].securityContext.runAsUser
    $gid = $spec[0].securityContext.runAsGroup
    if ($null -eq $uid) { $uid = $voice[0].spec.securityContext.runAsUser }
    if ($null -eq $gid) { $gid = $voice[0].spec.securityContext.runAsGroup }
    if ($spec.Count -ne 1 -or $status.Count -ne 1 -or !$status[0].ready -or $status[0].imageID -cne $pins.voice -or
        $spec[0].image -cne $pins.voice -or $uid -ne 65532 -or $gid -ne 65532) {
        throw 'The original signer container no longer has the exact image and Unix identity.'
    }
    return $voice[0].metadata.name
}

$arguments = @('-v',"tenant=$tenant",'-v',"queue=$queue",'-v',"binding=$binding",'-v',"attempt=$Attempt",'-v',"runtime=$Runtime",
    '-v',"request=$CallLaterRequest",'-v',"voice_pod=$VoicePodUID",'-v',"core=$Core",'-v',"terminal_digest=$TerminalDigest")
$encodedPlan = [Convert]::ToBase64String($planBytes)
$planSQL = "convert_from(decode('$encodedPlan','base64'),'UTF8')::jsonb"
$proof = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333ManualRetirement.sql')).Replace("`r`n","`n")
$proof = $proof.Replace("decode(:'plan_digest','hex')", "sha256(convert_to(($planSQL)::text,'UTF8'))")
$guard = @'
DO $guard$
BEGIN
    IF session_user<>'v2_bootstrap' OR current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2' OR
       (SELECT system_identifier FROM pg_control_system())<>7714077369538420775 OR
       (SELECT oid FROM pg_database WHERE datname=current_database())<>16384 THEN
        RAISE EXCEPTION 'Unexpected installed retirement database';
    END IF;
END;
$guard$;
'@
function Invoke-ManualRetirementSQL([string]$SQL) {
    $null = Assert-ManualRetirementWorkloads
    $output = @($SQL | & kubectl @kube exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 @arguments)
    if ($LASTEXITCODE -or $output.Count -ne 1) { throw 'Expected one exact manual retirement database result.' }
    return $output[0]
}

$read = @"
BEGIN READ ONLY;
$guard
SELECT json_build_object('attempt',attempt_id,'runtime',runtime_id,'station',station_leg,'recipient',recipient_leg,
    'stationCommitUTC',to_char(station_commit_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US'),
    'retired',retired_at,'drained',drained_at)
FROM ($proof) exact;
ROLLBACK;
"@
$target = Invoke-ManualRetirementSQL $read | ConvertFrom-Json
if ($target.attempt -cne $Attempt -or $target.runtime -cne $Runtime -or $target.station -cnotmatch $uuid -or
    $target.recipient -cnotmatch $uuid -or $target.station -ceq $target.recipient -or
    $target.stationCommitUTC -cnotmatch '^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{6}$') { throw 'The exact manual retirement proof changed.' }
if ($target.retired -or $target.drained) {
    if (!$target.retired -or $target.retired -cne $target.drained) { throw 'The runtime was partially retired.' }
    Write-Output "Manual Station retirement verified $Attempt $Runtime."
    return
}
if (!$Apply) { Write-Output "Exact manual Station retirement is ready $Attempt $Runtime."; return }

$name = Assert-ManualRetirementWorkloads
$publisher = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test "$(sha256sum /opt/freeswitch/bin/voicewatch | cut -d ' ' -f 1)" = "$1"
test "$(/opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch)" = "$2"
cd /station-executor
test "$(stat -c '%u:%g:%a' .)" = 65532:65532:700
scope=/station-relay-control/input/scope.json
test ! -L "$scope"
test "$(stat -c '%F:%u:%g:%a:%h' "$scope")" = 'regular file:65532:65532:400:1'
test ! -e manual-retirement.json
test ! -L manual-retirement.json
pending=$(mktemp .manual-retirement.XXXXXXXX)
trap 'rm -f -- "$pending"' EXIT
{
    printf '{"scope":'
    cat "$scope"
    printf ',"stationLeg":"%s","recipientLeg":"%s","stationCommitAt":"%s"}' "$3" "$4" "$5"
} > "$pending"
test "$(wc -c < "$pending")" -le 2048
chmod 0400 "$pending"
ln -- "$pending" manual-retirement.json
rm -f -- "$pending"
V2_CALLBACK_STATION_MANUAL_RETIREMENT=1 /opt/freeswitch/bin/voicewatch station-retire-manual-generation
'@
# The Go writer canonicalizes RFC 3339 fractional seconds by omitting trailing zeroes.
$nativeAt = ($target.stationCommitUTC -creplace '0+$','' -creplace '\.$','') + 'Z'
$encodedPublisher = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($publisher.Replace("`r`n","`n")))
$publisherCommand = "printf %s $encodedPublisher | base64 -d | /bin/sh -se -- $($pins.voicewatchSHA256) $Core $($target.station) $($target.recipient) $nativeAt"
$reply = @(Invoke-ManualTarget exec $name -c voice-switch '--' /bin/sh -ec $publisherCommand)
if ($reply.Count -ne 1 -or $reply[0] -cne "STATION_MANUAL_GENERATION_RETIRED $Attempt $Runtime") {
    throw 'The original native generation did not return an exact retirement acknowledgment.'
}
if ((Assert-ManualRetirementWorkloads) -cne $name -or
    (Invoke-ManualTarget exec $name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $Core) {
    throw 'The original Voice Pod or native core changed after the retirement acknowledgment.'
}

$commit = @"
BEGIN;
SET LOCAL lock_timeout='250ms';
SET LOCAL synchronous_commit=on;
$guard
SELECT pg_advisory_xact_lock(963634) AS retired_global_lock \gset
SELECT pg_advisory_xact_lock(hashtextextended(:'tenant',963634)) AS retired_tenant_lock \gset
WITH qualified AS MATERIALIZED ($proof), stamped AS (
    UPDATE v2_voice.callback_station_runtimes v SET retired_at=statement_timestamp(),drained_at=statement_timestamp()
    FROM qualified e WHERE (v.tenant_id,v.runtime_id,v.switch_core,v.adapter_boot,v.observation_id,v.binding,v.queue_id)
        =(e.tenant_id,e.runtime_id,e.switch_core,e.adapter_boot,e.observation_id,e.binding,e.queue_id)
      AND v.retired_at IS NULL AND v.drained_at IS NULL
    RETURNING v.tenant_id,v.runtime_id
)
SELECT count(*)=1 AS exact_retired FROM stamped \gset
\if :exact_retired
\else
DO `$$ BEGIN RAISE EXCEPTION 'The exact manual runtime changed before retirement'; END `$$;
\endif
COMMIT;
SELECT 'retired';
"@
if ((Invoke-ManualRetirementSQL $commit) -cne 'retired') { throw 'Exact manual runtime retirement did not commit.' }
$final = Invoke-ManualRetirementSQL $read | ConvertFrom-Json
if (!$final.retired -or $final.retired -cne $final.drained) { throw 'The exact runtime retirement readback changed.' }
Write-Output "Manual Station retirement verified $Attempt $Runtime."
