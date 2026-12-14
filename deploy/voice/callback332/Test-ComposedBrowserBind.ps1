[CmdletBinding()]
param([string] $ChromePath = 'C:/Program Files/Google/Chrome/Application/chrome.exe')

$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$candidateRoot = Join-Path $repo 'bin/projectpoutine-v2/callback-332-composed-bind-candidate'
$platformImage = 'docker.io/projectpoutine-v2/platform:callback-332-composed-bind-4b8c0f6015e6'
$platformManifest = 'e097c13b031ec8bc49a5b6d74d14446e943cc8103b596352536d3fee406c0f59'
$platformConfig = '283f375a560c879f30845b793df2915925ce8baca5298292a1b7bdcbd4a9c2cf'
$launcherSHA = '4b5772c0e0daa610803b7ed4b89d625c93c441594ce2b46476b6ba372ea68771'
$voiceImage = 'docker.io/projectpoutine-v2/voice@sha256:fe12e2d6772e2b14a193219e342e5d00b681e2c26904e1ec7842dfabbb12e36a'
$redisImage = 'docker.io/library/redis:7.4-alpine@sha256:7f7d30b7fdd09467bac58198a1f166dd69789d348d4fe859cccb20e0cf287fbe'
$actorLabel = 'projectpoutine.qa/bind-actor'
$postgresHost = 'postgres.projectpoutine-v2.svc.cluster.local'
$browserScript = Join-Path $PSScriptRoot 'composed-browser-bind-qa.cjs'

function New-BindHex([int] $Count = 32) {
    $bytes = New-Object byte[] $Count
    $random = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $random.GetBytes($bytes) } finally { $random.Dispose() }
    return ([BitConverter]::ToString($bytes)).Replace('-','').ToLowerInvariant()
}

function Bind-Create($Item, [switch] $Quiet) {
    $result = @($Item | ConvertTo-Json -Depth 30 -Compress | & $kubectl @scope -n $namespace create -f - -o json)
    if ($LASTEXITCODE -ne 0) { throw "Could not create isolated bind $($Item.kind)." }
    if (!$Quiet) { return ($result -join "`n") | ConvertFrom-Json }
}

function Bind-Selector([string] $Actor) { return @{matchLabels=@{$actorLabel=$Actor}} }

function Bind-Policy([string] $Name, [string] $From, [string] $To, [int] $Port) {
    $ports = @(@{protocol='TCP';port=$Port})
    Bind-Create @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name="$Name-out";namespace=$namespace};
        spec=@{podSelector=(Bind-Selector $From);policyTypes=@('Egress');egress=@(@{to=@(@{podSelector=(Bind-Selector $To)});ports=$ports})}} -Quiet
    Bind-Create @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name="$Name-in";namespace=$namespace};
        spec=@{podSelector=(Bind-Selector $To);policyTypes=@('Ingress');ingress=@(@{from=@(@{podSelector=(Bind-Selector $From)});ports=$ports})}} -Quiet
}

function Bind-Secret([string] $Name, [hashtable] $Values) {
    Bind-Create @{apiVersion='v1';kind='Secret';type='Opaque';metadata=@{name=$Name;namespace=$namespace};stringData=$Values;immutable=$true} -Quiet
}

function Bind-Exec([string] $Pod, [string] $Container, [string] $Body) {
    $Body.Replace("`r`n","`n") | & $kubectl @scope -n $namespace exec -i $Pod -c $Container '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
    if ($LASTEXITCODE -ne 0) { throw "Scoped command failed in disposable bind role $Pod/$Container." }
}

function Bind-RunSQLFile([string] $Name, [hashtable] $Variables) {
    $arguments = @()
    foreach ($key in $Variables.Keys) {
        $value = [string]$Variables[$key]
        if ($key -cnotmatch '^[a-z_]+$' -or $value -cnotmatch '^(?:[a-f0-9-]+|[0-9T:.-]+Z)$') { throw 'Unexpected bind seed SQL input.' }
        $arguments += @('-v',"$key=$value")
    }
    Get-Content -LiteralPath (Join-Path $repo "deploy/voice/callback332/$Name") -Raw |
        & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec 'export PGPASSWORD=$(cat /station-db/pg-password); exec psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 "$@"' sh @arguments
    if ($LASTEXITCODE -ne 0) { throw "The isolated bind SQL $Name failed." }
}

function Bind-IPv4([string] $Address) {
    $parsed = $null
    if (![Net.IPAddress]::TryParse($Address,[ref]$parsed) -or
        $parsed.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or $parsed.IPAddressToString -cne $Address) {
        throw 'Expected a canonical private IPv4 address from the disposable cluster.'
    }
    $bytes = $parsed.GetAddressBytes()
    if ($bytes[0] -ne 10 -and ($bytes[0] -ne 172 -or $bytes[1] -lt 16 -or $bytes[1] -gt 31) -and
        ($bytes[0] -ne 192 -or $bytes[1] -lt 168 -or $bytes[1] -gt 168)) { throw 'Bind fixture received a nonprivate IPv4 address.' }
    return $Address
}

