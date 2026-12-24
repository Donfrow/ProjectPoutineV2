[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $ReplacementScope,
    [switch] $Run
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
. (Join-Path $root 'deploy/local/CallbackStationLiveVoicePin.ps1')
. (Join-Path $root 'deploy/local/CallbackStationReplacementTransition.ps1')
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$config = Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$flags = @('--kubeconfig',$config,'--context',$context,'-n',$namespace,'--request-timeout=8s')
$uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
$voiceUID = '4a0a8333-d8c8-4ca5-8475-36fb6679e559'
$platformUID = '53183434-8527-418d-b7d5-0410d96e5c8b'
$postgresUID = 'e2a52b82-dee8-4499-8cd1-2c998b459b7d'
$replacementAnnotation = 'projectpoutine.station-replacement'
$rolloutAnnotation = 'projectpoutine.station-physical-rollout'
$manualNext = $ReplacementScope -ceq '333dec1603'
$platformRetry = $ReplacementScope -ceq '333dec1605'
$platformFault = $platformRetry -or $ReplacementScope -ceq '333dec1604'
$manualRetry = $platformFault -or $manualNext -or $ReplacementScope -ceq '333dec1602'
$manual333 = $manualRetry -or $ReplacementScope -ceq '333dec1601'
$successor = $ReplacementScope -ceq '333dec1611'
$trialNumber = if ($successor) { '11' } else { '06' }
$noAnswer = $successor -or $ReplacementScope -ceq '333dec1606'
$noAnswerProfile = if ($successor) { Get-Callback333EleventhIdentity } elseif ($noAnswer) { Get-Callback333NoAnswerIdentity }
$manualProfile = if ($platformRetry) { $stationDiagnosticImages.platformPreflight333Retry }
    elseif ($platformFault) { $stationDiagnosticImages.platformPreflight333 }
    elseif ($manualNext) { $stationDiagnosticImages.manual333Next }
    elseif ($manualRetry) { $stationDiagnosticImages.manual333Retry } else { $stationDiagnosticImages.manual333 }
$workflowFence = ''
$noAnswerFence = ''
if ($noAnswer) {
    $hash = '\A(?!0{64}\z)[a-f0-9]{64}\z'
    if ($noAnswerProfile.candidateScope -cne $ReplacementScope -or
        @($noAnswerProfile.podUID,$noAnswerProfile.replicaSetUID,$noAnswerProfile.acceptanceVoiceCore,$noAnswerProfile.acceptancePlatformPod,
          $noAnswerProfile.nativeSecretUID,$noAnswerProfile.sipConfigUID | Where-Object { $_ -cnotmatch $uuid }).Count -or
        @($noAnswerProfile.browserSHA256,$noAnswerProfile.voicewatchSHA256,$noAnswerProfile.stationLeaf,$noAnswerProfile.recipientLeaf,$noAnswerProfile.applyLeaf |
            Where-Object { $_ -cnotmatch $hash }).Count -or
        @($noAnswerProfile.stationLeaf,$noAnswerProfile.recipientLeaf,$noAnswerProfile.applyLeaf | Sort-Object -Unique).Count -ne 3 -or
        $noAnswerProfile.rollout -cnotmatch '\A[a-f0-9]{10}\z' -or $noAnswerProfile.nativeSecret -cne ('callback-station-native-' + $noAnswerProfile.runtime.Replace('-','').Substring(0,12)) -or
        $noAnswerProfile.voice -cnotmatch '\Adocker\.io/projectpoutine-v2/voice@sha256:[a-f0-9]{64}\z') {
        throw 'The exact no-answer intake identities are not commissioned.'
    }
    $postgresUID = $noAnswerProfile.postgresPod
    $workflowFence = "AND w.workflow_id='$($noAnswerProfile.workflow)'"
    $noAnswerFence = @"
  AND EXISTS (SELECT FROM v2_workflow.publications w_pub JOIN v2_workflow.revisions w_rev
      ON (w_pub.tenant_id,w_pub.workflow_id,w_pub.number)=(w_rev.tenant_id,w_rev.workflow_id,w_rev.number)
      WHERE (w_rev.tenant_id,w_rev.workflow_id,w_rev.number,w_rev.digest)=
        (b.tenant_id,'$($noAnswerProfile.workflow)',1,'$($noAnswerProfile.workflowDigest)'))
  AND EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy p WHERE (p.tenant_id,p.queue_id,p.binding)=(b.tenant_id,b.queue_id,b.generation)
      AND (p.customer_minutes,p.max_customer_attempts,p.platform_minutes,p.max_platform_faults)=(1,3,5,3))
  AND EXISTS (SELECT FROM v2_voice.callback_333_${trialNumber}_live_commission z
      WHERE (z.scope,z.tenant_id,z.queue_id,z.binding,z.runtime_id,z.generation,z.voice_pod,z.platform_pod,z.core,z.leaves)=
        ('$ReplacementScope',b.tenant_id,b.queue_id,b.generation,'$($noAnswerProfile.runtime)','$($noAnswerProfile.generation)',
         '$($noAnswerProfile.podUID)','$($noAnswerProfile.acceptancePlatformPod)','$($noAnswerProfile.acceptanceVoiceCore)',
         ARRAY[decode('$($noAnswerProfile.stationLeaf)','hex'),decode('$($noAnswerProfile.recipientLeaf)','hex'),decode('$($noAnswerProfile.applyLeaf)','hex')])
      AND z.not_before<=clock_timestamp() AND clock_timestamp()<z.not_after)
  AND (SELECT count(*) FROM pg_authid r WHERE r.rolname IN ('v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report',
      'v2_callback_no_answer_apply') AND NOT r.rolcanlogin AND r.rolpassword IS NULL AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE usesysid=r.oid))=3
  AND NOT EXISTS (SELECT FROM v2_voice.callback_333_${trialNumber}_live_intake)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry WHERE enabled OR tenant_id=b.tenant_id)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry WHERE enabled OR tenant_id=b.tenant_id)
