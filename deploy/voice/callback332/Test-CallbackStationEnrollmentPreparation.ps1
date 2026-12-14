[CmdletBinding()]
param([switch] $PrivateTransport)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$kubectl = (Get-Command kubectl.exe).Source
$context = 'k3d-projectpoutine-v2-dev'
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,'--request-timeout=85s')
$installed = 'projectpoutine-v2'
$suffix = [Guid]::NewGuid().ToString('N').Substring(0,12)
$namespace = "voice-enroll-qa-$suffix"
$database = "ppv2_enrollment_qa_$suffix"
$image = 'docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$voice = 'docker.io/projectpoutine-v2/voice@sha256:fe12e2d6772e2b14a193219e342e5d00b681e2c26904e1ec7842dfabbb12e36a'
$receiver = 'enrollment-receiver'
$authorized = 'enrollment-authorized'
$denied = 'enrollment-denied'
$uid = ''

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped V2 enrollment rehearsal command failed.' }
}

function Invoke-EnrollmentSQL([string] $Statement, [string] $ExpectedError = '', [switch] $Maintenance) {
    $target = if ($Maintenance) { 'postgres' } else { $database }
    $saved = $ErrorActionPreference
    try {
        $ErrorActionPreference = 'Continue'
        $reply = @($Statement | & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec `
            'export PGPASSWORD=$(cat /station-db/pg-password); exec psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d $1' `
            sh $target 2>&1)
        $status = $LASTEXITCODE
    } finally { $ErrorActionPreference = $saved }
    $body = ($reply -join "`n").Trim()
    if ($ExpectedError) {
        if ($status -eq 0 -or $body -notmatch $ExpectedError) { throw "Expected scratch SQL refusal failed: $body" }
        return
    }
    if ($status -ne 0) { throw "Enrollment scratch SQL failed: $body" }
    return $body
}

function Get-EnrollmentIdentity([string] $Namespace, [string] $Pod, [string] $Name) {
    Kube -n $Namespace exec $Pod '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d $Name -c `
        'SELECT (SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database())'
}

function Invoke-EnrollmentShell([string] $Pod, [string] $Script) {
    $Script | & $kubectl @scope -n $namespace exec -i $Pod '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
    if ($LASTEXITCODE -ne 0) { throw "Disposable enrollment command failed on $Pod." }
}

function Publish-EnrollmentObject($Resource) {
    $Resource | ConvertTo-Json -Depth 22 -Compress | & $kubectl @scope -n $namespace create -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "Could not create the disposable enrollment $($Resource.kind)." }
}

function Get-EnrollmentSelector([string] $Actor) {
    return @{matchLabels=@{'projectpoutine.qa/enrollment'=$suffix; 'projectpoutine.qa/enrollment-actor'=$Actor}}
}

function Test-EnrollmentIP([string] $Value) {
    $parsed = $null
    if (![Net.IPAddress]::TryParse($Value,[ref]$parsed) -or $parsed.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or
        $parsed.IPAddressToString -cne $Value) { throw 'Disposable enrollment requires a canonical numeric IPv4 address.' }
    $bytes = $parsed.GetAddressBytes()
    if ($bytes[0] -ne 10 -and ($bytes[0] -ne 172 -or $bytes[1] -lt 16 -or $bytes[1] -gt 31) -and
        ($bytes[0] -ne 192 -or $bytes[1] -ne 168)) { throw 'Disposable enrollment requires private IPv4 addresses.' }
}

