[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $RendererSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
    [Parameter(Mandatory,ParameterSetName='Apply')][switch] $Apply,
    [Parameter(Mandatory,ParameterSetName='Preflight')][switch] $PreflightOnly
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$renderer = Join-Path $PSScriptRoot 'Get-CallbackPhysicalReleaseSQL.ps1'
$wrapper = Join-Path $root 'internal/voice/callback_sealed_physical_qualification.sql'
$custodyWrapper = '2ccf6b50225fb870a0dce4d12084190afe1834fbfd2c12d61272484947a68170'
$databaseOID = 16384
$systemIdentifier = '7714077369538420775'
$postgresUID = 'e2a52b82-dee8-4499-8cd1-2c998b459b7d'
$platformImage = 'docker.io/projectpoutine-v2/platform@sha256:b253efe185686afc2e54d0f8e1fad13ed1b7805e263f72b4e8f8056915c46a2e'
$voiceImage = 'docker.io/projectpoutine-v2/voice@sha256:fe12e2d6772e2b14a193219e342e5d00b681e2c26904e1ec7842dfabbb12e36a'
$postgresImage = 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$workloads = @(
    @{Deployment='platform-system'; Pod='platform-system-766fc745d7-6fqbx'; UID='83f06c1d-b204-47ca-89aa-f0cbbd82b30f'; Image=$platformImage; Containers='platform'},
    @{Deployment='platform-tenant'; Pod='platform-tenant-7fbb995fd4-n67cj'; UID='02bca325-5193-41f5-a8a3-39e1ce653fac'; Image=$platformImage; Containers='platform'},
    @{Deployment='voice-switch'; Pod='voice-switch-585c6dbc6b-94nc4'; UID='583e03b5-288a-4db0-9e52-ae4833120ac3'; Image=$voiceImage; Containers='voice-browser,voice-observer,voice-switch'}
)
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=35s')

function Invoke-PhysicalKube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped local V2 Kubernetes command failed.' }
}

function Assert-PhysicalSources {
    if ((Get-FileHash -LiteralPath $renderer -Algorithm SHA256).Hash.ToLowerInvariant() -cne $RendererSHA256 -or
        (Get-FileHash -LiteralPath $wrapper -Algorithm SHA256).Hash.ToLowerInvariant() -cne $WrapperSHA256) {
        throw 'The physical release renderer or wrapper differs from the reviewed rehearsal input.'
    }
}

function Assert-PhysicalPod {
    $postgres = Invoke-PhysicalKube get pod postgres-0 -o json | ConvertFrom-Json
    $postgresOwner = @($postgres.metadata.ownerReferences | Where-Object controller -eq $true)
    $statefulSet = Invoke-PhysicalKube get statefulset postgres -o json | ConvertFrom-Json
    if ($postgres.metadata.uid -cne $postgresUID -or $postgres.metadata.deletionTimestamp -or
        $postgresOwner.Count -ne 1 -or $postgresOwner[0].kind -cne 'StatefulSet' -or
        $postgresOwner[0].name -cne 'postgres' -or $postgresOwner[0].uid -cne $statefulSet.metadata.uid -or
        @($postgres.status.containerStatuses).Count -ne 1 -or $postgres.status.containerStatuses[0].imageID -cne $postgresImage -or
        !$postgres.status.containerStatuses[0].ready) {
        throw 'The installed PostgreSQL pod lineage, digest, or readiness changed.'
    }
}

