[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$ns = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$ns,'--request-timeout=35s')
$name = 'completion-input-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,10)
$metadata = @{name=$name;namespace=$ns;labels=@{'app.kubernetes.io/name'=$name;'projectpoutine.version'='v2'}}
$image = 'docker.io/projectpoutine-v2/voice@sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481'
$resources = 'deployment,statefulset,pod,pvc,service,configmap,secret,networkpolicy,serviceaccount,role,rolebinding'
$report = '/station-physical-terminal-pair-plan/input'
$audit = '/station-physical-terminal-pair-audit/input'

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "Completion publication QA command failed ($($args[0]))." }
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
    if ($LASTEXITCODE -ne 0) { throw "Could not clean disposable $Resource by UID." }
    Kube wait --for=delete $Resource --timeout=40s | Out-Null
}
function Publish-Scratch([string] $Script,[string] $Outcome) {
    $ErrorActionPreference = 'Continue'
    $result = @($Script | & $kubectl @scope exec -i $name -c station-completion-plan-publisher '--' /bin/sh -ec 'tr -d \\015 | /bin/sh -se' 2>&1)
    if ($Outcome -ceq 'denied') {
        if ($LASTEXITCODE -ne 1 -or $result.Count -ne 1 -or $result[0].ToString() -cne 'command terminated with exit code 1') {
            throw 'Expected the exact protected terminal publication refusal.'
        }
    } elseif ($LASTEXITCODE -ne 0 -or $result.Count -ne 1 -or $result[0] -cne $Outcome) {
        throw "Expected $Outcome from terminal publication. $($result -join ' ')"
    }
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $ns -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') { throw 'Expected the dedicated V2 context.' }
$before = Inventory
$policyUID = $null
$podUID = $null
try {
    $policy = @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=$metadata;
        spec=@{podSelector=@{matchLabels=$metadata.labels};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    $policyUID = (Json $policy) | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}'
    if ($LASTEXITCODE -ne 0 -or $policyUID -cnotmatch '^[a-f0-9-]{36}$') { throw 'Could not create the disposable completion policy.' }
    $init = @'
set -eu
mkdir /report/input /audit/input
chmod 2750 /report/input /audit/input
'@
    $standby = @('/bin/sh','-ec','trap "exit 0" TERM INT; while :; do sleep 3600 & wait "$!"; done')
    $planMounts = @(@{name='report';mountPath=$report;subPath='input'},@{name='audit';mountPath=$audit;subPath='input'})
    $readerMounts = @($planMounts | ForEach-Object { @{name=$_.name;mountPath=$_.mountPath;subPath='input';readOnly=$true} })
    $definition = @{apiVersion='v1';kind='Pod';metadata=$metadata;spec=@{
        automountServiceAccountToken=$false;enableServiceLinks=$false;restartPolicy='Never';activeDeadlineSeconds=90;
        terminationGracePeriodSeconds=3;securityContext=@{fsGroup=65532;seccompProfile=@{type='RuntimeDefault'}};
        nodeSelector=@{'kubernetes.io/hostname'="$context-server-0"};
        initContainers=@((Actor 'prepare' @('/bin/sh','-ec',$init.Replace([string][char]13,'')) @(
            @{name='report';mountPath='/report'},@{name='audit';mountPath='/audit'})));
        containers=@((Actor 'station-completion-plan-publisher' $standby $planMounts),(Actor 'proof-reader' $standby $readerMounts));
        volumes=@(@{name='report';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},@{name='audit';emptyDir=@{medium='Memory';sizeLimit='1Mi'}})
    }}
    $podUID = (Json $definition) | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}'
    if ($LASTEXITCODE -ne 0 -or $podUID -cnotmatch '^[a-f0-9-]{36}$') { throw 'Could not create the isolated completion publication Pod.' }
    Kube wait --for=condition=Ready "pod/$name" --timeout=45s | Out-Null
    $ready = Kube get pod $name -o json | ConvertFrom-Json
    if ($ready.metadata.uid -cne $podUID -or @($ready.status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $image }).Count) {
        throw 'The protected completion publication candidate did not become Ready.'
    }
    $generator = @'
const { createHash } = require('node:crypto');
const { terminalInputScript } = require('./deploy/local/Publish-CallbackStationCompletionInputs.cjs');
const reporterScope = '{"pickup":{"revision":9007199254740993},"captureUntil":"2026-12-13T19:58:12.123456Z"}';
const writerAudit = '{"bridge":{"bridgeSequence":9223372036854775807,"commitAt":"2026-12-13T19:57:52.123456Z"}}';
const batch = { reporterScope, writerAudit };
const cutoff = Date.now() + 45000;
const hash = body => createHash('sha256').update(body).digest('hex');
const staged = Buffer.from(reporterScope).toString('base64');
console.log(JSON.stringify({ exact: terminalInputScript(batch, cutoff),
    changed: terminalInputScript({ ...batch, reporterScope: reporterScope.replace('9007199254740993','9007199254740994') }, cutoff),
    expired: terminalInputScript(batch, Date.now() - 1), staged, reportDigest: hash(reporterScope), auditDigest: hash(writerAudit) }));
'@
    Push-Location -LiteralPath $root
    try {
        $batch = $generator | & node.exe - | ConvertFrom-Json
        if ($LASTEXITCODE -ne 0 -or !$batch.exact -or !$batch.changed -or !$batch.expired) { throw 'Could not generate the isolated publication batches.' }
    } finally { Pop-Location }
    Publish-Scratch $batch.expired 'denied'
    $stage = "umask 077; test ! -e $report/scope.json && test ! -e $audit/pickup.json; printf %s $($batch.staged) | base64 -d > $report/scope.json; chmod 0440 $report/scope.json"
    Kube exec $name -c station-completion-plan-publisher '--' /bin/sh -ec $stage
    Publish-Scratch $batch.changed 'denied'
    Kube exec $name -c proof-reader '--' /bin/sh -ec "test ! -e $audit/pickup.json"
    Publish-Scratch $batch.exact 'replayed'
    Publish-Scratch $batch.exact 'replayed'
    Publish-Scratch $batch.changed 'denied'
    $received = @(Kube exec $name -c proof-reader '--' sha256sum "$report/scope.json" "$audit/pickup.json")
    if ($received.Count -ne 2 -or $received[0] -cnotlike "$($batch.reportDigest) *" -or $received[1] -cnotlike "$($batch.auditDigest) *") {
        throw 'A read-only worker saw changed terminal evidence after recovery.'
    }
    Kube exec $name -c station-completion-plan-publisher '--' rm -- "$report/scope.json" "$audit/pickup.json"
    Publish-Scratch $batch.exact 'published'
    Publish-Scratch $batch.exact 'replayed'
    Write-Output 'Completion publication preserved exact wire bytes and recovered a staged reporter-only file. Expired and changed batches were denied.'
} finally {
    Remove-Scratch "/api/v1/namespaces/$ns/pods/$name" "pod/$name" $podUID
    Remove-Scratch "/apis/networking.k8s.io/v1/namespaces/$ns/networkpolicies/$name" "networkpolicy/$name" $policyUID
    $after = Inventory
    if ($after -cne $before) {
        $changes = Compare-Object ($before -split "`n") ($after -split "`n") | ForEach-Object { "$($_.SideIndicator) $($_.InputObject)" }
        throw "Protected V2 identities changed or disposable completion publisher resources remain. $($changes -join ' | ')"
    }
    Write-Output 'Protected V2 identities matched and the completion publication scratch resources were removed by UID.'
}