function Add-EnrollmentTransportResources {
    $receiverSelector = Get-EnrollmentSelector 'receiver'
    $authorizedSelector = Get-EnrollmentSelector 'authorized'
    $databaseSelector = Get-EnrollmentSelector 'postgres'
    $policySpec = @(
        @{name='receiver';spec=@{podSelector=$receiverSelector;policyTypes=@('Ingress','Egress');
            ingress=@(@{from=@(@{podSelector=$authorizedSelector});ports=@(@{protocol='TCP';port=9443})});
            egress=@(@{to=@(@{podSelector=$databaseSelector});ports=@(@{protocol='TCP';port=5432})})}},
        @{name='authorized';spec=@{podSelector=$authorizedSelector;policyTypes=@('Egress');
            egress=@(@{to=@(@{podSelector=$receiverSelector});ports=@(@{protocol='TCP';port=9443})})}},
        @{name='postgres';spec=@{podSelector=$databaseSelector;policyTypes=@('Ingress');
            ingress=@(@{from=@(@{podSelector=$receiverSelector});ports=@(@{protocol='TCP';port=5432})})}}
    )
    foreach ($permission in $policySpec) {
        Publish-EnrollmentObject @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name=$permission.name;namespace=$namespace};spec=$permission.spec}
    }
    Publish-EnrollmentObject @{apiVersion='v1';kind='Service';metadata=@{name=$receiver;namespace=$namespace};spec=@{
        type='ClusterIP';selector=$receiverSelector.matchLabels;ports=@(@{port=9443;targetPort=9443;protocol='TCP'})}}
    foreach ($role in @(@{Name=$receiver;Actor='receiver'},@{Name=$authorized;Actor='authorized'},@{Name=$denied;Actor='denied'})) {
        $roleLabels = (Get-EnrollmentSelector $role.Actor).matchLabels
        Publish-EnrollmentObject @{apiVersion='v1';kind='Pod';metadata=@{name=$role.Name;namespace=$namespace;labels=$roleLabels};spec=@{
            restartPolicy='Never';activeDeadlineSeconds=150;automountServiceAccountToken=$false;enableServiceLinks=$false;
            securityContext=@{runAsUser=65532;runAsGroup=65532;fsGroup=65532;runAsNonRoot=$true;seccompProfile=@{type='RuntimeDefault'}};
            containers=@(@{name='probe';image=$voice;imagePullPolicy='Never';command=@('/bin/sleep','150');
                securityContext=@{allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}};
                volumeMounts=@(@{name='probe';mountPath='/probe'});
                resources=@{requests=@{cpu='25m';memory='16Mi'};limits=@{cpu='500m';memory='96Mi'}}});
            volumes=@(@{name='probe';emptyDir=@{medium='Memory';sizeLimit='40Mi'}})}}
    }
    Kube -n $namespace wait --for=condition=Ready "pod/$receiver" "pod/$authorized" "pod/$denied" --timeout=45s | Out-Null
    foreach ($name in @($receiver,$authorized,$denied)) {
        $pod = (Kube -n $namespace get pod $name -o json) | ConvertFrom-Json
        if ($pod.spec.automountServiceAccountToken -ne $false -or $pod.spec.enableServiceLinks -ne $false -or $pod.spec.hostNetwork -or
            @($pod.spec.volumes).Count -ne 1 -or !$pod.spec.volumes[0].emptyDir -or @($pod.spec.containers).Count -ne 1 -or
            $pod.status.containerStatuses[0].imageID -cne $voice -or $pod.status.containerStatuses[0].restartCount -ne 0 -or
            $pod.spec.containers[0].env -or $pod.spec.containers[0].envFrom) { throw 'Unexpected disposable enrollment Pod image or mounts.' }
    }
    $rules = (Kube -n $namespace get networkpolicy -o json | ConvertFrom-Json).items
    if ((($rules.metadata.name | Sort-Object) -join ',') -cne 'authorized,deny,postgres,receiver') {
        throw 'Unexpected disposable enrollment NetworkPolicy set.'
    }
}

function Copy-EnrollmentEnvelope([string] $SourceFile, [string] $TargetPod, [string] $TargetFile) {
    if ($SourceFile -cnotin @('receiver.json','client.json','scope.json','executor.password') -or
        $TargetFile -cne $SourceFile -or $TargetPod -cnotin @($receiver,$authorized)) {
        throw 'Unexpected disposable enrollment envelope transfer.'
    }
    if (($TargetPod -ceq $authorized -and $SourceFile -cnotin @('client.json','scope.json')) -or
        ($TargetPod -ceq $receiver -and $SourceFile -ceq 'client.json')) { throw 'The enrollment envelope escaped its assigned role.' }
    $from = if ($SourceFile -ceq 'scope.json') { 'enrollment-scope.json' } else { $SourceFile }
    $encoded = (Kube -n $namespace exec postgres '--' base64 -w 0 "/station-db/$from") -join ''
    if ($encoded -cnotmatch '^[A-Za-z0-9+/]+={0,2}$' -or $encoded.Length -gt 65536) { throw 'Invalid disposable enrollment envelope.' }
    $encoded | & $kubectl @scope -n $namespace exec -i $TargetPod '--' /bin/sh -ec "umask 077; tr -d '\015\012' | base64 -d > /probe/$TargetFile"
    if ($LASTEXITCODE -ne 0) { throw 'Could not transfer an enrollment envelope over stdin.' }
}

