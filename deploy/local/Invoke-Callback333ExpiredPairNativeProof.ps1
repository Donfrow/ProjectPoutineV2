[CmdletBinding()]
param(
    [Parameter(Mandatory)][string] $PlanPath,
    [switch] $Apply
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationLiveVoicePin.ps1')
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$pins = $stationDiagnosticImages.manual333Retry
$attempt = '17ab01da-f83e-43c3-a7ef-12771359dc48'
$interaction = '0c4db951-7f25-4feb-a6c6-e3aa3ed3b4f9'
$core = '90928bd8-9914-4ea4-8c56-296edc71b3f9'
$kube = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2','--request-timeout=25s')

function Invoke-ExactKube {
    & kubectl.exe @kube @args
    if ($LASTEXITCODE) { throw 'The original local V2 proof target refused the operation.' }
}

function Read-ExactPod {
    if ((Invoke-ExactKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
        (Invoke-ExactKube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $pins.postgresPod) {
        throw 'The original local PostgreSQL or Kubernetes endpoint changed.'
    }
    $pods = @((Invoke-ExactKube get pod -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items)
    if ($pods.Count -ne 1 -or $pods[0].metadata.uid -cne $pins.acceptanceVoicePod -or
        (Get-CallbackStationLiveVoicePin $pods[0]) -cne $pins.voice) { throw 'The original native proof workload changed.' }
    $name = $pods[0].metadata.name
    $native = @('exec',$name,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x')
    if ((Invoke-ExactKube @native 'global_getvar core_uuid' voice-switch) -cne $core -or
        (Invoke-ExactKube @native 'show channels count' voice-switch) -cnotcontains '0 total.') {
        throw 'Expected zero channels on the original FreeSWITCH core.'
    }
    $name
}

$planFile = Get-Item -LiteralPath $PlanPath -Force
$planName = "installed-callback332-$interaction.json"
if ($planFile.PSIsContainer -or $planFile.Length -lt 1 -or $planFile.Length -gt 4096 -or
    ($planFile.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
    $planFile.FullName -cne (Join-Path (Join-Path $root '.cache') $planName)) { throw 'The exact retained signed plan is unavailable.' }
$bytes = [IO.File]::ReadAllBytes($planFile.FullName)
$raw = [Text.UTF8Encoding]::new($false,$true).GetString($bytes)
$plan = $raw | ConvertFrom-Json
if (($plan | ConvertTo-Json -Compress) -cne $raw -or $plan.tenant -cne $pins.tenant -or $plan.runtime -cne $pins.runtime -or
    $plan.switchCore -cne $core -or $plan.interaction -cne $interaction -or $plan.voicePod -cne $pins.acceptanceVoicePod) {
    throw 'The canonical retained signed plan does not match the expired attempt.'
}
$planSQL = "convert_from(decode('$([Convert]::ToBase64String($bytes))','base64'),'UTF8')::jsonb"
$proofSQL = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333ExpiredPhysicalPair.sql')).Replace('__PLAN__',$planSQL)
$gate = @"
BEGIN READ ONLY;
SELECT concat_ws('|',p.attempt_id,p.station_leg,p.recipient_leg,to_char(k.commit_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US'))
FROM ($proofSQL) p
JOIN v2_voice.callback_physical_terminal_pilot_receipts t ON (t.tenant_id,t.attempt_id,t.station_leg,t.recipient_leg)=
  ('$($pins.tenant)',p.attempt_id,p.station_leg,p.recipient_leg)
JOIN v2_voice.callback_custody_attestations z ON (z.tenant_id,z.attempt_id,z.station_leg)=(t.tenant_id,t.attempt_id,t.station_leg)
JOIN v2_voice.callback_station_park_checkpoints k ON (k.tenant_id,k.attempt_id,k.switch_core,k.station_leg,k.sequence,k.digest,k.commit_at)=
  (z.tenant_id,z.attempt_id,t.switch_core,z.station_leg,z.park_sequence,z.park_digest,z.park_commit_at)
WHERE session_user='v2_bootstrap' AND current_user='v2_bootstrap'
  AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
  AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
  AND k.commit_at<t.bridge_commit_at AND k.commit_at<t.station_raw_at AND sha256(k.canonical_body)=k.digest
  AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('v2_callback_browser_link_runtime','v2_callback_station_service_executor',
    'v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness',
    'v2_callback_physical_custody_transfer') AND NOT rolcanlogin AND rolpassword IS NULL)=7;
ROLLBACK;
"@
$pod = Read-ExactPod
$reply = @($gate | & kubectl.exe @kube exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2)
$fields = $reply[0] -split '\|'
if ($LASTEXITCODE -or $reply.Count -ne 1 -or $fields.Count -ne 4 -or $fields[0] -cne $attempt -or
    $fields[1] -cne 'df679561-1351-4bb7-be65-4101092d56ab' -or $fields[2] -cne '4202b0c4-9b81-40a2-bb97-8c8fc47341f3' -or
    $fields[3] -cnotmatch '\A\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{6}\z') { throw 'The original exact native Park and paired terminal proof did not match.' }
if (!$Apply) { Write-Output 'Exact expired pair native retirement proof is ready.'; return }

$probe = Join-Path $root '.cache/ppv2-333-installed-candidate/expired-pair-native-02'
$nativeProbeSHA256 = $pins.expiredPairNativeProbeSHA256
if ($nativeProbeSHA256 -cnotmatch '\A(?!0{64}\z)[a-f0-9]{64}\z' -or (Get-FileHash -LiteralPath $probe).Hash.ToLowerInvariant() -cne $nativeProbeSHA256 -or
    (Read-ExactPod) -cne $pod) { throw 'The exact reviewed retirement probe or Voice target changed.' }
$remote = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test "$(/opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch)" = "$2"
umask 077
probe=$(mktemp /voice-runtime/.station-expired-retire.XXXXXXXX)
trap 'rm -f -- "$probe"' EXIT
cat > "$probe"
test "$(sha256sum "$probe" | cut -d ' ' -f 1)" = "$1"
chmod 0500 "$probe"
cd /station-executor
test "$(stat -c '%u:%g:%a' .)" = 65532:65532:700
scope=/station-relay-control/input/scope.json
test ! -L "$scope" && test "$(stat -c '%u:%g:%a:%h' "$scope")" = 65532:65532:400:1
pending=$(mktemp .retirement-plan.XXXXXXXX)
trap 'rm -f -- "$probe" "$pending"' EXIT
{ printf '{"scope":'; cat "$scope"; printf ',"stationLeg":"%s","recipientLeg":"%s","stationCommitAt":"%s"}' "$3" "$4" "$5"; } > "$pending"
test "$(wc -c < "$pending")" -le 2048
chmod 0400 "$pending"
if test -e manual-retirement.json; then
    test ! -L manual-retirement.json && cmp -s "$pending" manual-retirement.json
else
    ln -- "$pending" manual-retirement.json
fi
rm -f -- "$pending"
V2_CALLBACK_STATION_MANUAL_RETIREMENT=recovery-02 "$probe" station-retire-manual-generation
'@
$shell = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes($remote.Replace("`r",'')))
$nativeAt = ($fields[3] -creplace '0+$','' -creplace '\.$','') + 'Z'
$config = Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$command = '"eval \"$(printf %s ' + $shell + ' | base64 -d)\""'
$start = [Diagnostics.ProcessStartInfo]::new()
$start.FileName = (Get-Command kubectl.exe).Source
$start.Arguments = "--kubeconfig `"$config`" --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 --request-timeout=25s " +
    "exec -i $pod -c voice-switch -- /bin/sh -ec $command sh $nativeProbeSHA256 $core $($fields[1]) $($fields[2]) $nativeAt"
$start.UseShellExecute = $false
$start.CreateNoWindow = $true
$start.RedirectStandardInput = $true
$start.RedirectStandardOutput = $true
$start.RedirectStandardError = $true
$child = [Diagnostics.Process]::Start($start)
try {
    $stdout = $child.StandardOutput.ReadToEndAsync()
    $stderr = $child.StandardError.ReadToEndAsync()
    $file = [IO.File]::OpenRead($probe)
    try {
        $copy = $file.CopyToAsync($child.StandardInput.BaseStream)
        if (!$copy.Wait(8000)) { throw 'The exact retirement probe upload timed out.' }
    } finally { $file.Dispose(); $child.StandardInput.Close() }
    if (!$child.WaitForExit(22000) -or $child.ExitCode -ne 0 -or !$stdout.IsCompleted -or !$stderr.IsCompleted) {
        throw 'The exact native retirement probe did not exit successfully.'
    }
    $ack = $stdout.Result.TrimEnd("`r","`n")
} finally {
    if (!$child.HasExited) { $child.Kill() }
    $child.Dispose()
}
if ($ack -cne "STATION_MANUAL_GENERATION_RETIRED $attempt $($pins.runtime)" -or
    (Read-ExactPod) -cne $pod) { throw 'The original native retirement acknowledgment was not verified.' }
$ack
