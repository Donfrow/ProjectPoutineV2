function Add-StationRelayNativeContainers($Pod, [string] $Image) {
    $Pod.spec.shareProcessNamespace = $false
    $Pod.spec.activeDeadlineSeconds = [Math]::Max(180,$Pod.spec.activeDeadlineSeconds)
    $Pod.spec.volumes += @(
        @{name='station-relay-control';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-relay-tools';emptyDir=@{sizeLimit='48Mi'}}
    )
    $Pod.spec.containers[0].volumeMounts += @(
        @{name='station-relay-control';mountPath='/station-relay-control'},
        @{name='station-relay-tools';mountPath='/station-relay-tools'}
    )
    $makeDirectories = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
umask 077
mkdir /provision/input /provision/ipc /provision/ipc/control
chmod 00700 /provision/input
chmod 2750 /provision/ipc /provision/ipc/control
actual=$(stat -c '%u:%g:%a' /provision/input)
if [ "$actual" != 65532:65532:700 ]; then
    printf 'station relay input directory has unexpected uid:gid:mode %s\n' "$actual" >&2
    exit 1
fi
'@
    $security = @{runAsNonRoot=$true;runAsUser=65532;runAsGroup=65532;allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
    $resources = @{requests=@{cpu='20m';memory='16Mi'};limits=@{cpu='500m';memory='64Mi'}}
    $Pod.spec.initContainers = @(@{
        name='station-relay-init';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$makeDirectories)
        securityContext=$security;resources=$resources
        volumeMounts=@(@{name='station-relay-control';mountPath='/provision'})
    })
    $Pod.spec.containers += @(@{
        name='station-relay';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
        securityContext=$security;resources=$resources
        volumeMounts=@(
            @{name='station-relay-control';mountPath='/station-relay-input';subPath='input';readOnly=$true},
            @{name='station-relay-control';mountPath='/station-relay';subPath='ipc'},
            @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true}
        )
    },@{
        name='station-witness';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
        securityContext=@{runAsNonRoot=$true;runAsUser=65533;runAsGroup=65533;allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
        resources=$resources
        volumeMounts=@(
            @{name='station-relay-control';mountPath='/station-relay';subPath='ipc';readOnly=$true},
            @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true}
        )
    })
}

function Get-StationRelayMounts($Container) {
    return (($Container.volumeMounts | ForEach-Object {
        '{0},{1},{2},{3}' -f $_.name,$_.mountPath,$_.subPath,[int][bool]$_.readOnly
    }) -join '|')
}