function Invoke-EnrollmentTransportQualification([string] $Digest) {
    if ($Digest -cnotmatch '^[a-f0-9]{64}$') { throw 'The disposable transport binary digest is invalid.' }
    Add-EnrollmentTransportResources
    $service = (Kube -n $namespace get service $receiver -o json) | ConvertFrom-Json
    $ip = $service.spec.clusterIP
    $postgresIP = Kube -n $namespace get pod postgres -o 'jsonpath={.status.podIP}'
    Test-EnrollmentIP $ip
    Test-EnrollmentIP $postgresIP
    if ($ip -ceq $postgresIP -or $service.spec.type -cne 'ClusterIP' -or $service.spec.externalIPs -or $service.spec.ports.nodePort -or
        $service.spec.ports.port -ne 9443 -or $service.spec.ports.targetPort -ne 9443 -or $service.spec.ports.protocol -cne 'TCP' -or
        $service.spec.selector.'projectpoutine.qa/enrollment' -cne $suffix -or $service.spec.selector.'projectpoutine.qa/enrollment-actor' -cne 'receiver') {
        throw 'Disposable enrollment Service does not select the exact internal receiver.'
    }
    Push-Location $root
    try {
        foreach ($name in @('postgres',$receiver,$authorized,$denied)) {
            $directory = if ($name -ceq 'postgres') { '/station-db' } else { '/probe' }
            Kube -n $namespace cp "bin/projectpoutine-v2/$namespace/transport-test" "${name}:$directory/transport-test" --no-preserve=true | Out-Null
            Invoke-EnrollmentShell $name @"
set -eu
test "`$(sha256sum $directory/transport-test | cut -d ' ' -f1)" = '$Digest'
test "`$(uname -m)" = x86_64
chmod 0500 $directory/transport-test
"@ | Out-Null
        }
    } finally { Pop-Location }
    Invoke-EnrollmentShell 'postgres' @'
set -eu
umask 077
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' >/station-db/executor.password
test "$(wc -c </station-db/executor.password)" = 64
export V2_ENROLLMENT_TRANSPORT_QA_MODE=prepare V2_ENROLLMENT_TRANSPORT_QA_ROOT=/station-db
exec /station-db/transport-test -test.run '^TestCallbackStationEnrollmentTransportAcrossPods$' -test.v -test.timeout 15s
'@
    Copy-EnrollmentEnvelope 'receiver.json' $receiver 'receiver.json'
    Copy-EnrollmentEnvelope 'client.json' $authorized 'client.json'
    Copy-EnrollmentEnvelope 'executor.password' $receiver 'executor.password'
    Invoke-EnrollmentShell $denied 'test ! -e /probe/receiver.json && test ! -e /probe/client.json && test ! -e /probe/scope.json && test ! -e /probe/executor.password && test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token' | Out-Null
    Write-Output "Enrollment transport endpoints prepared on exact protected image $voice, binary SHA-256 $Digest, listener $ip`:9443."

    $seed = @'
set -eu
umask 077
export PGPASSWORD=$(cat /station-db/pg-password)
export V2_ENROLLMENT_QA_DATABASE=__DATABASE__
export V2_ENROLLMENT_QA_LAUNCHER_SHA256=$(cat /station-db/leaf.sha256)
export V2_ENROLLMENT_QA_EXECUTOR_PASSWORD=$(cat /station-db/executor.password)
export V2_ENROLLMENT_QA_SEED_FILE=/station-db/enrollment-scope.json
test ${#V2_ENROLLMENT_QA_LAUNCHER_SHA256} = 64
nohup /station-db/enrollment-test -test.run '^TestCallbackEnrollmentPreparationPostgres$' -test.v -test.timeout 48s </dev/null >/station-db/seed.log 2>&1 &
child=$!
for attempt in $(seq 1 60); do
    test ! -s /station-db/enrollment-scope.json || exit 0
    kill -0 "$child" || exit 1
    sleep .1
done
exit 1
'@
    Invoke-EnrollmentShell 'postgres' ($seed.Replace('__DATABASE__',$database)) | Out-Null
    Copy-EnrollmentEnvelope 'scope.json' $receiver 'scope.json'
    Copy-EnrollmentEnvelope 'scope.json' $authorized 'scope.json'
    $listener = @'
set -eu
umask 077
test ! -e /probe/client.json && test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
export V2_ENROLLMENT_TRANSPORT_QA_MODE=listen V2_ENROLLMENT_TRANSPORT_QA_ROOT=/probe
export V2_ENROLLMENT_QA_DATABASE=__DATABASE__ V2_ENROLLMENT_TRANSPORT_QA_POSTGRES_IP=__PGIP__
export V2_ENROLLMENT_QA_EXECUTOR_PASSWORD=$(cat /probe/executor.password)
rm -f /probe/executor.password
nohup /probe/transport-test -test.run '^TestCallbackStationEnrollmentTransportAcrossPods$' -test.v -test.timeout 75s </dev/null >/probe/listener.log 2>&1 &
child=$!
for attempt in $(seq 1 50); do
    if grep -q 'ENROLLMENT_TRANSPORT_READY' /probe/listener.log; then exit 0; fi
    kill -0 "$child" || exit 1
    sleep .1
done
exit 1
'@
    Invoke-EnrollmentShell $receiver ($listener.Replace('__DATABASE__',$database).Replace('__PGIP__',$postgresIP)) | Out-Null
    foreach ($actor in @(@{Name=$authorized;Mode='authorized'},@{Name=$denied;Mode='denied'})) {
        Invoke-EnrollmentShell $actor.Name @"
set -eu
test ! -e /probe/receiver.json && test ! -e /probe/executor.password
export V2_ENROLLMENT_TRANSPORT_QA_MODE='$($actor.Mode)' V2_ENROLLMENT_TRANSPORT_QA_ROOT=/probe
export V2_ENROLLMENT_TRANSPORT_QA_IP='$ip'
exec /probe/transport-test -test.run '^TestCallbackStationEnrollmentTransportAcrossPods$' -test.v -test.timeout 15s
"@
    }
    Invoke-EnrollmentShell $receiver "grep -x ENROLLMENT_TRANSPORT_COMMITTED_REPLY_DROPPED /probe/listener.log"
    Invoke-EnrollmentShell 'postgres' @'
set -eu
for attempt in $(seq 1 160); do
    if grep -q '^PASS$' /station-db/seed.log; then exit 0; fi
    if grep -q '^FAIL$' /station-db/seed.log; then exit 1; fi
    sleep .25
done
exit 1
'@
    $audit = Invoke-EnrollmentSQL @'
WITH scope AS (SELECT pg_read_file('/station-db/enrollment-scope.json')::jsonb AS input)
SELECT count(*)=1 AND bool_and(e.prepared_at<e.deadline AND e.deadline=r.deadline AND NOT b.enabled)
    AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c,scope s
        WHERE (c.tenant_id,c.attempt_id)=((s.input->>'tenant')::uuid,(s.input->>'attempt')::uuid))
    AND (SELECT NOT rolcanlogin AND rolpassword IS NULL FROM pg_authid WHERE rolname='v2_callback_enrollment_executor_qa')
FROM scope s, v2_voice.callback_enrollment_qa_receipts e JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
JOIN v2_voice.bindings b ON b.generation=e.binding
WHERE (e.tenant_id,e.attempt_id,e.request_id,e.station_generation,e.voice_pod,e.switch_core,e.adapter_boot)
    =((s.input->>'tenant')::uuid,(s.input->>'attempt')::uuid,(s.input->>'request')::uuid,(s.input->>'generation')::uuid,
        (s.input->>'pod')::uuid,(s.input->>'core')::uuid,(s.input->>'adapterBoot')::uuid);
'@
    if ($audit -cne 't') { throw 'Independent PostgreSQL did not corroborate the exact receipt, cutoff, reseal and lack of claim.' }
    Write-Output 'Independent PostgreSQL verified one exact preparation before the original cutoff, zero Station claims and resealed executor.'
    Write-Output 'The isolated enrollment transport verified authorized and denied Pods against the exact private Service.'
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $installed -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 context.'
}
$postgresUid = Kube -n $installed get pod postgres-0 -o 'jsonpath={.metadata.uid}'
$sourceIdentity = Get-EnrollmentIdentity $installed 'postgres-0' 'poutine_v2'
if ($postgresUid -cnotmatch '^[a-f0-9-]{36}$' -or $sourceIdentity -cnotmatch '^[1-9][0-9]{9,19}\|[1-9][0-9]{0,9}$') {
    throw 'Could not identify the installed PostgreSQL server.'
}
$sourceRoleSQL = @'
SELECT 'CREATE ROLE '||quote_ident(rolname)||CASE WHEN rolcanlogin THEN ' LOGIN' ELSE ' NOLOGIN' END||
        ' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;'
