function Add-BrowserStationContainers($Pod, [string] $StationImage) {
    $Pod.spec.activeDeadlineSeconds = 320
    $Pod.spec.terminationGracePeriodSeconds = 8
    $Pod.spec.shareProcessNamespace = $false
    $Pod.spec.volumes += @(
        @{name='station-ipc';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-db-auth';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-db';emptyDir=@{sizeLimit='256Mi'}},
        @{name='station-adapter';emptyDir=@{sizeLimit='48Mi'}}
    )
    $Pod.spec.containers[0].volumeMounts += @(
        @{name='station-ipc';mountPath='/station-ipc'},
        @{name='station-db-auth';mountPath='/station-db-auth'}
    )
    $postgres = @'
set -eu
umask 077
until test -r /station-db-auth/password; do sleep 1; done
mkdir -m 700 /qa-db/data
initdb -D /qa-db/data -U station_qa --auth=scram-sha-256 --pwfile=/station-db-auth/password --no-locale >/dev/null
exec postgres -D /qa-db/data -h 127.0.0.1 -p 5439 -k /qa-db
'@
    $databaseLimit = '256Mi'
    if ($CallbackStationBridgePilot) {
        $postgres = $postgres.Replace('-p 5439 -k /qa-db','-p 5439 -k /qa-db -c shared_buffers=32MB -c work_mem=2MB -c max_connections=24 -c jit=off')
        $databaseLimit = '384Mi'
    }
    $Pod.spec.containers += @(
        @{
            name='station-postgres'; image='docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
            imagePullPolicy='Never'; command=@('/bin/sh','-ec'); args=@($postgres.Replace("`r`n","`n"))
            env=@(@{name='HOME';value='/qa-db'},@{name='TMPDIR';value='/qa-db'})
            securityContext=@{runAsUser=999;runAsGroup=999;allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
            readinessProbe=@{exec=@{command=@('pg_isready','-h','127.0.0.1','-p','5439','-U','station_qa','-d','postgres')};periodSeconds=2;timeoutSeconds=2}
            resources=@{requests=@{cpu='100m';memory='80Mi'};limits=@{cpu='1';memory=$databaseLimit}}
            volumeMounts=@(@{name='station-db-auth';mountPath='/station-db-auth';readOnly=$true},@{name='station-db';mountPath='/qa-db'})
        },
        @{
            name='station-adapter';image=$StationImage;imagePullPolicy='Never';command=@('/bin/sh','-ec','exec sleep 320')
            securityContext=@{runAsUser=65534;runAsGroup=65534;allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
            resources=@{requests=@{cpu='50m';memory='32Mi'};limits=@{cpu='1';memory='128Mi'}}
            volumeMounts=@(@{name='station-ipc';mountPath='/station-ipc';readOnly=$true},@{name='station-adapter';mountPath='/qa-adapter'})
        }
    )
}

function Assert-BrowserStationContainers($Pod) {
    $adapter = $Pod.spec.containers[2]
    $database = $Pod.spec.containers[1]
    $runningDatabase = $Pod.status.containerStatuses | Where-Object name -CEQ 'station-postgres'
    $runningAdapter = $Pod.status.containerStatuses | Where-Object name -CEQ 'station-adapter'
    if ($adapter.name -cne 'station-adapter' -or $adapter.securityContext.runAsUser -ne 65534 -or
        $adapter.securityContext.allowPrivilegeEscalation -ne $false -or !$adapter.securityContext.readOnlyRootFilesystem -or
        $adapter.securityContext.capabilities.drop -notcontains 'ALL' -or $adapter.ports -or $adapter.env -or $adapter.envFrom -or
        ($adapter.volumeMounts.name -join '|') -cne 'station-ipc|station-adapter' -or !$adapter.volumeMounts[0].readOnly -or
        $database.name -cne 'station-postgres' -or $database.securityContext.runAsUser -ne 999 -or $database.ports -or
        $database.envFrom -or $Pod.spec.shareProcessNamespace -or $Pod.spec.securityContext.fsGroup -ne 65532 -or
        $runningDatabase.imageID -cnotlike '*@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37' -or
        $runningAdapter.imageID -cnotlike "*@$QualificationImageDigest") {
        throw 'Browser station processes or authority mounts are outside the fixture boundary.'
    }
}

function Start-StationExec($Arguments, $Pod, $Container, $Script, $Log) {
    $payload = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n")))
    $child = Start-Process -FilePath $kubectl -ArgumentList ($Arguments + @('--request-timeout=105s','exec',$Pod,'-c',$Container,'--','sh','-ec',
        ("`"printf %s $payload | base64 -d | sh -se`""))) -WindowStyle Hidden -PassThru -RedirectStandardOutput $Log -RedirectStandardError "$Log.err"
    $null = $child.Handle
    return $child
}

function Wait-StationBrowser($Controller, $Forward, $ControllerLog, $ForwardLog, $PortCount) {
    $startBy = [DateTime]::UtcNow.AddSeconds(18)
    do {
        $ready = Select-String -LiteralPath $ControllerLog -Pattern '^CALLBACK_BROWSER_READY url=https://localhost:29343 tenant=(hqa-[0-9a-f-]{36}) email=agent@example.invalid$' | Select-Object -Last 1
        $ports = @(Select-String -LiteralPath $ForwardLog -Pattern '^Forwarding from 127\.0\.0\.1:(29343|28572)')
        if ($ready -and $ports.Count -eq $PortCount) { return $ready.Matches[0].Groups[1].Value }
        if ($Controller.HasExited -or $Forward.HasExited) { throw "Browser station stopped before readiness. See $ControllerLog and related logs." }
        Start-Sleep -Milliseconds 150
    } while ([DateTime]::UtcNow -lt $startBy)
    throw "Browser station readiness timed out. See $ControllerLog and related logs."
}

function Assert-StationExit($Child, $Log) {
    if (!$Child.WaitForExit(12000)) { throw "The fixture did not exit on time. See $Log." }
    if ($Child.ExitCode -ne 0 -or !(Select-String -LiteralPath $Log -Pattern '^PASS$' -Quiet)) {
        throw "The fixture did not pass. Exit status $($Child.ExitCode). See $Log."
    }
}

function Invoke-BrowserStation($Name, $Runtime) {
    if ($CallbackStationBrowserIntent) {
        Invoke-CallbackBrowserIntent $Name $Runtime
        return
    }
    if ($CallbackStationPersistence) {
        Invoke-CallbackStationPersistence $Name $Runtime
        return
    }
    $platform = Join-Path $Runtime "$Name-platform-linux"
    $adapter = Join-Path $Runtime "$Name-adapter-linux"
    $recipient = Join-Path $Runtime "$Name-recipient-linux"
    $schema = Join-Path $Runtime "$Name-schema.sql"
    $module = Join-Path $Runtime "$Name-platform.mod"
    $moduleSum = Join-Path $Runtime "$Name-platform.sum"
    $processes = @()
    $timerHost = $null
    $db = 'ppv2_offer_qa_browser_station'
    $work = @('--kubeconfig',('"' + $kubeconfig + '"'),'--context',$context,'-n',$namespace)
    try {
        $existing = [Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners() |
            Where-Object { $_.Port -in @(29343,28572) }
        if ($existing) { throw 'A local process already owns a browser station fixture port.' }
        Copy-Item -LiteralPath (Join-Path $root 'go.mod') -Destination $module
        Copy-Item -LiteralPath (Join-Path $root 'go.sum') -Destination $moduleSum
        & go.exe test -mod=mod "-modfile=$module" -c -tags=callbackstationqa -trimpath -o $platform ./cmd/platform
        if ($LASTEXITCODE -ne 0) { throw 'Could not compile the tagged Platform fixture.' }
        if ($CallbackStationBrowserBridge -or $CallbackStationBrowserRingingReceipt -or $CallbackStationBrowserRingingCancel) {
            & go.exe test -mod=readonly -c -tags=callbackstationqa -trimpath -o $recipient ./cmd/voicewatch
            if ($LASTEXITCODE -ne 0) { throw 'Could not compile the tagged recipient child.' }
        }
        $originalCache = $env:GOMODCACHE
        Push-Location -LiteralPath (Join-Path $root 'deploy/voice/browsermedia')
        try {
            $env:GOMODCACHE = Join-Path $Runtime 'webrtc-transport/modules'
            & go.exe test -mod=readonly -c -tags=callbackstationqa -trimpath -o $adapter .
            if ($LASTEXITCODE -ne 0) { throw 'Could not compile the tagged browser adapter.' }
        } finally {
            $env:GOMODCACHE = $originalCache
            Pop-Location
        }
        $sql = @( 'CREATE ROLE v2_schema_owner NOLOGIN; CREATE ROLE v2_operator NOLOGIN; CREATE ROLE v2_identity NOLOGIN; CREATE ROLE v2_routing NOLOGIN; CREATE ROLE v2_workflow NOLOGIN;' )
        foreach ($file in @('identity','routing','workflowauthor','voice')) {
            $sql += Get-Content -LiteralPath (Join-Path $root "internal/$file/schema.sql") -Raw -Encoding UTF8
        }
        if ($C9History) {
            $sql += 'CREATE ROLE v2_event_relay NOLOGIN; CREATE ROLE v2_event_projector NOLOGIN;'
            $sql += Get-Content -LiteralPath (Join-Path $root 'internal/history/schema.sql') -Raw -Encoding UTF8
        }
        [IO.File]::WriteAllText($schema,($sql -join "`n"),[Text.UTF8Encoding]::new($false))

        Invoke-Kube -n $namespace cp "bin/projectpoutine-v2/$Name-schema.sql" "${Name}:/qa-db/schema.sql" -c station-postgres
        Invoke-Kube -n $namespace cp "bin/projectpoutine-v2/$Name-platform-linux" "${Name}:/voice-runtime/station-browser" -c voice-switch
        if ($CallbackStationBrowserBridge -or $CallbackStationBrowserRingingReceipt -or $CallbackStationBrowserRingingCancel) {
            Invoke-Kube -n $namespace cp "bin/projectpoutine-v2/$Name-recipient-linux" "${Name}:/voice-runtime/station-recipient" -c voice-switch
        }
        if ($CallbackStationObserverRecovery -or $CallbackStationBrowserNativeEnd -or $CallbackStationBrowserRingingReceipt -or $CallbackStationBrowserRingingCancel) {
            Invoke-Kube -n $namespace cp internal/voice/callback_receipt_ingress_pilot.sql "${Name}:/qa-db/receipt-ingress.sql" -c station-postgres
        }
        if ($CallbackStationBrowserRingingCancel) {
            Invoke-Kube -n $namespace cp internal/voice/callback_ringing_cancel_pilot.sql "${Name}:/qa-db/ringing-cancel.sql" -c station-postgres
        }
        if ($CallbackStationBrowserNativeEnd -or $CallbackStationBrowserRingingApply) {
            Invoke-Kube -n $namespace cp internal/voice/callback_durable_end_pilot.sql "${Name}:/qa-db/durable-end.sql" -c station-postgres
        }
        if ($CallbackStationBrowserRingingApply) {
            Invoke-Kube -n $namespace cp internal/voice/callback_no_answer_classification_pilot.sql "${Name}:/qa-db/no-answer-classification.sql" -c station-postgres
            Invoke-Kube -n $namespace cp internal/voice/callback_no_answer_consume_pilot.sql "${Name}:/qa-db/no-answer-consume.sql" -c station-postgres
        }
        Invoke-Kube -n $namespace cp "bin/projectpoutine-v2/$Name-adapter-linux" "${Name}:/qa-adapter/station-adapter" -c station-adapter
        $initialize = @'
set -eu
test "$(id -u)" -eq 999
export PGPASSWORD="$(cat /station-db-auth/password)" PGOPTIONS='-c client_min_messages=warning'
createdb -h 127.0.0.1 -p 5439 -U station_qa __DB__
psql -q -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d __DB__ -f /qa-db/schema.sql
if test __OBSERVER_RECOVERY__ = 1 || test __BROWSER_NATIVE_END__ = 1 || test __BROWSER_RINGING_RECEIPT__ = 1 || test __BROWSER_RINGING_CANCEL__ = 1; then
    apply() { psql -q -v ON_ERROR_STOP=1 -1 -h 127.0.0.1 -p 5439 -U station_qa -d __DB__ "$@"; }
    apply -f /qa-db/receipt-ingress.sql
    apply -f /qa-db/receipt-ingress.sql
fi
if test __OBSERVER_RECOVERY__ = 1 || test __BROWSER_RINGING_RECEIPT__ = 1 || test __BROWSER_RINGING_CANCEL__ = 1; then
    test "$(wc -c < /station-db-auth/receipt-password)" -eq 64
    test "$(cat /station-db-auth/receipt-password)" != "$PGPASSWORD"
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_receipt_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/receipt-password'));
END $$;
SQL
    printf '%s\n' 'Scratch browser receipt inbox installed twice and the isolated login is ready.'
fi
if test __BROWSER_RINGING_CANCEL__ = 1; then
    test "$(wc -c < /station-db-auth/ringing-cancel-password)" -eq 64
    test "$(cat /station-db-auth/ringing-cancel-password)" != "$PGPASSWORD"
    test "$(cat /station-db-auth/ringing-cancel-password)" != "$(cat /station-db-auth/receipt-password)"
    apply -f /qa-db/ringing-cancel.sql
    apply -f /qa-db/ringing-cancel.sql
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_ringing_cancel_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/ringing-cancel-password'));
END $$;
SQL
    printf '%s\n' 'Scratch browser ringing Cancel installed twice and the isolated login is ready.'
fi
if test __BROWSER_RINGING_RECEIPT__ = 1; then
    test "$(wc -c < /station-db-auth/timer-receipt-password)" -eq 64
    test "$(cat /station-db-auth/timer-receipt-password)" != "$PGPASSWORD"
    test "$(cat /station-db-auth/timer-receipt-password)" != "$(cat /station-db-auth/receipt-password)"
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_timer_receipt_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/timer-receipt-password'));
END $$;
SQL
    printf '%s\n' 'Scratch browser typed timer receipt login is ready.'
fi
if test __BROWSER_RINGING_APPLY__ = 1; then
    test __BROWSER_RINGING_RECEIPT__ = 1
    classification_password="$(cat /station-db-auth/no-answer-classification-password)"
    consume_password="$(cat /station-db-auth/no-answer-consume-password)"
    test "${#classification_password}" -eq 64
    test "${#consume_password}" -eq 64
    test "$classification_password" != "$consume_password"
    for credential in password receipt-password timer-receipt-password; do
        test "$classification_password" != "$(cat "/station-db-auth/$credential")"
        test "$consume_password" != "$(cat "/station-db-auth/$credential")"
    done
    unset classification_password consume_password
    apply -f /qa-db/durable-end.sql
    apply -f /qa-db/no-answer-classification.sql
    apply -f /qa-db/no-answer-consume.sql
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_no_answer_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/no-answer-classification-password'));
    EXECUTE format('ALTER ROLE v2_callback_no_answer_apply_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/no-answer-consume-password'));
END $$;
SQL
    printf '%s\n' 'Scratch browser no-answer classification and application logins are ready.'
fi
if test __BROWSER_NATIVE_END__ = 1; then
    owner_password="$(cat /station-db-auth/end-owner-password)"
    worker_password="$(cat /station-db-auth/end-worker-password)"
    test "${#owner_password}" -eq 64
    test "${#worker_password}" -eq 64
    test "$owner_password" != "$worker_password"
    test "$owner_password" != "$PGPASSWORD"
    test "$worker_password" != "$PGPASSWORD"
    if test __OBSERVER_RECOVERY__ = 1; then
        receipt_password="$(cat /station-db-auth/receipt-password)"
        test "$owner_password" != "$receipt_password"
        test "$worker_password" != "$receipt_password"
        unset receipt_password
    fi
    unset owner_password worker_password
    apply <<'SQL'
ALTER SCHEMA v2_identity OWNER TO v2_schema_owner;
ALTER TABLE v2_identity.tenants OWNER TO v2_schema_owner;
ALTER TABLE v2_identity.users OWNER TO v2_schema_owner;
ALTER TABLE v2_identity.sessions OWNER TO v2_schema_owner;
ALTER FUNCTION v2_identity.lock_agent_session(uuid, uuid, bytea) OWNER TO v2_schema_owner;
SQL
    apply -f /qa-db/durable-end.sql
    apply -f /qa-db/durable-end.sql
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_end_owner_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/end-owner-password'));
    EXECUTE format('ALTER ROLE v2_callback_end_worker_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/end-worker-password'));
END $$;
SQL
    printf '%s\n' 'Scratch browser durable End installed twice and both isolated logins are ready.'
fi
'@
        $recoveryFlag = if ($CallbackStationObserverRecovery) { '1' } else { '0' }
        $nativeEndFlag = if ($CallbackStationBrowserNativeEnd) { '1' } else { '0' }
        $ringingReceiptFlag = if ($CallbackStationBrowserRingingReceipt) { '1' } else { '0' }
        $ringingApplyFlag = if ($CallbackStationBrowserRingingApply) { '1' } else { '0' }
        $ringingCancelFlag = if ($CallbackStationBrowserRingingCancel) { '1' } else { '0' }
        $ringingCancelLossFlag = if ($CallbackStationBrowserRingingCancelLoss) { '1' } else { '0' }
        $prepare = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($initialize.Replace('__DB__',$db).
            Replace('__OBSERVER_RECOVERY__',$recoveryFlag).Replace('__BROWSER_NATIVE_END__',$nativeEndFlag).
            Replace('__BROWSER_RINGING_RECEIPT__',$ringingReceiptFlag).Replace('__BROWSER_RINGING_APPLY__',$ringingApplyFlag).
            Replace('__BROWSER_RINGING_CANCEL__',$ringingCancelFlag).
            Replace("`r`n","`n")))
        $initializeArgs = @('-n',$namespace,'exec',$Name,'-c','station-postgres','--','sh','-ec',"printf %s $prepare | base64 -d | sh -se")
        Invoke-Kube @initializeArgs

        $controller = @'
set -eu
test "$(sha256sum /voice-runtime/station-browser | cut -d ' ' -f 1)" = __PLATFORM_SHA__
chmod 700 /voice-runtime/station-browser
if [ __JOINED__ = 1 ]; then
  test "$(sha256sum /voice-runtime/station-recipient | cut -d ' ' -f 1)" = __RECIPIENT_SHA__
  chmod 700 /voice-runtime/station-recipient
fi
export V2_CALLBACK_OFFER_TEST_DSN="postgres://station_qa:$(cat /station-db-auth/password)@127.0.0.1:5439/__DB__?sslmode=disable"
export __STATION_MODE__=1 V2_CALLBACK_STATION_JOINED=__JOINED__ V2_CALLBACK_STATION_PROOF_LOSS=__PROOF_LOSS__ V2_CALLBACK_BROWSER_PORT=29343 V2_CALLBACK_BROWSER_STOP_FILE=/voice-runtime/__STATION_STOP__
export V2_CALLBACK_STATION_OBSERVER_RECOVERY=__OBSERVER_RECOVERY__
export V2_CALLBACK_STATION_BROWSER_RINGING_RECEIPT=__BROWSER_RINGING_RECEIPT__
export V2_CALLBACK_STATION_BROWSER_RINGING_APPLY=__BROWSER_RINGING_APPLY__
export V2_CALLBACK_STATION_BROWSER_RINGING_CANCEL=__BROWSER_RINGING_CANCEL__
export V2_CALLBACK_STATION_BROWSER_RINGING_CANCEL_LOSS=__BROWSER_RINGING_CANCEL_LOSS__
if test "$V2_CALLBACK_STATION_OBSERVER_RECOVERY" = 1 || test "$V2_CALLBACK_STATION_BROWSER_RINGING_RECEIPT" = 1 ||
   test "$V2_CALLBACK_STATION_BROWSER_RINGING_CANCEL" = 1; then
  export V2_CALLBACK_RECEIPT_INGRESS_PASSWORD="$(cat /station-db-auth/receipt-password)"
fi
if test "$V2_CALLBACK_STATION_BROWSER_RINGING_CANCEL" = 1; then
  export V2_CALLBACK_RINGING_CANCEL_PASSWORD="$(cat /station-db-auth/ringing-cancel-password)"
fi
if test "$V2_CALLBACK_STATION_BROWSER_RINGING_RECEIPT" = 1; then
  export V2_CALLBACK_TIMER_RECEIPT_INGRESS_PASSWORD="$(cat /station-db-auth/timer-receipt-password)"
fi
if test "$V2_CALLBACK_STATION_BROWSER_RINGING_APPLY" = 1; then
  export V2_CALLBACK_NO_ANSWER_CLASSIFICATION_PASSWORD="$(cat /station-db-auth/no-answer-classification-password)"
  export V2_CALLBACK_NO_ANSWER_CONSUME_PASSWORD="$(cat /station-db-auth/no-answer-consume-password)"
fi
export V2_CALLBACK_STATION_BROWSER_NATIVE_END=__BROWSER_NATIVE_END__
if test "$V2_CALLBACK_STATION_BROWSER_NATIVE_END" = 1; then
  export V2_CALLBACK_DURABLE_END_OWNER_PASSWORD="$(cat /station-db-auth/end-owner-password)"
  export V2_CALLBACK_DURABLE_END_WORKER_PASSWORD="$(cat /station-db-auth/end-worker-password)"
fi
exec /voice-runtime/station-browser -test.run '^TestCallbackReservationHTTPPostgres$' -test.v -test.timeout 100s
'@
        $worker = @'
set -eu
test "$(id -u)" -eq 65534
test ! -e /voice-runtime/station-qa-key && test ! -e /station-db-auth/password && test ! -e /station-db-auth/receipt-password
test ! -e /station-db-auth/timer-receipt-password
test ! -e /station-db-auth/ringing-cancel-password
test ! -e /station-db-auth/no-answer-classification-password && test ! -e /station-db-auth/no-answer-consume-password
test ! -e /station-db-auth/end-owner-password && test ! -e /station-db-auth/end-worker-password
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /qa-adapter/station-adapter | cut -d ' ' -f 1)" = __ADAPTER_SHA__
chmod 700 /qa-adapter/station-adapter
export V2_CALLBACK_STATION_ADAPTER=1
if test __NATIVE_END__ = 1; then
  export V2_CALLBACK_STATION_ADAPTER_NATIVE_END=1
fi
exec /qa-adapter/station-adapter -test.run '^TestCallbackStationBrowserAdapter$' -test.v -test.timeout 95s
'@
        $controller = $controller.Replace('__PLATFORM_SHA__',(Get-FileHash -LiteralPath $platform).Hash.ToLowerInvariant()).Replace('__DB__',$db)
        if ($C9History) { $controller = "export V2_CALLBACK_C9_HISTORY=1`n" + $controller }
        $joinedFlag = if ($CallbackStationBrowserBridge -or $CallbackStationBrowserRingingReceipt -or $CallbackStationBrowserRingingCancel) { '1' } else { '0' }
        $proofLossFlag = if ($CallbackStationProofLoss) { '1' } else { '0' }
        if ($CallbackStationBrowserBridge -or $CallbackStationBrowserRingingReceipt -or $CallbackStationBrowserRingingCancel) {
            $recipientSHA = (Get-FileHash -LiteralPath $recipient).Hash.ToLowerInvariant()
            $controller = $controller.Replace('__RECIPIENT_SHA__',$recipientSHA)
        }
        $worker = $worker.Replace('__ADAPTER_SHA__',(Get-FileHash -LiteralPath $adapter).Hash.ToLowerInvariant()).
            Replace('__NATIVE_END__',$nativeEndFlag)
        $controllerLog = Join-Path $Runtime "$Name-controller.log"
        if ($Callback335Baseline -and $CallbackStationBrowserRingingCancel) {
            Write-Output "Platform SHA256 $((Get-FileHash -LiteralPath $platform).Hash.ToLowerInvariant())"
            Write-Output "Adapter SHA256 $((Get-FileHash -LiteralPath $adapter).Hash.ToLowerInvariant())"
            Write-Output "Recipient SHA256 $recipientSHA"
        }
        $adapterLog = Join-Path $Runtime "$Name-adapter.log"
        $main = Start-StationExec $work $Name 'voice-switch' ($controller.Replace('__STATION_MODE__','V2_CALLBACK_STATION_BROWSER').
            Replace('__STATION_STOP__','station-browser-stop').Replace('__JOINED__',$joinedFlag).Replace('__PROOF_LOSS__',$proofLossFlag).
            Replace('__OBSERVER_RECOVERY__',$recoveryFlag).Replace('__BROWSER_NATIVE_END__',$nativeEndFlag).
            Replace('__BROWSER_RINGING_RECEIPT__',$ringingReceiptFlag).Replace('__BROWSER_RINGING_APPLY__',$ringingApplyFlag).
            Replace('__BROWSER_RINGING_CANCEL__',$ringingCancelFlag).Replace('__BROWSER_RINGING_CANCEL_LOSS__',$ringingCancelLossFlag)) $controllerLog
        $processes += $main
        if ($CallbackStationBrowserRingingReceipt) {
            $recipientRelative = "bin/projectpoutine-v2/$Name-recipient-linux"
            $timerHost = Start-NoAnswerReceiptObserverBrowserHost $Name $Runtime $recipientRelative $recipientSHA $controllerLog
            $processes += $timerHost.Process
        }
        $media = Start-StationExec $work $Name 'station-adapter' $worker $adapterLog
        $processes += $media
        $forwardLog = Join-Path $Runtime "$Name-forward.log"
        $forward = Start-Process -FilePath $kubectl -ArgumentList ($work + @('port-forward','--address','127.0.0.1',"pod/$Name",'29343:29343')) `
            -WindowStyle Hidden -PassThru -RedirectStandardOutput $forwardLog -RedirectStandardError "$forwardLog.err"
        $processes += $forward
        # Native teardown can close the media port-forward. Keep fixture HTTPS
        # available independently for terminal receipt and replay.
        $mediaForwardLog = Join-Path $Runtime "$Name-media-forward.log"
        $mediaForward = Start-Process -FilePath $kubectl -ArgumentList ($work + @('port-forward','--address','127.0.0.1',"pod/$Name",'28572:28572')) `
            -WindowStyle Hidden -PassThru -RedirectStandardOutput $mediaForwardLog -RedirectStandardError "$mediaForwardLog.err"
        $processes += $mediaForward
        $tenant = Wait-StationBrowser $main $forward $controllerLog $forwardLog 1
        $mediaBy = [DateTime]::UtcNow.AddSeconds(4)
        while (!(Select-String -LiteralPath $mediaForwardLog -Pattern '^Forwarding from 127\.0\.0\.1:28572' -Quiet)) {
            if ($mediaForward.HasExited -or [DateTime]::UtcNow -ge $mediaBy) { throw "Media forwarding stopped before readiness. See $mediaForwardLog." }
            Start-Sleep -Milliseconds 100
        }
        $chromeProbe = Join-Path $root 'deploy/voice/callback332/browser-station-qa.cjs'
        $browserArgs = @($chromeProbe,'https://localhost:29343',$tenant)
        if ($CallbackStationBrowserRingingCancelLoss) { $browserArgs += 'ringing-cancel-loss' }
        elseif ($CallbackStationBrowserRingingCancel) { $browserArgs += 'ringing-cancel' }
        elseif ($CallbackStationBrowserRingingApply) { $browserArgs += 'ringing-no-answer-apply' }
        elseif ($CallbackStationBrowserRingingReceipt) { $browserArgs += 'ringing-no-answer' }
        elseif ($CallbackStationBrowserNativeEnd -and $CallbackStationProofLoss) { $browserArgs += 'joined-native-end-proof-loss' }
        elseif ($CallbackStationBrowserNativeEnd) { $browserArgs += 'joined-native-end' }
        elseif ($CallbackStationProofLoss) { $browserArgs += 'joined-proof-loss' }
        elseif ($CallbackStationBrowserBridge) { $browserArgs += 'joined' }
        & node.exe @browserArgs
        if ($LASTEXITCODE -ne 0) { throw "Signed-in Chrome station qualification failed. See $controllerLog and related logs." }
        if ($timerHost) {
            Assert-NoAnswerReceiptObserverBrowserHost $timerHost
        }
        $stopArgs = @('-n',$namespace,'exec',$Name,'-c','voice-switch','--','touch','/voice-runtime/station-browser-stop')
        Invoke-Kube @stopArgs
        Assert-StationExit $main $controllerLog
        if ($C9History) {
            $proof = @(Select-String -LiteralPath $controllerLog -Pattern '^C9_HISTORY [a-f0-9]{64} (settled|proof_lost) (1|3)$')
            if ($proof.Count -ne 1) { throw 'Missing C9 same-attempt history proof.' }
            Write-Output $proof[0].Line
        }
        Assert-StationExit $media $adapterLog
        if ($CallbackStationObserverRecovery) {
            Write-Output "Observer replacement evidence is in $controllerLog."
        }
        if (!$mediaForward.HasExited) { Stop-Process -Id $mediaForward.Id }
        [void] $mediaForward.WaitForExit(4000)
        if (!$forward.HasExited) { Stop-Process -Id $forward.Id }
        [void] $forward.WaitForExit(4000)
        $drainBy = [DateTime]::UtcNow.AddSeconds(10)
        do {
            $channels = Invoke-PodScript $Name '/opt/freeswitch/bin/fs_cli -n -x "show channels count" voice-switch'
            if ($channels -contains '0 total.') { break }
            Start-Sleep -Milliseconds 300
        } while ([DateTime]::UtcNow -lt $drainBy)
        if ($channels -notcontains '0 total.') { throw 'The disposable browser station left native channels open.' }
        Write-Output 'Disposable Chrome station fixture completed, and the exact switch drained.'

        $regressionLog = Join-Path $Runtime "$Name-no-dispatch.log"
        $regression = Start-StationExec $work $Name 'voice-switch' ($controller.Replace('__STATION_MODE__','V2_CALLBACK_BROWSER_FIXTURE').
            Replace('__STATION_STOP__','station-no-dispatch-stop').Replace('__JOINED__','0').Replace('__PROOF_LOSS__','0').
            Replace('__OBSERVER_RECOVERY__','0').Replace('__BROWSER_NATIVE_END__','0').Replace('__BROWSER_RINGING_RECEIPT__','0').
            Replace('__BROWSER_RINGING_APPLY__','0').Replace('__BROWSER_RINGING_CANCEL__','0').
            Replace('__BROWSER_RINGING_CANCEL_LOSS__','0')) $regressionLog
        $processes += $regression
        $regressionForwardLog = Join-Path $Runtime "$Name-no-dispatch-forward.log"
        $regressionForward = Start-Process -FilePath $kubectl -ArgumentList ($work + @('port-forward','--address','127.0.0.1',"pod/$Name",'29343:29343')) `
            -WindowStyle Hidden -PassThru -RedirectStandardOutput $regressionForwardLog -RedirectStandardError "$regressionForwardLog.err"
        $processes += $regressionForward
        $tenant = Wait-StationBrowser $regression $regressionForward $regressionLog $regressionForwardLog 1
        & node.exe $chromeProbe https://localhost:29343 $tenant no-dispatch
        if ($LASTEXITCODE -ne 0) { throw "Two-session no-dispatch Chrome regression failed. See $regressionLog." }
        $stopArgs[-1] = '/voice-runtime/station-no-dispatch-stop'
        Invoke-Kube @stopArgs
        Assert-StationExit $regression $regressionLog
    } finally {
        foreach ($child in $processes) {
            if (!$child.HasExited) { Stop-Process -Id $child.Id -ErrorAction SilentlyContinue }
            $child.Dispose()
        }
        foreach ($path in @($platform,$adapter,$recipient,$schema,$module,$moduleSum)) {
            if (Test-Path -LiteralPath $path) { Remove-Item -LiteralPath $path }
        }
    }
}

function Invoke-CallbackStationPersistence([string] $Name, [string] $Runtime) {
    $binaryRelative = "bin/projectpoutine-v2/$Name-routing-linux"
    $schemaRelative = "bin/projectpoutine-v2/$Name-routing.sql"
    $binary = Join-Path $root $binaryRelative
    $schema = Join-Path $root $schemaRelative
    $linkModule = Join-Path $Runtime "$Name-link.mod"
    $linkModuleSum = Join-Path $Runtime "$Name-link.sum"
    try {
        $tags = @()
        if ($CallbackStationReceiptIngress -or $CallbackStationBrowserLink) { $tags += '-tags=callbackstationqa' }
        $package = if ($CallbackStationService -or $CallbackPlatformRetryHTTP -or $CallbackManualDeferralHTTP -or $CallbackLifecycle) { './cmd/platform' } else { './internal/routing' }
        if ($CallbackStationBrowserLink) {
            Copy-Item -LiteralPath (Join-Path $root 'go.mod') -Destination $linkModule
            Copy-Item -LiteralPath (Join-Path $root 'go.sum') -Destination $linkModuleSum
            & go.exe test @tags -mod=mod "-modfile=$linkModule" -c -trimpath -o $binary $package
        } else {
            & go.exe test @tags -mod=readonly -c -trimpath -o $binary $package
        }
        if ($LASTEXITCODE -ne 0) { throw 'Could not compile the callback persistence test.' }
        $digest = (Get-FileHash -LiteralPath $binary).Hash.ToLowerInvariant()
        $roles = 'CREATE ROLE v2_schema_owner NOLOGIN; CREATE ROLE v2_operator NOLOGIN; CREATE ROLE v2_identity NOLOGIN; CREATE ROLE v2_routing NOLOGIN; CREATE ROLE v2_workflow NOLOGIN; CREATE ROLE v2_chat NOLOGIN;'
        $migrations = @('identity','routing','workflowauthor','voice') | ForEach-Object {
            Get-Content -LiteralPath (Join-Path $root "internal/$_/schema.sql") -Raw -Encoding UTF8
        }
        if ($CallbackNoAnswerConsume -or $CallbackQualifiedPickupHistory) {
            $roles += ' CREATE ROLE v2_event_relay NOLOGIN; CREATE ROLE v2_event_projector NOLOGIN;'
            $migrations += Get-Content -LiteralPath (Join-Path $root 'internal/history/schema.sql') -Raw -Encoding UTF8
        }
        if ($CallbackQualifiedPickupHistory) {
            $roles += ' CREATE ROLE v2_ops_scope NOLOGIN; CREATE ROLE v2_ops_supervisor NOLOGIN;'
            $migrations += Get-Content -LiteralPath (Join-Path $root 'internal/operations/schema.sql') -Raw -Encoding UTF8
        }
        if ($CallbackLifecycleChrome) {
            $roles += ' CREATE ROLE v2_ops_reporting NOLOGIN;'
            $migrations += Get-Content -LiteralPath (Join-Path $root 'internal/operations/history_grants.sql') -Raw -Encoding UTF8
        }
        [IO.File]::WriteAllText($schema,($roles + "`n" + ($migrations -join "`n")),[Text.UTF8Encoding]::new($false))
        Invoke-Kube -n $namespace cp $schemaRelative "${Name}:/qa-db/schema.sql" -c station-postgres
        Invoke-Kube -n $namespace cp $binaryRelative "${Name}:/voice-runtime/callback-persistence" -c voice-switch
        if ($CallbackStationClaimAuthority) {
            Invoke-Kube -n $namespace cp internal/voice/callback_station_authority_pilot.sql "${Name}:/qa-db/authority.sql" -c station-postgres
        }
        if ($CallbackStationReceiptIngress) {
            Invoke-Kube -n $namespace cp internal/voice/callback_receipt_ingress_pilot.sql "${Name}:/qa-db/receipt-ingress.sql" -c station-postgres
        }
        if ($CallbackPickupProjection) {
            Invoke-Kube -n $namespace cp internal/voice/callback_pickup_projection_pilot.sql "${Name}:/qa-db/pickup-projection.sql" -c station-postgres
        }
        if ($CallbackQualifiedPickupHistory) {
            Invoke-Kube -n $namespace cp internal/history/callback_pickup_qualified_pilot.sql "${Name}:/qa-db/qualified-pickup-history.sql" -c station-postgres
        }
        if ($CallbackTerminalSettlement) {
            Invoke-Kube -n $namespace cp internal/voice/callback_terminal_settlement_pilot.sql "${Name}:/qa-db/terminal-settlement.sql" -c station-postgres
        }
        if ($CallbackDurableEnd) {
            Invoke-Kube -n $namespace cp internal/voice/callback_durable_end_pilot.sql "${Name}:/qa-db/durable-end.sql" -c station-postgres
        }
        if ($CallbackWrapRecovery) {
            Invoke-Kube -n $namespace cp internal/voice/callback_wrap_recovery_pilot.sql "${Name}:/qa-db/wrap-recovery.sql" -c station-postgres
        }
        if ($CallbackNoAnswerClassification) {
            Invoke-Kube -n $namespace cp internal/voice/callback_no_answer_classification_pilot.sql "${Name}:/qa-db/no-answer-classification.sql" -c station-postgres
        }
        if ($CallbackNoAnswerConsume) {
            Invoke-Kube -n $namespace cp internal/voice/callback_no_answer_consume_pilot.sql "${Name}:/qa-db/no-answer-consume.sql" -c station-postgres
        }
        if ($CallbackStationService) {
            Invoke-Kube -n $namespace cp internal/voice/callback_station_service.sql "${Name}:/qa-db/station-service.sql" -c station-postgres
        }
        if ($CallbackStationBrowserLink) {
            Invoke-Kube -n $namespace cp internal/voice/callback_browser_station_link_pilot.sql "${Name}:/qa-db/callback-browser-link.sql" -c station-postgres
        }
        if ($CallbackStationRecipientEligibility) {
            Invoke-Kube -n $namespace cp internal/voice/callback_recipient_eligibility_pilot.sql "${Name}:/qa-db/callback-recipient-eligibility.sql" -c station-postgres
        }
        if ($CallbackStationCustodyTransfer) {
            Invoke-Kube -n $namespace cp internal/voice/callback_custody_transfer_pilot.sql "${Name}:/qa-db/callback-custody-transfer.sql" -c station-postgres
        }
        if ($CallbackStationBridgePilot) {
            Invoke-Kube -n $namespace cp internal/voice/callback_bridge_authority_pilot.sql "${Name}:/qa-db/callback-bridge-authority.sql" -c station-postgres
        }

        $initialize = @'
set -eu
test "$(id -u)" -eq 999
export PGPASSWORD="$(cat /station-db-auth/password)" PGOPTIONS='-c client_min_messages=warning'
createdb -h 127.0.0.1 -p 5439 -U station_qa ppv2_offer_qa_callback_lifecycle
apply() { psql -q -v ON_ERROR_STOP=1 -1 -h 127.0.0.1 -p 5439 -U station_qa -d ppv2_offer_qa_callback_lifecycle "$@"; }
apply -f /qa-db/schema.sql
apply <<'SQL'
CREATE UNIQUE INDEX agent_one_open_with_callback_reservation ON v2_routing.interactions (tenant_id,assigned_agent_id)
    WHERE state IN ('offered','connecting','active','wrap_up','callback_offered','callback_reserved');
DROP INDEX v2_routing.agent_one_open_with_callback_delivery;
CREATE UNIQUE INDEX one_active_callback_reservation ON v2_voice.callback_reservations (tenant_id,interaction_id) WHERE state='reserved';
DROP INDEX v2_voice.one_live_callback_reservation;
SQL
tail -n +2 /qa-db/schema.sql > /qa-db/upgrade.sql
apply -f /qa-db/upgrade.sql
apply -f /qa-db/upgrade.sql
apply <<'SQL'
DO $$ BEGIN
    IF to_regclass('v2_routing.agent_one_open_with_callback_reservation') IS NOT NULL
        OR to_regclass('v2_voice.one_active_callback_reservation') IS NOT NULL
        OR coalesce(pg_get_indexdef(to_regclass('v2_routing.agent_one_open_with_callback_delivery')), '') NOT LIKE '%callback_wrap_up%'
        OR coalesce(pg_get_indexdef(to_regclass('v2_voice.one_live_callback_reservation')), '') NOT LIKE '%connected%' THEN
        RAISE EXCEPTION 'callback capacity index upgrade was incomplete';
    END IF;
END $$;
SQL
printf '%s\n' 'Legacy callback indexes replaced and the migration reapplied twice.'
if test __CLAIM_AUTHORITY__ = 1; then
    apply <<'SQL'
ALTER SCHEMA v2_identity OWNER TO v2_schema_owner;
ALTER TABLE v2_identity.tenants OWNER TO v2_schema_owner;
ALTER TABLE v2_identity.users OWNER TO v2_schema_owner;
ALTER TABLE v2_identity.sessions OWNER TO v2_schema_owner;
ALTER FUNCTION v2_identity.lock_agent_session(uuid, uuid, bytea) OWNER TO v2_schema_owner;
SQL
    apply -f /qa-db/authority.sql
    apply -f /qa-db/authority.sql
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_station_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/runtime-password'));
END $$;
SQL
    printf '%s\n' 'Scratch claim authority installed twice and the isolated login is ready.'
fi
if test __RECEIPT_INGRESS__ = 1; then
    apply -f /qa-db/receipt-ingress.sql
    apply -f /qa-db/receipt-ingress.sql
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_receipt_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/receipt-password'));
END $$;
SQL
    printf '%s\n' 'Scratch receipt inbox installed twice and the isolated login is ready.'
fi
if test __TIMER_RECEIPT_INGRESS__ = 1; then
    timer_password="$(cat /station-db-auth/timer-receipt-password)"
    test "${#timer_password}" -eq 64
    for credential in password receipt-password runtime-password pickup-password settle-password end-owner-password end-worker-password wrap-recovery-password wrap-identity-password; do
        if test -f "/station-db-auth/$credential"; then
            test "$timer_password" != "$(cat "/station-db-auth/$credential")"
        fi
    done
    unset timer_password
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_timer_receipt_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/timer-receipt-password'));
END $$;
SQL
    printf '%s\n' 'Scratch typed timer receipt login has its own credential.'
fi
if test __PICKUP_PROJECTION__ = 1; then
    pickup_password="$(cat /station-db-auth/pickup-password)"
    test "${#pickup_password}" -eq 64
    test "$pickup_password" != "$PGPASSWORD"
    test "$pickup_password" != "$(cat /station-db-auth/receipt-password)"
    if test __CLAIM_AUTHORITY__ = 1; then
        test "$pickup_password" != "$(cat /station-db-auth/runtime-password)"
    fi
    unset pickup_password
    apply -f /qa-db/pickup-projection.sql
    apply -f /qa-db/pickup-projection.sql
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_pickup_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/pickup-password'));
END $$;
SQL
    printf '%s\n' 'Scratch callback pickup projector installed twice and the isolated login is ready.'
fi
if test __TERMINAL_SETTLEMENT__ = 1; then
    settle_password="$(cat /station-db-auth/settle-password)"
    test "${#settle_password}" -eq 64
    test "$settle_password" != "$PGPASSWORD"
    test "$settle_password" != "$(cat /station-db-auth/receipt-password)"
    test "$settle_password" != "$(cat /station-db-auth/pickup-password)"
    if test __CLAIM_AUTHORITY__ = 1; then
        test "$settle_password" != "$(cat /station-db-auth/runtime-password)"
    fi
    unset settle_password
    apply -f /qa-db/terminal-settlement.sql
    apply -f /qa-db/terminal-settlement.sql
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_settle_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/settle-password'));
END $$;
SQL
    printf '%s\n' 'Scratch callback terminal settlement installed twice and the isolated login is ready.'
fi
if test __DURABLE_END__ = 1; then
    owner_password="$(cat /station-db-auth/end-owner-password)"
    worker_password="$(cat /station-db-auth/end-worker-password)"
    test "${#owner_password}" -eq 64
    test "${#worker_password}" -eq 64
    test "$owner_password" != "$worker_password"
    for credential in password runtime-password receipt-password pickup-password settle-password; do
        prior_password="$(cat "/station-db-auth/$credential")"
        test "$owner_password" != "$prior_password"
        test "$worker_password" != "$prior_password"
    done
    unset owner_password worker_password prior_password
    apply -f /qa-db/durable-end.sql
    apply -f /qa-db/durable-end.sql
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_end_owner_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/end-owner-password'));
    EXECUTE format('ALTER ROLE v2_callback_end_worker_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/end-worker-password'));
END $$;
SQL
    printf '%s\n' 'Scratch durable callback End installed twice and both isolated logins are ready.'
fi
if test __WRAP_RECOVERY__ = 1; then
    recovery_password="$(cat /station-db-auth/wrap-recovery-password)"
    identity_password="$(cat /station-db-auth/wrap-identity-password)"
    test "${#recovery_password}" -eq 64
    test "${#identity_password}" -eq 64
    test "$recovery_password" != "$identity_password"
    for credential in password runtime-password receipt-password pickup-password settle-password end-owner-password end-worker-password; do
        if test -f "/station-db-auth/$credential"; then
            prior_password="$(cat "/station-db-auth/$credential")"
            test "$recovery_password" != "$prior_password"
            test "$identity_password" != "$prior_password"
        fi
    done
    unset recovery_password identity_password prior_password
    apply -f /qa-db/wrap-recovery.sql
    apply -f /qa-db/wrap-recovery.sql
    apply <<'SQL'
CREATE ROLE v2_callback_recover_identity_qa LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE IN ROLE v2_identity;
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_recover_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/wrap-recovery-password'));
    EXECUTE format('ALTER ROLE v2_callback_recover_identity_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/wrap-identity-password'));
END $$;
SQL
    printf '%s\n' 'Scratch Wrap-up recovery installed twice with separate Identity and recovery logins.'
fi
if test __NO_ANSWER_CLASSIFICATION__ = 1; then
    classification_password="$(cat /station-db-auth/no-answer-classification-password)"
    test "${#classification_password}" -eq 64
    for credential in password runtime-password receipt-password timer-receipt-password pickup-password settle-password end-owner-password end-worker-password wrap-recovery-password wrap-identity-password; do
        if test -f "/station-db-auth/$credential"; then
            test "$classification_password" != "$(cat "/station-db-auth/$credential")"
        fi
    done
    unset classification_password
    apply -f /qa-db/no-answer-classification.sql
    apply -f /qa-db/no-answer-classification.sql
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_no_answer_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/no-answer-classification-password'));
END $$;
SQL
    printf '%s\n' 'Scratch no-answer classification installed twice with an isolated login.'
fi
if test __NO_ANSWER_CONSUME__ = 1; then
    consume_password="$(cat /station-db-auth/no-answer-consume-password)"
    test "${#consume_password}" -eq 64
    for credential in password runtime-password receipt-password timer-receipt-password pickup-password settle-password end-owner-password end-worker-password wrap-recovery-password wrap-identity-password no-answer-classification-password; do
        if test -f "/station-db-auth/$credential"; then
            test "$consume_password" != "$(cat "/station-db-auth/$credential")"
        fi
    done
    unset consume_password
    apply -f /qa-db/no-answer-consume.sql
    apply -f /qa-db/no-answer-consume.sql
    apply <<'SQL'
DO $$ BEGIN
    EXECUTE format('ALTER ROLE v2_callback_no_answer_apply_runtime_qa PASSWORD %L',
        pg_catalog.pg_read_file('/station-db-auth/no-answer-consume-password'));
END $$;
SQL
    printf '%s\n' 'Scratch atomic no-answer consumption installed twice with an isolated login.'
fi
if test __STATION_SERVICE__ = 1; then
    apply -f /qa-db/station-service.sql
    apply -f /qa-db/station-service.sql
    printf '%s\n' 'Private callback station claim and witness authority installed twice in scratch PostgreSQL.'
fi
if test __BROWSER_LINK__ = 1; then
    apply -f /qa-db/callback-browser-link.sql
    apply -f /qa-db/callback-browser-link.sql
    printf '%s\n' 'Private browser adapter link installed twice in scratch PostgreSQL.'
fi
if test __RECIPIENT_ELIGIBILITY__ = 1; then
    apply -f /qa-db/callback-recipient-eligibility.sql
    apply -f /qa-db/callback-recipient-eligibility.sql
    printf '%s\n' 'Private Park checkpoint and recipient eligibility installed twice in scratch PostgreSQL.'
fi
if test __CUSTODY_TRANSFER__ = 1; then
    apply -f /qa-db/callback-custody-transfer.sql
    apply -f /qa-db/callback-custody-transfer.sql
    printf '%s\n' 'Private custody transfer installed twice in scratch PostgreSQL.'
fi
if test __BRIDGE_PILOT__ = 1; then
    apply -f /qa-db/callback-bridge-authority.sql
    apply -f /qa-db/callback-bridge-authority.sql
    printf '%s\n' 'Scratch bridge authority installed twice with separate proof and grant roles.'
fi
if test __QUALIFIED_PICKUP_HISTORY__ = 1; then
    apply -f /qa-db/qualified-pickup-history.sql
    apply -f /qa-db/qualified-pickup-history.sql
    printf '%s\n' 'Scratch qualified pickup History installed twice with its read-only role.'
fi
'@
        $claimAuthority = if ($CallbackStationClaimAuthority) { '1' } else { '0' }
        $receiptIngress = if ($CallbackStationReceiptIngress) { '1' } else { '0' }
        $timerReceiptIngress = if ($CallbackTimerReceiptIngress) { '1' } else { '0' }
        $pickupProjection = if ($CallbackPickupProjection) { '1' } else { '0' }
        $terminalSettlement = if ($CallbackTerminalSettlement) { '1' } else { '0' }
        $durableEnd = if ($CallbackDurableEnd) { '1' } else { '0' }
        $wrapRecovery = if ($CallbackWrapRecovery) { '1' } else { '0' }
        $noAnswerClassification = if ($CallbackNoAnswerClassification) { '1' } else { '0' }
        $noAnswerConsume = if ($CallbackNoAnswerConsume) { '1' } else { '0' }
        $stationService = if ($CallbackStationService) { '1' } else { '0' }
        $browserLink = if ($CallbackStationBrowserLink) { '1' } else { '0' }
        $eligibility = if ($CallbackStationRecipientEligibility) { '1' } else { '0' }
        $custodyTransfer = if ($CallbackStationCustodyTransfer) { '1' } else { '0' }
        $bridgePilot = if ($CallbackStationBridgePilot) { '1' } else { '0' }
        $qualifiedPickupHistory = if ($CallbackQualifiedPickupHistory) { '1' } else { '0' }
        $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($initialize.Replace('__CLAIM_AUTHORITY__',$claimAuthority).
            Replace('__RECEIPT_INGRESS__',$receiptIngress).Replace('__PICKUP_PROJECTION__',$pickupProjection).
            Replace('__TIMER_RECEIPT_INGRESS__',$timerReceiptIngress).
            Replace('__TERMINAL_SETTLEMENT__',$terminalSettlement).Replace('__DURABLE_END__',$durableEnd).
            Replace('__WRAP_RECOVERY__',$wrapRecovery).Replace('__NO_ANSWER_CLASSIFICATION__',$noAnswerClassification).
            Replace('__NO_ANSWER_CONSUME__',$noAnswerConsume).
            Replace('__STATION_SERVICE__',$stationService).Replace('__BROWSER_LINK__',$browserLink).Replace('__RECIPIENT_ELIGIBILITY__',$eligibility).
            Replace('__CUSTODY_TRANSFER__',$custodyTransfer).Replace('__BRIDGE_PILOT__',$bridgePilot).
            Replace('__QUALIFIED_PICKUP_HISTORY__',$qualifiedPickupHistory).
            Replace("`r`n","`n")))
        $initializeArgs = @('-n',$namespace,'exec',$Name,'-c','station-postgres','--','sh','-ec',"printf %s $encoded | base64 -d | sh -se")
        Invoke-Kube @initializeArgs
        if ($CallbackDeferral) {
            Invoke-CallbackDeferralPilot $Name $digest
            return
        }

        $runTests = @'
set -eu
test "$(sha256sum /voice-runtime/callback-persistence | cut -d ' ' -f 1)" = __DIGEST__
chmod 700 /voice-runtime/callback-persistence
export V2_CALLBACK_OFFER_TEST_DSN="postgres://station_qa:$(cat /station-db-auth/password)@127.0.0.1:5439/ppv2_offer_qa_callback_lifecycle?sslmode=disable"
if test __BRIDGE_PILOT__ = 1; then
    export V2_CALLBACK_BRIDGE_PILOT_QA=1
    exec /voice-runtime/callback-persistence -test.run '^TestCallbackBridgePilotPrivateHTTPPostgres$' -test.v -test.timeout __TEST_TIMEOUT__s
fi
if test __STATION_SERVICE__ = 1; then
    export V2_CALLBACK_STATION_SERVICE_TEST=1
    export V2_CALLBACK_BROWSER_LINK_TEST=__BROWSER_LINK__
    export V2_CALLBACK_RECIPIENT_ELIGIBILITY_TEST=__RECIPIENT_ELIGIBILITY__
    export V2_CALLBACK_CUSTODY_TRANSFER_QA=__CUSTODY_TRANSFER__
    exec /voice-runtime/callback-persistence -test.run '^TestCallback(Station(Service|Pair|ClaimV2)HTTPPostgres|BrowserLinkPrivateHTTPPostgres|RecipientEligibilityPrivateHTTPPostgres|CustodyTransferPrivateHTTPPostgres)$' -test.v -test.timeout __TEST_TIMEOUT__s
fi
export V2_CALLBACK_STATION_AUTHORITY_PILOT=__CLAIM_AUTHORITY__
if test "$V2_CALLBACK_STATION_AUTHORITY_PILOT" = 1; then
    export V2_CALLBACK_STATION_AUTHORITY_PASSWORD="$(cat /station-db-auth/runtime-password)"
fi
export V2_CALLBACK_RECEIPT_INGRESS=__RECEIPT_INGRESS__
if test "$V2_CALLBACK_RECEIPT_INGRESS" = 1; then
    export V2_CALLBACK_RECEIPT_INGRESS_PASSWORD="$(cat /station-db-auth/receipt-password)"
fi
export V2_CALLBACK_TIMER_RECEIPT_INGRESS=__TIMER_RECEIPT_INGRESS__
if test "$V2_CALLBACK_TIMER_RECEIPT_INGRESS" = 1; then
    export V2_CALLBACK_TIMER_RECEIPT_INGRESS_PASSWORD="$(cat /station-db-auth/timer-receipt-password)"
fi
export V2_CALLBACK_PICKUP_PROJECTION=__PICKUP_PROJECTION__
if test "$V2_CALLBACK_PICKUP_PROJECTION" = 1; then
    export V2_CALLBACK_PICKUP_PROJECTION_PASSWORD="$(cat /station-db-auth/pickup-password)"
fi
export V2_CALLBACK_TERMINAL_SETTLEMENT=__TERMINAL_SETTLEMENT__
if test "$V2_CALLBACK_TERMINAL_SETTLEMENT" = 1; then
    export V2_CALLBACK_TERMINAL_SETTLEMENT_PASSWORD="$(cat /station-db-auth/settle-password)"
fi
export V2_CALLBACK_DURABLE_END=__DURABLE_END__
if test "$V2_CALLBACK_DURABLE_END" = 1; then
    export V2_CALLBACK_DURABLE_END_OWNER_PASSWORD="$(cat /station-db-auth/end-owner-password)"
    export V2_CALLBACK_DURABLE_END_WORKER_PASSWORD="$(cat /station-db-auth/end-worker-password)"
fi
if test __WRAP_RECOVERY__ = 1; then
    export V2_CALLBACK_WRAP_RECOVERY_DATABASE_URL="postgres://v2_callback_recover_runtime_qa:$(cat /station-db-auth/wrap-recovery-password)@127.0.0.1:5439/ppv2_offer_qa_callback_lifecycle?sslmode=disable"
    export V2_CALLBACK_WRAP_RECOVERY_IDENTITY_DATABASE_URL="postgres://v2_callback_recover_identity_qa:$(cat /station-db-auth/wrap-identity-password)@127.0.0.1:5439/ppv2_offer_qa_callback_lifecycle?sslmode=disable"
fi
export V2_CALLBACK_NO_ANSWER_CLASSIFICATION=__NO_ANSWER_CLASSIFICATION__
if test "$V2_CALLBACK_NO_ANSWER_CLASSIFICATION" = 1; then
    export V2_CALLBACK_NO_ANSWER_CLASSIFICATION_PASSWORD="$(cat /station-db-auth/no-answer-classification-password)"
fi
export V2_CALLBACK_NO_ANSWER_CONSUME=__NO_ANSWER_CONSUME__
if test "$V2_CALLBACK_NO_ANSWER_CONSUME" = 1; then
    export V2_CALLBACK_NO_ANSWER_CONSUME_PASSWORD="$(cat /station-db-auth/no-answer-consume-password)"
fi
if test __QUALIFIED_PICKUP_HISTORY__ = 1; then
    export V2_CALLBACK_PICKUP_QUALIFIED_HISTORY_QA=1
    exec /voice-runtime/callback-persistence -test.run '^TestCallbackQualifiedPickupHistoryPostgres$' -test.v -test.timeout __TEST_TIMEOUT__s
fi
exec /voice-runtime/callback-persistence -test.run '^(TestCallbackJoinedLifecyclePostgres|TestCallbackStationClaimsPostgres|TestCallbackReservationsPostgres|TestCallbackOffersPostgres|TestCallbackStationAuthorityPilotPostgres|TestCallbackReceiptIngressPostgres|TestCallbackReceiptGlobalIdentityPostgres|TestCallbackTimerReceiptIngressPostgres|TestCallbackPickupProjectionPostgres|TestCallbackTerminalSettlementPostgres|TestCallbackDurableEndPostgres|TestCallbackWrapRecoveryPostgres|TestCallbackNoAnswerClassificationPostgres|TestCallbackNoAnswerConsumePostgres)$' -test.v -test.timeout __TEST_TIMEOUT__s
'@
        $testTimeout = if ($CallbackNoAnswerConsume) { 220 } elseif ($CallbackNoAnswerClassification -or $CallbackStationCustodyTransfer) { 180 } elseif ($CallbackWrapRecovery -or $CallbackTimerReceiptIngress -or $CallbackStationBrowserLink) { 135 } else { 65 }
        $requestTimeout = $testTimeout + 10
        $payload = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($runTests.Replace('__DIGEST__',$digest).
            Replace('__CLAIM_AUTHORITY__',$claimAuthority).Replace('__RECEIPT_INGRESS__',$receiptIngress).
            Replace('__TIMER_RECEIPT_INGRESS__',$timerReceiptIngress).
            Replace('__PICKUP_PROJECTION__',$pickupProjection).Replace('__TERMINAL_SETTLEMENT__',$terminalSettlement).
            Replace('__DURABLE_END__',$durableEnd).Replace('__WRAP_RECOVERY__',$wrapRecovery).
            Replace('__NO_ANSWER_CLASSIFICATION__',$noAnswerClassification).
            Replace('__NO_ANSWER_CONSUME__',$noAnswerConsume).
            Replace('__STATION_SERVICE__',$stationService).Replace('__BROWSER_LINK__',$browserLink).Replace('__RECIPIENT_ELIGIBILITY__',$eligibility).
            Replace('__CUSTODY_TRANSFER__',$custodyTransfer).Replace('__BRIDGE_PILOT__',$bridgePilot).
            Replace('__QUALIFIED_PICKUP_HISTORY__',$qualifiedPickupHistory).
            Replace('__TEST_TIMEOUT__',"$testTimeout").
            Replace("`r`n","`n")))
        $result = @(& $kubectl --kubeconfig $kubeconfig --context $context -n $namespace "--request-timeout=${requestTimeout}s" `
            exec $Name -c voice-switch -- sh -ec "printf %s $payload | base64 -d | sh -se")
        $status = $LASTEXITCODE
        $result
        if ($CallbackQualifiedPickupHistory) {
            if ($status -ne 0 -or !($result -match '^--- PASS: TestCallbackQualifiedPickupHistoryPostgres(?:\s|$)')) {
                throw 'The scoped qualified pickup History read did not pass disposable PostgreSQL qualification.'
            }
            return
        }
        if ($CallbackStationBridgePilot) {
            if ($status -ne 0 -or !($result -match '^--- PASS: TestCallbackBridgePilotPrivateHTTPPostgres(?:\s|$)')) {
                $databaseLog = Join-Path $Runtime "$Name-bridge-postgres.log"
                & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace --request-timeout=10s `
                    logs $Name -c station-postgres --tail=40 | Set-Content -LiteralPath $databaseLog -Encoding UTF8
                & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace --request-timeout=10s `
                    get pod $Name -o 'jsonpath={.status.containerStatuses[?(@.name=="station-postgres")].state}' |
                    Add-Content -LiteralPath $databaseLog -Encoding UTF8
                throw "The private scratch bridge authority did not pass PostgreSQL and mTLS qualification. See $databaseLog."
            }
            return
        }
        if ($CallbackStationService) {
            if ($status -ne 0 -or !($result -match '^--- PASS: TestCallbackStationServiceHTTPPostgres(?:\s|$)') -or
                !($result -match '^--- PASS: TestCallbackStationPairHTTPPostgres(?:\s|$)') -or
                !($result -match '^--- PASS: TestCallbackStationClaimV2HTTPPostgres(?:\s|$)')) {
                throw 'The normal Platform private callback station service did not pass qualification.'
            }
            if ($CallbackStationBrowserLink -and !($result -match '^--- PASS: TestCallbackBrowserLinkPrivateHTTPPostgres(?:\s|$)')) {
                throw 'The production private browser adapter link did not pass qualification.'
            }
            if ($CallbackStationRecipientEligibility -and !($result -match '^--- PASS: TestCallbackRecipientEligibilityPrivateHTTPPostgres(?:\s|$)')) {
                throw 'The production private callback recipient eligibility service did not pass qualification.'
            }
            if ($CallbackStationCustodyTransfer -and !($result -match '^--- PASS: TestCallbackCustodyTransferPrivateHTTPPostgres(?:\s|$)')) {
                throw 'The private callback custody transfer did not pass scratch qualification.'
            }
            return
        }
        if ($status -ne 0 -or !($result -match '^--- PASS: TestCallbackJoinedLifecyclePostgres')) {
            throw 'The callback lifecycle persistence test did not pass.'
        }
        if ($CallbackStationClaimAuthority -and !($result -match '^--- PASS: TestCallbackStationAuthorityPilotPostgres')) {
            throw 'The isolated runtime claim authority test did not pass.'
        }
        if ($CallbackStationReceiptIngress -and (!($result -match '^--- PASS: TestCallbackReceiptIngressPostgres') -or
            !($result -match '^--- PASS: TestCallbackReceiptGlobalIdentityPostgres'))) {
            throw 'The authenticated callback receipt ingress test did not pass.'
        }
        if ($CallbackTimerReceiptIngress -and !($result -match '^--- PASS: TestCallbackTimerReceiptIngressPostgres(?:\s|$)')) {
            throw 'The typed callback timer receipt ingress test did not pass.'
        }
        if ($CallbackPickupProjection -and !($result -match '^--- PASS: TestCallbackPickupProjectionPostgres(?:\s|$)')) {
            throw 'The callback pickup projection test did not pass.'
        }
        if ($CallbackTerminalSettlement -and !($result -match '^--- PASS: TestCallbackTerminalSettlementPostgres(?:\s|$)')) {
            throw 'The callback terminal settlement test did not pass.'
        }
        if ($CallbackDurableEnd -and !($result -match '^--- PASS: TestCallbackDurableEndPostgres(?:\s|$)')) {
            throw 'The durable callback End test did not pass.'
        }
        if ($CallbackWrapRecovery -and !($result -match '^--- PASS: TestCallbackWrapRecoveryPostgres(?:\s|$)')) {
            throw 'The callback Wrap-up recovery test did not pass.'
        }
        if ($CallbackNoAnswerClassification -and !($result -match '^--- PASS: TestCallbackNoAnswerClassificationPostgres(?:\s|$)')) {
            throw 'The callback no-answer classification test did not pass.'
        }
        if ($CallbackNoAnswerConsume -and !($result -match '^--- PASS: TestCallbackNoAnswerConsumePostgres(?:\s|$)')) {
            throw 'The callback no-answer consumption test did not pass.'
        }
    } finally {
        foreach ($file in @($binary,$schema)) {
            if (Test-Path -LiteralPath $file -PathType Leaf) { Remove-Item -LiteralPath $file }
        }
    }
}
