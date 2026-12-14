[CmdletBinding()]
param([string] $SnapshotPath, [switch] $FromSecondReplacement, [switch] $FromThirdReplacement, [switch] $FromFourthReplacement,
      [switch] $FromFifthReplacement, [switch] $FromSixthReplacement, [switch] $FromSeventhReplacement, [switch] $FromEighthReplacement,
      [switch] $FromNinthReplacement, [switch] $FromTenthReplacement, [switch] $FromEleventhReplacement, [switch] $FromTwelfthReplacement, [switch] $FromThirteenthReplacement, [switch] $FromFourteenthReplacement, [switch] $FromFifteenthReplacement, [switch] $FromSixteenthReplacement, [switch] $FromSeventeenthReplacement, [switch] $FromEighteenthReplacement)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
. (Join-Path $root 'deploy/local/Switch-CallbackStationPhysicalWorkerTenant.ps1')

if ($SnapshotPath) {
    $snapshot = Get-Content -LiteralPath $SnapshotPath -Raw | ConvertFrom-Json
} else {
    $context = 'k3d-projectpoutine-v2-dev'
    $namespace = 'projectpoutine-v2'
    $scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,
        '-n',$namespace,'--request-timeout=8s')
    function Kube {
        & kubectl.exe @scope @args
        if ($LASTEXITCODE -ne 0) { throw 'The read-only original Voice site could not be verified.' }
    }
    if ((Kube config current-context) -cne $context -or
        (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
        (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
        throw 'Expected the dedicated V2 local target.'
    }
    $deployment = Kube get deployment voice-switch -o json | ConvertFrom-Json
    $pods = @((Kube get pod -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items)
    if ($pods.Count -ne 1 -or $pods[0].metadata.ownerReferences[0].name -cnotmatch '^voice-switch-[a-z0-9]+$') {
        throw 'Expected one original Voice Pod and matching ReplicaSet name.'
    }
    $replicaSet = Kube get replicaset $pods[0].metadata.ownerReferences[0].name -o json | ConvertFrom-Json
    $snapshot = [pscustomobject]@{Deployment=$deployment;VoicePod=$pods[0];ReplicaSet=$replicaSet}
}

function Copy-RekeyData($Value) {
    ConvertTo-CallbackStationPhysicalRekeyJson $Value | ConvertFrom-Json
}

function Invoke-RekeyRender($InputObject, [string] $Bootstrap = 'callback-station-bootstrap-a01234bcd5',
                             [string] $Delivery = 'callback-station-delivery-d01234ace5') {
    New-CallbackStationPhysicalWorkerRekey -Deployment $InputObject.Deployment -VoicePod $InputObject.VoicePod `
        -ReplicaSet $InputObject.ReplicaSet -BootstrapCredentialScope $Bootstrap -DeliveryCredentialScope $Delivery `
        -FromSecondReplacement:$FromSecondReplacement -FromThirdReplacement:$FromThirdReplacement `
        -FromFourthReplacement:$FromFourthReplacement -FromFifthReplacement:$FromFifthReplacement -FromSixthReplacement:$FromSixthReplacement `
        -FromSeventhReplacement:$FromSeventhReplacement -FromEighthReplacement:$FromEighthReplacement -FromNinthReplacement:$FromNinthReplacement -FromTenthReplacement:$FromTenthReplacement -FromEleventhReplacement:$FromEleventhReplacement -FromTwelfthReplacement:$FromTwelfthReplacement -FromThirteenthReplacement:$FromThirteenthReplacement -FromFourteenthReplacement:$FromFourteenthReplacement -FromFifteenthReplacement:$FromFifteenthReplacement -FromSixteenthReplacement:$FromSixteenthReplacement -FromSeventeenthReplacement:$FromSeventeenthReplacement -FromEighteenthReplacement:$FromEighteenthReplacement
}

$before = ConvertTo-CallbackStationPhysicalRekeyJson $snapshot
$result = Invoke-RekeyRender $snapshot
$protectedSip = $FromSeventhReplacement -or $FromEighthReplacement -or $FromNinthReplacement -or $FromTenthReplacement -or $FromEleventhReplacement -or $FromTwelfthReplacement -or $FromThirteenthReplacement -or $FromFourteenthReplacement -or $FromFifteenthReplacement -or $FromSixteenthReplacement -or $FromSeventeenthReplacement -or $FromEighteenthReplacement
$expectedCount = if ($FromFifthReplacement) { 60 } elseif ($protectedSip) { 32 } else { 31 }
$inputCount = if ($protectedSip) { 28 } else { 27 }
$mapCount = if ($protectedSip) { 3 } else { 2 }
if ($result.Patch.Count -ne $expectedCount -or $result.RequiredInputs.Count -ne $inputCount -or
    @($result.RequiredInputs | Where-Object kind -CEQ 'PersistentVolumeClaim').Count -ne 7 -or
    @($result.RequiredInputs | Where-Object kind -CEQ 'ConfigMap').Count -ne $mapCount -or
    @($result.RequiredInputs | Where-Object kind -CEQ 'Secret').Count -ne 18 -or
    ($result.Patch[0..2].op -join '|') -cne 'test|test|test' -or
    ($result.Patch[0..2].path -join '|') -cne '/metadata/uid|/metadata/resourceVersion|/spec/template' -or
    $result.Patch[0].value -cne $snapshot.Deployment.metadata.uid -or
    $result.Patch[1].value -cne $snapshot.Deployment.metadata.resourceVersion -or
    (ConvertTo-CallbackStationPhysicalRekeyJson $result.Patch[2].value) -cne (ConvertTo-CallbackStationPhysicalRekeyJson $snapshot.Deployment.spec.template) -or
    (ConvertTo-CallbackStationPhysicalRekeyJson $snapshot) -cne $before) {
    throw 'The read-only renderer did not return the exact source tests and reference set.'
}
foreach ($entry in @(
    @{volume='completion-end-spool'; label='native-end'},
    @{volume='completion-terminal-spool'; label='terminal-pair'},
    @{volume='completion-terminal-pin-source'; label='terminal-native-pin'},
    @{volume='middle-pickup-source-config'; label='pickup-source-ids'}
)) {
    $matched = @($result.RequiredInputs | Where-Object volume -CEQ $entry.volume)
    if ($matched.Count -ne 1 -or $matched[0].purpose -cne $entry.label) {
        throw 'The renderer did not use the installed initializer purpose labels.'
    }
}
Write-Output 'PASS original exact workload and untouched source model'

$applied = Copy-RekeyData $result.OriginalTemplate
foreach ($operation in $result.Patch[3..($expectedCount-1)]) {
    if ($operation.op -cne 'replace') { throw 'An operation was outside the narrow replacement scope.' }
    if ($operation.path -ceq '/spec/template/metadata/annotations/projectpoutine.station-physical-rollout') {
        if ($operation.value -cne $result.Scope) { throw 'Expected the exact new tenant rollout scope.' }
        $applied.metadata.annotations.'projectpoutine.station-physical-rollout' = $operation.value
        continue
    }
    if ($FromFifthReplacement -and $operation.path -cmatch '^/spec/template/spec/(containers|initContainers)/([0-9]+)/image$') {
        $group = $Matches[1]
        $index = [int]$Matches[2]
        if ($operation.value -cne $result.ReplacementImage -or $index -ge $applied.spec.$group.Count -or
            $applied.spec.$group[$index].image -ceq $operation.value) { throw 'A diagnostic image replacement changed the wrong actor.' }
        $applied.spec.$group[$index].image = $operation.value
        continue
    }
    if ($operation.path -cnotmatch '^/spec/template/spec/volumes/([0-9]+)/(secret|configMap|persistentVolumeClaim)/(secretName|name|claimName)$') {
        throw 'Found a substitution outside permitted reference leaves.'
    }
    $volume = $applied.spec.volumes[[int]$Matches[1]]
    $type = $Matches[2]
    $field = $Matches[3]
    $mapping = @($result.RequiredInputs | Where-Object volume -CEQ $volume.name)
    if ($mapping.Count -ne 1 -or $mapping[0].name -cne $operation.value -or
        $mapping[0].previousName -cne $volume.$type.$field -or $mapping[0].name -ceq $mapping[0].previousName) {
        throw 'A fixed reference went outside its exact source and proposed target.'
    }
    $volume.$type.$field = $operation.value
}
if ((ConvertTo-CallbackStationPhysicalRekeyJson $applied) -cne (ConvertTo-CallbackStationPhysicalRekeyJson $result.ReplacementTemplate) -or
    (Get-CallbackStationPhysicalRekeySHA256 $applied) -cne $result.ReplacementTemplateSHA256 -or
    $result.ReplacementTemplate.spec.volumes[$result.ReplacementTemplate.spec.volumes.name.IndexOf('observations')].persistentVolumeClaim.claimName -cne 'voice-observations' -or
    @($result.RequiredInputs | Where-Object { $_.volume -cin @('callback-station-native','station-executor-key-source','observations') }).Count) {
    throw 'The independent patch application changed a protected observation/native volume or another unlisted field.'
}
Write-Output 'PASS exactly 17 TLS references, seven new PVCs, two public maps, one signer, and one rollout annotation'

if ($FromFifthReplacement) {
    $diagnostic = Get-Content -LiteralPath (Join-Path $root 'deploy/local/CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
    if ($result.ReplacementImage -cne $diagnostic.voice -or @($result.Patch | Where-Object { $_.path -cmatch '/image$' }).Count -ne 29) {
        throw 'The diagnostic swap did not preserve one exact image across all 29 container paths.'
    }
    Write-Output 'PASS exactly 24 containers and five initializers transition to the pinned diagnostic image'
}

if ($FromSixthReplacement -or $protectedSip) {
    $diagnostic = Get-Content -LiteralPath (Join-Path $root 'deploy/local/CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
    if ($result.ReplacementImage -cne $diagnostic.voice -or @($result.Patch | Where-Object { $_.path -cmatch '/image$' }).Count -or
        @((@($applied.spec.containers) + @($applied.spec.initContainers)) | Where-Object image -CNE $diagnostic.voice).Count) {
        throw 'The subsequent rekey changed the pinned diagnostic image.'
    }
    Write-Output 'PASS all 24 diagnostic containers and five initializers retain their exact images'
}

if ($protectedSip) {
    $configMove = @($result.RequiredInputs | Where-Object purpose -CEQ 'protected-station-sip')
    $previousConfig = if ($FromEighteenthReplacement) { 'voice-station-sip-393b4e8f33' } elseif ($FromSeventeenthReplacement) { 'voice-station-sip-702bb1c732' } elseif ($FromSixteenthReplacement) { 'voice-station-sip-e4f6421250' } elseif ($FromFifteenthReplacement) { 'voice-station-sip-6dda414333' } elseif ($FromFourteenthReplacement) { 'voice-station-sip-3fa2f13d1d' } elseif ($FromThirteenthReplacement) { 'voice-station-sip-2a69a1267a' } elseif ($FromTwelfthReplacement) { 'voice-station-sip-b64c3184d6' }
        elseif ($FromEleventhReplacement) { 'voice-station-sip-79b332fbed' }
        elseif ($FromTenthReplacement) { 'voice-station-sip-bb4b378b30' }
        elseif ($FromNinthReplacement) { 'voice-station-sip-019c047e37' }
        elseif ($FromEighthReplacement) { 'voice-station-sip-3fd2012090' }
        else { 'voice-switch' }
    if ($configMove.Count -ne 1 -or $configMove[0].previousName -cne $previousConfig -or
        $configMove[0].name -cne "voice-station-sip-$($result.Scope)" -or
        ($applied.spec.volumes | Where-Object name -CEQ 'config').configMap.name -cne $configMove[0].name) {
        throw 'Expected the exact protected SIP replacement mounted through the original config volume.'
    }
    Write-Output 'PASS only the existing config volume reference switches to the scoped immutable SIP ConfigMap'
}

if ($FromSecondReplacement -or $FromThirdReplacement -or $FromFourthReplacement -or $FromFifthReplacement -or $FromSixthReplacement -or $protectedSip) {
    $restart = 'kubectl.kubernetes.io/restartedAt'
    $restarted = Copy-RekeyData $snapshot
    $timestamp = '2026-12-13T15:57:02-05:00'
    $restarted.Deployment.spec.template.metadata.annotations.$restart = $timestamp
    $restarted.ReplicaSet.spec.template.metadata.annotations.$restart = $timestamp
    $restarted.VoicePod.metadata.annotations.$restart = $timestamp
    $afterRestart = Invoke-RekeyRender $restarted
    $expected = if ($FromEighteenthReplacement) { '393b4e8f33' } elseif ($FromSeventeenthReplacement) { '702bb1c732' } elseif ($FromSixteenthReplacement) { 'e4f6421250' } elseif ($FromFifteenthReplacement) { '6dda414333' } elseif ($FromFourteenthReplacement) { '3fa2f13d1d' } elseif ($FromThirteenthReplacement) { '2a69a1267a' } elseif ($FromTwelfthReplacement) { 'b64c3184d6' }
        elseif ($FromEleventhReplacement) { '79b332fbed' }
        elseif ($FromTenthReplacement) { 'bb4b378b30' }
        elseif ($FromNinthReplacement) { '019c047e37' } elseif ($FromEighthReplacement) { '3fd2012090' }
        elseif ($FromSeventhReplacement) { 'c78f8c4670' } elseif ($FromSixthReplacement) { '74ba2d1951' }
        elseif ($FromFifthReplacement) { 'b820dbc97d' } elseif ($FromFourthReplacement) { '16e727cce9' }
        elseif ($FromThirdReplacement) { '721e6e49ed' } else { '6e6a37e10f' }
    if ($afterRestart.OriginalScope -cne $expected -or
        $afterRestart.Patch[2].value.metadata.annotations.$restart -cne $timestamp -or
        $afterRestart.ReplacementTemplate.metadata.annotations.$restart -cne $timestamp) {
        throw 'The existing route restart must be preserved in both the exact CAS test and replacement.'
    }
    Write-Output 'PASS synchronized route-restart timestamp accepted and preserved for the exact replacement'
}

$variants = @(
    @{name='template drift'; change={param($v) $v.Deployment.spec.template.spec.containers[0].args[0] += ' '}},
    @{name='unpinned restart timestamp'; change={param($v) $v.Deployment.spec.template.metadata.annotations.'kubectl.kubernetes.io/restartedAt'='2026-12-13T14:56:50-05:00'}},
    @{name='wrong source rollout'; change={param($v) $v.Deployment.spec.template.metadata.annotations.'projectpoutine.station-physical-rollout'='baadfa110a'}},
    @{name='wrong Pod ownership'; change={param($v) $v.VoicePod.metadata.ownerReferences[0].uid='00112233-4455-4667-8899-aabbccddeeff'}},
    @{name='wrong ReplicaSet ownership'; change={param($v) $v.ReplicaSet.metadata.ownerReferences[0].uid='00112233-4455-4667-8899-aabbccddeeff'}},
    @{name='unready original'; change={param($v) $v.VoicePod.status.containerStatuses[0].ready=$false}},
    @{name='wrong exact worker image'; change={param($v) $v.VoicePod.status.containerStatuses[0].imageID='unexpected'}},
    @{name='failed original initializer'; change={param($v) $v.VoicePod.status.initContainerStatuses[0].state.terminated.exitCode=1}},
    @{name='replica storage mismatch'; change={param($v) ($v.ReplicaSet.spec.template.spec.volumes | Where-Object name -CEQ 'config').configMap.name='unexpected'}},
    @{name='changed observation claim'; change={param($v) ($v.Deployment.spec.template.spec.volumes | Where-Object name -CEQ 'observations').persistentVolumeClaim.claimName='unrelated'}},
    @{name='changed native key reference'; change={param($v) ($v.Deployment.spec.template.spec.volumes | Where-Object name -CEQ 'callback-station-native').secret.secretName='unrelated'}}
)
foreach ($variant in $variants) {
    $copy = Copy-RekeyData $snapshot
    & $variant.change $copy
    $failed = $false
    try { $null = Invoke-RekeyRender $copy } catch { $failed = $true }
    if (!$failed) { throw "Expected refusal for $($variant.name)." }
    Write-Output "PASS rejected $($variant.name)"
}
foreach ($scopes in @(
    @{bootstrap='callback-station-bootstrap-7cd303931b';delivery='callback-station-delivery-d01234ace5'},
    @{bootstrap='callback-station-bootstrap-a01234bcd5';delivery='callback-station-delivery-db7cb79948'}
)) {
    $failed = $false
    try { $null = Invoke-RekeyRender $snapshot $scopes.bootstrap $scopes.delivery } catch { $failed = $true }
    if (!$failed) { throw 'The renderer reused an original credential scope.' }
}
Write-Output 'PASS rejected reuse of the old bootstrap or delivery scope'
