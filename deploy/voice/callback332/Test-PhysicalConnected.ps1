function Add-StationPhysicalConnected($Pod, [string] $Image) {
    $init = $Pod.spec.initContainers[0]
    foreach ($suffix in @('plan','tls','native','attestation')) {
        $Pod.spec.volumes += @{name="physical-connected-$suffix";emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
        $init.volumeMounts += @{name="physical-connected-$suffix";mountPath="/setup/physical-connected-$suffix"}
    }
    $Pod.spec.volumes += @{name='physical-connected-spool';emptyDir=@{sizeLimit='1Mi'}}
    $init.command[2] += "`n" + @'
for slot in plan tls native attestation; do
    mkdir -m 2750 "/setup/physical-connected-$slot/input"
    test "$(stat -c '%u:%g:%a' "/setup/physical-connected-$slot/input")" = 65532:65532:2750
done
'@
    $platform = $Pod.spec.containers | Where-Object name -CEQ 'station-pair-platform'
    foreach ($suffix in @('plan','tls','attestation')) {
        $platform.volumeMounts += @{name="physical-connected-$suffix";mountPath="/station-physical-connected-$suffix"}
    }
    $Pod.spec.containers[0].volumeMounts += @{name='physical-connected-native';mountPath='/station-physical-connected-native'}
    $Pod.spec.containers += @{
        name='station-physical-connected';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
        securityContext=@{runAsUser=65545;runAsGroup=65532;runAsNonRoot=$true;readOnlyRootFilesystem=$true;
            allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}}
        resources=@{requests=@{cpu='25m';memory='8Mi'};limits=@{cpu='250m';memory='64Mi'}}
        volumeMounts=@(
            @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true},
            @{name='physical-connected-plan';mountPath='/station-physical-connected-plan';readOnly=$true},
            @{name='physical-connected-tls';mountPath='/station-physical-connected-tls';readOnly=$true},
            @{name='physical-connected-native';mountPath='/station-physical-connected-native';readOnly=$true},
            @{name='physical-connected-attestation';mountPath='/station-physical-connected-attestation';readOnly=$true},
            @{name='physical-connected-spool';mountPath='/station-physical-connected-spool'}
        )
    }
}

function Assert-StationPhysicalConnected($Pod) {
    $worker = @($Pod.spec.containers | Where-Object name -CEQ 'station-physical-connected')
    $status = @($Pod.status.containerStatuses | Where-Object name -CEQ 'station-physical-connected')
    $platform = $Pod.spec.containers | Where-Object name -CEQ 'station-pair-platform'
    $digest = ($Pod.spec.containers[0].image -split '@')[-1]
    $mounts = 'station-relay-tools,/station-relay-tools,,1|physical-connected-plan,/station-physical-connected-plan,,1|physical-connected-tls,/station-physical-connected-tls,,1|physical-connected-native,/station-physical-connected-native,,1|physical-connected-attestation,/station-physical-connected-attestation,,1|physical-connected-spool,/station-physical-connected-spool,,0'
    if ($worker.Count -ne 1 -or $status.Count -ne 1 -or !$status[0].ready -or $status[0].restartCount -ne 0 -or
        !$status[0].containerID -or $status[0].imageID -cnotlike "*@$digest" -or
        $worker[0].image -cne $Pod.spec.containers[0].image -or $worker[0].imagePullPolicy -cne 'Never' -or
        $worker[0].ports -or $worker[0].env -or $worker[0].envFrom -or $worker[0].volumeDevices -or
        $worker[0].securityContext.runAsUser -ne 65545 -or $worker[0].securityContext.runAsGroup -ne 65532 -or
        !$worker[0].securityContext.runAsNonRoot -or !$worker[0].securityContext.readOnlyRootFilesystem -or
        $worker[0].securityContext.allowPrivilegeEscalation -ne $false -or $worker[0].securityContext.capabilities.drop -cnotcontains 'ALL' -or
        $worker[0].securityContext.capabilities.add -or $worker[0].securityContext.privileged -or
        (Get-StationRelayMounts $worker[0]) -cne $mounts -or
        @($platform.volumeMounts | Where-Object { $_.name -cin @('physical-connected-native','physical-connected-spool') }).Count -ne 0 -or
        @($Pod.spec.containers[0].volumeMounts | Where-Object { $_.name -cin @('physical-connected-tls','physical-connected-attestation','physical-connected-spool') }).Count -ne 0) {
        throw 'The physical connected broker escaped its purpose-specific process or credential boundary.'
    }
}

