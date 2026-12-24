[CmdletBinding()]
param(
    [switch] $Install,
    [switch] $LibraryOnly,
    [ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $Scope,
    [ValidatePattern('\A(?-i:callback-station-delivery-[a-f0-9]{10})\z')][string] $DeliveryCredentialScope = 'callback-station-delivery-db7cb79948'
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationPhysicalWorkerLayout.ps1')
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$node = "$context-server-0"
$kubeScope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=35s')
$deploymentUID = '4a0a8333-d8c8-4ca5-8475-36fb6679e559'
$originalImage = 'docker.io/projectpoutine-v2/voice@sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec'
$candidateImage = 'docker.io/projectpoutine-v2/voice@sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481'
$standbyNames = 'voice-switch|voice-observer|voice-browser|station-relay|station-witness|station-browser-adapter'
$tenant = 'f5bbc6f9-e004-477e-8953-0788632f00cc'
$queue = '8583d7d5-420e-4197-bc1e-b9dedc099f26'
$binding = '1a53a236-fce9-4d4c-a41f-c4651cf9450d'
$postgresUID = 'e2a52b82-dee8-4499-8cd1-2c998b459b7d'
$rolloutLabel = 'projectpoutine.station-physical-rollout'
if (!$Scope) { $Scope = $DeliveryCredentialScope.Substring($DeliveryCredentialScope.Length-10) }
$credentialLabels = @{'projectpoutine.version'='v2';'projectpoutine.callback-tenant'=$tenant}
$claims = [ordered]@{
    CustodyClaim="callback-station-custody-$Scope";RecipientEvidenceClaim="callback-station-recipient-evidence-$Scope"
    ParkProofClaim="callback-station-park-proof-$Scope";EndSpoolClaim="callback-station-end-spool-$Scope"
    TerminalSpoolClaim="callback-station-terminal-spool-$Scope";BridgeSpoolClaim="callback-station-bridge-spool-$Scope"
    ConnectedSpoolClaim="callback-station-connected-spool-$Scope"
}
$claimPurposes = @{CustodyClaim='custody';RecipientEvidenceClaim='recipient-evidence';ParkProofClaim='park-proof';EndSpoolClaim='native-end';
    TerminalSpoolClaim='terminal-pair';BridgeSpoolClaim='bridge';ConnectedSpoolClaim='connected'}
$pinMap = "callback-station-completion-pin-$Scope"
$pickupMap = "callback-station-pickup-sources-$Scope"
$signer = "callback-station-connected-signer-$Scope"

function Kube {
    & $kubectl @kubeScope @args
    if ($LASTEXITCODE -ne 0) { throw "Exact V2 physical worker Kubernetes command failed ($($args[0]))." }
}
function Json($Value) { ConvertTo-Json -InputObject $Value -Depth 60 -Compress }
function Same($Left,$Right) { (Json $Left) -ceq (Json $Right) }
function Literal($Container,[string] $Name) {
    $entry = @($Container.env | Where-Object name -CEQ $Name)
    if ($entry.Count -ne 1 -or !$entry[0].value -or $entry[0].valueFrom) { throw "Missing exact Platform or Voice setting $Name." }
    $entry[0].value
}
function Get-Target {
    $target = Kube get deployment voice-switch -o json | ConvertFrom-Json
    if ($target.metadata.uid -cne $deploymentUID -or $target.metadata.namespace -cne $namespace -or
        $target.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $target.spec.strategy.type -cne 'Recreate' -or $target.spec.replicas -ne 1) {
        throw 'The exact V2 Voice deployment identity changed.'
    }
    $target
}
function Get-ControlledPod($Deployment,[string] $App,[string] $Names,[string] $Image) {
    $pods = @((Kube get pod -l "app.kubernetes.io/name=$App" -o json | ConvertFrom-Json).items)
    if ($Deployment.status.observedGeneration -ne $Deployment.metadata.generation -or $Deployment.status.readyReplicas -ne 1 -or
        $pods.Count -ne 1 -or $pods[0].metadata.deletionTimestamp -or $pods[0].spec.nodeName -cne $node -or
        ($pods[0].spec.containers.name -join '|') -cne $Names -or
        @($pods[0].status.containerStatuses).Count -ne $pods[0].spec.containers.Count -or
        @($pods[0].status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $Image }).Count) {
        throw "The exact $App processes are not Ready on the pinned V2 node."
    }
    $pod = $pods[0]
    $owner = @($pod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    if ($owner.Count -ne 1) { throw "The $App pod lost its controller." }
    $replica = Kube get replicaset $owner[0].name -o json | ConvertFrom-Json
    if ($replica.metadata.uid -cne $owner[0].uid -or
        @($replica.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $Deployment.metadata.uid }).Count -ne 1) {
        throw "The $App pod is outside the expected Deployment lineage."
    }
    $pod
}
function Assert-VoiceInit($Pod,$Template,[string] $Image) {
    if (($Pod.status.initContainerStatuses.name -join '|') -cne ($Template.spec.initContainers.name -join '|') -or
        @($Pod.status.initContainerStatuses | Where-Object {
            !$_.state.terminated -or $_.state.terminated.exitCode -ne 0 -or $_.imageID -cne $Image
        }).Count) { throw 'Voice initialization did not pass on the expected image.' }
}
function Assert-Idle($Pod) {
    $native = Kube exec $Pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    $delivery = Kube exec $Pod.metadata.name -c voice-observer '--' /opt/freeswitch/bin/voicewatch delivery-status | ConvertFrom-Json
    $observed = Kube exec $Pod.metadata.name -c voice-observer '--' /opt/freeswitch/bin/voicewatch snapshot | ConvertFrom-Json
    if (@($native | Where-Object { $_ -cmatch '^\s*0 total\.\s*$' }).Count -ne 1 -or $delivery.pending -ne 0 -or
        @($observed.observations | Where-Object state -CEQ 'open').Count -or
        @([Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners() | Where-Object Port -EQ 28572).Count) {
        throw 'Installed Voice has a native channel, pending delivery, open observation, or active Browser forward.'
    }
    $empty = 'test ! -e /station-executor/provision.json && test ! -e /station-sip-plan/browser.json && test ! -s /station-witness-provision/scope.json'
    Kube exec $Pod.metadata.name -c voice-switch '--' /bin/sh -ec $empty | Out-Null
    Assert-IdleAuthority
}
function Assert-IdleAuthority {
    if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUID) { throw 'The V2 database Pod identity changed.' }
    $query = @"
BEGIN READ ONLY;
SELECT (SELECT system_identifier::text FROM pg_control_system())='7714077369538420775'
 AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
 AND (SELECT count(*) FROM v2_voice.bindings WHERE enabled)=1
 AND EXISTS (SELECT FROM v2_voice.bindings b JOIN v2_identity.tenants t ON t.id=b.tenant_id
   WHERE b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers
   AND b.local_callback_reservations AND t.slug ~ '^callback332-[0-9a-f]{20}$'
   AND (b.tenant_id,b.queue_id,b.generation)=('$tenant','$queue','$binding'))
 AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
 AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
 AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until > clock_timestamp());
ROLLBACK;
"@
    if ((Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $query) -cne 't') {
        throw 'The expected local binding or idle callback authority could not be verified.'
    }
}
function Read-Cert([string] $Pem) {
    $match = [regex]::Match($Pem,'\A-----BEGIN CERTIFICATE-----\s+([A-Za-z0-9+/=\s]+?)\s+-----END CERTIFICATE-----\s*\z')
    if (!$match.Success) { throw 'The published public credential is not one PEM certificate.' }
    [Security.Cryptography.X509Certificates.X509Certificate2]::new([Convert]::FromBase64String($match.Groups[1].Value))
}
function Cert-SHA($Cert) {
    $sha = [Security.Cryptography.SHA256]::Create()
    try { ([BitConverter]::ToString($sha.ComputeHash($Cert.RawData))).Replace('-','').ToLowerInvariant() }
    finally { $sha.Dispose() }
}
function Read-Trust($Platform,$Live) {
    $settings = [ordered]@{
        'recipient-checkpoint'=@('recipient','callback-station-park-witness','RECIPIENT_ACTIVATION_CHECKPOINT')
        'recipient-eligibility'=@('recipient','callback-recipient-eligibility','RECIPIENT_ACTIVATION_ELIGIBILITY')
        'recipient-custodywitness'=@('recipient','callback-physical-terminal-custody','RECIPIENT_ACTIVATION_CUSTODY_WITNESS')
        'recipient-physicaltransfer'=@('recipient','callback-physical-recipient-transfer','RECIPIENT_ACTIVATION_PHYSICAL_TRANSFER')
        'delivery-bridge'=@('delivery','callback-physical-bridge-grant','PHYSICAL_DELIVERY_BRIDGE')
        'delivery-native'=@('delivery','callback-physical-pickup-native','PHYSICAL_DELIVERY_NATIVE')
        'delivery-station'=@('delivery','callback-physical-pickup-station-media','PHYSICAL_DELIVERY_STATION')
        'delivery-recipient'=@('delivery','callback-physical-pickup-recipient-media','PHYSICAL_DELIVERY_RECIPIENT')
        'delivery-project'=@('delivery','callback-physical-pickup-project','PHYSICAL_DELIVERY_PROJECT')
        'park-proof'=@('park','callback-physical-recipient-park-proof','PHYSICAL_PARK')
        'connected-broker'=@('connected','callback-physical-connected-broker','CONNECTED_ACTIVATION_BROKER')
        'end-worker'=@('end','callback-physical-end-executor','')
        'terminal-reporter'=@('terminal','callback-physical-terminal-reporter','PHYSICAL_TERMINAL_REPORT')
        'terminal-projector'=@('terminal','callback-physical-terminal-wrap','PHYSICAL_TERMINAL_WRAP')
    }
    $roots = Kube get configmap $DeliveryCredentialScope -o json | ConvertFrom-Json
    if (!$roots.immutable -or $roots.metadata.labels.'projectpoutine.callback-tenant' -cne $tenant -or
        $roots.metadata.labels.'projectpoutine.version' -cne 'v2') { throw 'The delivery client trust roots are outside the immutable tenant scope.' }
    $mounts = @($Platform.volumeMounts | Where-Object mountPath -CEQ '/callback-station-delivery-tls')
    $liveMounts = @($Live.volumeMounts | Where-Object mountPath -CEQ '/callback-station-delivery-tls')
    if ($mounts.Count -ne 1 -or $liveMounts.Count -ne 1 -or $mounts[0].name -cne $DeliveryCredentialScope -or
        !$mounts[0].readOnly -or $mounts[0].subPath -or $mounts[0].subPathExpr -or !(Same $mounts[0] $liveMounts[0])) {
        throw 'Platform lost the exact read-only delivery trust mount.'
    }
    $caSettings = @{recipient='RECIPIENT_ACTIVATION_CA';delivery='PHYSICAL_DELIVERY_CA';park='PHYSICAL_PARK_CA';
        connected='CONNECTED_ACTIVATION_BROKER_CA';end='PHYSICAL_END_CLIENT_CA';terminal='PHYSICAL_TERMINAL_CLIENT_CA'}
    foreach ($group in $caSettings.Keys) {
        $setting = 'V2_CALLBACK_' + $caSettings[$group]
        foreach ($actor in @($Platform,$Live)) {
            if ((Literal $actor $setting) -cne "/callback-station-delivery-tls/$group.crt") { throw "Platform $group delivery trust changed." }
        }
    }
    $ingressCa = Kube get secret voice-ingress-server -o 'jsonpath={.data.ca\.crt}'
    $unique = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    $leafIdentities = [ordered]@{roots=$roots.metadata.uid}
    foreach ($purpose in $settings.Keys) {
        $secret = "$DeliveryCredentialScope-$purpose"
        $fields = (Kube get secret $secret -o 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.version}|{.metadata.labels.projectpoutine\.callback-tenant}|{.data.ca\.crt}|{.data.tls\.crt}') -split '\|',6
        # Require the private key by name without retrieving private key bytes.
        $keys = Kube get secret $secret -o 'go-template={{range $k,$v := .data}}{{if $v}}{{$k}} {{end}}{{end}}'
        if ($fields.Count -ne 6 -or $fields[0] -cnotmatch '^[a-f0-9-]{36}$' -or
            ($fields[1..3] -join '|') -cne "true|v2|$tenant" -or !$ingressCa -or $fields[4] -cne $ingressCa -or
            ((($keys.Trim() -split ' ') | Sort-Object) -join '|') -cne 'ca.crt|tls.crt|tls.key') {
            throw "Delivery credential $purpose is outside its immutable tenant and ingress scope."
        }
        $group,$clientName,$setting = $settings[$purpose]
        $leaf = $null
        $issuer = $null
        $chain = [Security.Cryptography.X509Certificates.X509Chain]::new()
        try {
            $leaf = Read-Cert ([Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($fields[5])))
            $issuer = Read-Cert $roots.data."$group.crt"
            $dns = "$clientName.projectpoutine-v2.internal"
            $pin = Cert-SHA $leaf
            [void]$chain.ChainPolicy.ExtraStore.Add($issuer)
            $chain.ChainPolicy.VerificationFlags = 'AllowUnknownCertificateAuthority'
            $chain.ChainPolicy.RevocationMode = 'NoCheck'
            [void]$chain.ChainPolicy.ApplicationPolicy.Add([Security.Cryptography.Oid]::new('1.3.6.1.5.5.7.3.2'))
            if ($leaf.Subject -cne "CN=$dns" -or $leaf.GetNameInfo('DnsName',$false) -cne $dns -or
                !$chain.Build($leaf) -or $chain.ChainElements.Count -ne 2 -or
                $chain.ChainElements[1].Certificate.Thumbprint -cne $issuer.Thumbprint -or !$unique.Add($pin)) {
                throw "Delivery credential $purpose failed its exact role and chain verification."
            }
            if ($setting) {
                $name = "V2_CALLBACK_${setting}_LEAF_SHA256"
                if ((Literal $Platform $name) -cne $pin -or (Literal $Live $name) -cne $pin) { throw "Platform mismatched the $purpose certificate pin." }
            }
            $leafIdentities[$purpose] = "$($fields[0])|$pin"
        } finally {
            $chain.Dispose()
            if ($leaf) { $leaf.Dispose() }
            if ($issuer) { $issuer.Dispose() }
        }
    }
    $leafIdentities
}

