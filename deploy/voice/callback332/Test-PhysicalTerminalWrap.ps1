function Add-StationPhysicalTerminalWrap($Pod, [string] $Image) {
    $platform = @($Pod.spec.containers | Where-Object name -CEQ 'station-pair-platform')
    $writer = @($Pod.spec.containers | Where-Object name -CEQ 'station-terminal-writer')
    if ($platform.Count -ne 1 -or $writer.Count -ne 1 -or
        @($Pod.spec.volumes | Where-Object name -CEQ 'recipient-park-pins').Count -ne 1) {
        throw 'Terminal-pair evidence requires the original Platform, custody writer and independently pinned recipient.'
    }
    foreach ($suffix in @('audit','plan','tls','source','spool')) {
        $Pod.spec.volumes += @{name="physical-terminal-pair-$suffix";emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    }
    $init = $Pod.spec.initContainers[0]
    foreach ($suffix in @('audit','plan','tls')) {
        $init.volumeMounts += @{name="physical-terminal-pair-$suffix";mountPath="/setup/physical-terminal-pair-$suffix"}
        $platform[0].volumeMounts += @{name="physical-terminal-pair-$suffix";mountPath="/station-physical-terminal-pair-$suffix"}
    }
    $init.command[2] += "`n" + @'
for slot in audit plan tls; do
    dir="/setup/physical-terminal-pair-$slot/input"
    mkdir -m 2750 "$dir"
    test "$(stat -c '%u:%g:%a' "$dir")" = 65532:65532:2750
done
'@
    $writer[0].volumeMounts += @(
        @{name='physical-terminal-pair-audit';mountPath='/station-physical-terminal-pair-audit';readOnly=$true},
        @{name='physical-terminal-pair-source';mountPath='/station-physical-terminal-pair-source'}
    )
    $Pod.spec.containers += @{
        name='station-physical-terminal-pair';image=$Image;imagePullPolicy='Never'
        command=@('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
        securityContext=@{runAsUser=65544;runAsGroup=65532;runAsNonRoot=$true;readOnlyRootFilesystem=$true;
            allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}}
        resources=@{requests=@{cpu='25m';memory='8Mi'};limits=@{cpu='250m';memory='64Mi'}}
        volumeMounts=@(
            @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true},
            @{name='recipient-park-pins';mountPath='/station-recipient-park-pins';readOnly=$true},
            @{name='physical-terminal-pair-plan';mountPath='/station-physical-terminal-pair-plan';readOnly=$true},
            @{name='physical-terminal-pair-tls';mountPath='/station-physical-terminal-pair-tls';readOnly=$true},
            @{name='physical-terminal-pair-source';mountPath='/station-physical-terminal-pair-source';readOnly=$true},
            @{name='physical-terminal-pair-spool';mountPath='/station-physical-terminal-pair-spool'}
        )
    }
}