"@
}
if ($manual333) {
    if ($manualProfile.scope -cne $ReplacementScope -or $manualProfile.tenant -cnotmatch $uuid -or
        $manualProfile.queue -cnotmatch $uuid -or $manualProfile.binding -cnotmatch $uuid -or
        $manualProfile.rollout -cnotmatch '\A[a-f0-9]{10}\z' -or
        $manualProfile.voice -cnotmatch '\Adocker\.io/projectpoutine-v2/voice@sha256:[a-f0-9]{64}\z' -or
        $manualProfile.platform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z' -or
        $manualProfile.voicewatchSHA256 -cnotmatch '\A[a-f0-9]{64}\z' -or
        $manualProfile.browserSHA256 -cnotmatch '\A[a-f0-9]{64}\z') {
        throw 'The commissioned 3.33 installed intake profile is absent or invalid.'
    }
    $postgresUID = '36740ce8-b923-4849-82e0-903180fd8c94'
}
if ($manualRetry) {
    $approvedTenant,$approvedQueue,$approvedWorkflow = if ($platformRetry) {
        @('d1baf3e5-28e1-483f-ada1-68b50cfd7841','50b173f6-d4bd-4e1a-939a-851cf59bfe37','4213c03d-29c2-4f17-b7fa-8afe4ac7f3ff')
    } elseif ($platformFault) {
        @('ca715421-25df-4076-9a3e-359b29984e04','21a34ac9-6c4a-42a7-aa71-b940e20beb0c','f0868ca0-7668-49ec-bf67-ef22b907b121')
    } elseif ($manualNext) {
        @('3a02c610-cf7d-4d2e-b376-aef696e5f9fd','1a4d1b34-a65d-46dd-a297-8ec7ba6c9ea4','2f74d157-61fb-4e3b-84ce-fb7ff334cb76')
    } else {
        @('1248ef6c-2b59-4a36-b496-772549d4ac45','2657b2fa-2ca7-47d3-89a5-8284f88a9b9b','01c5a95a-493f-45a2-b782-a1dd70183273')
    }
    $approvedRuntime,$approvedSecret = if ($platformRetry) {
        @('d098987d-b373-4aa1-8b76-2b97ea475c1b','638be336-40a8-414d-85b8-f58b3d297315')
    } elseif ($platformFault) { @('cbce5d8c-2868-4133-bab5-4b6bf56abe39','a21ef97d-d352-412c-b39e-bdd5f9014710') }
    if ($manualProfile.tenant -cne $approvedTenant -or $manualProfile.queue -cne $approvedQueue -or $manualProfile.runtime -cnotmatch $uuid -or
        (!$platformFault -and $manualProfile.platformPod -cnotmatch $uuid) -or
        $manualProfile.postgresPod -cnotmatch $uuid -or $manualProfile.loginSecretUID -cnotmatch $uuid -or
        ($manualNext -and ($manualProfile.runtime -cne '7950b76b-aef8-4841-a6e6-42348c914d6c' -or
            $manualProfile.loginSecretUID -cne 'af11c1b4-d977-452b-8fef-f4ed184c444a')) -or
        $manualProfile.workflow -cne $approvedWorkflow -or $manualProfile.workflowRevision -ne 1 -or
        ($platformFault -and ($manualProfile.runtime -cne $approvedRuntime -or
            $manualProfile.loginSecretUID -cne $approvedSecret -or
            $manualProfile.voice -cne 'docker.io/projectpoutine-v2/voice@sha256:542cb0c2a2a00d2f1ed0f410b82c8e3f40b78287b7afaa7f52ec77bf3da5f811' -or
            $manualProfile.voicewatchSHA256 -cne 'e7fc53a937a57b689c7bfacf5ce3f0b759035fdd841d08f3185a67cf4bfd3f67')) -or
        (!$platformFault -and ($manualProfile.voice -cne $stationDiagnosticImages.manual333.voice -or
            $manualProfile.voicewatchSHA256 -cne $stationDiagnosticImages.manual333.voicewatchSHA256)) -or
        $manualProfile.browserSHA256 -cne $stationDiagnosticImages.manual333.browserSHA256) {
        throw 'The commissioned 3.33 retry intake profile is outside the exact synthetic workflow.'
    }
    $postgresUID = $manualProfile.postgresPod
    $workflowFence = "AND w.workflow_id='$($manualProfile.workflow)'"
}