function Assert-BoundClaim([string] $Name,[string] $UID,$ClaimSnapshot,$VolumeSnapshot) {
    $claim = if ($ClaimSnapshot) { $ClaimSnapshot[$Name] } else { Kube get pvc $Name -o json | ConvertFrom-Json }
    if ($claim.metadata.name -cne $Name -or $claim.metadata.namespace -cne $namespace -or !$claim.metadata.uid) {
        throw "Missing or mismatched V2 storage claim $Name."
    }
    if (($UID -and $claim.metadata.uid -cne $UID) -or $claim.status.phase -cne 'Bound' -or
        $claim.spec.storageClassName -cne 'local-path' -or ($claim.spec.accessModes -join '|') -cne 'ReadWriteOnce' -or
        !$claim.spec.volumeName -or $claim.metadata.deletionTimestamp -or ($UID -and
            ($claim.metadata.labels.$rolloutLabel -cne $Scope -or $claim.metadata.labels.'projectpoutine.callback-tenant' -cne $tenant))) {
        throw "Storage claim $Name is not the expected bound V2 claim."
    }
    $pv = if ($VolumeSnapshot) { $VolumeSnapshot[$claim.spec.volumeName] } else { Kube get pv $claim.spec.volumeName -o json | ConvertFrom-Json }
    if ($pv.metadata.name -cne $claim.spec.volumeName -or !$pv.metadata.uid) { throw "Missing volume for $Name." }
    $selector = @($pv.spec.nodeAffinity.required.nodeSelectorTerms)
    if ($pv.status.phase -cne 'Bound' -or $pv.metadata.deletionTimestamp -or
        $pv.spec.storageClassName -cne 'local-path' -or $pv.spec.persistentVolumeReclaimPolicy -cne 'Delete' -or
        ($pv.spec.accessModes -join '|') -cne 'ReadWriteOnce' -or
        $pv.spec.claimRef.uid -cne $claim.metadata.uid -or $pv.spec.claimRef.name -cne $Name -or
        $pv.spec.claimRef.namespace -cne $namespace -or $selector.Count -ne 1 -or
        @($selector[0].matchExpressions).Count -ne 1 -or $selector[0].matchFields -or
        $selector[0].matchExpressions[0].key -cne 'kubernetes.io/hostname' -or
        $selector[0].matchExpressions[0].operator -cne 'In' -or
        ($selector[0].matchExpressions[0].values -join '|') -cne $node) { throw "Storage $Name is not confined to the exact V2 node and claim." }
    "$($claim.metadata.uid)|$($pv.metadata.uid)"
}

