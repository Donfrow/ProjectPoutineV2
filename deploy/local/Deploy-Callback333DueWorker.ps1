[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$namespace = 'projectpoutine-v2'
$kube = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n',$namespace)
$image = 'docker.io/projectpoutine-v2/callback-deferral@sha256:0a10a829ca973df37782b8a7edd9afbde89a4df19ba28e065b4d400a5c3e99f4'
$imageConfig = 'sha256:51049560cfc708d11a549eb41482e0b1b21b8a5b90288436121588b9902bd44f'
$dbUID = '36740ce8-b923-4849-82e0-903180fd8c94'
$install = [Guid]::NewGuid().ToString('N')
$scanRole = 'v2_callback_deferral_scan_runtime'
$resumeRole = 'v2_callback_deferral_mutate_runtime'
$resources = @('deployment/callback-deferral','networkpolicy/callback-deferral-egress','networkpolicy/callback-deferral-database-access',
    'secret/callback-deferral-scan-db','secret/callback-deferral-resume-db')
$psql = @('exec','-i','postgres-0','--','psql','-XqAtw','-U','v2_bootstrap','-d','poutine_v2','-v','ON_ERROR_STOP=1')

function Invoke-WorkerKube {
    & kubectl @kube @args
    if ($LASTEXITCODE) { throw 'The pinned V2 Kubernetes operation failed.' }
}

function Invoke-WorkerSQL([string] $SQL) {
    $output = $SQL | & kubectl @kube @psql 2>$null
    if ($LASTEXITCODE) { throw 'The guarded worker database operation failed.' }
    $output
}

function Assert-WorkerEndpoint {
    $service = Invoke-WorkerKube get service postgres -o json | ConvertFrom-Json
    $db = Invoke-WorkerKube get pod postgres-0 -o json | ConvertFrom-Json
    $slices = Invoke-WorkerKube get endpointslice -l kubernetes.io/service-name=postgres -o json | ConvertFrom-Json
    $endpoints = @($slices.items | ForEach-Object endpoints)
    if ($service.metadata.uid -cne '2cdcec34-a417-435f-93be-72206e25350f' -or $service.spec.clusterIP -cne 'None' -or
        $service.spec.type -cne 'ClusterIP' -or $service.spec.externalIPs -or $service.spec.ports.Count -ne 1 -or
        $service.spec.ports[0].port -ne 5432 -or $db.metadata.uid -cne $dbUID -or $db.metadata.deletionTimestamp -or
        $db.status.podIP -cne '10.42.0.19' -or $db.spec.hostNetwork -or
        $db.status.containerStatuses.Count -ne 1 -or !$db.status.containerStatuses[0].ready -or
        $db.status.containerStatuses[0].imageID -cne 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37' -or
        $endpoints.Count -ne 1 -or $endpoints[0].targetRef.uid -cne $dbUID -or !$endpoints[0].conditions.ready -or
        ($endpoints[0].addresses -join '|') -cne $db.status.podIP) { throw 'The pinned isolated PostgreSQL endpoint changed.' }
}

function New-WorkerCredential {
    $random = [Security.Cryptography.RandomNumberGenerator]::Create()
    $bytes = New-Object byte[] 32
    $salt = New-Object byte[] 16
    try { $random.GetBytes($bytes); $random.GetBytes($salt) } finally { $random.Dispose() }
    $password = [BitConverter]::ToString($bytes).Replace('-','').ToLowerInvariant()
    [Array]::Clear($bytes,0,$bytes.Length)
    $derive = [Security.Cryptography.Rfc2898DeriveBytes]::new($password,$salt,4096,[Security.Cryptography.HashAlgorithmName]::SHA256)
    try { $salted = $derive.GetBytes(32) } finally { $derive.Dispose() }
    $hmac = [Security.Cryptography.HMACSHA256]::new($salted)
    $hash = [Security.Cryptography.SHA256]::Create()
    try {
        $stored = $hash.ComputeHash($hmac.ComputeHash([Text.Encoding]::ASCII.GetBytes('Client Key')))
        $server = $hmac.ComputeHash([Text.Encoding]::ASCII.GetBytes('Server Key'))
        $verifier = 'SCRAM-SHA-256$4096:' + [Convert]::ToBase64String($salt) + '$' +
            [Convert]::ToBase64String($stored) + ':' + [Convert]::ToBase64String($server)
        @{password=$password;verifier=$verifier}
    } finally {
        $hash.Dispose(); $hmac.Dispose(); [Array]::Clear($salted,0,$salted.Length)
    }
}

function New-WorkerSecret([string] $Name, [string] $Role, [string] $Password) {
    $dsn = "postgres://${Role}:${Password}@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable"
    $secret = @{apiVersion='v1';kind='Secret';immutable=$true;type='Opaque';
        metadata=@{name=$Name;namespace=$namespace;labels=@{'projectpoutine.version'='v2';'projectpoutine.worker-install'=$install}};
        data=@{'database-url'=[Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes($dsn))}}
    ConvertTo-Json -InputObject $secret -Depth 8 -Compress | & kubectl @kube create -f - -o name 2>$null | Out-Null
    if ($LASTEXITCODE) { throw 'Could not create the private immutable worker credential.' }
}

if ((Invoke-WorkerKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472') {
    throw 'Expected the local V2 cluster.'
}
Assert-WorkerEndpoint
foreach ($reference in $resources) {
    if (Invoke-WorkerKube get $reference --ignore-not-found -o name) { throw "A worker resource already exists at $reference." }
}
$oldWorkloads = Invoke-WorkerKube get deployment voice-switch platform-tenant -o 'custom-columns=NAME:.metadata.name,UID:.metadata.uid,GEN:.metadata.generation' --no-headers
$labels = @{'app.kubernetes.io/name'='callback-deferral';'projectpoutine.version'='v2'}
$policies = (Invoke-WorkerKube get networkpolicy -o json | ConvertFrom-Json).items
foreach ($policy in $policies) {
    $selector = $policy.spec.podSelector
    $exclude = @($selector.matchLabels.PSObject.Properties | Where-Object { $_ -and $labels[$_.Name] -cne $_.Value })
    if (!$exclude.Count -and ($policy.spec.ingress -or $policy.spec.egress)) {
        throw 'An existing network policy could broaden the worker network boundary.'
    }
}

$guard = @'
BEGIN;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='5s';
SET LOCAL log_statement='none';
SET LOCAL log_min_error_statement='panic';
SET LOCAL synchronous_commit=on;
SELECT pg_advisory_xact_lock(963634) AS worker_lock \gset
DO $guard$
BEGIN
    IF session_user<>'v2_bootstrap' OR current_database()<>'poutine_v2' OR inet_server_addr() IS NOT NULL
       OR (SELECT system_identifier::text FROM pg_control_system())<>'7714077369538420775'
       OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384
       OR obj_description('v2_voice.callback_local_deferral_install'::regclass) IS DISTINCT FROM
          '3.33 reviewed catalog e00a57dfa8082ad900826c324bd6e68b67fdd2f8d7028e2d21b2923ec8d3e4bd'
       OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy)
       OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
       OR EXISTS (SELECT FROM pg_hba_file_rules WHERE error IS NOT NULL OR (type LIKE 'host%' AND
           NOT (auth_method='scram-sha-256' OR (auth_method='trust' AND address IN ('127.0.0.1','::1')))))
       OR NOT EXISTS (SELECT FROM pg_hba_file_rules WHERE type='host' AND address='all' AND auth_method='scram-sha-256')
    THEN RAISE EXCEPTION 'Unexpected worker database, catalog or authentication boundary'; END IF;
END;
$guard$;
'@
$roleGuard = @'
DO $roles$
DECLARE
    names text[] := ARRAY['v2_callback_deferral_scan_runtime','v2_callback_deferral_mutate_runtime','v2_callback_deferral_cancel_runtime'];
BEGIN
    IF (SELECT count(*) FROM pg_authid WHERE rolname=ANY(names) AND rolpassword IS NULL AND NOT
           (rolcanlogin OR rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls))<>3
       OR EXISTS (SELECT FROM pg_auth_members AS m JOIN pg_roles AS p ON p.oid IN (m.roleid,m.member) WHERE p.rolname=ANY(names))
       OR EXISTS (SELECT FROM pg_stat_activity WHERE usename=ANY(names))
       OR NOT has_function_privilege(names[1],'v2_voice.installed_scan_callback_deferrals(integer,timestamptz,uuid,uuid,bigint)','EXECUTE')
       OR NOT has_function_privilege(names[2],'v2_voice.installed_apply_callback_deferral(uuid,uuid,bigint,timestamptz,text)','EXECUTE')
       OR has_function_privilege(names[1],'v2_voice.installed_apply_callback_deferral(uuid,uuid,bigint,timestamptz,text)','EXECUTE')
       OR has_function_privilege(names[2],'v2_voice.installed_scan_callback_deferrals(integer,timestamptz,uuid,uuid,bigint)','EXECUTE')
    THEN RAISE EXCEPTION 'Unexpected purpose-role state or ACL'; END IF;
END;
$roles$;
'@
Invoke-WorkerSQL "$guard`n$roleGuard`nROLLBACK;" | Out-Null
$scan = New-WorkerCredential
$resume = New-WorkerCredential
if ($scan.password -ceq $resume.password) { throw 'Expected separate worker credentials.' }

try {
    New-WorkerSecret 'callback-deferral-scan-db' $scanRole $scan.password
    New-WorkerSecret 'callback-deferral-resume-db' $resumeRole $resume.password
    $manifest = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'callback-deferral.yaml'))
    if ([regex]::Matches($manifest,'  replicas: 0').Count -ne 1 -or
        [regex]::Matches($manifest,'docker\.io/projectpoutine-v2/callback-deferral:local').Count -ne 1) {
        throw 'Expected the exact default-off worker manifest.'
    }
    $manifest = $manifest.Replace('docker.io/projectpoutine-v2/callback-deferral:local',$image).
        Replace('  namespace: projectpoutine-v2',("  namespace: projectpoutine-v2`n  annotations:`n    projectpoutine.worker-install: '$install'"))
    $manifest | & kubectl @kube create -f - -o name
    if ($LASTEXITCODE) { throw 'Could not create the scoped worker and network policies.' }
    Assert-WorkerEndpoint
    Invoke-WorkerSQL "${guard}`n${roleGuard}`nALTER ROLE $scanRole LOGIN PASSWORD '$($scan.verifier)';`nALTER ROLE $resumeRole LOGIN PASSWORD '$($resume.verifier)';`nCOMMIT;" | Out-Null
    Start-Sleep -Seconds 3
    Invoke-WorkerKube scale deployment/callback-deferral --current-replicas=0 --replicas=1 | Out-Null
    Invoke-WorkerKube rollout status deployment/callback-deferral --timeout=60s | Out-Null
    $pods = (Invoke-WorkerKube get pods -l 'app.kubernetes.io/name=callback-deferral,projectpoutine.version=v2' -o json | ConvertFrom-Json).items
    if ($pods.Count -ne 1) { throw 'Expected exactly one ready due worker.' }
    $pod = $pods[0]
    $state = $pod.status.containerStatuses[0]
    if (!$state.ready -or $state.restartCount -gt 1 -or $state.imageID -cnotin @($image,$imageConfig) -or
        $pod.spec.containers[0].image -cne $image -or
        $pod.spec.nodeName -cne 'k3d-projectpoutine-v2-dev-server-0' -or $pod.status.podIP -cnotmatch '^10\.42\.0\.[0-9]{1,3}$' -or
        $pod.spec.securityContext.runAsUser -ne 65546 -or $pod.spec.securityContext.fsGroup -ne 65532 -or
        $pod.spec.containers[0].securityContext.readOnlyRootFilesystem -ne $true -or $pod.spec.automountServiceAccountToken -ne $false) {
        throw "Worker Pod verification failed for image $($state.imageID), node $($pod.spec.nodeName), and address $($pod.status.podIP)."
    }
    if ($state.restartCount) {
        Invoke-WorkerKube logs $pod.metadata.name -c worker --previous --tail=3 | Out-String | ForEach-Object { Write-Output "Startup retry: $($_.Trim())" }
    }
    $check = @('exec',$pod.metadata.name,'-c','worker','--','/callbackdeferral','--check')
    Invoke-WorkerKube @check | Out-Null
    $emptySweep = '^CALLBACK_DEFERRAL_SWEEP scanned=0 stored=0 replayed=0 skipped=0 failed=0 more=false scan_error=false$'
    $deadline = [DateTime]::UtcNow.AddSeconds(20)
    do {
        $logs = @(Invoke-WorkerKube logs $pod.metadata.name -c worker --tail=20)
        if (($logs -ccontains 'CALLBACK_DEFERRAL_WORKER_READY') -and @($logs -cmatch $emptySweep).Count -ge 3) { break }
        Start-Sleep -Seconds 2
    } while ([DateTime]::UtcNow -lt $deadline)
    $finalPod = Invoke-WorkerKube get pod $pod.metadata.name -o json | ConvertFrom-Json
    $finalState = $finalPod.status.containerStatuses[0]
    if (@($logs -cmatch $emptySweep).Count -lt 3 -or @($logs -cmatch '^CALLBACK_DEFERRAL_SWEEP ' -cnotmatch $emptySweep).Count -or
        !$finalState.ready -or $finalState.restartCount -ne $state.restartCount -or $finalPod.metadata.uid -cne $pod.metadata.uid) {
        throw 'The installed worker did not remain Ready across three successful empty sweeps.'
    }
    $health = Invoke-WorkerSQL @"