FROM pg_roles WHERE rolname LIKE 'v2\_%' AND rolname<>'v2_bootstrap'
    AND NOT (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls)
ORDER BY rolname;
'@
$sourceRoles = @($sourceRoleSQL | & $kubectl @scope -n $installed exec -i postgres-0 '--' psql -XqAt -w -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2)
if ($LASTEXITCODE -ne 0 -or !$sourceRoles -or
    ($sourceRoles -cnotmatch '^CREATE ROLE v2_[a-z0-9_]+ (LOGIN|NOLOGIN) NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;$') -or
    ($sourceRoles -cmatch 'v2_callback_enrollment_(executor_qa|definer) ')) {
    throw 'Installed nonsecret role shape is outside the reviewed pre-install baseline.'
}
$dump = @(Kube -n $installed exec postgres-0 '--' pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2)
if (!$dump -or ($dump -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE |\\(?!restrict |unrestrict ))')) {
    throw 'Installed schema dump contained an unexpected command.'
}

try {
    $definition = @{apiVersion='v1';kind='Namespace';metadata=@{name=$namespace;labels=@{'projectpoutine.qa/enrollment'=$suffix}}}
    $created = ($definition | ConvertTo-Json -Depth 8 -Compress | & $kubectl @scope create -f - -o json) | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0 -or $created.metadata.name -cne $namespace -or $created.metadata.labels.'projectpoutine.qa/enrollment' -cne $suffix -or
        $created.metadata.uid -cnotmatch '^[0-9a-f-]{36}$') { throw 'Could not create exact disposable Station namespace.' }
    $uid = $created.metadata.uid
    $start = @'