function Kube {
    & $kubectl @flags @args
    if ($LASTEXITCODE -ne 0) { throw "Exact V2 intake Kubernetes command failed ($($args[0]))." }
}
function Read-SQL([string] $Query) {
    if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUID) { throw 'The installed V2 PostgreSQL pod changed.' }
    Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c "BEGIN READ ONLY;$Query ROLLBACK;"
}
function Read-Literal($Container,[string] $Name) {
    $setting = @($Container.env | Where-Object name -CEQ $Name)
    if ($setting.Count -ne 1 -or $setting[0].valueFrom -or !$setting[0].value) { throw "Missing exact installed setting $Name." }
    $setting[0].value
}
function Read-OwnedPod($Deployment,[string] $App,[string] $ExpectedUID) {
    $pods = @((Kube get pod -l "app.kubernetes.io/name=$App" -o json | ConvertFrom-Json).items)
    if ($Deployment.metadata.uid -cne $ExpectedUID -or $Deployment.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $Deployment.status.readyReplicas -ne 1 -or $Deployment.status.observedGeneration -ne $Deployment.metadata.generation -or
        $pods.Count -ne 1 -or $pods[0].metadata.uid -cnotmatch $uuid -or $pods[0].metadata.deletionTimestamp -or
        $pods[0].spec.nodeName -cne "$context-server-0" -or $pods[0].metadata.labels.'projectpoutine.version' -cne 'v2') {
        throw "The exact $App workload is not Ready."
    }
    $pod = $pods[0]
    $owners = @($pod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    if ($owners.Count -ne 1) { throw "The exact $App pod lost its controller." }
    $rs = Kube get rs $owners[0].name -o json | ConvertFrom-Json
    if ($rs.metadata.uid -cne $owners[0].uid -or
        @($rs.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $ExpectedUID }).Count -ne 1) {
        throw "The $App pod is outside the pinned Deployment lineage."
    }
    $pod
}
function Read-IntakeTarget {
    $deployment = Kube get deployment voice-switch -o json | ConvertFrom-Json
    $pod = Read-OwnedPod $deployment 'voice-switch' $voiceUID
    $rollout = $pod.metadata.annotations.$rolloutAnnotation
    $nineteenthScope = $ReplacementScope -ceq $stationDiagnosticImages.nineteenthReplacement
    $eighteenthScope = $ReplacementScope -ceq $stationDiagnosticImages.eighteenthReplacement
    $seventeenthScope = $ReplacementScope -ceq $stationDiagnosticImages.seventeenthReplacement
    $sixteenthScope = $ReplacementScope -ceq $stationDiagnosticImages.sixteenthReplacement
    $fifteenthScope = $ReplacementScope -ceq $stationDiagnosticImages.fifteenthReplacement
    $fourteenthScope = $ReplacementScope -ceq $stationDiagnosticImages.fourteenthReplacement
    $thirteenthScope = $ReplacementScope -ceq $stationDiagnosticImages.thirteenthReplacement
    $twelfthScope = $ReplacementScope -ceq $stationDiagnosticImages.twelfthReplacement
    $eleventhScope = $ReplacementScope -ceq $stationDiagnosticImages.eleventhReplacement
    $tenthScope = $ReplacementScope -ceq $stationDiagnosticImages.tenthReplacement
    $preparedScope = $ReplacementScope -ceq $stationDiagnosticImages.preparedReplacement
    $protectedScope = $noAnswer -or $manual333 -or $nineteenthScope -or $eighteenthScope -or $seventeenthScope -or $sixteenthScope -or $fifteenthScope -or $fourteenthScope -or $thirteenthScope -or $twelfthScope -or $eleventhScope -or $tenthScope -or $preparedScope -or $ReplacementScope -ceq $stationDiagnosticImages.protectedReplacement
    $diagnostic = $protectedScope -or $ReplacementScope -cin @($stationDiagnosticImages.replacement,$stationDiagnosticImages.subsequentReplacement)
    $diagnosticTenant = if ($noAnswer) { $noAnswerProfile.tenant } elseif ($manual333) {
        $manualProfile.tenant
    } elseif ($nineteenthScope) {
        $stationDiagnosticImages.nineteenthTenant
    } elseif ($eighteenthScope) {
        $stationDiagnosticImages.eighteenthTenant
    } elseif ($seventeenthScope) {
        $stationDiagnosticImages.seventeenthTenant
    } elseif ($sixteenthScope) {
        $stationDiagnosticImages.sixteenthTenant
    } elseif ($fifteenthScope) {
        $stationDiagnosticImages.fifteenthTenant
    } elseif ($fourteenthScope) {
        $stationDiagnosticImages.fourteenthTenant
    } elseif ($thirteenthScope) {
        $stationDiagnosticImages.thirteenthTenant
    } elseif ($twelfthScope) {
        $stationDiagnosticImages.twelfthTenant
    } elseif ($eleventhScope) {
        $stationDiagnosticImages.eleventhTenant
    } elseif ($tenthScope) {
        $stationDiagnosticImages.tenthTenant
    } elseif ($preparedScope) {
        $stationDiagnosticImages.preparedTenant
    } elseif ($protectedScope) {
        $stationDiagnosticImages.protectedTenant
    } elseif ($ReplacementScope -ceq $stationDiagnosticImages.subsequentReplacement) {
        $stationDiagnosticImages.subsequentTenant
    } else { '0d1b4ed6-a2dc-4cdc-9adb-a37a79dde4fd' }
    $diagnosticQueue = if ($noAnswer) { $noAnswerProfile.queue } elseif ($manual333) {
        $manualProfile.queue
    } elseif ($nineteenthScope) {
        $stationDiagnosticImages.nineteenthQueue
    } elseif ($eighteenthScope) {
        $stationDiagnosticImages.eighteenthQueue
    } elseif ($seventeenthScope) {
        $stationDiagnosticImages.seventeenthQueue
    } elseif ($sixteenthScope) {
        $stationDiagnosticImages.sixteenthQueue
    } elseif ($fifteenthScope) {
        $stationDiagnosticImages.fifteenthQueue
    } elseif ($fourteenthScope) {
        $stationDiagnosticImages.fourteenthQueue
    } elseif ($thirteenthScope) {
        $stationDiagnosticImages.thirteenthQueue
    } elseif ($twelfthScope) {
        $stationDiagnosticImages.twelfthQueue
    } elseif ($eleventhScope) {
        $stationDiagnosticImages.eleventhQueue
    } elseif ($tenthScope) {
        $stationDiagnosticImages.tenthQueue
    } elseif ($preparedScope) {
        $stationDiagnosticImages.preparedQueue
    } elseif ($protectedScope) {
        $stationDiagnosticImages.protectedQueue
    } elseif ($ReplacementScope -ceq $stationDiagnosticImages.subsequentReplacement) {
        $stationDiagnosticImages.subsequentQueue
    } else { '8622d1a1-97f7-417a-b832-cafcebae5176' }
    $physicalImage = if ($noAnswer) { $noAnswerProfile.voice } elseif ($manual333) {
        $manualProfile.voice
    } elseif ($diagnostic) {
        $stationDiagnosticImages.voice
    } else { $stationPhysicalVoiceImage }
    if ((Get-CallbackStationLiveVoicePin $pod) -cne $physicalImage -or
        $rollout -cnotmatch '\A[a-f0-9]{10}\z' -or $rollout -cin @('db7cb79948',$ReplacementScope) -or
        ($manual333 -and $rollout -cne $manualProfile.rollout) -or
        ($noAnswer -and ($rollout -cne $noAnswerProfile.rollout -or $pod.metadata.uid -cne $noAnswerProfile.podUID -or
            ($pod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' }).uid -cne $noAnswerProfile.replicaSetUID -or
            $pod.metadata.annotations.'projectpoutine.station-no-answer-candidate' -cne $ReplacementScope -or
            $deployment.spec.template.metadata.annotations.'projectpoutine.station-no-answer-candidate' -cne $ReplacementScope)) -or
        $deployment.spec.template.metadata.annotations.$rolloutAnnotation -cne $rollout -or
        $deployment.spec.template.spec.containers[0].image -cne $physicalImage -or
        $pod.spec.hostNetwork -or $pod.spec.hostPID -or $pod.spec.hostIPC -or $pod.spec.shareProcessNamespace -or
        $pod.spec.automountServiceAccountToken -ne $false) { throw 'Expected the exact independently scoped 24-worker Voice candidate.' }
    $switch = $pod.spec.containers[0]
    $native = @($pod.spec.volumes | Where-Object name -CEQ 'callback-station-native')
    $nativeMount = @($switch.volumeMounts | Where-Object name -CEQ 'callback-station-native')
    $runtimeMount = @($switch.volumeMounts | Where-Object mountPath -CEQ '/voice-runtime')
    if ($native.Count -ne 1 -or $native[0].secret.secretName -cnotmatch '\Acallback-station-native-[a-f0-9]{12}\z' -or
        $native[0].secret.optional -or $nativeMount.Count -ne 1 -or $nativeMount[0].mountPath -cne '/callback-station-native' -or
        !$nativeMount[0].readOnly -or $nativeMount[0].subPath -or $nativeMount[0].subPathExpr -or
        $runtimeMount.Count -ne 1 -or $runtimeMount[0].readOnly -or $runtimeMount[0].subPath -or $runtimeMount[0].subPathExpr -or
        @($pod.spec.volumes | Where-Object { $_.name -ceq $runtimeMount[0].name -and $_.emptyDir }).Count -ne 1 -or
        (Kube get secret $native[0].secret.secretName -o 'jsonpath={.immutable}|{.metadata.labels.projectpoutine\.version}|{.type}') -cne 'true|v2|Opaque') {
        throw 'The native credential mount or disposable Voice runtime scope changed.'
    }
    $platform = Kube get deployment platform-tenant -o json | ConvertFrom-Json
    $live = Read-OwnedPod $platform 'platform-tenant' $platformUID
    $platformImage = 'docker.io/projectpoutine-v2/platform@sha256:4ef6343beb6e2d59b2370c6da97c425a8dc956f3b89388b22ea275a8dde7778c'
    if ($noAnswer) { $platformImage = $noAnswerProfile.acceptancePlatformImage }
    elseif ($manual333) {
        $platformImage = $manualProfile.platform
    } elseif ($twelfthScope -or $thirteenthScope -or $fourteenthScope -or $fifteenthScope -or $sixteenthScope -or $seventeenthScope -or $eighteenthScope -or $nineteenthScope) {
        $platformImage = if ($sixteenthScope -or $seventeenthScope -or $eighteenthScope -or $nineteenthScope) { Get-CallbackStationDiagnosticPlatformImage $ReplacementScope } elseif ($fourteenthScope -or $fifteenthScope) { $stationDiagnosticImages.fourteenthPlatform } else { $stationDiagnosticImages.twelfthPlatform }
        if ($platformImage -ceq $stationDiagnosticImages.platform -or
            $platformImage -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z') {
            throw 'The Browser answer Platform image is not commissioned.'
        }
    } elseif ($diagnostic) {
        $platformImage = $stationDiagnosticImages.platform
    }
    if ($platform.spec.template.metadata.annotations.$replacementAnnotation -cne $ReplacementScope -or
        $live.metadata.annotations.$replacementAnnotation -cne $ReplacementScope -or
        ($platform.spec.template.spec.containers.name -join '|') -cne 'platform' -or
        ($live.spec.containers.name -join '|') -cne 'platform' -or $live.spec.containers[0].envFrom -or
        $platform.spec.template.spec.containers[0].image -cne $platformImage -or
        $live.status.containerStatuses.Count -ne 1 -or !$live.status.containerStatuses[0].ready -or
        $live.status.containerStatuses[0].imageID -cne $platformImage) { throw 'Expected the pinned replacement Tenant Platform profile.' }
    if ($noAnswer) {
        if ($live.metadata.uid -cne $noAnswerProfile.acceptancePlatformPod -or $native[0].secret.secretName -cne $noAnswerProfile.nativeSecret -or
            (Kube get secret $noAnswerProfile.nativeSecret -o 'jsonpath={.metadata.uid}|{.metadata.deletionTimestamp}') -cne "$($noAnswerProfile.nativeSecretUID)|" -or
            (Kube exec $pod.metadata.name -c voice-switch '--' cat /voice-runtime/station-qa-runtime) -cne $noAnswerProfile.runtime) {
            throw 'The exact intake Pod or mounted native runtime changed.'
        }
        foreach ($actor in @($platform.spec.template.spec.containers[0],$live.spec.containers[0])) {
            if ((Read-Literal $actor 'V2_CALLBACK_NO_ANSWER_RECEIPT_PROFILE') -cne 'installed-local' -or
                (Read-Literal $actor 'V2_CALLBACK_NO_ANSWER_APPLY_ENABLED') -cne 'true' -or
                (Read-Literal $actor 'V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME') -cne $noAnswerProfile.runtime -or
                @($actor.env | Where-Object name -CMatch '^V2_CALLBACK_(PLATFORM_PREFLIGHT|CALL_LATER)').Count) {
                throw 'The exact no-answer-only Platform intake profile changed.'
            }
            foreach ($lane in @('station','recipient','apply')) {
                if ((Read-Literal $actor "V2_CALLBACK_NO_ANSWER_RECEIPT_$($lane.ToUpperInvariant())_LEAF_SHA256") -cne $noAnswerProfile."${lane}Leaf") {
                    throw 'The exact receiver lane identity changed.'
                }
            }
        }
    }
    if ($manualRetry) {
        $flag = if ($platformFault) { 'V2_CALLBACK_PLATFORM_PREFLIGHT_ENABLED' } else { 'V2_CALLBACK_CALL_LATER_ENABLED' }
        $deploymentFlag = @($platform.spec.template.spec.containers[0].env | Where-Object name -CEQ $flag)
        $liveFlag = @($live.spec.containers[0].env | Where-Object name -CEQ $flag)
        if ($deploymentFlag.Count -gt 1 -or $deploymentFlag.Count -ne $liveFlag.Count -or ($platformFault -and $deploymentFlag.Count -ne 1) -or
            ($deploymentFlag.Count -eq 1 -and ($deploymentFlag[0].valueFrom -or $liveFlag[0].valueFrom -or
                $deploymentFlag[0].value -cne 'true' -or $liveFlag[0].value -cne 'true'))) {
            throw 'The commissioned retry flag differs between Platform and its running Pod.'
        }
        $expectedPlatformPod = if ($deploymentFlag.Count) { $manualProfile.acceptancePlatformPod } else { $manualProfile.platformPod }
        if ($expectedPlatformPod -cnotmatch $uuid -or $live.metadata.uid -cne $expectedPlatformPod -or
            (Read-Literal $live.spec.containers[0] 'V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME') -cne $manualProfile.runtime -or
            (Read-Literal $platform.spec.template.spec.containers[0] 'V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME') -cne $manualProfile.runtime) {
            throw 'The retry Platform runtime or Pod differs from the commissioned synthetic target.'
        }
        if ($manualNext -or $platformFault) {
            $expectedVoicePod = $manualProfile.acceptanceVoicePod
            if ($expectedVoicePod -cnotmatch $uuid -or $pod.metadata.uid -cne $expectedVoicePod -or
                $native[0].secret.secretName -cne $manualProfile.nativeSecret -or $manualProfile.nativeSecretUID -cnotmatch $uuid -or
                (Kube get secret $manualProfile.nativeSecret -o 'jsonpath={.metadata.uid}') -cne $manualProfile.nativeSecretUID -or
                (Kube exec $pod.metadata.name -c voice-switch '--' cat /voice-runtime/station-qa-runtime) -cne $manualProfile.runtime) {
                throw 'The intake Voice Pod or immutable native runtime differs from its exact commissioned stage.'
            }
        }
    }
    $tenant = Read-Literal $platform.spec.template.spec.containers[0] 'V2_CALLBACK_ENROLLMENT_TENANT'
    if ($tenant -cnotmatch $uuid -or $tenant -ceq 'f5bbc6f9-e004-477e-8953-0788632f00cc' -or
        ($diagnostic -and $tenant -cne $diagnosticTenant) -or
        (Read-Literal $live.spec.containers[0] 'V2_CALLBACK_ENROLLMENT_TENANT') -cne $tenant) {
        throw 'The replacement tenant identity did not match its active Platform.'
    }
    foreach ($actor in @($platform.spec.template.spec.containers[0],$live.spec.containers[0])) {
        if ((Read-Literal $actor 'V2_CALLBACK_ENROLLMENT_PROFILE') -cne 'installed-local' -or
            (Read-Literal $actor 'V2_CALLBACK_BROWSER_ACTIVATION_PROFILE') -cne 'installed-local' -or
            (Read-Literal $actor 'V2_CALLBACK_PHYSICAL_DELIVERY_TENANT') -cne $tenant -or
            @($actor.env | Where-Object { $_.name -ceq 'V2_CALLBACK_PHYSICAL_END_WORKER_DB' -and
                $_.valueFrom.secretKeyRef.name -ceq "callback-station-delivery-$rollout" -and
                $_.valueFrom.secretKeyRef.key -ceq 'V2_CALLBACK_PHYSICAL_END_WORKER_DB' -and !$_.valueFrom.secretKeyRef.optional }).Count -ne 1) {
            throw 'The Platform delivery authority is outside the exact physical rollout.'
        }
    }
    $credential = (Kube get secret "callback332-acceptance-login-$ReplacementScope" -o 'jsonpath={.metadata.uid}|{.immutable}|{.type}|{.metadata.labels.projectpoutine\.version}|{.metadata.labels.projectpoutine\.acceptance}|{.metadata.labels.projectpoutine\.callback-replacement}|{.data.tenantSlug}') -split '\|',7
    if ($credential.Count -ne 7 -or $credential[0] -cnotmatch $uuid -or ($credential[1..5] -join '|') -cne "true|Opaque|v2|callback332|$ReplacementScope") {
        throw 'The replacement acceptance credential is outside its exact opaque Secret scope.'
    }
    if ($manualRetry -and $credential[0] -cne $manualProfile.loginSecretUID) {
        throw 'The retry acceptance credential is outside the exact synthetic login scope.'
    }
    if ($noAnswer -and $credential[0] -cne $noAnswerProfile.loginSecretUID) { throw 'The synthetic login Secret changed.' }
    $slug = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($credential[6]))
    if ($slug -cnotmatch "\Acallback332-$ReplacementScope[0-9a-f]{10}\z") { throw 'The replacement synthetic tenant slug changed.' }
    $pickupMap = "callback-station-pickup-sources-$rollout"
    $signer = "callback-station-connected-signer-$rollout"
    $resourceFormat = 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.version}|{.metadata.labels.projectpoutine\.callback-tenant}|{.metadata.labels.projectpoutine\.station-physical-rollout}'
    if ((Kube get configmap $pickupMap -o $resourceFormat) -cnotmatch "^[a-f0-9-]{36}\|true\|v2\|$tenant\|$rollout$" -or
        (Kube get secret $signer -o "$resourceFormat|{.type}") -cnotmatch "^[a-f0-9-]{36}\|true\|v2\|$tenant\|$rollout\|Opaque$" -or
        @($pod.spec.volumes | Where-Object { $_.name -ceq 'middle-pickup-source-config' -and $_.configMap.name -ceq $pickupMap }).Count -ne 1 -or
        @($pod.spec.volumes | Where-Object { $_.name -ceq 'middle-signer-source' -and $_.secret.secretName -ceq $signer }).Count -ne 1) {
        throw 'The exact protected physical worker resource mounts changed.'
    }
    $route = Kube get configmap voice-route-config -o json | ConvertFrom-Json
    $binding = $route.data.generation
    $ingress = Read-Literal $switch 'V2_CALLBACK_WORKER_INGRESS'
    if ($route.metadata.labels.'projectpoutine.version' -cne 'v2' -or $binding -cnotmatch $uuid -or
        ($manual333 -and $binding -cne $manualProfile.binding) -or
        ($noAnswer -and ($binding -cne $noAnswerProfile.binding -or $ingress -cne $noAnswerProfile.workerIngress)) -or
        $route.data.browserEnabled -cne 'true' -or $route.data.mediaEnabled -cne 'true' -or
        $ingress -cne "$($route.data.ingressAddress):9443") { throw 'The active scoped browser and callback route changed.' }
    $queue = Read-SQL @"
