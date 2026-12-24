# FS-v1. Restore only the retired 3.33 station pods, never credentials or plans.
[CmdletBinding()]
param([ValidateSet('Preflight','Restore','Verify')][string]$Mode='Preflight')
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationLiveVoicePin.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'-n',$namespace,'--request-timeout=25s')
$originalName = 'station-enrollment-launcher'
$image = $stationStandbyVoiceImage
$actorImage = 'docker.io/projectpoutine-v2/voice@sha256:eb991593f926b46f7ac9d18975d4c259587dc94ce4b392a7ab83720bfe2ee626'
if($image -cne 'docker.io/projectpoutine-v2/voice@sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec'){throw 'Unexpected launcher publisher image'}
$objects = [Collections.Generic.List[object]]::new()

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Exact local V2 launcher Kubernetes command failed.' }
}

function Get-ActorSecurity([int] $User) {
    @{runAsNonRoot=$true;runAsUser=$User;runAsGroup=65532;allowPrivilegeEscalation=$false;
        readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
}

function Invoke-LauncherShell([string] $Actor, [string] $Script, [string] $Address = '') {
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r",'')))
    Kube exec $name -c $Actor '--' /bin/sh -ec "printf %s $encoded | base64 -d | /bin/sh -se -- $Address"
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get node "$context-server-0" -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 endpoint and node.'
}

# Reuse the station installer contract, pinned here for this recovery generation.
function Assert-LauncherPod {
    $pod = Kube get pod $name -o json | ConvertFrom-Json
    $actor = @($pod.spec.containers | Where-Object name -CEQ 'station-enrollment')
    $publisher = @($pod.spec.containers | Where-Object name -CEQ 'station-plan-publisher')
    $actorStatus = @($pod.status.containerStatuses | Where-Object name -CEQ 'station-enrollment')
    $publisherStatus = @($pod.status.containerStatuses | Where-Object name -CEQ 'station-plan-publisher')
    $prepare = @($pod.spec.initContainers | Where-Object name -CEQ 'prepare')
    $prepareStatus = @($pod.status.initContainerStatuses | Where-Object name -CEQ 'prepare')
    $actorImages = @($actorImage)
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
            @($pinSet | Where-Object { $_.data.'client-leaf.sha256' -ceq $pins.data.'client-leaf.sha256' }).Count -ne 1) {
            throw 'The replacement launcher leaf is not fresh, purpose-pinned, and issued by its exact new trust root.'
        }
    } finally {
        $expires=$leafCert.NotAfter.ToUniversalTime().ToString('o')
        $chain.Dispose()
        $leafCert.Dispose()
        $issuerCert.Dispose()
    }
    [pscustomobject]@{name=$name;scope=$ReplacementScope;tenant=$TenantId;launcherUID=$Pod.metadata.uid;
        credentialSecretUID=$credential[0];trustConfigMapUID=$pins.metadata.uid;
        expires=$expires;clientLeaf=$pins.data.'client-leaf.sha256';serverLeaf=$pins.data.'server-leaf.sha256'}
}
function Get-StationSpec {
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
    @{spec=@{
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
}
$secretPins=@(
 '4ee5fd16-12eb-4616-bfd0-1a4409c6b567','b1f93062-f0e4-49f7-8ccc-d4b58e77e5c9',
 '7446590b-9d92-41d3-9bb6-0c7e0efe0c2c','ef6e2b48-3967-4e53-bf1c-2cbf82118f4d','a3b8e15d-12a1-4d38-89ec-299edb74f8c8')
$configPins=@(
 '1241eff9-e469-4ae9-915f-361d4a9da150','709f5f49-fa60-4ffd-a3b3-65c569fc0633',
 'cb89a4f8-01a2-4a41-b698-25468e97a9ad','a91c9504-8877-49a5-b081-bff8aae426b9','58df8dae-5c75-47c1-b367-88f316730f3b')
$stations=@((Get-Callback333SuccessorIdentity),(Get-Callback333RetryIdentity),(Get-Callback333NinthIdentity),
    (Get-Callback333TenthIdentity),(Get-Callback333EleventhIdentity))
$voiceUID='06cbc713-03ac-4388-9f79-44ecc0579977'
$manifest=Join-Path $root 'bin/projectpoutine-v2/fs-v1-stations.json'
function Assert-Baseline {
    $v=Kube get pod voice-switch-66c8c596-sq987 -o json | ConvertFrom-Json
    $s=@($v.status.containerStatuses | Where-Object name -ceq voice-switch)
    if($v.metadata.uid -cne $voiceUID -or $v.metadata.deletionTimestamp -or $s.Count -ne 1 -or !$s[0].ready -or
       $s[0].imageID -cne 'docker.io/projectpoutine-v2/voice@sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74'){
       throw 'The approved FreeSWITCH instance changed.'
    }
    $pairs=@(@((Get-Callback333NoAnswerIdentity))+$stations | ForEach-Object {
        "('"+$_.tenant+"'::uuid,'"+$_.runtime+"'::uuid)"
    }) -join ','
    $sql=@"
BEGIN READ ONLY;
SELECT (SELECT system_identifier::text FROM pg_control_system())='7714077369538420775'
 AND NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
 AND 6=(SELECT count(*) FROM v2_voice.callback_station_runtimes WHERE (tenant_id,runtime_id) IN ($pairs)
 AND retired_at IS NOT NULL AND drained_at IS NOT NULL);
ROLLBACK;
"@
    if((Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c $sql) -cne 't'){throw 'Station predecessor or idle gate failed.'}
}
function Check-Station([int]$i,[string]$expected) {
    $ReplacementScope=$stations[$i].replacementScope
    $TenantId=$stations[$i].tenant
    $name="$originalName-$ReplacementScope"
    $labels=[ordered]@{'app.kubernetes.io/name'=$name;'projectpoutine.callback-replacement'=$ReplacementScope;
        'projectpoutine.callback-tenant'=$TenantId;'projectpoutine.station-enrollment'='launcher';'projectpoutine.version'='v2'}
    $labelJSON=$labels|ConvertTo-Json -Compress
    $target='{"app.kubernetes.io/name":"platform-tenant","projectpoutine.version":"v2"}'
    $out='{"egress":[{"ports":[{"port":9443,"protocol":"TCP"}],"to":[{"podSelector":{"matchLabels":'+$target+'}}]}],"podSelector":{"matchLabels":'+$labelJSON+'},"policyTypes":["Ingress","Egress"]}'
    $inbound='{"ingress":[{"from":[{"podSelector":{"matchLabels":'+$labelJSON+'}}],"ports":[{"port":9443,"protocol":"TCP"}]}],"podSelector":{"matchLabels":'+$target+'},"policyTypes":["Ingress"]}'
    if((Kube get networkpolicy $name -o 'jsonpath={.spec}') -cne $out -or
       (Kube get networkpolicy "$name-ingress" -o 'jsonpath={.spec}') -cne $inbound){throw "Policy drift $name"}
    $pod=$null
    if($expected){
        $ExpectedLauncherUID=$expected
        $pod=Assert-LauncherPod
        foreach($c in $pod.spec.containers){
            if(($c.command -join ' ') -cne '/bin/sleep infinity' -or $c.args){throw 'Station not dormant'}
        }
        Invoke-LauncherShell 'station-enrollment' 'test ! -e /station-enrollment-plan/plan.json' | Out-Null
    } elseif(Kube get pod $name --ignore-not-found -o name){throw "Unexpected existing station $name"}
    $trust=Read-ScopedLauncherTrust $pod
    if($trust.credentialSecretUID -cne $secretPins[$i] -or $trust.trustConfigMapUID -cne $configPins[$i]){throw "Trust identity drift $name"}
    if(!$expected){
        $body=@{apiVersion='v1';kind='Pod';metadata=@{name=$name;namespace=$namespace;labels=$labels};spec=(Get-StationSpec).spec}
        $json=$body | ConvertTo-Json -Depth 30 -Compress
        $json | & $kubectl @scope create -f - --dry-run=server -o name | Out-Null
        if($LASTEXITCODE){throw "Dry run failed $name"}
        $plans.Add($json)
    }
    return $trust
}
$plans=[Collections.Generic.List[string]]::new()
$pinSet=(Kube get configmaps -l projectpoutine.station-enrollment=launcher -o json|ConvertFrom-Json).items
Assert-Baseline
if($Mode -eq 'Verify'){
    $prior=Get-Content -LiteralPath $manifest -Raw|ConvertFrom-Json
    if($prior.stations.Count -ne 5 -or $prior.voiceUID -cne $voiceUID){throw 'Unknown station baseline'}
    $checks=foreach($i in 0..4){
        $uid=$prior.stations[$i].launcherUID
        if($uid -cnotmatch '^[a-f0-9-]{36}$'){throw 'Missing pod identity'}
        Check-Station $i $uid
    }
} else {
    if(Test-Path -LiteralPath $manifest){throw 'Existing station baseline. Use Verify.'}
    $checks=foreach($i in 0..4){Check-Station $i ''}
}
function Report {
    [ordered]@{at=[datetime]::UtcNow.ToString('o');mode=$Mode;voiceUID=$voiceUID;stations=$checks}|ConvertTo-Json -Depth 6
}
if($Mode -ne 'Restore'){Assert-Baseline; Report;return}
try{
    Assert-Baseline
    foreach($json in $plans){
        $uid=$json | & $kubectl @scope create -f - -o 'jsonpath={.metadata.uid}'
        if($LASTEXITCODE -or $uid -cnotmatch '^[a-f0-9-]{36}$'){throw 'Pod creation failed'}
        $objects.Add(@{name=($json|ConvertFrom-Json).metadata.name;uid=$uid})
    }
    $checks=foreach($i in 0..4){
        Kube wait --for=condition=Ready "pod/$($objects[$i].name)" --timeout=30s|Out-Null
        Check-Station $i $objects[$i].uid
    }
    Assert-Baseline
    $report=Report
    $file=[IO.File]::Open($manifest,'CreateNew','Write','None')
    try{$bytes=[Text.Encoding]::UTF8.GetBytes($report);$file.Write($bytes,0,$bytes.Length);$file.Flush($true)}finally{$file.Dispose()}
    $report
}catch{
    foreach($item in $objects){
        @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$item.uid}}|ConvertTo-Json -Compress|
            & $kubectl @scope delete --raw "/api/v1/namespaces/$namespace/pods/$($item.name)" -f - | Out-Null
        if($LASTEXITCODE){Write-Warning "Check UID $($item.uid) for $($item.name)"}
    }
    throw
}