function Get-StationPhysicalConnectedScript([string] $VoicewatchSHA, [string] $CoordinatorSHA,
        [ValidateSet('live','claim-loss','native-ack-loss','adapter-loss','generation-retire','end-after-setup','confirm-replay')][string] $Mode = 'live') {
    if ($VoicewatchSHA -cnotmatch '^[a-f0-9]{64}$') { throw 'Invalid connected broker binary digest.' }
    $action = 'exec /station-relay-tools/voicewatch station-physical-connected'
    if ($Mode -ceq 'native-ack-loss') {
        if ($CoordinatorSHA -cnotmatch '^[a-f0-9]{64}$') { throw 'Invalid connected broker QA binary digest.' }
        $action = @'
test "$(sha256sum /station-relay-tools/terminal-custody-qa | cut -d ' ' -f 1)" = __QA_SHA__
export V2_CALLBACK_PHYSICAL_CONNECTED_NATIVE_REPLY_LOSS_QA=1
exec /station-relay-tools/terminal-custody-qa -test.run '^TestStationPhysicalConnectedNativeReplyLoss$' -test.v -test.timeout 45s
'@
        $action = $action.Replace('__QA_SHA__',$CoordinatorSHA)
    } elseif ($Mode -ceq 'confirm-replay') {
        $action = 'exec /station-relay-tools/voicewatch station-physical-connected-confirm-replay'
    }
    $script = @'
set -eu
test "$(id -u):$(id -g)" = 65545:65532
test ! -e /voice-runtime && test ! -e /station-executor && test ! -e /station-physical-bridge-native
test ! -e /station-recipient-admission-auth && test ! -e /station-pair-db-auth && test ! -e /station-sip-plan
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
for path in /station-relay-tools /station-physical-connected-plan /station-physical-connected-tls \
    /station-physical-connected-native /station-physical-connected-attestation; do
    awk -v path="$path" '$5 == path && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
done
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
attempt=0
until test -s /station-physical-connected-tls/input/tls.key && test -s /station-physical-connected-native/input/connected-key &&
    test -s /station-physical-connected-native/input/esl-password && test -s /station-physical-connected-attestation/input/seed; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 1000
    sleep 0.025
done
__ACTION__
'@
    $script.Replace('__SHA__',$VoicewatchSHA).Replace('__ACTION__',$action)
}