function Assert-StationRelayNativeContainers($Pod) {
    $pairDelivery = $CallbackStationRelayNativeMode -ceq 'pair-delivery' -or $stationExecutorNative
    $containers = @($Pod.spec.containers | Select-Object -First 3)
    $init = $Pod.spec.initContainers[0]
    $status = $Pod.status.containerStatuses
    $initStatus = $Pod.status.initContainerStatuses[0]
    $volumes = @($Pod.spec.volumes | Select-Object -First 4)
    if (($containers.name -join '|') -cne 'voice-switch|station-relay|station-witness' -or
        ($volumes.name -join '|') -cne 'config|runtime|station-relay-control|station-relay-tools' -or
        $volumes[2].emptyDir.medium -cne 'Memory' -or $volumes[2].emptyDir.sizeLimit -cne '1Mi' -or
        $volumes[3].emptyDir.sizeLimit -cne $(if ($stationExecutorNative) { '80Mi' } else { '48Mi' }) -or
        $Pod.spec.initContainers.Count -ne $(if ($CallbackStationTerminalCustody -or $CallbackStationPhysicalCustody) { 2 } else { 1 }) -or
        $init.name -cne 'station-relay-init' -or $initStatus.name -cne $init.name -or $initStatus.state.terminated.exitCode -ne 0 -or
        $Pod.spec.shareProcessNamespace -or $Pod.spec.hostNetwork -or $Pod.spec.hostPID -or $Pod.spec.hostIPC -or
        $Pod.spec.automountServiceAccountToken -ne $false -or $Pod.spec.enableServiceLinks -ne $false -or
        $Pod.spec.securityContext.fsGroup -ne 65532 -or !$Pod.spec.securityContext.runAsNonRoot -or
        $Pod.spec.securityContext.seccompProfile.type -cne 'RuntimeDefault') {
        throw 'The station relay pod escaped its isolated runtime specification.'
    }
    $switchImage = $containers[0].image
    if ($switchImage -cnotmatch '@(sha256:[0-9a-f]{64})$') { throw 'Station relay requires a pinned image.' }
    $digest = $Matches[1]
    if ($initStatus.imageID -cnotlike "*@$digest" -or $initStatus.restartCount -ne 0 -or !$initStatus.containerID) {
        throw 'Station relay directory setup did not run once under the pinned image.'
    }
    foreach ($actor in @($init,$containers[1],$containers[2])) {
        $id = if ($actor.name -ceq 'station-witness') { 65533 } else { 65532 }
        $security = $actor.securityContext
        if ($actor.image -cne $switchImage -or $actor.imagePullPolicy -cne 'Never' -or
            $security.runAsUser -ne $id -or $security.runAsGroup -ne $id -or !$security.runAsNonRoot -or
            $security.allowPrivilegeEscalation -ne $false -or !$security.readOnlyRootFilesystem -or
            $security.capabilities.drop -notcontains 'ALL' -or $security.capabilities.add -or $security.privileged -or
            $actor.ports -or $actor.env -or $actor.envFrom -or $actor.volumeDevices) {
            throw 'A station relay actor has unexpected runtime authority.'
        }
    }
    foreach ($actor in $containers) {
        $actual = @($status | Where-Object name -CEQ $actor.name)
        if ($actual.Count -ne 1 -or $actual[0].imageID -cnotlike "*@$digest" -or
            !$actual[0].ready -or !$actual[0].containerID -or $actual[0].restartCount -ne 0) {
            throw 'A station relay actor lost its exact pinned, running container.'
        }
    }
    $initMounts = 'station-relay-control,/provision,,0'
    $switchMounts = 'config,/voice-config,,1|runtime,/voice-runtime,,0|station-relay-control,/station-relay-control,,0|station-relay-tools,/station-relay-tools,,0'
    $relayMounts = 'station-relay-control,/station-relay-input,input,1|station-relay-control,/station-relay,ipc,0|station-relay-tools,/station-relay-tools,,1'
    $witnessMounts = 'station-relay-control,/station-relay,ipc,1|station-relay-tools,/station-relay-tools,,1'
    if ($pairDelivery) {
        $initMounts += '|station-pair-control,/setup/control,,0|station-pair-executor,/setup/executor,,0|station-pair-witness,/setup/witness,,0|station-pair-db-auth,/setup/db-auth,,0'
        $switchMounts += '|station-pair-control,/station-pair-control,private,0|station-pair-executor,/station-pair-executor,private,1'
        $witnessMounts += '|station-pair-witness,/station-pair-witness,private,1'
        Assert-StationPairDeliveryContainers $Pod
    }
    if ($stationExecutorNative) {
        $initMounts += '|station-executor-input,/setup/native-executor,,0|station-handoff,/setup/handoff,,0|station-sip-plan,/setup/sip-plan,,0'
        $switchMounts += '|station-executor-input,/station-executor,private,0|station-handoff,/station-handoff,private,0|station-sip-plan,/station-sip-plan,private,0'
        Assert-StationExecutorNativeContainer $Pod
    }
    if ($stationBrowserNative) {
        $initMounts += '|station-browser-adapter-tls,/setup/browser-adapter-tls,,0'
    }
    if ($CallbackStationParkCheckpoint -or $CallbackStationRecipientProof) {
        $initMounts += '|station-park-ipc,/setup/park,,0|station-park-witness,/setup/park-witness,,0'
        $switchMounts += '|station-park-witness,/station-park-witness,private,0'
        $relayMounts += '|station-park-ipc,/station-park,private,0'
        $witnessMounts += '|station-park-ipc,/station-park,private,1|station-park-witness,/station-park-witness,private,1'
    }
    if ($CallbackStationRecipientProof) {
        $initMounts += '|station-park-proof,/setup/park-proof,,0|station-recipient-eligibility,/setup/recipient-eligibility,,0|station-recipient-handoff,/setup/recipient-handoff,,0'
        $witnessMounts += '|station-park-proof,/station-park-proof,private,1'
        Assert-StationRecipientProofContainer $Pod
    }
    if ($CallbackStationTerminalCustody) {
        $initMounts += '|station-terminal-plan,/setup/terminal-plan,,0'
        $switchMounts += '|station-terminal-plan,/station-terminal-plan,private,0'
        $relayMounts = 'station-relay-control,/station-relay-input,input,1|station-relay-tools,/station-relay-tools,,1|station-terminal-plan,/station-terminal-plan,private,1|station-terminal-control,/station-terminal-control,private,1'
        $witnessMounts = 'station-relay-tools,/station-relay-tools,,1|station-terminal-plan,/station-terminal-plan,private,1|station-terminal-control,/station-terminal-control,private,0|station-terminal-custody,/station-terminal-custody,private,0'
        Assert-StationTerminalCustodyInit $Pod $digest
    }
    if ($CallbackStationPhysicalCustody) {
        $initMounts += '|station-terminal-plan,/setup/terminal-plan,,0|station-terminal-report,/setup/terminal-report,,0|station-custody-proof,/setup/custody-proof,,0'
        $relayMounts += '|station-terminal-plan,/station-terminal-plan,private,1|station-terminal-control,/station-terminal-control,private,1|station-terminal-report,/station-terminal-report,private,0'
        Assert-StationPhysicalCustodyContainers $Pod $digest
    }
    if ($CallbackStationPhysicalTransfer) {
        $initMounts += '|station-custody-transfer-ready,/setup/transfer-ready,,0|station-custody-transfer-secret,/setup/transfer-secret,,0|station-custody-transfer,/setup/physical-transfer,,0'
        $relayMounts += '|station-custody-transfer-ready,/station-custody-transfer-ready,private,0|station-custody-transfer-secret,/station-custody-transfer-secret,private,1'
    }
    if ($CallbackStationPhysicalAdmission) {
        $initMounts += '|station-physical-admission,/setup/physical-admission,,0|station-physical-admission-handoff,/setup/physical-admission-handoff,,0'
        $switchMounts += '|station-physical-admission,/station-physical-admission,private,0|station-terminal-plan,/station-terminal-plan,private,1'
        $relayMounts += '|station-physical-admission-handoff,/station-physical-admission-handoff,private,0'
    }
    if ($CallbackStationPhysicalParkProof) {
        $switchMounts += '|recipient-admission-auth,/station-recipient-admission-auth,,0|recipient-admission-control,/station-recipient-admission,,1|recipient-admission-evidence,/station-recipient-admission-evidence,,1|recipient-admission-plan,/station-recipient-admission-plan,,1|recipient-admission-tools,/station-recipient-admission-tools,,0|recipient-park-pins,/station-recipient-park-pins,,0'
        $relayMounts += '|recipient-park-pins,/station-recipient-park-pins,,1|recipient-admission-plan,/station-recipient-admission-plan,,0|recipient-admission-evidence,/station-recipient-admission-evidence,,1'
    }
    if ($CallbackStationPhysicalParkIntake) {
        $initMounts += '|recipient-park-proof-control,/setup/recipient-park-proof,,0|recipient-park-proof-plan,/setup/recipient-park-proof-plan,,0|recipient-park-proof-tls,/setup/recipient-park-proof-tls,,0'
        $relayMounts += '|recipient-park-proof-control,/station-recipient-park-proof,private,0|recipient-park-proof-plan,/station-recipient-park-proof-plan,,1'
        Assert-StationPhysicalParkIntake $Pod
    }
    if ($CallbackStationPhysicalBridge) {
        $initMounts += '|physical-bridge-plan,/setup/physical-bridge-plan,,0|physical-bridge-tls,/setup/physical-bridge-tls,,0|physical-bridge-native,/setup/physical-bridge-native,,0|physical-bridge-audit,/setup/physical-bridge-audit,,0'
        $switchMounts += '|physical-bridge-native,/station-physical-bridge-native,,0|physical-bridge-audit,/station-physical-bridge-audit,,1'
        if (!$CallbackStationPhysicalPickup) { $relayMounts += '|physical-bridge-audit,/station-physical-bridge-audit,,1' }
        Assert-StationPhysicalBridge $Pod
    }
    if ($CallbackStationPhysicalPickup) {
        $initMounts += '|physical-pickup-audit,/setup/physical-pickup-audit,,0|physical-pickup-native-tls,/setup/physical-pickup-native-tls,,0|physical-pickup-station-tls,/setup/physical-pickup-station-tls,,0|physical-pickup-recipient-tls,/setup/physical-pickup-recipient-tls,,0|physical-pickup-native-handoff,/setup/physical-pickup-native-handoff,,0|physical-bridge-grant-audit,/setup/physical-bridge-grant-audit,,0'
        $relayMounts += '|physical-pickup-native-handoff,/station-physical-pickup-native-handoff,private,0|physical-bridge-grant-audit,/station-physical-bridge-grant-audit,,1'
        Assert-StationPhysicalPickup $Pod
    }
    if ($CallbackStationPhysicalConnectedMedia) {
        $initMounts += '|physical-connected-plan,/setup/physical-connected-plan,,0|physical-connected-tls,/setup/physical-connected-tls,,0|physical-connected-native,/setup/physical-connected-native,,0|physical-connected-attestation,/setup/physical-connected-attestation,,0'
        $switchMounts += '|physical-connected-native,/station-physical-connected-native,,0'
        Assert-StationPhysicalConnected $Pod
    }
    if ($physicalEndFixture) {
        $initMounts += '|physical-end-plan,/setup/physical-end-plan,,0|physical-end-tls,/setup/physical-end-tls,,0|physical-end-native,/setup/physical-end-native,,0'
        $switchMounts += '|physical-end-native,/station-physical-end-native,,0'
        Assert-StationPhysicalEnd $Pod
    }
    if ($CallbackStationPhysicalWrap) {
        $initMounts += '|physical-terminal-pair-audit,/setup/physical-terminal-pair-audit,,0|physical-terminal-pair-plan,/setup/physical-terminal-pair-plan,,0|physical-terminal-pair-tls,/setup/physical-terminal-pair-tls,,0'
        Assert-StationPhysicalTerminalWrap $Pod
    }
    if ((Get-StationRelayMounts $init) -cne $initMounts -or
        (Get-StationRelayMounts $containers[0]) -cne $switchMounts -or
        (Get-StationRelayMounts $containers[1]) -cne $relayMounts -or
        (Get-StationRelayMounts $containers[2]) -cne $witnessMounts) {
        throw 'Station relay actor mounts exceed their provision, socket or executable boundary.'
    }
}

