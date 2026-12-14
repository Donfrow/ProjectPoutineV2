param(
    [switch] $ObserverHost,
    [string] $ObserverHostPod,
    [string] $ObserverHostUID,
    [string] $ObserverHostRuntime,
    [string] $ObserverHostDigest,
    [string] $ObserverHostController
)

function Add-NoAnswerObserverContainer($Pod, [string] $Image) {
    $Pod.spec.shareProcessNamespace = $false
    $Pod.spec.activeDeadlineSeconds = [Math]::Max(150,$Pod.spec.activeDeadlineSeconds)
    $Pod.spec.volumes += @(
        @{name='timer-observer-control';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='timer-observer-runtime';emptyDir=@{sizeLimit='48Mi'}}
    )
    $Pod.spec.containers[0].volumeMounts += @{name='timer-observer-control';mountPath='/timer-observer-control'}
    $Pod.spec.containers += @{
        name='timer-observer'; image=$Image; imagePullPolicy='Never'; command=@('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
        securityContext=@{runAsUser=65533;runAsGroup=65533;allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
        resources=@{requests=@{cpu='50m';memory='32Mi'};limits=@{cpu='1';memory='128Mi'}}
        volumeMounts=@(
            @{name='timer-observer-control';mountPath='/voice-runtime';readOnly=$true},
            @{name='timer-observer-runtime';mountPath='/observer-runtime'}
        )
    }
}

function Assert-NoAnswerObserverContainer($Pod) {
    $observer = $Pod.spec.containers | Where-Object name -CEQ 'timer-observer'
    $mounts = $observer.volumeMounts
    $running = $Pod.status.containerStatuses | Where-Object name -CEQ 'timer-observer'
    $control = $Pod.spec.volumes | Where-Object name -CEQ 'timer-observer-control'
    $storage = $Pod.spec.volumes | Where-Object name -CEQ 'timer-observer-runtime'
    $switchMounts = if ($Pod.spec.containers.Count -eq 4) { 'config|runtime|station-ipc|station-db-auth|timer-observer-control' } else { 'config|runtime|timer-observer-control' }
    if ($observer.name -cne 'timer-observer' -or $observer.securityContext.runAsUser -ne 65533 -or
        $observer.securityContext.runAsGroup -ne 65533 -or $observer.securityContext.allowPrivilegeEscalation -ne $false -or
        !$observer.securityContext.readOnlyRootFilesystem -or $observer.securityContext.capabilities.drop -notcontains 'ALL' -or
        $observer.securityContext.capabilities.add -or $observer.securityContext.privileged -or $observer.ports -or $observer.env -or $observer.envFrom -or
        ($mounts.name -join '|') -cne 'timer-observer-control|timer-observer-runtime' -or
        $mounts[0].mountPath -cne '/voice-runtime' -or !$mounts[0].readOnly -or
        $mounts[1].mountPath -cne '/observer-runtime' -or $mounts[1].readOnly -or
        ($Pod.spec.containers[0].volumeMounts.name -join '|') -cne $switchMounts -or
        $control.emptyDir.medium -cne 'Memory' -or $control.emptyDir.sizeLimit -cne '1Mi' -or
        $storage.emptyDir.sizeLimit -cne '48Mi' -or $Pod.spec.shareProcessNamespace -or
        $running.imageID -cnotlike "*@$QualificationImageDigest" -or !$running.ready -or !$running.containerID) {
        throw 'The timer observer is outside the disposable isolation boundary.'
    }
}

function Get-NoAnswerObserverCommand([string] $Script) {
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n")))
    return "printf %s $encoded | base64 -d | sh -se"
}

function Invoke-NoAnswerObserverPodCommand([string] $Name, [string] $Container, [string] $Command) {
    $arguments = @('-n',$namespace,'exec',$Name,'-c',$Container,'--','sh','-ec',$Command)
    Invoke-Kube @arguments
}

function Start-NoAnswerObserverExec([string] $Name, [string] $Container, [string] $Script, [string] $Log) {
    $command = Get-NoAnswerObserverCommand $Script
    $args = @('--kubeconfig',('"' + $kubeconfig + '"'),'--context',$context,'-n',$namespace,'--request-timeout=65s',
        'exec',$Name,'-c',$Container,'--','sh','-ec',('"' + $command + '"'))
    $process = Start-Process -FilePath $kubectl -ArgumentList $args -WindowStyle Hidden -PassThru `
        -RedirectStandardOutput $Log -RedirectStandardError "$Log.err"
    $null = $process.Handle
    return $process
}

function Wait-NoAnswerObserverMarker($Process, [string] $Log, [string] $Pattern, [int] $Seconds) {
    $deadline = [DateTime]::UtcNow.AddSeconds($Seconds)
    do {
        $found = @(Select-String -LiteralPath $Log -Pattern $Pattern -CaseSensitive)
        if ($found.Count -eq 1) { return $found[0].Matches[0] }
        if ($found.Count -gt 1 -or $Process.HasExited) { break }
        Start-Sleep -Milliseconds 60
    } while ([DateTime]::UtcNow -lt $deadline)
    throw "The timer observer phase did not produce one matching marker. See $Log."
}

function Confirm-NoAnswerObserverIdentity($Original, [string] $Name) {
    $pod = Invoke-Kube -n $namespace get "pod/$Name" -o json | ConvertFrom-Json
    Assert-NoAnswerObserverContainer $pod
    $before = $Original.status.containerStatuses | Where-Object name -CEQ 'timer-observer'
    $current = $pod.status.containerStatuses | Where-Object name -CEQ 'timer-observer'
    if ($pod.metadata.uid -cne $Original.metadata.uid -or $current.containerID -cne $before.containerID -or
        $current.restartCount -ne $before.restartCount) {
        throw 'The timer observer Pod or executable container changed during qualification.'
    }
}

function Get-NoAnswerObserverScript([string] $Digest) {
    $observe = @'
set -eu
test "$(id -u)" -eq 65533
test "$(sha256sum /observer-runtime/fixture | cut -d ' ' -f 1)" = __DIGEST__
test ! -e /voice-runtime/station-qa-key && test ! -e /voice-runtime/station-qa-runtime && test ! -e /station-db-auth
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
export V2_TIMER_OBSERVER_MODE=__MODE__
__MODE_ENV__
exec /observer-runtime/fixture -test.run '^TestNativeCallbackStationTimerSpoolObserver$' -test.timeout 55s
'@
    return $observe.Replace('__DIGEST__',$Digest)
}

function Invoke-NoAnswerReceiptObserver($Original, [string] $Runtime, [string] $Binary, [string] $Digest) {
    $name = $Original.metadata.name
    $coordinatorLog = Join-Path $Runtime "$name-timer-coordinator.log"
    $captureLog = Join-Path $Runtime "$name-timer-observer.log"
    $inspectLog = Join-Path $Runtime "$name-timer-inspect.log"
    $coordinator = $null
    $capture = $null
    $inspect = $null
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    $pair = "($uuid) ([1-9][0-9]*) ([0-9a-f]{64}) ([1-9][0-9]*) ([0-9a-f]{64})"
    $observe = Get-NoAnswerObserverScript $Digest
    $control = @'
set -eu
test "$(id -u)" -eq 65532
test "$(sha256sum /voice-runtime/timer-coordinator | cut -d ' ' -f 1)" = __DIGEST__
chmod 700 /voice-runtime/timer-coordinator
export V2_TIMER_OBSERVER_COORDINATOR_QA=1 V2_VOICE_CALLBACK_QA_PASSWORD="$(cat /voice-runtime/transfer-qa-credential)"
exec /voice-runtime/timer-coordinator -test.run '^TestNativeCallbackStationTimerSpoolCoordinator$' -test.timeout 30s
'@
    try {
        Invoke-Kube -n $namespace cp $Binary "${name}:/voice-runtime/timer-coordinator" -c voice-switch
        Invoke-Kube -n $namespace cp $Binary "${name}:/observer-runtime/fixture" -c timer-observer
        Invoke-NoAnswerObserverPodCommand $name 'timer-observer' 'set -eu; chmod 700 /observer-runtime/fixture; mkdir -m 700 /observer-runtime/spool; chmod g-s /observer-runtime/spool'

        $capture = Start-NoAnswerObserverExec $name 'timer-observer' ($observe.Replace('__MODE__','capture').Replace('__MODE_ENV__','')) $captureLog
        [void](Wait-NoAnswerObserverMarker $capture $captureLog '^TIMER_OBSERVER_WAITING$' 10)
        $coordinator = Start-NoAnswerObserverExec $name 'voice-switch' ($control.Replace('__DIGEST__',$Digest)) $coordinatorLog
        $ready = Wait-NoAnswerObserverMarker $capture $captureLog "^TIMER_OBSERVER_READY ($uuid)$" 10
        $nonce = $ready.Groups[1].Value
        $dispatch = Get-NoAnswerObserverCommand "set -eu; umask 077; set -C; printf '%s\n' '$nonce' > /voice-runtime/timer-observer-dispatch.new; ln /voice-runtime/timer-observer-dispatch.new /voice-runtime/timer-observer-dispatch; rm /voice-runtime/timer-observer-dispatch.new"
        Invoke-NoAnswerObserverPodCommand $name 'voice-switch' $dispatch

        $saved = Wait-NoAnswerObserverMarker $capture $captureLog "^TIMER_OBSERVER_SAVED $nonce ([1-9][0-9]*) ([1-9][0-9]*) $pair$" 18
        $expected = Wait-NoAnswerObserverMarker $coordinator $coordinatorLog "^TIMER_OBSERVER_EXPECTED $nonce $pair$" 8
        for ($i=1; $i -le 5; $i++) {
            if ($saved.Groups[$i+2].Value -cne $expected.Groups[$i].Value) {
                throw 'The isolated observer receipts did not match the independent native coordinator.'
            }
        }
        if (!$coordinator.WaitForExit(5000) -or $coordinator.ExitCode -ne 0 -or $capture.HasExited) {
            throw 'The native coordinator did not complete or the original observer stopped before the lock check.'
        }
        Confirm-NoAnswerObserverIdentity $Original $name
        $boundNonce = "export V2_TIMER_OBSERVER_NONCE=$nonce"
        $probe = Get-NoAnswerObserverCommand ($observe.Replace('__MODE__','probe').Replace('__MODE_ENV__',$boundNonce))
        $denied = @(Invoke-NoAnswerObserverPodCommand $name 'timer-observer' $probe)
        if (@($denied -cmatch "^TIMER_OBSERVER_LOCKED $nonce$").Count -ne 1) {
            throw 'The replacement probe did not independently observe the original writer lock.'
        }
        $originalPID = $saved.Groups[1].Value
        $originalStart = $saved.Groups[2].Value
        $target = "$boundNonce V2_TIMER_OBSERVER_PID=$originalPID V2_TIMER_OBSERVER_START=$originalStart"
        $signal = Get-NoAnswerObserverCommand ($observe.Replace('__MODE__','signal').Replace('__MODE_ENV__',$target))
        Confirm-NoAnswerObserverIdentity $Original $name
        $sent = @(Invoke-NoAnswerObserverPodCommand $name 'timer-observer' $signal)
        if (@($sent -cmatch "^TIMER_OBSERVER_SIGNALLED $nonce $originalPID $originalStart$").Count -ne 1) {
            throw 'The observer process identity did not match the successful pidfd signal.'
        }
        if (!$capture.WaitForExit(7000)) { throw 'The original remote observer did not exit after SIGKILL.' }
        $signalExit = @((Get-Content -LiteralPath "$captureLog.err") -cmatch '^command terminated with exit code 137$')
        if (($capture.ExitCode -ne 137 -and ($capture.ExitCode -eq 0 -or $signalExit.Count -ne 1)) -or
            (Select-String -LiteralPath $captureLog -Pattern '^(PASS|--- PASS:)' -Quiet)) {
            throw "The original remote observer exit was different from SIGKILL. See $captureLog.err."
        }
        Confirm-NoAnswerObserverIdentity $Original $name
        Invoke-NoAnswerObserverPodCommand $name 'timer-observer' "test ! -e /proc/$originalPID"
        Invoke-NoAnswerObserverPodCommand $name 'voice-switch' 'rm -f /timer-observer-control/transfer-qa-credential'
        $inspect = Start-NoAnswerObserverExec $name 'timer-observer' ($observe.Replace('__MODE__','inspect').Replace('__MODE_ENV__',$boundNonce)) $inspectLog
        $after = Wait-NoAnswerObserverMarker $inspect $inspectLog "^TIMER_OBSERVER_INSPECTED $nonce ([1-9][0-9]*) $pair$" 10
        if ($after.Groups[1].Value -ceq $originalPID -or !$inspect.WaitForExit(5000) -or $inspect.ExitCode -ne 0) {
            throw 'A distinct isolated process did not complete credential-free journal inspection.'
        }
        for ($i=1; $i -le 5; $i++) {
            if ($after.Groups[$i+1].Value -cne $expected.Groups[$i].Value) {
                throw 'The replacement observer did not recover the exact pending receipts.'
            }
        }
        Confirm-NoAnswerObserverIdentity $Original $name
        $channels = Invoke-PodScript $name '/opt/freeswitch/bin/fs_cli -n -x "show channels count"' 'voice-switch'
        if ($channels -notcontains '0 total.') { throw 'The isolated timer observer left native channels open.' }
        Write-Output 'The rootless observer saved both exact receipts, held the writer lock, exited on remote SIGKILL, and a credential-free replacement recovered both pending digests.'
        Write-Output "Observer and native coordinator evidence are in $captureLog, $inspectLog and $coordinatorLog."
    } finally {
        foreach ($process in @($inspect,$coordinator,$capture)) {
            if ($process -and !$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
        }
    }
}

function Start-NoAnswerReceiptObserverBrowserHost([string] $Name, [string] $Runtime, [string] $Binary, [string] $Digest, [string] $Controller) {
    $original = Invoke-Kube -n $namespace get "pod/$Name" -o json | ConvertFrom-Json
    Assert-NoAnswerObserverContainer $original
    Invoke-Kube -n $namespace cp $Binary "${Name}:/observer-runtime/fixture" -c timer-observer
    Invoke-NoAnswerObserverPodCommand $Name 'timer-observer' 'set -eu; chmod 700 /observer-runtime/fixture; mkdir -m 700 /observer-runtime/spool; chmod g-s /observer-runtime/spool'
    $log = Join-Path $Runtime "$Name-timer-browser-host.log"
    $runner = Join-Path $root 'deploy/voice/callback332/Test-NoAnswerReceiptObserver.ps1'
    $arguments = @('-NoProfile','-File',('"' + $runner + '"'),'-ObserverHost','-ObserverHostPod',$Name,
        '-ObserverHostUID',$original.metadata.uid,'-ObserverHostRuntime',('"' + $Runtime + '"'),
        '-ObserverHostDigest',$Digest,'-ObserverHostController',('"' + $Controller + '"'))
    $process = Start-Process -FilePath powershell.exe -ArgumentList $arguments -WindowStyle Hidden -PassThru `
        -RedirectStandardOutput $log -RedirectStandardError "$log.err"
    $null = $process.Handle
    try {
        [void](Wait-NoAnswerObserverMarker $process $log '^TIMER_BROWSER_HOST_READY$' 14)
    } catch {
        if (!$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
        throw
    }
    return [pscustomobject]@{ Process=$process; Log=$log }
}

function Assert-NoAnswerReceiptObserverBrowserHost($HostRun) {
    if (!$HostRun.Process.WaitForExit(6000) -or $HostRun.Process.ExitCode -ne 0 -or
        !(Select-String -LiteralPath $HostRun.Log -Pattern '^TIMER_BROWSER_HOST_DELIVERED$' -Quiet)) {
        throw "The isolated signed-in timer receipt restart did not pass. See $($HostRun.Log)."
    }
    Get-Content -LiteralPath $HostRun.Log
}

function Invoke-NoAnswerObserverBrowserHost($Original, [string] $Runtime, [string] $Digest, [string] $ControllerLog) {
    $name = $Original.metadata.name
    $captureLog = Join-Path $Runtime "$name-timer-browser-capture.log"
    $deliveryLog = Join-Path $Runtime "$name-timer-browser-delivery.log"
    $capture = $null
    $deliver = $null
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    $pair = "($uuid) ([1-9][0-9]*) ([0-9a-f]{64}) ([1-9][0-9]*) ([0-9a-f]{64})"
    $observe = Get-NoAnswerObserverScript $Digest
    try {
        $capture = Start-NoAnswerObserverExec $name 'timer-observer' ($observe.Replace('__MODE__','capture-deliver').Replace('__MODE_ENV__','')) $captureLog
        [void](Wait-NoAnswerObserverMarker $capture $captureLog '^TIMER_OBSERVER_WAITING$' 10)
        Write-Output 'TIMER_BROWSER_HOST_READY'
        $ready = Wait-NoAnswerObserverMarker $capture $captureLog "^TIMER_OBSERVER_READY ($uuid)$" 38
        $nonce = $ready.Groups[1].Value
        $dispatch = Get-NoAnswerObserverCommand "set -eu; umask 077; set -C; printf '%s\n' '$nonce' > /voice-runtime/timer-observer-dispatch.new; ln /voice-runtime/timer-observer-dispatch.new /voice-runtime/timer-observer-dispatch; rm /voice-runtime/timer-observer-dispatch.new"
        Invoke-NoAnswerObserverPodCommand $name 'voice-switch' $dispatch
        $saved = Wait-NoAnswerObserverMarker $capture $captureLog "^TIMER_OBSERVER_SAVED $nonce ([1-9][0-9]*) ([1-9][0-9]*) $pair$" 18
        $committed = Wait-NoAnswerObserverMarker $capture $ControllerLog "^TIMER_BROWSER_B_COMMITTED $nonce ($uuid) ([1-9][0-9]*) ([0-9a-f]{64})$" 10
        if ($saved.Groups[3].Value -cne $committed.Groups[1].Value -or $saved.Groups[6].Value -cne $committed.Groups[2].Value -or
            $saved.Groups[7].Value -cne $committed.Groups[3].Value -or $capture.HasExited) {
            throw 'The first authenticated database commit did not match the live typed receipt.'
        }
        Confirm-NoAnswerObserverIdentity $Original $name
        $boundNonce = "export V2_TIMER_OBSERVER_NONCE=$nonce"
        $probe = Get-NoAnswerObserverCommand ($observe.Replace('__MODE__','probe').Replace('__MODE_ENV__',"$boundNonce V2_TIMER_OBSERVER_EXPECT_DELIVERY_PENDING=1"))
        $locked = @(Invoke-NoAnswerObserverPodCommand $name 'timer-observer' $probe)
        if (@($locked -cmatch "^TIMER_OBSERVER_LOCKED $nonce$").Count -ne 1) {
            throw 'The committed receipt fault did not leave two pending facts under the original spool lock.'
        }
        $originalPID = $saved.Groups[1].Value
        $originalStart = $saved.Groups[2].Value
        $target = "$boundNonce V2_TIMER_OBSERVER_PID=$originalPID V2_TIMER_OBSERVER_START=$originalStart"
        $signal = Get-NoAnswerObserverCommand ($observe.Replace('__MODE__','signal').Replace('__MODE_ENV__',$target))
        $sent = @(Invoke-NoAnswerObserverPodCommand $name 'timer-observer' $signal)
        if (@($sent -cmatch "^TIMER_OBSERVER_SIGNALLED $nonce $originalPID $originalStart$").Count -ne 1 -or !$capture.WaitForExit(7000)) {
            throw 'The committed receipt observer did not die on the exact pidfd signal.'
        }
        $signalExit = @((Get-Content -LiteralPath "$captureLog.err") -cmatch '^command terminated with exit code 137$')
        if (($capture.ExitCode -ne 137 -and ($capture.ExitCode -eq 0 -or $signalExit.Count -ne 1)) -or
            (Select-String -LiteralPath $captureLog -Pattern '^(PASS|--- PASS:)' -Quiet)) {
            throw 'The committed receipt observer did not produce a verified remote SIGKILL exit.'
        }
        Confirm-NoAnswerObserverIdentity $Original $name
        Invoke-NoAnswerObserverPodCommand $name 'timer-observer' "test ! -e /proc/$originalPID"
        Invoke-NoAnswerObserverPodCommand $name 'voice-switch' 'rm -f /timer-observer-control/transfer-qa-credential'

        $deliver = Start-NoAnswerObserverExec $name 'timer-observer' ($observe.Replace('__MODE__','replay-deliver').Replace('__MODE_ENV__',$boundNonce)) $deliveryLog
        $replacement = Wait-NoAnswerObserverMarker $deliver $deliveryLog "^TIMER_OBSERVER_DELIVERED $nonce ([1-9][0-9]*) $pair$" 12
        if ($replacement.Groups[1].Value -ceq $originalPID -or !$deliver.WaitForExit(5000) -or $deliver.ExitCode -ne 0) {
            throw 'A distinct observer did not complete credential-free native replay.'
        }
        for ($i=1; $i -le 5; $i++) {
            if ($replacement.Groups[$i+1].Value -cne $saved.Groups[$i+2].Value) { throw 'The delivered receipt pair changed after process replacement.' }
        }
        Confirm-NoAnswerObserverIdentity $Original $name
        $replayed = Get-NoAnswerObserverCommand "set -eu; umask 077; set -C; printf '%s\n' '$nonce' > /voice-runtime/timer-observer-replayed.new; ln /voice-runtime/timer-observer-replayed.new /voice-runtime/timer-observer-replayed; rm /voice-runtime/timer-observer-replayed.new"
        Invoke-NoAnswerObserverPodCommand $name 'voice-switch' $replayed
        Write-Output 'TIMER_BROWSER_HOST_DELIVERED'
        Write-Output "The exact typed receipt replay and legacy Agent acknowledgment are in $deliveryLog."
    } finally {
        foreach ($process in @($deliver,$capture)) {
            if ($process -and !$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
        }
    }
}

if ($ObserverHost) {
    $ErrorActionPreference = 'Stop'
    $root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
    $runtime = Join-Path $root 'bin/projectpoutine-v2'
    $kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
    $context = 'k3d-projectpoutine-v2-dev'
    $namespace = 'projectpoutine-v2'
    $kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
    $QualificationImageDigest = 'sha256:baf63b84de9b7815d0fee3e4468570995eefbc7e2ffc9498a674c4ca8c4d8b91'
    if ($ObserverHostPod -cnotmatch '^voice-qa-[0-9a-f]{12}-callback$' -or $ObserverHostUID -cnotmatch '^[0-9a-f-]{36}$' -or
        $ObserverHostDigest -cnotmatch '^[0-9a-f]{64}$' -or (Resolve-Path $ObserverHostRuntime).Path -ine (Resolve-Path $runtime).Path -or
        $ObserverHostController -ine (Join-Path $runtime "$ObserverHostPod-controller.log")) {
        throw 'The timer receipt host command did not name the exact disposable V2 scope.'
    }
    function Invoke-Kube {
        & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=40s @args
        if ($LASTEXITCODE -ne 0) { throw 'The disposable timer observer Kubernetes command failed.' }
    }
    $pod = Invoke-Kube -n $namespace get "pod/$ObserverHostPod" -o json | ConvertFrom-Json
    if ($pod.metadata.uid -cne $ObserverHostUID -or $pod.metadata.namespace -cne $namespace -or
        $pod.metadata.labels.'projectpoutine.version' -cne 'v2') {
        throw 'The timer receipt host Pod did not match its original V2 identity.'
    }
    Assert-NoAnswerObserverContainer $pod
    Invoke-NoAnswerObserverBrowserHost $pod $runtime $ObserverHostDigest $ObserverHostController
}