function Assert-ScopedObjectsAbsent {
    foreach ($record in @(@{kind='pvc';names=$claims.Values},@{kind='configmap';names=@($pinMap,$pickupMap)},@{kind='secret';names=@($signer)})) {
        if (@(Kube get $record.kind @($record.names) --ignore-not-found -o name).Count) {
            throw 'A physical installer resource name is already in use.'
        }
    }
}
function New-Scoped([string] $Kind,[string] $Name,[string] $Purpose,$Fields) {
    $labels = @{'projectpoutine.version'='v2';'projectpoutine.callback-tenant'=$tenant;'projectpoutine.callback-purpose'=$Purpose}
    $labels[$rolloutLabel] = $Scope
    $body = @{apiVersion='v1';kind=$Kind;metadata=@{namespace=$namespace;name=$Name;labels=$labels}}
    foreach ($key in $Fields.Keys) { $body[$key] = $Fields[$key] }
    $uid = (Json $body) | & $kubectl @kubeScope create -f - -o 'jsonpath={.metadata.uid}' 2>$null
    if ($LASTEXITCODE -ne 0 -or $uid -cnotmatch '^[a-f0-9-]{36}$') { throw "Create acknowledgement missing for $Kind/$Name." }
    @{kind=$Kind;name=$Name;uid=$uid;purpose=$Purpose}
}
function Assert-ScopedInput($Record) {
    $format = 'jsonpath={.metadata.uid}|{.metadata.labels.projectpoutine\.station-physical-rollout}|{.metadata.labels.projectpoutine\.callback-tenant}|{.metadata.labels.projectpoutine\.callback-purpose}|{.immutable}'
    $immutable = if ($Record.kind -ceq 'PersistentVolumeClaim') { '' } else { 'true' }
    if ((Kube get $Record.kind $Record.name -o $format) -cne "$($Record.uid)|$Scope|$tenant|$($Record.purpose)|$immutable") {
        throw "Installer input $($Record.kind)/$($Record.name) changed."
    }
}
function Remove-Scoped($Record) {
    $plural = $Record.kind.ToLowerInvariant() + 's'
    $path = "/api/v1/namespaces/$namespace/$plural/$($Record.name)"
    @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$Record.uid}} | ConvertTo-Json -Compress |
        & $kubectl @kubeScope delete --raw $path -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "UID cleanup failed for $($Record.kind)/$($Record.name)." }
    Kube wait --for=delete "$plural/$($Record.name)" --timeout=35s | Out-Null
}
function Set-Template($Target,$Expected,$Replacement,[switch] $DryRun) {
    if ($Target.metadata.uid -cne $deploymentUID -or $Target.metadata.name -cnotmatch '\A[a-z0-9][a-z0-9-]*\z') {
        throw 'The compare-and-swap target identity is invalid.'
    }
    $file = [IO.Path]::GetTempFileName()
    try {
        [IO.File]::WriteAllText($file,(Json @(
            @{op='test';path='/metadata/uid';value=$deploymentUID},
            @{op='test';path='/metadata/resourceVersion';value=$Target.metadata.resourceVersion},
            @{op='test';path='/spec/template';value=$Expected},
            @{op='replace';path='/spec/template';value=$Replacement}
        )))
        $extra = @()
        if ($DryRun) { $extra = @('--dry-run=server') }
        Kube patch "deployment/$($Target.metadata.name)" --type=json --patch-file $file -o json @extra | ConvertFrom-Json
    } finally { Remove-Item -LiteralPath $file }
}
function Get-ConnectedPublicKey([byte[]] $Seed) {
    if ($Seed.Length -ne 32) { throw 'Expected a 32-byte Ed25519 seed.' }
    $derive = @'
const crypto = require('node:crypto');
const seed = require('node:fs').readFileSync(0);
let der;
try {
    if (seed.length !== 32) throw Error();
    der = Buffer.concat([Buffer.from('302e020100300506032b657004220420', 'hex'), seed]);
    const privateKey = crypto.createPrivateKey({key: der, format: 'der', type: 'pkcs8'});
    const publicKey = crypto.createPublicKey(privateKey).export({format: 'der', type: 'spki'});
    if (publicKey.length !== 44 || publicKey.subarray(0,12).toString('hex') !== '302a300506032b6570032100') throw Error();
    process.stdout.write(publicKey.subarray(12).toString('hex'));
} finally {
    seed.fill(0);
    if (der) der.fill(0);
}
'@
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = (Get-Command node.exe -CommandType Application).Source
    $start.Arguments = '-e "' + ($derive -replace '\r?\n',' ') + '"'
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardInput = $true
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    $child = [Diagnostics.Process]::Start($start)
    try {
        $child.StandardInput.BaseStream.Write($Seed,0,$Seed.Length)
        $child.StandardInput.Close()
        if (!$child.WaitForExit(5000)) { $child.Kill(); throw 'Connected public-key derivation timed out.' }
        $public = $child.StandardOutput.ReadToEnd()
        if ($child.ExitCode -ne 0 -or $public -cnotmatch '\A(?!0{64}\z)[a-f0-9]{64}\z') {
            throw 'Connected public-key derivation failed.'
        }
        $public
    } finally { $child.Dispose() }
}
function Restore-PhysicalTemplate($Before,$Admitted,$Acknowledged) {
    $current = Get-Target
    if (!(Same $current.spec.template $Before.spec.template)) {
        $owned = if ($Acknowledged) { $Acknowledged.spec.template } else { $Admitted.spec.template }
        if (!$owned -or $current.spec.template.metadata.annotations.$rolloutLabel -cne $Scope -or
            !(Same $current.spec.template $owned)) { throw 'The current template is outside this installer rollback, keeping scoped resources.' }
        $running = @((Kube get pod -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items |
            Where-Object { @($_.status.containerStatuses | Where-Object { $_.name -ceq 'voice-switch' -and $_.state.running }).Count })
        if ($running.Count -gt 1) { throw 'More than one Voice switch is running, keeping scoped resources.' }
        if ($running.Count -eq 1) { Assert-Idle $running[0] } else { Assert-IdleAuthority }
        $null = Set-Template $current $owned $Before.spec.template
    }
    Kube rollout status deployment/voice-switch --timeout=110s | Out-Null
    $restored = Get-Target
    if (!(Same $restored.spec.template $Before.spec.template)) { throw 'Original Voice template did not restore, keeping scoped resources.' }
    $pod = Get-ControlledPod $restored 'voice-switch' $standbyNames $originalImage
    Assert-VoiceInit $pod $restored.spec.template $originalImage
}

if ($LibraryOnly) { return }

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get node $node -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 Kubernetes cluster.'
}
$before = Get-Target
$old = $before.spec.template
if ($old.metadata.annotations.$rolloutLabel -or ($old.spec.containers.name -join '|') -cne $standbyNames -or
    ($old.spec.initContainers.name -join '|') -cne 'station-worker-init' -or
    @((@($old.spec.containers) + @($old.spec.initContainers)) | Where-Object image -CNE $originalImage).Count) {
    throw 'The exact original six-process Voice standby is not installed.'
}
$oldPod = Get-ControlledPod $before 'voice-switch' $standbyNames $originalImage
Assert-VoiceInit $oldPod $old $originalImage
$route = Kube get configmap voice-route-config -o json | ConvertFrom-Json
$service = Kube get service voice-ingress -o json | ConvertFrom-Json
if ($service.metadata.labels.'projectpoutine.version' -cne 'v2' -or $service.spec.type -cne 'ClusterIP' -or
    $service.spec.selector.'app.kubernetes.io/name' -cne 'platform-tenant' -or $service.spec.selector.'projectpoutine.version' -cne 'v2' -or
    @($service.spec.ports).Count -ne 1 -or $service.spec.ports[0].port -ne 9443 -or
    $route.metadata.labels.'projectpoutine.version' -cne 'v2' -or $route.data.generation -cne $binding -or
    $route.data.ingressAddress -cne $service.spec.clusterIP -or $route.data.mediaEnabled -cne 'true' -or $route.data.browserEnabled -cne 'true' -or
    (Literal $old.spec.containers[0] 'V2_CALLBACK_WORKER_INGRESS') -cne "$($service.spec.clusterIP):9443") {
    throw 'The exact installed synthetic callback route or its ingress changed.'
}
$server = Read-Cert ([Text.Encoding]::ASCII.GetString([Convert]::FromBase64String((Kube get secret voice-ingress-server -o 'jsonpath={.data.tls\.crt}'))))
try {
    if ((Literal $old.spec.containers[0] 'V2_CALLBACK_WORKER_SERVER_SHA256') -cne (Cert-SHA $server)) {
        throw 'The installed Voice client ingress server pin changed.'
    }
} finally { $server.Dispose() }
$platform = Kube get deployment platform-tenant -o json | ConvertFrom-Json
$platformContainer = $platform.spec.template.spec.containers[0]
if ($platform.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or
    $platform.metadata.labels.'projectpoutine.version' -cne 'v2' -or $platform.spec.replicas -ne 1 -or
    @($platform.spec.template.spec.containers).Count -ne 1 -or $platformContainer.envFrom -or
    $platformContainer.image -cne 'docker.io/projectpoutine-v2/platform@sha256:4ef6343beb6e2d59b2370c6da97c425a8dc956f3b89388b22ea275a8dde7778c') {
    throw 'The installed callback Platform identity did not match.'
}
$platformPod = Get-ControlledPod $platform 'platform-tenant' $platformContainer.name $platformContainer.image
$platformRuntime = $platformPod.spec.containers[0]
foreach ($spec in @($platform.spec.template.spec,$platformPod.spec)) {
    $volume = @($spec.volumes | Where-Object name -CEQ $DeliveryCredentialScope)
    if ($volume.Count -ne 1 -or $volume[0].configMap.name -cne $DeliveryCredentialScope -or $volume[0].configMap.optional -or
        $volume[0].configMap.items) { throw 'Platform trust source is outside the exact delivery scope.' }
}
$nativePin = Kube exec $oldPod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/voicewatch station-recipient-admission-public-key
if ($nativePin -cnotmatch '\A(?!0{64}\z)[a-f0-9]{64}\z') { throw 'The native recipient verification key is invalid.' }
$runtime = Literal $platformContainer 'V2_CALLBACK_PHYSICAL_DELIVERY_RUNTIME'
if ($runtime -cnotmatch '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z') {
    throw 'The installed physical runtime profile is invalid.'
}
foreach ($actor in @($platformContainer,$platformRuntime)) {
    if ((Literal $actor 'V2_CALLBACK_ENROLLMENT_TENANT') -cne $tenant -or
        (Literal $actor 'V2_CALLBACK_PHYSICAL_TERMINAL_NATIVE_KEY') -cne $nativePin) {
        throw 'Platform tenant or native terminal verification key did not match the installed Voice.'
    }
    foreach ($profile in @('RECIPIENT_ACTIVATION','PHYSICAL_DELIVERY','PHYSICAL_PARK','CONNECTED_ACTIVATION','PHYSICAL_END','PHYSICAL_TERMINAL','PHYSICAL_OWNER')) {
        if ((Literal $actor "V2_CALLBACK_${profile}_PROFILE") -cne 'installed-local') { throw "Platform $profile is outside local activation." }
    }
    foreach ($lane in @('DELIVERY','PARK','END','TERMINAL')) {
        if ((Literal $actor "V2_CALLBACK_PHYSICAL_${lane}_TENANT") -cne $tenant -or
            (Literal $actor "V2_CALLBACK_PHYSICAL_${lane}_RUNTIME") -cne $runtime) { throw "Platform $lane physical scope changed." }
    }
}
$trust = Read-Trust $platformContainer $platformRuntime
$storageClass = Kube get storageclass local-path -o json | ConvertFrom-Json
if ($storageClass.provisioner -cne 'rancher.io/local-path' -or $storageClass.volumeBindingMode -cne 'WaitForFirstConsumer' -or
    $storageClass.reclaimPolicy -cne 'Delete') { throw 'Expected V2 local-path storage with node-bound provisioning and deletion.' }
