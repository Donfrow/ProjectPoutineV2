function Add-StationPhysicalCustodyMounts($Pod, [string] $Image) {
    foreach ($name in @('station-terminal-plan','station-terminal-control','station-terminal-report','station-custody-proof')) {
        $Pod.spec.volumes += @{name=$name;emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    }
    $Pod.spec.volumes += @{name='station-terminal-custody';emptyDir=@{sizeLimit='2Mi'}}
    $init = $Pod.spec.initContainers[0]
    $init.volumeMounts += @(
        @{name='station-terminal-plan';mountPath='/setup/terminal-plan'},
        @{name='station-terminal-report';mountPath='/setup/terminal-report'},
        @{name='station-custody-proof';mountPath='/setup/custody-proof'}
    )
    $init.command[2] += "`n" + @'
mkdir /setup/terminal-plan/private /setup/terminal-report/private /setup/custody-proof/private
mkdir /setup/terminal-report/private/control
chmod 2750 /setup/terminal-plan/private /setup/terminal-report/private /setup/terminal-report/private/control /setup/custody-proof/private
test "$(stat -c '%u:%g:%a' /setup/terminal-plan/private /setup/terminal-report/private /setup/terminal-report/private/control /setup/custody-proof/private | sort -u)" = 65532:65532:2750
'@
    $writerSecurity = $Pod.spec.containers[2].securityContext
    $witnessSecurity = $writerSecurity.Clone()
    $witnessSecurity.runAsUser = 65536
    $witnessSecurity.runAsGroup = 65536
    $resources = $Pod.spec.containers[2].resources
    $Pod.spec.initContainers += @{
        name='station-terminal-init';image=$Image;imagePullPolicy='Never';securityContext=$writerSecurity;resources=$resources
        command=@('/bin/sh','-ec',@'
set -eu
test "$(id -u):$(id -g)" = 65533:65533
mkdir /setup/terminal-control/private /setup/terminal-custody/private
chmod 2750 /setup/terminal-control/private
chmod 00700 /setup/terminal-custody/private
test "$(stat -c '%u:%g:%a' /setup/terminal-control/private)" = 65533:65532:2750
test "$(stat -c '%u:%a' /setup/terminal-custody/private)" = 65533:700
'@)
        volumeMounts=@(@{name='station-terminal-control';mountPath='/setup/terminal-control'},@{name='station-terminal-custody';mountPath='/setup/terminal-custody'})
    }
    $planRO = @{name='station-terminal-plan';mountPath='/station-terminal-plan';subPath='private';readOnly=$true}
    $toolsRO = @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true}
    $Pod.spec.containers[1].volumeMounts += @(
        $planRO,
        @{name='station-terminal-control';mountPath='/station-terminal-control';subPath='private';readOnly=$true},
        @{name='station-terminal-report';mountPath='/station-terminal-report';subPath='private'}
    )
    $Pod.spec.containers[3].volumeMounts += @(
        @{name='station-terminal-plan';mountPath='/station-terminal-plan';subPath='private'},
        @{name='station-custody-proof';mountPath='/station-custody-proof';subPath='private'}
    )
    $sleep = @('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
    $Pod.spec.containers += @(
        @{
            name='station-terminal-writer';image=$Image;imagePullPolicy='Never';command=$sleep;securityContext=$writerSecurity;resources=$resources
            volumeMounts=@($toolsRO,$planRO,
                @{name='station-terminal-control';mountPath='/station-terminal-control';subPath='private'},
                @{name='station-terminal-custody';mountPath='/station-terminal-custody';subPath='private'})
        },@{
            name='station-terminal-proof';image=$Image;imagePullPolicy='Never';command=$sleep;securityContext=$witnessSecurity;resources=$resources
            volumeMounts=@($toolsRO,$planRO,
                @{name='station-terminal-report';mountPath='/station-terminal-report';subPath='private';readOnly=$true},
                @{name='station-custody-proof';mountPath='/station-custody-proof';subPath='private';readOnly=$true})
        },@{
            name='station-terminal-inspect';image=$Image;imagePullPolicy='Never';command=$sleep;securityContext=$writerSecurity;resources=$resources
            volumeMounts=@($toolsRO,@{name='station-terminal-custody';mountPath='/station-terminal-custody';subPath='private';readOnly=$true})
        }
    )
}

function Add-StationPhysicalTransferMounts($Pod, [string] $Image) {
    foreach ($name in @('station-custody-transfer-ready','station-custody-transfer-secret','station-custody-transfer')) {
        $Pod.spec.volumes += @{name=$name;emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    }
    $init = $Pod.spec.initContainers[0]
    $init.volumeMounts += @(
        @{name='station-custody-transfer-ready';mountPath='/setup/transfer-ready'},
        @{name='station-custody-transfer-secret';mountPath='/setup/transfer-secret'},
        @{name='station-custody-transfer';mountPath='/setup/physical-transfer'}
    )
    $init.command[2] += "`n" + @'
mkdir /setup/transfer-ready/private /setup/transfer-secret/private /setup/physical-transfer/private
mkdir /setup/transfer-ready/private/control
chmod 2750 /setup/transfer-ready/private /setup/transfer-ready/private/control /setup/transfer-secret/private /setup/physical-transfer/private
test "$(stat -c '%u:%g:%a' /setup/transfer-ready/private /setup/transfer-ready/private/control /setup/transfer-secret/private /setup/physical-transfer/private | sort -u)" = 65532:65532:2750
'@
    $Pod.spec.containers[1].volumeMounts += @(
        @{name='station-custody-transfer-ready';mountPath='/station-custody-transfer-ready';subPath='private'},
        @{name='station-custody-transfer-secret';mountPath='/station-custody-transfer-secret';subPath='private';readOnly=$true}
    )
    $Pod.spec.containers[3].volumeMounts += @(
        @{name='station-custody-transfer-secret';mountPath='/station-custody-transfer-secret';subPath='private'},
        @{name='station-custody-transfer';mountPath='/station-custody-transfer';subPath='private'}
    )
    $security = $Pod.spec.containers[8].securityContext.Clone()
    $security.runAsUser = 65537
    $security.runAsGroup = 65537
    $Pod.spec.containers += @{
        name='station-physical-transfer';image=$Image;imagePullPolicy='Never';securityContext=$security;resources=$Pod.spec.containers[8].resources
        command=@('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
        volumeMounts=@(
            @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true},
            @{name='station-custody-transfer';mountPath='/station-custody-transfer';subPath='private';readOnly=$true},
            @{name='station-custody-transfer-ready';mountPath='/station-custody-transfer-ready';subPath='private';readOnly=$true}
        )
    }
}

function Add-StationPhysicalAdmissionMounts($Pod, [string] $Image) {
    foreach ($name in @('station-physical-admission','station-physical-admission-handoff')) {
        $Pod.spec.volumes += @{name=$name;emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    }
    $init = $Pod.spec.initContainers[0]
    $init.volumeMounts += @(
        @{name='station-physical-admission';mountPath='/setup/physical-admission'},
        @{name='station-physical-admission-handoff';mountPath='/setup/physical-admission-handoff'}
    )
    $init.command[2] += "`n" + @'
mkdir /setup/physical-admission/private /setup/physical-admission-handoff/private
mkdir /setup/physical-admission-handoff/private/control
chmod 2750 /setup/physical-admission/private /setup/physical-admission-handoff/private /setup/physical-admission-handoff/private/control
test "$(stat -c '%u:%g:%a' /setup/physical-admission/private /setup/physical-admission-handoff/private /setup/physical-admission-handoff/private/control | sort -u)" = 65532:65532:2750
'@
    $Pod.spec.containers[0].volumeMounts += @{name='station-physical-admission';mountPath='/station-physical-admission';subPath='private'}
    $Pod.spec.containers[0].volumeMounts += @{name='station-terminal-plan';mountPath='/station-terminal-plan';subPath='private';readOnly=$true}
    $Pod.spec.containers[1].volumeMounts += @{name='station-physical-admission-handoff';mountPath='/station-physical-admission-handoff';subPath='private'}
    $security = $Pod.spec.containers[8].securityContext.Clone()
    $security.runAsUser = 65538
    $security.runAsGroup = 65538
    $Pod.spec.containers += @{
        name='station-physical-admission';image=$Image;imagePullPolicy='Never';securityContext=$security;resources=$Pod.spec.containers[8].resources
        command=@('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
        volumeMounts=@(
            @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true},
            @{name='station-physical-admission';mountPath='/station-physical-admission';subPath='private';readOnly=$true},
            @{name='station-physical-admission-handoff';mountPath='/station-physical-admission-handoff';subPath='private';readOnly=$true}
        )
    }
}

function Assert-StationPhysicalCustodyContainers($Pod, [string] $Digest) {
    $mounts = [ordered]@{
        'station-terminal-init'='station-terminal-control,/setup/terminal-control,,0|station-terminal-custody,/setup/terminal-custody,,0'
        'station-terminal-writer'='station-relay-tools,/station-relay-tools,,1|station-terminal-plan,/station-terminal-plan,private,1|station-terminal-control,/station-terminal-control,private,0|station-terminal-custody,/station-terminal-custody,private,0'
        'station-terminal-proof'='station-relay-tools,/station-relay-tools,,1|station-terminal-plan,/station-terminal-plan,private,1|station-terminal-report,/station-terminal-report,private,1|station-custody-proof,/station-custody-proof,private,1'
        'station-terminal-inspect'='station-relay-tools,/station-relay-tools,,1|station-terminal-custody,/station-terminal-custody,private,1'
    }
    if ($CallbackStationPhysicalParkProof) {
        foreach ($role in @('station-terminal-writer','station-terminal-inspect')) {
            $mounts[$role] += '|recipient-park-pins,/station-recipient-park-pins,,1'
        }
    }
    if ($CallbackStationPhysicalWrap) {
        $mounts['station-terminal-writer'] += '|physical-terminal-pair-audit,/station-physical-terminal-pair-audit,,1|physical-terminal-pair-source,/station-physical-terminal-pair-source,,0'
    }
    $actors = @($Pod.spec.initContainers[1],$Pod.spec.containers[7],$Pod.spec.containers[8],$Pod.spec.containers[9])
    $statuses = @($Pod.status.initContainerStatuses) + @($Pod.status.containerStatuses)
    if (($actors.name -join '|') -cne ($mounts.Keys -join '|')) { throw 'The physical custody actors escaped their assigned topology.' }
    foreach ($actor in $actors) {
        $state = @($statuses | Where-Object name -CEQ $actor.name)
        $security = $actor.securityContext
        $uid = if ($actor.name -ceq 'station-terminal-proof') { 65536 } else { 65533 }
        $ready = if ($actor.name -ceq 'station-terminal-init') { $state[0].state.terminated.exitCode -eq 0 } else { $state[0].ready }
        if ($actor.image -cne $Pod.spec.containers[0].image -or $actor.imagePullPolicy -cne 'Never' -or $actor.env -or $actor.envFrom -or
            $actor.ports -or $actor.volumeDevices -or !$security.runAsNonRoot -or $security.runAsUser -ne $uid -or $security.runAsGroup -ne $uid -or
            $security.allowPrivilegeEscalation -ne $false -or !$security.readOnlyRootFilesystem -or $security.privileged -or
            $security.capabilities.drop -notcontains 'ALL' -or $security.capabilities.add -or $state.Count -ne 1 -or !$ready -or
            $state[0].imageID -cnotlike "*@$Digest" -or !$state[0].containerID -or $state[0].restartCount -ne 0 -or
            (Get-StationRelayMounts $actor) -cne $mounts[$actor.name]) { throw "Physical custody actor $($actor.name) escaped its mount or identity boundary." }
    }
    $mountVolumeNames = @('station-terminal-plan','station-terminal-control','station-terminal-report','station-custody-proof','station-terminal-custody')
    foreach ($volume in @($Pod.spec.volumes | Where-Object name -CIn $mountVolumeNames)) {
        if ($volume.name -ceq 'station-terminal-custody') {
            if ($volume.emptyDir.medium -or $volume.emptyDir.sizeLimit -cne '2Mi') { throw 'Physical custody lacks its bounded disk volume.' }
        } elseif ($volume.emptyDir.medium -cne 'Memory' -or $volume.emptyDir.sizeLimit -cne '1Mi') {
            throw 'Physical custody control requires its bounded memory volumes.'
        }
    }
    if ($CallbackStationPhysicalTransfer) {
        $actor = $Pod.spec.containers[10]
        $state = @($statuses | Where-Object name -CEQ 'station-physical-transfer')
        $security = $actor.securityContext
        if ($actor.name -cne 'station-physical-transfer' -or $actor.image -cne $Pod.spec.containers[0].image -or $actor.imagePullPolicy -cne 'Never' -or
            $actor.env -or $actor.envFrom -or $actor.ports -or $actor.volumeDevices -or !$security.runAsNonRoot -or
            $security.runAsUser -ne 65537 -or $security.runAsGroup -ne 65537 -or $security.allowPrivilegeEscalation -ne $false -or
            !$security.readOnlyRootFilesystem -or $security.privileged -or $security.capabilities.drop -notcontains 'ALL' -or $security.capabilities.add -or
            $state.Count -ne 1 -or !$state[0].ready -or $state[0].imageID -cnotlike "*@$Digest" -or !$state[0].containerID -or $state[0].restartCount -ne 0 -or
            (Get-StationRelayMounts $actor) -cne 'station-relay-tools,/station-relay-tools,,1|station-custody-transfer,/station-custody-transfer,private,1|station-custody-transfer-ready,/station-custody-transfer-ready,private,1') {
            throw 'The physical custody transfer actor escaped its credential or mount boundary.'
        }
    }
    if ($CallbackStationPhysicalAdmission) {
        $actor = $Pod.spec.containers[11]
        $state = @($statuses | Where-Object name -CEQ 'station-physical-admission')
        $security = $actor.securityContext
        if ($actor.name -cne 'station-physical-admission' -or $actor.image -cne $Pod.spec.containers[0].image -or $actor.imagePullPolicy -cne 'Never' -or
            $actor.env -or $actor.envFrom -or $actor.ports -or $actor.volumeDevices -or !$security.runAsNonRoot -or
            $security.runAsUser -ne 65538 -or $security.runAsGroup -ne 65538 -or $security.allowPrivilegeEscalation -ne $false -or
            !$security.readOnlyRootFilesystem -or $security.privileged -or $security.capabilities.drop -notcontains 'ALL' -or $security.capabilities.add -or
            $state.Count -ne 1 -or !$state[0].ready -or $state[0].imageID -cnotlike "*@$Digest" -or !$state[0].containerID -or $state[0].restartCount -ne 0 -or
            (Get-StationRelayMounts $actor) -cne 'station-relay-tools,/station-relay-tools,,1|station-physical-admission,/station-physical-admission,private,1|station-physical-admission-handoff,/station-physical-admission-handoff,private,1') {
            throw 'The physical recipient executor escaped its native credential or mount boundary.'
        }
    }
}

function Start-StationPhysicalCustodyActors([string] $Name, [string] $Runtime, [string] $VoicewatchSHA, [string] $CoordinatorSHA, [string] $WaitingRelayScript) {
    $waitForPlan = @'
attempt=0
until test -s /station-terminal-plan/scope.json; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 1200
    sleep 0.03
done
'@
    $writer = @'
set -eu
test "$(id -u):$(id -g)" = 65533:65533
test ! -e /station-custody-proof && test ! -e /station-relay-input && test ! -e /voice-runtime
test ! -e /station-pair-db-auth && test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
__PLAN__
start=$(sed 's/^.*) //' /proc/$$/stat | cut -d ' ' -f 20)
printf 'STATION_TERMINAL_WRITER_PROCESS %s %s\n' "$$" "$start"
__WRITER__
'@
    $execute = 'exec /station-relay-tools/voicewatch station-terminal-custody-park'
    if ($CallbackStationCustodyContinuity) { $execute = 'exec /station-relay-tools/voicewatch station-terminal-custody-continue' }
    if ($CallbackStationPhysicalCustody -ceq 'kill') {
        $execute = @'
test "$(sha256sum /station-relay-tools/terminal-custody-qa | cut -d ' ' -f 1)" = __DRIVER__
export V2_CALLBACK_CUSTODY_PARK_HOLD_BEFORE_ACK=1
exec /station-relay-tools/terminal-custody-qa -test.run '^TestStationTerminalCustodyParkHoldBeforeACK$' -test.v -test.timeout 45s
'@
    }
    $report = @'
set -eu
test "$(id -u):$(id -g)" = 65536:65536
test ! -e /station-terminal-control && test ! -e /station-terminal-custody && test ! -e /station-relay-input
test ! -e /station-pair-db-auth && test ! -e /station-recipient-eligibility && test ! -e /station-park-proof && test ! -e /voice-runtime
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
__PLAN__
exec /station-relay-tools/voicewatch station-witness-terminal-custody-submit
'@
    $publish = @'
test ! -e /station-custody-proof && test ! -e /station-terminal-custody
__PLAN__
exec /station-relay-tools/voicewatch station-relay-terminal-custody-park
'@
    if ($CallbackStationCustodyContinuity) {
        $publish = $publish.Replace('station-relay-terminal-custody-park','station-relay-terminal-custody-continue')
        $report = $report.Replace('station-witness-terminal-custody-submit','station-witness-terminal-custody-continue')
    }
    $transferActor = @'
set -eu
test "$(id -u):$(id -g)" = 65537:65537
test ! -e /station-custody-transfer-secret && test ! -e /station-custody-proof && test ! -e /station-relay-input
test ! -e /voice-runtime && test ! -e /station-terminal-custody && test ! -e /station-pair-db-auth
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
attempt=0
until test -s /station-custody-transfer/scope.json; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 1200
    sleep 0.03
done
exec /station-relay-tools/voicewatch station-request-physical-custody-transfer
'@
    if ($CallbackStationPhysicalTransfer) {
        $waitForTransferProvision = $waitForPlan.Replace('/station-terminal-plan/scope.json','/station-custody-transfer-secret/ready.json')
        $publish = $publish.Replace('exec /station-relay-tools/voicewatch station-relay-terminal-custody-continue',
            "$waitForTransferProvision`nexec /station-relay-tools/voicewatch station-relay-terminal-custody-transfer")
    }
    if ($CallbackStationPhysicalAdmission) {
        $execute = 'exec /station-relay-tools/voicewatch station-terminal-custody-recipient'
        $publish = $publish.Replace('station-relay-terminal-custody-transfer','station-relay-terminal-custody-recipient')
        $transferActor = $transferActor.Replace('station-request-physical-custody-transfer','station-request-physical-recipient-transfer')
    }
    if ($CallbackStationPhysicalParkProof) {
        $publish = $publish.Replace('station-relay-terminal-custody-recipient','station-relay-terminal-custody-recipient-proof')
        $execute = 'exec /station-relay-tools/voicewatch station-terminal-custody-recipient-proof'
        if ($CallbackStationPhysicalParkProof -cne 'live') {
            $execute = @'
test "$(sha256sum /station-relay-tools/terminal-custody-qa | cut -d ' ' -f 1)" = __DRIVER__
export V2_CALLBACK_RECIPIENT_PROOF_HOLD=__FAULT__
exec /station-relay-tools/terminal-custody-qa -test.run '^TestStationTerminalCustodyRecipientProofHold$' -test.v -test.timeout 45s
'@
            $execute = $execute.Replace('__FAULT__',$CallbackStationPhysicalParkProof)
        }
    }
    if ($CallbackStationPhysicalWrap) {
        $v6 = 'export V2_CALLBACK_PHYSICAL_TERMINAL_CUSTODY_V6=1'
        $execute = "$v6`n$execute"
        $publish = "$v6`n$publish"
    }
    if ($CallbackStationPhysicalWrap -cin @('partial','preack')) {
        $ordinal = if ($CallbackStationPhysicalWrap -ceq 'partial') { 1 } else { 2 }
        $execute = @'
test "$(sha256sum /station-relay-tools/terminal-custody-qa | cut -d ' ' -f 1)" = __DRIVER__
export V2_CALLBACK_PHYSICAL_TERMINAL_CUSTODY_V6=1 V2_CALLBACK_PHYSICAL_TERMINAL_V6_HOLD=__ORDINAL__
exec /station-relay-tools/terminal-custody-qa -test.run '^TestStationTerminalCustodyV6Hold$' -test.v -test.timeout 75s
'@
        $execute = $execute.Replace('__ORDINAL__', [string]$ordinal)
    }
    $writerLog = Join-Path $Runtime "$Name-physical-custody-writer.log"
    $relayLog = Join-Path $Runtime "$Name-physical-custody-relay.log"
    $witnessLog = Join-Path $Runtime "$Name-physical-custody-witness.log"
    $transferLog = Join-Path $Runtime "$Name-physical-custody-transfer.log"
    $admissionLog = Join-Path $Runtime "$Name-physical-admission.log"
    $started = @()
    try {
        $started += Start-StationRelayExec $Name 'station-terminal-writer' ($writer.Replace('__PLAN__',$waitForPlan).Replace('__WRITER__',$execute).Replace('__SHA__',$VoicewatchSHA).Replace('__DRIVER__',$CoordinatorSHA)) $writerLog
        $started += Start-StationRelayExec $Name 'station-relay' ($WaitingRelayScript.Replace('exec /station-relay-tools/voicewatch station-relay',$publish).Replace('__PLAN__',$waitForPlan)) $relayLog
        $started += Start-StationRelayExec $Name 'station-terminal-proof' ($report.Replace('__SHA__',$VoicewatchSHA).Replace('__PLAN__',$waitForPlan)) $witnessLog
        $actors = @{Writer=$started[0];Relay=$started[1];Witness=$started[2];WriterLog=$writerLog;RelayLog=$relayLog;WitnessLog=$witnessLog}
        if ($CallbackStationPhysicalTransfer) {
            $started += Start-StationRelayExec $Name 'station-physical-transfer' ($transferActor.Replace('__SHA__',$VoicewatchSHA)) $transferLog
            $actors.Transfer = $started[3]
            $actors.TransferLog = $transferLog
        }
        if ($CallbackStationPhysicalAdmission) {
            $started += Start-StationPhysicalAdmissionActor $Name $VoicewatchSHA $admissionLog
            $actors.Admission = $started[4]
            $actors.AdmissionLog = $admissionLog
        }
        $actors.Processes = $started
        return $actors
    } catch {
        foreach ($process in $started) {
            if (!$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
            $process.Dispose()
        }
        throw
    }
}

function Start-StationPhysicalAdmissionActor([string] $Name, [string] $VoicewatchSHA, [string] $Log) {
    $script = @'
set -eu
test "$(id -u):$(id -g)" = 65538:65538
test ! -e /station-custody-transfer && test ! -e /station-custody-transfer-secret && test ! -e /station-custody-proof
test ! -e /station-terminal-custody && test ! -e /station-pair-db-auth && test ! -e /voice-runtime
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
attempt=0
until test -s /station-physical-admission/scope.json; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 1200
    sleep 0.03
done
exec /station-relay-tools/voicewatch station-execute-physical-admission
'@
    return Start-StationRelayExec $Name 'station-physical-admission' ($script.Replace('__SHA__',$VoicewatchSHA)) $Log
}

function Confirm-StationPhysicalTransfer($Actors, $Backend, [string] $Nonce, [string] $Attempt, $Park, [DateTime] $BrowserReadyUntil) {
    if (!$CallbackStationPhysicalAdmission -or $CallbackStationPhysicalTransfer -ceq 'live') {
        [void](Wait-StationRelayMarker $Actors.Relay $Actors.RelayLog "^STATION_TERMINAL_TRANSFER_READY $Attempt $($Actors.AnchorDigest)$" 4)
    }
    $committed = Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_CUSTODY_TRANSFER_COMMITTED $Nonce $Attempt ([1-9][0-9]*)$" 5
    $expiryMicros = $committed.Groups[1].Value
    if ($CallbackStationPhysicalTransfer -ceq 'loss') {
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_CUSTODY_TRANSFER_ACK_DROPPED $Nonce $Attempt $expiryMicros$" 4)
        Assert-StationRelayRejected $Actors.Transfer $Actors.TransferLog 'physical custody transfer did not receive its first committed grant'
        if ((Get-Item -LiteralPath $Actors.TransferLog).Length -ne 0) { throw 'The lost physical response supplied executable fields.' }
    } else {
        if (!$Actors.Transfer.WaitForExit(3500) -or $Actors.Transfer.ExitCode -ne 0) { throw "The exact first physical grant did not arrive. See $($Actors.TransferLog)." }
        $lines = @(Get-Content -LiteralPath $Actors.TransferLog)
        if ($lines.Count -ne 1) { throw 'The transfer worker received more than one first grant.' }
        $grant = $lines[0] | ConvertFrom-Json
        if (($grant.PSObject.Properties.Name -join '|') -cne 'outcome|tenant|attempt|runtime|request|eligibilityId|switchCore|adapterBoot|station|recipient|custodyDigest|readinessNonce|readinessDigest|originalDeadline|executeUntil' -or
            $grant.outcome -cne 'stored' -or $grant.attempt -cne $Attempt -or $grant.custodyDigest -cne $Actors.AnchorDigest -or
            $grant.switchCore -cne $Park.Groups[1].Value -or $grant.station -cne $Park.Groups[2].Value -or
            (Get-StationRelayMicros $grant.executeUntil) -cne $expiryMicros -or [DateTimeOffset]::Parse($grant.executeUntil).UtcDateTime -gt $BrowserReadyUntil) {
            throw 'The physical transfer grant did not match the exact original custody and cutoff.'
        }
        $Actors.Grant = $grant
        $hasher = [Security.Cryptography.SHA256]::Create()
        try { $Actors.GrantDigest = ([BitConverter]::ToString($hasher.ComputeHash([Text.Encoding]::UTF8.GetBytes($lines[0])))).Replace('-','').ToLowerInvariant() }
        finally { $hasher.Dispose() }
    }
}

function Confirm-StationPhysicalCustody([string] $Name, $Actors, [string] $Attempt, $Park, [string] $VoicewatchSHA, [string] $CoordinatorSHA) {
    $mark = Wait-StationRelayMarker $Actors.Writer $Actors.WriterLog "^STATION_TERMINAL_ANCHOR_SYNCED $Attempt ([0-9a-f]{64})$" 4
    $digest = $mark.Groups[1].Value
    if ($CallbackStationPhysicalCustody -ceq 'kill') {
        Invoke-StationCustodyWriterProbe $Name $Actors $CoordinatorSHA 'pre-ack' -Signal
        if (!$Actors.Relay.WaitForExit(3000) -or $Actors.Relay.ExitCode -eq 0 -or
            (Select-String -LiteralPath $Actors.WriterLog -Pattern '^STATION_TERMINAL_ANCHOR_ACKED' -Quiet) -or
            (Select-String -LiteralPath $Actors.RelayLog -Pattern '^STATION_TERMINAL_REPORT_AVAILABLE' -Quiet) -or
            (Get-Item -LiteralPath $Actors.WitnessLog).Length -ne 0) {
            throw 'The original physical writer was not killed strictly before acknowledgment and report delivery.'
        }
    } else {
        [void](Wait-StationRelayMarker $Actors.Writer $Actors.WriterLog "^STATION_TERMINAL_ANCHOR_ACKED $Attempt $digest$" 3)
        [void](Wait-StationRelayMarker $Actors.Relay $Actors.RelayLog "^STATION_TERMINAL_REPORT_AVAILABLE $Attempt$" 3)
        $finished = if ($CallbackStationCustodyContinuity) { @($Actors.Witness) } else { @($Actors.Writer,$Actors.Relay,$Actors.Witness) }
        foreach ($process in $finished) {
            if (!$process.WaitForExit(3500) -or $process.ExitCode -ne 0) { throw "Physical custody report did not complete. See $($Actors.WitnessLog) and $($Actors.RelayLog)." }
        }
        $receipts = @(Get-Content -LiteralPath $Actors.WitnessLog)
        if ($receipts.Count -ne 1) { throw 'The physical witness did not return one committed acknowledgment.' }
        $receipt = $receipts[0] | ConvertFrom-Json
        if (($receipt.PSObject.Properties.Name -join '|') -cne 'outcome|digest|recordedAt' -or $receipt.outcome -cne 'stored' -or
            $receipt.digest -cne $digest -or !(Get-StationRelayMicros $receipt.recordedAt)) {
            throw 'The physical witness acknowledgment differs from the synced anchor.'
        }
        if ($CallbackStationCustodyContinuity) {
            [void](Wait-StationRelayMarker $Actors.Relay $Actors.RelayLog "^STATION_TERMINAL_CONTINUATION_READY $Attempt $digest$" 3)
            if (!$CallbackStationPhysicalAdmission) {
                Invoke-StationCustodyWriterProbe $Name $Actors $CoordinatorSHA 'continuity'
            } elseif ($CallbackStationPhysicalTransfer -ceq 'live') {
                $writerMode = if ($CallbackStationPhysicalParkProof) { 'recipient-park-proof' } else { 'recipient' }
                if ($CallbackStationPhysicalWrap -cin @('partial','preack')) {
                    $writerMode = 'physical-terminal-v6-fault'
                }
                Invoke-StationCustodyWriterProbe $Name $Actors $CoordinatorSHA $writerMode
            }
            $Actors.AnchorDigest = $digest
            if ($CallbackStationCustodyContinuity -ceq 'kill') {
                Invoke-StationCustodyWriterProbe $Name $Actors $CoordinatorSHA 'continuity' -Signal
                if (!$Actors.Relay.WaitForExit(3000) -or $Actors.Relay.ExitCode -eq 0) { throw 'The original native relay did not seal on writer loss before BYE.' }
                $Actors.Before = Read-StationPhysicalCustodyJournal $Name $Attempt $Park $VoicewatchSHA $digest
            }
            return
        }
    }
    [void](Read-StationPhysicalCustodyJournal $Name $Attempt $Park $VoicewatchSHA $digest)
    Write-Output "Physical Park custody $CallbackStationPhysicalCustody recovered the exact synced anchor $digest."
}

function Read-StationPhysicalCustodyJournal([string] $Name, [string] $Attempt, $Park, [string] $VoicewatchSHA, [string] $Digest, $Terminal,
        [int] $ProofVersion = 0) {
    $inspect = @'
set -eu
test ! -e /station-terminal-control && test ! -e /station-terminal-plan && test ! -e /station-custody-proof
test ! -e /station-terminal-report && test ! -e /station-relay-input
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
awk '$5 == "/station-terminal-custody" && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
exec /station-relay-tools/voicewatch station-terminal-custody-inspect
'@
    $records = @(Invoke-StationRelayPodShell $Name 'station-terminal-inspect' ($inspect.Replace('__SHA__',$VoicewatchSHA)))
    if ($records.Count -ne 1) { throw 'Physical custody inspection did not recover one record.' }
    $record = $records[0] | ConvertFrom-Json
    $anchor = $record.anchor.attestation
    $hasRecipient = $Terminal -and $CallbackStationPhysicalAdmission -and $CallbackStationPhysicalTransfer -ceq 'live'
    $fields = if ($hasRecipient) { 'version|scope|station|recipient|anchor|grantDigest' } elseif ($Terminal) { 'version|scope|station|anchor' } else { 'version|scope|anchor' }
    $version = if ($hasRecipient) { 4 } elseif ($Terminal) { 3 } else { 2 }
    if ($ProofVersion) {
        $version = $ProofVersion
        if (!$hasRecipient) { $fields = 'version|scope|anchor|grantDigest' }
        if ($ProofVersion -eq 5) { $fields += '|recipientPark' }
    }
    if (($record.PSObject.Properties.Name -join '|') -cne $fields -or $record.version -ne $version -or
        $record.scope.attempt -cne $Attempt -or $record.anchor.digest -cne $Digest -or $anchor.attempt -cne $Attempt -or
        $anchor.switchCore -cne $Park.Groups[1].Value -or $anchor.station -cne $Park.Groups[2].Value -or
        [string]$anchor.parkSequence -cne $Park.Groups[3].Value -or (Get-StationRelayMicros $anchor.parkRawAt) -cne $Park.Groups[4].Value -or
        (Get-StationRelayMicros $anchor.parkCommitAt) -cne $Park.Groups[5].Value) {
        throw 'The reopened journal differs from the physical Park or has unexpected slots.'
    }
    return $records[0]
}

function Invoke-StationCustodyWriterProbe([string] $Name, $Actors, [string] $CoordinatorSHA, [string] $Mode, [switch] $Signal) {
    if ($Mode -cnotin @('continuity','pre-ack','recipient','recipient-park-proof','physical-terminal-v6-fault')) { throw 'Invalid physical custody writer probe mode.' }
    $identity = Wait-StationRelayMarker $Actors.Writer $Actors.WriterLog '^STATION_TERMINAL_WRITER_PROCESS ([1-9][0-9]*) ([1-9][0-9]*)$' 2
    $pidNumber = $identity.Groups[1].Value
    $startTicks = $identity.Groups[2].Value
    $testName = if ($Signal) { 'TestStationTerminalCustodyParkKill' } else { 'TestStationTerminalCustodyParkWriterIdentity' }
    $kind = if ($Signal) { 'SIGNALLED' } else { 'LOCKED' }
    if ($Mode -ceq 'recipient-park-proof' -and $CallbackStationPhysicalParkProof -cne 'live') { $Mode = 'recipient-park-proof-fault' }
    $script = @'
set -eu
test "$(sha256sum /station-relay-tools/terminal-custody-qa | cut -d ' ' -f 1)" = __SHA__
export V2_CALLBACK_CUSTODY_PARK_KILL_PID=__PID__ V2_CALLBACK_CUSTODY_PARK_KILL_START=__START__ V2_CALLBACK_CUSTODY_PARK_KILL_MODE=__MODE__
exec /station-relay-tools/terminal-custody-qa -test.run '^__TEST__$' -test.v -test.timeout 4s
'@
    if ($Mode -ceq 'physical-terminal-v6-fault') {
        $ordinal = if ($CallbackStationPhysicalWrap -ceq 'partial') { 1 } else { 2 }
        $script = "export V2_CALLBACK_CUSTODY_PARK_KILL_V6_ORDINAL=$ordinal`n$script"
    }
    $result = @(Invoke-StationRelayPodShell $Name 'station-terminal-writer' ($script.Replace('__SHA__',$CoordinatorSHA).Replace('__PID__',$pidNumber).
        Replace('__START__',$startTicks).Replace('__MODE__',$Mode).Replace('__TEST__',$testName)))
    if (@($result -cmatch "^STATION_TERMINAL_WRITER_$kind $pidNumber $startTicks$").Count -ne 1) {
        throw 'The physical custody probe did not verify the exact original writer and its lock.'
    }
    if ($Signal -and (!$Actors.Writer.WaitForExit(3000) -or $Actors.Writer.ExitCode -eq 0 -or
        !(Select-String -LiteralPath "$($Actors.WriterLog).err" -Pattern 'exit code 137' -Quiet))) {
        throw 'The original physical custody writer did not exit after the pidfd SIGKILL.'
    }
}

function Confirm-StationPhysicalCustodyTerminal([string] $Name, $Actors, [string] $Attempt, $Park, $Terminal, [string] $VoicewatchSHA, [string] $CoordinatorSHA) {
    if ($CallbackStationCustodyContinuity -ceq 'kill') {
        $reopened = Read-StationPhysicalCustodyJournal $Name $Attempt $Park $VoicewatchSHA $Actors.AnchorDigest
        if ($reopened -cne $Actors.Before -or (Select-String -LiteralPath $Actors.WriterLog -Pattern '^STATION_TERMINAL_SAVED' -Quiet)) {
            throw 'A late genuine BYE changed the recovered anchor after original writer loss.'
        }
        Write-Output 'Post-report writer loss preserved the exact anchor through the independent native Agent BYE.'
        return
    }
    $sequence = $Terminal.Groups[6].Value
    $saved = Wait-StationRelayMarker $Actors.Writer $Actors.WriterLog "^STATION_TERMINAL_SAVED $Attempt station_terminal $sequence ([0-9a-f]{64})$" 4
    if (!$Actors.Relay.WaitForExit(3000) -or $Actors.Relay.ExitCode -ne 0) { throw "The original native terminal watcher did not complete. See $($Actors.RelayLog)." }
    Invoke-StationCustodyWriterProbe $Name $Actors $CoordinatorSHA 'continuity' -Signal
    $read = Read-StationPhysicalCustodyJournal $Name $Attempt $Park $VoicewatchSHA $Actors.AnchorDigest $Terminal | ConvertFrom-Json
    $slot = $read.station
    $fact = $slot.receipt.terminal
    if ($slot.digest -cne $saved.Groups[1].Value -or $slot.receipt.kind -cne 'station_terminal' -or
        $fact.leg -cne $Terminal.Groups[2].Value -or [string]$fact.sequence -cne $sequence -or
        (Get-StationRelayMicros $fact.rawAt) -cne $Terminal.Groups[7].Value) {
        throw 'The recovered original Agent terminal differs from independent native evidence.'
    }
    Write-Output 'One continuous native subscription journaled the exact Agent terminal after the committed report, and the receipt survived writer SIGKILL.'
}

function Confirm-StationPhysicalAdmission([string] $Name, $Actors, $Coordinator, [string] $CoordinatorLog,
        [string] $Nonce, [string] $Attempt, $Park, [string] $VoicewatchSHA) {
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    $number = '[1-9][0-9]*'
    if ($CallbackStationPhysicalTransfer -ceq 'loss') {
        [void](Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_RECIPIENT_NO_DISPATCH $Nonce ($uuid)$" 4)
        if (!$Actors.Writer.WaitForExit(2800) -or !$Actors.Relay.WaitForExit(1000) -or $Actors.Relay.ExitCode -eq 0 -or
            (Select-String -LiteralPath $Actors.RelayLog -Pattern '^STATION_TERMINAL_RECIPIENT_READY' -Quiet) -or
            (Select-String -LiteralPath $Actors.AdmissionLog -Pattern '^STATION_PHYSICAL_ADMISSION_(JOINED|ORIGINATED)' -Quiet)) {
            throw 'The lost first grant did not close both original custody actors before native recipient dispatch.'
        }
        $Actors.Before = Read-StationPhysicalCustodyJournal $Name $Attempt $Park $VoicewatchSHA $Actors.AnchorDigest
        return
    }
    $recipient = $Actors.Grant.recipient
    if ($recipient -cnotmatch "^$uuid$") { throw 'The prepared physical recipient scope is invalid.' }
    [void](Wait-StationRelayMarker $Actors.Relay $Actors.RelayLog "^STATION_TERMINAL_RECIPIENT_READY $Attempt $($Actors.GrantDigest)$" 3)
    [void](Wait-StationRelayMarker $Actors.Admission $Actors.AdmissionLog "^STATION_PHYSICAL_ADMISSION_JOINED $Attempt$" 3)
    [void](Wait-StationRelayMarker $Actors.Admission $Actors.AdmissionLog "^STATION_PHYSICAL_ADMISSION_ORIGINATED $Attempt $recipient$" 3)
    $b = Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_RECIPIENT_PARKED $Nonce $recipient ($number) ($number) ($number)$" 3
    $deadline = [long](Get-StationRelayMicros $Actors.Grant.executeUntil)
    if ([long]$b.Groups[1].Value -ge $deadline -or [long]$b.Groups[2].Value -ge $deadline) {
        throw 'The exact recipient packet or native admission occurred after the shorter grant window.'
    }
    $Actors.RecipientParkSequence = $b.Groups[3].Value
    Write-Output 'One kernel-observed recipient arrived and was admitted before the native grant cutoff.'
}

function Confirm-StationPhysicalParkProof([string] $Name, $Actors, [string] $Attempt, $Park, [string] $VoicewatchSHA, [string] $CoordinatorSHA) {
    $sha = '[0-9a-f]{64}'
    if ($CallbackStationPhysicalParkProof -ceq 'live') {
        $ack = Wait-StationRelayMarker $Actors.Relay $Actors.RelayLog "^STATION_RECIPIENT_PARK_PROOF_RELAY_ACKED $Attempt ($sha)$" 4
        $Actors.ProofDigest = $ack.Groups[1].Value
        [void](Wait-StationRelayMarker $Actors.Writer $Actors.WriterLog "^STATION_RECIPIENT_PARK_PROOF_ACKED $Attempt $($Actors.ProofDigest)$" 3)
        return
    }
    $marker = if ($CallbackStationPhysicalParkProof -ceq 'pre-rename') { 'BEFORE_RENAME' } else { 'SYNCED' }
    $paused = Wait-StationRelayMarker $Actors.Writer $Actors.WriterLog "^STATION_RECIPIENT_PARK_PROOF_$marker $Attempt ($sha)$" 4
    $Actors.ProofDigest = $paused.Groups[1].Value
    $Actors.ProofVersion = if ($CallbackStationPhysicalParkProof -ceq 'pre-rename') { 4 } else { 5 }
    Invoke-StationCustodyWriterProbe $Name $Actors $CoordinatorSHA 'recipient-park-proof' -Signal
    if (!$Actors.Relay.WaitForExit(3000) -or $Actors.Relay.ExitCode -eq 0 -or
        (Select-String -LiteralPath $Actors.WriterLog -Pattern '^STATION_RECIPIENT_PARK_PROOF_ACKED ' -Quiet) -or
        (Select-String -LiteralPath $Actors.RelayLog -Pattern '^STATION_RECIPIENT_PARK_PROOF_RELAY_ACKED ' -Quiet)) {
        throw 'The original proof was acknowledged or the relay failed to stop after writer death.'
    }
    $Actors.Before = Read-StationPhysicalCustodyJournal $Name $Attempt $Park $VoicewatchSHA $Actors.AnchorDigest $null $Actors.ProofVersion
    $record = $Actors.Before | ConvertFrom-Json
    if ($record.grantDigest -cne $Actors.GrantDigest -or ($Actors.ProofVersion -eq 5 -and
        ($record.recipientPark.digest -cne $Actors.ProofDigest -or [string]$record.recipientPark.proof.recipientPark.sequence -cne $Actors.RecipientParkSequence))) {
        throw 'The recovered custody proof did not match the original grant and independently observed B Park.'
    }
}

function Confirm-StationPhysicalAdmissionTerminals([string] $Name, $Actors, [string] $Attempt, $Park, $NativeA, $NativeB,
        [string] $VoicewatchSHA, [string] $CoordinatorSHA) {
    if ($CallbackStationPhysicalWrap -cin @('partial','preack')) {
        Confirm-StationPhysicalTerminalWriterFault $Name $Actors $Attempt $NativeA $NativeB $CoordinatorSHA
        return
    }
    if ($CallbackStationPhysicalParkProof -and $CallbackStationPhysicalParkProof -cne 'live') {
        $after = Read-StationPhysicalCustodyJournal $Name $Attempt $Park $VoicewatchSHA $Actors.AnchorDigest $null $Actors.ProofVersion
        if ($after -cne $Actors.Before) { throw 'The original proof journal changed after the genuine SIP hangups and verified writer death.' }
        Write-Output "Recovered immutable version $($Actors.ProofVersion) after the $CallbackStationPhysicalParkProof writer kill and both SIP terminals."
        return
    }
    if ($CallbackStationPhysicalTransfer -ceq 'loss') {
        $after = Read-StationPhysicalCustodyJournal $Name $Attempt $Park $VoicewatchSHA $Actors.AnchorDigest
        if ($after -cne $Actors.Before) { throw 'The lost grant gained terminal or recipient evidence after the native Agent BYE.' }
        Write-Output 'The lost physical grant left the original anchor and held ownership without native recipient action.'
        return
    }
    $stationSeq = $NativeA.Groups[6].Value
    $recipientSeq = $NativeB.Groups[1].Value
    $sha = '[0-9a-f]{64}'
    $savedA = Wait-StationRelayMarker $Actors.Writer $Actors.WriterLog "^STATION_TERMINAL_SAVED $Attempt station_terminal $stationSeq ($sha)$" 4
    $savedB = Wait-StationRelayMarker $Actors.Writer $Actors.WriterLog "^STATION_TERMINAL_SAVED $Attempt recipient_terminal $recipientSeq ($sha)$" 4
    if (!$Actors.Relay.WaitForExit(3000) -or $Actors.Relay.ExitCode -ne 0) { throw 'The original native subscriber did not complete both terminal receipts.' }
    $writerMode = if ($CallbackStationPhysicalParkProof) { 'recipient-park-proof' } else { 'recipient' }
    $proofVersion = if ($CallbackStationPhysicalParkProof) { 5 } else { 0 }
    Invoke-StationCustodyWriterProbe $Name $Actors $CoordinatorSHA $writerMode -Signal
    $snapshot = Read-StationPhysicalCustodyJournal $Name $Attempt $Park $VoicewatchSHA $Actors.AnchorDigest $NativeA $proofVersion | ConvertFrom-Json
    $station = $snapshot.station.receipt.terminal
    $recipient = $snapshot.recipient.receipt.terminal
    if ($snapshot.grantDigest -cne $Actors.GrantDigest -or $snapshot.station.digest -cne $savedA.Groups[1].Value -or
        $snapshot.recipient.digest -cne $savedB.Groups[1].Value -or $snapshot.station.receipt.kind -cne 'station_terminal' -or
        $snapshot.recipient.receipt.kind -cne 'recipient_terminal' -or $station.leg -cne $NativeA.Groups[2].Value -or
        $recipient.leg -cne $Actors.Grant.recipient -or [string]$station.sequence -cne $stationSeq -or [string]$recipient.sequence -cne $recipientSeq -or
        (Get-StationRelayMicros $station.rawAt) -cne $NativeA.Groups[7].Value -or
        (Get-StationRelayMicros $recipient.rawAt) -cne $NativeB.Groups[2].Value) {
        throw 'The reopened custody grant or either exact terminal differs from independent native evidence.'
    }
    if ($CallbackStationPhysicalParkProof -and ($snapshot.recipientPark.digest -cne $Actors.ProofDigest -or
        [string]$snapshot.recipientPark.proof.recipientPark.sequence -cne $Actors.RecipientParkSequence)) {
        throw 'The reopened version 5 proof differs from the original acknowledgment or exact native B Park.'
    }
    Write-Output 'The original physical custody writer recovered both independently matched terminal receipts after SIGKILL.'
}