function Bind-Pod([string] $Name, [hashtable] $Spec) {
    $Spec.nodeSelector = @{'kubernetes.io/hostname'='k3d-projectpoutine-v2-dev-server-0'}
    $Spec.automountServiceAccountToken = $false
    $Spec.enableServiceLinks = $false
    $Spec.restartPolicy = 'Never'
    $Spec.activeDeadlineSeconds = 240
    $Spec.securityContext = @{runAsNonRoot=$true;fsGroup=65532;seccompProfile=@{type='RuntimeDefault'}}
    return Bind-Create @{apiVersion='v1';kind='Pod';metadata=@{name=$Name;namespace=$namespace;labels=@{$actorLabel=$Name}};spec=$Spec}
}

function Bind-Container([string] $Name, [string] $Image, [int] $User, [hashtable] $Settings) {
    $Settings.name = $Name
    $Settings.image = $Image
    $Settings.imagePullPolicy = 'Never'
    $Settings.securityContext = @{runAsUser=$User;runAsGroup=65532;allowPrivilegeEscalation=$false;
        readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
    return $Settings
}

function Bind-Process([string] $File, [string] $Arguments, [bool] $PipeInput) {
    $start = New-Object Diagnostics.ProcessStartInfo
    $start.FileName = $File
    $start.Arguments = $Arguments
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardInput = $PipeInput
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    return [Diagnostics.Process]::Start($start)
}

function Bind-ReadBrowser($Process, [string] $Event, [int] $Seconds) {
    $line = $Process.StandardOutput.ReadLineAsync()
    if (!$line.Wait($Seconds * 1000) -or !$line.Result) {
        $reason = if ($Process.HasExited) { $Process.StandardError.ReadToEnd().Trim() } else { 'timeout' }
        throw "Chrome did not report $Event in its bounded interval: $reason"
    }
    try { $message = $line.Result | ConvertFrom-Json } catch { throw 'Chrome emitted an invalid bind message.' }
    if ($message.event -cne $Event) { throw "Chrome failed before $Event." }
    return $message
}

function Bind-SendBrowser($Process, [hashtable] $Message) {
    $Process.StandardInput.WriteLine(($Message | ConvertTo-Json -Compress))
    $Process.StandardInput.Flush()
}

function Assert-BindPublicTLS([string] $Node, [string] $Expected) {
    $probe = @'
const { request } = require("node:https");
const { X509Certificate, createHash } = require("node:crypto");
const expected = process.argv[2];
const req = request({ hostname: "127.0.0.1", port: 28443, servername: "localhost", rejectUnauthorized: false,
  method: "GET", path: "/healthz", headers: { Host: "localhost:28443" }, timeout: 4000 }, (res) => {
  try {
    const peer = new X509Certificate(res.socket.getPeerCertificate().raw);
    const actual = createHash("sha256").update(peer.publicKey.export({ type: "spki", format: "der" })).digest("base64");
    if (actual !== expected || !peer.checkHost("localhost") || res.statusCode !== 204) {
      throw new Error("unexpected pin, SNI identity, or readiness (HTTP " + res.statusCode + ")");
    }
    process.stdout.write("Verified public localhost TLS SPKI and Platform health through the isolated IPv4 forward.\n");
  } catch (error) {
    process.stderr.write("Scratch public TLS verification failed: " + error.message + "\n");
    process.exitCode = 1;
  } finally {
    res.resume();
  }
});
req.once("timeout", () => req.destroy(new Error("scratch loopback forward timed out")));
req.once("error", (error) => {
  process.stderr.write("Scratch public TLS probe failed: " + (error.code || error.message) + "\n");
  process.exitCode = 1;
});
req.end();
'@
    $probe | & $Node '-' $Expected
    if ($LASTEXITCODE -ne 0) { throw 'The isolated public TLS and exact pin probe failed before Chrome start.' }
}

function Bind-CheckPrerequisites([string] $PhysicalReceipt) {
    $readinessWrapper = '9b500e1454be9182e14262f4161f594c799ede5b7a8543e290b15d524a811afa'
    $readinessDefs = '468cfe79f471be24812d25bfc833a9c739bddda8f2c85290718aa00c59c34ce2'
    $readiness = "$readinessWrapper|$readinessDefs"
    $readinessQuery = "SELECT concat_ws('|',wrapper_sha256,defs_sha256) FROM v2_voice.callback_sealed_receiver_readiness_install WHERE version=1"
    if ((Kube -n $installed exec postgres-0 '--' psql -XqAt -w -U v2_bootstrap -d poutine_v2 -c $readinessQuery) -cne $readiness) {
        throw 'The installed readiness receipt does not match the composed bind inputs.'
    }
    Invoke-PhysicalSQL "INSERT INTO v2_voice.callback_sealed_receiver_readiness_install VALUES (1,'$readinessWrapper','$readinessDefs');" | Out-Null
    $readyRenderer = Join-Path $repo 'deploy/local/Get-CallbackReceiverReadinessSQL.ps1'
    if ((Invoke-PhysicalSQL (& $readyRenderer -Readback -WrapperSHA256 $readinessWrapper -SystemIdentifier $identity[0] -DatabaseOID $identity[1])) -cne $readiness) {
        throw 'The scratch readiness functions do not match their installed receipt.'
    }
    $browserWrapper = 'b629c8d39bcf7acfe513ca4026eda30d0839a0a2504ee4973507f11cfef8fa60'
    $epoch = '80fea577c308d93fcdd13ad5c39becca6dedc8f7dae468d8f9dd412653c56c4d'
    $query = "SELECT concat_ws('|',wrapper_sha256,epoch_sha256,catalog_sha256) FROM v2_voice.callback_sealed_browser_binding_install WHERE version=1"
    $source = Kube -n $installed exec postgres-0 '--' psql -XqAt -w -U v2_bootstrap -d poutine_v2 -c $query
    if ($source -cnotmatch "^$browserWrapper\|$epoch\|[a-f0-9]{64}$") { throw 'Missing exact installed Browser binding receipt.' }
    $renderer = Join-Path $repo 'deploy/local/Get-CallbackBrowserBindingSQL.ps1'
    $readback = & $renderer -Readback -WrapperSHA256 $browserWrapper -SystemIdentifier $identity[0] -DatabaseOID $identity[1] -PhysicalCatalogSHA256 (($PhysicalReceipt -split '\|')[2])
    $query = [regex]::Match($readback,'(?ms)^WITH inventory\(kind,name,definition\) AS \(.*?(?=^\\gset\s*$)')
    if (!$query.Success) { throw 'Exact Browser binding catalog fingerprint query is unavailable.' }
    $clone = Invoke-PhysicalSQL ("BEGIN READ ONLY; SET LOCAL search_path TO pg_catalog,pg_temp;`n" + $query.Value.TrimEnd() + ";`nROLLBACK;")
    if ($clone -cnotmatch '^[a-f0-9]{64}$') { throw 'Invalid Browser clone catalog fingerprint.' }
    Invoke-PhysicalSQL "INSERT INTO v2_voice.callback_sealed_browser_binding_install VALUES (1,'$browserWrapper','$epoch','$clone');" | Out-Null
    if ((Invoke-PhysicalSQL $readback) -cne "$browserWrapper|$epoch|$clone") { throw 'Isolated Browser binding receipt or ACL drifted.' }
}

function Bind-StartPlatform([string] $Tenant, [string] $Generation, [string] $EnrollmentReceipt) {
    $redis = Bind-Pod 'redis' @{
        containers=@((Bind-Container 'redis' $redisImage 999 @{
            command=@('/bin/sh','-ec','exec redis-server --save "" --appendonly no --aclfile /redis-auth/users.acl');
            readinessProbe=@{tcpSocket=@{port=6379};periodSeconds=1};
            volumeMounts=@(@{name='data';mountPath='/data'},@{name='redis-auth';mountPath='/redis-auth';readOnly=$true})
        })); volumes=@(@{name='data';emptyDir=@{medium='Memory';sizeLimit='32Mi'}},
            @{name='redis-auth';secret=@{secretName='bind-redis-auth';defaultMode=288}})
    }
    Kube -n $namespace wait --for=condition=Ready pod/redis --timeout=30s | Out-Null
    $redisPod = Kube -n $namespace get pod redis -o json | ConvertFrom-Json
    $redisIP = Bind-IPv4 $redisPod.status.podIP
    if ($redisPod.metadata.uid -cne $redis.metadata.uid -or $redisPod.status.containerStatuses[0].imageID -cnotmatch '@sha256:7f7d30b7fdd09467bac58198a1f166dd69789d348d4fe859cccb20e0cf287fbe$') {
        throw 'The scratch matcher identity changed.'
    }
    $enrollment = $EnrollmentReceipt -split '\|'
    $volumes = @(
        @{name='public';secret=@{secretName='bind-public-tls';defaultMode=288}},
        @{name='server';secret=@{secretName='bind-server-tls';defaultMode=288}},
        @{name='gate';emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    )
    $platformSettings = @{
        envFrom=@(@{secretRef=@{name='bind-platform-env'}});
        env=@(@{name='PLATFORM_MODE';value='tenant'},@{name='VOICE_INGRESS_ENABLED';value='true'},
            @{name='VOICE_CALLBACK_BROWSER_PENDING_ENABLED';value='true'},@{name='MATCH_REDIS_ADDR';value="${redisIP}:6379"},
            @{name='V2_CALLBACK_ENROLLMENT_PROFILE';value='installed-local'},@{name='V2_CALLBACK_ENROLLMENT_PROMOTION_PATHS';value='true'},
            @{name='V2_CALLBACK_ENROLLMENT_CLIENT_CA';value='/voice-receiver-tls/enrollment-ca.crt'},
            @{name='V2_CALLBACK_ENROLLMENT_LEAF_SHA256';value=$pins.launcherPin},
            @{name='V2_CALLBACK_ENROLLMENT_TENANT';value=$Tenant},@{name='V2_CALLBACK_ENROLLMENT_GENERATION';value=$Generation},
            @{name='V2_CALLBACK_ENROLLMENT_WRAPPER_SHA256';value=$enrollment[0]},
            @{name='V2_CALLBACK_ENROLLMENT_PREPARATION_SHA256';value=$enrollment[1]},
            @{name='V2_CALLBACK_ENROLLMENT_PROMOTION_SHA256';value=$enrollment[2]},
            @{name='V2_CALLBACK_BROWSER_BINDING_PROFILE';value='installed-local'});
        readinessProbe=@{httpGet=@{scheme='HTTPS';path='/healthz';port=8443};periodSeconds=1;timeoutSeconds=2};
        resources=@{requests=@{cpu='150m';memory='96Mi'};limits=@{cpu='2';memory='240Mi'}};
        volumeMounts=@(@{name='public';mountPath='/tls';readOnly=$true},@{name='server';mountPath='/voice-receiver-tls';readOnly=$true})
    }
    $platform = Bind-Pod 'platform' @{
        hostAliases=@(@{ip=$pgIP;hostnames=@($postgresHost)});
        initContainers=@((Bind-Container 'gate' $voiceImage 65532 @{
            command=@('/bin/sh','-ec','while test ! -e /gate/start; do sleep .1; done');
            volumeMounts=@(@{name='gate';mountPath='/gate'})
        })); containers=@((Bind-Container 'platform' $platformImage 65532 $platformSettings));volumes=$volumes
    }
    for ($tries=0;$tries -lt 40;$tries++) {
        $current = Kube -n $namespace get pod platform -o json | ConvertFrom-Json
        if ($current.status.initContainerStatuses -and $current.status.initContainerStatuses[0].state.running) { break }
        Start-Sleep -Milliseconds 500
    }
    if ($current.metadata.uid -cne $platform.metadata.uid -or !$current.status.initContainerStatuses[0].state.running -or
        $current.status.initContainerStatuses[0].imageID -cne $voiceImage -or $current.spec.hostNetwork -or
        @($current.spec.hostAliases).Count -ne 1 -or $current.spec.hostAliases[0].ip -cne $pgIP -or
        @($current.spec.hostAliases[0].hostnames).Count -ne 1 -or $current.spec.hostAliases[0].hostnames[0] -cne $postgresHost) {
        throw 'The exact disposable Platform pod or fixed host alias is unavailable.'
    }
    $ip = Bind-IPv4 $current.status.podIP
    $roleList = ($auth.Values | Sort-Object) -join ','
    $hba = @'
set -eu
printf '%s\n' 'host poutine_v2 __ROLES__ __PLATFORM__/32 scram-sha-256' > /station-db/data/pg_hba.bind
cat /station-db/data/pg_hba.conf >> /station-db/data/pg_hba.bind
mv /station-db/data/pg_hba.bind /station-db/data/pg_hba.conf
export PGPASSWORD=$(cat /station-db/pg-password)
test "$(psql -XqAt -w -U v2_bootstrap -d poutine_v2 -c 'SELECT pg_reload_conf()')" = t
'@
    Bind-Exec 'postgres' 'postgres' ($hba.Replace('__ROLES__',$roleList).Replace('__PLATFORM__',$ip)) | Out-Null
    $verify = @'
set -eu
test "$(getent ahostsv4 '__HOST__' | awk '{print $1}' | sort -u)" = '__SCRATCH__'
timeout 2 /bin/bash -c 'exec 3<>/dev/tcp/$1/5432' sh '__SCRATCH__'
if timeout 1 /bin/bash -c 'exec 3<>/dev/tcp/$1/5432' sh '__INSTALLED__' 2>/dev/null; then exit 1; fi
touch /gate/start
'@
    Bind-Exec 'platform' 'gate' ($verify.Replace('__HOST__',$postgresHost).Replace('__SCRATCH__',$pgIP).Replace('__INSTALLED__',$installedIP)) | Out-Null
    & $kubectl @scope -n $namespace wait --for=condition=Ready pod/platform --timeout=30s | Out-Null
    if ($LASTEXITCODE -ne 0) {
        Kube -n $namespace logs pod/platform -c platform --tail=12 2>$null | Write-Host
        throw 'Exact independent Platform did not become ready.'
    }
    $current = Kube -n $namespace get pod platform -o json | ConvertFrom-Json
    $reportedImage = $current.status.containerStatuses[0].imageID
    if ($current.metadata.uid -cne $platform.metadata.uid -or $current.status.podIP -cne $ip -or
        ($reportedImage -cnotmatch "@sha256:$platformManifest`$" -and $reportedImage -cne "sha256:$platformConfig") -or
        $current.status.containerStatuses[0].restartCount -ne 0) { throw 'Unexpected exact Platform candidate runtime identity.' }
    $proof = Invoke-PhysicalSQL "SELECT (SELECT system_identifier FROM pg_control_system())::text='$($identity[0])'
        AND count(DISTINCT usename) FILTER (WHERE usename IN ('v2_routing','v2_callback_enrollment_executor_local',
            'v2_callback_browser_link_control'))=3
        AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE client_addr IS NOT NULL AND client_addr<>'$ip'::inet)
        FROM pg_stat_activity WHERE client_addr='$ip'::inet AND datname='poutine_v2';"
    if ($proof -cne 't') { throw 'Independent PostgreSQL did not witness the exact Platform sessions.' }
    Write-Host "Verified candidate Platform on scratch PostgreSQL system $($identity[0]); installed PostgreSQL TCP was denied."
    return $ip
}

function Bind-StartLauncher {
    $prepareInputs = @'
set -eu
umask 027
mkdir -m 02750 /stage/plan /stage/tls /stage/bin
for name in ca.crt tls.crt tls.key; do
    cp "/input/$name" "/stage/tls/$name"
    chmod 0440 "/stage/tls/$name"
done
'@
    $launcher = Bind-Pod 'launcher' @{
        initContainers=@((Bind-Container 'prepare' $voiceImage 65532 @{command=@('/bin/sh','-ec',$prepareInputs);
            volumeMounts=@(@{name='stage';mountPath='/stage'},@{name='launcher-tls';mountPath='/input';readOnly=$true})}));
        containers=@(
            (Bind-Container 'stage' $voiceImage 65532 @{command=@('/bin/sleep','180');volumeMounts=@(@{name='stage';mountPath='/stage'})}),
            (Bind-Container 'actor' $voiceImage 65547 @{
                command=@('/bin/sleep','180');
                volumeMounts=@(@{name='stage';subPath='plan';mountPath='/station-enrollment-plan';readOnly=$true},
                    @{name='stage';subPath='tls';mountPath='/station-enrollment-tls';readOnly=$true},
                    @{name='stage';subPath='bin';mountPath='/launcher-bin';readOnly=$true})
            })
        );volumes=@(@{name='stage';emptyDir=@{medium='Memory';sizeLimit='32Mi'}},
            @{name='launcher-tls';secret=@{secretName='bind-launcher-tls';defaultMode=288}});
    }
    Kube -n $namespace wait --for=condition=Ready pod/launcher --timeout=30s | Out-Null
    $current = Kube -n $namespace get pod launcher -o json | ConvertFrom-Json
    if ($current.metadata.uid -cne $launcher.metadata.uid -or $current.spec.hostNetwork -or
        @($current.status.containerStatuses | Where-Object imageID -cne $voiceImage).Count) {
        throw 'The exact launcher fixture identity changed.'
    }
    if ((Get-FileHash -LiteralPath (Join-Path $candidateRoot 'voicewatch') -Algorithm SHA256).Hash.ToLowerInvariant() -cne $launcherSHA) {
        throw 'Exact launcher candidate bytes changed.'
    }
    Push-Location $candidateRoot
    try { Kube -n $namespace cp 'voicewatch' 'launcher:/stage/bin/voicewatch' -c stage --no-preserve=true | Out-Null }
    finally { Pop-Location }
    Bind-Exec 'launcher' 'stage' ("chmod 0550 /stage/bin/voicewatch" + "`n" +
        'test "$(sha256sum /stage/bin/voicewatch | cut -d '' '' -f1)" = ' + "'$launcherSHA'") | Out-Null
}

function Invoke-ComposedBrowserBind([string] $PhysicalReceipt, [string] $EnrollmentReceipt) {
    Write-Output 'Checking scratch readiness and Browser binding receipts.'
    Bind-CheckPrerequisites $PhysicalReceipt
    Write-Output 'Verified scratch readiness and Browser binding receipt, including role and ACL fences.'
    $pg = Kube -n $namespace get pod postgres -o json | ConvertFrom-Json
    $pgIP = Bind-IPv4 $pg.status.podIP
    $installedIP = Bind-IPv4 (Kube -n $installed get pod postgres-0 -o 'jsonpath={.status.podIP}')
    if ($pgIP -ceq $installedIP -or $pg.spec.hostNetwork -or $identity[0] -ceq '7714077369538420775') {
        throw 'PostgreSQL socket target is outside the independent bind fixture.'
    }
    Bind-Policy 'platform-pg' 'platform' 'postgres' 5432
    Bind-Policy 'platform-redis' 'platform' 'redis' 6379
    Bind-Policy 'launcher-private' 'launcher' 'platform' 9443
    $policies = Kube -n $namespace get networkpolicies -o json | ConvertFrom-Json
    $expectedPolicies = 'deny,launcher-private-in,launcher-private-out,platform-pg-in,platform-pg-out,platform-redis-in,platform-redis-out'
    if ((($policies.items.metadata.name | Sort-Object) -join ',') -cne $expectedPolicies) {
        throw 'Unexpected network policy in bind namespace.'
    }

    $work = Join-Path $candidateRoot $namespace
    New-Item -ItemType Directory -Path $work | Out-Null
    $browser = $null
    $forward = $null
    try {
        $pkiSource = Join-Path $repo 'deploy/voice/callback332/composed-browser-bind-pki.go'
        $priorGo = @{}
        $offlineGo = @{GO111MODULE='off';GOTOOLCHAIN='local';GOENV='off';GOPROXY='off';GOSUMDB='off';
            GOCACHE=(Join-Path $repo 'bin/projectpoutine-v2/go-cache')}
        try {
            foreach ($key in $offlineGo.Keys) {
                $priorGo[$key] = [Environment]::GetEnvironmentVariable($key)
                [Environment]::SetEnvironmentVariable($key,$offlineGo[$key])
            }
            $pins = & go.exe run $pkiSource $work | ConvertFrom-Json
        } finally {
            foreach ($key in $priorGo.Keys) { [Environment]::SetEnvironmentVariable($key,$priorGo[$key]) }
        }
        if ($LASTEXITCODE -ne 0 -or $pins.chromePin -cnotmatch '^[A-Za-z0-9+/]{43}=$' -or
            $pins.serverPin -cnotmatch '^[a-f0-9]{64}$' -or $pins.launcherPin -cnotmatch '^[a-f0-9]{64}$') {
            throw 'Could not create isolated bind contract pins.'
        }
        Write-Output 'Generated isolated public, voice-server, and launcher trust material.'
        $auth = @{
            IDENTITY_DB='v2_identity';ROUTING_DB='v2_routing';WORKFLOW_DB='v2_workflow';CHAT_DB='v2_chat';
            OPS_SCOPE_DB='v2_ops_scope';OPS_SUPERVISOR_DB='v2_ops_supervisor';OPS_REPORTING_DB='v2_ops_reporting';
            QUALITY_DB='v2_quality';SMS_DB='v2_sms';V2_CALLBACK_ENROLLMENT_DB='v2_callback_enrollment_executor_local';
            V2_CALLBACK_BROWSER_BINDING_DB='v2_callback_browser_link_control'
        }
        $credentials = @{}
        $roleSQL = foreach ($entry in $auth.GetEnumerator()) {
            $password = New-BindHex
            $credentials[$entry.Key] = "postgres://$($entry.Value):$password@${postgresHost}:5432/poutine_v2?sslmode=disable"
            $login = if ($entry.Key -clike 'V2_*') { 'LOGIN ' } else { '' }
            "ALTER ROLE $($entry.Value) ${login}PASSWORD '$password';"
        }
        foreach ($key in @('MATCH_REDIS_PASSWORD','WORKFLOW_RUN_KEY','VOICEMAIL_MEDIA_KEY','SMS_FIXTURE_KEY')) { $credentials[$key] = New-BindHex }
        Invoke-PhysicalSQL ("BEGIN;`n" + ($roleSQL -join "`n") + "`nCOMMIT;") | Out-Null
        Bind-Secret 'bind-platform-env' $credentials
        Bind-Secret 'bind-public-tls' @{'tls.crt'=[IO.File]::ReadAllText("$work/public.crt");'tls.key'=[IO.File]::ReadAllText("$work/public.key")}
        Bind-Secret 'bind-server-tls' @{'tls.crt'=[IO.File]::ReadAllText("$work/server.crt");'tls.key'=[IO.File]::ReadAllText("$work/server.key");
            'ca.crt'=[IO.File]::ReadAllText("$work/legacy-ca.crt");'enrollment-ca.crt'=[IO.File]::ReadAllText("$work/launcher-ca.crt")}
        Bind-Secret 'bind-launcher-tls' @{'tls.crt'=[IO.File]::ReadAllText("$work/launcher.crt");'tls.key'=[IO.File]::ReadAllText("$work/launcher.key");
            'ca.crt'=[IO.File]::ReadAllText("$work/server-ca.crt")}
        $redisDigest = Get-PhysicalBytesDigest ([Text.Encoding]::ASCII.GetBytes($credentials.MATCH_REDIS_PASSWORD))
        Bind-Secret 'bind-redis-auth' @{'users.acl'="user default off`nuser v2_matcher reset on #$redisDigest ~poutine:v2:match:* +ping +eval +set`n"}
        Write-Output 'Installed disposable transport and matcher credentials in the scratch namespace.'

        $saltHex = New-BindHex 16
        $agentPassword = New-BindHex 24
        $salt = [byte[]]@(for ($i=0; $i -lt 32; $i+=2) { [Convert]::ToByte($saltHex.Substring($i,2),16) })
        $derive = [Security.Cryptography.Rfc2898DeriveBytes]::new($agentPassword,$salt,600000,[Security.Cryptography.HashAlgorithmName]::SHA256)
        try { $agentHash = ([BitConverter]::ToString($derive.GetBytes(32))).Replace('-','').ToLowerInvariant() } finally { $derive.Dispose() }
        $seed = Bind-RunSQLFile 'ComposedBrowserBindSeed.sql' @{
            scratch_system=$identity[0];launcher_digest=$pins.launcherPin;agent_salt=$saltHex;agent_hash=$agentHash
        }
        $fields = $seed -split '\|'
        if ($fields.Count -ne 13 -or @(($fields[0..5] + $fields[7..10] + @($fields[12])) -cnotmatch '^[a-f0-9-]{36}$').Count -or
            $fields[6] -cnotmatch '^[a-z0-9+_.-]+@example\.invalid$' -or $fields[11] -cnotmatch '^hqa-[a-f0-9-]{36}$') {
            throw 'Invalid independent Browser seed receipt.'
        }
        $tenant,$generation,$voicePod,$core,$boot,$interaction,$email,$prepare,$runtime,$native,$grant,$slug,$agentId = $fields
        Write-Output 'Seeded one scratch callback and authority with epoch zero. Starting exact Platform.'
        $platformIP = Bind-StartPlatform $tenant $generation $EnrollmentReceipt
        Write-Output 'Staging exact launcher.'
        Bind-StartLauncher
        $denied = Bind-Pod 'unselected' @{containers=@((Bind-Container 'probe' $voiceImage 65532 @{command=@('/bin/sleep','120')}))}
        Kube -n $namespace wait --for=condition=Ready pod/unselected --timeout=20s | Out-Null
        $networkProbe = @'
set -eu
if timeout 1 /bin/bash -c 'exec 3<>/dev/tcp/$1/9443' sh '__PLATFORM__' 2>/dev/null; then exit 1; fi
if timeout 1 /bin/bash -c 'exec 3<>/dev/tcp/$1/5432' sh '__PG__' 2>/dev/null; then exit 1; fi
'@
        Bind-Exec 'unselected' 'probe' ($networkProbe.Replace('__PLATFORM__',$platformIP).Replace('__PG__',$pgIP)) | Out-Null
        Write-Output 'Unselected scratch actor could not reach PostgreSQL or the private Platform listener.'

        if (@([Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners() |
            Where-Object Port -eq 28443).Count) { throw 'The required Chrome loopback port is already in use.' }
        $quoted = ($scope | ForEach-Object { '"' + $_ + '"' }) -join ' '
        $forward = Bind-Process $kubectl "$quoted -n $namespace port-forward --address 127.0.0.1 pod/platform 28443:8443" $false
        $listen = $forward.StandardOutput.ReadLineAsync()
        if (!$listen.Wait(10000) -or $listen.Result -cnotmatch '^Forwarding from 127\.0\.0\.1:28443') {
            throw 'Exact scratch loopback Chrome bridge did not start.'
        }
        $node = (Get-Command node.exe).Source
        Assert-BindPublicTLS $node $pins.chromePin
        $browser = Bind-Process $node ('"' + $browserScript + '"') $true
        Bind-SendBrowser $browser @{event='init';origin='https://localhost:28443';certPin=$pins.chromePin;
            tenantSlug=$slug;email=$email;password=$agentPassword;interaction=$interaction;chromePath=$ChromePath}
        $paused = Bind-ReadBrowser $browser 'reservePaused' 25
        if ($paused.requestId -cnotmatch '^[a-f0-9-]{36}$' -or $paused.interactionId -cne $interaction) {
            throw 'Chrome paused a different Reserve scope.'
        }
        Write-Output 'Chrome paused its unchanged Reserve request before the application handler.'
        $prearm = Bind-RunSQLFile 'ComposedBrowserBindPrearm.sql' @{scratch_system=$identity[0];tenant=$tenant;
            interaction=$interaction;agent=$agentId;reserve_request=$paused.requestId;prepare_request=$prepare;
            runtime=$runtime;native_request=$native;adapter_grant=$grant}
        if ($prearm -cne $paused.requestId) { throw 'The isolated prearm did not retain the unchanged Chrome Reserve UUID.' }
        Bind-SendBrowser $browser @{event='releaseReserve'}
        $reserved = Bind-ReadBrowser $browser 'reserved' 10
        if ($reserved.attemptId -cnotmatch '^[a-f0-9-]{36}$' -or $reserved.interactionId -cne $interaction -or
            [string]$reserved.deadline -cnotmatch '^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z$') {
            throw 'Chrome returned an invalid original reservation receipt.'
        }
        Write-Output 'Chrome received the exact ordinary reservation with its original cutoff.'
        $plan = [ordered]@{tenant=$tenant;attempt=$reserved.attemptId;request=$prepare;reserveRequest=$paused.requestId;
            generation=$generation;pod=$voicePod;core=$core;adapterBoot=$boot;endpoint="${platformIP}:9443";
            serverSha256=$pins.serverPin;clientSha256=$pins.launcherPin;deadline=$reserved.deadline} | ConvertTo-Json -Compress
        $bytes = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($plan))
        $publish = @'
set -eu
umask 027
test ! -e /stage/plan/plan.json
printf '%s' '__BYTES__' | base64 -d > /stage/plan/next
chmod 0440 /stage/plan/next
mv /stage/plan/next /stage/plan/plan.json
'@
        Bind-Exec 'launcher' 'stage' ($publish.Replace('__BYTES__',$bytes)) | Out-Null
        try { $launched = Kube -n $namespace exec launcher -c actor '--' /launcher-bin/voicewatch station-enroll-callback }
        catch {
            $state = Invoke-PhysicalSQL "SELECT (SELECT count(*) FROM v2_voice.callback_enrollment_qa_receipts),
                (SELECT count(*) FROM v2_voice.callback_enrollment_qa_promotions);"
            Write-Output "Launcher failure scratch counts for preparation and promotion were $state."
            throw
        }
        if ($launched -cne 'STATION_CALLBACK_ENROLLMENT promoted') { throw 'The actual voicewatch launcher did not acknowledge exact promotion.' }
        Write-Output 'The real launcher acknowledged exact private scope promotion.'
        Bind-SendBrowser $browser @{event='promotionCommitted'}
        $bound = Bind-ReadBrowser $browser 'bound' 12
        if ($bound.attemptId -cne $reserved.attemptId -or $bound.interactionId -cne $interaction -or
            $bound.deadline -cne $reserved.deadline -or $bound.requestId -cnotmatch '^[a-f0-9-]{36}$' -or
            $bound.offerSha256 -cnotmatch '^[a-f0-9]{64}$' -or $bound.revision -notmatch '^[1-9][0-9]*$') {
            throw 'Chrome Connect did not retain the exact promoted binding scope.'
        }
        $readback = Bind-RunSQLFile 'ComposedBrowserBindReadback.sql' @{scratch_system=$identity[0];tenant=$tenant;agent=$agentId;
            interaction=$interaction;attempt=$reserved.attemptId;browser_request=$bound.requestId;digest=$bound.offerSha256;
            runtime=$runtime;reserve_request=$paused.requestId;deadline=$reserved.deadline;prepare_request=$prepare}
        if ($readback -cne 't') { throw 'Independent PostgreSQL did not confirm the exact bound epoch, digest, cutoff, and empty native authority.' }
        Write-Output 'Independent PostgreSQL confirmed Chrome bound epoch one and the exact SDP digest.'
        $revoked = Bind-RunSQLFile 'ComposedBrowserBindRevoke.sql' @{scratch_system=$identity[0];tenant=$tenant;generation=$generation;attempt=$reserved.attemptId}
        if ($revoked -cne 't') { throw 'Independent PostgreSQL did not confirm the exact before-cutoff binding revocation.' }
        Bind-SendBrowser $browser @{event='revocationCommitted'}
        $fenced = Bind-ReadBrowser $browser 'revoked' 10
        if ($fenced.attemptId -cne $reserved.attemptId -or $fenced.requestId -cne $bound.requestId -or $fenced.deadline -cne $bound.deadline -or
            !$browser.WaitForExit(4000) -or $browser.ExitCode -ne 0) { throw 'Chrome original and sibling session revocation proof did not complete.' }
        Write-Output 'Exact composed signed-in Reserve, private mTLS launcher, and Chrome bind passed. PostgreSQL confirmed the bound epoch, digest, cutoff, before-cutoff revocation, and empty native authority.'
    } finally {
        if ($browser -and !$browser.HasExited) {
            $browser.StandardInput.Close()
            [void]$browser.WaitForExit(2000)
        }
        foreach ($process in @($browser,$forward)) {
            if ($process) {
                if (!$process.HasExited) { $process.Kill(); $process.WaitForExit() }
                $process.Dispose()
            }
        }
        foreach ($name in @('public.crt','public.key','server.crt','server.key','launcher.crt','launcher.key','server-ca.crt','launcher-ca.crt','legacy-ca.crt')) {
            $path = Join-Path $work $name
            if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path -Force }
        }
        Remove-Item -LiteralPath $work
    }
}

if (!(Test-Path -LiteralPath $browserScript) -or !(Test-Path -LiteralPath $ChromePath)) {
    throw 'The approved Chrome harness and binary must be available before creating fixture resources.'
}
& (Join-Path $PSScriptRoot 'Test-CallbackPhysicalReleaseSQL.ps1') -ComposedBrowserBind {
    param($PhysicalReceipt, $EnrollmentReceipt)
    Invoke-ComposedBrowserBind $PhysicalReceipt $EnrollmentReceipt
}