BEGIN READ ONLY;
SELECT (SELECT count(DISTINCT usename) FROM pg_stat_activity WHERE datname='poutine_v2' AND client_addr='$($pod.status.podIP)'::inet
      AND usename IN ('$scanRole','$resumeRole'))=2
   AND (SELECT count(*) FROM pg_authid WHERE rolname IN ('$scanRole','$resumeRole') AND rolcanlogin AND rolpassword LIKE 'SCRAM-SHA-256%')=2
   AND EXISTS (SELECT FROM pg_authid WHERE rolname='v2_callback_deferral_cancel_runtime' AND NOT rolcanlogin AND rolpassword IS NULL)
   AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
   AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy);
ROLLBACK;
"@
    if ($health -cne 't') { throw 'Independent database readback did not match both exact worker lanes.' }
    Assert-WorkerEndpoint
    $workloads = Invoke-WorkerKube get deployment voice-switch platform-tenant -o 'custom-columns=NAME:.metadata.name,UID:.metadata.uid,GEN:.metadata.generation' --no-headers
    if (($workloads -join '|') -cne ($oldWorkloads -join '|')) { throw 'Voice or Platform changed during worker startup.' }
    Write-Output "Due worker $($pod.metadata.name) is Ready. Both PostgreSQL roles authenticated and three empty sweeps passed."
} catch {
    $failure = $_
    try {
        foreach ($reference in $resources) {
            $object = Invoke-WorkerKube get $reference --ignore-not-found -o json | ConvertFrom-Json
            if (!$object -or ($object.metadata.labels.'projectpoutine.worker-install' -cne $install -and
                $object.metadata.annotations.'projectpoutine.worker-install' -cne $install)) { continue }
            Invoke-WorkerKube delete $reference --wait=true --timeout=40s | Out-Null
            if ($reference -ceq 'deployment/callback-deferral') {
                $gone = [DateTime]::UtcNow.AddSeconds(30)
                do {
                    $remaining = Invoke-WorkerKube get pods -l 'app.kubernetes.io/name=callback-deferral,projectpoutine.version=v2' -o name
                    if ($remaining) { Start-Sleep -Seconds 1 }
                } while ($remaining -and [DateTime]::UtcNow -lt $gone)
                if ($remaining) { throw 'The worker Pod still exists, so database credentials were retained.' }
            }
        }
        Invoke-WorkerSQL @"
$guard
SELECT format('ALTER ROLE %I NOLOGIN PASSWORD NULL',rolname) FROM pg_authid
WHERE (rolname,rolpassword) IN (('$scanRole','$($scan.verifier)'),('$resumeRole','$($resume.verifier)')) \gexec
DO `$cleanup`$ BEGIN
    IF EXISTS (SELECT FROM pg_authid WHERE rolname IN ('$scanRole','$resumeRole') AND (rolcanlogin OR rolpassword IS NOT NULL))
       OR EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ('$scanRole','$resumeRole'))
    THEN RAISE EXCEPTION 'Worker credentials did not return to their sealed state'; END IF;
END; `$cleanup`$;
COMMIT;
"@ | Out-Null
    } catch { throw "Due worker startup failed: $($failure.Exception.Message) Rollback also failed: $($_.Exception.Message)" }
    throw $failure
} finally {
    $scan.Clear(); $resume.Clear()
}
