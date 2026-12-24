[CmdletBinding()]
param([ValidateSet('333dec1601','333dec1602','333dec1603','333dec1604','333dec1605')][string] $AcceptanceScope = '333dec1601', [switch] $Apply, [switch] $Close)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationLiveVoicePin.ps1')
$manual = @($stationDiagnosticImages.manual333,$stationDiagnosticImages.manual333Retry,$stationDiagnosticImages.manual333Next,
    $stationDiagnosticImages.platformPreflight333,$stationDiagnosticImages.platformPreflight333Retry) |
    Where-Object scope -CEQ $AcceptanceScope
$id = '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
if ($manual.binding -cnotmatch $id -or $manual.rollout -cnotmatch '\A[a-f0-9]{10}\z') { throw 'The manual acceptance scope is not commissioned.' }
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$kube = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2','--request-timeout=20s')
$faultRetry = $AcceptanceScope -ceq '333dec1605'
$platformFault = $AcceptanceScope -ceq '333dec1604' -or $faultRetry
$flag = if ($platformFault) { 'V2_CALLBACK_PLATFORM_PREFLIGHT_ENABLED' } else { 'V2_CALLBACK_CALL_LATER_ENABLED' }
if ($platformFault) {
    $identity = if ($faultRetry) { 'd1baf3e5-28e1-483f-ada1-68b50cfd7841|50b173f6-d4bd-4e1a-939a-851cf59bfe37|638be336-40a8-414d-85b8-f58b3d297315' }
        else { 'ca715421-25df-4076-9a3e-359b29984e04|21a34ac9-6c4a-42a7-aa71-b940e20beb0c|a21ef97d-d352-412c-b39e-bdd5f9014710' }
    if ((@($manual.tenant,$manual.queue,$manual.loginSecretUID) -join '|') -cne $identity) {
        throw 'The exact Platform preflight synthetic acceptance identity changed.'
    }
}

function Invoke-LocalKube {
    & kubectl.exe @kube @args
    if ($LASTEXITCODE) { throw 'Local V2 Kubernetes operation failed.' }
}