function Confirm-StationRelayNativePod($Original) {
    $current = Invoke-Kube -n $namespace get "pod/$($Original.metadata.name)" -o json | ConvertFrom-Json
    Assert-StationRelayNativeContainers $current
    if ($current.metadata.uid -cne $Original.metadata.uid) { throw 'The station relay pod was replaced.' }
    foreach ($before in $Original.status.containerStatuses) {
        $now = $current.status.containerStatuses | Where-Object name -CEQ $before.name
        if ($now.containerID -cne $before.containerID) { throw 'A station relay container was replaced.' }
    }
}

function Get-StationRelayShell([string] $Script) {
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n")))
    return "printf %s $encoded | base64 -d | sh -se"
}

function Invoke-StationRelayPodShell([string] $Name, [string] $Container, [string] $Script) {
    $arguments = @('-n',$namespace,'exec',$Name,'-c',$Container,'--','sh','-ec',(Get-StationRelayShell $Script))
    Invoke-Kube @arguments
}

function Start-StationRelayExec([string] $Name, [string] $Container, [string] $Script, [string] $Log) {
    $command = Get-StationRelayShell $Script
    $args = @('--kubeconfig',('"' + $kubeconfig + '"'),'--context',$context,'-n',$namespace,'--request-timeout=65s',
        'exec',$Name,'-c',$Container,'--','sh','-ec',('"' + $command + '"'))
    $process = Start-Process -FilePath $kubectl -ArgumentList $args -WindowStyle Hidden -PassThru `
        -RedirectStandardOutput $Log -RedirectStandardError "$Log.err"
    $null = $process.Handle
    return $process
}

function Wait-StationRelayMarker($Process, [string] $Log, [string] $Pattern, [int] $Seconds) {
    $deadline = [DateTime]::UtcNow.AddSeconds($Seconds)
    do {
        $matches = @(Select-String -LiteralPath $Log -Pattern $Pattern -CaseSensitive)
        if ($matches.Count -eq 1) { return $matches[0].Matches[0] }
        if ($matches.Count -gt 1 -or $Process.HasExited) { break }
        Start-Sleep -Milliseconds 40
    } while ([DateTime]::UtcNow -lt $deadline)
    $actorState = if ($Process.HasExited) { "actor exited with code $($Process.ExitCode)" } else { 'actor still running' }
    throw "Expected one station relay marker matching '$Pattern', found $($matches.Count) ($actorState). See $Log and $Log.err."
}

function Set-StationRelayBarrier([string] $Name, [string] $Phase, [string] $Nonce) {
    if ($Phase -cnotin @('dispatch','hangup','rejected','delivered') -or $Nonce -cnotmatch '^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$') {
        throw 'Invalid station relay barrier identity.'
    }
    $file = "/voice-runtime/station-relay-$Phase"
    Invoke-StationRelayPodShell $Name 'voice-switch' "umask 077; set -C; printf '%s\n' '$Nonce' > '$file.next'; ln '$file.next' '$file'; rm '$file.next'" | Out-Null
}

function Assert-StationRelayRejected($Process, [string] $Log, [string] $Expected) {
    if (!$Process.WaitForExit(3500) -or $Process.ExitCode -eq 0 -or
        @(Select-String -LiteralPath "$Log.err" -SimpleMatch -Pattern $Expected -CaseSensitive).Count -ne 1) {
        throw "Station relay did not refuse the exact negative input. See $Log.err."
    }
}

function Get-StationRelayMicros([string] $Raw) {
    if ($Raw -cnotmatch '^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?Z$') { throw 'Invalid station relay UTC fact.' }
    $value = [DateTimeOffset]::Parse($Raw,[Globalization.CultureInfo]::InvariantCulture)
    return ([long](($value.UtcTicks - 621355968000000000) / 10)).ToString([Globalization.CultureInfo]::InvariantCulture)
}

function Invoke-StationRelayNative($Pod, [string] $Runtime, [string] $CoordinatorBinaryRelative, [string] $CoordinatorSHA,
        [ValidateSet('positive','bad-password','bad-mac','kill-after-park','pair-delivery','executor-delivery','executor-stale-ready','browser-delivery','browser-stale-ready')] [string] $Mode) {
    Assert-StationRelayNativeContainers $Pod
    $name = $Pod.metadata.name
    if ($name -cnotmatch '^[a-z0-9][a-z0-9-]+$' -or $CoordinatorSHA -cnotmatch '^[0-9a-f]{64}$' -or
        $env:GOOS -cne 'linux' -or $env:GOARCH -cne 'amd64' -or $env:CGO_ENABLED -cne '0' -or $env:GOFLAGS) {
        throw 'Station relay needs its reviewed disposable Linux build environment.'
    }
    $binary = "bin/projectpoutine-v2/$name-voicewatch"
    $coordinatorLog = Join-Path $Runtime "$name-relay-coordinator.log"
    $relayLog = Join-Path $Runtime "$name-relay-native.log"
    $coordinator = $null
    $relay = $null
    $backend = $null
    $parkActors = $null
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    $num = '[1-9][0-9]*'
    $source = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /voice-runtime/station-relay-coordinator | cut -d ' ' -f 1)" = __SHA__
export TMPDIR=/voice-runtime V2_VOICE_CALLBACK_QA=1 V2_VOICE_CALLBACK_GUARD_QA=1 V2_VOICE_CALLBACK_STATION_QA=1
export V2_VOICE_CALLBACK_STATION_RELAY_QA=1 V2_VOICE_CALLBACK_STATION_RELAY_MODE=__MODE__
export V2_VOICE_CALLBACK_QA_PASSWORD="$(cat /voice-runtime/transfer-qa-credential)"
exec /voice-runtime/station-relay-coordinator -test.run '^TestNativeCallbackStationRelayQualification$' -test.v -test.timeout 65s
'@
    $relayScript = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /voice-runtime && test ! -e /station-db-auth
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
test "$(stat -c '%u:%g:%a' /station-relay /station-relay/control | sort -u)" = 65532:65532:2750
test "$(stat -c '%u:%g:%a' /station-relay-input)" = 65532:65532:700
test "$(stat -c '%u:%g:%a:%h' /station-relay-input/scope.json /station-relay-input/esl-password | sort -u)" = 65532:65532:400:1
awk '$5 == "/station-relay-input" && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
start=$(sed 's/^.*) //' /proc/$$/stat | cut -d ' ' -f 20)
printf 'STATION_RELAY_PROCESS %s %s\n' "$$" "$start"
exec /station-relay-tools/voicewatch station-relay
'@
    $witnessScript = @'
set -eu
test "$(id -u):$(id -g)" = 65533:65533
test ! -e /voice-runtime && test ! -e /station-relay-input && test ! -e /station-relay-control && test ! -e /station-db-auth
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
awk '$5 == "/station-relay" && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
__WITNESS__
'@
    try {
        & go.exe build -trimpath -o $binary ./cmd/voicewatch
        if ($LASTEXITCODE -ne 0) { throw 'Could not build the untagged Linux voicewatch relay.' }
        $voicewatchSHA = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
        $witnessScript = $witnessScript.Replace('__SHA__',$voicewatchSHA)
        $source = $source.Replace('__SHA__',$CoordinatorSHA)
        Invoke-Kube -n $namespace cp $binary "${name}:/station-relay-tools/voicewatch" -c voice-switch | Out-Null
        Invoke-Kube -n $namespace cp $CoordinatorBinaryRelative "${name}:/voice-runtime/station-relay-coordinator" -c voice-switch | Out-Null
        Invoke-StationRelayPodShell $name 'voice-switch' 'chmod 0550 /station-relay-tools/voicewatch; chmod 0700 /voice-runtime/station-relay-coordinator' | Out-Null
        if ($CallbackStationPhysicalCustody -ceq 'kill' -or $CallbackStationCustodyContinuity) {
            Invoke-Kube -n $namespace cp $CoordinatorBinaryRelative "${name}:/station-relay-tools/terminal-custody-qa" -c voice-switch | Out-Null
            Invoke-StationRelayPodShell $name 'voice-switch' 'chmod 0550 /station-relay-tools/terminal-custody-qa' | Out-Null
        }
        if ($CallbackStationPhysicalParkProof) {
            $parkActors = Start-RecipientAdmissionProvenance $Pod $Runtime $binary $voicewatchSHA -Park -RelayPlan
        }
        if ($CallbackStationPhysicalBridge) { Install-StationPhysicalBridgeNativeCredentials $name }
        if ($CallbackStationPhysicalBridge -ceq 'native-ack-loss') {
            Invoke-Kube -n $namespace cp $CoordinatorBinaryRelative "${name}:/station-recipient-admission-tools/physical-bridge-reply-qa" -c voice-switch | Out-Null
            Invoke-StationRelayPodShell $name 'voice-switch' 'chmod 0550 /station-recipient-admission-tools/physical-bridge-reply-qa' | Out-Null
        }

        $actors = @('voice-switch','station-relay','station-witness')
        if ($Mode -ceq 'pair-delivery' -or $stationExecutorNative) {
            $actors += @('station-pair-platform','station-pair-postgres')
            $backend = Start-StationPairDelivery $name $Runtime $Mode
        }
        if ($stationExecutorNative) {
            $actors += 'station-sip'
        }
        if ($CallbackStationRecipientProof) { $actors += 'station-recipient-control' }
        if ($CallbackStationPhysicalCustody) { $actors += @('station-terminal-writer','station-terminal-proof','station-terminal-inspect') }
        if ($CallbackStationPhysicalTransfer) { $actors += 'station-physical-transfer' }
        if ($CallbackStationPhysicalAdmission) { $actors += 'station-physical-admission' }
        if ($CallbackStationPhysicalParkProof) { $actors += @('station-recipient-reader','station-recipient-broker','station-recipient-inspect') }
        if ($CallbackStationPhysicalParkIntake) { $actors += 'station-park-proof-reporter' }
        if ($CallbackStationPhysicalBridge) { $actors += 'station-physical-bridge' }
        if ($CallbackStationPhysicalPickup) { $actors += 'station-physical-pickup-native' }
        if ($CallbackStationPhysicalWrap) { $actors += 'station-physical-terminal-pair' }
        $pidNamespaces = @(foreach ($container in $actors) {
            Invoke-StationRelayPodShell $name $container 'readlink /proc/1/ns/pid'
        })
        if ($pidNamespaces.Count -ne $actors.Count -or @($pidNamespaces -cmatch '^pid:\[[0-9]+\]$').Count -ne $actors.Count -or
            @($pidNamespaces | Sort-Object -Unique).Count -ne $actors.Count) { throw 'The station relay actors do not have distinct PID namespaces.' }

        if ($stationBrowserNative) {
            if ($CallbackStationPhysicalAdmission) {
                $source = "export V2_CALLBACK_PHYSICAL_RECIPIENT_QA=$CallbackStationPhysicalTransfer`n$source"
            }
            if ($CallbackStationPhysicalParkProof) {
                $source = "export V2_CALLBACK_PHYSICAL_RECIPIENT_PARK_QA=$CallbackStationPhysicalParkProof`n$source"
            }
            if ($CallbackStationPhysicalBridge) {
                $nativeBridge = switch -CaseSensitive ($CallbackStationPhysicalBridge) {
                    'grant-loss' { 'loss' }
                    'expiry' { 'hold' }
                    'native-ack-loss' { 'live' }
                    default { $CallbackStationPhysicalBridge }
                }
                $source = "export V2_CALLBACK_PHYSICAL_BRIDGE_NATIVE_QA=$nativeBridge`n$source"
                $relayScript = "export V2_CALLBACK_PHYSICAL_BRIDGE_NATIVE_QA=$nativeBridge`n$relayScript"
            }
            if ($CallbackStationPhysicalPickup) {
                $relayScript = "export V2_CALLBACK_PHYSICAL_PICKUP_NATIVE=1`n$relayScript"
            }
            Invoke-StationBrowserPhysicalScenario $Pod $Runtime $Mode $backend $voicewatchSHA `
                ($source.Replace('__MODE__',$Mode)) ($relayScript.Replace('__SHA__',$voicewatchSHA)) $witnessScript $CoordinatorSHA $parkActors
            if ($parkActors) { Confirm-RecipientAdmissionProvenance $name $parkActors 'park' }
            if (Test-StationPairInstalledProjectorMode) {
                $projectorProof = if ($env:V2_CALLBACK_PHYSICAL_PARK_TRANSPORT_QA -ceq '1') {
                    'Dedicated Park mTLS replay verified with one proof and two native sequence slots'
                } else { 'Installed-shaped local projector actors verified' }
                if (@(Select-String -LiteralPath $backend.Log -Pattern ('^' + [regex]::Escape($projectorProof) + '$') -CaseSensitive).Count -ne 1) {
                    throw "The installed-shaped projector actor proof was absent or duplicated. See $($backend.Log)."
                }
                Write-Output $projectorProof
            }
            return
        }
        if ($stationExecutorNative) {
            Invoke-StationExecutorScenario $Pod $Runtime $Mode $backend $CoordinatorSHA $voicewatchSHA `
                ($source.Replace('__MODE__',$Mode)) ($relayScript.Replace('__SHA__',$voicewatchSHA)) $witnessScript
            return
        }
        $coordinator = Start-StationRelayExec $name 'voice-switch' ($source.Replace('__MODE__',$Mode)) $coordinatorLog
        if ($backend) {
            $nativeReady = Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PAIR_NATIVE_READY ($uuid)$" 8
            $nonce = $nativeReady.Groups[1].Value
            [void](Wait-StationRelayMarker $backend.Process $backend.Log "^STATION_PAIR_BACKEND_READY $nonce$" 12)
            $claim = Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PAIR_CLAIM_STORED $nonce ($num)$" 8
            $deadline = $claim.Groups[1].Value
            [void](Wait-StationRelayMarker $backend.Process $backend.Log "^STATION_PAIR_DB_CLAIM_COMMITTED $nonce $deadline$" 5)
            [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PAIR_COMMITTED $nonce $num $deadline$" 5)
        }
        $provisioned = Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_RELAY_PROVISIONED ($uuid)$" 8
        if ($backend -and $nonce -cne $provisioned.Groups[1].Value) { throw 'The station relay replaced the committed claim scope.' }
        $nonce = $provisioned.Groups[1].Value
        $relay = Start-StationRelayExec $name 'station-relay' ($relayScript.Replace('__SHA__',$voicewatchSHA)) $relayLog
        $relayIdentity = Wait-StationRelayMarker $relay $relayLog "^STATION_RELAY_PROCESS ($num) ($num)$" 6
        if ($Mode -ceq 'bad-password') {
            Assert-StationRelayRejected $relay $relayLog 'station relay could not confirm the configured switch boot'
            if (Select-String -LiteralPath $relayLog -Pattern '^station relay subscribed$' -Quiet) { throw 'Incorrect ESL password opened a native subscription.' }
            Set-StationRelayBarrier $name 'rejected' $nonce
            [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_RELAY_NO_DISPATCH $nonce$" 5)
        } else {
            [void](Wait-StationRelayMarker $relay $relayLog '^station relay subscribed$' 6)
            Set-StationRelayBarrier $name 'dispatch' $nonce
            [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_RELAY_PARKED $nonce $uuid $uuid $num $num $num$" 10)
            if ($backend) {
                [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PAIR_ARMED $nonce$" 4)
            }
            if ($Mode -ceq 'bad-mac') {
                Assert-StationRelayRejected $relay $relayLog 'station relay native Park and signed guard status did not agree'
            } elseif ($Mode -ceq 'kill-after-park') {
                $remotePID = $relayIdentity.Groups[1].Value
                $start = $relayIdentity.Groups[2].Value
                $signal = @'
set -eu
pid=__PID__
test "$pid" -gt 1
test "$(id -u)" -eq 65532
test "$(readlink "/proc/$pid/exe")" = /station-relay-tools/voicewatch
test "$(awk '$1 == "Uid:" { print $2 ":" $3 ":" $4 ":" $5 }' "/proc/$pid/status")" = 65532:65532:65532:65532
test "$(tr '\000' '\n' < "/proc/$pid/cmdline")" = "$(printf '/station-relay-tools/voicewatch\nstation-relay')"
test "$(sed 's/^.*) //' "/proc/$pid/stat" | cut -d ' ' -f 20)" = __START__
kill -s KILL "$pid"
printf 'STATION_RELAY_SIGNALLED %s %s\n' "$pid" __START__
'@
                $signal = $signal.Replace('__PID__',$remotePID).Replace('__START__',$start)
                $signalled = @(Invoke-StationRelayPodShell $name 'station-relay' $signal)
                if (@($signalled -cmatch "^STATION_RELAY_SIGNALLED $remotePID $start$").Count -ne 1 -or !$relay.WaitForExit(2000)) {
                    throw 'The independently scoped station relay did not exit on the requested SIGKILL.'
                }
                $signalExit = @((Get-Content -LiteralPath "$relayLog.err") -cmatch '^command terminated with exit code 137$')
                if ($relay.ExitCode -ne 137 -and ($relay.ExitCode -eq 0 -or $signalExit.Count -ne 1)) {
                    throw 'The remote station relay exit was not SIGKILL.'
                }
                Invoke-StationRelayPodShell $name 'station-relay' "test ! -e /proc/$remotePID" | Out-Null
            } else {
                Start-Sleep -Milliseconds 350
            }
            Set-StationRelayBarrier $name 'hangup' $nonce
            $expected = Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_RELAY_EXPECTED $nonce ($uuid) ($uuid) ($num) ($num) ($num) ($num) ($num)$" 8
        }
        Confirm-StationRelayNativePod $Pod

        if ($Mode -cin @('positive','pair-delivery')) {
            $read = @'
for retry in 1 2 3 4 5 6 7 8 9 10; do
    if [ -S /station-relay/control/station.sock ]; then break; fi
    sleep 0.1
done
test "$(stat -c '%u:%g:%a' /station-relay/control/station.sock)" = 65532:65532:660
exec /station-relay-tools/voicewatch station-witness
'@
            $read = $witnessScript.Replace('__WITNESS__',$read)
            $first = @(Invoke-StationRelayPodShell $name 'station-witness' $read)
            $denied = @(Invoke-StationRelayPodShell $name 'voice-switch' ($source.Replace('__MODE__','wrong-peer')))
            if (@($denied -cmatch '^STATION_RELAY_WRONG_PEER_DENIED$').Count -ne 1) { throw 'The actual wrong connected Unix peer was not denied.' }
            $second = @(Invoke-StationRelayPodShell $name 'station-witness' $read)
            if ($first.Count -ne 1 -or $second.Count -ne 1 -or $first[0] -cne $second[0] -or $relay.HasExited) {
                throw 'The authorized witness did not read one byte-identical complete pair twice.'
            }
            $pair = $first[0] | ConvertFrom-Json
            if (($pair.PSObject.Properties.Name -join '|') -cne 'tenant|attempt|runtime|core|generation|park|terminal|commitAt' -or
                ($pair.park.PSObject.Properties.Name -join '|') -cne 'leg|sequence|rawAt' -or
                ($pair.terminal.PSObject.Properties.Name -join '|') -cne 'leg|sequence|rawAt' -or
                $pair.park.leg -cne $pair.terminal.leg) {
                throw 'The station witness returned data outside its sanitized evidence shape.'
            }
            $facts = @($pair.core,$pair.park.leg,[string]$pair.park.sequence,(Get-StationRelayMicros $pair.park.rawAt),
                (Get-StationRelayMicros $pair.commitAt),[string]$pair.terminal.sequence,(Get-StationRelayMicros $pair.terminal.rawAt))
            for ($index=0; $index -lt $facts.Count; $index++) {
                if ($facts[$index] -cne $expected.Groups[$index+1].Value) { throw 'The witness pair diverged from independently observed native events.' }
            }
            Write-Output 'The isolated witness read the same exact native Park and terminal pair twice, across denial of an actual wrong connected UID.'
            if ($backend) {
                Confirm-StationPairDelivery $name $Runtime $nonce $backend $witnessScript $expected
                Set-StationRelayBarrier $name 'delivered' $nonce
                [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PAIR_NATIVE_DRAINED $nonce$" 6)
            }
        } else {
            $unavailable = @'
test ! -e /station-relay/control/station.sock
if reply=$(/station-relay-tools/voicewatch station-witness 2>&1); then exit 1; fi
case "$reply" in *'stat station relay socket: no such file or directory'*) ;; *) exit 1;; esac
printf 'STATION_RELAY_PAIR_UNAVAILABLE\n'
'@
            $result = @(Invoke-StationRelayPodShell $name 'station-witness' ($witnessScript.Replace('__WITNESS__',$unavailable)))
            if (@($result -cmatch '^STATION_RELAY_PAIR_UNAVAILABLE$').Count -ne 1) { throw 'The isolated witness did not prove full-pair unavailability.' }
            Write-Output "The isolated witness received no pair in the $Mode case."
        }
        if (!$coordinator.WaitForExit(3000) -or $coordinator.ExitCode -ne 0 -or
            @(Select-String -LiteralPath $coordinatorLog -Pattern '^--- PASS: TestNativeCallbackStationRelayQualification ' -CaseSensitive).Count -ne 1) {
            throw "Independent native station relay qualification did not pass. See $coordinatorLog."
        }
        Confirm-StationRelayNativePod $Pod
        $channels = @(Invoke-StationRelayPodShell $name 'voice-switch' '/opt/freeswitch/bin/fs_cli -n -x "show channels count" voice-switch')
        if ($channels -cnotcontains '0 total.') { throw 'Station relay qualification left native channels open.' }
        Write-Output "Station relay $Mode evidence is in $coordinatorLog and $relayLog."
    } finally {
        if ($parkActors) { Stop-RecipientAdmissionProvenance $parkActors.Actors }
        foreach ($process in @($coordinator,$relay,$backend.Process)) {
            if ($process -and !$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
        }
        if (Test-Path -LiteralPath $binary) { Remove-Item -LiteralPath $binary }
    }
}