function Assert-StationPhysicalTerminalWrap($Pod) {
    $actor = @($Pod.spec.containers | Where-Object name -CEQ 'station-physical-terminal-pair')
    $status = @($Pod.status.containerStatuses | Where-Object name -CEQ 'station-physical-terminal-pair')
    $image = $Pod.spec.containers[0].image
    $digest = ($image -split '@')[-1]
    $mounts = 'station-relay-tools,/station-relay-tools,,1|recipient-park-pins,/station-recipient-park-pins,,1|physical-terminal-pair-plan,/station-physical-terminal-pair-plan,,1|physical-terminal-pair-tls,/station-physical-terminal-pair-tls,,1|physical-terminal-pair-source,/station-physical-terminal-pair-source,,1|physical-terminal-pair-spool,/station-physical-terminal-pair-spool,,0'
    if ($actor.Count -ne 1 -or $status.Count -ne 1 -or !$status[0].ready -or $status[0].restartCount -ne 0 -or
        !$status[0].containerID -or $digest -cnotmatch '^sha256:[0-9a-f]{64}$' -or $status[0].imageID -cnotlike "*@$digest" -or
        $actor[0].image -cne $image -or $actor[0].imagePullPolicy -cne 'Never' -or
        ($actor[0].command -join '|') -cne "/bin/sh|-ec|exec sleep $($Pod.spec.activeDeadlineSeconds)" -or $actor[0].args -or
        $actor[0].ports -or $actor[0].env -or $actor[0].envFrom -or $actor[0].volumeDevices -or
        $Pod.spec.securityContext.fsGroup -ne 65532 -or $Pod.spec.automountServiceAccountToken -ne $false -or
        $Pod.spec.shareProcessNamespace -or $Pod.spec.hostNetwork -or $Pod.spec.hostPID -or $Pod.spec.hostIPC -or
        $actor[0].securityContext.runAsUser -ne 65544 -or $actor[0].securityContext.runAsGroup -ne 65532 -or
        !$actor[0].securityContext.runAsNonRoot -or !$actor[0].securityContext.readOnlyRootFilesystem -or
        $actor[0].securityContext.allowPrivilegeEscalation -ne $false -or $actor[0].securityContext.privileged -or
        ($actor[0].securityContext.capabilities.drop -join '|') -cne 'ALL' -or $actor[0].securityContext.capabilities.add -or
        (Get-StationRelayMounts $actor[0]) -cne $mounts) {
        throw 'The terminal-pair reporter escaped its isolated identity or mount boundary.'
    }

    $expected = [ordered]@{
        audit = @('station-relay-init,/setup/physical-terminal-pair-audit,0','station-pair-platform,/station-physical-terminal-pair-audit,0',
            'station-terminal-writer,/station-physical-terminal-pair-audit,1')
        plan = @('station-relay-init,/setup/physical-terminal-pair-plan,0','station-pair-platform,/station-physical-terminal-pair-plan,0',
            'station-physical-terminal-pair,/station-physical-terminal-pair-plan,1')
        tls = @('station-relay-init,/setup/physical-terminal-pair-tls,0','station-pair-platform,/station-physical-terminal-pair-tls,0',
            'station-physical-terminal-pair,/station-physical-terminal-pair-tls,1')
        source = @('station-terminal-writer,/station-physical-terminal-pair-source,0','station-physical-terminal-pair,/station-physical-terminal-pair-source,1')
        spool = @('station-physical-terminal-pair,/station-physical-terminal-pair-spool,0')
    }
    $containers = @($Pod.spec.initContainers) + @($Pod.spec.containers)
    foreach ($suffix in $expected.Keys) {
        $volumeName = "physical-terminal-pair-$suffix"
        $volume = @($Pod.spec.volumes | Where-Object name -CEQ $volumeName)
        if ($volume.Count -ne 1 -or $volume[0].emptyDir.medium -cne 'Memory' -or $volume[0].emptyDir.sizeLimit -cne '1Mi') {
            throw "Terminal-pair $suffix must have an isolated bounded memory volume."
        }
        $users = @(
            foreach ($container in $containers) {
                foreach ($mount in @($container.volumeMounts | Where-Object name -CEQ $volumeName)) {
                    if ($mount.subPath -or $mount.subPathExpr -or $mount.mountPropagation) {
                        throw "Terminal-pair $suffix was mounted with an unexpected path or propagation."
                    }
                    '{0},{1},{2}' -f $container.name,$mount.mountPath,[int][bool]$mount.readOnly
                }
            }
        )
        if (($users | Sort-Object) -join '|' -cne (($expected[$suffix] | Sort-Object) -join '|')) {
            throw "Terminal-pair $suffix was mounted outside its authorized processes."
        }
    }
}

function Get-StationPhysicalTerminalWrapScript([string] $VoicewatchSHA, [switch] $Replay) {
    if ($VoicewatchSHA -cnotmatch '^[0-9a-f]{64}$') { throw 'Invalid terminal-pair reporter executable digest.' }
    $action = if ($Replay) { 'station-witness-terminal-pair-replay' } else { 'station-witness-terminal-pair-submit' }
    $script = @'
set -eu
test "$(id -u):$(id -g)" = 65544:65532
for path in /voice-runtime /station-relay-input /station-executor /station-physical-end-native \
    /station-physical-terminal-pair-audit /station-physical-bridge-native /station-recipient-admission-auth \
    /station-pair-db-auth /station-db-auth /station-browser-adapter-tls /station-sip-plan /station-handoff \
    /var/run/secrets/kubernetes.io/serviceaccount/token; do
    test ! -e "$path"
done
for path in /station-relay-tools /station-recipient-park-pins /station-physical-terminal-pair-plan \
    /station-physical-terminal-pair-tls /station-physical-terminal-pair-source; do
    awk -v path="$path" '$5 == path && $6 ~ /^ro(,|$)/ {found=1} END {exit !found}' /proc/self/mountinfo
done
awk '$5 == "/station-physical-terminal-pair-spool" && $6 ~ /^rw(,|$)/ {found=1} END {exit !found}' /proc/self/mountinfo
test "$(stat -c '%u:%g' /station-physical-terminal-pair-spool)" = 0:65532
test -g /station-physical-terminal-pair-spool
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
attempt=0
until test -s /station-physical-terminal-pair-plan/input/scope.json && \
    test -s /station-physical-terminal-pair-tls/input/tls.key && \
    test -s /station-physical-terminal-pair-tls/input/tls.crt && \
    test -s /station-physical-terminal-pair-tls/input/ca.crt && \
    test -s /station-recipient-park-pins/input/public-key; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 900
    sleep 0.025
done
exec /station-relay-tools/voicewatch __ACTION__
'@
    return $script.Replace('__SHA__',$VoicewatchSHA).Replace('__ACTION__',$action)
}

