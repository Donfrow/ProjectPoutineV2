[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^sha256:[0-9a-f]{64}$')][string] $QualificationImageDigest
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$kubectl = (Get-Command kubectl.exe -ErrorAction Stop).Source
$go = (Get-Command go.exe -ErrorAction Stop).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'voice-end-transport-' + [Guid]::NewGuid().ToString('N').Substring(0, 12)
$scratch = Join-Path $runtime $namespace
$copyDir = "bin/projectpoutine-v2/$namespace"
$remote = '/tmp/end-transport'
$database = 'ppv2_offer_qa_end_transport'
$workerRole = 'v2_callback_physical_end_worker_qa'
$candidate = "docker.io/projectpoutine-v2/voice@$QualificationImageDigest"
$postgresImage = 'docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$namespaceCreated = $false

function Invoke-EndTransportKube {
    param([Parameter(ValueFromPipeline)][string] $InputText, [Parameter(ValueFromRemainingArguments)][string[]] $Command)
    process {
        if ($PSBoundParameters.ContainsKey('InputText')) {
            $InputText | & $kubectl --kubeconfig $kubeconfig --context $context @Command
        } else {
            & $kubectl --kubeconfig $kubeconfig --context $context @Command
        }
        if ($LASTEXITCODE -ne 0) { throw "Disposable callback End transport command failed ($($Command[0]))." }
    }
}

function New-EndTransportSecretValue {
    $random = [Security.Cryptography.RandomNumberGenerator]::Create()
    try {
        $bytes = New-Object byte[] 32
        $random.GetBytes($bytes)
        return ([BitConverter]::ToString($bytes)).Replace('-', '').ToLowerInvariant()
    } finally { $random.Dispose() }
}

function New-EndTransportPod([string] $Name, [string] $Role) {
    @{
        apiVersion = 'v1'; kind = 'Pod'; metadata = @{name = $Name; namespace = $namespace; labels = @{fixture = $namespace; actor = $Role}}
        spec = @{automountServiceAccountToken = $false; enableServiceLinks = $false; restartPolicy = 'Never'; activeDeadlineSeconds = 240;
            securityContext = @{fsGroup = 65532};
            containers = @(@{name = 'probe'; image = $candidate; imagePullPolicy = 'Never'; command = @('/bin/sh','-ec','exec sleep 240');
                securityContext = @{runAsUser = 65532; runAsGroup = 65532; runAsNonRoot = $true; readOnlyRootFilesystem = $true;
                    allowPrivilegeEscalation = $false; capabilities = @{drop = @('ALL')}};
                volumeMounts = @(@{name = 'probe'; mountPath = $remote});
                resources = @{requests = @{cpu = '25m'; memory = '16Mi'}; limits = @{cpu = '500m'; memory = '96Mi'}}});
            volumes = @(@{name = 'probe'; emptyDir = @{sizeLimit = '48Mi'}})}
    }
}

function Invoke-EndTransportShell([string] $Pod, [string] $Container, [string] $Script) {
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n")))
    Invoke-EndTransportKube -Command @('-n',$namespace,'exec',$Pod,'-c',$Container,'--','sh','-ec',"printf %s $encoded | base64 -d | sh -se")
}

function Invoke-EndTransportProbe([string] $Pod, [ValidateSet('prepare','authorized','denied')][string] $Mode, [string] $IP = '') {
    if ($IP -and $IP -cnotmatch '^[0-9]+(?:\.[0-9]+){3}$') { throw 'Invalid disposable probe address.' }
    $command = 'V2_CALLBACK_END_TRANSPORT_QA=__MODE__ V2_CALLBACK_END_TRANSPORT_QA_IP=__IP__ __ROOT__/probe -test.run ''^TestCallbackPhysicalEndTransportAcrossPods$'' -test.v -test.timeout 30s'
    Invoke-EndTransportShell $Pod 'probe' ($command.Replace('__MODE__',$Mode).Replace('__IP__',$IP).Replace('__ROOT__',$remote))
}

try {
    if (!(Test-Path -LiteralPath $kubeconfig)) { throw 'The existing V2 lab kubeconfig is required.' }
    New-Item -ItemType Directory -Path $scratch | Out-Null
    $binary = Join-Path $scratch 'probe'
    $module = Join-Path $scratch 'transport.mod'
    Copy-Item -LiteralPath (Join-Path $root 'go.mod') -Destination $module
    Copy-Item -LiteralPath (Join-Path $root 'go.sum') -Destination (Join-Path $scratch 'transport.sum')
    $goSettings = @{GOOS = 'linux'; GOARCH = 'amd64'; CGO_ENABLED = '0'; GOCACHE = (Join-Path $runtime 'go-cache');
        GOMODCACHE = (Join-Path $runtime 'go-module-cache'); GOTOOLCHAIN = 'local'; GOPROXY = 'off'; GOSUMDB = 'off';
        GOENV = 'off'; GOWORK = 'off'; GOFLAGS = ''}
    $savedGo = @{}
    foreach ($name in $goSettings.Keys) { $savedGo[$name] = [Environment]::GetEnvironmentVariable($name) }
    try {
        foreach ($name in $goSettings.Keys) { [Environment]::SetEnvironmentVariable($name, $goSettings[$name]) }
        $env:GOOS = 'linux'
        $env:GOARCH = 'amd64'
        $env:CGO_ENABLED = '0'
        Push-Location $root
        try {
            & $go test -mod=mod "-modfile=$module" -c -trimpath -tags callbackendtransportqa -o $binary ./cmd/platform
            if ($LASTEXITCODE -ne 0) { throw 'Could not build the disposable Linux endpoint probe.' }
        } finally { Pop-Location }
    } finally { foreach ($name in $savedGo.Keys) { [Environment]::SetEnvironmentVariable($name, $savedGo[$name]) } }
    $compiled = [IO.File]::OpenRead($binary)
    try {
        $header = New-Object byte[] 20
        if ($compiled.Read($header, 0, $header.Length) -ne $header.Length -or
            ([BitConverter]::ToString($header[0..5]) -cne '7F-45-4C-46-02-01') -or
            ([BitConverter]::ToString($header[18..19]) -cne '3E-00')) {
            throw 'Go did not produce a Linux amd64 ELF probe.'
        }
    } finally { $compiled.Dispose() }
    $hash = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
    Invoke-EndTransportKube -Command @('create','namespace',$namespace) | Out-Null
    $namespaceCreated = $true

    $receiver = New-EndTransportPod 'receiver' 'receiver'
    $receiver.spec.containers[0].env = @(
        @{name = 'END_QA_WORKER_PASSWORD'; valueFrom = @{secretKeyRef = @{name = 'credentials'; key = 'worker'}}},
        @{name = 'V2_CALLBACK_PHYSICAL_END_CLIENT_CA'; value = "$remote/certs/server/end-ca.pem"}
    )
    $receiver.spec.containers += @{
        name = 'postgres'; image = $postgresImage; imagePullPolicy = 'Never'; args = @('-c','listen_addresses=127.0.0.1');
        env = @(@{name = 'POSTGRES_DB'; value = $database}, @{name = 'POSTGRES_USER'; value = 'station_qa'},
            @{name = 'PGOPTIONS'; value = '-c client_min_messages=warning'},
            @{name = 'POSTGRES_PASSWORD'; valueFrom = @{secretKeyRef = @{name = 'credentials'; key = 'bootstrap'}}},
            @{name = 'END_QA_WORKER_PASSWORD'; valueFrom = @{secretKeyRef = @{name = 'credentials'; key = 'worker'}}});
        resources = @{requests = @{cpu = '100m'; memory = '128Mi'}; limits = @{cpu = '2'; memory = '384Mi'}};
        volumeMounts = @(@{name = 'database'; mountPath = '/var/lib/postgresql/data'});
        readinessProbe = @{exec = @{command = @('pg_isready','-h','127.0.0.1','-U','station_qa','-d',$database)}; periodSeconds = 1; failureThreshold = 30}
    }
    $receiver.spec.volumes += @{name = 'database'; emptyDir = @{sizeLimit = '256Mi'}}
    $objects = @(
        @{apiVersion = 'v1'; kind = 'Secret'; metadata = @{name = 'credentials'; namespace = $namespace};
            stringData = @{bootstrap = (New-EndTransportSecretValue); worker = (New-EndTransportSecretValue)}},
        @{apiVersion = 'v1'; kind = 'Service'; metadata = @{name = 'receiver'; namespace = $namespace};
            spec = @{type = 'ClusterIP'; selector = @{fixture = $namespace; actor = 'receiver'}; ports = @(@{port = 9443; targetPort = 9443; protocol = 'TCP'})}},
        @{apiVersion = 'networking.k8s.io/v1'; kind = 'NetworkPolicy'; metadata = @{name = 'receiver'; namespace = $namespace};
            spec = @{podSelector = @{matchLabels = @{fixture = $namespace; actor = 'receiver'}}; policyTypes = @('Ingress');
                ingress = @(@{from = @(@{podSelector = @{matchLabels = @{fixture = $namespace; actor = 'authorized'}}}); ports = @(@{port = 9443; protocol = 'TCP'})})}},
        $receiver, (New-EndTransportPod 'worker' 'authorized'), (New-EndTransportPod 'control' 'denied')
    )
    $manifest = @{apiVersion = 'v1'; kind = 'List'; items = $objects} | ConvertTo-Json -Depth 20 -Compress
    $manifest | Invoke-EndTransportKube -Command @('-n',$namespace,'apply','-f','-') | Out-Null
    Invoke-EndTransportKube -Command @('-n',$namespace,'wait','--for=condition=Ready','pod/receiver','pod/worker','pod/control','--timeout=60s') | Out-Null
    $ip = (Invoke-EndTransportKube -Command @('-n',$namespace,'get','service','receiver','-o','jsonpath={.spec.clusterIP}')).Trim()
    if ($ip -cnotmatch '^[0-9]+(?:\.[0-9]+){3}$') { throw 'The disposable ClusterIP must be numeric IPv4.' }
    Push-Location $root
    try {
        foreach ($pod in @('receiver','worker','control')) {
            $target = "${pod}:$remote/probe"
            Invoke-EndTransportKube -Command @('-n',$namespace,'cp',"$copyDir/probe",$target,'-c','probe','--no-preserve=true') | Out-Null
            $check = @'
test "$(uname -m)" = x86_64
test "$(od -An -v -tx1 -N6 __ROOT__/probe | tr -d ' \n')" = 7f454c460201
test "$(od -An -v -tx1 -j18 -N2 __ROOT__/probe | tr -d ' \n')" = 3e00
test "$(sha256sum __ROOT__/probe | cut -d ' ' -f 1)" = __HASH__
chmod 0500 __ROOT__/probe
mkdir -p __ROOT__/certs
'@
            Invoke-EndTransportShell $pod 'probe' ($check.Replace('__ROOT__',$remote).Replace('__HASH__',$hash)) | Out-Null
        }
        Invoke-EndTransportProbe 'worker' 'prepare' | Out-Null
        Invoke-EndTransportKube -Command @('-n',$namespace,'cp',"worker:$remote/certs/server","$copyDir/certs",'-c','probe','--no-preserve=true') | Out-Null
        Invoke-EndTransportKube -Command @('-n',$namespace,'cp',"$copyDir/certs","receiver:$remote/certs/server",'-c','probe','--no-preserve=true') | Out-Null
        Invoke-EndTransportShell 'worker' 'probe' "rm -rf $remote/certs/server" | Out-Null
    } finally { Pop-Location }

    $roles = 'CREATE ROLE v2_schema_owner NOLOGIN; CREATE ROLE v2_operator NOLOGIN; CREATE ROLE v2_identity NOLOGIN; CREATE ROLE v2_routing NOLOGIN; CREATE ROLE v2_workflow NOLOGIN; CREATE ROLE v2_chat NOLOGIN;'
    $migrations = @('identity','routing','workflowauthor','voice') | ForEach-Object { "internal/$_/schema.sql" }
    $migrations += @('callback_station_service','callback_browser_station_link_pilot','callback_recipient_eligibility_pilot',
        'callback_custody_transfer_pilot','callback_physical_park_proof_pilot','callback_physical_bridge_grant_pilot','callback_physical_pickup_pilot',
        'callback_physical_connected_lease_pilot','callback_physical_connected_broker_pilot','callback_physical_end_pilot',
        'callback_physical_terminal_wrap_pilot','callback_physical_connected_end_pilot','callback_physical_end_dispatch_pilot') | ForEach-Object { "internal/voice/$_.sql" }
    $sql = @($roles) + @($migrations | ForEach-Object { Get-Content -LiteralPath (Join-Path $root $_) -Raw -Encoding UTF8 })
    ($sql -join "`n") | Invoke-EndTransportKube -Command @('-n',$namespace,'exec','-i','receiver','-c','postgres','--','psql','-Xq','-1','-v','ON_ERROR_STOP=1','-U','station_qa','-d',$database,'-f','-') | Out-Null
    $setRole = @'
psql -Xq -v ON_ERROR_STOP=1 -v "worker_password=$END_QA_WORKER_PASSWORD" -U station_qa -d ppv2_offer_qa_end_transport <<'SQL'
ALTER ROLE v2_callback_physical_end_worker_qa PASSWORD :'worker_password';
SQL
'@
    Invoke-EndTransportShell 'receiver' 'postgres' $setRole | Out-Null
    $start = @'
export V2_CALLBACK_END_TRANSPORT_QA=server
export V2_CALLBACK_PHYSICAL_END_WORKER_DB="postgres://v2_callback_physical_end_worker_qa:$END_QA_WORKER_PASSWORD@127.0.0.1:5432/ppv2_offer_qa_end_transport?sslmode=disable"
nohup /tmp/end-transport/probe -test.run '^TestCallbackPhysicalEndTransportAcrossPods$' -test.v -test.timeout 100s </dev/null >/tmp/end-transport/receiver.log 2>&1 &
for attempt in $(seq 1 25); do
    if grep -q CALLBACK_END_TRANSPORT_SERVER_READY /tmp/end-transport/receiver.log; then exit 0; fi
    sleep 0.25
done
cat /tmp/end-transport/receiver.log
exit 1
'@
    Invoke-EndTransportShell 'receiver' 'probe' $start | Out-Null
    Invoke-EndTransportProbe 'worker' 'authorized' $ip
    Invoke-EndTransportProbe 'control' 'denied' $ip
    Write-Output 'The disposable ClusterIP admitted the End worker for one empty dispatch, refused cross-purpose certificates, and blocked the unselected pod.'
} catch {
    if ($namespaceCreated) {
        try {
            $readLog = "test ! -f $remote/receiver.log || tail -n 30 $remote/receiver.log"
            Invoke-EndTransportShell 'receiver' 'probe' $readLog
        } catch { Write-Output 'The disposable receiver log was unavailable.' }
    }
    throw
} finally {
    try {
        if ($namespaceCreated) {
            Invoke-EndTransportKube -Command @('delete','namespace',$namespace,'--wait=true','--timeout=85s') | Out-Null
        }
    } finally {
        if (Test-Path -LiteralPath $scratch) {
            $resolved = (Resolve-Path -LiteralPath $scratch).Path
            $intended = (Join-Path (Resolve-Path -LiteralPath $runtime).Path $namespace)
            if ($resolved -cne $intended -or (Split-Path -Leaf $resolved) -cnotmatch '^voice-end-transport-[0-9a-f]{12}$') {
                throw 'The disposable local files escaped their expected directory.'
            }
            Remove-Item -LiteralPath $resolved -Recurse -Force
        }
    }
}
