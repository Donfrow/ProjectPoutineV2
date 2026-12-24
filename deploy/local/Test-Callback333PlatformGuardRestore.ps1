$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Callback333PlatformGuardRestore.ps1')

function Assert-Rejected([scriptblock] $Work) {
    try { & $Work | Out-Null } catch { return }
    throw 'The restoration planner accepted a changed input.'
}

$completed = Get-Callback333GuardDispositionArguments -EvidencePath 'completed-evidence.json' -AcceptanceScope '333dec1605'
$failed = Get-Callback333GuardDispositionArguments -FailedReadyPreflight
if ($completed.Count -ne 3 -or !$completed.ProofOnly -or $completed.EvidencePath -cne 'completed-evidence.json' -or
    $completed.AcceptanceScope -cne '333dec1605' -or
    $failed.Count -ne 2 -or !$failed.ProofOnly -or !$failed.FailedReadyPreflight) {
    throw 'The completed and failed Ready restoration paths did not select the exact separate read-only proof entries.'
}
Assert-Rejected { Get-Callback333GuardDispositionArguments }
Assert-Rejected { Get-Callback333GuardDispositionArguments -FailedReadyPreflight -EvidencePath 'completed-evidence.json' }
Assert-Rejected { Get-Callback333GuardDispositionArguments -FailedReadyPreflight -AcceptanceScope '333dec1605' }

$yaml = [IO.File]::ReadAllText((Join-Path $PSScriptRoot '../voice/voice.yaml')).Replace("`r",'')
$xml = [regex]::Match($yaml,'(?ms)^  freeswitch\.xml: \|\n(?<config>(?:^    [^\n]*\n)+)(?=^---\n)')
$baseline = [pscustomobject]@{kind='ConfigMap';apiVersion='v1';metadata=[pscustomobject]@{
    name='voice-switch';namespace='projectpoutine-v2';uid='304e5d3a-1f75-494c-ab15-c3138569a383';resourceVersion='63306';
    labels=[pscustomobject]@{'projectpoutine.version'='v2'}};
    data=[pscustomobject]@{'freeswitch.xml'=($xml.Groups['config'].Value -replace '(?m)^    ','')}}
$pin = [pscustomobject]@{scope='333dec1604';rollout='04fa170002';tenant='ca715421-25df-4076-9a3e-359b29984e04';
    faultSipUID='3e930153-782e-4630-b0c8-6cdfda2075a7';faultSipSHA256='1ce5c25f31602327783ee62b06bfb8e551813d032d4b22857dcc44cbcfabc8bf';
    acceptanceVoiceTemplateSHA256=''}
$fault = New-CallbackStationPlatformPreflightSipConfigMap -Baseline $baseline -Scope $pin.rollout -ReplacementScope $pin.scope
$map = Json $fault.Manifest | ConvertFrom-Json
$map.metadata | Add-Member uid $pin.faultSipUID
$map.metadata | Add-Member resourceVersion '8'
$map.metadata.labels | Add-Member 'projectpoutine.callback-tenant' $pin.tenant
$map.metadata.labels | Add-Member 'projectpoutine.callback-purpose' 'platform-preflight-sip'
$deploy = Json ([ordered]@{metadata=@{namespace='projectpoutine-v2';uid='4a0a8333-d8c8-4ca5-8475-36fb6679e559';resourceVersion='12';generation=1};
    status=@{readyReplicas=1;observedGeneration=1};spec=[ordered]@{strategy=@{type='Recreate'};replicas=1;template=[ordered]@{
        metadata=@{annotations=@{'projectpoutine.station-physical-rollout'=$pin.rollout}};
        spec=[ordered]@{containers=@(@{name='voice-switch';image=$stationDiagnosticImages.platformPreflight333.voice;
            volumeMounts=@(@{name='config';mountPath='/voice-config';readOnly=$true})});
            volumes=@(@{name='config';configMap=@{name=$map.metadata.name}},@{name='voice-observations';persistentVolumeClaim=@{claimName='voice-observations'}},
                @{name='callback-station-native';secret=@{secretName='callback-station-native-cbce5d8c2868'}})}}}}) | ConvertFrom-Json
$pin.acceptanceVoiceTemplateSHA256 = Get-CallbackStationPhysicalRekeySHA256 $deploy.spec.template
$plan = New-Callback333GuardRestorePlan $deploy $pin $baseline $map
if ($plan.Restored -or $plan.Patch.Count -ne 4 -or
    ($plan.Patch.path -join '|') -cne '/metadata/uid|/metadata/resourceVersion|/spec/template|/spec/template/spec/volumes/0/configMap/name' -or
    $plan.Replacement.spec.volumes[0].configMap.name -cne "voice-station-sip-$($pin.rollout)" -or
    !(Same $plan.Replacement.spec.containers $deploy.spec.template.spec.containers) -or
    !(Same $plan.Replacement.spec.volumes[1] $deploy.spec.template.spec.volumes[1]) -or
    !(Same $plan.Replacement.spec.volumes[2] $deploy.spec.template.spec.volumes[2])) { throw 'The scoped 04 restore changed more than the config mount.' }