function Read-ManualBoundary {
    if ((Invoke-LocalKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
        (Invoke-LocalKube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne '36740ce8-b923-4849-82e0-903180fd8c94') {
        throw 'Expected the exact installed local V2 cluster and PostgreSQL Pod.'
    }
    $voice = (Invoke-LocalKube get pods -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items
    if (@($voice).Count -ne 1 -or $voice[0].metadata.annotations.'projectpoutine.station-physical-rollout' -cne $manual.rollout -or
        (Get-CallbackStationLiveVoicePin $voice[0]) -cne $manual.voice -or
        (Invoke-LocalKube exec $voice[0].metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch) -cnotcontains '0 total.') {
        throw 'Expected the exact idle local V2 Voice generation.'
    }
    if ($platformFault) {
        $sip = & (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') -VoicePodUID $voice[0].metadata.uid -RolloutScope $manual.rollout | ConvertFrom-Json
        if ($sip.kind -cne 'platform-preflight-absent' -or $sip.replacementScope -cne $AcceptanceScope -or
            $sip.voicePod -cne $voice[0].metadata.uid -or $sip.rollout -cne $manual.rollout -or
            ($faultRetry -and ($sip.voicePod -cne $manual.acceptanceVoicePod -or $sip.core -cne $manual.acceptanceVoiceCore))) {
            throw 'Expected the exact Platform preflight native absence proof.'
        }
    }
    $worker = (Invoke-LocalKube get pods -l app.kubernetes.io/name=callback-deferral -o json | ConvertFrom-Json).items
    if (@($worker).Count -ne 1 -or $worker[0].metadata.deletionTimestamp -or
        @($worker[0].status.containerStatuses).Count -ne 1 -or !$worker[0].status.containerStatuses[0].ready -or
        $worker[0].status.containerStatuses[0].imageID -cne 'docker.io/projectpoutine-v2/callback-deferral@sha256:0a10a829ca973df37782b8a7edd9afbde89a4df19ba28e065b4d400a5c3e99f4') {
        throw 'Expected the Ready installed due worker.'
    }
    Invoke-LocalKube exec $worker[0].metadata.name -c worker '--' /callbackdeferral --check | Out-Null
}

function Get-ManualPlatform([switch] $AllowTransition) {
    $deployment = Invoke-LocalKube get deployment platform-tenant -o json | ConvertFrom-Json
    $template = $deployment.spec.template
    $container = $template.spec.containers[0]
    $tenant = @($container.env | Where-Object name -CEQ 'V2_CALLBACK_ENROLLMENT_TENANT')
    $delivery = @($container.env | Where-Object name -CEQ 'V2_CALLBACK_PHYSICAL_DELIVERY_TENANT')
    $foreignFeatures = if ($platformFault) { '^V2_CALLBACK_(NO_ANSWER|CALL_LATER)' } else { '^V2_CALLBACK_(NO_ANSWER|PLATFORM_PREFLIGHT)' }
    if ($deployment.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or
        $deployment.spec.replicas -ne 1 -or @($template.spec.containers).Count -ne 1 -or
        $template.metadata.annotations.'projectpoutine.station-replacement' -cne $manual.scope -or
        $container.name -cne 'platform' -or $container.image -cne $manual.platform -or $container.imagePullPolicy -cne 'Never' -or $container.envFrom -or
        @($container.env | Where-Object name -CMatch $foreignFeatures).Count -or
        $tenant.Count -ne 1 -or $tenant[0].valueFrom -or $tenant[0].value -cne $manual.tenant -or
        $delivery.Count -ne 1 -or $delivery[0].valueFrom -or $delivery[0].value -cne $manual.tenant) {
        throw 'Expected the exact synthetic tenant Platform deployment.'
    }
    if (!$AllowTransition) {
        $pods = @((Invoke-LocalKube get pods -l app.kubernetes.io/name=platform-tenant -o json | ConvertFrom-Json).items |
            Where-Object { !$_.metadata.deletionTimestamp })
        if ($deployment.status.observedGeneration -ne $deployment.metadata.generation -or $deployment.status.readyReplicas -ne 1 -or
            $pods.Count -ne 1 -or $pods[0].metadata.annotations.'projectpoutine.station-replacement' -cne $manual.scope -or
            $pods[0].spec.nodeName -cne 'k3d-projectpoutine-v2-dev-server-0' -or
            $pods[0].status.containerStatuses[0].imageID -cne $manual.platform -or !$pods[0].status.containerStatuses[0].ready -or
            (ConvertTo-Json -InputObject $pods[0].spec.containers[0].env -Depth 18 -Compress) -cne
            (ConvertTo-Json -InputObject $container.env -Depth 18 -Compress)) {
            throw 'Expected the exact Ready synthetic tenant Platform Pod.'
        }
        $owners = @($pods[0].metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
        if ($owners.Count -ne 1) { throw 'Unexpected Platform Pod owner.' }
        $replica = Invoke-LocalKube get replicaset $owners[0].name -o json | ConvertFrom-Json
        if ($replica.metadata.uid -cne $owners[0].uid -or
            @($replica.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $deployment.metadata.uid }).Count -ne 1) {
            throw 'Unexpected Platform Deployment lineage.'
        }
    }
    $deployment
}

function Invoke-ManualPolicy([bool] $Persist) {
    $finish = if ($Persist) { 'COMMIT;' } else { 'ROLLBACK;' }
    $knownPolicy = "(uuid '$($manual.tenant)',uuid '$($manual.queue)',uuid '$($manual.binding)',1,3,5,3)"
    $expectedCount = 1
    $predecessor = 'true'
    if ($AcceptanceScope -cin @('333dec1602','333dec1603','333dec1604','333dec1605')) {
        $old = $stationDiagnosticImages.manual333
        $knownPolicy += ",(uuid '$($old.tenant)',uuid '$($old.queue)',uuid '$($old.binding)',1,3,5,3)"
        $expectedCount = 2
        $oldProof = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333ManualFailedPredecessor.sql')).Trim().TrimEnd(';')
        $predecessor = "($oldProof) AND EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,generation)=('$($old.tenant)','$($old.binding)') AND NOT enabled AND drained)"
    }
    if ($AcceptanceScope -cin @('333dec1603','333dec1604','333dec1605')) {
        $old = $stationDiagnosticImages.manual333Retry
        $knownPolicy += ",(uuid '$($old.tenant)',uuid '$($old.queue)',uuid '$($old.binding)',1,3,5,3)"
        $expectedCount = 3
        $oldProof = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333RecoveredPhysicalPair.sql')).Trim().TrimEnd(';')
        $predecessor += " AND ($oldProof) AND EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy WHERE
            (tenant_id,queue_id,binding,customer_minutes,max_customer_attempts,platform_minutes,max_platform_faults)=
            ('$($old.tenant)','$($old.queue)','$($old.binding)',1,3,5,3))"
    }
    $episodeConflict = 'EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes)'
    if ($platformFault) {
        $old = $stationDiagnosticImages.manual333Next
        $knownPolicy += ",(uuid '$($old.tenant)',uuid '$($old.queue)',uuid '$($old.binding)',1,3,5,3)"
        $expectedCount = 4
        $oldProof = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333CompletedManual.sql')).Trim().TrimEnd(';')
        $predecessor += " AND ($oldProof) AND EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,generation)=('$($old.tenant)','$($old.binding)') AND NOT enabled AND drained)"
        $episodeConflict = "EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes WHERE (tenant_id,attempt_id)<>(uuid '$($old.tenant)',uuid '2b3e42eb-8e82-4197-9730-42eadc71c708'))"
    }
    if ($faultRetry) {
        $old = $stationDiagnosticImages.platformPreflight333
        $knownPolicy += ",(uuid '$($old.tenant)',uuid '$($old.queue)',uuid '$($old.binding)',1,3,5,3)"
        $expectedCount = 5
        $oldProof = (& (Join-Path $PSScriptRoot 'Close-Callback333CompletedPlatformRoute.ps1') -FailedReadyPreflight -ProofOnly).Trim().TrimEnd(';')
        $predecessor += " AND ($oldProof) AND EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,generation)=('$($old.tenant)','$($old.binding)') AND NOT enabled AND drained)"
    }
    $sql = @'
BEGIN ISOLATION LEVEL SERIALIZABLE;
SET LOCAL statement_timeout='5s';
SELECT pg_advisory_xact_lock(963634) AS global_lock \gset
SELECT pg_advisory_xact_lock(hashtextextended('__TENANT__',963634)) AS tenant_lock \gset
DO $gate$ BEGIN
    IF (SELECT system_identifier::text FROM pg_control_system())<>'7714077369538420775'
        OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384
        OR session_user<>'v2_bootstrap'
        OR (SELECT count(*) FROM v2_voice.bindings WHERE enabled)<>1
        OR NOT EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,queue_id,generation)=('__TENANT__','__QUEUE__','__BINDING__')
            AND enabled AND NOT drained AND browser_enabled AND media_enabled AND local_callback_offers AND local_callback_reservations)
        OR NOT EXISTS (SELECT FROM v2_voice.callback_physical_completions WHERE tenant_id='f11a134e-a45b-4e7c-b30e-dd50bade68f1'
            AND attempt_id='2593a43f-6d51-496d-ba2f-7525ece6fb5f')
        OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
        OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
        OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
        OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
        OR (__EPISODE_CONFLICT__)
        OR EXISTS (SELECT FROM v2_voice.callback_requests WHERE tenant_id='__TENANT__')
        OR EXISTS (SELECT FROM v2_identity.sessions WHERE expires_at>clock_timestamp() AND tenant_id<>'__TENANT__')
        OR NOT (__PREDECESSOR__)
        OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy WHERE
            (tenant_id,queue_id,binding,customer_minutes,max_customer_attempts,platform_minutes,max_platform_faults) NOT IN (__POLICY__))
    THEN RAISE EXCEPTION 'The installed manual acceptance database boundary changed'; END IF;
END; $gate$;
INSERT INTO v2_voice.callback_local_deferral_policy(tenant_id,queue_id,binding,customer_minutes,max_customer_attempts,platform_minutes,max_platform_faults)
VALUES ('__TENANT__','__QUEUE__','__BINDING__',1,3,5,3)
ON CONFLICT (tenant_id,queue_id,binding) DO NOTHING;
SELECT count(*) FROM v2_voice.callback_local_deferral_policy;
__FINISH__
'@
    $sql = $sql.Replace('__TENANT__',$manual.tenant).Replace('__QUEUE__',$manual.queue).Replace('__BINDING__',$manual.binding).
        Replace('__PREDECESSOR__',$predecessor).Replace('__POLICY__',$knownPolicy).Replace('__EPISODE_CONFLICT__',$episodeConflict).Replace('__FINISH__',$finish)
    $count = $sql | & kubectl.exe @kube exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
    if ($LASTEXITCODE -or $count -cne [string]$expectedCount) { throw 'The exact scoped manual policy transaction failed.' }
}