function Confirm-StationPhysicalConnected([string] $Name, $Worker, [string] $WorkerLog, $Backend,
        $Chrome, [string] $BrowserLog, [string] $Nonce, [string] $Attempt,
        [ValidateSet('live','claim-loss','native-ack-loss','adapter-loss','generation-retire','end-after-setup')][string] $Mode, $PickupReporter, [string] $PickupReporterLog, $RecipientActors,
        [string] $VoicewatchSHA, $Adapter, [string] $AdapterLog) {
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    $grant = Confirm-StationPhysicalPickupReporter $PickupReporter $PickupReporterLog $Attempt
    [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PICKUP_NATIVE_COMMITTED $Nonce $Attempt $grant$" 5)
    foreach ($kind in @('station_media','recipient_media')) {
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PICKUP_MEDIA_COMMITTED $Nonce $Attempt $kind$" 5)
    }
    [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PICKUP_COMMITTED $Nonce $Attempt $grant$" 5)
    $plan = Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_CONNECTED_PLAN $Nonce $Attempt ($uuid)$" 5
    $request = $plan.Groups[1].Value
    [void](Wait-StationRelayMarker $Worker $WorkerLog "^STATION_PHYSICAL_CONNECTED_CLAIM_SPENT $Attempt $request$" 5)
    if ($Mode -ceq 'claim-loss') {
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_CONNECTED_CLAIM_ACK_DROPPED $Nonce $Attempt $request$" 5)
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_CONNECTED_CLAIM_REPLAY_VERIFIED $Nonce $Attempt $request$" 5)
        Assert-StationRelayRejected $Worker $WorkerLog 'physical connected media has no fresh acknowledged claim'
        if (Select-String -LiteralPath $WorkerLog -Pattern '^STATION_PHYSICAL_CONNECTED_(NATIVE_ACKNOWLEDGED|CONFIRMED) ' -CaseSensitive -Quiet) {
            throw 'Losing the exact claim response unexpectedly activated connected media.'
        }
        Invoke-StationRelayPodShell $Name 'station-physical-connected' @'
set -eu
cd /station-physical-connected-spool/store
test -s .claim-started.json
test ! -e .native-spent.json && test ! -e confirmation.json && test ! -e .confirmation-started.json
'@ | Out-Null
        [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_CONNECTED_CLAIM_LOSS $Attempt$" 9)
        return
    }
    if ($Mode -ceq 'native-ack-loss') {
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_CONNECTED_CLAIM_ACK_DELIVERED $Nonce $Attempt $request$" 5)
        $nativeLoss = Wait-StationRelayMarker $Worker $WorkerLog "^STATION_PHYSICAL_CONNECTED_NATIVE_REPLY_LOST $Attempt ($uuid)$" 5
        $lease = $nativeLoss.Groups[1].Value
        Assert-StationExecutorExit $Worker $WorkerLog 'TestStationPhysicalConnectedNativeReplyLoss'
        if (Select-String -LiteralPath $WorkerLog -Pattern '^STATION_PHYSICAL_CONNECTED_(NATIVE_ACKNOWLEDGED|CONFIRMED) ' -CaseSensitive -Quiet) {
            throw 'The dropped native reply gave the broker continuing authority.'
        }
        [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_CONNECTED_NATIVE_ACK_LOSS $Attempt$" 9)
        [void](Wait-StationRelayMarker $Adapter $AdapterLog "^STATION_BROWSER_ADAPTER_PEER $Nonce closed$" 5)
        $abortPattern = "^STATION_BROWSER_ADAPTER_OWNER_LEASE_ABORT $Nonce phase=heartbeat reason=[a-z_]+ http=[0-9]+ peer=[a-z]+ elapsed_ms=[0-9]+ remaining_ms=(-?[0-9]+)$"
        $expiryPattern = "^STATION_BROWSER_ADAPTER_MEDIA_EXPIRED $Nonce connected=false remaining_ms=(-?[0-9]+)$"
        $expiry = Select-String -LiteralPath $AdapterLog -Pattern $expiryPattern,$abortPattern -CaseSensitive | Select-Object -First 1
        if (!$expiry -or [long]$expiry.Matches[0].Groups[1].Value -lt -250) {
            throw 'Adapter evidence did not show that its original setup lease stopped at the setup cutoff.'
        }
        $audit = @'
set -eu
cd /station-physical-connected-spool/store
grep -Fq '"request":"__REQUEST__"' .claim-started.json
grep -Fq '"leaseId":"__LEASE__"' .native-spent.json
for item in confirmation.json .confirmation-started.json .confirmation-replay.json .confirmation-ack.json; do
    test ! -e "$item"
done
sha256sum .claim-started.json .native-spent.json
'@
        $audit = $audit.Replace('__REQUEST__',$request).Replace('__LEASE__',$lease)
        $before = @(Invoke-StationRelayPodShell $Name 'station-physical-connected' $audit)
        foreach ($retry in @('live','confirm-replay')) {
            $retryLog = "$WorkerLog.$retry"
            $process = Start-StationRelayExec $Name 'station-physical-connected' `
                (Get-StationPhysicalConnectedScript $VoicewatchSHA '' $retry) $retryLog
            try {
                $reason = if ($retry -ceq 'live') { 'physical connected media broker is already spent' } else { 'physical connected media has no replayable confirmation' }
                Assert-StationRelayRejected $process $retryLog $reason
                if ((Get-Item -LiteralPath $retryLog).Length -ne 0) { throw 'The replacement broker emitted unexpected authority.' }
            } finally {
                if (!$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
                $process.Dispose()
            }
        }
        $after = @(Invoke-StationRelayPodShell $Name 'station-physical-connected' $audit)
        if ($before.Count -ne 2 -or ($before -join '|') -cne ($after -join '|')) {
            throw 'A replacement broker changed the original connected claim or native spend.'
        }
        return
    }
    $native = Wait-StationRelayMarker $Worker $WorkerLog "^STATION_PHYSICAL_CONNECTED_NATIVE_ACKNOWLEDGED $Attempt ($uuid)$" 5
    $lease = $native.Groups[1].Value
    [void](Wait-StationRelayMarker $Worker $WorkerLog "^STATION_PHYSICAL_CONNECTED_CONFIRMED $Attempt $lease stored$" 5)
    if (!$Worker.WaitForExit(3500) -or $Worker.ExitCode -ne 0) {
        throw "The connected media broker did not finish its sole native effect. See $WorkerLog."
    }
    [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_CONNECTED_AFTER_SETUP $Attempt $lease$" 12)
    $recipient = $RecipientActors.Actors | Where-Object Container -CEQ 'station-recipient-reader'
    if (!$recipient.Process -or !$recipient.Log) { throw 'The original recipient is unavailable for post-setup verification.' }
    [void](Wait-StationRelayMarker $recipient.Process $recipient.Log "^STATION_PHYSICAL_RECIPIENT_CONNECTED_AFTER_SETUP $Attempt $grant$" 6)
}

function Confirm-StationPhysicalAdapterLoss([string] $Name, $Coordinator, [string] $CoordinatorLog,
        $Adapter, [string] $AdapterLog, $Chrome, [string] $BrowserLog, [string] $Nonce,
        [string] $Attempt, [string] $LegA, [string] $LegB) {
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    if ($Nonce -cnotmatch "^$uuid$" -or $LegA -cnotmatch "^$uuid$" -or $LegB -cnotmatch "^$uuid$") {
        throw 'Adapter loss requires the exact original fixture identity and physical pair.'
    }
    $connected = Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_CONNECTED_AFTER_SETUP $Attempt ($uuid)$" 1
    $lease = $connected.Groups[1].Value
    if ($Chrome.HasExited -or (Select-String -LiteralPath $BrowserLog -Pattern '^CALLBACK_BROWSER_CONNECTED_ADAPTER_CLOSE ' -Quiet)) {
        throw 'The original browser peer already closed before adapter loss was armed.'
    }
    $file = '/station-handoff/control/adapter-loss'
    Invoke-StationRelayPodShell $Name 'voice-switch' "umask 077; set -C; printf '%s\n' '$Nonce' > '$file.next'; mv -T -n '$file.next' '$file'; test ! -e '$file.next'" | Out-Null
    $micros = '([1-9][0-9]*)'
    $live = Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_ADAPTER_LOSS_LIVE $Nonce $LegA $LegB $micros$" 4
    $killed = Wait-StationRelayMarker $Adapter $AdapterLog "^STATION_PHYSICAL_ADAPTER_LOSS_SIGKILL $Nonce $micros$" 4
    Assert-StationExecutorExit $Adapter $AdapterLog 'TestStationPhysicalAdapterLossSupervisor'
    $terminal = Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_ADAPTER_LOSS_TERMINAL $Nonce $LegA $LegB $micros $micros$" 27
    $signalAt = [long] $killed.Groups[1].Value
    $cutoff = [long] $live.Groups[1].Value
    $terminalA = [long] $terminal.Groups[1].Value
    $terminalB = [long] $terminal.Groups[2].Value
    if ($signalAt -ge $cutoff -or $terminalA -lt $signalAt -or $terminalB -lt $signalAt -or
        [Math]::Max($terminalA,$terminalB) -gt ($cutoff + 250000)) {
        throw 'An original native terminal fell outside the adapter-loss observation window.'
    }
    [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_CONNECTED_ADAPTER_LOSS $Attempt$" 5)
    [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_CONNECTED_ADAPTER_CLOSE $Attempt $lease (transport|poll|lease|reservation|at-cutoff) $micros $micros$" 1)
    Write-Output "Original native terminals followed adapter SIGKILL. Linux wall clocks (microseconds) were signal $signalAt, A $terminalA, B $terminalB and cutoff $cutoff."
}

function Confirm-StationPhysicalGenerationRetire([string] $Name, $Coordinator, [string] $CoordinatorLog,
        $Adapter, [string] $AdapterLog, $Chrome, [string] $BrowserLog, [string] $Nonce,
        [string] $Attempt, [string] $Core, [string] $Generation, [string] $LegA, [string] $LegB) {
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    foreach ($id in @($Nonce,$Attempt,$Core,$Generation,$LegA,$LegB)) {
        if ($id -cnotmatch "^$uuid$") { throw 'Invalid signed generation retirement scope.' }
    }
    $connected = Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_CONNECTED_AFTER_SETUP $Attempt ($uuid)$" 1
    $lease = $connected.Groups[1].Value
    $browserClosed = Select-String -LiteralPath $BrowserLog -Pattern '^CALLBACK_BROWSER_CONNECTED_GENERATION_RETIRE_CLOSE ' -Quiet
    $adapterClosed = Select-String -LiteralPath $AdapterLog -Pattern '^STATION_BROWSER_ADAPTER_(CLOSED|OWNER_LEASE_ABORT) ' -Quiet
    if ($Chrome.HasExited -or $Adapter.HasExited -or $browserClosed -or $adapterClosed) {
        throw 'The original browser or adapter stopped before generation retirement was armed.'
    }
    $file = '/station-handoff/control/generation-retire'
    Invoke-StationRelayPodShell $Name 'voice-switch' "umask 077; set -C; printf '%s\n' '$Nonce' > '$file.next'; mv -T -n '$file.next' '$file'; test ! -e '$file.next'" | Out-Null
    $micros = '([1-9][0-9]*)'
    $live = Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_GENERATION_RETIRE_LIVE $Nonce $Core $Generation $LegA $LegB $micros$" 4
    $ack = Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_GENERATION_RETIRE_ACK $Nonce $Generation $micros $micros$" 4
    $terminal = Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_GENERATION_RETIRE_TERMINAL $Nonce $LegA $LegB $micros $micros$" 5
    [void](Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_GENERATION_RETIRE_REFUSED $Nonce $Generation$" 4)
    $startedAt = [long] $ack.Groups[1].Value
    $ackAt = [long] $ack.Groups[2].Value
    $cutoff = [long] $live.Groups[1].Value
    $terminalA = [long] $terminal.Groups[1].Value
    $terminalB = [long] $terminal.Groups[2].Value
    $lastTerminal = [Math]::Max($terminalA,$terminalB)
    if (($cutoff - $startedAt) -lt 5000000 -or $ackAt -lt $startedAt -or $lastTerminal -ge $cutoff) {
        throw 'The exact native pair did not drain within the signed generation retirement window.'
    }
    if ($CallbackStationPhysicalConnectedEndRetireFirst -or $CallbackStationPhysicalConnectedEndAuthority -or $joinedConnectedEnd) {
        $elapsedMicros = '(0|[1-9][0-9]*)'
        $observed = Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_CONNECTED_END_RETIRE_OBSERVED $Nonce $elapsedMicros $elapsedMicros$" 2
        if ([Math]::Max([long] $observed.Groups[1].Value,[long] $observed.Groups[2].Value) -gt 3000000) {
            throw 'The original terminals were not independently observed within three seconds of retirement.'
        }
    } elseif ($terminalA -lt $startedAt -or $terminalB -lt $startedAt -or ($lastTerminal - $startedAt) -gt 3000000) {
        throw 'The exact native pair did not drain within the signed generation retirement window.'
    }
    [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_CONNECTED_GENERATION_RETIRE $Attempt$" 10)
    [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_CONNECTED_GENERATION_RETIRE_CLOSE $Attempt $lease (transport|poll|lease|reservation|at-cutoff) $micros $micros$" 1)
    Write-Output "Signed generation retirement drained both original native legs and denied reopening. Linux wall clocks (microseconds) were send $startedAt, acknowledgment $ackAt, A $terminalA, B $terminalB and cutoff $cutoff."
}
