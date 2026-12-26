[CmdletBinding()]
param(
    [switch]$EnableConnectors,
    [switch]$DisableConnectors,
    [string[]]$ImapsIP = @(),
    [string[]]$SmtpsIP = @(),
    [string[]]$WhatsAppIP = @(),
    [switch]$EnableTenantInbound,
    [ValidatePattern('\A[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}\z')]
    [string]$DisposableIVRTenant
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$dockerBin = 'C:/Program Files/Docker/Docker/resources/bin'
$docker = Join-Path $dockerBin 'docker.exe'
$kubectl = Join-Path $dockerBin 'kubectl.exe'
$go = (Get-Command go.exe -CommandType Application).Source
$openssl = 'C:/Program Files/Git/usr/bin/openssl.exe'
$cluster = 'projectpoutine-v2-dev'
$context = "k3d-$cluster"
$server = "$context-server-0"
$namespace = 'projectpoutine-v2'
$repository = 'docker.io/projectpoutine-v2/platform'
$buildId = [Guid]::NewGuid().ToString('N')
$remoteArchive = "/tmp/platform-$buildId.tar"
if (($EnableConnectors -and $DisableConnectors) -or
    (!$EnableConnectors -and ($ImapsIP.Count -or $SmtpsIP.Count -or $WhatsAppIP.Count))) {
    throw 'Choose a single connector mode. Provider pins require -EnableConnectors.'
}

function Invoke-Docker {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw 'V2 Docker command failed.' }
}

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=120s @args
    if ($LASTEXITCODE -ne 0) { throw 'V2 Kubernetes command failed.' }
}

function Invoke-NodeCtr {
    Invoke-Docker exec $server /bin/ctr --namespace k8s.io @args
}

function Get-OtherDockerMetadata {
    $containers = @(Invoke-Docker ps -aq --no-trunc)
    $inventory = [ordered]@{
        containers = @()
        networks = @(Invoke-Docker network ls --no-trunc --format '{{.ID}} {{.Name}}' |
            Where-Object { ($_ -split ' ')[1] -ne $context } | Sort-Object)
        volumes = @(Invoke-Docker volume ls --format '{{.Name}}' |
            Where-Object { $_ -notin @("$cluster-storage", "$context-images") } | Sort-Object)
        kubeconfig = 'absent'
    }
    if ($containers.Count -gt 0) {
        $inventory.containers = @(Invoke-Docker inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}} {{json .HostConfig.PortBindings}} {{json .Mounts}} {{json .NetworkSettings.Networks}}' @containers |
            Where-Object { ($_ -split ' ')[1] -notlike "/$context-*" } | Sort-Object)
    }
    $defaultConfig = Join-Path ([Environment]::GetFolderPath('UserProfile')) '.kube/config'
    if (Test-Path -LiteralPath $defaultConfig) {
        $inventory.kubeconfig = (Get-FileHash -LiteralPath $defaultConfig).Hash
    }
    return ($inventory | ConvertTo-Json -Compress -Depth 5)
}

function Build-PlatformBinary {
    param([string] $Destination)
    $settings = @{
        GOOS = 'linux'; GOARCH = 'amd64'; CGO_ENABLED = '0'; GOENV = 'off'; GOFLAGS = ''
        GOWORK = 'off'; GOTOOLCHAIN = 'local'; GOPROXY = 'off'; GOSUMDB = 'off'; GOTELEMETRY = 'off'
        GOCACHE = (Join-Path $runtime 'go-cache')
        GOMODCACHE = (Join-Path $runtime 'go-module-cache')
    }
    $original = @{}
    Push-Location -LiteralPath $root
    try {
        foreach ($name in $settings.Keys) {
            $original[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
            [Environment]::SetEnvironmentVariable($name, $settings[$name], 'Process')
        }
        & $go build -trimpath -buildvcs=false -ldflags '-s -w -buildid=' -o $Destination ./cmd/platform
        if ($LASTEXITCODE -ne 0) { throw 'Platform binary build failed.' }
    } finally {
        foreach ($name in $original.Keys) {
            [Environment]::SetEnvironmentVariable($name, $original[$name], 'Process')
        }
        Pop-Location
    }
}

function New-PlatformValue {
    $bytes = New-Object byte[] 32
    $generator = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $generator.GetBytes($bytes) } finally { $generator.Dispose() }
    return [BitConverter]::ToString($bytes).Replace('-', '').ToLowerInvariant()
}

function Get-PlatformSecret {
    param([string] $Name)
    $data = Invoke-Kube -n $namespace get secret $Name --ignore-not-found -o json
    if (!$data) { return $null }
    $secret = $data | ConvertFrom-Json
    if ($secret.metadata.labels.'projectpoutine.version' -ne 'v2') { throw "The existing Secret $Name is not V2-owned." }
    return $secret
}