function Set-ManualFlag($Deployment, [bool] $DryRun, [bool] $Disable) {
    $envList = @($Deployment.spec.template.spec.containers[0].env)
    $index = [Array]::FindIndex([object[]]$envList,[Predicate[object]]{ param($entry) $entry.name -ceq $flag })
    $matches = @($envList | Where-Object name -CEQ $flag)
    if ($matches.Count -gt 1 -or ($matches.Count -eq 1 -and ($matches[0].value -cne 'true' -or $matches[0].valueFrom)) -or
        (!$Disable -and $index -ge 0)) { throw 'Manual Call Later flag is outside its expected state.' }
    if ($Disable -and $index -lt 0) { return }
    $envPath = '/spec/template/spec/containers/0/env'
    $path = if ($Disable) { "$envPath/$index" } else { "$envPath/-" }
    $operation = if ($Disable) { @{op='remove';path=$path} } else { @{op='add';path=$path;value=@{name=$flag;value='true'}} }
    $operations = @(
        @{op='test';path='/metadata/uid';value=$Deployment.metadata.uid},
        @{op='test';path='/metadata/resourceVersion';value=$Deployment.metadata.resourceVersion},
        @{op='test';path=$envPath;value=$envList},
        $operation
    )
    $file = Join-Path $root ('.cache/ppv2-333-manual-cas-' + [Guid]::NewGuid().ToString('N') + '.json')
    try {
        [IO.File]::WriteAllText($file,(ConvertTo-Json -InputObject $operations -Depth 18 -Compress))
        $command = @('patch','deployment/platform-tenant','--type=json','--patch-file',$file,'-o','json')
        if ($DryRun) { $command += '--dry-run=server' }
        $target = Invoke-LocalKube @command | ConvertFrom-Json
        foreach ($template in @($Deployment.spec.template,$target.spec.template)) {
            $template.spec.containers[0].env = @($template.spec.containers[0].env | Where-Object name -CNE $flag)
        }
        if ((ConvertTo-Json $Deployment.spec.template -Depth 55 -Compress) -cne (ConvertTo-Json $target.spec.template -Depth 55 -Compress)) {
            throw 'The Platform flag operation changed another field.'
        }
    } finally { if (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file } }
}