function Start-StationPhysicalTerminalWrap([string] $Name, [string] $Runtime, [string] $VoicewatchSHA) {
    $log = Join-Path $Runtime "$Name-callback-physical-terminal-pair.log"
    $replayLog = Join-Path $Runtime "$Name-callback-physical-terminal-pair-replay.log"
    $process = Start-StationRelayExec $Name 'station-physical-terminal-pair' (Get-StationPhysicalTerminalWrapScript $VoicewatchSHA) $log
    return @{Process=$process;Log=$log;Replay=$null;ReplayLog=$replayLog;VoicewatchSHA=$VoicewatchSHA}
}

function Confirm-StationPhysicalTerminalWriterFault([string] $Name, $Custody, [string] $Attempt,
        $NativeA, $NativeB, [string] $CoordinatorSHA) {
    $ordinal = if ($CallbackStationPhysicalWrap -ceq 'partial') { 1 } else { 2 }
    $hold = Wait-StationRelayMarker $Custody.Writer $Custody.WriterLog "^STATION_PHYSICAL_TERMINAL_V6_PRE_ACK $Attempt $ordinal (station|recipient)_terminal ([1-9][0-9]*) ([0-9a-f]{64})$" 5
    Invoke-StationCustodyWriterProbe $Name $Custody $CoordinatorSHA 'physical-terminal-v6-fault' -Signal
    if (Select-String -LiteralPath $Custody.WriterLog -Pattern '^STATION_PHYSICAL_TERMINAL_V6_SEALED ' -Quiet) {
        throw 'The killed writer published its terminal pair before the last acknowledgment.'
    }
    $readOnly = @'
set -eu
test "$(sha256sum /station-relay-tools/terminal-custody-qa | cut -d ' ' -f 1)" = __SHA__
export V2_CALLBACK_PHYSICAL_TERMINAL_V6_PIN="$(cat /station-recipient-park-pins/input/public-key)"
export V2_CALLBACK_PHYSICAL_TERMINAL_V6_INSPECT_ATTEMPT=__ATTEMPT__
exec /station-relay-tools/terminal-custody-qa -test.run '^TestStationTerminalCustodyV6Inspect$' -test.v -test.timeout 4s
'@
    $command = $readOnly.Replace('__SHA__',$CoordinatorSHA).Replace('__ATTEMPT__',$Attempt)
    $first = @(@(Invoke-StationRelayPodShell $Name 'station-terminal-inspect' $command) -cmatch '^STATION_PHYSICAL_TERMINAL_V6_INSPECT ')
    $second = @(@(Invoke-StationRelayPodShell $Name 'station-terminal-inspect' $command) -cmatch '^STATION_PHYSICAL_TERMINAL_V6_INSPECT ')
    if ($first.Count -ne 1 -or $second.Count -ne 1 -or $first[0] -cne $second[0]) {
        throw 'The original V6 journal changed between independent read-only inspections.'
    }
    $snapshot = ($first[0] -creplace '^STATION_PHYSICAL_TERMINAL_V6_INSPECT ', '') | ConvertFrom-Json
    $stations = @($snapshot.station,$snapshot.recipient | Where-Object { $_ })
    $legacy = @($snapshot.v5Station,$snapshot.v5Recipient | Where-Object { $_ })
    $slot = $snapshot.($hold.Groups[1].Value)
    $slotDigest = $snapshot.($hold.Groups[1].Value + 'Digest')
    if ($snapshot.attempt -cne $Attempt -or $snapshot.core -cne $NativeA.Groups[1].Value -or
        $snapshot.v5ProofDigest -cne $Custody.ProofDigest -or $snapshot.v5GrantDigest -cne $Custody.GrantDigest -or
        $stations.Count -ne $ordinal -or $legacy.Count -ne ($ordinal - 1) -or
        [string]$slot.sequence -cne $hold.Groups[2].Value -or $slotDigest -cne $hold.Groups[3].Value) {
        throw 'The killed writer retained an unexpected scope or number of terminal receipts.'
    }
    if (($snapshot.station -and ($snapshot.station.leg -cne $NativeA.Groups[2].Value -or
            [string]$snapshot.station.sequence -cne $NativeA.Groups[6].Value -or
            (Get-StationRelayMicros $snapshot.station.rawAt) -cne $NativeA.Groups[7].Value)) -or
        ($snapshot.recipient -and ($snapshot.recipient.leg -cne $Custody.Grant.recipient -or
            [string]$snapshot.recipient.sequence -cne $NativeB.Groups[1].Value -or
            (Get-StationRelayMicros $snapshot.recipient.rawAt) -cne $NativeB.Groups[2].Value))) {
        throw 'A saved V6 terminal differed from the independently observed original native event.'
    }
    Invoke-StationRelayPodShell $Name 'station-physical-terminal-pair' 'test ! -e /station-physical-terminal-pair-source/input/terminal-custody-v6.json && test ! -e /station-physical-terminal-pair-spool/store/pair.json' | Out-Null
    Write-Output "The killed writer preserved $ordinal exact V6 slots without publishing the terminal pair."
}

