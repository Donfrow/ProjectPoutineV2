function Add-StationPhysicalPickup($Pod, [string] $Image) {
    foreach ($suffix in @('audit','native-tls','station-tls','recipient-tls','native-handoff')) {
        $Pod.spec.volumes += @{name="physical-pickup-$suffix";emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
        $Pod.spec.initContainers[0].volumeMounts += @{name="physical-pickup-$suffix";mountPath="/setup/physical-pickup-$suffix"}
    }
    $Pod.spec.volumes += @{name='physical-bridge-grant-audit';emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    $Pod.spec.initContainers[0].volumeMounts += @{name='physical-bridge-grant-audit';mountPath='/setup/physical-bridge-grant-audit'}
    $Pod.spec.initContainers[0].command[2] += "`n" + @'
for slot in audit native-tls station-tls recipient-tls; do
    mkdir -m 2750 "/setup/physical-pickup-$slot/input"
done
mkdir -m 2750 /setup/physical-pickup-native-handoff/private
mkdir -m 2750 /setup/physical-pickup-native-handoff/private/control
mkdir -m 2770 /setup/physical-bridge-grant-audit/input
test "$(stat -c '%u:%g:%a' /setup/physical-bridge-grant-audit/input)" = 65532:65532:2770
'@
    $platform = $Pod.spec.containers | Where-Object name -CEQ 'station-pair-platform'
    foreach ($suffix in @('audit','native-tls','station-tls','recipient-tls')) {
        $platform.volumeMounts += @{name="physical-pickup-$suffix";mountPath="/station-physical-pickup-$suffix"}
    }
    $relay = $Pod.spec.containers | Where-Object name -CEQ 'station-relay'
    $relay.volumeMounts += @(
        @{name='physical-pickup-native-handoff';mountPath='/station-physical-pickup-native-handoff';subPath='private'},
        @{name='physical-bridge-grant-audit';mountPath='/station-physical-bridge-grant-audit';readOnly=$true}
    )
    $bridge = $Pod.spec.containers | Where-Object name -CEQ 'station-physical-bridge'
    $bridge.volumeMounts += @{name='physical-bridge-grant-audit';mountPath='/station-physical-bridge-grant-audit'}
    $station = $Pod.spec.containers | Where-Object name -CEQ 'station-sip'
    $recipient = $Pod.spec.containers | Where-Object name -CEQ 'station-recipient-reader'
    $audit = @{name='physical-pickup-audit';mountPath='/station-physical-pickup-audit';readOnly=$true}
    $station.volumeMounts += @($audit,@{name='physical-pickup-station-tls';mountPath='/station-physical-pickup-media-tls';readOnly=$true})
    $recipient.volumeMounts += @($audit,@{name='physical-pickup-recipient-tls';mountPath='/station-physical-pickup-media-tls';readOnly=$true})
    $Pod.spec.containers += @{
        name='station-physical-pickup-native';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec','exec sleep 135')
        securityContext=@{runAsUser=65542;runAsGroup=65532;runAsNonRoot=$true;readOnlyRootFilesystem=$true;
            allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}}
        resources=@{requests=@{cpu='25m';memory='8Mi'};limits=@{cpu='250m';memory='64Mi'}}
        volumeMounts=@(
            @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true},
            @{name='physical-bridge-grant-audit';mountPath='/station-physical-bridge-grant-audit';readOnly=$true},
            @{name='physical-pickup-native-tls';mountPath='/station-physical-pickup-native-tls';readOnly=$true},
            @{name='physical-pickup-native-handoff';mountPath='/station-physical-pickup-native-handoff';subPath='private';readOnly=$true}
        )
    }
}