function Wait-ManualPlatform {
    Invoke-LocalKube rollout status deployment/platform-tenant --timeout=60s --request-timeout=65s | Out-Null
    Get-ManualPlatform
}

if (!$Close) { Read-ManualBoundary }
elseif ((Invoke-LocalKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472') {
    throw 'Expected the exact local V2 cluster.'
}
Set-ManualFlag (Get-ManualPlatform -AllowTransition:$Close) $true $Close
if (!$Close) { Invoke-ManualPolicy $false }
if (!$Apply) { Write-Output 'The isolated manual acceptance preview passed.'; return }
if (!$Close) { Read-ManualBoundary; Invoke-ManualPolicy $true }
try {
    Set-ManualFlag (Get-ManualPlatform -AllowTransition:$Close) $false $Close
    $ready = Wait-ManualPlatform
    $flags = @($ready.spec.template.spec.containers[0].env | Where-Object name -CEQ $flag)
    if ((!$Close -and ($flags.Count -ne 1 -or $flags[0].value -cne 'true')) -or ($Close -and $flags.Count -ne 0)) {
        throw 'The Ready Platform deployment failed flag readback.'
    }
} catch {
    if (!$Close) {
        Set-ManualFlag (Get-ManualPlatform -AllowTransition) $false $true
        $recovered = Wait-ManualPlatform
        if (@($recovered.spec.template.spec.containers[0].env | Where-Object name -CEQ $flag).Count) {
            throw 'The isolated acceptance flag could not be closed.'
        }
    }
    throw
}
if ($Close -and $platformFault) { Write-Output "The isolated $($AcceptanceScope.Substring(8)) Platform preflight flag is closed." }
elseif ($Close) { Write-Output 'The isolated manual acceptance flag is closed.' }
elseif ($platformFault) { Write-Output 'The single immutable policy and scoped Platform preflight flag are installed.' }
else { Write-Output 'The single immutable policy and scoped Call Later flag are installed.' }
