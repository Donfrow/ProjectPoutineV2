[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$ns = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$ns,'--request-timeout=35s')
$name = 'recipient-inputs-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,10)
$metadata = @{name=$name;namespace=$ns;labels=@{'app.kubernetes.io/name'=$name;'projectpoutine.version'='v2'}}
$resources = 'deployment,statefulset,pod,pvc,service,configmap,secret,networkpolicy,serviceaccount,role,rolebinding'

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "Recipient publication qualification command failed ($($args[0]))." }
}
function Json($Value) { ConvertTo-Json -InputObject $Value -Depth 25 -Compress }
function Inventory { @(Kube get $resources --no-headers -o 'custom-columns=KIND:.kind,NAME:.metadata.name,UID:.metadata.uid' | Sort-Object) -join "`n" }
function Actor([string] $Name,[string[]] $Command,$Mounts) {
    @{name=$Name;image=$image;imagePullPolicy='Never';command=$Command;volumeMounts=$Mounts;
        securityContext=@{runAsNonRoot=$true;runAsUser=65532;runAsGroup=65532;readOnlyRootFilesystem=$true;
            allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}}}
}
function Remove-Scratch([string] $URI,[string] $Resource,[string] $UID) {
    if ($UID -cnotmatch '^[a-f0-9-]{36}$') { return }
    (Json @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$UID}}) | & $kubectl @scope delete --raw $URI -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "Could not clean the disposable $Resource by UID." }
    Kube wait --for=delete $Resource --timeout=40s | Out-Null
}
function Assert-InvalidBatch([string] $Script,[string] $Run) {
    $ErrorActionPreference = 'Continue'
    $result = @($Script | & $kubectl @scope exec -i $name -c publisher '--' /bin/sh -ec $Run 2>&1)
    if ($LASTEXITCODE -ne 1 -or $result.Count -ne 1 -or $result[0].ToString() -cne 'command terminated with exit code 1') {
        throw 'The changed recipient publication did not return the expected protected refusal.'
    }
}
if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $ns -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') { throw 'Expected the dedicated V2 context.' }
$voice = Kube get deployment voice-switch -o json | ConvertFrom-Json
$image = $voice.spec.template.spec.containers[0].image
if ($voice.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or $voice.status.readyReplicas -ne 1 -or
    $image -cnotmatch '^docker\.io/projectpoutine-v2/voice@sha256:[a-f0-9]{64}$') { throw 'Could not pin the local Voice image.' }
$before = Inventory
$policyUID = $null
$podUID = $null
try {
    $policy = @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=$metadata;
        spec=@{podSelector=@{matchLabels=$metadata.labels};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    $policyUID = (Json $policy) | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}'
    if ($LASTEXITCODE -ne 0 -or $policyUID -cnotmatch '^[a-f0-9-]{36}$') { throw 'Could not create the isolated publication policy.' }
    $init = @'
set -eu
umask 077
cd /station-prebridge-plans
for path in park-witness terminal transfer-secret receipt-pins park-proof; do mkdir "$path"; chmod 2750 "$path"; done
: > park-challenge
chmod 0400 park-challenge
for path in checkpoint.json eligibility.json transfer.json; do : > "$path"; chmod 0440 "$path"; done
'@
    $plans = @(@{name='plans';mountPath='/station-prebridge-plans'})
    $reader = @(
        @{name='plans';mountPath='/park-challenge';subPath='park-challenge';readOnly=$true},
        @{name='plans';mountPath='/checkpoint.json';subPath='checkpoint.json';readOnly=$true},
        @{name='plans';mountPath='/terminal';subPath='terminal';readOnly=$true}
    )
    $standby = @('/bin/sh','-ec','trap "exit 0" TERM INT; while :; do sleep 3600 & wait "$!"; done')
    $definition = @{apiVersion='v1';kind='Pod';metadata=$metadata;spec=@{
        automountServiceAccountToken=$false;enableServiceLinks=$false;restartPolicy='Never';activeDeadlineSeconds=90;
        terminationGracePeriodSeconds=3;securityContext=@{fsGroup=65532;seccompProfile=@{type='RuntimeDefault'}};
        nodeSelector=@{'kubernetes.io/hostname'="$context-server-0"};
        initContainers=@((Actor 'prepare' @('/bin/sh','-ec',$init.Replace([string][char]13,'')) $plans));
        containers=@((Actor 'publisher' $standby $plans),(Actor 'reader' $standby $reader));
        volumes=@(@{name='plans';emptyDir=@{medium='Memory';sizeLimit='1Mi'}})
    }}
    $podUID = (Json $definition) | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}'
    if ($LASTEXITCODE -ne 0 -or $podUID -cnotmatch '^[a-f0-9-]{36}$') { throw 'Could not create the isolated publication Pod.' }
    Kube wait --for=condition=Ready "pod/$name" --timeout=45s | Out-Null
    $inodes = @(Kube exec $name -c reader '--' stat -c '%i' /park-challenge /checkpoint.json) -join '|'
    $empty = 'test ! -s /park-challenge && test ! -s /checkpoint.json && test ! -e /terminal/scope.json'
    Kube exec $name -c reader '--' /bin/sh -ec $empty
    $generator = @'
