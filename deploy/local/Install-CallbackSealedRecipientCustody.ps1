[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $RecipientSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $CustodySHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9-]{36}$')][string] $ExpectedPostgresUID,
    [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{0,9}$')][string] $ExpectedDatabaseOID,
    [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{9,19}$')][string] $ExpectedSystemIdentifier
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
. (Join-Path $PSScriptRoot 'CallbackSealedRecipientCustodyTransaction.ps1')
$stream = Get-SealedRecipientCustodyTransaction -Root $root -Database poutine_v2 -DatabaseOID $ExpectedDatabaseOID `
    -SystemIdentifier $ExpectedSystemIdentifier -WrapperSHA256 $WrapperSHA256 -RecipientSHA256 $RecipientSHA256 -CustodySHA256 $CustodySHA256
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=35s')
$platform = 'docker.io/projectpoutine-v2/platform@sha256:b253efe185686afc2e54d0f8e1fad13ed1b7805e263f72b4e8f8056915c46a2e'
$voice = @(
    'docker.io/projectpoutine-v2/voice@sha256:fe12e2d6772e2b14a193219e342e5d00b681e2c26904e1ec7842dfabbb12e36a')

function Invoke-SealedRecipientCustodyKube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped local V2 Kubernetes command failed.' }
}

function Assert-SealedRecipientCustodyPostgres {
    $identity = Invoke-SealedRecipientCustodyKube get pod postgres-0 -o 'jsonpath={.metadata.uid}/{.metadata.ownerReferences[0].kind}/{.metadata.ownerReferences[0].name}'
    if ($identity -cne "$ExpectedPostgresUID/StatefulSet/postgres") { throw 'The audited installed PostgreSQL pod changed.' }
}

if ((Invoke-SealedRecipientCustodyKube config current-context) -cne $context -or
    (Invoke-SealedRecipientCustodyKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Invoke-SealedRecipientCustodyKube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 Kubernetes context.'
}
Assert-SealedRecipientCustodyPostgres
foreach ($name in @('platform-system','platform-tenant','voice-switch')) {
    $deployment = (Invoke-SealedRecipientCustodyKube get deployment $name -o json) | ConvertFrom-Json
    $containers = @($deployment.spec.template.spec.containers)
    $expectedCount = if ($name -ceq 'voice-switch') { 3 } else { 1 }
    $allowedPins = if ($name -ceq 'voice-switch') { $voice } else { @($platform) }
    if ($deployment.status.readyReplicas -ne 1 -or $containers.Count -ne $expectedCount -or
        @($containers.image | Select-Object -Unique).Count -ne 1 -or $containers[0].image -cnotin $allowedPins -or
        @($containers.env | Where-Object name -cmatch '^(V2_CALLBACK_|VOICE_CALLBACK_)').Count) {
        throw "Installed $name is outside the reviewed default-off baseline."
    }
}
$route = Invoke-SealedRecipientCustodyKube get configmap voice-route-config --ignore-not-found -o json
if ($route -and ($route | ConvertFrom-Json).data.generation) { throw 'The installed voice route must be disabled.' }
$state = (Invoke-SealedRecipientCustodyKube exec deployment/voice-switch -c voice-observer '--' /opt/freeswitch/bin/voicewatch delivery-status) | ConvertFrom-Json
if ($state.enabled -or $state.mediaEnabled -or $state.observing -or $state.pending -ne 0 -or
    (Invoke-SealedRecipientCustodyKube exec deployment/voice-switch -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch) -notcontains '0 total.') {
    throw 'The installed voice observer and switch must be drained.'
}
Assert-SealedRecipientCustodyPostgres
$stream | & $kubectl @scope exec -i postgres-0 '--' psql -Xq -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -ne 0) { throw 'Sealed recipient custody was not acknowledged. Inspect the exact receipt and catalog before retrying.' }
Assert-SealedRecipientCustodyPostgres
$readback = Get-SealedRecipientCustodyReadback $stream
$receipt = $readback | & $kubectl @scope exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -ne 0 -or $receipt -cne "$WrapperSHA256|$RecipientSHA256|$CustodySHA256") {
    throw 'A fresh connection did not verify the exact sealed recipient custody catalog and receipt.'
}
Assert-SealedRecipientCustodyPostgres
Write-Output "Installed sealed recipient custody authority on PostgreSQL $ExpectedPostgresUID. Wrapper $WrapperSHA256 recipient $RecipientSHA256 custody $CustodySHA256. All callback actors remain sealed."
