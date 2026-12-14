[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
. (Join-Path $root 'deploy/local/CallbackStationPreBridgeWorkerLayout.ps1')
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,
    '--request-timeout=30s')
$run = [Guid]::NewGuid().ToString('N').Substring(0,10)
$name = "station-prebridge-qa-$run"
$delivery = "callback-station-delivery-$run"
$labels = @{'app.kubernetes.io/name'=$name;'projectpoutine.version'='v2';'projectpoutine.qualification'='station-prebridge'}
$objects = [Collections.Generic.List[object]]::new()

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Exact pre-bridge V2 qualification command failed.' }
}

function New-ScratchObject([string] $Kind,[string] $Resource,$Fields) {
    $version = if ($Kind -ceq 'NetworkPolicy') { 'networking.k8s.io/v1' } else { 'v1' }
    $object = @{apiVersion=$version;kind=$Kind;metadata=@{namespace=$namespace;name=$Resource;labels=$labels}}
    foreach ($key in $Fields.Keys) { $object[$key] = $Fields[$key] }
    $uid = $object | ConvertTo-Json -Depth 60 -Compress | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}'
    if ($LASTEXITCODE -ne 0 -or $uid -cnotmatch '^[a-f0-9-]{36}$') { throw "Could not create disposable $Kind." }
    $objects.Add(@{kind=$Kind;name=$Resource;uid=$uid})
}

function Invoke-ScratchProbe([string] $Actor,[string] $Script) {
    $common = @'
set -eu
test ! -e /sources && test ! -e /prepare
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
mount_mode() {
    awk -v path="$1" -v mode="$2" '$5==path && $6~("^" mode "(,|$)") {found=1} END{exit !found}' /proc/self/mountinfo
}
private_dir() {
    test "$(stat -c '%u:%g:%a' "$1")" = "$2"
    mount_mode "$1" "$3"
}
private_file() {
    test -f "$1" && test ! -L "$1" && test -r "$1"
    test "$(stat -c '%u:%g:%a:%h' "$1")" = "65532:65532:$2:1"
}
private_tls() {
    private_dir "$1" 65532:65532:2750 ro
    for leaf in ca.crt tls.crt tls.key; do private_file "$1/$leaf" 440; done
}
spool_root() {
    test "$(stat -c '%u:%g' "$1")" = 0:65532
    test -g "$1"
    mount_mode "$1" "$2"
}
'@
    $probe = ($common + "`n" + $Script).Replace([string][char]13,'')
    $payload = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($probe))
    Kube exec $name -c $Actor '--' /bin/sh -ec "printf %s $payload | base64 -d | /bin/sh -se"
}

function Remove-ScratchObjects {
    $failed = @()
    for ($i=$objects.Count-1; $i -ge 0; $i--) {
        $item = $objects[$i]
        $base = switch ($item.kind) {
            'Pod' { "/api/v1/namespaces/$namespace/pods" }
            'Secret' { "/api/v1/namespaces/$namespace/secrets" }
            'NetworkPolicy' { "/apis/networking.k8s.io/v1/namespaces/$namespace/networkpolicies" }
        }
        @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$item.uid}} | ConvertTo-Json -Compress |
            & $kubectl @scope delete --raw "$base/$($item.name)" -f - | Out-Null
        if ($LASTEXITCODE -ne 0) { $failed += "$($item.kind)/$($item.name)"; continue }
        if ($item.kind -ceq 'Pod') {
            & $kubectl @scope wait --for=delete "pod/$($item.name)" --timeout=15s | Out-Null
            if ($LASTEXITCODE -ne 0) { $failed += "Pod/$($item.name)" }
        }
    }
    if ($failed.Count) { throw ('Disposable UID cleanup failed for ' + ($failed -join ', ')) }
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 qualification context.'
}
$before = Kube get deployment voice-switch -o json | ConvertFrom-Json
$podBefore = @((Kube get pods -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items)
if ($before.status.readyReplicas -ne 1 -or $before.status.observedGeneration -ne $before.metadata.generation -or
    $podBefore.Count -ne 1 -or $podBefore[0].metadata.deletionTimestamp) { throw 'Expected one Ready installed standby for readback.' }
$template = $before.spec.template
$normal = New-CallbackStationPreBridgeWorkerTemplate -Template $template -DeliveryCredentialScope $delivery `
    -CustodyClaim "callback-station-custody-$run" -RecipientEvidenceClaim "callback-station-recipient-evidence-$run" `
    -ParkProofClaim "callback-station-park-proof-$run"
$claims = @($normal.spec.volumes | Where-Object { $_.name -cin @('prebridge-custody-journal','prebridge-admission-evidence','prebridge-park-proof-journal') })
if ($claims.Count -ne 3 -or @($claims.persistentVolumeClaim.claimName | Select-Object -Unique).Count -ne 3) {
    throw 'The installed template did not require separate purpose-scoped journals.'
}
$drift = ConvertTo-Json -InputObject $template -Depth 45 -Compress | ConvertFrom-Json
$drift.spec.containers[3].volumeMounts[0].readOnly = $false
$rejected = $false
try { $null = New-CallbackStationPreBridgeWorkerTemplate -Template $drift -DeliveryCredentialScope $delivery -Qualification }
catch { $rejected = $_.Exception.Message -ceq 'Installed Station standby actor confinement changed.' }
if (!$rejected) { throw 'The renderer accepted altered base actor custody.' }
$candidate = New-CallbackStationPreBridgeWorkerTemplate -Template $template -DeliveryCredentialScope $delivery -Qualification
$spec = $candidate.spec
$pinInput = @{
    ca=(Kube get secret voice-ingress-server -o 'jsonpath={.data.ca\.crt}')
    leaf=(Kube get secret voice-ingress-server -o 'jsonpath={.data.tls\.crt}')
}
Push-Location -LiteralPath $root
try {
    $workers = ($pinInput | ConvertTo-Json -Compress) | & go.exe run ./cmd/callbackstationpki workers | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0) { throw 'The disposable baseline worker credentials failed.' }
    $physical = ($pinInput | ConvertTo-Json -Compress) | & go.exe run ./cmd/callbackstationpki delivery | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0 -or $physical.serverSha256 -cne $workers.serverSha256) { throw 'The disposable pre-bridge credentials failed.' }
} finally { Pop-Location }