function Confirm-StationPhysicalTerminalWriterHeld([string] $Name, $Actors, $Backend, [string] $Nonce, [string] $Attempt) {
    [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_WRAP_HELD $Nonce $Attempt$" 6)
    [void](Wait-StationRelayMarker $Actors.Process $Actors.Log "^STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_WAITING $Attempt$" 6)
    if (!$Actors.Process.WaitForExit(50000)) { throw 'The original terminal reporter outlived its capture window.' }
    Assert-StationRelayRejected $Actors.Process $Actors.Log 'original physical terminal pair was not sealed in its capture window'
    $replayBody = Get-StationPhysicalTerminalWrapScript $Actors.VoicewatchSHA -Replay
    $replay = Start-StationRelayExec $Name 'station-physical-terminal-pair' $replayBody $Actors.ReplayLog
    $Actors.Replay = $replay
    Assert-StationRelayRejected $replay $Actors.ReplayLog 'physical terminal pair replay lacks its completed original spool'
    Write-Output 'The incomplete terminal custody kept capacity held and supplied no replayable receipt.'
}

function Confirm-StationPhysicalTerminalWrap([string] $Name, $Actors, $Backend, [string] $Nonce, [string] $Attempt,
        [ValidateSet('live','loss')][string] $Mode) {
    $uuid = '^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
    if ($Nonce -cnotmatch $uuid -or $Attempt -cnotmatch $uuid) { throw 'Invalid terminal-pair fixture scope.' }
    [void](Wait-StationRelayMarker $Actors.Process $Actors.Log "^STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_WAITING $Attempt$" 7)
    $synced = Wait-StationRelayMarker $Actors.Process $Actors.Log "^STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_SYNCED $Attempt ([0-9a-f]{64})$" 8
    $digest = $synced.Groups[1].Value

    $process = $Actors.Process
    $log = $Actors.Log
    $outcome = 'stored'
    if ($Mode -ceq 'loss') {
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_TERMINAL_PAIR_ACK_DROPPED $Nonce $Attempt $digest$" 5)
        Assert-StationRelayRejected $process $log 'physical terminal pair did not receive its exact durable acknowledgement'
        if (Select-String -LiteralPath $log -Pattern '^(?:STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_ACK |\{)' -CaseSensitive -Quiet) {
            throw 'The first terminal-pair submission received acknowledgment bytes in the TLS loss case.'
        }
        $outcome = 'replayed'
        $log = $Actors.ReplayLog
        $process = Start-StationRelayExec $Name 'station-physical-terminal-pair' `
            (Get-StationPhysicalTerminalWrapScript $Actors.VoicewatchSHA -Replay) $log
        $Actors.Replay = $process
    }
    [void](Wait-StationRelayMarker $process $log "^STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_ACK $Attempt $outcome $digest$" 6)
    if (!$process.WaitForExit(4000) -or $process.ExitCode -ne 0) { throw "The terminal-pair reporter did not finish. See $log." }
    $json = @(Get-Content -LiteralPath $log | Where-Object { $_ -cmatch '^\{' })
    $ackPattern = '^\{"outcome":"' + $outcome + '","digest":"' + $digest + '","recordedAt":"([^"]+)"\}$'
    if ($json.Count -ne 1 -or $json[0] -cnotmatch $ackPattern -or !(Get-StationRelayMicros $Matches[1])) {
        throw 'The terminal-pair acknowledgment did not preserve the original durable evidence digest.'
    }
    if ($Mode -ceq 'loss') {
        if (Select-String -LiteralPath $log -Pattern '^STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_(WAITING|SYNCED) ' -CaseSensitive -Quiet) {
            throw 'The terminal reporter replay unexpectedly started another source capture.'
        }
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_TERMINAL_PAIR_REPLAYED $Nonce $Attempt $digest$" 5)
    }
    $wrap = Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_WRAP_VERIFIED $Nonce $Attempt ([1-9][0-9]*)$" 5
    return @{Digest=$digest;WrapRevision=[long]$wrap.Groups[1].Value}
}