$storage = Assert-BoundClaim 'voice-observations' ''
$baseline = Json $old | ConvertFrom-Json
foreach ($actor in (@($baseline.spec.containers) + @($baseline.spec.initContainers))) { $actor.image = $candidateImage }
$candidate = New-CallbackStationPhysicalWorkerTemplate -Template $baseline -DeliveryCredentialScope $DeliveryCredentialScope `
    -NativePinConfigMap $pinMap -PickupSourceConfigMap $pickupMap -ConnectedSignerSecret $signer @claims
$candidate.metadata.annotations | Add-Member -NotePropertyName $rolloutLabel -NotePropertyValue $Scope
Assert-ScopedObjectsAbsent
Assert-Idle $oldPod
if (!(Same (Get-Target).spec.template $old) -or (Kube get pod $oldPod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $oldPod.metadata.uid -or
    (Kube get configmap voice-route-config -o 'jsonpath={.metadata.resourceVersion}') -cne $route.metadata.resourceVersion -or
    (Kube get deployment platform-tenant -o 'jsonpath={.metadata.resourceVersion}') -cne $platform.metadata.resourceVersion) {
    throw 'Installed Voice, route, or Platform changed during qualification.'
}
if (!$Install) {
    [ordered]@{action='preview';scope=$Scope;deploymentUID=$deploymentUID;voicePodUID=$oldPod.metadata.uid;candidateImage=$candidateImage;
        deliveryCredentialScope=$DeliveryCredentialScope;deliveryLeaves=14;containers=@($candidate.spec.containers.name);
        initContainers=@($candidate.spec.initContainers.name);claims=@($claims.Values);publicConfigMaps=@($pinMap,$pickupMap);
        pickupSourceKeys=@('native','station','recipient','project','connected-public-key');signerSecret=$signer} |
        ConvertTo-Json -Depth 8
    return
}

$created = [Collections.Generic.List[object]]::new()
$admitted = $null
$applied = $null
try {
    foreach ($entry in $claims.GetEnumerator()) {
        $created.Add((New-Scoped 'PersistentVolumeClaim' $entry.Value $claimPurposes[$entry.Key] @{spec=@{storageClassName='local-path';
            accessModes=@('ReadWriteOnce');volumeMode='Filesystem';resources=@{requests=@{storage='16Mi'}}}}))
    }
    $created.Add((New-Scoped 'ConfigMap' $pinMap 'terminal-native-pin' @{immutable=$true;data=@{'public-key'=$nativePin}}))
    $sourceIds = @{}
    $uniqueIds = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    foreach ($lane in @('native','station','recipient','project')) {
        do { $id = [Guid]::NewGuid().ToString() } until ($uniqueIds.Add($id))
        $sourceIds[$lane] = $id
    }
    $seed = New-Object byte[] 32
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try {
        $rng.GetBytes($seed)
        $sourceIds['connected-public-key'] = Get-ConnectedPublicKey $seed
        $seedHex = ([BitConverter]::ToString($seed)).Replace('-','').ToLowerInvariant()
        $created.Add((New-Scoped 'Secret' $signer 'connected-signer' @{immutable=$true;type='Opaque';stringData=@{seed=$seedHex}}))
    } finally {
        $seedHex = $null
        [Array]::Clear($seed,0,$seed.Length)
        $rng.Dispose()
    }
    $created.Add((New-Scoped 'ConfigMap' $pickupMap 'pickup-source-ids' @{immutable=$true;data=$sourceIds}))
    foreach ($item in $created) { Assert-ScopedInput $item }
    $current = Get-Target
    Assert-Idle (Get-ControlledPod $current 'voice-switch' $standbyNames $originalImage)
    if (!(Same $current.spec.template $old) -or
        (Kube get pod $oldPod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $oldPod.metadata.uid -or
        (Kube get configmap voice-route-config -o 'jsonpath={.metadata.resourceVersion}') -cne $route.metadata.resourceVersion -or
        (Kube get deployment platform-tenant -o 'jsonpath={.metadata.resourceVersion}') -cne $platform.metadata.resourceVersion -or
        !(Same $trust (Read-Trust $platformContainer $platformRuntime)) -or
        (Assert-BoundClaim 'voice-observations' '') -cne $storage) { throw 'Installed authorities or storage changed before rollout.' }
    $admitted = Set-Template $current $old $candidate -DryRun
    $applied = Set-Template $current $old $candidate
    Kube rollout status deployment/voice-switch --timeout=110s | Out-Null
    $deployed = Get-Target
    $live = Get-ControlledPod $deployed 'voice-switch' ($candidate.spec.containers.name -join '|') $candidateImage
    Assert-VoiceInit $live $candidate $candidateImage
    if (!(Same $deployed.spec.template $applied.spec.template) -or $live.metadata.uid -ceq $oldPod.metadata.uid -or
        $live.metadata.annotations.$rolloutLabel -cne $Scope -or
        (Kube get configmap voice-route-config -o 'jsonpath={.metadata.resourceVersion}') -cne $route.metadata.resourceVersion -or
        (Kube get deployment platform-tenant -o 'jsonpath={.metadata.resourceVersion}') -cne $platform.metadata.resourceVersion -or
        (Assert-BoundClaim 'voice-observations' '') -cne $storage) {
        throw 'Rollout did not preserve the exact routing baseline and original Voice storage.'
    }
    foreach ($item in $created) {
        Assert-ScopedInput $item
        if ($item.kind -ceq 'PersistentVolumeClaim') { $null = Assert-BoundClaim $item.name $item.uid }
    }
    $published = (Kube get configmap $pickupMap -o json | ConvertFrom-Json).data
    if (@($published.PSObject.Properties).Count -ne $sourceIds.Count -or
        @($sourceIds.Keys | Where-Object { $published.$_ -cne $sourceIds[$_] }).Count) {
        throw 'The installed Pickup source identities or connected public signer changed.'
    }
    $livePin = Kube exec $live.metadata.name -c voice-switch '--' /opt/freeswitch/bin/voicewatch station-recipient-admission-public-key
    $binary = Kube exec $live.metadata.name -c voice-switch '--' sha256sum /opt/freeswitch/bin/voicewatch
    if ($livePin -cne $nativePin -or $binary -cnotmatch '^59510110b2733ccffb42c2927695b9657bef55d7b8469785fc06150aa6847072\s+/opt/freeswitch/bin/voicewatch$') {
        throw 'The installed candidate changed its native identity or packaged binary.'
    }
    Assert-Idle $live
    if ((Kube get pod $live.metadata.name -o 'jsonpath={.metadata.uid}') -cne $live.metadata.uid) { throw 'Candidate Pod changed during readback.' }
    [ordered]@{action='installed-standby';scope=$Scope;voicePodUID=$live.metadata.uid;candidateImage=$candidateImage} | ConvertTo-Json
} catch {
    $failure = $_
    Restore-PhysicalTemplate $before $admitted $applied
    for ($i=$created.Count-1; $i -ge 0; $i--) { Remove-Scoped $created[$i] }
    Assert-ScopedObjectsAbsent
    throw $failure
}