set -eu
umask 077
mkdir -m 0700 /station-db/data
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' >/station-db/pg-password
test "$(wc -c </station-db/pg-password)" = 64
initdb -D /station-db/data -U v2_bootstrap --auth-local=scram-sha-256 --auth-host=reject --pwfile=/station-db/pg-password --no-locale >/dev/null
exec postgres -D /station-db/data -c listen_addresses= -c shared_buffers=32MB -k /station-db
'@
    if ($PrivateTransport) {
        $privatePG = @'
printf '%s\n' 'host __DATABASE__ v2_callback_enrollment_executor_qa 0.0.0.0/0 scram-sha-256' >/station-db/data/pg_hba.fixture
cat /station-db/data/pg_hba.conf >>/station-db/data/pg_hba.fixture
mv /station-db/data/pg_hba.fixture /station-db/data/pg_hba.conf
exec postgres -D /station-db/data -c listen_addresses=0.0.0.0 -c shared_buffers=32MB -k /station-db
'@
        $start = $start.Replace('exec postgres -D /station-db/data -c listen_addresses= -c shared_buffers=32MB -k /station-db',
            $privatePG.Replace('__DATABASE__',$database))
    }
    $policy = @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=@{name='deny';namespace=$namespace};
        spec=@{podSelector=@{};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    $pod = @{apiVersion='v1';kind='Pod';metadata=@{name='postgres';namespace=$namespace;labels=(Get-EnrollmentSelector 'postgres').matchLabels};spec=@{
        automountServiceAccountToken=$false;enableServiceLinks=$false;restartPolicy='Never';activeDeadlineSeconds=240;
        securityContext=@{fsGroup=999;seccompProfile=@{type='RuntimeDefault'}};
        volumes=@(@{name='database';emptyDir=@{sizeLimit='256Mi'}});containers=@(@{
            name='postgres';image=$image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$start.Replace("`r`n","`n"));
            env=@(@{name='PGHOST';value='/station-db'},@{name='HOME';value='/station-db'});
            securityContext=@{runAsUser=999;runAsGroup=999;runAsNonRoot=$true;allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}};
            resources=@{requests=@{memory='128Mi';cpu='100m'};limits=@{memory='448Mi';cpu='2'}};
            readinessProbe=@{exec=@{command=@('pg_isready','-U','v2_bootstrap','-d','postgres')};periodSeconds=1};
            volumeMounts=@(@{name='database';mountPath='/station-db'})})}}
    $policy | ConvertTo-Json -Depth 15 -Compress | & $kubectl @scope -n $namespace create -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not deny disposable server network access.' }
    $pod | ConvertTo-Json -Depth 20 -Compress | & $kubectl @scope -n $namespace create -f - | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Could not start independent disposable Station PostgreSQL.' }
    Kube -n $namespace wait --for=condition=Ready pod/postgres --timeout=40s | Out-Null
    $actualPod = (Kube -n $namespace get pod postgres -o json) | ConvertFrom-Json
    $runtimeImage = $image.Replace(':16.16-bookworm@','@')
    if (@($actualPod.status.containerStatuses).Count -ne 1 -or $actualPod.spec.containers[0].image -cne $image -or
        $actualPod.status.containerStatuses[0].imageID -cne $runtimeImage -or
        $actualPod.metadata.uid -ceq $postgresUid) { throw 'Independent PostgreSQL pod identity or image differed.' }
    Invoke-EnrollmentSQL ($sourceRoles -join "`n") -Maintenance | Out-Null
    Invoke-EnrollmentSQL "CREATE DATABASE $database OWNER v2_bootstrap;" -Maintenance | Out-Null
    Invoke-EnrollmentSQL "GRANT CREATE ON DATABASE $database TO v2_schema_owner;" -Maintenance | Out-Null
    $identity = (Invoke-EnrollmentSQL 'SELECT (SELECT system_identifier FROM pg_control_system()),(SELECT oid FROM pg_database WHERE datname=current_database());') -split '\|'
    if ($identity.Count -ne 2 -or $identity[0] -ceq ($sourceIdentity -split '\|')[0]) { throw 'The release rehearsal server is not independent.' }
    Invoke-EnrollmentSQL ("BEGIN;`n" + ($dump -join "`n") + "`nCOMMIT;") | Out-Null
    $module = Get-Content -LiteralPath (Join-Path $root 'internal/voice/callback_station_enrollment_preparation.sql') -Raw -Encoding UTF8
    Invoke-EnrollmentSQL "BEGIN;`n$module`nCOMMIT;" | Out-Null
    $work = Join-Path $root "bin/projectpoutine-v2/$namespace"
    New-Item -ItemType Directory -Path $work | Out-Null
    try {
        $moduleFile = Join-Path $work 'test.mod'
        Copy-Item -LiteralPath (Join-Path $root 'go.mod') -Destination $moduleFile
        Copy-Item -LiteralPath (Join-Path $root 'go.sum') -Destination (Join-Path $work 'test.sum')
        $runtime = Join-Path $root 'bin/projectpoutine-v2'
        $settings = @{GOOS='linux';GOARCH='amd64';CGO_ENABLED='0';GOCACHE=(Join-Path $runtime 'go-cache');
            GOMODCACHE=(Join-Path $runtime 'go-module-cache');GOTOOLCHAIN='local';GOPROXY='off';GOSUMDB='off';GOENV='off';GOWORK='off';GOFLAGS=''}
        $previous = @{}
        foreach ($name in $settings.Keys) { $previous[$name] = [Environment]::GetEnvironmentVariable($name) }
        Push-Location $root
        try {
            foreach ($name in $settings.Keys) { [Environment]::SetEnvironmentVariable($name,$settings[$name]) }
            $env:GOOS='linux';$env:GOARCH='amd64';$env:CGO_ENABLED='0'
            $binary = Join-Path $work 'enrollment-test'
            & go.exe test -mod=mod "-modfile=$moduleFile" -c -trimpath -tags callbackenrollmentqa -o $binary ./internal/routing
            if ($LASTEXITCODE -ne 0) { throw 'Could not compile the offline enrollment qualification.' }
            $digest = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
            Kube -n $namespace cp "bin/projectpoutine-v2/$namespace/enrollment-test" 'postgres:/station-db/enrollment-test' --no-preserve=true | Out-Null
            if ($PrivateTransport) {
                $transport = Join-Path $work 'transport-test'
                & go.exe test -mod=mod "-modfile=$moduleFile" -c -trimpath -tags callbackenrollmenttransportqa -o $transport ./cmd/platform
                if ($LASTEXITCODE -ne 0) { throw 'Could not compile the offline enrollment transport qualification.' }
                $transportDigest = (Get-FileHash -LiteralPath $transport -Algorithm SHA256).Hash.ToLowerInvariant()
            }
        } finally {
            foreach ($name in $previous.Keys) { [Environment]::SetEnvironmentVariable($name,$previous[$name]) }
            Pop-Location
        }
        $probe = @"
set -eu
test "`$(sha256sum /station-db/enrollment-test | cut -d ' ' -f1)" = '$digest'
chmod 0500 /station-db/enrollment-test
export PGPASSWORD=`$(cat /station-db/pg-password)
export V2_ENROLLMENT_QA_DATABASE='$database'
exec /station-db/enrollment-test -test.run '^TestCallbackEnrollmentPreparationPostgres$' -test.v -test.timeout 45s
"@
        $probe | & $kubectl @scope -n $namespace exec -i postgres '--' /bin/sh -ec "tr -d '\015' | /bin/sh -se"
        if ($LASTEXITCODE -ne 0) { throw 'Independent enrollment SQL qualification failed.' }
        if ($PrivateTransport) {
            try { Invoke-EnrollmentTransportQualification $transportDigest }
            catch {
                # Retain only test state markers. The underlying envelopes and
                # credentials stay in the disposable Pod memory and storage.
                foreach ($entry in @(@{Name='postgres';Path='/station-db/seed.log'},@{Name=$receiver;Path='/probe/listener.log'})) {
                    try {
                        Invoke-EnrollmentShell $entry.Name "if test -f $($entry.Path); then grep -E '^(=== RUN|--- (PASS|FAIL):|ENROLLMENT_TRANSPORT_READY|disposable enrollment scope ready|PASS`$|FAIL`$)' $($entry.Path) || true; fi"
                    } catch { Write-Output "No test markers were available for $($entry.Name)." }
                }
                throw
            }
        }
    } finally {
        if (Test-Path -LiteralPath $work) {
            $resolved = (Resolve-Path -LiteralPath $work).Path
            $expected = Join-Path (Resolve-Path -LiteralPath (Join-Path $root 'bin/projectpoutine-v2')).Path $namespace
            if ($resolved -cne $expected -or $namespace -cnotmatch '^voice-enroll-qa-[a-f0-9]{12}$') { throw 'Unexpected qualification build directory.' }
            Remove-Item -LiteralPath $resolved -Recurse -Force
        }
    }
} finally {
    if ($uid) {
        $object = (Kube get namespace $namespace -o json) | ConvertFrom-Json
        if ($object.metadata.uid -cne $uid -or $object.metadata.labels.'projectpoutine.qa/enrollment' -cne $suffix) {
            throw 'Disposable namespace identity changed. Cleanup was refused.'
        }
        $delete = @{apiVersion='v1';kind='DeleteOptions';preconditions=@{uid=$uid}} | ConvertTo-Json -Compress
        $delete | & $kubectl @scope delete --raw "/api/v1/namespaces/$namespace" -f - | Out-Null
        if ($LASTEXITCODE -ne 0) { throw 'Could not remove the exact disposable namespace.' }
        Kube wait --for=delete "namespace/$namespace" --timeout=65s | Out-Null
        Write-Output "Removed exact disposable enrollment namespace $namespace by UID."
    }
    if ((Get-EnrollmentIdentity $installed 'postgres-0' 'poutine_v2') -cne $sourceIdentity -or
        (Kube -n $installed get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUid) {
        throw 'Installed PostgreSQL identity changed during the independent release rehearsal.'
    }
}