function Assert-PhysicalWorkloads {
    foreach ($known in $workloads) {
        $deployment = Invoke-PhysicalKube get deployment $known.Deployment -o json | ConvertFrom-Json
        $selector = "app.kubernetes.io/name=$($known.Deployment)"
        $pods = (Invoke-PhysicalKube get pods -l $selector -o json | ConvertFrom-Json).items
        if (@($pods).Count -ne 1) { throw "Expected one pod selected by $selector." }
        $pod = @($pods)[0]
        $podOwner = @($pod.metadata.ownerReferences | Where-Object controller -eq $true)
        if ($pod.metadata.name -cne $known.Pod -or $pod.metadata.uid -cne $known.UID -or $pod.metadata.deletionTimestamp -or
            $podOwner.Count -ne 1 -or $podOwner[0].kind -cne 'ReplicaSet' -or
            $deployment.status.observedGeneration -ne $deployment.metadata.generation -or
            $deployment.spec.replicas -ne 1 -or $deployment.status.readyReplicas -ne 1 -or $deployment.status.updatedReplicas -ne 1) {
            throw "Installed $($known.Deployment) pod lineage or rollout changed."
        }
        $replicaSet = Invoke-PhysicalKube get replicaset $podOwner[0].name -o json | ConvertFrom-Json
        $replicaOwner = @($replicaSet.metadata.ownerReferences | Where-Object controller -eq $true)
        if ($replicaSet.metadata.uid -cne $podOwner[0].uid -or $replicaOwner.Count -ne 1 -or
            $replicaOwner[0].kind -cne 'Deployment' -or $replicaOwner[0].uid -cne $deployment.metadata.uid -or
            $replicaOwner[0].name -cne $known.Deployment) {
            throw "Installed $($known.Deployment) does not own the exact serving pod."
        }
        foreach ($containers in @(@{Items=$deployment.spec.template.spec.containers},@{Items=$pod.spec.containers})) {
            if ((($containers.Items.name | Sort-Object) -join ',') -cne $known.Containers -or
                @($containers.Items | Where-Object { $_.image -cne $known.Image -or $_.envFrom -or
                    @($_.env | Where-Object { $_.name -cmatch '^(V2_CALLBACK_|VOICE_CALLBACK_)' }).Count }).Count) {
                throw "Installed $($known.Deployment) container pins or callback settings changed."
            }
        }
        $statuses = @($pod.status.containerStatuses)
        if ((($statuses.name | Sort-Object) -join ',') -cne $known.Containers -or
            @($statuses | Where-Object { !$_.ready -or !$_.state.running -or $_.imageID -cne $known.Image }).Count) {
            throw "Installed $($known.Deployment) actual container digests or readiness changed."
        }
    }
}

function Assert-PhysicalVoiceIdle {
    $route = Invoke-PhysicalKube get configmap voice-route-config --ignore-not-found -o json
    if ($route -and ($route | ConvertFrom-Json).data.generation) { throw 'The installed voice route must be disabled.' }
    $voicePod = $workloads[2].Pod
    $observer = Invoke-PhysicalKube exec $voicePod -c voice-observer '--' /opt/freeswitch/bin/voicewatch delivery-status | ConvertFrom-Json
    $calls = Invoke-PhysicalKube exec $voicePod -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    if ($observer.enabled -or $observer.mediaEnabled -or $observer.observing -or $observer.pending -ne 0 -or $calls -notcontains '0 total.') {
        throw 'The protected voice observer and native switch must be idle.'
    }
}

function Invoke-InstalledPhysicalSQL([string] $Statement) {
    # Consume and verify the complete stream before psql can reject its first statement.
    $bytes = [Text.Encoding]::UTF8.GetBytes($Statement.TrimEnd([char[]]@([char]13,[char]10)))
    $sha256 = [Security.Cryptography.SHA256]::Create()
    try { $digest = ([BitConverter]::ToString($sha256.ComputeHash($bytes))).Replace('-','').ToLowerInvariant() }
    finally { $sha256.Dispose() }
    $receiver = @'
set -eu
sql=$(printf '%s' '__SQL_BYTES__' | base64 -d)
digest=$(printf '%s' "$sql" | sha256sum | cut -d ' ' -f1)
test "$digest" = '__SQL_DIGEST__'
printf '%s' "$sql" | psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
'@
    $receiver.Replace('__SQL_BYTES__',[Convert]::ToBase64String($bytes)).Replace('__SQL_DIGEST__',$digest).Replace("`r`n","`n") |
        & $kubectl @scope exec -i postgres-0 '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
    if ($LASTEXITCODE -ne 0) { throw 'The exact installed PostgreSQL operation was not acknowledged.' }
}

