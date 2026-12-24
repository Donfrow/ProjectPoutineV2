[CmdletBinding()]
param(
    [switch] $Readback,
    [switch] $Qualification,
    [switch] $Preview,
    [string] $PredecessorEvidencePath,
    [ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $ReplacementScope,
    [ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $TenantId,
    [ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $ExpectedLauncherUID
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationLiveVoicePin.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=25s')
if (@(@($Readback,$Qualification,$Preview) | Where-Object { $_ }).Count -gt 1 -or
    [bool]$ReplacementScope -ne [bool]$TenantId -or ($ReplacementScope -and $Qualification) -or
    ($Preview -and !$ReplacementScope) -or ($ExpectedLauncherUID -and !($ReplacementScope -and $Readback))) {
    throw 'Choose installed readback, isolated qualification, or the explicit replacement scope and tenant.'
}
if ($ReplacementScope -ceq '332dec13fb' -and
    ($ReplacementScope -cne $stationDiagnosticImages.fifteenthReplacement -or $TenantId -cne $stationDiagnosticImages.fifteenthTenant)) {
    throw 'The fifteenth replacement launcher requires the commissioned tenant.'
}
if ($ReplacementScope -ceq '332dec13fc' -and
    ($ReplacementScope -cne $stationDiagnosticImages.sixteenthReplacement -or $TenantId -cne $stationDiagnosticImages.sixteenthTenant)) {
    throw 'The sixteenth replacement launcher requires the commissioned tenant.'
}
if ($ReplacementScope -ceq '332dec13fd' -and
    ($ReplacementScope -cne $stationDiagnosticImages.seventeenthReplacement -or $TenantId -cne $stationDiagnosticImages.seventeenthTenant)) {
    throw 'The seventeenth replacement launcher requires the commissioned tenant.'
}
if ($ReplacementScope -ceq '332dec13fe' -and
    ($ReplacementScope -cne $stationDiagnosticImages.eighteenthReplacement -or $TenantId -cne $stationDiagnosticImages.eighteenthTenant)) {
    throw 'The eighteenth replacement launcher requires the commissioned tenant.'
}
if ($ReplacementScope -ceq '332dec13ff' -and
    ($ReplacementScope -cne $stationDiagnosticImages.nineteenthReplacement -or $TenantId -cne $stationDiagnosticImages.nineteenthTenant)) {
    throw 'The nineteenth replacement launcher requires the commissioned tenant.'
}
$manualNext = $ReplacementScope -ceq '333dec1603'
$platformRetry = $ReplacementScope -ceq '333dec1605'
$platformFault = $ReplacementScope -cin @('333dec1604','333dec1605')
$eleventh = $ReplacementScope -ceq '333dec1611'
$tenth = $eleventh -or $ReplacementScope -ceq '333dec1610'
$ninth = $tenth -or $ReplacementScope -ceq '333dec1609'
$retry08 = $ninth -or $ReplacementScope -ceq '333dec1608'
$successor = $retry08 -or $ReplacementScope -ceq '333dec1607'
$noAnswer = $successor -or $ReplacementScope -ceq '333dec1606'
$manualRetry = $noAnswer -or $ReplacementScope -cin @('333dec1602','333dec1603','333dec1604','333dec1605')
$manual333 = $manualRetry -or $ReplacementScope -ceq '333dec1601'
$retry = if ($platformFault) { Get-Callback333PlatformPreflightIdentity $ReplacementScope }
    elseif ($eleventh) { Get-Callback333EleventhIdentity } elseif ($tenth) { Get-Callback333TenthIdentity } elseif ($ninth) { Get-Callback333NinthIdentity } elseif ($retry08) { Get-Callback333RetryIdentity } elseif ($successor) { Get-Callback333SuccessorIdentity }
    elseif ($noAnswer) { Get-Callback333NoAnswerIdentity }
    elseif ($manualNext) { $stationDiagnosticImages.manual333Next } else { $stationDiagnosticImages.manual333Retry }
$noAnswerPrior = if ($eleventh) { Get-Callback333TenthIdentity } elseif ($tenth) { Get-Callback333NinthIdentity } elseif ($ninth) { Get-Callback333RetryIdentity } elseif ($retry08) { Get-Callback333SuccessorIdentity } elseif ($successor) { Get-Callback333NoAnswerIdentity } elseif ($noAnswer) { Get-Callback333PlatformPreflightIdentity '333dec1605' }
if (($noAnswer -and ($TenantId -cne $retry.tenant -or (!$successor -and !$Readback -and !$PredecessorEvidencePath))) -or
    ($PredecessorEvidencePath -and !$noAnswer)) { throw 'The exact 06 launcher requires its commissioned tenant and completed 05 evidence.' }
$completed05Proof = if ($eleventh) { Get-Callback333EleventhProof } elseif ($tenth) { Get-Callback333TenthProof } elseif ($ninth) { Get-Callback333NinthProof } elseif ($retry08) { Get-Callback333RetryProof } elseif ($successor) { Get-Callback333SuccessorProof } elseif ($noAnswer -and !$Readback) { Get-Callback333NoAnswerPredecessorProof $PredecessorEvidencePath }
$fixture = if ($platformRetry) {
    @('d1baf3e5-28e1-483f-ada1-68b50cfd7841','50b173f6-d4bd-4e1a-939a-851cf59bfe37',
        '4213c03d-29c2-4f17-b7fa-8afe4ac7f3ff','638be336-40a8-414d-85b8-f58b3d297315')
} elseif ($platformFault) {
    @('ca715421-25df-4076-9a3e-359b29984e04','21a34ac9-6c4a-42a7-aa71-b940e20beb0c',
        'f0868ca0-7668-49ec-bf67-ef22b907b121','a21ef97d-d352-412c-b39e-bdd5f9014710')
} elseif ($manualNext) {
    @('3a02c610-cf7d-4d2e-b376-aef696e5f9fd','1a4d1b34-a65d-46dd-a297-8ec7ba6c9ea4',
        '2f74d157-61fb-4e3b-84ce-fb7ff334cb76','af11c1b4-d977-452b-8fef-f4ed184c444a')
} else {
    @('1248ef6c-2b59-4a36-b496-772549d4ac45','2657b2fa-2ca7-47d3-89a5-8284f88a9b9b',
        '01c5a95a-493f-45a2-b782-a1dd70183273','17ac5e8c-4a53-4545-bb16-03875e52ca6f')
}
if ($manualRetry -and !$noAnswer -and ($retry.scope -cne $ReplacementScope -or $TenantId -cne $retry.tenant -or
    (@($retry.tenant,$retry.queue,$retry.workflow,$retry.loginSecretUID) -join '|') -cne ($fixture -join '|') -or
    $retry.workflowRevision -ne 1 -or $retry.postgresPod -cne '36740ce8-b923-4849-82e0-903180fd8c94' -or
    (!$platformFault -and $retry.voice -cne $stationDiagnosticImages.manual333.voice) -or
    ($platformFault -and ((!$platformRetry -and $retry.predecessorVoiceImage -cne $stationDiagnosticImages.manual333Next.voice) -or
        $retry.voice -cne 'docker.io/projectpoutine-v2/voice@sha256:542cb0c2a2a00d2f1ed0f410b82c8e3f40b78287b7afaa7f52ec77bf3da5f811')))) {
    throw 'The 3.33 retry launcher requires the exact commissioned synthetic fixture and existing Voice image.'
}
if ($ReplacementScope -ceq '333dec1601' -and $TenantId -cne '4a2495a6-a6a1-4d3d-9015-582e245dfd47') {
    throw 'The 3.33 manual acceptance launcher requires its commissioned synthetic tenant.'
}
$databasePod = if ($successor) { $retry.postgresPod } elseif ($manual333) { '36740ce8-b923-4849-82e0-903180fd8c94' } else { 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' }
$originalName = 'station-enrollment-launcher'
$name = if ($Qualification) { 'station-enrollment-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,10) }
    elseif ($ReplacementScope) { "$originalName-$ReplacementScope" } else { $originalName }
$image = $stationStandbyVoiceImage
$actorImage = 'docker.io/projectpoutine-v2/voice@sha256:eb991593f926b46f7ac9d18975d4c259587dc94ce4b392a7ab83720bfe2ee626'
$labels = @{'app.kubernetes.io/name'=$name; 'projectpoutine.version'='v2'; 'projectpoutine.station-enrollment'='launcher'}
if ($ReplacementScope) {
    $labels['projectpoutine.callback-replacement'] = $ReplacementScope
    $labels['projectpoutine.callback-tenant'] = $TenantId
}
$platform = @{'app.kubernetes.io/name'='platform-tenant'; 'projectpoutine.version'='v2'}
$objects = [Collections.Generic.List[object]]::new()

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Exact local V2 launcher Kubernetes command failed.' }
}

function Read-OriginalLauncherIdentity {
    $stamp = foreach ($resource in @("pod/$originalName","secret/$originalName","configmap/$originalName",
        "networkpolicy/$originalName","networkpolicy/$originalName-ingress")) {
        if ($manual333 -and $resource -ceq "pod/$originalName") {
            $uid = Kube get $resource --ignore-not-found -o 'jsonpath={.metadata.uid}'
            if ($uid) { throw 'The previous launcher Pod has reappeared since the commissioned baseline.' }
            'absent'
            continue
        }
        $fields = (Kube get $resource -o 'jsonpath={.metadata.uid}|{.metadata.resourceVersion}|{.metadata.deletionTimestamp}') -split '\|'
        if ($fields.Count -ne 3 -or $fields[0] -cnotmatch '^[a-f0-9-]{36}$' -or $fields[1] -cnotmatch '^[0-9]+$' -or $fields[2]) {
            throw 'The original launcher resource identity could not be preserved.'
        }
        $fields[0]
    }
    if ($manualRetry) {
        $prior = "$originalName-333dec1601"
        $priorResources = [ordered]@{
            "pod/$prior"='9173191b-f2ca-4adb-82b4-007fefee9f09'
            "secret/$prior"='e35e09ca-edd3-48c9-8474-fbf106a1a808'
            "configmap/$prior"='810b856f-e61f-407a-b1b3-549ab695ad14'
            "networkpolicy/$prior"='81654792-7ca0-4a11-b497-15784b6e37d0'
            "networkpolicy/$prior-ingress"='0739413e-1e81-4b8e-83aa-e92f9cf40776'
        }
        if ($manualNext -or $platformFault -or $noAnswer) {
            $second = "$originalName-333dec1602"
            $priorResources["pod/$second"] = '266131a9-d517-42fd-8ef4-3d123e36bab4'
            $priorResources["secret/$second"] = '7847489f-15ad-48ea-8f59-fdd8abbb3917'
            $priorResources["configmap/$second"] = 'd1c5d331-4176-467c-bd47-1141cfe773c5'
            $priorResources["networkpolicy/$second"] = '05d9ff4b-730e-417d-84c3-ee67b5bb2ce8'
            $priorResources["networkpolicy/$second-ingress"] = '77049b14-964b-440f-b3d7-69960ab6e6ad'
        }
        if ($platformFault -or $noAnswer) {
            $third = "$originalName-333dec1603"
            $priorResources["pod/$third"] = '0a6a3b40-1ce8-4e93-a7b7-2ce48801492c'
            $priorResources["secret/$third"] = '755154c3-ccc7-4cad-bd89-249600816021'
            $priorResources["configmap/$third"] = 'bd269185-d68c-40fa-99d2-d5d0e90a76f1'
            $priorResources["networkpolicy/$third"] = '68819bbf-e70a-4177-9127-8c0373aecb61'
            $priorResources["networkpolicy/$third-ingress"] = '3332a9a5-cad7-4a77-91a9-43a34af85de5'
        }
        if ($platformRetry -or $noAnswer) {
            $fourth = "$originalName-333dec1604"
            $priorResources["pod/$fourth"] = 'ec8b31f0-52cc-4a24-a43f-d77acfd9ab24'
            $priorResources["secret/$fourth"] = 'cf2140b7-f37c-4ce0-aa64-404a0de3205e'
            $priorResources["configmap/$fourth"] = '9b04aa9f-dd3f-4b50-a3da-90350133bf94'
            $priorResources["networkpolicy/$fourth"] = 'b4cb7f3c-00e5-42c6-9949-b32fe9378613'
            $priorResources["networkpolicy/$fourth-ingress"] = 'b234470d-b59a-49cd-8db7-337c7f5d9aa8'
        }
        if ($noAnswer) {
            $fifth = "$originalName-333dec1605"
            $priorResources["pod/$fifth"] = '3be23d03-7c86-45bb-9489-535bbcd1fefb'
            $priorResources["secret/$fifth"] = 'd56417b3-0173-4fa1-bbf6-fc979d6a6816'
            $priorResources["configmap/$fifth"] = '38a5b076-cf8e-46e1-b012-293c9aafa585'
            $priorResources["networkpolicy/$fifth"] = '950175b6-a9b6-413a-9190-f95d8745ba6d'
            $priorResources["networkpolicy/$fifth-ingress"] = 'd391353c-1005-4714-9b04-f4f2472fd555'
        }
        if ($successor) {
            $sixth = "$originalName-333dec1606"
            $priorResources["secret/$sixth"] = $stationDiagnosticImages.installedNoAnswer333.launcherCredentialUID
            $priorResources["configmap/$sixth"] = $stationDiagnosticImages.installedNoAnswer333.launcherTrustUID
            $priorResources["networkpolicy/$sixth"] = '0f388b4b-9f25-4568-8aa7-3b4332e34ad6'
            $priorResources["networkpolicy/$sixth-ingress"] = 'd965f730-6ce9-4168-b5a8-0ca98a43329b'
        }
        if ($retry08) {
            $seventh = "$originalName-333dec1607"
            $priorResources["pod/$seventh"] = $stationDiagnosticImages.installedNoAnswer333Successor.launcherUID
            $priorResources["secret/$seventh"] = $stationDiagnosticImages.installedNoAnswer333Successor.launcherCredentialUID
            $priorResources["configmap/$seventh"] = $stationDiagnosticImages.installedNoAnswer333Successor.launcherTrustUID
            $priorResources["networkpolicy/$seventh"] = '9b01c503-505d-48f8-8600-5335ed8e07b1'
            $priorResources["networkpolicy/$seventh-ingress"] = '9e9e5539-358e-4efc-b347-8d121fbeb760'
        }
        if ($ninth) {
            $eighth = "$originalName-333dec1608"
            $priorResources["pod/$eighth"] = $stationDiagnosticImages.installedNoAnswer333Retry.launcherUID
            $priorResources["secret/$eighth"] = $stationDiagnosticImages.installedNoAnswer333Retry.launcherCredentialUID
            $priorResources["configmap/$eighth"] = $stationDiagnosticImages.installedNoAnswer333Retry.launcherTrustUID
            $priorResources["networkpolicy/$eighth"] = '4717b5b0-42cb-4f78-a57f-162bacc3c837'
            $priorResources["networkpolicy/$eighth-ingress"] = '34be582c-08fe-415d-ba3a-6fd47f70352b'
        }
        if ($tenth) {
            $ninthName = "$originalName-333dec1609"
            $priorResources["pod/$ninthName"] = $stationDiagnosticImages.installedNoAnswer333Ninth.launcherUID
            $priorResources["secret/$ninthName"] = $stationDiagnosticImages.installedNoAnswer333Ninth.launcherCredentialUID
            $priorResources["configmap/$ninthName"] = $stationDiagnosticImages.installedNoAnswer333Ninth.launcherTrustUID
            $priorResources["networkpolicy/$ninthName"] = '2c71bc42-cc15-47a3-a7e5-7753e00c8b86'
            $priorResources["networkpolicy/$ninthName-ingress"] = 'd78935a9-a3fa-474e-a890-1e8393cd43dd'
        }
        if ($eleventh) {
            $tenthName = "$originalName-333dec1610"
            $priorResources["pod/$tenthName"] = $noAnswerPrior.launcherUID
            $priorResources["secret/$tenthName"] = $noAnswerPrior.launcherCredentialUID
            $priorResources["configmap/$tenthName"] = $noAnswerPrior.launcherTrustUID
            $priorResources["networkpolicy/$tenthName"] = '19511592-95be-4d63-afc1-8fbfdceea901'
            $priorResources["networkpolicy/$tenthName-ingress"] = 'a5941390-f033-46b1-84cf-be80b0a81bda'
        }
        foreach ($resource in $priorResources.Keys) {
            if ($successor -and $resource.StartsWith('pod/') -and $resource -cnotin @("pod/$originalName-333dec1607","pod/$originalName-333dec1608","pod/$originalName-333dec1609","pod/$originalName-333dec1610")) {
                if (Kube get $resource --ignore-not-found -o name) { throw 'A previous launcher Pod reappeared.' }
                $stamp += 'absent'
                continue
            }
            $entry = Kube get $resource -o 'jsonpath={.metadata.uid}|{.metadata.resourceVersion}|{.metadata.deletionTimestamp}'
            $fields = $entry -split '\|'
            if ($fields.Count -ne 3 -or $fields[0] -cne $priorResources[$resource] -or $fields[1] -cnotmatch '^[0-9]+$' -or $fields[2]) {
                throw 'The exact predecessor launcher resources changed.'
            }
            $stamp += $entry
        }
    }
    $stamp -join '|'
}

function Read-ReplacementTenantState {
    if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $databasePod) {
        throw 'The replacement launcher requires the exact installed local database pod.'
    }
    if ($manualNext -or $platformFault) {
        $proofName = if ($platformFault) { 'Read-Callback333CompletedManual.sql' } else { 'Read-Callback333RecoveredPhysicalPair.sql' }
        $priorProof = [IO.File]::ReadAllText((Join-Path $PSScriptRoot $proofName))
        $priorState = Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 `
            -c ("BEGIN READ ONLY;`n$priorProof`nROLLBACK;")
        if ($priorState -cne 't') { throw 'The recovered 3.33 predecessor no longer matches its immutable evidence.' }
    }
    if ($platformRetry) {
        $priorProof = & (Join-Path $PSScriptRoot 'Close-Callback333CompletedPlatformRoute.ps1') -FailedReadyPreflight -ProofOnly
        if (!$priorProof -or (Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 `
            -c ("BEGIN READ ONLY;`n$priorProof;`nROLLBACK;")) -cne 't') {
            throw 'The exact retired 04 Browser Ready and original queue-rank evidence changed.'
        }
    }
    if ($successor) {
        $checked = "BEGIN READ ONLY; SET LOCAL jit=off; SET LOCAL join_collapse_limit=1;`n$completed05Proof;`nROLLBACK;" | & $kubectl @scope exec -i postgres-0 '--' env 'PGOPTIONS=-c jit=off -c join_collapse_limit=1 -c from_collapse_limit=1 -c work_mem=256kB' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
        if ($LASTEXITCODE -or $checked -cne 't') { throw 'The expired 06 predecessor changed.' }
    } elseif ($noAnswer -and (Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 `
        -c ("BEGIN READ ONLY; SET LOCAL jit=off; SET LOCAL join_collapse_limit=1;`n$completed05Proof;`nROLLBACK;")) -cne 't') {
        throw 'The exact completed 05 original-rank evidence and drained route changed.'
    }
    if ($noAnswer) {
        $sealed = Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c @'
BEGIN READ ONLY;
SELECT count(*)=3 FROM pg_authid r
WHERE r.rolname IN ('v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply')
  AND NOT r.rolcanlogin AND r.rolpassword IS NULL AND NOT EXISTS (SELECT FROM pg_stat_activity s WHERE s.usesysid=r.oid);
ROLLBACK;
'@
        if ($sealed -cne 't') { throw 'The dormant 06 launcher requires all three no-answer database roles sealed.' }
    }
    $identityCheck = ''
    if ($manual333) {
        $secretName = "callback332-acceptance-login-$ReplacementScope"
        $credentialUID = if ($manualRetry) { $retry.loginSecretUID } else { '51e3058c-3888-4267-8bf2-8f97a3913369' }
        $queue = if ($manualRetry) { $retry.queue } else { '77b1273a-89be-4ecc-91a3-1bc90167a058' }
        $workflow = if ($manualRetry) { $retry.workflow } else { '7a5775ff-b22c-41ab-a16d-3d4fa86eecee' }
        $identity = Kube get secret $secretName -o 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.callback-replacement}'
        if ($identity -cne "$credentialUID|true|$ReplacementScope") {
            throw 'The commissioned 3.33 login Secret changed.'
        }
        $identityCheck = @"
   OR NOT EXISTS (SELECT FROM v2_routing.queues q JOIN v2_workflow.publications p USING (tenant_id)
     JOIN v2_workflow.revisions r ON (r.tenant_id,r.workflow_id,r.number)=(p.tenant_id,p.workflow_id,p.number)
     WHERE (q.tenant_id,q.id,p.workflow_id,p.number)=('$TenantId','$queue','$workflow',1)
       AND EXISTS (SELECT FROM jsonb_array_elements(convert_from(r.snapshot,'UTF8')::jsonb->'nodes') n
           WHERE n->>'kind'='callback' AND n->'config'->>'queueId'=q.id::text))
   OR EXISTS (SELECT FROM v2_voice.bindings WHERE tenant_id='$TenantId')
   OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy WHERE tenant_id='$TenantId')
   OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE tenant_id='$TenantId')
   OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE tenant_id='$TenantId')
"@
    }
    $query = @"
BEGIN READ ONLY;
SELECT CASE
 WHEN (SELECT system_identifier::text FROM pg_control_system())<>'7714077369538420775'
   OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384 THEN 'wrong-database'
 WHEN NOT EXISTS (SELECT FROM v2_identity.tenants WHERE id='$TenantId') THEN 'awaiting-tenant'
 WHEN NOT EXISTS (SELECT FROM v2_identity.tenants WHERE id='$TenantId' AND slug ~ '^callback332-$ReplacementScope[0-9a-f]{10}$')
   OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE tenant_id='$TenantId')
   OR EXISTS (SELECT FROM v2_voice.callback_local_station_operator_plans WHERE tenant_id='$TenantId')
   $identityCheck THEN 'wrong-tenant'
 ELSE 'eligible'
END;
ROLLBACK;
"@
    $state = Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $query
    if ($state -cnotin @('eligible','awaiting-tenant')) {
        throw 'The replacement launcher tenant is outside the exact unused acceptance scope.'
    }
    $state
}

function New-LauncherObject([string] $Kind, [string] $ObjectName, $Fields) {
    $api = if ($Kind -ceq 'NetworkPolicy') { 'networking.k8s.io/v1' } else { 'v1' }
    $definition = @{apiVersion=$api;kind=$Kind;metadata=@{namespace=$namespace;name=$ObjectName;labels=$labels}}
    foreach ($key in $Fields.Keys) { $definition[$key] = $Fields[$key] }
    if ($manual333) {
        $definition | ConvertTo-Json -Depth 40 -Compress | & $kubectl @scope create -f - --dry-run=server -o name | Out-Null
        if ($LASTEXITCODE) { throw "The exact 3.33 launcher $Kind did not pass server dry-run." }
    }
    $response = @($definition | ConvertTo-Json -Depth 40 -Compress | & $kubectl @scope create -f - `
        -o 'jsonpath={.metadata.uid}')
    if ($LASTEXITCODE -ne 0 -or $response.Count -ne 1 -or $response[0] -cnotmatch '^[a-f0-9-]{36}$') {
        throw "Could not create an exact $Kind for Station enrollment."
    }
    $objects.Add(@{kind=$Kind;name=$ObjectName;uid=$response[0]})
}

function Get-ActorSecurity([int] $User) {
    @{runAsNonRoot=$true;runAsUser=$User;runAsGroup=65532;allowPrivilegeEscalation=$false;
        readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
}

function Invoke-LauncherShell([string] $Actor, [string] $Script, [string] $Address = '') {
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r",'')))
    Kube exec $name -c $Actor '--' /bin/sh -ec "printf %s $encoded | base64 -d | /bin/sh -se -- $Address"
}

function Remove-CreatedLauncherObjects {
    for ($i=$objects.Count-1; $i -ge 0; $i--) {
        $item = $objects[$i]
        $path = switch ($item.kind) {
            'Pod' { "api/v1/namespaces/$namespace/pods" }
            'Secret' { "api/v1/namespaces/$namespace/secrets" }
            'ConfigMap' { "api/v1/namespaces/$namespace/configmaps" }
            'NetworkPolicy' { "apis/networking.k8s.io/v1/namespaces/$namespace/networkpolicies" }
        }
        @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$item.uid}} | ConvertTo-Json -Compress |
            & $kubectl @scope delete --raw "/$path/$($item.name)" -f - | Out-Null
        if ($LASTEXITCODE -ne 0) { throw "Exact cleanup failed for $($item.kind)/$($item.name)." }
    }
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get node "$context-server-0" -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 endpoint and node.'
}
$voice = Kube get deployment voice-switch -o json | ConvertFrom-Json
$service = Kube get service voice-ingress -o json | ConvertFrom-Json
$voicePin = $image
$diagnosticSuccessor = $manual333 -or ($ReplacementScope -ceq $stationDiagnosticImages.subsequentReplacement -and
    $TenantId -ceq $stationDiagnosticImages.subsequentTenant) -or ($ReplacementScope -ceq $stationDiagnosticImages.protectedReplacement -and
    $TenantId -ceq $stationDiagnosticImages.protectedTenant) -or ($ReplacementScope -ceq $stationDiagnosticImages.preparedReplacement -and
    $TenantId -ceq $stationDiagnosticImages.preparedTenant) -or ($ReplacementScope -ceq $stationDiagnosticImages.tenthReplacement -and
    $TenantId -ceq $stationDiagnosticImages.tenthTenant) -or ($ReplacementScope -ceq $stationDiagnosticImages.eleventhReplacement -and
    $TenantId -ceq $stationDiagnosticImages.eleventhTenant) -or ($ReplacementScope -ceq $stationDiagnosticImages.twelfthReplacement -and
    $TenantId -ceq $stationDiagnosticImages.twelfthTenant) -or ($ReplacementScope -ceq $stationDiagnosticImages.thirteenthReplacement -and
    $TenantId -ceq $stationDiagnosticImages.thirteenthTenant) -or ($ReplacementScope -ceq $stationDiagnosticImages.fourteenthReplacement -and
    $TenantId -ceq $stationDiagnosticImages.fourteenthTenant) -or ($ReplacementScope -ceq $stationDiagnosticImages.fifteenthReplacement -and
    $TenantId -ceq $stationDiagnosticImages.fifteenthTenant) -or ($ReplacementScope -ceq $stationDiagnosticImages.sixteenthReplacement -and
    $TenantId -ceq $stationDiagnosticImages.sixteenthTenant) -or ($ReplacementScope -ceq $stationDiagnosticImages.seventeenthReplacement -and
    $TenantId -ceq $stationDiagnosticImages.seventeenthTenant) -or ($ReplacementScope -ceq $stationDiagnosticImages.eighteenthReplacement -and
    $TenantId -ceq $stationDiagnosticImages.eighteenthTenant) -or ($ReplacementScope -ceq $stationDiagnosticImages.nineteenthReplacement -and
    $TenantId -ceq $stationDiagnosticImages.nineteenthTenant)
$predecessorVoiceImage = if ($diagnosticSuccessor) { $stationDiagnosticImages.voice } else { $stationPhysicalVoiceImage }
if ($manualRetry) { $predecessorVoiceImage = $retry.voice }
if ($noAnswer) { $predecessorVoiceImage = $noAnswerPrior.voice }
if ($platformFault) {
    $allowedImage = $voice.spec.template.spec.containers[0].image
    if ($allowedImage -ceq $retry.predecessorVoiceImage) { $predecessorVoiceImage = $allowedImage }
    elseif (!$Readback) { throw 'Dormant platform retry commissioning requires the guarded source Voice image.' }
}
if (($Readback -or $ReplacementScope) -and $voice.spec.template.spec.containers[0].image -ceq $predecessorVoiceImage) {
    $physicalPods = @((Kube get pods -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items)
    if ($physicalPods.Count -ne 1 -or $voice.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or
        $voice.status.observedGeneration -ne $voice.metadata.generation -or
        $physicalPods[0].metadata.annotations.'projectpoutine.station-physical-rollout' -cne
            $voice.spec.template.metadata.annotations.'projectpoutine.station-physical-rollout') {
        throw 'The installed physical Station Voice rollout changed.'
    }
    $voicePin = Get-CallbackStationLiveVoicePin $physicalPods[0] -SuccessorPreparation:($successor -and $physicalPods[0].metadata.annotations.'projectpoutine.station-no-answer-candidate' -ceq $noAnswerPrior.replacementScope)
    if ($manualRetry -and $voicePin -cne $predecessorVoiceImage) { throw 'The 3.33 retry Voice image does not match its reviewed pin.' }
    $previewRestored = $platformRetry -and $Preview -and !$retry.preparedVoicePod
    if ($platformFault -and !$Readback -and !$previewRestored -and ($physicalPods[0].metadata.uid -cnotmatch '^[a-f0-9-]{36}$' -or
        $physicalPods[0].metadata.uid -cne $retry.preparedVoicePod -or
        @($physicalPods[0].spec.volumes | Where-Object { $_.name -ceq 'callback-station-native' -and
            $_.secret.secretName -ceq $retry.nativeSecret }).Count -ne 1 -or
        (Kube get secret $retry.nativeSecret -o 'jsonpath={.metadata.uid}') -cne $retry.nativeSecretUID)) {
        throw 'The exact dark platform retry runtime is not ready for dormant launcher commissioning.'
    }
    if ($platformRetry -and !$Readback) {
        $guardedSip = & (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') `
            -VoicePodUID $physicalPods[0].metadata.uid -RolloutScope '54feb01873' -GuardedPredecessor | ConvertFrom-Json
        $expectedCore = if ($previewRestored) { '60cf2711-6259-43b2-a503-02991d812795' } else { $retry.preparedCore }
        if ($guardedSip.voicePod -cne $physicalPods[0].metadata.uid -or $guardedSip.core -cne $expectedCore -or $guardedSip.kind -or
            $guardedSip.configUID -cne $retry.predecessorSipUID -or
            ($previewRestored -and ($physicalPods[0].metadata.uid -cne $retry.prepareSourceVoicePod -or
                @($physicalPods[0].metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' -and
                    $_.uid -ceq $retry.prepareSourceReplicaSet }).Count -ne 1)) -or
            (Kube get configmap voice-route-config -o 'jsonpath={.data.generation}')) {
            throw 'The restored guarded 04 Voice and closed route do not match the exact 05 commissioning boundary.'
        }
    }
    if ($noAnswer -and !$Readback) {
        $pod = $physicalPods[0]
        $owner = @($pod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
        if ($pod.metadata.uid -cne $retry.preparedVoicePod -or $owner.Count -ne 1 -or $owner[0].uid -cne $retry.preparedVoiceReplicaSet -or
            (!$successor -and $retry.nativeSecret -cne 'callback-station-native-d62fd12feaba') -or
            $retry.nativeSecretUID -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z' -or
            @($pod.spec.volumes | Where-Object { $_.name -ceq 'callback-station-native' -and $_.secret.secretName -ceq $retry.nativeSecret }).Count -ne 1 -or
            (Kube get secret $retry.nativeSecret -o 'jsonpath={.metadata.uid}|{.immutable}') -cne "$($retry.nativeSecretUID)|true" -or
            (Kube exec $pod.metadata.name -c voice-switch '--' /bin/cat /voice-runtime/station-qa-runtime) -cne $retry.runtime -or
            (Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch) -cnotcontains '0 total.' -or
            (Kube get configmap voice-route-config -o 'jsonpath={.data.generation}')) {
            throw 'The exact guarded dark 06 Voice runtime is not prepared.'
        }
        $guardedSip = & (Join-Path $PSScriptRoot 'Read-InstalledCallbackStationProtectedSip.ps1') `
            -VoicePodUID $pod.metadata.uid -RolloutScope $noAnswerPrior.rollout -GuardedPredecessor -ReplacementScope $ReplacementScope | ConvertFrom-Json
        if ($guardedSip.voicePod -cne $pod.metadata.uid -or $guardedSip.core -cne $retry.preparedCore -or $guardedSip.kind -or
            ($successor -and $guardedSip.configUID -cne $noAnswerPrior.sipConfigUID) -or (!$successor -and $guardedSip.configUID -cne $noAnswerPrior.restoredSipUID)) { throw 'The restored guarded 05 SIP scope changed before 06 launcher commissioning.' }
    }
    if ($manualNext -and !$Readback -and $physicalPods[0].metadata.uid -cne $stationDiagnosticImages.manual333Retry.acceptanceVoicePod) {
        throw 'The exact recovered 3.33 Voice Pod changed before dormant launcher creation.'
    }
}
if ($voice.status.readyReplicas -ne 1 -or $voice.spec.template.spec.containers[0].image -cne $voicePin -or
    $service.metadata.labels.'projectpoutine.version' -cne 'v2' -or
    $service.spec.selector.'app.kubernetes.io/name' -cne 'platform-tenant' -or
    $service.spec.selector.'projectpoutine.version' -cne 'v2' -or
    @($service.spec.ports).Count -ne 1 -or $service.spec.ports[0].port -ne 9443) {
    throw 'Expected the protected Station image and private Platform ingress Service.'
}

function Assert-LauncherPod {
    $pod = Kube get pod $name -o json | ConvertFrom-Json
    $actor = @($pod.spec.containers | Where-Object name -CEQ 'station-enrollment')
    $publisher = @($pod.spec.containers | Where-Object name -CEQ 'station-plan-publisher')
    $actorStatus = @($pod.status.containerStatuses | Where-Object name -CEQ 'station-enrollment')
    $publisherStatus = @($pod.status.containerStatuses | Where-Object name -CEQ 'station-plan-publisher')
    $prepare = @($pod.spec.initContainers | Where-Object name -CEQ 'prepare')
    $prepareStatus = @($pod.status.initContainerStatuses | Where-Object name -CEQ 'prepare')
    $actorImages = if ($Readback) { @($actorImage,$image) } else { @($actorImage) }
    if ($ReplacementScope) {
        $source = @($pod.spec.volumes | Where-Object name -CEQ 'launcher-identity')
        if (($ExpectedLauncherUID -and $pod.metadata.uid -cne $ExpectedLauncherUID) -or
            $source.Count -ne 1 -or $source[0].secret.secretName -cne $name -or
            @($labels.Keys | Where-Object { $pod.metadata.labels.$_ -cne $labels[$_] }).Count) {
            throw 'The replacement launcher pod identity or immutable credential source changed.'
        }
    }
    if ($pod.metadata.labels.'projectpoutine.station-enrollment' -cne 'launcher' -or $pod.metadata.deletionTimestamp -or
        $pod.spec.automountServiceAccountToken -ne $false -or $pod.spec.hostNetwork -or $pod.spec.hostPID -or $pod.spec.hostIPC -or
        $pod.spec.nodeName -cne "$context-server-0" -or $actor.Count -ne 1 -or $publisher.Count -ne 1 -or
        @($pod.spec.containers).Count -ne 2 -or @($pod.spec.initContainers).Count -ne 1 -or
        $actorStatus.Count -ne 1 -or !$actorStatus[0].ready -or $actor[0].image -cnotin $actorImages -or
        $actorStatus[0].imageID -cne $actor[0].image -or $publisherStatus.Count -ne 1 -or !$publisherStatus[0].ready -or
        $publisher[0].image -cne $image -or $publisherStatus[0].imageID -cne $image -or $prepare.Count -ne 1 -or
        $prepareStatus.Count -ne 1 -or $prepare[0].image -cne $image -or $prepareStatus[0].imageID -cne $image -or
        $actor[0].securityContext.runAsUser -ne 65547 -or $publisher[0].securityContext.runAsUser -ne 65532 -or
        @($actor[0].volumeMounts).Count -ne 2 -or @($actor[0].volumeMounts | Where-Object { !$_.readOnly }).Count -or
        @($publisher[0].volumeMounts).Count -ne 1 -or $publisher[0].volumeMounts[0].name -cne 'plan' -or
        $publisher[0].volumeMounts[0].readOnly -or $actor[0].env -or $publisher[0].env) {
        throw 'The enrollment launcher escaped its protected workload contract.'
    }
    Invoke-LauncherShell 'station-enrollment' @'
set -eu
test "$(id -u):$(id -g)" = 65547:65532
test ! -e /voice-runtime && test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
for dir in /station-enrollment-plan /station-enrollment-tls; do
  test "$(stat -c '%u:%g:%a' "$dir")" = 65532:65532:2750
  awk -v p="$dir" '$5==p && $6~/^ro,/ {found=1} END{exit !found}' /proc/self/mountinfo
done
for leaf in ca.crt tls.crt tls.key; do
  p="/station-enrollment-tls/$leaf"
  test -f "$p" && test ! -L "$p"
  test "$(stat -c '%u:%g:%a:%h' "$p")" = 65532:65532:440:1
done
'@ | Out-Null
    Invoke-LauncherShell 'station-plan-publisher' `
        'test "$(id -u):$(id -g)" = 65532:65532 && test ! -e /station-enrollment-tls && test ! -e /voice-runtime' | Out-Null
    return $pod
}

function Read-ScopedLauncherTrust($Pod) {
    $pins = Kube get configmap $name -o json | ConvertFrom-Json
    $credential = (Kube get secret $name -o 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.callback-replacement}|{.metadata.labels.projectpoutine\.callback-tenant}|{.data.tls\.crt}') -split '\|',5
    if (!$pins.immutable -or $pins.metadata.uid -cnotmatch '^[a-f0-9-]{36}$' -or
        @($labels.Keys | Where-Object { $pins.metadata.labels.$_ -cne $labels[$_] }).Count -or
        $credential.Count -ne 5 -or $credential[0] -cnotmatch '^[a-f0-9-]{36}$' -or
        ($credential[1..3] -join '|') -cne "true|$ReplacementScope|$TenantId" -or
        $pins.data.'client-leaf.sha256' -cnotmatch '\A(?!0{64}\z)[a-f0-9]{64}\z' -or
        $pins.data.'server-leaf.sha256' -cnotmatch '\A(?!0{64}\z)[a-f0-9]{64}\z' -or
        $pins.data.'client-ca.crt' -cnotmatch '^-----BEGIN CERTIFICATE-----') {
        throw 'The replacement launcher trust resources are outside the immutable tenant scope.'
    }
    $publicPEM = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($credential[4]))
    $publicPattern = '\A-----BEGIN CERTIFICATE-----\s+([a-zA-Z0-9+/=\s]+?)\s+-----END CERTIFICATE-----\s*\z'
    $public = [regex]::Match($publicPEM,$publicPattern)
    $issuer = [regex]::Match($pins.data.'client-ca.crt',$publicPattern)
    $server = [regex]::Match([Text.Encoding]::ASCII.GetString([Convert]::FromBase64String(
        (Kube get secret voice-ingress-server -o 'jsonpath={.data.tls\.crt}'))),$publicPattern)
    if (!$public.Success -or !$issuer.Success -or !$server.Success) { throw 'Expected exact public client and server leaf and issuer certificates.' }
    $hash = [Security.Cryptography.SHA256]::Create()
    try {
        foreach ($leaf in @(@($public,'client-leaf.sha256'),@($server,'server-leaf.sha256'))) {
            $digest = ([BitConverter]::ToString($hash.ComputeHash([Convert]::FromBase64String($leaf[0].Groups[1].Value)))).Replace('-','').ToLowerInvariant()
            if ($digest -cne $pins.data.($leaf[1])) { throw 'The replacement launcher public leaf pin changed.' }
        }
    } finally { $hash.Dispose() }
    $leafCert = [Security.Cryptography.X509Certificates.X509Certificate2]::new([Convert]::FromBase64String($public.Groups[1].Value))
    $issuerCert = [Security.Cryptography.X509Certificates.X509Certificate2]::new([Convert]::FromBase64String($issuer.Groups[1].Value))
    $chain = [Security.Cryptography.X509Certificates.X509Chain]::new()
    try {
        [void]$chain.ChainPolicy.ExtraStore.Add($issuerCert)
        $chain.ChainPolicy.RevocationMode = 'NoCheck'
        $chain.ChainPolicy.VerificationFlags = 'AllowUnknownCertificateAuthority'
        $clientAuth = '1.3.6.1.5.5.7.3.2'
        [void]$chain.ChainPolicy.ApplicationPolicy.Add([Security.Cryptography.Oid]::new($clientAuth))
        $purpose = 'callback-station-enrollment.projectpoutine-v2.internal'
        $eku = $leafCert.Extensions['2.5.29.37']
        if ($leafCert.Subject -cne "CN=$purpose" -or $leafCert.GetNameInfo('DnsName',$false) -cne $purpose -or
            !$eku -or $eku.EnhancedKeyUsages.Count -ne 1 -or $eku.EnhancedKeyUsages[0].Value -cne $clientAuth -or
            !$chain.Build($leafCert) -or $chain.ChainElements.Count -ne 2 -or
            $chain.ChainElements[1].Certificate.Thumbprint -cne $issuerCert.Thumbprint -or
            $pins.data.'client-leaf.sha256' -ceq (Kube get configmap $originalName -o 'jsonpath={.data.client-leaf\.sha256}') -or
            ($manualRetry -and $pins.data.'client-leaf.sha256' -ceq
                (Kube get configmap "$originalName-333dec1601" -o 'jsonpath={.data.client-leaf\.sha256}')) -or
            (($manualNext -or $platformFault -or $noAnswer) -and $pins.data.'client-leaf.sha256' -ceq
                (Kube get configmap "$originalName-333dec1602" -o 'jsonpath={.data.client-leaf\.sha256}')) -or
            (($platformFault -or $noAnswer) -and $pins.data.'client-leaf.sha256' -ceq
                (Kube get configmap "$originalName-333dec1603" -o 'jsonpath={.data.client-leaf\.sha256}')) -or
            (($platformRetry -or $noAnswer) -and $pins.data.'client-leaf.sha256' -ceq
                (Kube get configmap "$originalName-333dec1604" -o 'jsonpath={.data.client-leaf\.sha256}')) -or
            ($eleventh -and $pins.data.'client-leaf.sha256' -ceq (Kube get configmap "$originalName-333dec1610" -o 'jsonpath={.data.client-leaf\.sha256}')) -or
            ($tenth -and $pins.data.'client-leaf.sha256' -ceq (Kube get configmap "$originalName-333dec1609" -o 'jsonpath={.data.client-leaf\.sha256}')) -or
            ($ninth -and $pins.data.'client-leaf.sha256' -ceq (Kube get configmap "$originalName-333dec1608" -o 'jsonpath={.data.client-leaf\.sha256}')) -or
            ($retry08 -and $pins.data.'client-leaf.sha256' -ceq (Kube get configmap "$originalName-333dec1607" -o 'jsonpath={.data.client-leaf\.sha256}')) -or
            ($successor -and $pins.data.'client-leaf.sha256' -ceq (Kube get configmap "$originalName-333dec1606" -o 'jsonpath={.data.client-leaf\.sha256}')) -or
            ($noAnswer -and $pins.data.'client-leaf.sha256' -ceq
                (Kube get configmap "$originalName-333dec1605" -o 'jsonpath={.data.client-leaf\.sha256}'))) {
            throw 'The replacement launcher leaf is not fresh, purpose-pinned, and issued by its exact new trust root.'
        }
    } finally {
        $chain.Dispose()
        $leafCert.Dispose()
        $issuerCert.Dispose()
    }
    [pscustomobject]@{name=$name;scope=$ReplacementScope;tenant=$TenantId;launcherUID=$Pod.metadata.uid;
        credentialSecretUID=$credential[0];trustConfigMapUID=$pins.metadata.uid;
        clientLeaf=$pins.data.'client-leaf.sha256';serverLeaf=$pins.data.'server-leaf.sha256'}
}

if ($Readback) {
    $pod = Assert-LauncherPod
    if ($ReplacementScope) { Read-ScopedLauncherTrust $pod; return }
    Write-Output "Station enrollment launcher Ready $($pod.metadata.uid)."
    return
}

$original = if ($ReplacementScope) { Read-OriginalLauncherIdentity }
$tenantState = if ($ReplacementScope) { Read-ReplacementTenantState }
foreach ($resource in @("pod/$name","secret/$name","configmap/$name","networkpolicy/$name","networkpolicy/$name-ingress")) {
    if (Kube get $resource --ignore-not-found -o name) { throw "Station launcher resource already exists: $resource. Use Readback." }
}
if ($Preview) {
    $originalLauncherUID = $null
    if ($original.Split('|')[0] -cne 'absent') { $originalLauncherUID = $original.Split('|')[0] }
    [pscustomobject]@{action='preview';name=$name;scope=$ReplacementScope;tenant=$TenantId;tenantState=$tenantState;
        originalLauncherUID=$originalLauncherUID;voiceImage=$voicePin}
    return
}
if ($ReplacementScope -and $tenantState -cne 'eligible') { throw 'Provision the exact replacement tenant before installing its launcher.' }
$publicBundle = @{
    ca=(Kube get secret voice-ingress-server -o 'jsonpath={.data.ca\.crt}')
    leaf=(Kube get secret voice-ingress-server -o 'jsonpath={.data.tls\.crt}')
}
Push-Location -LiteralPath $root
try {
    $generated = $publicBundle | ConvertTo-Json -Compress | & go.exe run ./cmd/callbackstationpki
    if ($LASTEXITCODE -ne 0) { throw 'Purpose-specific Station enrollment credentials could not be generated.' }
    $identity = $generated | ConvertFrom-Json
    $generated = $null
} finally { Pop-Location }

try {
    New-LauncherObject 'Secret' $name @{immutable=$true;type='Opaque';data=$identity.tls}
    New-LauncherObject 'ConfigMap' $name @{immutable=$true;data=@{
        'client-ca.crt'=$identity.issuer; 'client-leaf.sha256'=$identity.clientSha256; 'server-leaf.sha256'=$identity.serverSha256
    }}
    $port = @{protocol='TCP';port=9443}
    New-LauncherObject 'NetworkPolicy' $name @{spec=@{
        podSelector=@{matchLabels=$labels};policyTypes=@('Ingress','Egress');ingress=@();
        egress=@(@{to=@(@{podSelector=@{matchLabels=$platform}});ports=@($port)})
    }}
    New-LauncherObject 'NetworkPolicy' "$name-ingress" @{spec=@{
        podSelector=@{matchLabels=$platform};policyTypes=@('Ingress');
        ingress=@(@{from=@(@{podSelector=@{matchLabels=$labels}});ports=@($port)})
    }}
    $prepare = @'
set -eu
umask 027
mkdir -m 2750 /plan/input /tls/input
for leaf in ca.crt tls.crt tls.key; do
  cat "/input/$leaf" >"/tls/input/$leaf"
  chmod 0440 "/tls/input/$leaf"
done
'@
    $resources = @{requests=@{cpu='10m';memory='8Mi'};limits=@{cpu='200m';memory='64Mi'}}
    New-LauncherObject 'Pod' $name @{spec=@{
        nodeName="$context-server-0"; restartPolicy='Never'; automountServiceAccountToken=$false; enableServiceLinks=$false;
        terminationGracePeriodSeconds=5;
        securityContext=@{fsGroup=65532;seccompProfile=@{type='RuntimeDefault'}};
        initContainers=@(@{name='prepare';image=$image;imagePullPolicy='Never';securityContext=(Get-ActorSecurity 65532);
            command=@('/bin/sh','-ec',$prepare.Replace("`r`n","`n"));resources=$resources;volumeMounts=@(
                @{name='launcher-identity';mountPath='/input';readOnly=$true},@{name='plan';mountPath='/plan'},@{name='tls';mountPath='/tls'})});
        containers=@(@{name='station-enrollment';image=$actorImage;imagePullPolicy='Never';securityContext=(Get-ActorSecurity 65547);
            command=@('/bin/sleep','infinity');resources=$resources;volumeMounts=@(
                @{name='plan';subPath='input';mountPath='/station-enrollment-plan';readOnly=$true},
                @{name='tls';subPath='input';mountPath='/station-enrollment-tls';readOnly=$true})},
            @{name='station-plan-publisher';image=$image;imagePullPolicy='Never';securityContext=(Get-ActorSecurity 65532);
                command=@('/bin/sleep','infinity');resources=$resources;volumeMounts=@(@{name='plan';subPath='input';mountPath='/station-enrollment-plan'})});
        volumes=@(@{name='plan';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},@{name='tls';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
            @{name='launcher-identity';secret=@{secretName=$name;defaultMode=288}})
    }}
    Kube wait --for=condition=Ready "pod/$name" --timeout=20s | Out-Null
    $pod = Assert-LauncherPod
    if ($pod.metadata.uid -cne $objects[$objects.Count-1].uid -or
        (Kube get deployment voice-switch -o 'jsonpath={.metadata.resourceVersion}') -cne $voice.metadata.resourceVersion) {
        throw 'Installed voice or launcher lineage changed during provisioning.'
    }
    Invoke-LauncherShell 'station-enrollment' 'test ! -e /station-enrollment-plan/plan.json' | Out-Null
    $endpoint = $service.spec.clusterIP
    $ip = $null
    if (![Net.IPAddress]::TryParse($endpoint,[ref]$ip) -or $ip.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork) {
        throw 'Expected the exact numeric Platform ingress Service IP.'
    }
    $connect = @'
set -eu
test ! -e /station-enrollment-plan/plan.json
timeout 3 /bin/bash -c 'exec 3<>/dev/tcp/$1/9443' sh "$1"
if V2_CALLBACK_ENROLLMENT_OPERATOR_PLAN_SHA256=$(printf '%064d' 1) \
    /opt/freeswitch/bin/voicewatch station-enroll-callback-pinned 2>/dev/null; then exit 1; fi
'@
    Invoke-LauncherShell 'station-enrollment' $connect $endpoint | Out-Null
    if ($Qualification) {
        $plan = [ordered]@{}
        foreach ($field in @('tenant','binding','queue','observation','generation','voicePod','switchCore','adapterBoot',
            'launcherLeaf','adapterLeaf','claimLeaf','witnessLeaf','interaction','agent','sessionFingerprint','reserveRequest',
            'prepareRequest','runtime','nativeRequest','adapterGrant','tokenDigest','offerRevision')) {
            $plan[$field] = switch -CaseSensitive ($field) {
                'launcherLeaf' { $identity.clientSha256; break }
                'offerRevision' { 1; break }
                { $_ -cmatch 'Leaf$|Fingerprint$|Digest$' } { [Guid]::NewGuid().ToString('N') + [Guid]::NewGuid().ToString('N') }
                default { [Guid]::NewGuid().ToString() }
            }
        }
        $planText = $plan | ConvertTo-Json -Compress
        $planBytes = [Text.Encoding]::UTF8.GetBytes($planText)
        $hash = [Security.Cryptography.SHA256]::Create()
        try { $planPin = ([BitConverter]::ToString($hash.ComputeHash($planBytes))).Replace('-','').ToLowerInvariant() }
        finally { $hash.Dispose() }
        $sign = 'tr -d ''\015'' | base64 -d | /opt/freeswitch/bin/voicewatch station-sign-operator-plan'
        $reply = [Convert]::ToBase64String($planBytes) | & $kubectl @scope exec -i $name -c station-enrollment '--' `
            /usr/bin/env "V2_CALLBACK_STATION_UNSIGNED_PLAN_SHA256=$planPin" /bin/sh -ec $sign
        if ($LASTEXITCODE -ne 0) { throw 'The isolated signing actor did not sign its exact pinned bytes.' }
        $signed = $reply | ConvertFrom-Json
        $publicDER = [Convert]::FromBase64String($signed.certificate)
        $cert = [Security.Cryptography.X509Certificates.X509Certificate2]::new($publicDER)
        $key = [Security.Cryptography.X509Certificates.RSACertificateExtensions]::GetRSAPublicKey($cert)
        try {
            $expectedPem = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($identity.tls.'tls.crt'))
            $expectedDER = ($expectedPem -replace '-----BEGIN CERTIFICATE-----|-----END CERTIFICATE-----|\s','')
            if (($signed.PSObject.Properties.Name -join '|') -cne 'certificate|signature' -or $signed.certificate -cne $expectedDER -or
                !$key.VerifyData([Text.Encoding]::UTF8.GetBytes("callback-station-operator-plan-v1`n$planText"),
                    [Convert]::FromBase64String($signed.signature),[Security.Cryptography.HashAlgorithmName]::SHA256,
                    [Security.Cryptography.RSASignaturePadding]::Pkcs1)) {
                throw 'The isolated signing actor did not return the expected public certificate and exact signature.'
            }
        } finally {
            if ($key) { $key.Dispose() }
            $cert.Dispose()
        }
        $previousPreference = $ErrorActionPreference
        try {
            $ErrorActionPreference = 'Continue'
            $rejected = @([Convert]::ToBase64String($planBytes) | & $kubectl @scope exec -i $name -c station-enrollment '--' `
                /usr/bin/env "V2_CALLBACK_STATION_UNSIGNED_PLAN_SHA256=$('f' * 64)" /bin/sh -ec $sign 2>$null)
            if ($LASTEXITCODE -eq 0 -or $rejected.Count) { throw 'The isolated signing actor accepted a mismatched plan pin.' }
        } finally { $ErrorActionPreference = $previousPreference }
        Write-Output 'The isolated signing actor verified exact-byte signing and rejected a mismatched plan pin.'
        $publication = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'callback-station-plan-publish.sh') -Raw
        $scriptBytes = [Text.Encoding]::UTF8.GetBytes($publication.Replace("`r",''))
        $encoding = [Convert]::ToBase64String($scriptBytes)
        $entry = "source <(printf %s $encoding | base64 -d)"
        $body = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes('{"test":"inert"}'))
        for ($pass=0; $pass -lt 2; $pass++) {
            $body | & $kubectl @scope exec -i $name -c station-plan-publisher '--' /bin/bash -ec $entry
            if ($LASTEXITCODE -ne 0) { throw 'Exact publication or its byte-identical replay failed.' }
        }
        $previousPreference = $ErrorActionPreference
        try {
            $ErrorActionPreference = 'Continue'
            [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes('{"test":"changed"}')) |
                & $kubectl @scope exec -i $name -c station-plan-publisher '--' /bin/bash -ec $entry 2>$null
            if ($LASTEXITCODE -eq 0) { throw 'The publisher overwrote the original plan.' }
        } finally { $ErrorActionPreference = $previousPreference }
        Write-Output 'The protected publisher retained the original file on exact replay and refused changed bytes.'
    }
    if ($ReplacementScope) {
        if ((Read-OriginalLauncherIdentity) -cne $original -or (Read-ReplacementTenantState) -cne 'eligible') {
            throw 'The original launcher or replacement tenant changed during scoped provisioning.'
        }
        $trust = Read-ScopedLauncherTrust $pod
        if ($trust.credentialSecretUID -cne $objects[0].uid -or $trust.trustConfigMapUID -cne $objects[1].uid) {
            throw 'A replacement launcher trust object changed after creation.'
        }
        $trust
    } else {
        Write-Output "Station enrollment launcher Ready $($pod.metadata.uid)."
        Write-Output "Station enrollment client leaf $($identity.clientSha256)."
    }
} catch {
    $failure = $_
    Remove-CreatedLauncherObjects
    throw $failure
}
if ($Qualification) {
    Remove-CreatedLauncherObjects
    Kube wait --for=delete "pod/$name" --timeout=40s | Out-Null
    Write-Output 'Isolated launcher qualification passed and its exact resources were removed.'
}
