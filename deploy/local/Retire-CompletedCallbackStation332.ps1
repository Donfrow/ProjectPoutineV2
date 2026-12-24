[CmdletBinding()]
param([switch] $Apply)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Get-CallbackCompletedStationRetirementSQL.ps1')
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$node = 'k3d-projectpoutine-v2-dev-server-0'
$namespace = 'projectpoutine-v2'
$kube = @('--kubeconfig', (Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'), '--context', 'k3d-projectpoutine-v2-dev', '-n', $namespace)
$docker = @('--context', 'desktop-linux')
$oldPod = 'd07b7ff0-1014-4791-b1f6-243e69fa37ac'
$oldCore = 'fc00ca6b-eaa4-4dcf-b7d1-1f0854e84a5a'
$voicePod = '0da25dbd-a9fa-4542-b670-774bec095238'
$voiceCore = '9fadbf26-325a-46e5-867e-844f0a76305b'
$voiceImage = 'docker.io/projectpoutine-v2/voice@sha256:ae4eded49da99f5d8b5b9b6ef0a7b0d1f77744a2b73ba77c478adf2b7a46211b'
$container = 'd76767bab80e5624360cc1eb7cbeb1b3a2465e9b7cf295e5ee0aaf86f2adaadc'
$nodeId = '526bbc4cafd417e71223c65f55b12909d6cce5d313d1d1407d5ec1734b130eae'
$nodeStarted = '2026-12-16T19:26:28.980098411Z'
$dbPod = '36740ce8-b923-4849-82e0-903180fd8c94'
$dbImage = 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$nativeSocket = '/run/k3s/containerd/containerd.sock'

function Invoke-PinnedKube {
    & kubectl @kube @args
    if ($LASTEXITCODE) { throw 'The pinned local V2 Kubernetes read failed.' }
}

function Invoke-PinnedDocker {
    & docker @docker @args
    if ($LASTEXITCODE) { throw 'The pinned local V2 node read failed.' }
}

function Read-RetirementBoundary {
    if ((Invoke-PinnedKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472') {
        throw 'Expected the exact loopback V2 API server.'
    }
    $hostNode = Invoke-PinnedDocker inspect $node | ConvertFrom-Json
    $nodeRecord = Invoke-PinnedKube get node $node -o json | ConvertFrom-Json
    if ($hostNode.Id -cne $nodeId -or $hostNode.Config.Labels.'k3d.cluster' -cne 'projectpoutine-v2-dev' -or
        !$hostNode.State.Running -or $hostNode.State.StartedAt -cne $nodeStarted -or $hostNode.HostConfig.PidMode -ceq 'host' -or
        $nodeRecord.metadata.uid -cne 'f0159707-024e-416a-992d-a11ede735a03') {
        throw 'The pinned replacement V2 node or its process epoch changed.'
    }
    $pods = (Invoke-PinnedKube get pods -o json | ConvertFrom-Json).items
    $voice = @($pods | Where-Object { $_.metadata.labels.'app.kubernetes.io/name' -ceq 'voice-switch' })
    $db = @($pods | Where-Object { $_.metadata.name -ceq 'postgres-0' })
    if ($voice.Count -ne 1 -or $db.Count -ne 1 -or $voice[0].metadata.uid -cne $voicePod -or $db[0].metadata.uid -cne $dbPod -or
        $voice[0].spec.nodeName -cne $node -or $db[0].spec.nodeName -cne $node -or
        $voice[0].metadata.deletionTimestamp -or $db[0].metadata.deletionTimestamp -or
        $voice[0].spec.hostPID -or $voice[0].spec.hostNetwork -or @($pods | Where-Object {$_.metadata.uid -ceq $oldPod}).Count) {
        throw 'The exact replacement Pods or old Voice Pod absence could not be verified.'
    }
    $voiceStatus = @($voice[0].status.containerStatuses | Where-Object { $_.name -ceq 'voice-switch' })
    if ($voiceStatus.Count -ne 1 -or !$voiceStatus[0].ready -or $voiceStatus[0].imageID -cne $voiceImage -or
        $voiceStatus[0].containerID -cne "containerd://$container" -or $voiceStatus[0].restartCount -ne 0 -or
        @($db[0].status.containerStatuses).Count -ne 1 -or !$db[0].status.containerStatuses[0].ready -or
        $db[0].status.containerStatuses[0].imageID -cne $dbImage) {
        throw 'The replacement Voice task or exact PostgreSQL image changed.'
    }
    $cri = (Invoke-PinnedDocker exec $node /bin/crictl --runtime-endpoint "unix://$nativeSocket" pods -o json | ConvertFrom-Json).items
    $current = @($cri | Where-Object { $_.metadata.namespace -ceq $namespace -and $_.metadata.uid -ceq $voicePod })
    if ($current.Count -ne 1 -or $current[0].state -cne 'SANDBOX_READY' -or @($cri | Where-Object { $_.metadata.uid -ceq $oldPod }).Count) {
        throw 'The node runtime did not confirm that the old Voice sandbox is gone.'
    }
    $tasks = Invoke-PinnedDocker exec $node /bin/ctr --address $nativeSocket -n k8s.io tasks list
    if (@($tasks -cmatch "^$container\s+[0-9]+\s+RUNNING\s*$").Count -ne 1) {
        throw 'The replacement native task is absent.'
    }
    $native = @('exec',$voice[0].metadata.name,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x')
    if ((Invoke-PinnedKube @native 'global_getvar core_uuid' voice-switch) -cne $voiceCore -or $voiceCore -ceq $oldCore -or
        (Invoke-PinnedKube @native 'show channels count' voice-switch) -cnotcontains '0 total.') {
        throw 'The replacement FreeSWITCH core is different from the pin or has active channels.'
    }
}

Read-RetirementBoundary
if (!$Apply) {
    Write-Output 'Verified the original Voice sandbox is gone and the exact replacement core is idle.'
    return
}

$retirement = Get-CallbackCompletedStationRetirementSQL
$psql = @('exec','-i','postgres-0','--','psql','-XqAtw','-U','v2_bootstrap','-d','poutine_v2',
    '-v','expected_system=7714077369538420775','-v','expected_db_oid=16384','-v','live=true',
    '-v','tenant=f11a134e-a45b-4e7c-b30e-dd50bade68f1','-v','attempt=2593a43f-6d51-496d-ba2f-7525ece6fb5f',
    '-v','runtime=8e01c5b2-db34-4228-98b7-275f8c3586d4','-v',"old_pod=$oldPod",'-v',"old_core=$oldCore",
    '-v','receipt_digest=185be9bfab2a631a299bdeaaac0eca39d83af6b474d135413dfc428d24b497bc',
    '-v','completion_request=9a50dae1-f06f-43bb-b134-582e8b02347a','-v',"scope_hash=$($retirement.ScopeHash)")
$result = $retirement.SQL | & kubectl @kube @psql
if ($LASTEXITCODE -or $result -cnotin @('retired','replayed')) { throw 'The guarded retirement did not confirm a committed result.' }

Read-RetirementBoundary
$verify = @'
BEGIN READ ONLY;
SET LOCAL app.current_tenant='f11a134e-a45b-4e7c-b30e-dd50bade68f1';
SELECT (SELECT system_identifier::text FROM pg_control_system())='7714077369538420775'
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
  AND EXISTS (SELECT FROM v2_voice.callback_station_claims AS c
    JOIN v2_voice.callback_station_runtimes AS v USING (tenant_id,runtime_id)
    JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
    JOIN LATERAL v2_voice.callback_physical_completion_scope(r.tenant_id,r.agent_id,r.attempt_id,r.session_hash) AS s ON true
    JOIN LATERAL v2_voice.callback_physical_completion_receipt(r.tenant_id,r.agent_id,r.attempt_id,
      s.linked_interaction,s.original_queue,s.wrap_revision,s.pickup_event,s.wrap_event,s.receipt_digest) AS h ON true
    WHERE c.attempt_id='2593a43f-6d51-496d-ba2f-7525ece6fb5f' AND c.settlement_kind='station-terminal'
    AND c.settled_at=v.retired_at AND v.drained_at=v.retired_at AND r.state='completed'
    AND s.work_state='callback_completed' AND s.receipt_digest=decode('185be9bfab2a631a299bdeaaac0eca39d83af6b474d135413dfc428d24b497bc','hex')
    AND h.request_id='9a50dae1-f06f-43bb-b134-582e8b02347a' AND h.revision=6);
ROLLBACK;
'@
$verifyArgs = @('exec','postgres-0','--','psql','-XqAtw','-v','ON_ERROR_STOP=1','-U','v2_bootstrap','-d','poutine_v2','-c',$verify)
if ((Invoke-PinnedKube @verifyArgs) -cne 't') {
    throw 'Independent readback did not verify the retired runtime and completed replay scope.'
}
Write-Output "3.32 retirement $result. The original completion receipt and zero unsettled claims and undrained runtimes were verified."
