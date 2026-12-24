[CmdletBinding(DefaultParameterSetName='Completed')]
param(
    [Parameter(Mandatory,ParameterSetName='Completed')][string] $EvidencePath,
    [Parameter(Mandatory,ParameterSetName='Completed')][string] $NativeEvidencePath,
    [Parameter(Mandatory,ParameterSetName='Cold')][switch] $ColdFailure,
    [Parameter(Mandatory,ParameterSetName='Eligible')][switch] $EligibleFailure,
    [Parameter(Mandatory,ParameterSetName='Parked')][switch] $ParkedFailure,
    [Parameter(Mandatory,ParameterSetName='Claimed')][switch] $ClaimedFailure,
    [Parameter(ParameterSetName='Completed')][switch] $Successor,
    [Parameter(ParameterSetName='Completed')][switch] $Retry,
    [Parameter(ParameterSetName='Completed')][switch] $Eleventh,
    [Parameter(ParameterSetName='Completed')][switch] $Tenth,
    [Parameter(ParameterSetName='Completed')][switch] $Ninth,
    [switch] $Apply
)

$ErrorActionPreference='Stop'
. (Join-Path $PSScriptRoot 'CallbackStationPlatformStandby.ps1')
$root=(Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
if ($ClaimedFailure) { $Successor=$true }
if ($ParkedFailure) { $Retry=$true }
if ($EligibleFailure) { $Ninth=$true }
if ($Eleventh -and ($Tenth -or $Retry -or $Ninth -or $Successor)) { throw 'Select only one scoped trial.' }
if ($Tenth -and ($Retry -or $Ninth -or $Successor)) { throw 'Select only one scoped trial.' }
$profiles=([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json'))|ConvertFrom-Json)
if (($Successor -and $Retry) -or ($Ninth -and ($Successor -or $Retry))) { throw 'Choose only one exact trial.' }
$pins=if ($Eleventh) { Get-Callback333EleventhIdentity } elseif ($Tenth) { Get-Callback333TenthIdentity } elseif ($Ninth) { Get-Callback333NinthIdentity } elseif ($Retry) { Get-Callback333RetryIdentity } elseif ($Successor) { $profiles.installedNoAnswer333Successor } else { $profiles.installedNoAnswer333 }
$trialScope=if ($Eleventh) { '333dec1611' } elseif ($Tenth) { '333dec1610' } elseif ($Ninth) { '333dec1609' } elseif ($Retry) { '333dec1608' } elseif ($Successor) { '333dec1607' } else { '333dec1606' }
if ($pins.replacementScope -cne $trialScope) { throw 'Unexpected no-answer Platform identity.' }
$flags=@('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev',
    '-n','projectpoutine-v2','--request-timeout=15s')
$deploymentUID='53183434-8527-418d-b7d5-0410d96e5c8b'
$proof=if ($EligibleFailure) {
    Get-Content -LiteralPath (Join-Path $PSScriptRoot '../voice/callback332/recoverpark/closed09.sql') -Raw
} elseif ($ParkedFailure) {
    Get-Content -LiteralPath (Join-Path $PSScriptRoot '../voice/callback332/recoverpark/closed.sql') -Raw
} elseif ($ClaimedFailure) {
    . (Join-Path $PSScriptRoot 'Get-Callback333ClaimedFailureProof.ps1')
    Get-Callback333ClaimedFailureProof
} elseif ($ColdFailure) {
    . (Join-Path $PSScriptRoot 'Get-Callback333ColdFailureProof.ps1')
    Get-Callback333ColdFailureProof
} else {
    & (Join-Path $PSScriptRoot 'Close-Callback333NoAnswerRoute.ps1') -EvidencePath $EvidencePath -NativeEvidencePath $NativeEvidencePath -ProofOnly -Successor:$Successor -Retry:$Retry -Ninth:$Ninth -Tenth:$Tenth -Eleventh:$Eleventh
}
if (!$proof -or $proof -cnotmatch '^SELECT \(') { throw 'The exact trial closure proof is unavailable.' }

function Kube {
    $result=& kubectl.exe @flags @args 2>$null
    if ($LASTEXITCODE) { throw 'The exact trial Platform standby target did not verify.' }
    $result
}
function Sql([string] $Body) {
    if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $pins.postgresPod) { throw 'The exact trial database changed.' }
    $result=("SET jit=off; SET join_collapse_limit=1; SET from_collapse_limit=1; SET work_mem='256kB'; SET statement_timeout='9s'; " + $Body) | & kubectl.exe @flags exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 2>$null
    if ($LASTEXITCODE) { throw 'The exact trial retirement or scoped role proof changed.' }
    $result
}
function Verify-ClosureBoundary {
    if ($ClaimedFailure -or $ParkedFailure -or $EligibleFailure) {
        $null=& (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') -VoicePodUID $pins.podUID -RolloutScope $pins.rollout
    }
    if ($ColdFailure) { Assert-Callback333ColdRestart $pins }
    if ((Sql "BEGIN READ ONLY;`n$proof;`nROLLBACK;") -cne 't' -or
        (Kube get pod $pins.pod -o 'jsonpath={.metadata.uid}|{.metadata.ownerReferences[0].uid}') -cne "$($pins.podUID)|$($pins.replicaSetUID)" -or
        (Kube get cm voice-route-config -o 'jsonpath={.data.generation}') -cne $pins.binding) { throw 'The exact trial closure evidence or guarded route changed.' }
    if (($ColdFailure -or $ClaimedFailure -or $ParkedFailure -or $EligibleFailure) -and ((Kube exec $pins.pod -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $pins.acceptanceVoiceCore -or
            (Kube exec $pins.pod -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch) -cnotcontains '0 total.')) {
        throw 'The original cold trial native core was not idle.'
    }
}
if ((Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472') { throw 'The local V2 acceptance endpoint changed.' }
Verify-ClosureBoundary
$deployment=Kube get deployment platform-tenant -o json|ConvertFrom-Json
$pods=@((Kube get pod -l app.kubernetes.io/name=platform-tenant -o json|ConvertFrom-Json).items)
$alreadyNeutral=$deployment.spec.template.metadata.annotations.'projectpoutine.station-completed-no-answer-standby' -ceq $trialScope
$expectedImage=if ($alreadyNeutral) { $pins.platform } else { $pins.acceptancePlatformImage }
$source=$deployment.spec.template
if ($deployment.metadata.uid -cne $deploymentUID -or $deployment.status.observedGeneration -ne $deployment.metadata.generation -or
    $deployment.status.readyReplicas -ne 1 -or $pods.Count -ne 1 -or
    !$pods[0].status.containerStatuses[0].ready -or $pods[0].status.containerStatuses[0].imageID -cne $expectedImage) {
    throw 'The exact applied trial Platform workload changed.'
}
if ($alreadyNeutral) {
    $original=@((Kube get rs -l app.kubernetes.io/name=platform-tenant -o json|ConvertFrom-Json).items | Where-Object {
        $_.metadata.uid -ceq $pins.acceptancePlatformReplicaSet -and !$_.metadata.deletionTimestamp -and
        @($_.metadata.ownerReferences | Where-Object {$_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $deploymentUID}).Count -eq 1
    })
    if ($original.Count -ne 1) { throw 'The original trial Platform ReplicaSet could not be verified for reseal replay.' }
    $source=$original[0].spec.template
    $source.metadata.labels.PSObject.Properties.Remove('pod-template-hash')
} elseif ($pods[0].metadata.uid -cne $pins.acceptancePlatformPod -or $pods[0].metadata.ownerReferences[0].uid -cne $pins.acceptancePlatformReplicaSet) {
    throw 'Expected the original exact trial Platform Pod and ReplicaSet.'
}
if ((Get-CallbackStationStandbyTemplateSHA $source) -cne $pins.acceptancePlatformTemplateSHA256) { throw 'The exact applied trial Platform template changed.' }

$neutral=ConvertTo-Json -InputObject $source -Depth 65 -Compress|ConvertFrom-Json
$platform=$neutral.spec.containers[0]
$platform.image=$pins.platform
$scopeVolumes=@($pins.bootstrap,$pins.delivery,"callback-station-no-answer-ca-$trialScope")
if (@($platform.env | Where-Object name -CMatch '^V2_CALLBACK_NO_ANSWER_').Count -ne 9 -or
    @($platform.volumeMounts | Where-Object name -CIn $scopeVolumes).Count -ne 3 -or
    @($neutral.spec.volumes | Where-Object name -CIn $scopeVolumes).Count -ne 3) { throw 'The exact three trial scope mounts or receiver settings changed.' }
$platform.env=@($platform.env | Where-Object name -CNotMatch '^(V2_CALLBACK_|VOICE_CALLBACK_)')
$platform.volumeMounts=@($platform.volumeMounts | Where-Object name -CNotIn $scopeVolumes)
$neutral.spec.volumes=@($neutral.spec.volumes | Where-Object name -CNotIn $scopeVolumes)
$neutral.metadata.annotations | Add-Member -NotePropertyName 'projectpoutine.station-completed-no-answer-standby' -NotePropertyValue $trialScope -Force

$roleScope=Get-CallbackStationReceiverRoleScope
$neutralRoles=@($roleScope.Values)
$roleList=($neutralRoles | ForEach-Object { "'$_'" }) -join ','
$catalog=@(Sql "BEGIN READ ONLY; SELECT concat_ws('|',rolname,oid,rolcanlogin::text,COALESCE(rolpassword,'-')) FROM pg_authid WHERE rolname IN ($roleList); ROLLBACK;")
if ($catalog.Count -ne $neutralRoles.Count) { throw 'The original receiver role catalog changed.' }
$conditions=foreach ($line in $catalog) {
    $role,$oid,$canLogin,$verifier=$line -split '\|',4
    if ($role -cnotin $neutralRoles -or $oid -cnotmatch '^\d+$' -or $canLogin -cnotin @('true','false')) { throw 'The exact role identity changed.' }
    if ($canLogin -ceq 'true') {
        $key=@($roleScope.Keys|Where-Object {$roleScope[$_] -ceq $role})
        if ($key.Count -ne 1) { throw 'Unexpected active callback receiver role.' }
        $credentialName,$credentialUID=if ($key[0] -cin @('ENROLLMENT','BROWSER_BINDING')) { $pins.bootstrap,$pins.bootstrapCredentialUID }
            else { $pins.delivery,$pins.deliveryCredentialUID }
        $ref=Kube get secret $credentialName -o ('jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.callback-tenant}|{.data.V2_CALLBACK_'+$key[0]+'_DB}')
        $parts=$ref -split '\|',4
        if ($parts.Count -ne 4 -or $parts[0] -cne $credentialUID -or $parts[1] -cne 'true' -or $parts[2] -cne $pins.tenant) { throw 'Receiver credential scope changed.' }
        $connection=[Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($parts[3]))
        $match=[regex]::Match($connection,"\Apostgres://${role}:([a-f0-9]{64})@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable\z")
        if (!$match.Success -or !(Test-CallbackStationScramVerifier $verifier $match.Groups[1].Value)) { throw 'Original scoped Bootstrap role ownership changed.' }
        "(rolname='$role' AND oid=$oid AND rolcanlogin AND rolpassword='$verifier')"
    } else {
        if ($verifier -cne '-') { throw 'A sealed role unexpectedly retained a verifier.' }
        "(rolname='$role' AND oid=$oid AND NOT rolcanlogin AND rolpassword IS NULL)"
    }
}

$file=[IO.Path]::GetTempFileName()
try {
    $sha=Get-CallbackStationStandbyTemplateSHA $neutral
    if ($alreadyNeutral) {
        if ((Get-CallbackStationStandbyTemplateSHA $deployment.spec.template) -cne $sha) { throw 'The exact neutral trial Platform template changed during replay.' }
        if (!$Apply) { [ordered]@{action='preview-reseal';scope=$trialScope;templateSHA256=$sha}|ConvertTo-Json -Compress; return }
    } else {
    $ops=@(@{op='test';path='/metadata/uid';value=$deploymentUID},
        @{op='test';path='/metadata/resourceVersion';value=$deployment.metadata.resourceVersion},
        @{op='test';path='/spec/template';value=$source},@{op='replace';path='/spec/template';value=$neutral})
    [IO.File]::WriteAllText($file,(ConvertTo-Json -InputObject $ops -Depth 70 -Compress))
    $args=@('patch','deployment','platform-tenant','--type=json','--patch-file',$file,'-o','json')
    $server=Kube @args --dry-run=server|ConvertFrom-Json
    if ((Get-CallbackStationStandbyTemplateSHA $server.spec.template) -cne $sha) { throw 'The exact neutral trial Platform template changed during admission.' }
    if (!$Apply) { [ordered]@{action='preview';scope=$trialScope;templateSHA256=$sha}|ConvertTo-Json -Compress; return }
    Verify-ClosureBoundary
    $actual=Kube @args|ConvertFrom-Json
    if ((Get-CallbackStationStandbyTemplateSHA $actual.spec.template) -cne $sha) { throw 'The admitted neutral Platform apply returned a different template.' }
    }
} finally { Remove-Item -LiteralPath $file -Force }

Kube rollout status deployment/platform-tenant --timeout=75s|Out-Null
$cutoff=[DateTime]::UtcNow.AddSeconds(30)
do {
    $closed=@((Kube get pod -l app.kubernetes.io/name=platform-tenant -o json|ConvertFrom-Json).items)
    if ($closed.Count -ne 2 -or @($closed | Where-Object {
        $_.metadata.uid -ceq $pins.acceptancePlatformPod -and $_.metadata.deletionTimestamp
    }).Count -ne 1) { break }
    Start-Sleep -Milliseconds 500
} while ([DateTime]::UtcNow -lt $cutoff)
if ($closed.Count -ne 1 -or $closed[0].metadata.uid -ceq $pins.acceptancePlatformPod -or !$closed[0].status.containerStatuses[0].ready -or
    $closed[0].status.containerStatuses[0].imageID -cne $pins.platform -or
    @($closed[0].spec.containers[0].env | Where-Object name -CMatch '^(V2_CALLBACK_|VOICE_CALLBACK_)').Count) { throw 'The neutral trial Platform did not reach Ready.' }
Verify-ClosureBoundary
$owned=$conditions -join ' OR '
$changes=($neutralRoles | ForEach-Object { "ALTER ROLE $_ NOLOGIN PASSWORD NULL;" }) -join "`n"
$sealed=Sql @"
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL log_statement='none';
SET LOCAL log_min_error_statement='panic';
SELECT pg_advisory_xact_lock(963634) AS global_guard \gset
SELECT pg_advisory_xact_lock(hashtextextended('$($pins.tenant)',963634)) AS tenant_guard \gset
DO `$close`$
BEGIN
    IF NOT ($proof) OR (SELECT count(*) FROM pg_authid WHERE $owned)<>$($neutralRoles.Count)
       OR EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ($roleList)) THEN
        RAISE EXCEPTION 'The exact retired trial receiver authority changed';
    END IF;
    $changes
END;
`$close`$;
COMMIT;
SELECT count(*) FROM pg_authid WHERE rolname IN ($roleList) AND NOT rolcanlogin AND rolpassword IS NULL;
"@
if ($sealed -cne [string]$neutralRoles.Count) { throw 'The exact trial receiver roles did not reseal.' }
[ordered]@{action='sealed-standby';scope=$trialScope;platformPod=$closed[0].metadata.uid;
    platformReplicaSet=$closed[0].metadata.ownerReferences[0].uid;templateSHA256=$sha}|ConvertTo-Json -Compress
