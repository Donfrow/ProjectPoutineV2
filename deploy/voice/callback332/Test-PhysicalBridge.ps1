function Add-StationPhysicalBridge($Pod, [string] $Image) {
    foreach ($suffix in @('plan','tls','native','handoff','spool','audit')) {
        $Pod.spec.volumes += @{name="physical-bridge-$suffix";emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    }
    $init = $Pod.spec.initContainers[0]
    foreach ($suffix in @('plan','tls','native','audit')) {
        $init.volumeMounts += @{name="physical-bridge-$suffix";mountPath="/setup/physical-bridge-$suffix"}
    }
    $init.command[2] += "`n" + @'
for slot in plan tls native audit; do
    mkdir -m 2750 "/setup/physical-bridge-$slot/input"
done
'@
    $platform = $Pod.spec.containers | Where-Object name -CEQ 'station-pair-platform'
    $platform.volumeMounts += @(
        @{name='physical-bridge-plan';mountPath='/station-physical-bridge-plan'},
        @{name='physical-bridge-tls';mountPath='/station-physical-bridge-tls'},
        @{name='physical-bridge-audit';mountPath='/station-physical-bridge-audit'}
    )
    $Pod.spec.containers[0].volumeMounts += @(
        @{name='physical-bridge-native';mountPath='/station-physical-bridge-native'},
        @{name='physical-bridge-audit';mountPath='/station-physical-bridge-audit';readOnly=$true}
    )
    if (!$CallbackStationPhysicalPickup) {
        $relay = $Pod.spec.containers | Where-Object name -CEQ 'station-relay'
        $relay.volumeMounts += @{name='physical-bridge-audit';mountPath='/station-physical-bridge-audit';readOnly=$true}
    }
    $reporter = $Pod.spec.containers | Where-Object name -CEQ 'station-park-proof-reporter'
    $reporter.volumeMounts += @(
        @{name='physical-bridge-plan';mountPath='/station-physical-bridge-plan';readOnly=$true},
        @{name='physical-bridge-handoff';mountPath='/station-physical-bridge-handoff'}
    )
    Add-StationPhysicalBridgeBroker $Pod $Image
}

function Add-StationPhysicalBridgeBroker($Pod, [string] $Image) {
    $Pod.spec.containers += @{
        name='station-physical-bridge';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec','exec sleep 135')
        securityContext=@{runAsUser=65541;runAsGroup=65532;runAsNonRoot=$true;readOnlyRootFilesystem=$true;
            allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}}
        resources=@{requests=@{cpu='25m';memory='8Mi'};limits=@{cpu='250m';memory='64Mi'}}
        volumeMounts=@(
            @{name='recipient-admission-tools';mountPath='/station-recipient-admission-tools';readOnly=$true},
            @{name='physical-bridge-plan';mountPath='/station-physical-bridge-plan';readOnly=$true},
            @{name='physical-bridge-tls';mountPath='/station-physical-bridge-tls';readOnly=$true},
            @{name='physical-bridge-native';mountPath='/station-physical-bridge-native';readOnly=$true},
            @{name='physical-bridge-handoff';mountPath='/station-physical-bridge-handoff';readOnly=$true},
            @{name='physical-bridge-spool';mountPath='/station-physical-bridge-spool'}
        )
    }
}

function Assert-StationPhysicalBridge($Pod) {
    $actor = @($Pod.spec.containers | Where-Object name -CEQ 'station-physical-bridge')
    $status = @($Pod.status.containerStatuses | Where-Object name -CEQ 'station-physical-bridge')
    $digest = ($Pod.spec.containers[0].image -split '@')[-1]
    $mounts = 'recipient-admission-tools,/station-recipient-admission-tools,,1|physical-bridge-plan,/station-physical-bridge-plan,,1|physical-bridge-tls,/station-physical-bridge-tls,,1|physical-bridge-native,/station-physical-bridge-native,,1|physical-bridge-handoff,/station-physical-bridge-handoff,,1|physical-bridge-spool,/station-physical-bridge-spool,,0'
    if ($CallbackStationPhysicalPickup) { $mounts += '|physical-bridge-grant-audit,/station-physical-bridge-grant-audit,,0' }
    if ($actor.Count -ne 1 -or $status.Count -ne 1 -or !$status[0].ready -or $status[0].restartCount -ne 0 -or
        $status[0].imageID -cnotlike "*@$digest" -or $actor[0].imagePullPolicy -cne 'Never' -or $actor[0].ports -or $actor[0].env -or
        $actor[0].securityContext.runAsUser -ne 65541 -or $actor[0].securityContext.runAsGroup -ne 65532 -or
        !$actor[0].securityContext.runAsNonRoot -or !$actor[0].securityContext.readOnlyRootFilesystem -or
        $actor[0].securityContext.allowPrivilegeEscalation -ne $false -or $actor[0].securityContext.capabilities.drop -cnotcontains 'ALL' -or
        (Get-StationRelayMounts $actor[0]) -cne $mounts) {
        throw 'The physical bridge broker escaped its isolated identity or credential boundary.'
    }
}

function Install-StationPhysicalBridgeNativeCredentials([string] $Name) {
    Invoke-StationRelayPodShell $Name 'voice-switch' @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
install -m 0440 /voice-runtime/station-bridge-key /station-physical-bridge-native/input/bridge-key
install -m 0440 /voice-runtime/transfer-qa-credential /station-physical-bridge-native/input/esl-password
'@ | Out-Null
}

