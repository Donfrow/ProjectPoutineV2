[CmdletBinding()]
param([switch] $Apply, [switch] $Retry, [switch] $Ninth, [switch] $Tenth, [switch] $Eleventh)
if (@($Retry,$Ninth,$Tenth,$Eleventh | Where-Object IsPresent).Count -gt 1) { throw 'Choose a single prepared successor.' }

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Switch-CallbackStationPhysicalWorkerTenant.ps1')
$profiles = Get-Content -Raw (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') | ConvertFrom-Json
$old = $profiles.installedNoAnswer333
$next = $profiles.installedNoAnswer333Successor
$expectedScope = '333dec1607'
if ($Eleventh) {
    . (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')
    $old = Get-Callback333TenthIdentity
    $next = Get-Callback333EleventhIdentity
    $expectedScope = '333dec1611'
} elseif ($Tenth) {
    . (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')
    $old = Get-Callback333NinthIdentity
    $next = Get-Callback333TenthIdentity
    $expectedScope = '333dec1610'
} elseif ($Ninth) {
    . (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')
    $old = Get-Callback333RetryIdentity
    $next = Get-Callback333NinthIdentity
    $expectedScope = '333dec1609'
} elseif ($Retry) {
    . (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')
    $old = Get-Callback333SuccessorIdentity
    $next = Get-Callback333RetryIdentity
    $expectedScope = '333dec1608'
}
$uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
if ($next.replacementScope -cne $expectedScope -or $next.tenant -cnotmatch $uuid -or $next.runtime -cnotmatch $uuid -or
    $next.generation -cnotmatch $uuid -or $next.tenant -ceq $old.tenant -or $next.runtime -ceq $old.runtime -or
    $next.generation -ceq $old.generation -or $next.nativeSecret -cne ('callback-station-native-' + $next.runtime.Replace('-','').Substring(0,12))) {
    throw 'Missing or reused 07 native preparation identity.'
}
$k = @('--kubeconfig',(Join-Path $PSScriptRoot '../../bin/projectpoutine-v2/kubeconfig.yaml'),
    '--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2','--request-timeout=10s')
function Invoke-NativeRead {
    $output = & kubectl.exe @k @args 2>$null
    if ($LASTEXITCODE) { throw 'Could not verify the dedicated V2 native preparation boundary.' }
    $output
}
function Assert-QuietNativeTarget($pod,$runtime) {
    $route = Invoke-NativeRead get configmap voice-route-config -o json | ConvertFrom-Json
    $delivery = Invoke-NativeRead exec $pod -c voice-observer '--' /opt/freeswitch/bin/voicewatch delivery-status | ConvertFrom-Json
    $snapshot = Invoke-NativeRead exec $pod -c voice-observer '--' /opt/freeswitch/bin/voicewatch snapshot | ConvertFrom-Json
    if ($route.metadata.labels.'projectpoutine.version' -cne 'v2' -or $route.data.generation -or
        $route.data.mediaEnabled -ceq 'true' -or $route.data.browserEnabled -ceq 'true' -or
        $delivery.pending -ne 0 -or @($snapshot.observations | Where-Object state -CEQ 'open').Count -or
        (Invoke-NativeRead exec $pod -c voice-switch '--' cat /voice-runtime/station-qa-runtime) -cne $runtime -or
        (Invoke-NativeRead get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne '86ef0fae-7166-41d5-9391-5ddd881b969b') {
        throw 'Native preparation requires a closed route and no pending observations.'
    }
    if ($runtime -ceq $old.runtime) {
        if ((Invoke-NativeRead exec $pod -c voice-observer '--' printenv VOICE_BINDING_GENERATION) -cne $old.binding) {
            throw 'The former observer binding changed.'
        }
    } elseif ($delivery.enabled -or $delivery.mediaEnabled -or $delivery.observing) { throw 'The new observer is active.' }
    if (($Retry -or $Ninth -or $Tenth -or $Eleventh) -and $runtime -ceq $old.runtime) {
        $hashes = Invoke-NativeRead exec $pod -c voice-switch '--' sha256sum /station-executor/provision.json /station-sip-plan/browser.json /station-witness-provision/scope.json
        if ($Eleventh) {
            if (($hashes -join '|') -cne ('64fdef9725b40600ef8f0548cfe1d1809f8e78d1564d2d249eebeb6b8c021e12  /station-executor/provision.json|' +
                '683ebb5e5d9c6e7f38b6e62087d2fd9b1b8bcdb17de38db763dba6b6093ffaa4  /station-sip-plan/browser.json|' +
                '724939cb5f1364064c7febb65f286b1881f5654fe1a4c4b90b8c326b543d601a  /station-witness-provision/scope.json')) {
                throw 'The retained 10 inputs changed.'
            }
        } elseif ($Tenth) {
            if (($hashes -join '|') -cne ('d12b2968c729c5867559cb20fe302614e43a299aa59b35a23c0fd3656e995493  /station-executor/provision.json|' +
                '6166fc3818719a773427033ae348f2df1df3c5d59ea6db76d1f01ff2432308ce  /station-sip-plan/browser.json|' +
                'eccef0aab1102323566ba1c3fb636a2342aa179a57e93689e0a0ddcdc3481f7e  /station-witness-provision/scope.json')) {
                throw 'The retained 09 Park inputs changed.'
            }
        } elseif ($Ninth) {
            if (($hashes -join '|') -cne ('339bfc26da92725cc3632ab2325ecee284d2e119264e4ab0499e4f7b4ff4dbf1  /station-executor/provision.json|' +
                '3019e7c7e04863da6ee7aaf67c3acaa715773ea91df028addece482b00dd50b2  /station-sip-plan/browser.json|' +
                '98bd280631d92d8b8b292d3db1df0f7422c7fd598f4536eeccf3083b5c58c5c0  /station-witness-provision/scope.json')) {
                throw 'The retained 08 Park inputs changed.'
            }
        } elseif (($hashes -join '|') -cne ('c0a2f449c4481708def7efe0305371ce2a704a5cfeb8f51b964142e070bdcd0b  /station-executor/provision.json|' +
            '32253e4656964cc4104e65920100489d6ed1e6da32f31941df58fe8dfd19863b  /station-sip-plan/browser.json|' +
            '2a18a71f39244ea704082044134844a52fb04bc6936be7a22a8c3656257c30ba  /station-witness-provision/scope.json')) {
            throw 'The retained 07 claim inputs changed.'
        }
    } else {
        Invoke-NativeRead exec $pod -c voice-switch '--' /bin/sh -ec 'test ! -e /station-executor/provision.json && test ! -e /station-sip-plan/browser.json && test ! -s /station-witness-provision/scope.json' | Out-Null
    }
    if ($Retry -or $Ninth -or $Tenth -or $Eleventh) {
        $proof = if ($Eleventh) { Get-Callback333EleventhProof } elseif ($Tenth) { Get-Callback333TenthProof } elseif ($Ninth) { Get-Callback333NinthProof } else { Get-Callback333RetryProof }
        $verified = "BEGIN READ ONLY; SET LOCAL jit=off; SET LOCAL join_collapse_limit=1;`n$proof;`nROLLBACK;" | & kubectl.exe @k exec -i postgres-0 '--' env 'PGOPTIONS=-c jit=off -c join_collapse_limit=1 -c from_collapse_limit=1 -c work_mem=256kB' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
        if ($LASTEXITCODE -or $verified -cne 't') { throw 'The retired 07 claim did not verify.' }
    }
    $query = @"
BEGIN READ ONLY;
SELECT (SELECT system_identifier FROM pg_control_system())=7714077369538420775
   AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
   AND NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled)
   AND EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,generation,queue_id)=
       ('$($old.tenant)','$($old.binding)','$($old.queue)') AND NOT enabled AND drained)
   AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
   AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
   AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL OR runtime_id='$($next.runtime)')
   AND EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE tenant_id='$($old.tenant)' AND runtime_id='$($old.runtime)'
       AND retired_at IS NOT NULL AND drained_at IS NOT NULL)
   AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
   AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
   AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>clock_timestamp());
ROLLBACK;
"@
    if ((Invoke-NativeRead exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $query) -cne 't') {
        throw 'The original station retirement or fresh runtime test failed.'
    }
}
function Read-NativePredecessor {
    if (!$Retry -and !$Ninth -and !$Tenth -and !$Eleventh) { return (& (Join-Path $PSScriptRoot 'Test-Callback333RestartGuard.ps1') | ConvertFrom-Json) }
    $source = & (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') -VoicePodUID $old.podUID -RolloutScope $old.rollout | ConvertFrom-Json
    if ($source.core -cne $old.acceptanceVoiceCore -or $source.configUID -cne $next.predecessorSipUID -or
        (Invoke-NativeRead exec $old.pod -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch) -cnotcontains '0 total.') {
        throw 'Expected the exact idle 07 switch.'
    }
    [pscustomobject]@{pod=$old.pod;podUID=$source.voicePod;core=$source.core}
}
$guard = Read-NativePredecessor
Assert-QuietNativeTarget $guard.pod $old.runtime
$deployment = Invoke-NativeRead get deployment voice-switch -o json | ConvertFrom-Json
if ($deployment.metadata.uid -cne $old.deploymentUID -or $deployment.spec.strategy.type -cne 'Recreate' -or
    (Get-CallbackStationPhysicalRekeySHA256 $deployment.spec.template) -cne $old.acceptanceVoiceTemplateSHA256) {
    throw 'The reviewed Voice template changed.'
}
$plan = New-CallbackStationNativePreparePatch $deployment $old.nativeSecret $next.nativeSecret
$digest = Get-CallbackStationPhysicalRekeySHA256 $plan.Replacement
$original = Invoke-NativeRead get secret $old.nativeSecret -o json | ConvertFrom-Json
$keys = @('station-qa-key','station-bridge-key','station-recipient-admission-key','station-recipient-receipt-signing-seed',
    'station-physical-end-key','station-connected-media-key','station-qa-runtime')
if ($original.metadata.uid -cne $old.nativeSecretUID -or !$original.immutable -or $original.type -cne 'Opaque' -or
    $original.metadata.deletionTimestamp -or $original.metadata.labels.'projectpoutine.callback-tenant' -cne $old.tenant -or
    (($original.data.PSObject.Properties.Name | Sort-Object) -join '|') -cne (($keys | Sort-Object) -join '|') -or
    [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($original.data.'station-qa-runtime')) -cne $old.runtime) {
    throw 'The predecessor native credential anchor changed.'
}
# Keep the installed switch keys, matching Invoke-ManualRetryNativePrepare. Only the runtime changes.
$data = $original.data
$data.'station-qa-runtime' = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes($next.runtime))
$secret = @{apiVersion='v1';kind='Secret';type='Opaque';immutable=$true;data=$data
    metadata=@{namespace='projectpoutine-v2';name=$next.nativeSecret;labels=@{'projectpoutine.version'='v2'
        'projectpoutine.callback-tenant'=$next.tenant;'projectpoutine.callback-replacement'=$next.replacementScope}}}
