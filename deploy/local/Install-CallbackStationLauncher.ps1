[CmdletBinding()]
param(
    [switch] $Readback,
    [switch] $Qualification,
    [switch] $Preview,
    [ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $ReplacementScope,
    [ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $TenantId,
    [ValidatePattern('\A(?-i:(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $ExpectedLauncherUID
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationLiveVoicePin.ps1')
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
        $fields = (Kube get $resource -o 'jsonpath={.metadata.uid}|{.metadata.resourceVersion}|{.metadata.deletionTimestamp}') -split '\|'
        if ($fields.Count -ne 3 -or $fields[0] -cnotmatch '^[a-f0-9-]{36}$' -or $fields[1] -cnotmatch '^[0-9]+$' -or $fields[2]) {
            throw 'The original launcher resource identity could not be preserved.'
        }
        $fields[0]
    }
    $stamp -join '|'
}

function Read-ReplacementTenantState {
    if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne 'e2a52b82-dee8-4499-8cd1-2c998b459b7d') {
        throw 'The replacement launcher requires the exact installed local database pod.'
    }
    $query = @"
BEGIN READ ONLY;
SELECT CASE
 WHEN (SELECT system_identifier::text FROM pg_control_system())<>'7714077369538420775'
   OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384 THEN 'wrong-database'
 WHEN NOT EXISTS (SELECT FROM v2_identity.tenants WHERE id='$TenantId') THEN 'awaiting-tenant'
 WHEN NOT EXISTS (SELECT FROM v2_identity.tenants WHERE id='$TenantId' AND slug ~ '^callback332-$ReplacementScope[0-9a-f]{10}$')
   OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE tenant_id='$TenantId')
   OR EXISTS (SELECT FROM v2_voice.callback_local_station_operator_plans WHERE tenant_id='$TenantId') THEN 'wrong-tenant'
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
$diagnosticSuccessor = ($ReplacementScope -ceq $stationDiagnosticImages.subsequentReplacement -and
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
if (($Readback -or $ReplacementScope) -and $voice.spec.template.spec.containers[0].image -ceq $predecessorVoiceImage) {
    $physicalPods = @((Kube get pods -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items)
    if ($physicalPods.Count -ne 1 -or $voice.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or
        $voice.status.observedGeneration -ne $voice.metadata.generation -or
        $physicalPods[0].metadata.annotations.'projectpoutine.station-physical-rollout' -cne
            $voice.spec.template.metadata.annotations.'projectpoutine.station-physical-rollout') {
        throw 'The installed physical Station Voice rollout changed.'
    }
    $voicePin = Get-CallbackStationLiveVoicePin $physicalPods[0]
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
            $pins.data.'client-leaf.sha256' -ceq (Kube get configmap $originalName -o 'jsonpath={.data.client-leaf\.sha256}')) {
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
    [pscustomobject]@{action='preview';name=$name;scope=$ReplacementScope;tenant=$TenantId;tenantState=$tenantState;
        originalLauncherUID=$original.Split('|')[0];voiceImage=$voicePin}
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