function Get-StationPhysicalBridgeScript([string] $VoicewatchSHA, [string] $CoordinatorSHA) {
    $script = @'
set -eu
test "$(id -u):$(id -g)" = 65541:65532
test ! -e /voice-runtime && test ! -e /station-relay-input && test ! -e /station-recipient-admission-auth
test ! -e /station-pair-db-auth && test ! -e /station-recipient-park-proof-spool
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-recipient-admission-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
attempt=0
until test -s /station-physical-bridge-plan/input/scope.json && test -s /station-physical-bridge-tls/input/tls.key; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 900
    sleep 0.025
done
__EXECUTE__
'@
    $execute = if ($CallbackStationPhysicalBridge -ceq 'native-ack-loss') {
        @'
test "$(sha256sum /station-recipient-admission-tools/physical-bridge-reply-qa | cut -d ' ' -f 1)" = __DRIVER_SUM__
export V2_CALLBACK_PHYSICAL_BRIDGE_NATIVE_REPLY_LOSS_QA=1
exec /station-recipient-admission-tools/physical-bridge-reply-qa -test.v -test.run '^TestStationPhysicalBridgeNativeReplyLoss$' -test.timeout 30s
'@.Replace('__DRIVER_SUM__',$CoordinatorSHA)
    } else {
        'exec /station-recipient-admission-tools/voicewatch station-physical-bridge-grant'
    }
    return $script.Replace('__SHA__',$VoicewatchSHA).Replace('__EXECUTE__',$execute)
}

function Confirm-StationPhysicalBridge([string] $Name, $Broker, [string] $BrokerLog, $Backend, $Coordinator,
        [string] $CoordinatorLog, $Chrome, [string] $BrowserLog, $RecipientActors, $Custody, [string] $Nonce, [string] $Attempt) {
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    $reader = $RecipientActors.Actors | Where-Object Container -CEQ 'station-recipient-reader'
    if (!$reader) { throw 'Physical bridge qualification lacks the exact SIP recipient reader.' }
    [void](Wait-StationRelayMarker $Broker $BrokerLog "^STATION_PHYSICAL_BRIDGE_GRANT_REQUEST_DURABLE $Attempt [0-9a-f]{64}$" 4)
    $stored = Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_BRIDGE_GRANT_COMMITTED $Nonce $Attempt ($uuid)$" 4
    $grant = $stored.Groups[1].Value
    if ($CallbackStationPhysicalBridge -ceq 'grant-loss') {
        if (!$Broker.WaitForExit(4000) -or $Broker.ExitCode -eq 0 -or
            (Select-String -LiteralPath $BrokerLog -Pattern '^STATION_PHYSICAL_BRIDGE_QUEUED ' -Quiet)) {
            throw 'Losing the physical bridge grant did not prevent native execution.'
        }
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_BRIDGE_GRANT_ACK_DROPPED $Nonce $Attempt $grant$" 4)
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_BRIDGE_GRANT_REPLAY_VERIFIED $Nonce $Attempt $grant$" 4)
        Invoke-StationRelayPodShell $Name 'station-physical-bridge' 'test ! -e /station-physical-bridge-spool/store/.native-spent' | Out-Null
    } elseif ($CallbackStationPhysicalBridge -ceq 'native-ack-loss') {
        [void](Wait-StationRelayMarker $Broker $BrokerLog "^STATION_PHYSICAL_BRIDGE_NATIVE_REPLY_LOST $Attempt $grant$" 4)
        Assert-StationExecutorExit $Broker $BrokerLog 'TestStationPhysicalBridgeNativeReplyLoss'
        if (Select-String -LiteralPath $BrokerLog -Pattern '^STATION_PHYSICAL_BRIDGE_QUEUED ' -Quiet) {
            throw 'The broker received an unexpected native acknowledgment.'
        }
    } else {
        [void](Wait-StationRelayMarker $Broker $BrokerLog "^STATION_PHYSICAL_BRIDGE_QUEUED $Attempt $grant$" 4)
        if (!$Broker.WaitForExit(3000) -or $Broker.ExitCode -ne 0) { throw 'The exact bridge broker did not finish its sole native command.' }
    }
    if ($CallbackStationPhysicalBridge -cin @('live','native-ack-loss')) {
        $commit = Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_BRIDGE_NATIVE_VERIFIED $Nonce $Attempt $grant ([1-9][0-9]*) ([1-9][0-9]*)$" 5
        $bridge = $commit.Groups[1].Value + ' ' + $commit.Groups[2].Value
        [void](Wait-StationRelayMarker $Custody.Relay $Custody.RelayLog "^STATION_PHYSICAL_BRIDGE_RELAY_VERIFIED $Attempt $grant $bridge$" 5)
        if (!$CallbackStationPhysicalPickup) {
            [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_PHYSICAL_RECIPROCAL $Attempt$" 5)
        }
        [void](Wait-StationRelayMarker $reader.Process $reader.Log "^STATION_PHYSICAL_RECIPIENT_RECIPROCAL $Attempt 12$" 5)
        if (!$CallbackStationPhysicalPickup) { Write-Output 'The original signed-in Chrome peer and the original SIP recipient received reciprocal PCMU.' }
        return
    }
    $denial = switch -CaseSensitive ($CallbackStationPhysicalBridge) {
        'grant-loss' { 'loss' }
        'expiry' { 'hold' }
        'revoke' { 'revoke' }
    }
    [void](Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_BRIDGE_NATIVE_DENIED $Nonce $Attempt $grant $denial$" 5)
    if (Select-String -LiteralPath $reader.Log -Pattern '^STATION_PHYSICAL_RECIPIENT_RECIPROCAL ' -Quiet) {
        throw 'A denied bridge delivered reciprocal media to the original recipient.'
    }
}
