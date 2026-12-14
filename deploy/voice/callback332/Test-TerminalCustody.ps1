function Add-StationTerminalCustodyContainers($Pod, [string] $Image) {
    Add-StationRelayNativeContainers $Pod $Image
    $Pod.spec.volumes += @(
        @{name='station-terminal-plan';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-terminal-control';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-terminal-custody';emptyDir=@{sizeLimit='2Mi'}}
    )
    $init = $Pod.spec.initContainers[0]
    $init.volumeMounts += @{name='station-terminal-plan';mountPath='/setup/terminal-plan'}
    $init.command[2] += "`n" + @'
mkdir /setup/terminal-plan/private
chmod 2750 /setup/terminal-plan/private
test "$(stat -c '%u:%g:%a' /setup/terminal-plan/private)" = 65532:65532:2750
'@
    $writer = $Pod.spec.containers[2]
    $Pod.spec.initContainers += @{
        name='station-terminal-init';image=$Image;imagePullPolicy='Never';securityContext=$writer.securityContext;resources=$writer.resources
        command=@('/bin/sh','-ec',@'
set -eu
test "$(id -u):$(id -g)" = 65533:65533
mkdir /setup/control/private /setup/custody/private
chmod 2750 /setup/control/private
chmod 00700 /setup/custody/private
test "$(stat -c '%u:%g:%a' /setup/control/private)" = 65533:65532:2750
test "$(stat -c '%u:%a' /setup/custody/private)" = 65533:700
'@)
        volumeMounts=@(@{name='station-terminal-control';mountPath='/setup/control'},@{name='station-terminal-custody';mountPath='/setup/custody'})
    }
    $Pod.spec.containers[0].volumeMounts += @{name='station-terminal-plan';mountPath='/station-terminal-plan';subPath='private'}
    $relay = $Pod.spec.containers[1]
    $relay.volumeMounts = @($relay.volumeMounts | Where-Object mountPath -CNE '/station-relay')
    $relay.volumeMounts += @(
        @{name='station-terminal-plan';mountPath='/station-terminal-plan';subPath='private';readOnly=$true},
        @{name='station-terminal-control';mountPath='/station-terminal-control';subPath='private';readOnly=$true}
    )
    $writer.volumeMounts = @($writer.volumeMounts | Where-Object mountPath -CNE '/station-relay')
    $writer.volumeMounts += @(
        @{name='station-terminal-plan';mountPath='/station-terminal-plan';subPath='private';readOnly=$true},
        @{name='station-terminal-control';mountPath='/station-terminal-control';subPath='private'},
        @{name='station-terminal-custody';mountPath='/station-terminal-custody';subPath='private'}
    )
    $Pod.spec.containers += @{
        name='station-terminal-inspect';image=$Image;imagePullPolicy='Never';securityContext=$writer.securityContext;resources=$writer.resources
        command=@('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
        volumeMounts=@(
            @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true},
            @{name='station-terminal-custody';mountPath='/station-terminal-custody';subPath='private';readOnly=$true}
        )
    }
}

function Assert-StationTerminalCustodyInit($Pod, [string] $Digest) {
    $actor = $Pod.spec.initContainers[1]
    $status = $Pod.status.initContainerStatuses[1]
    $security = $actor.securityContext
    if ($actor.name -cne 'station-terminal-init' -or $status.name -cne $actor.name -or $status.state.terminated.exitCode -ne 0 -or
        $actor.image -cne $Pod.spec.containers[0].image -or $actor.imagePullPolicy -cne 'Never' -or
        $status.imageID -cnotlike "*@$Digest" -or $status.restartCount -ne 0 -or !$status.containerID -or
        !$security.runAsNonRoot -or $security.runAsUser -ne 65533 -or $security.runAsGroup -ne 65533 -or
        $security.allowPrivilegeEscalation -ne $false -or !$security.readOnlyRootFilesystem -or $security.privileged -or
        $security.capabilities.drop -notcontains 'ALL' -or $security.capabilities.add -or $actor.env -or $actor.envFrom -or $actor.volumeDevices -or
        (Get-StationRelayMounts $actor) -cne 'station-terminal-control,/setup/control,,0|station-terminal-custody,/setup/custody,,0' -or
        ($Pod.spec.volumes.name -join '|') -cne 'config|runtime|station-relay-control|station-relay-tools|station-terminal-plan|station-terminal-control|station-terminal-custody' -or
        $Pod.spec.volumes[4].emptyDir.medium -cne 'Memory' -or $Pod.spec.volumes[4].emptyDir.sizeLimit -cne '1Mi' -or
        $Pod.spec.volumes[5].emptyDir.medium -cne 'Memory' -or $Pod.spec.volumes[5].emptyDir.sizeLimit -cne '1Mi' -or
        $Pod.spec.volumes[6].emptyDir.medium -or $Pod.spec.volumes[6].emptyDir.sizeLimit -cne '2Mi') {
        throw 'The terminal custody journal or its setup escaped the isolated runtime.'
    }
    $inspect = $Pod.spec.containers[3]
    $running = @($Pod.status.containerStatuses | Where-Object name -CEQ 'station-terminal-inspect')
    if ($inspect.name -cne 'station-terminal-inspect' -or $inspect.image -cne $actor.image -or $inspect.imagePullPolicy -cne 'Never' -or
        $inspect.env -or $inspect.envFrom -or $inspect.ports -or $inspect.volumeDevices -or
        ($inspect.securityContext | ConvertTo-Json -Compress -Depth 5) -cne ($Pod.spec.containers[2].securityContext | ConvertTo-Json -Compress -Depth 5) -or
        $running.Count -ne 1 -or !$running[0].ready -or !$running[0].containerID -or $running[0].restartCount -ne 0 -or
        $running[0].imageID -cnotlike "*@$Digest" -or
        (Get-StationRelayMounts $inspect) -cne 'station-relay-tools,/station-relay-tools,,1|station-terminal-custody,/station-terminal-custody,private,1') {
        throw 'The replay-only terminal inspector escaped its read-only journal boundary.'
    }
}

function Publish-StationTerminalBarrier([string] $Name, [string] $Phase, [string] $Nonce) {
    if ($Phase -cnotin @('arm','bound','first','second') -or $Nonce -cnotmatch '^[0-9a-f-]{36}$') { throw 'Invalid terminal fixture barrier.' }
    $script = @'
set -eu
umask 077
set -C
file=/voice-runtime/terminal-custody-__PHASE__
printf '%s\n' '__NONCE__' > "$file.next"
chmod 0600 "$file.next"
mv -T -n "$file.next" "$file"
test ! -e "$file.next"
'@
    Invoke-StationRelayPodShell $Name 'voice-switch' ($script.Replace('__PHASE__',$Phase).Replace('__NONCE__',$Nonce)) | Out-Null
}

function Stop-StationTerminalWriter([string] $Name, $Process, $Identity) {
    $script = @'
set -eu
pid=__PID__
test "$(readlink "/proc/$pid/exe")" = /station-relay-tools/voicewatch
test "$(awk '$1 == "Uid:" { print $2 ":" $3 ":" $4 ":" $5 }' "/proc/$pid/status")" = 65533:65533:65533:65533
test "$(tr '\000' '\n' < "/proc/$pid/cmdline")" = "$(printf '/station-relay-tools/voicewatch\nstation-terminal-custody')"
test "$(sed 's/^.*) //' "/proc/$pid/stat" | cut -d ' ' -f 20)" = __START__
kill -s KILL "$pid"
for retry in 1 2 3 4 5 6 7 8 9 10; do
    if ! test -e "/proc/$pid/stat"; then exit 0; fi
    sleep 0.05
done
exit 1
'@
    Invoke-StationRelayPodShell $Name 'station-witness' ($script.Replace('__PID__',$Identity.Groups[1].Value).Replace('__START__',$Identity.Groups[2].Value)) | Out-Null
    if (!$Process.WaitForExit(3000) -or $Process.ExitCode -eq 0) { throw 'The exact live terminal writer did not exit after SIGKILL.' }
}

function Confirm-StationTerminalJournal([string] $Name, [string] $Attempt, [string] $Core, $Park, $First, $Second, [string] $VoicewatchSHA) {
    $script = @'
set -eu
test ! -e /station-terminal-control && test ! -e /station-terminal-plan
test ! -e /voice-runtime && test ! -e /station-relay-input
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
awk '$5 == "/station-terminal-custody" && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
exec /station-relay-tools/voicewatch station-terminal-custody-inspect
'@
    $records = @(Invoke-StationRelayPodShell $Name 'station-terminal-inspect' ($script.Replace('__SHA__',$VoicewatchSHA)))
    if ($records.Count -ne 1) { throw 'Replay must return one canonical local custody record.' }
    $snapshot = $records[0] | ConvertFrom-Json
    if ($snapshot.version -ne 1 -or $snapshot.scope.attempt -cne $Attempt -or $snapshot.scope.core -cne $Core -or
        $snapshot.scope.recipient -cne $Park.Groups[3].Value -or [bool]$snapshot.recipient -ne [bool]$Second) {
        throw 'The reopened local terminal journal contains an unexpected scope or slot.'
    }
    $recordsToConfirm = @(@{Kind='station';Record=$snapshot.station;Native=$First})
    if ($Second) { $recordsToConfirm += @{Kind='recipient';Record=$snapshot.recipient;Native=$Second} }
    foreach ($item in $recordsToConfirm) {
        $leg = $item.Record.receipt
        $fact = $item.Native
        $pattern = '"' + $item.Kind + '":\{"receipt":(.+?),"digest":"([0-9a-f]{64})"\}'
        $body = [regex]::Match($records[0],$pattern)
        if (!$body.Success) { throw 'The custody slot lacks its canonical receipt and digest.' }
        $hasher = [Security.Cryptography.SHA256]::Create()
        try { $hash = ([BitConverter]::ToString($hasher.ComputeHash([Text.Encoding]::UTF8.GetBytes($body.Groups[1].Value)))).Replace('-','').ToLowerInvariant() }
        finally { $hasher.Dispose() }
        if ($hash -cne $body.Groups[2].Value -or $leg.kind -cne ($item.Kind + '_terminal') -or $leg.park.core -cne $Core -or $leg.park.attempt -cne $Attempt -or
            $leg.park.park.leg -cne $Park.Groups[2].Value -or [string]$leg.park.park.sequence -cne $Park.Groups[4].Value -or
            (Get-StationRelayMicros $leg.park.park.rawAt) -cne $Park.Groups[5].Value -or
            (Get-StationRelayMicros $leg.park.commitAt) -cne $Park.Groups[6].Value -or
            $leg.terminal.leg -cne $fact.Groups[2].Value -or [string]$leg.terminal.sequence -cne $fact.Groups[3].Value -or
            (Get-StationRelayMicros $leg.terminal.rawAt) -cne $fact.Groups[4].Value) {
            throw 'The recovered terminal receipt or Park anchor differs from independent native evidence.'
        }
    }
    return $records[0]
}

function Invoke-StationTerminalCustody($Pod, [string] $Runtime, [string] $DriverBinary, [string] $DriverSHA, [string] $Mode) {
    $name = $Pod.metadata.name
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    $number = '[1-9][0-9]*'
    $hex = '[0-9a-f]{64}'
    if ($name -cnotmatch '^[a-z0-9][a-z0-9-]+$' -or $DriverSHA -cnotmatch "^$hex$" -or $Mode -cnotin @('both','partial') -or
        $env:GOOS -cne 'linux' -or $env:GOARCH -cne 'amd64' -or $env:CGO_ENABLED -cne '0' -or $env:GOFLAGS) {
        throw 'Terminal custody requires the dedicated Linux fixture build and immutable local scope.'
    }
    $binary = "bin/projectpoutine-v2/$name-terminal-voicewatch"
    $driverLog = Join-Path $Runtime "$name-terminal-driver.log"
    $writerLog = Join-Path $Runtime "$name-terminal-writer.log"
    $relayLog = Join-Path $Runtime "$name-terminal-relay.log"
    $children = @()
    $driverScript = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /station-terminal-control && test ! -e /station-terminal-custody
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /voice-runtime/station-terminal-driver | cut -d ' ' -f 1)" = __DRIVER__
export TMPDIR=/voice-runtime V2_VOICE_CALLBACK_STATION_TERMINAL_CUSTODY_QA=__MODE__
export V2_VOICE_CALLBACK_QA_PASSWORD="$(cat /voice-runtime/transfer-qa-credential)"
exec /voice-runtime/station-terminal-driver -test.run '^(TestNativeCallbackStationTerminalCustody|TestStationTerminalCustodyJournal)$' -test.v -test.timeout 50s
'@
    $writerScript = @'
set -eu
test "$(id -u):$(id -g)" = 65533:65533
test ! -e /voice-runtime && test ! -e /station-relay-input && test ! -e /station-relay-control
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __VOICEWATCH__
start=$(sed 's/^.*) //' /proc/$$/stat | cut -d ' ' -f 20)
printf 'STATION_TERMINAL_WRITER_PROCESS %s %s\n' "$$" "$start"
exec /station-relay-tools/voicewatch station-terminal-custody
'@
    $relayScript = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /voice-runtime && test ! -e /station-terminal-custody
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __VOICEWATCH__
awk '$5 == "/station-relay-input" || $5 == "/station-terminal-control" || $5 == "/station-terminal-plan" {if ($6 ~ /^ro,/) count++} END {exit count != 3}' /proc/self/mountinfo
exec /station-relay-tools/voicewatch station-relay-terminal-custody
'@
    try {
        & go.exe build -trimpath -o $binary ./cmd/voicewatch
        if ($LASTEXITCODE -ne 0) { throw 'Could not build the normal terminal relay and custody writer.' }
        $voicewatchSHA = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
        Invoke-Kube -n $namespace cp $binary "${name}:/station-relay-tools/voicewatch" -c voice-switch | Out-Null
        Invoke-Kube -n $namespace cp $DriverBinary "${name}:/voice-runtime/station-terminal-driver" -c voice-switch | Out-Null
        Invoke-StationRelayPodShell $name 'voice-switch' 'chmod 0550 /station-relay-tools/voicewatch; chmod 0700 /voice-runtime/station-terminal-driver' | Out-Null
        $driver = Start-StationRelayExec $name 'voice-switch' ($driverScript.Replace('__DRIVER__',$DriverSHA).Replace('__MODE__',$Mode)) $driverLog
        $children += $driver
        $scope = Wait-StationRelayMarker $driver $driverLog "^STATION_TERMINAL_PROVISIONED ($uuid) ($uuid) ($uuid) ($uuid) ($number) ($number)$" 6
        $nonce = $scope.Groups[1].Value
        $attempt = $scope.Groups[2].Value
        $core = $scope.Groups[3].Value
        $recipient = $scope.Groups[4].Value
        if ([long]$scope.Groups[6].Value - [long]$scope.Groups[5].Value -ne 20000000) { throw 'Terminal capture did not use the exact bounded tail.' }
        $writer = Start-StationRelayExec $name 'station-witness' ($writerScript.Replace('__VOICEWATCH__',$voicewatchSHA)) $writerLog
        $children += $writer
        $identity = Wait-StationRelayMarker $writer $writerLog "^STATION_TERMINAL_WRITER_PROCESS ($number) ($number)$" 3
        [void](Wait-StationRelayMarker $writer $writerLog "^STATION_TERMINAL_WRITER_LISTENING $attempt$" 3)
        $relay = Start-StationRelayExec $name 'station-relay' ($relayScript.Replace('__VOICEWATCH__',$voicewatchSHA)) $relayLog
        $children += $relay
        [void](Wait-StationRelayMarker $relay $relayLog "^STATION_TERMINAL_RELAY_READY $attempt$" 3)
        Publish-StationTerminalBarrier $name 'arm' $nonce
        [void](Wait-StationRelayMarker $driver $driverLog "^STATION_TERMINAL_ANCHOR_PUBLISHED $nonce$" 5)
        [void](Wait-StationRelayMarker $relay $relayLog "^STATION_TERMINAL_ANCHOR_BOUND $attempt$" 3)
        Publish-StationTerminalBarrier $name 'bound' $nonce
        $park = Wait-StationRelayMarker $driver $driverLog "^STATION_TERMINAL_DUAL_PARKED ($nonce) ($uuid) ($recipient) ($number) ($number) ($number)$" 5
        Publish-StationTerminalBarrier $name 'first' $nonce
        $first = Wait-StationRelayMarker $driver $driverLog "^STATION_TERMINAL_FIRST ($nonce) ($uuid) ($number) ($number)$" 5
        $savedFirst = Wait-StationRelayMarker $writer $writerLog "^STATION_TERMINAL_SAVED $attempt station_terminal $($first.Groups[3].Value) ($hex)$" 3
        if ($first.Groups[2].Value -cne $park.Groups[2].Value) { throw 'The first native terminal did not belong to the exact station.' }
        if ($Mode -ceq 'partial') {
            Stop-StationTerminalWriter $name $writer $identity
            if (!$relay.WaitForExit(3500) -or $relay.ExitCode -eq 0) { throw 'The relay did not fail closed when the custody writer died.' }
            $before = Confirm-StationTerminalJournal $name $attempt $core $park $first $null $voicewatchSHA
        }
        Publish-StationTerminalBarrier $name 'second' $nonce
        $second = Wait-StationRelayMarker $driver $driverLog "^STATION_TERMINAL_SECOND ($nonce) ($recipient) ($number) ($number)$" 5
        if ($Mode -ceq 'both') {
            $savedSecond = Wait-StationRelayMarker $writer $writerLog "^STATION_TERMINAL_SAVED $attempt recipient_terminal $($second.Groups[3].Value) ($hex)$" 3
            Stop-StationTerminalWriter $name $writer $identity
            $recovered = Confirm-StationTerminalJournal $name $attempt $core $park $first $second $voicewatchSHA
            if (!$recovered.Contains($savedSecond.Groups[1].Value) -or !$relay.WaitForExit(3500) -or $relay.ExitCode -ne 0) {
                throw 'Both acknowledged slots did not survive reopening after the relay closed.'
            }
        } else {
            $recovered = Confirm-StationTerminalJournal $name $attempt $core $park $first $null $voicewatchSHA
            if ($recovered -cne $before) { throw 'The other physical terminal changed the partial journal after SIGKILL.' }
        }
        if (!$recovered.Contains($savedFirst.Groups[1].Value)) { throw 'The first acknowledged digest changed during recovery.' }
        [void](Wait-StationRelayMarker $driver $driverLog "^STATION_TERMINAL_DRAINED $nonce$" 5)
        if (!$driver.WaitForExit(3500) -or $driver.ExitCode -ne 0) { throw "The independent native fixture did not pass. See $driverLog." }
        Confirm-StationRelayNativePod $Pod
        Write-Output "Terminal custody $Mode matched exact native events and byte-stable journal recovery after verified SIGKILL. Evidence is in $driverLog and $writerLog."
    } finally {
        foreach ($process in $children) {
            if (!$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
            $process.Dispose()
        }
        if (Test-Path -LiteralPath $binary) { Remove-Item -LiteralPath $binary }
    }
}
