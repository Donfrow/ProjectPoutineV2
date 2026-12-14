function Add-CallbackDeferralWorker($Pod) {
    $image = $Pod.spec.containers[0].image
    foreach ($name in @('callback-deferral-scan','callback-deferral-resume','callback-deferral-coordination','callback-deferral-process')) {
        $Pod.spec.volumes += @{name=$name;emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    }
    $Pod.spec.volumes += @{name='callback-deferral-tools';emptyDir=@{sizeLimit='32Mi'}}
    foreach ($name in @('callback-deferral-scan','callback-deferral-resume','callback-deferral-coordination','callback-deferral-tools')) {
        $Pod.spec.containers[0].volumeMounts += @{name=$name;mountPath="/$name"}
    }
    $Pod.spec.containers += @{
        name='callback-deferral-worker';image=$image;imagePullPolicy='Never';command=@('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
        securityContext=@{runAsNonRoot=$true;runAsUser=65546;runAsGroup=65532;allowPrivilegeEscalation=$false;
            readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
        resources=@{requests=@{cpu='25m';memory='12Mi'};limits=@{cpu='250m';memory='64Mi'}}
        volumeMounts=@(
            @{name='callback-deferral-scan';mountPath='/callback-deferral-scan';readOnly=$true},
            @{name='callback-deferral-resume';mountPath='/callback-deferral-resume';readOnly=$true},
            @{name='callback-deferral-tools';mountPath='/callback-deferral-tools';readOnly=$true},
            @{name='callback-deferral-process';mountPath='/callback-deferral-process'}
        )
    }
}

function Assert-CallbackDeferralWorker($Pod) {
    $actor = @($Pod.spec.containers | Where-Object name -CEQ 'callback-deferral-worker')
    $status = @($Pod.status.containerStatuses | Where-Object name -CEQ 'callback-deferral-worker')
    if ($actor.Count -ne 1 -or $status.Count -ne 1) { throw 'Expected one disposable callback deferral worker.' }
    $worker = $actor[0]
    $security = $worker.securityContext
    $digest = ($Pod.spec.containers[0].image -split '@')[-1]
    $mounts = ($worker.volumeMounts | ForEach-Object { '{0},{1},{2}' -f $_.name,$_.mountPath,[int][bool]$_.readOnly }) -join '|'
    $expected = 'callback-deferral-scan,/callback-deferral-scan,1|callback-deferral-resume,/callback-deferral-resume,1|callback-deferral-tools,/callback-deferral-tools,1|callback-deferral-process,/callback-deferral-process,0'
    if (!$status[0].ready -or $status[0].restartCount -ne 0 -or !$status[0].containerID -or
        $status[0].imageID -cnotlike "*@$digest" -or $worker.image -cne $Pod.spec.containers[0].image -or
        $worker.imagePullPolicy -cne 'Never' -or $worker.ports -or $worker.env -or $worker.envFrom -or $worker.volumeDevices -or
        $security.runAsUser -ne 65546 -or $security.runAsGroup -ne 65532 -or !$security.runAsNonRoot -or
        !$security.readOnlyRootFilesystem -or $security.allowPrivilegeEscalation -ne $false -or
        $security.capabilities.drop -cnotcontains 'ALL' -or $security.capabilities.add -or $security.privileged -or $mounts -cne $expected) {
        throw 'The disposable callback deferral worker has unexpected process or credential authority.'
    }
    foreach ($name in @('callback-deferral-scan','callback-deferral-resume','callback-deferral-coordination','callback-deferral-process','callback-deferral-tools')) {
        $volume = @($Pod.spec.volumes | Where-Object name -CEQ $name)
        $medium = if ($name -ceq 'callback-deferral-tools') { '' } else { 'Memory' }
        $limit = if ($name -ceq 'callback-deferral-tools') { '32Mi' } else { '1Mi' }
        if ($volume.Count -ne 1 -or !$volume[0].emptyDir -or [string]$volume[0].emptyDir.medium -cne $medium -or
            $volume[0].emptyDir.sizeLimit -cne $limit -or @($Pod.spec.containers | Where-Object { $_.volumeMounts.name -ccontains $name }).Count -ne
            $(if ($name -cin @('callback-deferral-coordination','callback-deferral-process')) { 1 } else { 2 })) {
            throw "Unexpected disposable deferral volume scope for $name."
        }
    }
}

function Start-CallbackDeferralWorkerActor([string] $Name, [string] $Container, [string] $Shell, [string] $Log) {
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Shell.Replace("`r`n","`n")))
    $arguments = @('--kubeconfig',('"' + $kubeconfig + '"'),'--context',$context,'-n',$namespace,'--request-timeout=160s',
        'exec',$Name,'-c',$Container,'--','sh','-ec',('"printf %s ' + $encoded + ' | base64 -d | sh -se"'))
    $child = Start-Process -FilePath $kubectl -ArgumentList $arguments -WindowStyle Hidden -PassThru `
        -RedirectStandardOutput $Log -RedirectStandardError "$Log.err"
    $null = $child.Handle
    $child
}

function Wait-CallbackDeferralWorkerMarker($Process, [string] $Log, [string] $Pattern, [int] $Seconds = 12) {
    $expires = [DateTime]::UtcNow.AddSeconds($Seconds)
    do {
        $line = Select-String -LiteralPath $Log -Pattern $Pattern -CaseSensitive | Select-Object -First 1
        if ($line) { return $line.Matches[0] }
        if ($Process.HasExited) { break }
        Start-Sleep -Milliseconds 50
    } while ([DateTime]::UtcNow -lt $expires)
    throw "The callback deferral qualification did not emit $Pattern. See $Log and $Log.err."
}

function Get-CallbackDeferralWorkerLaunch([int] $Ordinal, [string] $SHA) {
    $script = @'
set -eu
fail() { printf 'Callback deferral worker startup rejected %s.\n' "$1" >&2; exit 1; }
test "$(id -u):$(id -g)" = 65546:65532 || fail 'the process identity'
if test -e /voice-runtime || test -e /station-db-auth || test -e /deferral-redis-auth ||
   test -e /callback-deferral-coordination || test -e /var/run/secrets/kubernetes.io/serviceaccount/token; then
    fail 'unexpected mount access'
fi
for path in /callback-deferral-scan /callback-deferral-resume /callback-deferral-tools; do
    awk -v path="$path" '$5 == path && $6 ~ /(^|,)ro(,|$)/ {found=1} END {exit !found}' /proc/self/mountinfo || fail "the read-only mount at $path"
done
for path in /callback-deferral-scan/input/database-url /callback-deferral-resume/input/database-url; do
    test -r "$path" && test "$(stat -c '%u:%g:%a:%h' "$path")" = 65532:65532:440:1 || fail "the credential file at $path"
done
binary=/callback-deferral-tools/callbackdeferral
test -x "$binary" || fail 'the worker executable permissions'
test "$(sha256sum "$binary" | cut -d ' ' -f 1)" = __SHA__ || fail 'the worker binary digest'
umask 077
store=/callback-deferral-process/store
if test ! -d "$store"; then
    mkdir -m 0700 "$store" && chmod 00700 "$store" || fail 'the private process directory setup'
fi
ownership="$(stat -c '%u:%g:%a' "$store")"
test "$ownership" = 65546:65532:700 || fail "the private process directory mode ($ownership)"
record="$store/__ORDINAL__"
test ! -e "$record" || fail 'a repeated process ordinal'
pid=$$
started="$(sed 's/^.*) //' "/proc/$pid/stat" | cut -d ' ' -f 20)"
case "$started" in ''|0|*[!0-9]*) fail 'the process start time' ;; esac
printf '%s %s\n' "$pid" "$started" > "$record.new" && mv "$record.new" "$record" || fail 'the process identity record'
printf 'CALLBACK_DEFERRAL_PROCESS %s %s %s\n' __ORDINAL__ "$pid" "$started"
export V2_CALLBACK_DEFERRAL_WORKER=1
exec "$binary"
'@
    $script.Replace('__ORDINAL__',"$Ordinal").Replace('__SHA__',$SHA)
}

function Stop-ExactCallbackDeferralWorker([string] $Name, [int] $Ordinal, [string] $PIDText, [string] $Started,
        [ValidateSet('KILL','TERM')][string] $Signal) {
    if ($PIDText -cnotmatch '^[1-9][0-9]*$' -or $Started -cnotmatch '^[1-9][0-9]*$') { throw 'Invalid callback deferral process identity.' }
    $script = @'
set -eu
test "$(id -u):$(id -g)" = 65546:65532
record=/callback-deferral-process/store/__ORDINAL__
test "$(cat "$record")" = '__PID__ __STARTED__'
test "$(readlink /proc/__PID__/exe)" = /callback-deferral-tools/callbackdeferral
test "$(sed 's/^.*) //' /proc/__PID__/stat | cut -d ' ' -f 20)" = __STARTED__
test "$(stat -c %u /proc/__PID__)" = 65546
kill -__SIGNAL__ __PID__
'@
    Invoke-CallbackDeferralShell $Name 'callback-deferral-worker' ($script.Replace('__ORDINAL__',"$Ordinal").Replace('__PID__',$PIDText).
        Replace('__STARTED__',$Started).Replace('__SIGNAL__',$Signal)) | Out-Null
}

function Publish-CallbackDeferralWorkerBarrier([string] $Name, [string] $Key,
        [ValidateSet('before-killed','committed-killed','restarted-swept')][string] $Barrier) {
    if ($Key -cnotmatch '^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$') { throw 'Invalid deferral verifier identity.' }
    $path = "/callback-deferral-coordination/input/$Barrier"
    Invoke-CallbackDeferralShell $Name 'voice-switch' "set -eu; umask 077; printf %s $Key > $path.new; mv $path.new $path" | Out-Null
}

function Invoke-CallbackDeferralWorker([string] $Name, [string] $TestBody) {
    $runtime = Split-Path -Parent $kubeconfig
    $workerBinary = "bin/projectpoutine-v2/$Name-callbackdeferral-linux"
    $verifierLog = Join-Path $runtime "$Name-deferral-verifier.log"
    $actors = @()
    try {
        & go.exe build -mod=readonly -trimpath -o $workerBinary ./cmd/callbackdeferral
        if ($LASTEXITCODE -ne 0) { throw 'Could not build the untagged callback deferral worker.' }
        $workerSHA = (Get-FileHash -LiteralPath $workerBinary -Algorithm SHA256).Hash.ToLowerInvariant()
        Invoke-Kube -n $namespace cp $workerBinary "${Name}:/callback-deferral-tools/callbackdeferral" -c voice-switch | Out-Null
        Invoke-CallbackDeferralShell $Name 'voice-switch' @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
umask 027
for volume in callback-deferral-scan callback-deferral-resume callback-deferral-coordination; do
    mkdir -m 2750 "/$volume/input"
    test "$(stat -c '%u:%g:%a' "/$volume/input")" = 65532:65532:2750
done
for lane in scan resume; do
    role="$lane"
    if test "$lane" = resume; then role=mutate; fi
    password="$(cat "/station-db-auth/deferral-$role-password")"
    test "${#password}" -eq 64
    file="/callback-deferral-$lane/input/database-url"
    printf 'postgres://v2_callback_deferral_%s_runtime_qa:%s@127.0.0.1:5439/ppv2_offer_qa_callback_lifecycle?sslmode=disable' "$role" "$password" > "$file.new"
    chmod 0440 "$file.new"
    mv "$file.new" "$file"
done
chmod 0550 /callback-deferral-tools/callbackdeferral
'@ | Out-Null
        $verifier = Start-CallbackDeferralWorkerActor $Name 'voice-switch' $TestBody $verifierLog
        $actors += $verifier
        $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
        $key = (Wait-CallbackDeferralWorkerMarker $verifier $verifierLog "^CALLBACK_DEFERRAL_REAL_READY ($uuid)$" 24).Groups[1].Value
        $previousPID = ''
        $previousStart = ''
        for ($ordinal=1; $ordinal -le 3; $ordinal++) {
            $log = Join-Path $runtime "$Name-deferral-worker-$ordinal.log"
            $worker = Start-CallbackDeferralWorkerActor $Name 'callback-deferral-worker' (Get-CallbackDeferralWorkerLaunch $ordinal $workerSHA) $log
            $actors += $worker
            $identity = Wait-CallbackDeferralWorkerMarker $worker $log "^CALLBACK_DEFERRAL_PROCESS $ordinal ([1-9][0-9]*) ([1-9][0-9]*)$"
            $pidText = $identity.Groups[1].Value
            $started = $identity.Groups[2].Value
            if ($pidText -ceq $previousPID -and $started -ceq $previousStart) { throw 'The callback deferral process was not replaced.' }
            $previousPID = $pidText
            $previousStart = $started
            [void](Wait-CallbackDeferralWorkerMarker $worker $log '^CALLBACK_DEFERRAL_WORKER_READY$')
            switch ($ordinal) {
                1 {
                    [void](Wait-CallbackDeferralWorkerMarker $worker $log '^CALLBACK_DEFERRAL_SWEEP scanned=0 stored=0 replayed=0 skipped=0 failed=0 more=false scan_error=false$')
                    $barrier = 'before-killed'
                }
                2 {
                    [void](Wait-CallbackDeferralWorkerMarker $verifier $verifierLog "^CALLBACK_DEFERRAL_REAL_COMMITTED $key$")
                    $barrier = 'committed-killed'
                }
                3 {
                    [void](Wait-CallbackDeferralWorkerMarker $worker $log '^CALLBACK_DEFERRAL_SWEEP scanned=1 stored=0 replayed=0 skipped=1 failed=0 more=false scan_error=false$')
                    Publish-CallbackDeferralWorkerBarrier $Name $key 'restarted-swept'
                    [void](Wait-CallbackDeferralWorkerMarker $verifier $verifierLog "^CALLBACK_DEFERRAL_REAL_WORKER_VERIFIED $key$")
                    Stop-ExactCallbackDeferralWorker $Name $ordinal $pidText $started 'TERM'
                    [void](Wait-CallbackDeferralWorkerMarker $worker $log '^CALLBACK_DEFERRAL_WORKER_STOPPED$')
                    if (!$worker.WaitForExit(5000) -or $worker.ExitCode -ne 0) { throw "The final deferral worker did not shut down gracefully. See $log and $log.err." }
                }
            }
            if ($ordinal -lt 3) {
                Stop-ExactCallbackDeferralWorker $Name $ordinal $pidText $started 'KILL'
                if (!$worker.WaitForExit(5000) -or $worker.ExitCode -ne 137) { throw "Expected an external SIGKILL of deferral worker $ordinal. See $log and $log.err." }
                Publish-CallbackDeferralWorkerBarrier $Name $key $barrier
                if ($ordinal -eq 1) {
                    [void](Wait-CallbackDeferralWorkerMarker $verifier $verifierLog "^CALLBACK_DEFERRAL_REAL_BEFORE_DUE_VERIFIED $key$")
                    [void](Wait-CallbackDeferralWorkerMarker $verifier $verifierLog "^CALLBACK_DEFERRAL_REAL_DUE $key$" 82)
                } else {
                    [void](Wait-CallbackDeferralWorkerMarker $verifier $verifierLog "^CALLBACK_DEFERRAL_REAL_RESTART $key$")
                }
            }
            Get-Content -LiteralPath $log
        }
        if (!$verifier.WaitForExit(6000) -or $verifier.ExitCode -ne 0 -or
            !(Select-String -LiteralPath $verifierLog -Pattern '^--- PASS: TestCallbackDeferralWorkerPostgresRedis(?: |$)' -CaseSensitive -Quiet)) {
            throw "The independent real deferral PostgreSQL and Redis verifier did not pass. See $verifierLog and $verifierLog.err."
        }
        Get-Content -LiteralPath $verifierLog
        Write-Output "CALLBACK_DEFERRAL_REAL_WRAPPER_VERIFIED $key $workerSHA"
    } finally {
        foreach ($actor in $actors) {
            if (!$actor.HasExited) { Stop-Process -Id $actor.Id -ErrorAction SilentlyContinue }
            $actor.Dispose()
        }
        if (Test-Path -LiteralPath $workerBinary -PathType Leaf) { Remove-Item -LiteralPath $workerBinary }
    }
}
