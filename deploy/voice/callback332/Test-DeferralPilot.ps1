function Add-CallbackDeferralRedis($Pod) {
    $redisImage = 'docker.io/library/redis:7.4-alpine@sha256:7f7d30b7fdd09467bac58198a1f166dd69789d348d4fe859cccb20e0cf287fbe'
    $redisStartup = @'
set -eu
for delay in $(seq 1 45); do
    if test -r /matcher-auth/users.acl; then
        exec redis-server --bind 127.0.0.1 --port 6389 --protected-mode yes --save '' --appendonly no --dir /tmp --aclfile /matcher-auth/users.acl
    fi
    sleep 1
done
exit 1
'@
    $Pod.spec.volumes += @{name='deferral-redis-auth';emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    $Pod.spec.containers[0].volumeMounts += @{name='deferral-redis-auth';mountPath='/deferral-redis-auth'}
    $Pod.spec.containers += @{
        name='deferral-redis';image=$redisImage;imagePullPolicy='Never';command=@('/bin/sh','-ec',$redisStartup.Replace("`r`n","`n"))
        securityContext=@{runAsNonRoot=$true;runAsUser=999;runAsGroup=999;allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
        resources=@{requests=@{cpu='30m';memory='16Mi'};limits=@{cpu='200m';memory='96Mi'}}
        volumeMounts=@(@{name='deferral-redis-auth';mountPath='/matcher-auth';readOnly=$true})
    }
}

function Assert-CallbackDeferralRedis($Pod) {
    $redis = @($Pod.spec.containers | Where-Object name -CEQ 'deferral-redis')
    $status = @($Pod.status.containerStatuses | Where-Object name -CEQ 'deferral-redis')
    $auth = @($Pod.spec.volumes | Where-Object name -CEQ 'deferral-redis-auth')
    $writer = @($Pod.spec.containers[0].volumeMounts | Where-Object name -CEQ 'deferral-redis-auth')
    if ($redis.Count -ne 1 -or $status.Count -ne 1 -or !$status[0].ready -or
        $redis[0].image -cnotmatch '@sha256:7f7d30b7fdd09467bac58198a1f166dd69789d348d4fe859cccb20e0cf287fbe$' -or
        $status[0].imageID -cnotlike '*@sha256:7f7d30b7fdd09467bac58198a1f166dd69789d348d4fe859cccb20e0cf287fbe' -or
        $redis[0].securityContext.runAsUser -ne 999 -or !$redis[0].securityContext.runAsNonRoot -or
        $redis[0].securityContext.allowPrivilegeEscalation -ne $false -or !$redis[0].securityContext.readOnlyRootFilesystem -or
        $redis[0].securityContext.capabilities.drop -notcontains 'ALL' -or $redis[0].securityContext.capabilities.add -or
        $redis[0].ports -or $redis[0].env -or $redis[0].envFrom -or
        ($redis[0].command -join ' ') -cnotmatch 'redis-server --bind 127\.0\.0\.1 --port 6389 --protected-mode yes' -or
        $redis[0].volumeMounts.Count -ne 1 -or $redis[0].volumeMounts[0].name -cne 'deferral-redis-auth' -or
        $redis[0].volumeMounts[0].mountPath -cne '/matcher-auth' -or !$redis[0].volumeMounts[0].readOnly -or
        $writer.Count -ne 1 -or $writer[0].mountPath -cne '/deferral-redis-auth' -or $writer[0].readOnly -or
        $auth.Count -ne 1 -or $auth[0].emptyDir.medium -cne 'Memory' -or $auth[0].emptyDir.sizeLimit -cne '1Mi') {
        throw 'The disposable deferral Redis identity or credential mount does not match.'
    }
}

function Invoke-CallbackDeferralShell([string] $Name, [string] $Container, [string] $Script, [int] $Timeout = 30) {
    $body = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n")))
    $result = @(& $kubectl --kubeconfig $kubeconfig --context $context -n $namespace "--request-timeout=${Timeout}s" `
        exec $Name -c $Container -- sh -ec "printf %s $body | base64 -d | sh -se")
    if ($LASTEXITCODE -ne 0) {
        $failureLog = Join-Path $root "bin/projectpoutine-v2/$Name-deferral-$Container.log"
        $result | Set-Content -LiteralPath $failureLog -Encoding UTF8
        throw "The disposable deferral step failed in $Container. See $failureLog."
    }
    $result
}

function Wait-CallbackLifecycleChromeReady($Backend, $Forward, [string] $BackendLog, [string] $ForwardLog) {
    $expires = [DateTime]::UtcNow.AddSeconds(18)
    do {
        $ready = Select-String -LiteralPath $BackendLog -Pattern '^CALLBACK_LIFECYCLE_CHROME_READY (\{.*\})$' | Select-Object -First 1
        $listening = Select-String -LiteralPath $ForwardLog -Pattern '^Forwarding from 127[.]0[.]0[.]1:29343' -Quiet
        if ($ready -and $listening) { return $ready.Matches[0].Groups[1].Value }
        if ($Backend.HasExited -or $Forward.HasExited) { break }
        Start-Sleep -Milliseconds 100
    } while ([DateTime]::UtcNow -lt $expires)
    throw "Callback lifecycle Chrome did not start. See $BackendLog and $ForwardLog."
}

function Invoke-CallbackLifecycleChrome([string] $Name, [string] $TestBody) {
    $argsForPod = @('--kubeconfig',$kubeconfig,'--context',$context,'-n',$namespace)
    $logBase = Join-Path $root "bin/projectpoutine-v2/$Name-lifecycle-chrome"
    $backendLog = "$logBase-backend.log"
    $forwardLog = "$logBase-forward.log"
    $browserLog = "$logBase-browser.log"
    $readyFile = "$logBase-ready.json"
    $children = @()
    try {
        $backend = Start-StationExec $argsForPod $Name 'voice-switch' $TestBody $backendLog
        $children += $backend
        $forward = Start-Process -FilePath $kubectl -ArgumentList ($argsForPod + @('port-forward','--address','127.0.0.1',"pod/$Name",'29343:29343')) `
            -WindowStyle Hidden -PassThru -RedirectStandardOutput $forwardLog -RedirectStandardError "$forwardLog.err"
        $children += $forward
        $ready = Wait-CallbackLifecycleChromeReady $backend $forward $backendLog $forwardLog
        $config = $ready | ConvertFrom-Json
        if ($config.url -cne 'https://localhost:29343' -or $config.nonce -cnotmatch '^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$') {
            throw 'The callback lifecycle Chrome handshake escaped its isolated scope.'
        }
        $actorPattern = '^CALLBACK_LIFECYCLE_CHROME_VERIFIED ' + [Regex]::Escape($config.nonce) + '$'
        [IO.File]::WriteAllText($readyFile,$ready,[Text.UTF8Encoding]::new($false))
        $probe = Join-Path $root 'deploy/voice/callback332/callback-lifecycle-chrome-qa.cjs'
        $browser = Start-Process -FilePath (Get-Command node.exe).Source -ArgumentList @(('"' + $probe + '"'),('"' + $readyFile + '"')) `
            -WindowStyle Hidden -PassThru -RedirectStandardOutput $browserLog -RedirectStandardError "$browserLog.err"
        $children += $browser
        $null = $browser.Handle
        if (!$browser.WaitForExit(65000)) {
            throw "Callback lifecycle Chrome did not exit on time. See $browserLog and $browserLog.err."
        }
        if ($browser.ExitCode -ne 0) {
            throw "Callback lifecycle Chrome exited with status $($browser.ExitCode). See $browserLog and $browserLog.err."
        }
        if (!(Select-String -LiteralPath $browserLog -Pattern $actorPattern -CaseSensitive -Quiet)) {
            throw "Callback lifecycle Chrome did not verify the prepared nonce. See $browserLog."
        }
        Assert-StationExit $backend $backendLog
        if (!(Select-String -LiteralPath $backendLog -Pattern '^--- PASS: TestCallbackLifecyclePostgres(?: |$)' -CaseSensitive -Quiet) -or
            !(Select-String -LiteralPath $backendLog -Pattern $actorPattern -CaseSensitive -Quiet)) {
            throw "Callback lifecycle PostgreSQL did not pass for the prepared nonce. See $backendLog and $backendLog.err."
        }
    } finally {
        foreach ($child in $children) {
            if (!$child.HasExited) { Stop-Process -Id $child.Id -ErrorAction SilentlyContinue }
            $child.Dispose()
        }
        if (Test-Path -LiteralPath $readyFile -PathType Leaf) { Remove-Item -LiteralPath $readyFile }
    }
    Get-Content -LiteralPath $browserLog
    Write-Output "CALLBACK_LIFECYCLE_CHROME_WRAPPER_VERIFIED $($config.nonce)"
}

function Invoke-CallbackDeferralPilot([string] $Name, [string] $Digest) {
    Invoke-Kube -n $namespace cp internal/voice/callback_deferral_pilot.sql "${Name}:/qa-db/callback-deferral.sql" -c station-postgres
    if ($CallbackLifecycle) {
        Invoke-Kube -n $namespace cp internal/history/callback_lifecycle_pilot.sql "${Name}:/qa-db/callback-lifecycle.sql" -c station-postgres
    }
    if ($CallbackPlatformRetry) {
        Invoke-Kube -n $namespace cp internal/voice/callback_platform_retry_pilot.sql "${Name}:/qa-db/callback-platform-retry.sql" -c station-postgres
        Invoke-CallbackDeferralShell $Name 'voice-switch' @'
set -eu
umask 027
for role in report apply; do
    file="/station-db-auth/platform-fault-$role-password"
    LC_ALL=C od -An -N32 -tx1 /dev/urandom | tr -d ' \n' > "$file"
    test "$(wc -c < "$file")" -eq 64
done
test "$(cat /station-db-auth/platform-fault-report-password)" != "$(cat /station-db-auth/platform-fault-apply-password)"
'@
    }
    if ($CallbackPlatformRetryHTTP) {
        Invoke-Kube -n $namespace cp internal/voice/callback_station_service.sql "${Name}:/qa-db/platform-retry-station-service.sql" -c station-postgres
    }
    if ($CallbackManualDeferral) {
        Invoke-Kube -n $namespace cp internal/voice/callback_manual_deferral_pilot.sql "${Name}:/qa-db/callback-manual-deferral.sql" -c station-postgres
        Invoke-CallbackDeferralShell $Name 'voice-switch' @'
set -eu
umask 027
LC_ALL=C od -An -N32 -tx1 /dev/urandom | tr -d ' \n' > /station-db-auth/manual-deferral-password
test "$(wc -c < /station-db-auth/manual-deferral-password)" -eq 64
for prior in password pickup-password settle-password no-answer-consume-password; do
    test "$(cat /station-db-auth/manual-deferral-password)" != "$(cat "/station-db-auth/$prior")"
done
'@
    }
    Invoke-CallbackDeferralShell $Name 'voice-switch' @'
set -eu
umask 027
new_password() {
    LC_ALL=C od -An -N32 -tx1 /dev/urandom | tr -d ' \n'
}
for entry in deferral-scan-password deferral-mutate-password deferral-cancel-password; do
    new_password > "/station-db-auth/$entry"
    test "$(wc -c < "/station-db-auth/$entry")" -eq 64
done
test "$(cat /station-db-auth/deferral-scan-password)" != "$(cat /station-db-auth/deferral-mutate-password)"
test "$(cat /station-db-auth/deferral-scan-password)" != "$(cat /station-db-auth/deferral-cancel-password)"
test "$(cat /station-db-auth/deferral-mutate-password)" != "$(cat /station-db-auth/deferral-cancel-password)"
for entry in deferral-scan-password deferral-mutate-password deferral-cancel-password; do
    for prior in password receipt-password timer-receipt-password no-answer-classification-password no-answer-consume-password; do
        test "$(cat "/station-db-auth/$entry")" != "$(cat "/station-db-auth/$prior")"
    done
done
new_password > /deferral-redis-auth/password
test "$(wc -c < /deferral-redis-auth/password)" -eq 64
hash="$(sha256sum /deferral-redis-auth/password | cut -d ' ' -f 1)"
printf 'user default off\nuser v2_matcher reset on #%s ~poutine:v2:match:* +ping +eval +set\n' "$hash" > /deferral-redis-auth/users.acl.new
mv /deferral-redis-auth/users.acl.new /deferral-redis-auth/users.acl
'@
    Invoke-CallbackDeferralShell $Name 'station-postgres' @'
set -eu
export PGPASSWORD="$(cat /station-db-auth/password)"
set -- -X -q -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d ppv2_offer_qa_callback_lifecycle
psql "$@" -f /qa-db/callback-deferral.sql
psql "$@" -f /qa-db/callback-deferral.sql
if test -f /qa-db/callback-manual-deferral.sql; then
    psql "$@" -f /qa-db/callback-manual-deferral.sql
    psql "$@" -f /qa-db/callback-manual-deferral.sql
fi
if test -f /qa-db/callback-platform-retry.sql; then
    if test -f /qa-db/platform-retry-station-service.sql; then
        psql "$@" -f /qa-db/platform-retry-station-service.sql
        psql "$@" -f /qa-db/platform-retry-station-service.sql
    fi
    psql "$@" -f /qa-db/callback-platform-retry.sql
    psql "$@" -f /qa-db/callback-platform-retry.sql
fi
if test -f /qa-db/callback-lifecycle.sql; then
    psql "$@" -1 -f /qa-db/callback-lifecycle.sql
    psql "$@" -1 -f /qa-db/callback-lifecycle.sql
fi
psql "$@" <<'SQL'
DO $passwords$
BEGIN
    EXECUTE format('ALTER ROLE v2_callback_deferral_scan_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/deferral-scan-password'));
    EXECUTE format('ALTER ROLE v2_callback_deferral_mutate_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/deferral-mutate-password'));
    EXECUTE format('ALTER ROLE v2_callback_deferral_cancel_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/deferral-cancel-password'));
    IF pg_catalog.to_regrole('v2_callback_manual_deferral_runtime_qa') IS NOT NULL THEN
        EXECUTE format('ALTER ROLE v2_callback_manual_deferral_runtime_qa PASSWORD %L',
            pg_catalog.pg_read_file('/station-db-auth/manual-deferral-password'));
    END IF;
    IF pg_catalog.to_regrole('v2_callback_platform_fault_report_runtime_qa') IS NOT NULL THEN
        EXECUTE format('ALTER ROLE v2_callback_platform_fault_report_runtime_qa PASSWORD %L',
            pg_catalog.pg_read_file('/station-db-auth/platform-fault-report-password'));
        EXECUTE format('ALTER ROLE v2_callback_platform_fault_apply_runtime_qa PASSWORD %L',
            pg_catalog.pg_read_file('/station-db-auth/platform-fault-apply-password'));
    END IF;
END
$passwords$;
SQL
'@
    Invoke-CallbackDeferralShell $Name 'deferral-redis' @'
set -eu
export REDISCLI_AUTH="$(cat /matcher-auth/password)"
for delay in $(seq 1 8); do
    if test "$(redis-cli --raw -h 127.0.0.1 -p 6389 --user v2_matcher PING 2>/dev/null)" = PONG; then exit 0; fi
    sleep 1
done
exit 1
'@
    $tests = @'
set -eu
test "$(sha256sum /voice-runtime/callback-persistence | cut -d ' ' -f 1)" = __DIGEST__
chmod 700 /voice-runtime/callback-persistence
export V2_CALLBACK_OFFER_TEST_DSN="postgres://station_qa:$(cat /station-db-auth/password)@127.0.0.1:5439/ppv2_offer_qa_callback_lifecycle?sslmode=disable"
export V2_CALLBACK_DEFERRAL=1
export V2_CALLBACK_DEFERRAL_SCAN_PASSWORD="$(cat /station-db-auth/deferral-scan-password)"
export V2_CALLBACK_DEFERRAL_MUTATE_PASSWORD="$(cat /station-db-auth/deferral-mutate-password)"
export V2_CALLBACK_DEFERRAL_CANCEL_PASSWORD="$(cat /station-db-auth/deferral-cancel-password)"
export V2_CALLBACK_DEFERRAL_REDIS_ADDR=127.0.0.1:6389
export V2_CALLBACK_DEFERRAL_REDIS_PASSWORD="$(cat /deferral-redis-auth/password)"
export V2_CALLBACK_RECEIPT_INGRESS_PASSWORD="$(cat /station-db-auth/receipt-password)"
export V2_CALLBACK_TIMER_RECEIPT_INGRESS_PASSWORD="$(cat /station-db-auth/timer-receipt-password)"
export V2_CALLBACK_NO_ANSWER_CLASSIFICATION_PASSWORD="$(cat /station-db-auth/no-answer-classification-password)"
export V2_CALLBACK_NO_ANSWER_CONSUME_PASSWORD="$(cat /station-db-auth/no-answer-consume-password)"
if test __REAL_WORKER__ = 1; then
    export V2_CALLBACK_DEFERRAL_REAL_WORKER_QA=1
    exec /voice-runtime/callback-persistence -test.run '^TestCallbackDeferralWorkerPostgresRedis$' -test.v -test.timeout 140s
fi
if test __CALLBACK_LIFECYCLE__ = 1; then
    export V2_CALLBACK_LIFECYCLE_QA=1
    export V2_CALLBACK_LIFECYCLE_CHROME_QA=__CALLBACK_LIFECYCLE_CHROME__
    exec /voice-runtime/callback-persistence -test.run '^TestCallbackLifecyclePostgres$' -test.v -test.timeout 95s
fi
if test __PLATFORM_RETRY__ = 1; then
    export V2_CALLBACK_PLATFORM_RETRY_QA=1
    export V2_CALLBACK_PLATFORM_FAULT_REPORT_PASSWORD="$(cat /station-db-auth/platform-fault-report-password)"
    export V2_CALLBACK_PLATFORM_FAULT_APPLY_PASSWORD="$(cat /station-db-auth/platform-fault-apply-password)"
    export V2_CALLBACK_STATION_AUTHORITY_PASSWORD="$(cat /station-db-auth/runtime-password)"
    if test __PLATFORM_HTTP__ = 1; then
        export V2_CALLBACK_PLATFORM_RETRY_HTTP_QA=1
        exec /voice-runtime/callback-persistence -test.run '^TestCallbackPlatformFaultPrivateHTTPPostgres$' -test.v -test.timeout 75s
    fi
    exec /voice-runtime/callback-persistence -test.run '^TestCallbackPlatformRetryPilotIntegration$' -test.v -test.timeout 285s
fi
if test __MANUAL__ = 1; then
    export V2_CALLBACK_MANUAL_DEFERRAL_PILOT_QA=1
    export V2_CALLBACK_MANUAL_DEFERRAL_HISTORY_QA=__MANUAL_HISTORY__
    export V2_CALLBACK_MANUAL_DEFERRAL_PASSWORD="$(cat /station-db-auth/manual-deferral-password)"
    export V2_CALLBACK_PICKUP_PROJECTION_PASSWORD="$(cat /station-db-auth/pickup-password)"
    export V2_CALLBACK_TERMINAL_SETTLEMENT_PASSWORD="$(cat /station-db-auth/settle-password)"
    export V2_CALLBACK_STATION_AUTHORITY_PASSWORD="$(cat /station-db-auth/runtime-password)"
    if test __MANUAL_HTTP__ = 1; then
        export V2_CALLBACK_MANUAL_DEFERRAL_HTTP_QA=1
        exec /voice-runtime/callback-persistence -test.run '^TestCallbackManualDeferralPrivateHTTPPostgres$' -test.v -test.timeout 75s
    fi
    exec /voice-runtime/callback-persistence -test.run '^TestCallbackManualDeferralPilotIntegration$' -test.v -test.timeout 145s
fi
exec /voice-runtime/callback-persistence -test.run '^TestCallbackDeferral(PostgresRedis|CancellationPostgres)$' -test.v -test.timeout 145s
'@
    $manual = if ($CallbackManualDeferral) { '1' } else { '0' }
    $manualHTTP = if ($CallbackManualDeferralHTTP) { '1' } else { '0' }
    $manualHistory = if ($CallbackManualDeferral -and $CallbackQualifiedPickupHistory) { '1' } else { '0' }
    $platformRetry = if ($CallbackPlatformRetry) { '1' } else { '0' }
    $platformHTTP = if ($CallbackPlatformRetryHTTP) { '1' } else { '0' }
    $timeout = if ($CallbackPlatformRetry -and !$CallbackPlatformRetryHTTP) { 300 } else { 165 }
    $lifecycle = if ($CallbackLifecycle) { '1' } else { '0' }
    $chrome = if ($CallbackLifecycleChrome) { '1' } else { '0' }
    $worker = if ($CallbackDeferralWorker) { '1' } else { '0' }
    $testBody = $tests.Replace('__DIGEST__',$Digest).Replace('__MANUAL__',$manual).Replace('__MANUAL_HTTP__',$manualHTTP).Replace('__MANUAL_HISTORY__',$manualHistory).Replace('__PLATFORM_RETRY__',$platformRetry).Replace('__PLATFORM_HTTP__',$platformHTTP).Replace('__CALLBACK_LIFECYCLE__',$lifecycle).Replace('__CALLBACK_LIFECYCLE_CHROME__',$chrome).Replace('__REAL_WORKER__',$worker)
    if ($CallbackDeferralWorker) {
        Invoke-CallbackDeferralWorker $Name $testBody
        return
    }
    if ($CallbackLifecycleChrome) {
        Invoke-CallbackLifecycleChrome $Name $testBody
        return
    }
    $result = @(Invoke-CallbackDeferralShell $Name 'voice-switch' $testBody $timeout)
    $result
    if ($CallbackLifecycle) {
        if (!($result -cmatch '^--- PASS: TestCallbackLifecyclePostgres(?: |$)')) {
            throw 'The disposable signed-in callback lifecycle PostgreSQL test did not pass.'
        }
        return
    }
    if ($CallbackPlatformRetryHTTP) {
        if (!($result -match '^--- PASS: TestCallbackPlatformFaultPrivateHTTPPostgres(?:\s|$)')) {
            throw 'The disposable platform retry mTLS and PostgreSQL test did not pass.'
        }
        return
    }
    if ($CallbackPlatformRetry) {
        if (!($result -match '^--- PASS: TestCallbackPlatformRetryPilotIntegration(?:\s|$)')) {
            throw 'The disposable platform retry PostgreSQL and Redis test did not pass.'
        }
        return
    }
    if ($CallbackManualDeferralHTTP) {
        if (!($result -match '^--- PASS: TestCallbackManualDeferralPrivateHTTPPostgres(?:\s|$)')) {
            throw 'The disposable manual Call Later signed-in TLS and PostgreSQL test did not pass.'
        }
        return
    }
    if ($CallbackManualDeferral) {
        if (!($result -match '^--- PASS: TestCallbackManualDeferralPilotIntegration(?:\s|$)')) {
            throw 'The disposable manual Call Later PostgreSQL and Redis test did not pass.'
        }
        return
    }
    if (!($result -match '^--- PASS: TestCallbackDeferralPostgresRedis(?:\s|$)') -or
        !($result -match '^--- PASS: TestCallbackDeferralCancellationPostgres(?:\s|$)')) {
        throw 'The disposable PostgreSQL and Redis callback deferral qualification did not execute successfully.'
    }
}