try {
    New-ScratchObject 'NetworkPolicy' $name @{spec=@{podSelector=@{matchLabels=$labels};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    $identity = [ordered]@{
        "$delivery-recipient-checkpoint"=$physical.groups.recipient.identities.checkpoint.tls
        "$delivery-recipient-eligibility"=$physical.groups.recipient.identities.eligibility.tls
        "$delivery-recipient-custodywitness"=$physical.groups.recipient.identities.custodyWitness.tls
        "$delivery-recipient-physicaltransfer"=$physical.groups.recipient.identities.physicalTransfer.tls
        "$delivery-park-proof"=$physical.groups.park.identities.proof.tls
        "$name-claim"=$workers.claim.tls
        "$name-witness"=$workers.witness.tls
        "$name-browser"=$workers.browserAdapter.tls
    }
    foreach ($entry in $identity.GetEnumerator()) {
        if (@($entry.Value.PSObject.Properties).Count -ne 3) { throw 'Incomplete disposable TLS lane.' }
        New-ScratchObject 'Secret' $entry.Key @{immutable=$true;type='Opaque';data=$entry.Value}
    }
    function New-TestKey { [Guid]::NewGuid().ToString('N') + [Guid]::NewGuid().ToString('N') }
    New-ScratchObject 'Secret' "$name-native" @{immutable=$true;stringData=@{
        'station-qa-key'=(New-TestKey);'station-recipient-admission-key'=(New-TestKey)
    }}
    New-ScratchObject 'Secret' "$name-esl" @{immutable=$true;stringData=@{password=(New-TestKey)}}

    $spec.containers = @($spec.containers | Where-Object name -CNotIn @('voice-switch','voice-observer','voice-browser'))
    $spec.terminationGracePeriodSeconds = 1
    $spec.restartPolicy = 'Never'
    $spec | Add-Member -NotePropertyName activeDeadlineSeconds -NotePropertyValue 100 -Force
    $attached = @($spec.containers.volumeMounts.name) + @($spec.initContainers.volumeMounts.name)
    $spec.volumes = @($spec.volumes | Where-Object name -CIn $attached)
    $replace = @{
        'station-claim-tls-source'="$name-claim";'station-witness-tls-source'="$name-witness";
        'station-browser-tls-source'="$name-browser";'station-executor-key-source'="$name-native";
        'station-executor-esl-source'="$name-esl";'prebridge-native-source'="$name-native"
    }
    foreach ($volume in $spec.volumes | Where-Object secret) {
        if ($replace.ContainsKey($volume.name)) { $volume.secret.secretName = $replace[$volume.name] }
        if ($volume.secret.secretName -cnotin @($objects | Where-Object kind -CEQ 'Secret' | ForEach-Object name)) {
            throw 'The disposable spec selected a non-disposable Secret.'
        }
    }
    if (@($spec.volumes | Where-Object { !$_.emptyDir -and !$_.secret }).Count) { throw 'The disposable Pod selected installed storage.' }
    New-ScratchObject 'Pod' $name @{spec=$spec}
    Kube wait --for=condition=Ready "pod/$name" --timeout=25s | Out-Null
    $live = Kube get "pod/$name" -o json | ConvertFrom-Json
    if ($live.metadata.uid -cne $objects[$objects.Count-1].uid -or $live.spec.automountServiceAccountToken -ne $false -or
        @($live.status.initContainerStatuses | Where-Object { $_.state.terminated.reason -cne 'Completed' }).Count -or
        @($live.status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $template.spec.containers[0].image }).Count) {
        throw 'The disposable pod did not preserve its image and init identities.'
    }

    $checks = [ordered]@{
        'station-prebridge-plan-publisher' = @'
test "$(id -u):$(id -g)" = 65532:65532
mount_mode /station-prebridge-plans rw
test ! -e /station-relay-input && test ! -e /station-executor && test ! -e /station-custody-transfer
test ! -e /station-recipient-admission-auth && test ! -e /station-park-proof
test ! -e /station-physical-admission && test ! -e /station-terminal-custody
cd /station-prebridge-plans
for name in park-challenge checkpoint.json eligibility.json transfer.json admission.json; do
    test -f "$name" && test ! -s "$name"
done
chmod 0600 checkpoint.json
printf %s inert-probe > checkpoint.json
chmod 0440 checkpoint.json
'@
        'station-relay' = @'
test "$(id -u):$(id -g)" = 65532:65532
mount_mode /station-relay-input ro
mount_mode /station-relay-input/park-challenge ro
private_file /station-relay-input/park-challenge 400
test ! -s /station-relay-input/park-challenge
private_dir /station-park 65532:65532:2750 rw
private_dir /station-terminal-control 65533:65532:2750 ro
private_dir /station-terminal-plan 65532:65532:2750 ro
private_dir /station-custody-transfer-secret 65532:65532:2750 ro
private_dir /station-custody-transfer-ready 65532:65532:2750 rw
private_dir /station-physical-admission-handoff 65532:65532:2750 rw
spool_root /station-recipient-admission-evidence ro
mount_mode /station-recipient-admission-plan rw
test ! -e /station-recipient-admission-plan/input
test ! -e /station-custody-transfer && test ! -e /station-custody-proof && test ! -e /station-recipient-admission-auth
test ! -e /station-physical-admission && test ! -e /station-recipient-park-proof-tls
'@
        'station-witness' = @'
test "$(id -u):$(id -g)" = 65533:65533
private_dir /station-park 65532:65532:2750 ro
private_dir /station-park-witness 65532:65532:2750 ro
private_tls /station-park-proof
private_file /station-park-proof/scope.json 440
mount_mode /station-park-proof/scope.json ro
test "$(cat /station-park-proof/scope.json)" = inert-probe
test ! -e /station-recipient-eligibility && test ! -e /station-custody-proof && test ! -e /station-custody-transfer
'@
        'station-recipient-control' = @'
test "$(id -u):$(id -g)" = 65535:65535
private_tls /station-recipient-eligibility
private_file /station-recipient-eligibility/scope.json 440
mount_mode /station-recipient-eligibility/scope.json ro
test ! -s /station-recipient-eligibility/scope.json
test ! -e /station-park-proof && test ! -e /station-custody-proof && test ! -e /station-custody-transfer
'@
        'station-terminal-writer' = @'
test "$(id -u):$(id -g)" = 65533:65533
private_dir /station-terminal-control 65533:65532:2750 rw
private_dir /station-terminal-custody 65533:65532:700 rw
private_dir /station-terminal-plan 65532:65532:2750 ro
test ! -e /station-terminal-plan/scope.json && test ! -e /station-terminal-custody/custody.json
test ! -e /station-custody-proof && test ! -e /station-custody-transfer-secret
'@
        'station-terminal-inspect' = @'
test "$(id -u):$(id -g)" = 65533:65533
private_dir /station-terminal-custody 65533:65532:700 ro
test ! -e /station-terminal-control && test ! -e /station-custody-proof
'@
        'station-terminal-proof' = @'
test "$(id -u):$(id -g)" = 65536:65536
private_tls /station-custody-proof
private_dir /station-terminal-plan 65532:65532:2750 ro
private_dir /station-terminal-report 65532:65532:2750 ro
test ! -e /station-terminal-control && test ! -e /station-terminal-custody && test ! -e /station-custody-transfer-secret
'@
        'station-physical-transfer' = @'
test "$(id -u):$(id -g)" = 65537:65537
test "$V2_CALLBACK_PHYSICAL_RECIPIENT_REGISTRATION_GATE" = required
private_tls /station-custody-transfer
private_file /station-custody-transfer/scope.json 440
mount_mode /station-custody-transfer/scope.json ro
test ! -s /station-custody-transfer/scope.json
private_dir /station-custody-transfer-ready 65532:65532:2750 ro
test ! -e /station-custody-transfer-secret && test ! -e /station-physical-admission
'@
        'station-physical-admission' = @'
test "$(id -u):$(id -g)" = 65538:65538
private_dir /station-physical-admission 65532:65532:2750 ro
private_file /station-physical-admission/station-key 440
private_file /station-physical-admission/esl-password 440
private_file /station-physical-admission/scope.json 440
mount_mode /station-physical-admission/scope.json ro
test ! -s /station-physical-admission/scope.json
private_dir /station-physical-admission-handoff 65532:65532:2750 ro
test ! -e /station-recipient-admission-auth && test ! -e /station-custody-transfer
'@
        'station-recipient-broker' = @'
test "$(id -u):$(id -g)" = 65539:65532
private_dir /station-recipient-admission-auth/input 65532:65532:2750 ro
private_file /station-recipient-admission-auth/input/admission-key 440
private_file /station-recipient-admission-auth/input/esl-password 440
spool_root /station-recipient-admission rw
spool_root /station-recipient-admission-evidence rw
mount_mode /station-recipient-admission-plan ro
test ! -e /station-recipient-admission-plan/input && test ! -e /station-physical-admission
'@
        'station-recipient-reader' = @'
test "$(id -u):$(id -g)" = 65534:65532
mount_mode /station-recipient-admission-plan ro
spool_root /station-recipient-admission ro
test ! -e /station-recipient-admission-plan/input && test ! -e /station-recipient-admission-auth
test ! -e /station-recipient-admission-evidence && test ! -e /station-physical-admission
'@
        'station-park-proof-reporter' = @'
test "$(id -u):$(id -g)" = 65540:65532
private_tls /station-recipient-park-proof-tls/input
private_dir /station-recipient-park-proof-plan/input 65532:65532:2750 ro
private_dir /station-recipient-park-proof 65532:65532:2750 ro
spool_root /station-recipient-park-proof-spool rw
test ! -e /station-recipient-park-proof-plan/input/scope.json
test ! -e /station-physical-admission && test ! -e /station-custody-transfer
'@
    }
    foreach ($entry in $checks.GetEnumerator()) { Invoke-ScratchProbe $entry.Key $entry.Value | Out-Null }
    $address = ($template.spec.containers[0].env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_INGRESS').value.Split(':')[0]
    $connect = 'if timeout 3 /bin/bash -c ''exec 3<>/dev/tcp/$1/9443'' sh "$1" >/dev/null 2>&1; then echo reachable; else echo blocked; fi'
    if ((Kube exec $podBefore[0].metadata.name -c voice-observer '--' /bin/sh -ec $connect sh $address) -cne 'reachable' -or
        (Kube exec $name -c station-physical-transfer '--' /bin/sh -ec $connect sh $address) -cne 'blocked') {
        throw 'The disposable transfer worker could reach the installed receiver or its control was unavailable.'
    }
    Write-Output 'PASS pre-bridge isolated actor UIDs, narrow mounts, separate journals, read-only scope publication and deny-all network.'
} finally {
    Remove-ScratchObjects
}
$after = Kube get deployment voice-switch -o json | ConvertFrom-Json
$podAfter = @((Kube get pods -l app.kubernetes.io/name=voice-switch -o json | ConvertFrom-Json).items)
if ($after.metadata.uid -cne $before.metadata.uid -or $after.metadata.resourceVersion -cne $before.metadata.resourceVersion -or
    $podAfter.Count -ne 1 -or $podAfter[0].metadata.uid -cne $podBefore[0].metadata.uid -or
    (Kube get 'pod,secret,networkpolicy' -l "app.kubernetes.io/name=$name" -o name)) {
    throw 'Installed standby identity changed or qualification objects remain.'
}
Write-Output 'The original installed Voice deployment and pod were preserved. All qualification resources were removed by UID.'