SELECT b.queue_id FROM v2_voice.bindings b
JOIN v2_identity.tenants t ON t.id=b.tenant_id
JOIN v2_voice.workflow_bindings w ON (w.tenant_id,w.binding,w.queue_id)=(b.tenant_id,b.generation,b.queue_id)
JOIN v2_voice.callback_browser_link_epochs e ON e.tenant_id=t.id
WHERE (b.tenant_id,b.generation,t.slug)=('$tenant','$binding','$slug')
  AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
  AND w.revision=1 AND w.effects_enabled AND w.callback_enabled AND NOT w.voicemail_enabled
  $workflowFence
  $noAnswerFence
  AND e.epoch=0 AND e.control_role_oid='v2_callback_browser_link_control'::regrole::oid
  AND (SELECT count(*) FROM v2_voice.bindings WHERE enabled)=1
  AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
  AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled OR tenant_id='$tenant')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_operator_plans WHERE tenant_id='$tenant')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected') OR tenant_id='$tenant')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
  AND NOT EXISTS (SELECT FROM v2_routing.interactions WHERE tenant_id='$tenant' AND work_kind='callback');
"@
    if ($queue -cnotmatch $uuid -or $queue -ceq '8583d7d5-420e-4197-bc1e-b9dedc099f26' -or
        ($diagnostic -and $queue -cne $diagnosticQueue)) {
        throw 'No fresh idle replacement queue matched the exact active callback workflow.'
    }
    $channels = Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    $core = Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch
    if (@($channels | Where-Object { $_ -cmatch '^\s*0 total\.\s*$' }).Count -ne 1 -or $core -cnotmatch $uuid) {
        throw 'The original installed FreeSWITCH core is not idle.'
    }
    if ($protectedScope) {
        $protectedSip = & (Join-Path $root 'deploy/local/Read-InstalledCallbackStationProtectedSip.ps1') `
            -VoicePodUID $pod.metadata.uid -RolloutScope $rollout | ConvertFrom-Json
        if ($protectedSip.voicePod -cne $pod.metadata.uid -or $protectedSip.core -cne $core -or $protectedSip.rollout -cne $rollout -or
            ($platformFault -and ($protectedSip.kind -cne 'platform-preflight-absent' -or $protectedSip.replacementScope -cne $ReplacementScope))) {
            throw 'The protected SIP proof did not match the original native intake core.'
        }
        if ($noAnswer -and ($protectedSip.kind -or $protectedSip.configUID -cne $noAnswerProfile.sipConfigUID -or $core -cne $noAnswerProfile.acceptanceVoiceCore)) {
            throw 'The exact guarded SIP ConfigMap or installed core changed.'
        }
    }
    if ($manual333 -and (
        (Kube exec $pod.metadata.name -c voice-switch '--' sha256sum /opt/freeswitch/bin/voicewatch) -cnotmatch
            "^$($manualProfile.voicewatchSHA256)\s+/opt/freeswitch/bin/voicewatch$" -or
        (Kube exec $pod.metadata.name -c station-browser-adapter '--' sha256sum /opt/freeswitch/bin/browsermedia) -cnotmatch
            "^$($manualProfile.browserSHA256)\s+/opt/freeswitch/bin/browsermedia$")) {
        throw 'The installed 3.33 Voice or Browser executable differs from the commissioned archive.'
    }
    if ($noAnswer -and (
        (Kube exec $pod.metadata.name -c voice-switch '--' sha256sum /opt/freeswitch/bin/voicewatch) -cnotmatch "^$($noAnswerProfile.voicewatchSHA256)\s+/opt/freeswitch/bin/voicewatch$" -or
        (Kube exec $pod.metadata.name -c station-browser-adapter '--' sha256sum /opt/freeswitch/bin/browsermedia) -cnotmatch "^$($noAnswerProfile.browserSHA256)\s+/opt/freeswitch/bin/browsermedia$")) {
        throw 'The exact newly qualified Voice or Browser executable changed.'
    }
    $target = [ordered]@{tenant=$tenant;queue=$queue;binding=$binding;core=$core;pod=$pod.metadata.name;voicePod=$pod.metadata.uid;
        rolloutScope=$rollout;routeVersion=$route.metadata.resourceVersion;platformVersion=$platform.metadata.resourceVersion}
    if ($manual333 -or $noAnswer) { $target.platformPod = $live.metadata.uid }
    [pscustomobject]$target
}

function Invoke-IntakeProbe($Target,[string] $Binary,[string] $SHA,[string] $Remote) {
    $body = @'
set -eu
test "$(id -u)" = 65532
umask 077
scratch=__REMOTE__
lock=/voice-runtime/callback332-intake-__REPLACEMENT__.lock
mkdir -- "$lock"
scratch_created=0
cleanup() {
    if [ "$scratch_created" = 1 ]; then rm -f -- "$scratch/probe"; rmdir -- "$scratch"; fi
    rmdir -- "$lock"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
test "$(/opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch)" = __CORE__
test "$(/opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch | awk '$2 == "total." {print $1}')" = 0
mkdir -- "$scratch"
scratch_created=1
cat > "$scratch/probe"
printf '%s  %s\n' __SHA__ "$scratch/probe" | sha256sum -c --status -
chmod 0700 "$scratch/probe"
export V2_CALLBACK332_SYNTHETIC_INTAKE=1
timeout 18 "$scratch/probe" -test.run '^TestInstalledLocalCallbackIntake$' -test.v
'@
    $body = $body.Replace('__CORE__',$Target.core).Replace('__SHA__',$SHA).Replace('__REMOTE__',$Remote).
        Replace('__REPLACEMENT__',$ReplacementScope).Replace([string][char]13,'')
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($body))
    $command = '"eval \"$(printf %s ' + $encoded + ' | base64 -d)\""'
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = $kubectl
    $head = '--kubeconfig "' + $config + '" --context ' + $context + ' -n ' + $namespace
    $start.Arguments = "$head --request-timeout=28s exec -i $($Target.pod) -c voice-switch -- /bin/sh -ec $command"
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardInput = $true
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    $child = [Diagnostics.Process]::Start($start)
    try {
        $stdout = $child.StandardOutput.ReadToEndAsync()
        $stderr = $child.StandardError.ReadToEndAsync()
        $file = [IO.File]::OpenRead($Binary)
        try { $copy = $file.CopyToAsync($child.StandardInput.BaseStream); if (!$copy.Wait(8000)) { throw 'The native intake probe upload timed out.' } }
        finally { $file.Dispose(); $child.StandardInput.Close() }
        if (!$child.WaitForExit(25000) -or $child.ExitCode -ne 0) { throw 'The native installed intake test failed or exceeded its bound.' }
        $output = $stdout.GetAwaiter().GetResult()
        if ($output.Length -gt 16384 -or $stderr.GetAwaiter().GetResult().Length -gt 16384) { throw 'The native intake output exceeded its bound.' }
        $output
    } finally {
        if (!$child.HasExited) { $child.Kill() }
        $child.Dispose()
    }
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') { throw 'Expected the exact local V2 intake target.' }
$target = Read-IntakeTarget
if (!$Run) {
    [ordered]@{action='preview';replacementScope=$ReplacementScope;tenant=$target.tenant;queue=$target.queue;binding=$target.binding;
        core=$target.core;voicePod=$target.voicePod;rolloutScope=$target.rolloutScope} | ConvertTo-Json -Compress
    return
}

$nonce = [Guid]::NewGuid().ToString('N')
$cache = Join-Path $root '.cache'
$null = [IO.Directory]::CreateDirectory($cache)
$binary = Join-Path $cache "callback332-intake-$nonce-linux"
$remote = "/voice-runtime/callback332-intake-$nonce"
$build = @{GOOS='linux';GOARCH='amd64';CGO_ENABLED='0';GOCACHE=(Join-Path $cache 'go-build');GOTOOLCHAIN='local';
    GOPROXY='off';GOSUMDB='off';GOENV='off';GOWORK='off';GOFLAGS=''}
$previous = @{}
$uploaded = $false
Push-Location -LiteralPath $root
try {
    foreach ($name in $build.Keys) {
        $previous[$name] = [Environment]::GetEnvironmentVariable($name,'Process')
        [Environment]::SetEnvironmentVariable($name,$build[$name],'Process')
    }
    & go.exe test -c -tags timedivrqa -trimpath -buildvcs=false -o $binary ./cmd/voicewatch | Out-Null
    if ($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $binary -PathType Leaf)) { throw 'Could not compile the exact existing Linux intake test.' }
    $sha = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
    $again = Read-IntakeTarget
    if (($again | ConvertTo-Json -Compress) -cne ($target | ConvertTo-Json -Compress)) { throw 'The verified intake scope changed during compilation.' }
    $uploaded = $true
    $output = Invoke-IntakeProbe $target $binary $sha $remote
} finally {
    Pop-Location
    foreach ($name in $previous.Keys) { [Environment]::SetEnvironmentVariable($name,$previous[$name],'Process') }
    if (Test-Path -LiteralPath $binary -PathType Leaf) { Remove-Item -LiteralPath $binary }
    if ($uploaded) {
        if ((Kube get pod $target.pod -o 'jsonpath={.metadata.uid}') -cne $target.voicePod) {
            throw 'The original native probe pod disappeared before cleanup could verify.'
        }
        Kube exec $target.pod -c voice-switch '--' /bin/sh -ec 'test ! -e "$1" && test ! -L "$1"' sh $remote | Out-Null
    }
}
$pattern = '\ACALLBACK332_INTAKE ([a-f0-9-]{36}) ([a-f0-9-]{36}) ([a-f0-9-]{36})\z'
$lines = @($output -split '\r?\n')
$markers = @($lines | Where-Object { $_ -cmatch $pattern })
if ($markers.Count -ne 1 -or @($lines | Where-Object { $_ -cmatch '^--- PASS: TestInstalledLocalCallbackIntake \(' }).Count -ne 1) {
    throw 'The exact installed intake pass and native marker were not acknowledged.'
}
$parts = $markers[0].Split(' ')
$callerLeg = $parts[2]
if ($parts[1] -cne $target.core -or $callerLeg -cnotmatch $uuid -or $parts[3] -cnotmatch $uuid) {
    throw 'The native marker did not identify the original core, caller and menu.'
}
$interaction = $null
$clock = [Diagnostics.Stopwatch]::StartNew()
do {
    $rows = @(Read-SQL @"
SELECT i.id FROM v2_voice.callback_requests q
JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id)=(q.tenant_id,q.callback_task,q.queue_id)
JOIN v2_routing.interactions src ON (src.tenant_id,src.id,src.queue_id)=(q.tenant_id,q.source_task,q.queue_id)
JOIN v2_voice.calls c ON (c.tenant_id,c.id,c.binding,c.queue_id)=(q.tenant_id,q.call_id,q.binding,q.queue_id)
JOIN v2_voice.observations o ON (o.tenant_id,o.id,o.binding)=(c.tenant_id,c.observation,c.binding)
JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(q.tenant_id,q.binding,q.queue_id)
WHERE (q.tenant_id,q.queue_id,q.binding,c.core_uuid,c.caller_leg)=('$($target.tenant)','$($target.queue)','$($target.binding)','$($target.core)','$callerLeg')
  AND b.enabled AND NOT b.drained AND b.local_callback_offers AND b.local_callback_reservations
  AND c.state='closed' AND o.retired_at IS NULL AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
  AND i.work_kind='callback' AND i.state='callback_waiting' AND i.external_id='callback:'||q.id::text
  AND src.work_kind='standard' AND src.state='callback_converted' AND src.external_id='voice:'||q.call_id::text
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'));
"@)
    if ($rows.Count -gt 1) { throw 'The native marker matched more than one waiting interaction.' }
    if ($rows.Count -eq 1 -and $rows[0] -cmatch $uuid) { $interaction=$rows[0]; break }
    Start-Sleep -Milliseconds 200
} while ($clock.ElapsedMilliseconds -lt 7000)
if (!$interaction -or (Kube get pod $target.pod -o 'jsonpath={.metadata.uid}') -cne $target.voicePod -or
    (Kube exec $target.pod -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $target.core -or
    (Kube get configmap voice-route-config -o 'jsonpath={.metadata.resourceVersion}') -cne $target.routeVersion -or
    (Kube get deployment platform-tenant -o 'jsonpath={.metadata.resourceVersion}') -cne $target.platformVersion -or
    (($manual333 -or $noAnswer) -and (Kube get pod -l 'app.kubernetes.io/name=platform-tenant' -o 'jsonpath={.items[*].metadata.uid}') -cne $target.platformPod)) {
    throw 'No exact fresh callback interaction was verified on the original route and Voice pod.'
}
[ordered]@{action='callback-waiting';interaction=$interaction;replacementScope=$ReplacementScope;tenant=$target.tenant;
    queue=$target.queue;binding=$target.binding;core=$target.core;callerLeg=$callerLeg;voicePod=$target.voicePod;
    rolloutScope=$target.rolloutScope} | ConvertTo-Json -Compress