const { createHash, randomBytes, randomUUID } = require('node:crypto');
const { prepareRecipientInputs, recipientScript } = require('./deploy/local/Publish-CallbackStationRecipientInputs.cjs');
const deadline = new Date(Date.now() + 45000);
const stamp = date => date.toISOString().replace(/0+Z$/, 'Z').replace('.Z', 'Z');
const [tenant, attempt, runtime, core, generation, recipient, observation, voicePod, challenge, request, readinessNonce] =
    Array.from({ length: 11 }, () => randomUUID());
const readinessProof = randomBytes(32).toString('hex');
const custodyPlan = JSON.stringify({ tenant, attempt, runtime, core, generation, recipient, deadline: stamp(deadline),
    captureUntil: stamp(new Date(deadline.getTime() + 20000)) });
const hex = value => createHash('sha256').update(value).digest('hex');
const batch = prepareRecipientInputs({ plan: { tenant, runtime, switchCore: core, adapterBoot: generation, observation, voicePod,
    tokenDigest: randomBytes(32).toString('hex') }, prior: { phase: 'recipient', recipient: { challenge, request, recipient,
    readinessNonce, readinessDigest: hex(Buffer.from(readinessProof, 'hex')) } },
    registration: { phase: 'recipient', outcome: 'registered', custodyPlan }, readinessProof,
    nativePublicKey: randomBytes(32).toString('hex') });
console.log(JSON.stringify({ validScript: recipientScript(batch), invalidScript: recipientScript({ ...batch, digest: 'f'.repeat(64) }),
    challengeDigest: hex(challenge), custodyDigest: hex(custodyPlan) }));
'@
    Push-Location -LiteralPath $root
    try {
        $batch = $generator | & node.exe - | ConvertFrom-Json
        if ($LASTEXITCODE -ne 0 -or !$batch.validScript -or !$batch.invalidScript) { throw 'Could not build a synthetic publication.' }
    } finally { Pop-Location }
    $run = 'tr -d \\015 | /bin/sh -se'
    Assert-InvalidBatch $batch.invalidScript $run
    Kube exec $name -c reader '--' /bin/sh -ec $empty
    foreach ($expected in @('published','replayed')) {
        $reply = $batch.validScript | & $kubectl @scope exec -i $name -c publisher '--' /bin/sh -ec $run
        if ($LASTEXITCODE -ne 0 -or $reply -cne $expected) { throw "Recipient publication did not return $expected." }
    }
    if ((@(Kube exec $name -c reader '--' stat -c '%i' /park-challenge /checkpoint.json) -join '|') -cne $inodes) {
        throw 'Publication replaced a pinned subPath inode.'
    }
    $actual = @(Kube exec $name -c reader '--' sha256sum /park-challenge /terminal/scope.json)
    if ($actual.Count -ne 2 -or $actual[0] -cnotlike "$($batch.challengeDigest) *" -or $actual[1] -cnotlike "$($batch.custodyDigest) *") {
        throw 'The exact registration bytes did not reach the independent reader.'
    }
    Assert-InvalidBatch $batch.invalidScript $run
    Write-Output 'Recipient publication preserved committed custody bytes and reader inodes, rejected altered digests, and returned exact replay.'
} finally {
    Remove-Scratch "/api/v1/namespaces/$ns/pods/$name" "pod/$name" $podUID
    Remove-Scratch "/apis/networking.k8s.io/v1/namespaces/$ns/networkpolicies/$name" "networkpolicy/$name" $policyUID
    $after = Inventory
    if ($after -cne $before) {
        $changes = Compare-Object ($before -split "`n") ($after -split "`n") | ForEach-Object { "$($_.SideIndicator) $($_.InputObject)" }
        throw "Protected V2 identities changed or disposable publication resources remain. $($changes -join ' | ')"
    }
    Write-Output 'Protected V2 identities matched and the publication scratch resources were removed by UID.'
}