if (!$Apply -and !$PreflightOnly) { throw 'Specify the preflight or the dark apply explicitly.' }
if ((Invoke-PhysicalKube config current-context) -cne $context -or
    (Invoke-PhysicalKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Invoke-PhysicalKube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 Kubernetes context.'
}
Assert-PhysicalSources
Assert-PhysicalPod
Assert-PhysicalWorkloads
Assert-PhysicalVoiceIdle
$receiptProbe = @'
BEGIN READ ONLY;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='5s';
SELECT (SELECT system_identifier FROM pg_control_system()),
    (SELECT oid FROM pg_database WHERE datname=current_database()),current_database(),session_user,
    (SELECT concat_ws('|',wrapper_sha256,recipient_sha256,custody_sha256)
        FROM v2_voice.callback_sealed_recipient_custody_install WHERE version=1),
    (SELECT concat_ws('|',wrapper_sha256,preparation_sha256,promotion_sha256)
        FROM v2_voice.callback_sealed_enrollment_promotion_install WHERE version=1),
    NOT EXISTS(SELECT FROM v2_voice.callback_enrollment_qa_authority)
        AND NOT EXISTS(SELECT FROM v2_voice.callback_enrollment_qa_receipts)
        AND NOT EXISTS(SELECT FROM v2_voice.callback_enrollment_qa_source_plans)
        AND NOT EXISTS(SELECT FROM v2_voice.callback_enrollment_qa_promotions),
    NOT EXISTS(SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained OR disabled_at IS NULL OR local_callback_offers OR local_callback_reservations);
ROLLBACK;
'@
$expected = "$systemIdentifier|$databaseOID|poutine_v2|v2_bootstrap|$custodyWrapper|" +
    'ac7f36c7c1f99b7702062d1d44d0085569dc7809137516fe5dd1fb0610026d1c|bfecc05c52f9e01b32b69dc62efcf03014a1913eb5877083643670aa7479ba65|' +
    'fdbba140f1304bce8482c2be2bb91db609c8280626fb806286ac4fafc58c3084|14fce908220055e92a08a9bcfb8492849287187d39e53952048e01ed048a2c71|' +
    'adfedc6387679e58df4e87f867ae853e759f19b647040176ff83cc46774107fc|t|t'
if ((Invoke-InstalledPhysicalSQL $receiptProbe) -cne $expected) {
    throw 'The audited PostgreSQL identity, sealed prerequisite receipts, or idle binding and enrollment baseline did not match.'
}
$arguments = @{InstalledDark=$true; TargetDatabaseOid=$databaseOID; SystemIdentifier=$systemIdentifier; CustodyWrapperSHA256=$custodyWrapper}
$transaction = & $renderer @arguments
$readback = & $renderer @arguments -Readback
Assert-PhysicalSources
Assert-PhysicalPod
Assert-PhysicalWorkloads
if ($PreflightOnly) {
    Write-Output "Read-only physical release preflight passed on PostgreSQL $postgresUID, OID $databaseOID, system identifier $systemIdentifier. Wrapper $WrapperSHA256."
    return
}

$applyFailure = $null
try { Invoke-InstalledPhysicalSQL $transaction | Out-Null }
catch { $applyFailure = $_ }
Assert-PhysicalPod
$receipt = Invoke-InstalledPhysicalSQL $readback
if ($receipt -cnotmatch "^$WrapperSHA256\|[a-f0-9]{64}\|[a-f0-9]{64}$") {
    throw 'Exact physical install receipt could not be verified on a fresh read-only connection.'
}
Assert-PhysicalWorkloads
Assert-PhysicalVoiceIdle
Assert-PhysicalPod
if ($applyFailure) { Write-Output 'The apply returned an error. A fresh read-only connection verified the exact receipt.' }
Write-Output "Verified dark physical callback schema on PostgreSQL $postgresUID. Receipt $receipt. All actor roles remain sealed."
