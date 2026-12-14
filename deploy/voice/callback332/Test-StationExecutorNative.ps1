function Add-StationExecutorNativeContainer($Pod, [string] $Image) {
    $Pod.spec.volumes[3].emptyDir.sizeLimit = '80Mi'
    $Pod.spec.volumes += @(
        @{name='station-executor-input';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-handoff';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-sip-plan';emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    )
    $init = $Pod.spec.initContainers[0]
    $init.volumeMounts += @(
        @{name='station-executor-input';mountPath='/setup/native-executor'},
        @{name='station-handoff';mountPath='/setup/handoff'},
        @{name='station-sip-plan';mountPath='/setup/sip-plan'}
    )
    $init.command[2] += "`n" + @'
mkdir /setup/native-executor/private /setup/handoff/private /setup/handoff/private/control /setup/sip-plan/private
chmod 00700 /setup/native-executor/private
chmod 2750 /setup/handoff/private /setup/handoff/private/control /setup/sip-plan/private
test "$(stat -c '%u:%g:%a' /setup/native-executor/private)" = 65532:65532:700
test "$(stat -c '%u:%g:%a' /setup/handoff/private /setup/handoff/private/control /setup/sip-plan/private | sort -u)" = 65532:65532:2750
'@
    $Pod.spec.containers[0].volumeMounts += @(
        @{name='station-executor-input';mountPath='/station-executor';subPath='private'},
        @{name='station-handoff';mountPath='/station-handoff';subPath='private'},
        @{name='station-sip-plan';mountPath='/station-sip-plan';subPath='private'}
    )
    $Pod.spec.containers += @{
        name='station-sip';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
        securityContext=@{runAsNonRoot=$true;runAsUser=65534;runAsGroup=65534;allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
        resources=@{requests=@{cpu='20m';memory='16Mi'};limits=@{cpu='500m';memory='64Mi'}}
        volumeMounts=@(
            @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true},
            @{name='station-handoff';mountPath='/station-handoff';subPath='private';readOnly=$true},
            @{name='station-sip-plan';mountPath='/station-sip-plan';subPath='private';readOnly=$true}
        )
    }
    if ($stationBrowserNative) {
        $Pod.spec.volumes += @{name='station-browser-adapter-tls';emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
        $init.volumeMounts += @{name='station-browser-adapter-tls';mountPath='/setup/browser-adapter-tls'}
        $init.command[2] += "`n" + @'
mkdir /setup/browser-adapter-tls/private
chmod 2750 /setup/browser-adapter-tls/private
test "$(stat -c '%u:%g:%a' /setup/browser-adapter-tls/private)" = 65532:65532:2750
'@
        $Pod.spec.containers[3].volumeMounts += @(
            @{name='station-browser-adapter-tls';mountPath='/station-browser-adapter-tls';subPath='private'},
            @{name='station-sip-plan';mountPath='/station-sip-plan';subPath='private'}
        )
        $Pod.spec.containers[5].volumeMounts += @{name='station-browser-adapter-tls';mountPath='/station-browser-adapter-tls';subPath='private';readOnly=$true}
    }
}

function Assert-StationExecutorNativeContainer($Pod) {
    $sip = $Pod.spec.containers[5]
    $state = @($Pod.status.containerStatuses | Where-Object name -CEQ 'station-sip')
    $volumes = @($Pod.spec.volumes | Select-Object -Skip 9)
    $volumeNames = 'station-executor-input|station-handoff|station-sip-plan'
    $mounts = 'station-relay-tools,/station-relay-tools,,1|station-handoff,/station-handoff,private,1|station-sip-plan,/station-sip-plan,private,1'
    if ($stationBrowserNative) {
        $volumeNames += '|station-browser-adapter-tls'
        $mounts += '|station-browser-adapter-tls,/station-browser-adapter-tls,private,1'
    }
    if ($CallbackStationParkCheckpoint -or $CallbackStationRecipientProof) { $volumeNames += '|station-park-ipc|station-park-witness' }
    if ($CallbackStationRecipientProof) { $volumeNames += '|station-park-proof|station-recipient-eligibility|station-recipient-handoff' }
    if ($CallbackStationPhysicalCustody) { $volumeNames += '|station-terminal-plan|station-terminal-control|station-terminal-report|station-custody-proof|station-terminal-custody' }
    if ($CallbackStationPhysicalTransfer) { $volumeNames += '|station-custody-transfer-ready|station-custody-transfer-secret|station-custody-transfer' }
    if ($CallbackStationPhysicalAdmission) { $volumeNames += '|station-physical-admission|station-physical-admission-handoff' }
    if ($CallbackStationPhysicalParkProof) {
        $volumeNames += '|recipient-admission-auth|recipient-admission-control|recipient-admission-evidence|recipient-admission-plan|recipient-admission-tools|recipient-park-pins'
    }
    if ($CallbackStationPhysicalParkIntake) {
        $volumeNames += '|recipient-park-proof-control|recipient-park-proof-plan|recipient-park-proof-tls|recipient-park-proof-spool'
    }
    if ($CallbackStationPhysicalBridge) {
        $volumeNames += '|physical-bridge-plan|physical-bridge-tls|physical-bridge-native|physical-bridge-handoff|physical-bridge-spool|physical-bridge-audit'
    }
    if ($CallbackStationPhysicalPickup) {
        $volumeNames += '|physical-pickup-audit|physical-pickup-native-tls|physical-pickup-station-tls|physical-pickup-recipient-tls|physical-pickup-native-handoff|physical-bridge-grant-audit'
        $mounts += '|physical-pickup-audit,/station-physical-pickup-audit,,1|physical-pickup-station-tls,/station-physical-pickup-media-tls,,1'
    }
    if ($CallbackStationPhysicalConnectedMedia) {
        $volumeNames += '|physical-connected-plan|physical-connected-tls|physical-connected-native|physical-connected-attestation|physical-connected-spool'
    }
    if ($physicalEndFixture) {
        $volumeNames += '|physical-end-plan|physical-end-tls|physical-end-native|physical-end-spool'
    }
    if ($CallbackStationPhysicalWrap) {
        $volumeNames += '|physical-terminal-pair-audit|physical-terminal-pair-plan|physical-terminal-pair-tls|physical-terminal-pair-source|physical-terminal-pair-spool'
    }
    if (($volumes.name -join '|') -cne $volumeNames -or
        $sip.name -cne 'station-sip' -or $sip.image -cne $Pod.spec.containers[0].image -or $sip.imagePullPolicy -cne 'Never' -or
        $sip.env -or $sip.envFrom -or $sip.ports -or $sip.volumeDevices -or
        (Get-StationRelayMounts $sip) -cne $mounts) {
        throw 'The SIP actor has unexpected volume or credential access.'
    }
    foreach ($volume in ($volumes | Where-Object name -CNE 'station-terminal-custody')) {
        $limit = if ($volume.name -ceq 'recipient-admission-tools') { '32Mi' } else { '1Mi' }
        $medium = if ($volume.name -ceq 'physical-connected-spool') { '' } else { 'Memory' }
        if ([string] $volume.emptyDir.medium -cne $medium -or $volume.emptyDir.sizeLimit -cne $limit) {
            throw 'The station executor needs bounded provision and handoff storage.'
        }
    }
    $security = $sip.securityContext
    $digest = ($sip.image -split '@')[-1]
    if ($security.runAsUser -ne 65534 -or $security.runAsGroup -ne 65534 -or !$security.runAsNonRoot -or
        $security.allowPrivilegeEscalation -ne $false -or !$security.readOnlyRootFilesystem -or $security.privileged -or
        $security.capabilities.drop -notcontains 'ALL' -or $security.capabilities.add -or
        $state.Count -ne 1 -or !$state[0].ready -or !$state[0].containerID -or $state[0].restartCount -ne 0 -or
        $state[0].imageID -cnotlike "*@$digest") {
        throw 'The SIP actor changed image, Unix identity or process boundary.'
    }
}

function Set-StationExecutorSignal([string] $Name, [ValidateSet('ready','hangup','no-dispatch')][string] $Kind,
        [string] $Nonce, [string] $Digest) {
    if ($Nonce -cnotmatch '^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$' -or
        ($Kind -ceq 'ready' -and $Digest -cnotmatch '^[0-9a-f]{64}$')) {
        throw 'Invalid station executor barrier identity.'
    }
    switch -CaseSensitive ($Kind) {
        'ready' { $file = '/station-executor/ready'; $mode = '0600'; $body = "$Nonce $Digest" }
        'hangup' { $file = '/station-handoff/control/hangup'; $mode = '0640'; $body = $Nonce }
        'no-dispatch' { $file = '/station-pair-control/no-dispatch'; $mode = '0640'; $body = $Nonce }
    }
    Invoke-StationRelayPodShell $Name 'voice-switch' "umask 077; set -C; printf '%s\n' '$body' > '$file.next'; chmod '$mode' '$file.next'; mv -T -n '$file.next' '$file'; test ! -e '$file.next'" | Out-Null
}

function Confirm-StationExecutorSubscriber($Pod, [string] $RemotePID, [string] $Start, [switch] $SkipPodRefresh) {
    if ($RemotePID -cnotmatch '^[1-9][0-9]*$' -or $Start -cnotmatch '^[1-9][0-9]*$') {
        throw 'Invalid native subscriber process identity.'
    }
    if (!$SkipPodRefresh) { Confirm-StationRelayNativePod $Pod }
    $script = @'
set -eu
pid=__PID__
test "$pid" -gt 1
test "$(id -u)" -eq 65532
test "$(readlink "/proc/$pid/exe")" = /station-relay-tools/voicewatch
test "$(awk '$1 == "Uid:" { print $2 ":" $3 ":" $4 ":" $5 }' "/proc/$pid/status")" = 65532:65532:65532:65532
test "$(tr '\000' '\n' < "/proc/$pid/cmdline")" = "$(printf '/station-relay-tools/voicewatch\nstation-relay')"
test "$(sed 's/^.*) //' "/proc/$pid/stat" | cut -d ' ' -f 20)" = __START__
'@
    Invoke-StationRelayPodShell $Pod.metadata.name 'station-relay' ($script.Replace('__PID__',$RemotePID).Replace('__START__',$Start)) | Out-Null
}

function Assert-StationExecutorExit($Process, [string] $Log, [string] $Test) {
    if (!$Process.WaitForExit(3500) -or $Process.ExitCode -ne 0 -or
        @(Select-String -LiteralPath $Log -Pattern "^--- PASS: $Test " -CaseSensitive).Count -ne 1) {
        throw "The $Test fixture did not pass. See $Log."
    }
}

function Invoke-StationExecutorScenario($Pod, [string] $Runtime,
        [ValidateSet('executor-delivery','executor-stale-ready')][string] $Mode, $Backend,
        [string] $CoordinatorSHA, [string] $VoicewatchSHA, [string] $CoordinatorScript, [string] $RelayScript, [string] $WitnessScript) {
    $name = $Pod.metadata.name
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    $number = '[1-9][0-9]*'
    $sha = '[0-9a-f]{64}'
    $coordinatorLog = Join-Path $Runtime "$name-executor-coordinator.log"
    $relayLog = Join-Path $Runtime "$name-executor-relay.log"
    $executorLog = Join-Path $Runtime "$name-executor.log"
    $sipLog = Join-Path $Runtime "$name-executor-sip.log"
    $replayLog = Join-Path $Runtime "$name-executor-replay.log"
    $children = @()
    $checkpoint = $null
    $execute = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /station-pair-db-auth && test ! -e /station-pair-witness
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
exec /station-relay-tools/voicewatch station-execute
'@
    $execute = $execute.Replace('__SHA__',$VoicewatchSHA)
    $sipScript = @'
set -eu
test "$(id -u):$(id -g)" = 65534:65534
test ! -e /station-executor && test ! -e /station-relay-input && test ! -e /voice-runtime
test ! -e /station-pair-executor && test ! -e /station-pair-witness && test ! -e /station-pair-db-auth
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
awk '$5 == "/station-handoff" && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
awk '$5 == "/station-sip-plan" && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
test "$(sha256sum /station-relay-tools/station-sip | cut -d ' ' -f 1)" = __SHA__
export V2_VOICE_CALLBACK_STATION_RELAY_MODE=executor-delivery
exec /station-relay-tools/station-sip -test.run '^TestNativeCallbackStationSIPActor$' -test.v -test.timeout 30s
'@
    try {
        if ($Mode -ceq 'executor-delivery') {
            Invoke-StationRelayPodShell $name 'voice-switch' 'cp /voice-runtime/station-relay-coordinator /station-relay-tools/station-sip; chmod 0550 /station-relay-tools/station-sip' | Out-Null
        }
        $coordinator = Start-StationRelayExec $name 'voice-switch' $CoordinatorScript $coordinatorLog
        $children += $coordinator
        $nativeReady = Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PAIR_NATIVE_READY ($uuid)$" 8
        $nonce = $nativeReady.Groups[1].Value
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_PAIR_BACKEND_READY $nonce$" 12)
        [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_EXECUTOR_PROVISIONED $nonce$" 8)
        $executor = Start-StationRelayExec $name 'voice-switch' $execute $executorLog
        $children += $executor
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_PAIR_DB_CLAIM_COMMITTED $nonce $number$" 6)
        $scope = Wait-StationRelayMarker $executor $executorLog "^STATION_EXECUTOR_RELAY_SCOPE $nonce ($sha)$" 6
        $digest = $scope.Groups[1].Value
        $relay = Start-StationRelayExec $name 'station-relay' $RelayScript $relayLog
        $children += $relay
        $identity = Wait-StationRelayMarker $relay $relayLog "^STATION_RELAY_PROCESS ($number) ($number)$" 6
        [void](Wait-StationRelayMarker $relay $relayLog '^station relay subscribed$' 6)
        [void](Wait-StationRelayMarker $relay $relayLog "^STATION_RELAY_SCOPE $digest$" 6)
        Confirm-StationExecutorSubscriber $Pod ($identity.Groups[1].Value) ($identity.Groups[2].Value)
        if ($CallbackStationParkCheckpoint) {
            $checkpoint = Start-StationParkCheckpoint $Pod $Runtime $nonce $RelayScript $VoicewatchSHA
            $children += $checkpoint.Process
        }

        if ($Mode -ceq 'executor-stale-ready') {
            $first = if ($digest[0] -eq '0') { '1' } else { '0' }
            Set-StationExecutorSignal $name 'ready' $nonce ($first + $digest.Substring(1))
            Assert-StationRelayRejected $executor $executorLog 'station executor readiness was not qualified before native setup'
            if (Select-String -LiteralPath $executorLog -Pattern '^STATION_EXECUTOR_(ARMED|HANDOFF) ' -Quiet) {
                throw 'A mismatched subscriber acknowledgment reached native Arm or the capability handoff.'
            }
            Invoke-StationRelayPodShell $name 'voice-switch' 'test ! -e /station-handoff/control/station.sock' | Out-Null
            Set-StationRelayBarrier $name 'rejected' $nonce
            [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_RELAY_NO_DISPATCH $nonce$" 6)
            Assert-StationExecutorExit $coordinator $coordinatorLog 'TestNativeCallbackStationRelayQualification'
            Set-StationExecutorSignal $name 'no-dispatch' $nonce
            [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_PAIR_EXECUTOR_HELD $nonce$" 7)
            Assert-StationExecutorExit $Backend.Process $Backend.Log 'TestCallbackStationPhysicalPairPostgres'
            Write-Output 'The mismatched readiness acknowledgment left the consumed claim held with no native Agent or capability handoff.'
        } else {
            $sip = Start-StationRelayExec $name 'station-sip' ($sipScript.Replace('__SHA__',$CoordinatorSHA)) $sipLog
            $children += $sip
            Set-StationExecutorSignal $name 'ready' $nonce $digest
            [void](Wait-StationRelayMarker $executor $executorLog "^STATION_EXECUTOR_ARMED $nonce$" 7)
            [void](Wait-StationRelayMarker $executor $executorLog "^STATION_EXECUTOR_HANDOFF $nonce$" 6)
            if (!$executor.WaitForExit(3500) -or $executor.ExitCode -ne 0) { throw "The first station executor did not finish. See $executorLog." }
            [void](Wait-StationRelayMarker $sip $sipLog "^STATION_SIP_ACTOR_CONNECTED $nonce$" 7)
            $park = Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_RELAY_PARKED $nonce ($uuid) ($uuid) ($number) ($number) ($number)$" 7
            if ($CallbackStationParkCheckpoint -ceq 'live') {
                [void](Wait-StationRelayMarker $checkpoint.Process $checkpoint.Log "^STATION_RELAY_PARK_AVAILABLE $($checkpoint.Scope.attempt)$" 4)
                Confirm-StationParkCheckpointDeniedRoles $Pod $checkpoint
                Confirm-StationParkCheckpoint $Pod $checkpoint $park
                Assert-StationParkCheckpointUnavailable $Pod $Runtime $checkpoint
            } elseif ($CallbackStationParkCheckpoint -ceq 'terminal-first') {
                [void](Wait-StationRelayMarker $checkpoint.Process $checkpoint.Log "^STATION_RELAY_PARK_AVAILABLE $($checkpoint.Scope.attempt)$" 4)
            }
            $replay = Start-StationRelayExec $name 'voice-switch' $execute $replayLog
            $children += $replay
            Assert-StationRelayRejected $replay $replayLog 'station executor has no fresh acknowledged claim'
            [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_PAIR_EXECUTOR_REPLAY $nonce$" 5)
            if ((Get-Item -LiteralPath $replayLog).Length -ne 0) { throw 'The replacement station executor emitted actionable output.' }
            Invoke-StationRelayPodShell $name 'voice-switch' 'test ! -e /station-handoff/control/station.sock' | Out-Null
            Set-StationExecutorSignal $name 'hangup' $nonce
            [void](Wait-StationRelayMarker $sip $sipLog "^STATION_SIP_ACTOR_TERMINATED $nonce$" 6)
            Assert-StationExecutorExit $sip $sipLog 'TestNativeCallbackStationSIPActor'
            $expected = Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_RELAY_EXPECTED $nonce ($uuid) ($uuid) ($number) ($number) ($number) ($number) ($number)$" 7
            if ($CallbackStationParkCheckpoint -ceq 'terminal-first') {
                Assert-StationRelayRejected $checkpoint.Process $checkpoint.Log 'station Park relay observed the protected terminal'
                Assert-StationParkCheckpointUnavailable $Pod $Runtime $checkpoint
            }
            if ($CallbackStationParkCheckpoint -ceq 'live' -and (!$checkpoint.Process.WaitForExit(3500) -or $checkpoint.Process.ExitCode -ne 0)) {
                throw "The read-only Park checkpoint did not close after the exact terminal. See $($checkpoint.Log)."
            }
            Confirm-StationPairDelivery $name $Runtime $nonce $Backend $WitnessScript $expected
            Set-StationRelayBarrier $name 'delivered' $nonce
            [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PAIR_NATIVE_DRAINED $nonce$" 6)
            Assert-StationExecutorExit $coordinator $coordinatorLog 'TestNativeCallbackStationRelayQualification'
            Write-Output 'One private capability handoff produced the exact Agent leg. A fresh executor received outcome-only replay with no new handoff.'
        }
        Confirm-StationRelayNativePod $Pod
        $channels = @(Invoke-StationRelayPodShell $name 'voice-switch' '/opt/freeswitch/bin/fs_cli -n -x "show channels count" voice-switch')
        if ($channels -cnotcontains '0 total.') { throw 'The executor fixture left native channels open.' }
        Write-Output "Station $Mode evidence is in $coordinatorLog, $executorLog and $($Backend.Log)."
    } finally {
        foreach ($child in $children) {
            if (!$child.HasExited) { Stop-Process -Id $child.Id -ErrorAction SilentlyContinue }
            $child.Dispose()
        }
    }
}
