[CmdletBinding()]
param([switch] $Apply)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2')
$old = 'docker.io/projectpoutine-v2/platform@sha256:a8b8b3989a01461c481c9709c9da7387767f2accaa8d40cfa8b0ec75c5b4cb52'
$candidate = 'docker.io/projectpoutine-v2/platform@sha256:27331b14f66a6c6e6defda2678ea718f3e0a54b7647ea59f07eea4c09400940a'
$archive = Join-Path $root '.cache/ppv2-333-installed-candidate/platform-333.oci.tar'
if ((Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -cne '5A8B51F43495E7B89DE6B2D4AD1922C3387D25134AFDE2E9A8395D2AE07EB05B') {
    throw 'Expected the reviewed offline Platform artifact.'
}

function Invoke-PlatformKube {
    & kubectl @scope @args
    if ($LASTEXITCODE) { throw 'The exact local V2 Kubernetes operation failed.' }
}

function Get-TenantPlatform {
    $deployment = Invoke-PlatformKube get deployment platform-tenant -o json | ConvertFrom-Json
    $container = $deployment.spec.template.spec.containers[0]
    if ($deployment.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or $deployment.spec.replicas -ne 1 -or
        $deployment.spec.template.spec.containers.Count -ne 1 -or $container.name -cne 'platform' -or $container.imagePullPolicy -cne 'Never' -or
        $container.envFrom -or @($container.env | Where-Object name -CMatch '^V2_CALLBACK_(CALL_LATER|PLATFORM_PREFLIGHT|NO_ANSWER)').Count -or
        $deployment.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne '332dec13ff') {
        throw 'Unexpected tenant Platform image scope or callback feature settings.'
    }
    $deployment
}

function Get-ReadyPlatformPod([string] $Image, [string] $PriorUID) {
    $deadline = [DateTime]::UtcNow.AddSeconds(15)
    do {
        $deploy = Get-TenantPlatform
        $pods = (Invoke-PlatformKube get pods -l app.kubernetes.io/name=platform-tenant -o json | ConvertFrom-Json).items
        $pods = @($pods | Where-Object { !$_.metadata.deletionTimestamp })
        $ready = ($deploy.status.observedGeneration -eq $deploy.metadata.generation -and $deploy.status.readyReplicas -eq 1 -and
            $pods.Count -eq 1 -and $pods[0].metadata.uid -cne $PriorUID -and $pods[0].spec.nodeName -ceq 'k3d-projectpoutine-v2-dev-server-0' -and
            $pods[0].status.containerStatuses.Count -eq 1 -and $pods[0].status.containerStatuses[0].ready -and
            $pods[0].status.containerStatuses[0].imageID -ceq $Image -and $pods[0].status.containerStatuses[0].restartCount -le 1)
        if (!$ready) { Start-Sleep -Milliseconds 500 }
    } while (!$ready -and [DateTime]::UtcNow -lt $deadline)
    if (!$ready) { throw 'The exact Platform rollout did not stabilize on one Ready Pod.' }
    $owners = @($pods[0].metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    if ($owners.Count -ne 1) { throw 'Unexpected Platform Pod ownership.' }
    $replica = Invoke-PlatformKube get replicaset $owners[0].name -o json | ConvertFrom-Json
    if ($replica.metadata.uid -cne $owners[0].uid -or
        @($replica.metadata.ownerReferences | Where-Object { $_.controller -and $_.uid -ceq $deploy.metadata.uid }).Count -ne 1) {
        throw 'The Platform Pod is outside its original Deployment lineage.'
    }
    $pods[0]
}

function Get-PlatformBoundary {
    if ((Invoke-PlatformKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
        (Invoke-PlatformKube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne '36740ce8-b923-4849-82e0-903180fd8c94' -or
        (Invoke-PlatformKube get service platform-tenant -o 'jsonpath={.metadata.uid}') -cne 'f2d87a2e-173b-4e58-9473-ab3d2a5c62a8') {
        throw 'The pinned V2 database or tenant Service changed.'
    }
    $fs = @('exec','deployment/voice-switch','-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x','show channels count','voice-switch')
    if ((Invoke-PlatformKube @fs) -cnotcontains '0 total.') { throw 'The installed switch has active channels.' }
    $check = @('exec','deployment/callback-deferral','-c','worker','--','/callbackdeferral','--check')
    Invoke-PlatformKube @check | Out-Null
    $sql = @'
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout='5s';
DO $gate$ BEGIN
    IF (SELECT system_identifier::text FROM pg_control_system())<>'7714077369538420775' OR session_user<>'v2_bootstrap'
       OR EXISTS (SELECT FROM v2_identity.sessions WHERE expires_at>clock_timestamp()
           AND tenant_id<>'4a2495a6-a6a1-4d3d-9015-582e245dfd47')
       OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
       OR EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
       OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy)
       OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
       OR EXISTS (SELECT FROM v2_routing.interactions i JOIN v2_identity.tenants t ON t.id=i.tenant_id
           WHERE i.state IN ('offered','connecting','active','wrap_up') AND i.tenant_id<>'4a2495a6-a6a1-4d3d-9015-582e245dfd47'
           AND (i.work_kind<>'standard' OR t.slug !~ '^(callback332-[0-9a-f]{20}|(chat-end-qa|disposition-qa|lab-qa|matcher-qa|sms-qa|smsreply-qa|voiceqa)-[0-9a-f]+-[a-z-]+)$'))
    THEN RAISE EXCEPTION 'Live V2 work or unrelated history prevents the dark rollout'; END IF;
END; $gate$;
WITH prior AS MATERIALIZED (SELECT i.* FROM v2_routing.interactions i
    WHERE i.state IN ('offered','connecting','active','wrap_up') AND i.tenant_id<>'4a2495a6-a6a1-4d3d-9015-582e245dfd47'),
facts AS (
    SELECT 'work' as kind,i.id,to_jsonb(i) AS body FROM prior i
    UNION ALL SELECT 'outbox',o.id,to_jsonb(o) FROM v2_routing.outbox o JOIN prior i ON (o.tenant_id,o.interaction_id)=(i.tenant_id,i.id)
    UNION ALL SELECT 'history',h.event_id,to_jsonb(h) FROM v2_history.events h JOIN prior i ON (h.tenant_id,h.interaction_id)=(i.tenant_id,i.id)
    UNION ALL SELECT 'claim',c.attempt_id,to_jsonb(c) FROM v2_voice.callback_station_claims c WHERE c.attempt_id='2593a43f-6d51-496d-ba2f-7525ece6fb5f'
    UNION ALL SELECT 'completion',c.attempt_id,to_jsonb(c) FROM v2_voice.callback_physical_completions c WHERE c.attempt_id='2593a43f-6d51-496d-ba2f-7525ece6fb5f'
)
SELECT (SELECT count(*) FROM prior)::text||'|'||encode(sha256(convert_to(jsonb_agg(body ORDER BY kind,id)::text,'UTF8')),'hex') FROM facts;
ROLLBACK;
'@
    $args = @('exec','-i','postgres-0','--','psql','-XqAtw','-v','ON_ERROR_STOP=1','-U','v2_bootstrap','-d','poutine_v2')
    $history = $sql | & kubectl @scope @args
    if ($LASTEXITCODE -or $history -cnotmatch '^84\|[a-f0-9]{64}$') { throw 'The reviewed prior ordinary-work snapshot changed.' }
    $other = Invoke-PlatformKube get deployment voice-switch platform-system callback-deferral -o 'custom-columns=NAME:.metadata.name,UID:.metadata.uid,GEN:.metadata.generation,IMAGE:.spec.template.spec.containers[0].image' --no-headers
    "$history|$($other -join '|')"
}

function Set-ExactPlatformImage($Deployment, [string] $From, [string] $To, [switch] $Preview) {
    $operations = @(
        @{op='test';path='/metadata/uid';value=$Deployment.metadata.uid},
        @{op='test';path='/metadata/resourceVersion';value=$Deployment.metadata.resourceVersion},
        @{op='test';path='/spec/template/spec/containers/0/name';value='platform'},
        @{op='test';path='/spec/template/spec/containers/0/image';value=$From},
        @{op='replace';path='/spec/template/spec/containers/0/image';value=$To}
    )
    $path = Join-Path $root ('.cache/platform-333-cas-' + [Guid]::NewGuid().ToString('N') + '.json')
    try {
        [IO.File]::WriteAllText($path,(ConvertTo-Json -InputObject $operations -Depth 5 -Compress))
        $args = @('patch','deployment/platform-tenant','--type=json','--patch-file',$path,'-o','json')
        if ($Preview) { $args += '--dry-run=server' }
        Invoke-PlatformKube @args | ConvertFrom-Json
    } finally { if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path } }
}

function Get-NormalizedTemplate($Deployment) {
    $copy = ConvertTo-Json -InputObject $Deployment.spec.template -Compress -Depth 50 | ConvertFrom-Json
    $copy.spec.containers[0].image = 'reviewed-image-placeholder'
    ConvertTo-Json -InputObject $copy -Compress -Depth 50
}

$before = Get-PlatformBoundary
$deployment = Get-TenantPlatform
if ($deployment.spec.template.spec.containers[0].image -cne $old) { throw 'Expected the exact original Platform digest.' }
$oldPod = Get-ReadyPlatformPod $old ''
$template = Get-NormalizedTemplate $deployment
$preview = Set-ExactPlatformImage $deployment $old $candidate -Preview
if ((Get-NormalizedTemplate $preview) -cne $template) { throw 'Server dry-run changed more than the Platform image.' }
if (!$Apply) { Write-Output 'Verified the image-only Platform rollout server dry-run.'; return }

$patched = $null
try {
    if ((Get-PlatformBoundary) -cne $before) { throw 'The prior V2 boundary changed before rollout.' }
    $patched = Set-ExactPlatformImage (Get-TenantPlatform) $old $candidate
    Invoke-PlatformKube rollout status deployment/platform-tenant --timeout=60s | Out-Null
    $pod = Get-ReadyPlatformPod $candidate $oldPod.metadata.uid
    $live = Get-TenantPlatform
    if ($live.metadata.generation -ne $patched.metadata.generation -or (Get-NormalizedTemplate $live) -cne $template -or
        (Get-PlatformBoundary) -cne $before) { throw 'The candidate rollout changed the reviewed V2 boundary.' }

    & node (Join-Path $PSScriptRoot 'Initialize-Callback332Acceptance.cjs') --replacement-scope 333dec1601 `
        --expected-secret-uid 51e3058c-3888-4267-8bf2-8f97a3913369 --platform-canary
    if ($LASTEXITCODE -or (Get-PlatformBoundary) -cne $before) { throw 'The signed-in candidate canary or protected readback failed.' }
    $stable = Get-ReadyPlatformPod $candidate $oldPod.metadata.uid
    if ($stable.metadata.uid -cne $pod.metadata.uid -or $stable.status.containerStatuses[0].restartCount -ne $pod.status.containerStatuses[0].restartCount) {
        throw 'The exact Platform Pod restarted during signed-in verification.'
    }
    Write-Output "The 3.33 Platform image is Ready on $($pod.metadata.name) with Call Later and retry features disabled."
} catch {
    if ($patched) {
        $current = Get-TenantPlatform
        if ($current.metadata.generation -ne $patched.metadata.generation -or (Get-NormalizedTemplate $current) -cne $template) {
            throw 'Candidate generation changed after rollout. Exact rollback ownership could not be confirmed.'
        }
        $null = Set-ExactPlatformImage $current $candidate $old
        Invoke-PlatformKube rollout status deployment/platform-tenant --timeout=60s | Out-Null
        $null = Get-ReadyPlatformPod $old ''
    }
    throw
}