function Set-PlatformSecret {
    param([string] $Name, [hashtable] $Data, [string] $Type = 'Opaque', [string] $Generation = '')
    $encoded = @{}
    foreach ($key in $Data.Keys) {
        $encoded[$key] = [Convert]::ToBase64String([byte[]] $Data[$key])
    }
    $metadata = @{ name = $Name; namespace = $namespace; labels = @{ 'projectpoutine.version' = 'v2' } }
    if ($Generation) { $metadata.annotations = @{ 'projectpoutine.tls-generation' = $Generation } }
    @{ apiVersion = 'v1'; kind = 'Secret'; type = $Type; metadata = $metadata; data = $encoded } |
        ConvertTo-Json -Depth 8 -Compress | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace `
        apply --server-side --field-manager=projectpoutine-v2-platform -f -
    if ($LASTEXITCODE -ne 0) { throw "Could not apply V2 Secret $Name." }
}

function Get-DatabasePassword {
    param($Secret, [string] $Key, [string] $Role)
    $dsn = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($Secret.data.$Key))
    $pattern = '^postgres://' + [regex]::Escape($Role) + ':([a-f0-9]{64})@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$'
    if ($dsn -cnotmatch $pattern) { throw "Unexpected local database configuration for $Role." }
    return $Matches[1]
}

function New-DatabaseDsn {
    param([string] $Role)
    $password = New-PlatformValue
    return [Text.Encoding]::UTF8.GetBytes("postgres://${Role}:$password@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable")
}

function Initialize-Database {
    $operator = Get-PlatformSecret 'platform-operator'
    $tenant = Get-PlatformSecret 'platform-tenant-db'
    $workflow = Get-PlatformSecret 'platform-workflow-db'
    $chat = Get-PlatformSecret 'platform-chat-db'
    $ops = Get-PlatformSecret 'platform-operations-db'
    $quality = Get-PlatformSecret 'platform-quality-db'
    $runSecret = Get-PlatformSecret 'platform-workflow-runs'
    $sms = Get-PlatformSecret 'platform-sms-fixture'
    if (!$operator) {
        Set-PlatformSecret 'platform-operator' @{
            token = [Text.Encoding]::UTF8.GetBytes((New-PlatformValue))
            dsn = (New-DatabaseDsn 'v2_operator')
        }
        $operator = Get-PlatformSecret 'platform-operator'
    }
    if (!$tenant) {
        Set-PlatformSecret 'platform-tenant-db' @{
            identity = (New-DatabaseDsn 'v2_identity')
            routing = (New-DatabaseDsn 'v2_routing')
        }
        $tenant = Get-PlatformSecret 'platform-tenant-db'
    }
    if (!$workflow) {
        Set-PlatformSecret 'platform-workflow-db' @{ dsn = (New-DatabaseDsn 'v2_workflow') }
        $workflow = Get-PlatformSecret 'platform-workflow-db'
    }
    if (!$chat) {
        Set-PlatformSecret 'platform-chat-db' @{ dsn = (New-DatabaseDsn 'v2_chat') }
        $chat = Get-PlatformSecret 'platform-chat-db'
    }
    if (!$ops) {
        Set-PlatformSecret 'platform-operations-db' @{
            scope = (New-DatabaseDsn 'v2_ops_scope')
            supervisor = (New-DatabaseDsn 'v2_ops_supervisor')
            reporting = (New-DatabaseDsn 'v2_ops_reporting')
        }
        $ops = Get-PlatformSecret 'platform-operations-db'
    }
    if (!$quality) {
        Set-PlatformSecret 'platform-quality-db' @{ dsn = (New-DatabaseDsn 'v2_quality') }
        $quality = Get-PlatformSecret 'platform-quality-db'
    }
    if (!$runSecret) {
        Set-PlatformSecret 'platform-workflow-runs' @{ key = [Text.Encoding]::UTF8.GetBytes((New-PlatformValue)) }
        $runSecret = Get-PlatformSecret 'platform-workflow-runs'
    }
    if (!$runSecret.data.key -or [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($runSecret.data.key)) -cnotmatch '^[0-9a-f]{64}$') {
        throw 'The V2 workflow run comparison key is invalid.'
    }
    $voicemailSecret = Get-PlatformSecret 'platform-voicemail-key'
    if (!$voicemailSecret) {
        Set-PlatformSecret 'platform-voicemail-key' @{ key = [Text.Encoding]::UTF8.GetBytes((New-PlatformValue)) }
        $voicemailSecret = Get-PlatformSecret 'platform-voicemail-key'
    }
    if (!$voicemailSecret.data.key -or [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($voicemailSecret.data.key)) -cnotmatch '^[0-9a-f]{64}$') {
        throw 'The V2 local voicemail key is invalid.'
    }
    if (!$sms) {
        Set-PlatformSecret 'platform-sms-fixture' @{
            dsn = (New-DatabaseDsn 'v2_sms')
            key = [Text.Encoding]::UTF8.GetBytes((New-PlatformValue))
        }
        $sms = Get-PlatformSecret 'platform-sms-fixture'
    }
    if (!$sms.data.key -or [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($sms.data.key)) -cnotmatch '^[0-9a-f]{64}$') {
        throw 'The V2 local SMS fixture key is invalid.'
    }
    $roleSetup = @'
BEGIN;
DO $platform_roles$
DECLARE role_name text;
BEGIN
    FOREACH role_name IN ARRAY ARRAY['v2_schema_owner', 'v2_operator', 'v2_identity', 'v2_routing',
        'v2_workflow', 'v2_chat', 'v2_ops_scope', 'v2_ops_supervisor', 'v2_ops_reporting', 'v2_quality', 'v2_sms'] LOOP
        IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = role_name) THEN
            EXECUTE format('CREATE ROLE %I %s NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS',
                role_name, CASE WHEN role_name = 'v2_schema_owner' THEN 'NOLOGIN' ELSE 'LOGIN' END);
        END IF;
        IF EXISTS (SELECT FROM pg_roles WHERE rolname = role_name AND
            (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls
                OR rolcanlogin <> (role_name <> 'v2_schema_owner')))
            OR EXISTS (SELECT FROM pg_auth_members AS grants JOIN pg_roles AS member ON grants.member = member.oid WHERE member.rolname = role_name)
        THEN RAISE EXCEPTION 'Unexpected privileges for a V2 database role'; END IF;
    END LOOP;
END;
$platform_roles$;
ALTER ROLE v2_operator PASSWORD 'OPERATOR_PASSWORD';
ALTER ROLE v2_identity PASSWORD 'IDENTITY_PASSWORD';
ALTER ROLE v2_routing PASSWORD 'ROUTING_PASSWORD';
ALTER ROLE v2_workflow PASSWORD 'WORKFLOW_PASSWORD';
ALTER ROLE v2_chat PASSWORD 'CHAT_PASSWORD';
ALTER ROLE v2_ops_scope PASSWORD 'OPS_SCOPE_PASSWORD';
ALTER ROLE v2_ops_supervisor PASSWORD 'OPS_SUPERVISOR_PASSWORD';
ALTER ROLE v2_ops_reporting PASSWORD 'OPS_REPORTING_PASSWORD';
ALTER ROLE v2_quality PASSWORD 'QUALITY_PASSWORD';
ALTER ROLE v2_sms PASSWORD 'SMS_PASSWORD';
-- The base schema would replace the extended interaction and reservation checks.
DO $guard$
BEGIN
    IF to_regclass('v2_voice.callback_local_deferral_due') IS NOT NULL THEN
        RAISE EXCEPTION 'Installed 3.33 deferral catalog requires a separately qualified upgrade';
    END IF;
END;
$guard$;
GRANT CREATE ON DATABASE poutine_v2 TO v2_schema_owner;
GRANT CONNECT ON DATABASE poutine_v2 TO v2_operator, v2_identity, v2_routing, v2_workflow, v2_chat,
    v2_ops_scope, v2_ops_supervisor, v2_ops_reporting, v2_quality, v2_sms;
SET LOCAL ROLE v2_schema_owner;
'@
    $roleSetup = $roleSetup.Replace('OPERATOR_PASSWORD', (Get-DatabasePassword $operator 'dsn' 'v2_operator')).
        Replace('IDENTITY_PASSWORD', (Get-DatabasePassword $tenant 'identity' 'v2_identity')).
        Replace('ROUTING_PASSWORD', (Get-DatabasePassword $tenant 'routing' 'v2_routing')).
        Replace('WORKFLOW_PASSWORD', (Get-DatabasePassword $workflow 'dsn' 'v2_workflow')).
        Replace('CHAT_PASSWORD', (Get-DatabasePassword $chat 'dsn' 'v2_chat')).
        Replace('OPS_SCOPE_PASSWORD', (Get-DatabasePassword $ops 'scope' 'v2_ops_scope')).
        Replace('OPS_SUPERVISOR_PASSWORD', (Get-DatabasePassword $ops 'supervisor' 'v2_ops_supervisor')).
        Replace('OPS_REPORTING_PASSWORD', (Get-DatabasePassword $ops 'reporting' 'v2_ops_reporting')).
        Replace('QUALITY_PASSWORD', (Get-DatabasePassword $quality 'dsn' 'v2_quality')).
        Replace('SMS_PASSWORD', (Get-DatabasePassword $sms 'dsn' 'v2_sms'))
    $identity = Get-Content -LiteralPath (Join-Path $root 'internal/identity/schema.sql') -Encoding utf8 -Raw
    $identity += "`n" + (Get-Content -LiteralPath (Join-Path $root 'internal/identity/system_accounts.sql') -Encoding utf8 -Raw)
    foreach ($consoleSchema in 'console','consoletenants','consoletelecom','consoleswitch') {
        $identity += "`n" + (Get-Content -LiteralPath (Join-Path $root "internal/identity/$consoleSchema.sql") -Encoding utf8 -Raw)
    }
    $routing = Get-Content -LiteralPath (Join-Path $root 'internal/routing/schema.sql') -Encoding utf8 -Raw
    $routing += "`n" + (Get-Content -LiteralPath (Join-Path $root 'internal/identity/lifecycle.sql') -Encoding utf8 -Raw)
    $authorship = Get-Content -LiteralPath (Join-Path $root 'internal/workflowauthor/schema.sql') -Encoding utf8 -Raw
    $digital = Get-Content -LiteralPath (Join-Path $root 'internal/chat/schema.sql') -Encoding utf8 -Raw
    $operations = Get-Content -LiteralPath (Join-Path $root 'internal/operations/schema.sql') -Encoding utf8 -Raw
    $reporting = Get-Content -LiteralPath (Join-Path $root 'internal/operations/history_grants.sql') -Encoding utf8 -Raw
    $qualityMigration = Get-Content -LiteralPath (Join-Path $root 'internal/quality/schema.sql') -Encoding utf8 -Raw
    $smsMigration = Get-Content -LiteralPath (Join-Path $root 'internal/sms/schema.sql') -Encoding utf8 -Raw
    $voiceMigration = Get-Content -LiteralPath (Join-Path $root 'internal/voice/schema.sql') -Encoding utf8 -Raw
    # PHN-1 and OPC-6 depend on both the interaction and identity catalogues.
    foreach ($stationSchema in 'phone','console_stations') {
        $voiceMigration += "`n" + (Get-Content -LiteralPath (Join-Path $root "internal/identity/$stationSchema.sql") -Encoding utf8 -Raw)
    }
    $positionMigration = Get-Content -LiteralPath (Join-Path $root 'internal/voice/callback_position.sql') -Encoding utf8 -Raw
    "$roleSetup`n$identity`n$routing`n$authorship`n$digital`n$operations`n$reporting`n$qualityMigration`n$smsMigration`n$voiceMigration`n$positionMigration`nCOMMIT;" | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace `
        exec -i postgres-0 -- psql -Xq -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1
    if ($LASTEXITCODE -ne 0) { throw 'V2 database role setup or migration failed.' }
}

function Invoke-OpenSsl {
    & $openssl @args
    if ($LASTEXITCODE -ne 0) { throw "OpenSSL failed to run $($args[0])." }
}

function Initialize-VoiceTls {
    param([string] $Directory)

    $serverName = 'voice-ingress.projectpoutine-v2.svc.cluster.local'
    $clientName = 'voice-switch.projectpoutine-v2.internal'
    $browserName = 'voice-browser.projectpoutine-v2.internal'
    $serverSecret = Get-PlatformSecret 'voice-ingress-server'
    $clientSecret = Get-PlatformSecret 'voice-ingress-client'
    $browserSecret = Get-PlatformSecret 'voice-ingress-browser'
    $caPath = Join-Path $Directory 'voice-ca.pem'
    $caKey = Join-Path $Directory 'voice-ca.key'
    $generation = $serverSecret.metadata.annotations.'projectpoutine.tls-generation'
    if ($serverSecret -and $clientSecret -and $browserSecret -and $generation -match '^[a-f0-9]{64}$' -and
        $generation -eq $clientSecret.metadata.annotations.'projectpoutine.tls-generation' -and
        $generation -eq $browserSecret.metadata.annotations.'projectpoutine.tls-generation' -and
        $serverSecret.data.'ca.crt' -ceq $clientSecret.data.'ca.crt' -and
        $serverSecret.data.'ca.crt' -ceq $browserSecret.data.'ca.crt') {
        [IO.File]::WriteAllBytes($caPath, [Convert]::FromBase64String($serverSecret.data.'ca.crt'))
        $serverCert = Join-Path $Directory 'voice-existing-server.pem'
        $clientCert = Join-Path $Directory 'voice-existing-client.pem'
        $browserCert = Join-Path $Directory 'voice-existing-browser.pem'
        [IO.File]::WriteAllBytes($serverCert, [Convert]::FromBase64String($serverSecret.data.'tls.crt'))
        [IO.File]::WriteAllBytes($clientCert, [Convert]::FromBase64String($clientSecret.data.'tls.crt'))
        [IO.File]::WriteAllBytes($browserCert, [Convert]::FromBase64String($browserSecret.data.'tls.crt'))
        & $openssl verify -CAfile $caPath -purpose sslserver -verify_hostname $serverName $serverCert | Out-Null
        $serverValid = $LASTEXITCODE -eq 0
        & $openssl verify -CAfile $caPath -purpose sslclient -verify_hostname $clientName $clientCert | Out-Null
        $clientValid = $LASTEXITCODE -eq 0
        & $openssl verify -CAfile $caPath -purpose sslclient -verify_hostname $browserName $browserCert | Out-Null
        if ($serverValid -and $clientValid -and $LASTEXITCODE -eq 0 -and (Get-FileHash -LiteralPath $caPath).Hash -eq $generation) {
            return $generation
        }
    }

    $config = Join-Path $Directory 'voice-openssl.cnf'
    @"
[req]
distinguished_name = dn
[dn]
[ca]
basicConstraints = critical,CA:true,pathlen:0
keyUsage = critical,keyCertSign,cRLSign
subjectKeyIdentifier = hash
[server]
basicConstraints = critical,CA:false
keyUsage = critical,digitalSignature
extendedKeyUsage = serverAuth
subjectAltName = DNS:$serverName
[client]
basicConstraints = critical,CA:false
keyUsage = critical,digitalSignature
extendedKeyUsage = clientAuth
subjectAltName = DNS:$clientName
[browser]
basicConstraints = critical,CA:false
keyUsage = critical,digitalSignature
extendedKeyUsage = clientAuth
subjectAltName = DNS:$browserName
"@ | Set-Content -LiteralPath $config -Encoding ascii
    Invoke-OpenSsl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 365 -sha256 `
        -keyout $caKey -out $caPath -config $config -extensions ca -subj '/CN=ProjectPoutine V2 Voice CA' | Out-Null
    $generation = (Get-FileHash -LiteralPath $caPath).Hash.ToLowerInvariant()
    foreach ($mode in @('server', 'client', 'browser')) {
        $key = Join-Path $Directory "voice-$mode.key"
        $cert = Join-Path $Directory "voice-$mode.pem"
        $request = Join-Path $Directory "voice-$mode.csr"
        $serial = '0x' + (New-PlatformValue).Substring(0, 32)
        Invoke-OpenSsl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes `
            -keyout $key -out $request -config $config -subj "/CN=ProjectPoutine V2 Voice $mode" | Out-Null
        Invoke-OpenSsl x509 -req -in $request -CA $caPath -CAkey $caKey -set_serial $serial -days 90 -sha256 `
            -extfile $config -extensions $mode -out $cert | Out-Null
        Set-PlatformSecret "voice-ingress-$mode" @{
            'ca.crt' = [IO.File]::ReadAllBytes($caPath)
            'tls.crt' = [IO.File]::ReadAllBytes($cert)
            'tls.key' = [IO.File]::ReadAllBytes($key)
        } 'kubernetes.io/tls' $generation | Out-Null
    }
    return $generation
}