function Assert-SuccessorSecret($value) {
    if (!$value.immutable -or $value.type -cne 'Opaque' -or $value.metadata.name -cne $next.nativeSecret -or
        $value.metadata.deletionTimestamp -or $value.metadata.labels.'projectpoutine.callback-tenant' -cne $next.tenant -or
        $value.metadata.labels.'projectpoutine.callback-replacement' -cne $expectedScope -or
        @($value.data.PSObject.Properties).Count -ne $keys.Count) { throw 'Fresh native Secret metadata changed.' }
    foreach ($key in $keys) {
        if ($value.data.$key -cne $data.$key) { throw 'Fresh native Secret contents changed.' }
    }
}
function New-SuccessorSecret([string] $mode) {
    $value = (ConvertTo-Json $secret -Depth 10 -Compress) | kubectl.exe @k create "--dry-run=$mode" -f - -o json 2>$null
    if ($LASTEXITCODE) { throw 'The 07 immutable native Secret was not acknowledged.' }
    $created = $value | ConvertFrom-Json
    Assert-SuccessorSecret $created
    $created.metadata.uid
}
$file = [IO.Path]::GetTempFileName()
try {
    [IO.File]::WriteAllText($file,(ConvertTo-CallbackStationPhysicalRekeyJson $plan.Patch))
    $patch = @('patch','deployment','voice-switch','--type=json','--patch-file',$file,'-o','json')
    $preview = Invoke-NativeRead @patch --dry-run=server | ConvertFrom-Json
    if ((Get-CallbackStationPhysicalRekeySHA256 $preview.spec.template) -cne $digest) { throw 'Unexpected Voice admission.' }
    $found = Invoke-NativeRead get secret $next.nativeSecret --ignore-not-found -o json
    if ($found) { Assert-SuccessorSecret ($found | ConvertFrom-Json) } else { $null = New-SuccessorSecret server }
    if (!$Apply) { return "Verified $expectedScope native preparation preview $digest" }
    if (!$found) { $null = New-SuccessorSecret none }
    $created = Invoke-NativeRead get secret $next.nativeSecret -o json | ConvertFrom-Json
    Assert-SuccessorSecret $created
    $null = Read-NativePredecessor
    Assert-QuietNativeTarget $guard.pod $old.runtime
    Invoke-NativeRead @patch | Out-Null
    Invoke-NativeRead rollout status deployment/voice-switch --timeout=180s --request-timeout=190s | Out-Null
    $pods = @((Invoke-NativeRead get pod -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items)
    $live = $pods[0]
    $rs = Invoke-NativeRead get rs $live.metadata.ownerReferences[0].name -o json | ConvertFrom-Json
    $core = Invoke-NativeRead exec $live.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch
    if ($pods.Count -ne 1 -or $live.metadata.uid -ceq $guard.podUID -or $core -cnotmatch $uuid -or $core -ceq $guard.core -or
        $rs.metadata.ownerReferences[0].uid -cne $old.deploymentUID -or $rs.metadata.uid -cne $live.metadata.ownerReferences[0].uid -or
        @($live.status.containerStatuses).Count -ne 27 -or @($live.status.initContainerStatuses).Count -ne 6 -or
        @($live.status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $old.voice }).Count -or
        @($live.status.initContainerStatuses | Where-Object { $_.state.terminated.exitCode -ne 0 -or $_.imageID -cne $old.voice }).Count -or
        (Get-CallbackStationPhysicalRekeySHA256 (Invoke-NativeRead get deployment voice-switch -o json | ConvertFrom-Json).spec.template) -cne $digest) {
        throw 'The new native station did not converge. Both immutable Secrets were retained.'
    }
    Assert-QuietNativeTarget $live.metadata.name $next.runtime
    [ordered]@{nativeSecretUID=$created.metadata.uid;preparedVoicePod=$live.metadata.uid;preparedReplicaSet=$rs.metadata.uid
        preparedCore=$core;preparedTemplateSHA256=$digest} | ConvertTo-Json -Compress
} finally { Remove-Item -LiteralPath $file -Force }