function Assert-StationPhysicalPickup($Pod) {
    $actor = @($Pod.spec.containers | Where-Object name -CEQ 'station-physical-pickup-native')
    $status = @($Pod.status.containerStatuses | Where-Object name -CEQ 'station-physical-pickup-native')
    $digest = ($Pod.spec.containers[0].image -split '@')[-1]
    $mounts = 'station-relay-tools,/station-relay-tools,,1|physical-bridge-grant-audit,/station-physical-bridge-grant-audit,,1|physical-pickup-native-tls,/station-physical-pickup-native-tls,,1|physical-pickup-native-handoff,/station-physical-pickup-native-handoff,private,1'
    if ($actor.Count -ne 1 -or $status.Count -ne 1 -or !$status[0].ready -or $status[0].restartCount -ne 0 -or
        $status[0].imageID -cnotlike "*@$digest" -or $actor[0].imagePullPolicy -cne 'Never' -or $actor[0].ports -or $actor[0].env -or
        $actor[0].securityContext.runAsUser -ne 65542 -or $actor[0].securityContext.runAsGroup -ne 65532 -or
        !$actor[0].securityContext.runAsNonRoot -or !$actor[0].securityContext.readOnlyRootFilesystem -or
        $actor[0].securityContext.allowPrivilegeEscalation -ne $false -or $actor[0].securityContext.capabilities.drop -cnotcontains 'ALL' -or
        (Get-StationRelayMounts $actor[0]) -cne $mounts) {
        throw 'The native pickup reporter escaped its isolated identity or credential boundary.'
    }
    $audit = @($Pod.spec.volumes | Where-Object name -CEQ 'physical-bridge-grant-audit')
    $access = @(foreach ($container in $Pod.spec.containers) {
        foreach ($mount in ($container.volumeMounts | Where-Object name -CEQ 'physical-bridge-grant-audit')) {
            '{0},{1},{2},{3}' -f $container.name,$mount.mountPath,$mount.subPath,[int][bool]$mount.readOnly
        }
    })
    $expectedAccess = @(
        'station-physical-bridge,/station-physical-bridge-grant-audit,,0',
        'station-physical-pickup-native,/station-physical-bridge-grant-audit,,1',
        'station-relay,/station-physical-bridge-grant-audit,,1'
    )
    if ($audit.Count -ne 1 -or $audit[0].emptyDir.medium -cne 'Memory' -or $audit[0].emptyDir.sizeLimit -cne '1Mi' -or
        (($access | Sort-Object) -join '|') -cne ($expectedAccess -join '|')) {
        throw 'The committed Bridge grant must have one writer and two read-only consumers.'
    }
}

function Get-StationPhysicalPickupReporterScript([string] $VoicewatchSHA) {
    $script = @'
set -eu
test "$(id -u):$(id -g)" = 65542:65532
test ! -e /voice-runtime && test ! -e /station-relay-input && test ! -e /station-physical-bridge-native
test ! -e /station-physical-bridge-audit
test ! -e /station-pair-db-auth && test ! -e /station-physical-pickup-media-tls
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
awk '$5 == "/station-physical-bridge-grant-audit" && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
attempt=0
until test -s /station-physical-pickup-native-tls/input/source-id && test -s /station-physical-pickup-native-tls/input/tls.key; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 900
    sleep 0.025
done
exec /station-relay-tools/voicewatch station-witness-physical-pickup-native
'@
    return $script.Replace('__SHA__',$VoicewatchSHA)
}

function Confirm-StationPhysicalPickupReporter($Reporter, [string] $ReporterLog, [string] $Attempt) {
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    $native = Wait-StationRelayMarker $Reporter $ReporterLog "^STATION_PHYSICAL_PICKUP_NATIVE_EVIDENCE_STORED $Attempt ($uuid) [0-9a-f]{64}$" 5
    if (!$Reporter.WaitForExit(3500) -or $Reporter.ExitCode -ne 0) {
        throw "The native Pickup worker did not exit successfully. See $ReporterLog."
    }
    return $native.Groups[1].Value
}

function Confirm-StationPhysicalPickup($Reporter, [string] $ReporterLog, $Backend, $Chrome,
        [string] $BrowserLog, [string] $Nonce, [string] $Attempt) {
    $grant = Confirm-StationPhysicalPickupReporter $Reporter $ReporterLog $Attempt
    [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PICKUP_NATIVE_COMMITTED $Nonce $Attempt $grant$" 5)
    [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PICKUP_MEDIA_COMMITTED $Nonce $Attempt recipient_media$" 5)
    if ($CallbackStationPhysicalPickup -ceq 'one-way') {
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PICKUP_HELD $Nonce $Attempt $grant$" 5)
        [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_PHYSICAL_PICKUP_ONE_WAY $Attempt$" 5)
        Write-Output 'Actual one-way media kept the original callback held without pickup.'
        return
    }
    [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PICKUP_MEDIA_COMMITTED $Nonce $Attempt station_media$" 5)
    [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PICKUP_COMMITTED $Nonce $Attempt $grant$" 5)
    if ($CallbackStationPhysicalPickup -ceq 'loss') {
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PICKUP_ACK_DROPPED $Nonce $Attempt $grant$" 5)
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PICKUP_REPLAY_VERIFIED $Nonce $Attempt $grant$" 5)
    }
    [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_PHYSICAL_PICKUP $Attempt$" 5)
    Write-Output 'The original signed-in Agent reached Connected while reciprocal PCMU continued on the original pair.'
}