function Initialize-Tls {
    param([string] $Directory)
    $caSecret = Get-PlatformSecret 'platform-tls'
    $system = Get-PlatformSecret 'platform-system-tls'
    $tenant = Get-PlatformSecret 'platform-tenant-tls'
    $caPath = Join-Path $Directory 'ca.pem'
    $caKey = Join-Path $Directory 'ca.key'
    $generation = $caSecret.metadata.annotations.'projectpoutine.tls-generation'
    if ($caSecret -and $system -and $tenant -and $generation -match '^[a-f0-9]{64}$' -and
        $generation -eq $system.metadata.annotations.'projectpoutine.tls-generation' -and
        $generation -eq $tenant.metadata.annotations.'projectpoutine.tls-generation') {
        [IO.File]::WriteAllBytes($caPath, [Convert]::FromBase64String($caSecret.data.'tls.crt'))
        $systemPath = Join-Path $Directory 'system.pem'
        $tenantPath = Join-Path $Directory 'tenant.pem'
        [IO.File]::WriteAllBytes($systemPath, [Convert]::FromBase64String($system.data.'tls.crt'))
        [IO.File]::WriteAllBytes($tenantPath, [Convert]::FromBase64String($tenant.data.'tls.crt'))
        if ((Get-FileHash -LiteralPath $caPath).Hash -eq $generation) {
            & $openssl verify -CAfile $caPath -verify_ip '127.0.0.1' $systemPath | Out-Null
            $systemValid = $LASTEXITCODE -eq 0
            & $openssl verify -CAfile $caPath -verify_hostname 'localhost' $tenantPath | Out-Null
            if ($systemValid -and $LASTEXITCODE -eq 0) { return $generation }
        }
    }
    $config = Join-Path $Directory 'openssl.cnf'
    @'
[req]
distinguished_name = dn
[dn]
[ca]
basicConstraints = critical,CA:true,pathlen:0
keyUsage = critical,keyCertSign,cRLSign
subjectKeyIdentifier = hash
[system]
basicConstraints = critical,CA:false
keyUsage = critical,digitalSignature
extendedKeyUsage = serverAuth
subjectAltName = IP:127.0.0.1
[tenant]
basicConstraints = critical,CA:false
keyUsage = critical,digitalSignature
extendedKeyUsage = serverAuth
subjectAltName = DNS:localhost
'@ | Set-Content -LiteralPath $config -Encoding ascii
    Invoke-OpenSsl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 365 -sha256 `
        -keyout $caKey -out $caPath -config $config -extensions ca -subj '/CN=ProjectPoutine V2 Local CA' | Out-Null
    $generation = (Get-FileHash -LiteralPath $caPath).Hash.ToLowerInvariant()
    foreach ($mode in @('system', 'tenant')) {
        $leafKey = Join-Path $Directory "$mode.key"
        $leafCert = Join-Path $Directory "$mode.pem"
        $leafRequest = Join-Path $Directory "$mode.csr"
        $serial = '0x' + (New-PlatformValue).Substring(0, 32)
        Invoke-OpenSsl req -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes `
            -keyout $leafKey -out $leafRequest -config $config -subj "/CN=ProjectPoutine V2 $mode" | Out-Null
        Invoke-OpenSsl x509 -req -in $leafRequest -CA $caPath -CAkey $caKey -set_serial $serial -days 90 -sha256 `
            -extfile $config -extensions $mode -out $leafCert | Out-Null
        Set-PlatformSecret "platform-$mode-tls" @{
            'tls.crt' = [IO.File]::ReadAllBytes($leafCert)
            'tls.key' = [IO.File]::ReadAllBytes($leafKey)
        } 'kubernetes.io/tls' $generation | Out-Null
    }
    Set-PlatformSecret 'platform-tls' @{ 'tls.crt' = [IO.File]::ReadAllBytes($caPath) } 'Opaque' $generation | Out-Null
    return $generation
}

if (!(Test-Path -LiteralPath $kubeconfig) -or
    (Invoke-Docker context inspect desktop-linux --format '{{.Endpoints.docker.Host}}') -ne 'npipe:////./pipe/dockerDesktopLinuxEngine' -or
    (Invoke-Docker info --format '{{.OSType}}') -ne 'linux' -or
    (Invoke-Kube config current-context) -ne $context -or
    (Invoke-Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne 'https://127.0.0.1:26472') {
    throw 'The dedicated V2 Docker and Kubernetes endpoints could not be verified.'
}
if (!(Test-Path -LiteralPath $openssl)) { throw 'Git for Windows OpenSSL is required for local TLS.' }
$node = (Invoke-Docker inspect $server | ConvertFrom-Json)[0]
$binding = $node.HostConfig.PortBindings.'6443/tcp'
if (!$node.State.Running -or $node.Config.Labels.'projectpoutine.version' -ne 'v2' -or
    $node.Config.Labels.'k3d.cluster' -ne $cluster -or $binding.Count -ne 1 -or
    $binding[0].HostIp -ne '127.0.0.1' -or $binding[0].HostPort -ne '26472' -or
    @($node.NetworkSettings.Networks.PSObject.Properties.Name).Count -ne 1 -or
    $node.NetworkSettings.Networks.PSObject.Properties.Name -ne $context -or
    (Invoke-Kube get node $server -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'The Docker node or Kubernetes namespace does not belong to V2.'
}
foreach ($resource in @('deployment/platform-system', 'deployment/platform-tenant', 'service/platform-system',
    'service/platform-tenant', 'service/voice-ingress', 'networkpolicy/platform-private',
    'networkpolicy/platform-postgres', 'networkpolicy/voice-ingress',
    'networkpolicy/platform-connectors-mail', 'pvc/platform-connectors-state')) {
    $existing = Invoke-Kube -n $namespace get $resource --ignore-not-found -o json
    if ($existing -and ($existing | ConvertFrom-Json).metadata.labels.'projectpoutine.version' -ne 'v2') {
        throw "The existing $resource is not labeled as V2."
    }
}

$baseCompatible = Invoke-Kube -n $namespace exec postgres-0 '--' psql -XqAtw -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 -c "SELECT to_regclass('v2_voice.callback_local_deferral_due') IS NULL"
if ($baseCompatible -ne 't') {
    throw 'This base installer cannot replace an upgraded deferral catalog. Use a separately qualified upgrade.'
}
# INT-5. A fresh site may accumulate receipts before installing History. An
# existing relay or projector must understand the new predecessor contract.
foreach ($mode in @('projector', 'relay')) {
    $existing = Invoke-Kube -n $namespace get "deployment/history-$mode" --ignore-not-found -o json
    $pods = Invoke-Kube -n $namespace get pods -l "app.kubernetes.io/name=history-$mode" -o json | ConvertFrom-Json
    $metadata = @($pods.items | ForEach-Object { $_.metadata })
    if ($existing) { $metadata += ($existing | ConvertFrom-Json).spec.template.metadata }
    foreach ($item in $metadata) {
        if ($item.labels.'projectpoutine.version' -ne 'v2' -or $item.annotations.'projectpoutine.intake-history' -ne 'v1') {
            throw "Upgrade history-$mode for intake receipts before replacing the tenant platform. See task-router.md."
        }
    }
}
$before = Get-OtherDockerMetadata
$stagingName = "_platform-build-$buildId"
$resolvedRuntime = (Resolve-Path -LiteralPath $runtime).Path
$staging = Join-Path $resolvedRuntime $stagingName
$buildContext = Join-Path $staging 'context'
$binary = Join-Path $buildContext 'platform'
$archive = Join-Path $staging 'platform.tar'
$imageTag = "${repository}:local-$buildId"
$imageBuilt = $false
$archiveAttempted = $false
$importedTag = $false
try {
    New-Item -ItemType Directory -Path $buildContext | Out-Null
    $privateDirectory = Join-Path $staging 'tls'
    New-Item -ItemType Directory -Path $privateDirectory | Out-Null
    $accountSid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
    & icacls.exe $privateDirectory /inheritance:r /grant:r "*${accountSid}:(OI)(CI)(F)" '*S-1-5-18:(OI)(CI)(F)' '*S-1-5-32-544:(OI)(CI)(F)' | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not protect the temporary TLS directory.' }
    Build-PlatformBinary -Destination $binary
    @'
FROM scratch
LABEL projectpoutine.version="v2"
COPY --chmod=0555 platform /platform
USER 65532:65532
ENTRYPOINT ["/platform"]
'@ | Set-Content -LiteralPath (Join-Path $buildContext 'Dockerfile') -Encoding ascii
    Invoke-Docker buildx build --builder desktop-linux --platform linux/amd64 --pull=false --network none `
        --provenance=false --sbom=false --load --tag $imageTag $buildContext
    $imageBuilt = $true
    $imageConfigId = Invoke-Docker image inspect --format '{{.Id}}' $imageTag
    Invoke-Docker save --output $archive $imageTag
    $archiveAttempted = $true
    Invoke-Docker cp $archive "${server}:$remoteArchive"
    Invoke-NodeCtr images import --platform linux/amd64 $remoteArchive
    $importedTag = $true

    $imported = @(Invoke-NodeCtr images ls | Where-Object { ($_ -split '\s+')[0] -eq $imageTag })
    if ($imported.Count -ne 1 -or ($imported[0] -split '\s+')[2] -notmatch '^sha256:[a-f0-9]{64}$') {
        throw 'The imported V2 platform image digest could not be resolved.'
    }
    $manifestDigest = ($imported[0] -split '\s+')[2]
    $image = "$repository@$manifestDigest"
    if ($image -notin @(Invoke-NodeCtr images ls --quiet)) {
        Invoke-NodeCtr images tag $imageTag $image | Out-Null
    }
    $digestImage = @(Invoke-NodeCtr images ls | Where-Object { ($_ -split '\s+')[0] -eq $image })
    if ($digestImage.Count -ne 1 -or ($digestImage[0] -split '\s+')[2] -ne $manifestDigest) {
        throw 'The local image digest reference did not match the imported image.'
    }

    $template = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'platform.yaml') -Encoding utf8 -Raw
    if ($EnableConnectors -or $DisableConnectors) {
        $mailFlags = @('--disable')
        if ($EnableConnectors) {
            Invoke-Kube -n $namespace get secret platform-connectors -o name | Out-Null
            $mailFlags = @('--enable')
            foreach ($ip in $ImapsIP) { $mailFlags += @('--imaps', $ip) }
            foreach ($ip in $SmtpsIP) { $mailFlags += @('--smtps', $ip) }
            foreach ($ip in $WhatsAppIP) { $mailFlags += @('--whatsapp', $ip) }
        }
        $template = (& node (Join-Path $PSScriptRoot 'StandaloneConnectors.cjs') @mailFlags) -join "`n"
        if ($LASTEXITCODE -ne 0) { throw 'Connector manifest generation failed.' }
    } else {
        $mode = Invoke-Kube -n $namespace get deployment platform-tenant --ignore-not-found -o 'jsonpath={.spec.template.spec.containers[*].env[*].name}'
        if ($mode -match 'V2_CONNECTOR_CONFIG') {
            throw 'Existing connectors require explicit -EnableConnectors with the provider pins or -DisableConnectors.'
        }
    }
    $placeholder = 'projectpoutine-v2/platform:resolve-local-digest'
    if ([regex]::Matches($template, [regex]::Escape($placeholder)).Count -ne 2 -or
        [regex]::Matches($template, 'resolve-local-ca').Count -ne 2) {
        throw 'The platform manifest must contain one image and TLS placeholder per mode.'
    }
    if ($DisposableIVRTenant) {
        . (Join-Path $PSScriptRoot 'LocalMixedIVR.ps1')
        $template = Set-LocalMixedIVRTenant $template $DisposableIVRTenant
    }
    & (Join-Path $PSScriptRoot 'Start-Matcher.ps1')
    Initialize-Database
    # Refresh station evidence and retirement guards on existing Tenant
    # Admin sites even if this deployment does not opt in to DID admission.
    $hasSetup = & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace `
        exec postgres-0 -- psql -XqAt -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 `
        -c "SELECT to_regclass('v2_tenantadmin.setup') IS NOT NULL"
    if ($LASTEXITCODE -ne 0 -or $hasSetup -notin 't','f') { throw 'Could not determine whether Tenant Admin is installed.' }
    if ($EnableTenantInbound -or $hasSetup -eq 't') {
        & (Join-Path $PSScriptRoot 'Initialize-TenantAdmin.ps1')
    }
    if ($EnableTenantInbound) {
        Get-Content -LiteralPath (Join-Path $PSScriptRoot 'tenant-inbound.sql') -Encoding utf8 -Raw |
            & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace exec -i postgres-0 -- psql -Xq -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1
        if ($LASTEXITCODE) { throw 'Could not install tenant inbound admission.' }
        $marker = "projectpoutine.voice-ivr: 'v1'"
        if ([regex]::Matches($template,[regex]::Escape($marker)).Count -ne 1) { throw 'Missing unique tenant IVR capability marker.' }
        $template = $template.Replace($marker, "$marker, projectpoutine.tenant-inbound: 'v1'")
    }
    $tlsGeneration = Initialize-Tls -Directory $privateDirectory
    $voiceTlsGeneration = Initialize-VoiceTls -Directory $privateDirectory
    $template.Replace($placeholder, $image).Replace('resolve-local-ca', $tlsGeneration).Replace('resolve-voice-ca', $voiceTlsGeneration) |
        & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace apply -f -
    if ($LASTEXITCODE -ne 0) { throw 'Could not apply the V2 platform deployment.' }
    foreach ($mode in @('system', 'tenant')) {
        Invoke-Kube -n $namespace rollout status "deployment/platform-$mode" --timeout=100s
        $pods = Invoke-Kube -n $namespace get pods -l "app.kubernetes.io/name=platform-$mode" -o json | ConvertFrom-Json
        $current = @($pods.items | Where-Object { !$_.metadata.deletionTimestamp })
        if ($current.Count -ne 1 -or $current[0].spec.containers[0].image -ne $image -or
            !$current[0].status.containerStatuses[0].ready -or
            ($current[0].status.containerStatuses[0].imageID -notlike "*@$manifestDigest" -and
            $current[0].status.containerStatuses[0].imageID -ne $imageConfigId)) {
            throw "The running V2 platform-$mode image or readiness did not match the rollout."
        }
    }
    Write-Output "System Admin and tenant platform services deployed privately in $namespace with image $image."
} finally {
    try {
        if ($importedTag) { Invoke-NodeCtr images rm $imageTag | Out-Null }
    } finally {
        try {
            if ($archiveAttempted) { Invoke-Docker exec $server rm -f $remoteArchive }
        } finally {
            try {
                if ($imageBuilt) { Invoke-Docker image rm $imageTag | Out-Null }
            } finally {
                if (Test-Path -LiteralPath $staging) {
                    $resolvedStage = (Resolve-Path -LiteralPath $staging).Path
                    $stageItem = Get-Item -LiteralPath $resolvedStage
                    if ($resolvedStage -ne (Join-Path $resolvedRuntime $stagingName) -or
                        ($stageItem.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                        throw 'The platform staging path could not be verified for cleanup.'
                    }
                    Remove-Item -LiteralPath $resolvedStage -Recurse -Force
                }
            }
        }
    }
    if ((Get-OtherDockerMetadata) -ne $before) {
        throw 'Non-V2 Docker inventory or the default kubeconfig changed during the platform build.'
    }
}
Write-Output 'Non-V2 Docker inventory and default kubeconfig matched the baseline.'