$deploy.spec.template.spec.volumes[0].configMap.name = $plan.Restore.Manifest.metadata.name
if (!(New-Callback333GuardRestorePlan $deploy $pin $baseline $map).Restored) { throw 'Exact restored state was not recognized.' }
$deploy.spec.template.spec.volumes[1].persistentVolumeClaim.claimName = 'foreign-claim'
Assert-Rejected { New-Callback333GuardRestorePlan $deploy $pin $baseline $map }
$deploy.spec.template.spec.volumes[1].persistentVolumeClaim.claimName = 'voice-observations'
$originalUID = $map.metadata.uid
$map.metadata.uid = '57adc141-dd3f-4dc5-88e0-2699ab073912'
Assert-Rejected { New-Callback333GuardRestorePlan $deploy $pin $baseline $map }
$map.metadata.uid = $originalUID
$map.metadata.labels.'projectpoutine.callback-purpose' = 'wrong-purpose'
Assert-Rejected { New-Callback333GuardRestorePlan $deploy $pin $baseline $map }
$map.metadata.labels.'projectpoutine.callback-purpose' = 'platform-preflight-sip'
$deploy.spec.template.spec.volumes[0].configMap.name = 'unexpected-sip'
Assert-Rejected { New-Callback333GuardRestorePlan $deploy $pin $baseline $map }

$pin.scope = '333dec1605'
$pin.rollout = 'a05ce00001'
$pin.tenant = 'd1baf3e5-28e1-483f-ada1-68b50cfd7841'
$map = Json (New-CallbackStationPlatformPreflightSipConfigMap -Baseline $baseline -Scope $pin.rollout -ReplacementScope $pin.scope).Manifest | ConvertFrom-Json
$map.metadata | Add-Member uid $pin.faultSipUID
$map.metadata | Add-Member resourceVersion '13'
$map.metadata.labels | Add-Member 'projectpoutine.callback-tenant' $pin.tenant
$map.metadata.labels | Add-Member 'projectpoutine.callback-purpose' 'platform-preflight-sip'
$deploy.spec.template.metadata.annotations.'projectpoutine.station-physical-rollout' = $pin.rollout
$deploy.spec.template.spec.volumes[0].configMap.name = $map.metadata.name
$pin.acceptanceVoiceTemplateSHA256 = Get-CallbackStationPhysicalRekeySHA256 $deploy.spec.template
$fifth = New-Callback333GuardRestorePlan $deploy $pin $baseline $map
if ($fifth.Restore.Manifest.metadata.name -cne 'voice-station-sip-a05ce00001' -or
    $fifth.Restore.Manifest.metadata.name -ceq $plan.Restore.Manifest.metadata.name -or $fifth.Patch.Count -ne 4) {
    throw 'The 05 guard restore did not use a distinct one-mount ConfigMap change.'
}
$pin.rollout = '54feb01873'
Assert-Rejected { New-Callback333GuardRestorePlan $deploy $pin $baseline $map }

$inputOwner = [pscustomobject]@{tenant=$pin.tenant;runtime='d098987d-b373-4aa1-8b76-2b97ea475c1b';
    binding='53f972eb-8f8d-4c13-b24a-7b37676b93d2';acceptanceVoicePod='45dd9eb3-8149-45e9-b825-8fbd5fb1225f';
    acceptanceVoiceCore='58249661-b38e-47df-b1c1-2387bddc831f'}
$receipt = @{attempt='f0fc20d0-9637-48ec-a569-cb553d85fc73';voicePod=$inputOwner.acceptanceVoicePod;switchCore=$inputOwner.acceptanceVoiceCore;
    runtime=$inputOwner.runtime;binding=$inputOwner.binding;proof=@{requestId='f4596549-2e12-420c-8e47-e8a830448fa0';bodyDigest=('d'*64)};
    nativeInputs=@{executorDigest=('a'*64);browserDigest=('b'*64);nonce='e7020091-7f89-4151-8c2d-8adca508a000'}}
$paired = "('$($receipt.attempt)','$($receipt.proof.requestId)',decode('$($receipt.proof.bodyDigest)','hex'))"
$fixturePath = Join-Path $root ('.cache/guard-restore-proof-test-' + [Guid]::NewGuid().ToString('N') + '.json')
try {
    [IO.File]::WriteAllText($fixturePath,(Json $receipt))
    $inputs = Read-Callback333GuardNativeInputs $fixturePath $paired $inputOwner
    if ($inputs.Attempt -cne $receipt.attempt -or $inputs.ExecutorDigest -cne $receipt.nativeInputs.executorDigest) {
        throw 'The saved 05 provision pair did not bind to its exact original receipt.'
    }
    Assert-Rejected { Read-Callback333GuardNativeInputs $fixturePath $paired.Replace($receipt.attempt,$receipt.proof.requestId) $inputOwner }
    $receipt.nativeInputs.browserDigest = $receipt.nativeInputs.executorDigest
    [IO.File]::WriteAllText($fixturePath,(Json $receipt))
    Assert-Rejected { Read-Callback333GuardNativeInputs $fixturePath $paired $inputOwner }
} finally { Remove-Item -LiteralPath $fixturePath -Force }

Write-Output 'Scoped 04 and 05 guard restoration, exact preserved refs, and the bound 05 provision pair passed.'
