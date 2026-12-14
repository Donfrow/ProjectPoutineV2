function Add-StationRecipientProofMounts($Pod, [string] $Image) {
    $Pod.spec.volumes += @(
        @{name='station-park-proof';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-recipient-eligibility';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-recipient-handoff';emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    )
    $init = $Pod.spec.initContainers[0]
    $init.volumeMounts += @(
        @{name='station-park-proof';mountPath='/setup/park-proof'},
        @{name='station-recipient-eligibility';mountPath='/setup/recipient-eligibility'},
        @{name='station-recipient-handoff';mountPath='/setup/recipient-handoff'}
    )
    $init.command[2] += "`n" + @'
for directory in /setup/park-proof /setup/recipient-eligibility /setup/recipient-handoff; do
    mkdir "$directory/private"
    chmod 2750 "$directory/private"
    test "$(stat -c '%u:%g:%a' "$directory/private")" = 65532:65532:2750
done
'@
    $Pod.spec.containers[2].volumeMounts += @{name='station-park-proof';mountPath='/station-park-proof';subPath='private';readOnly=$true}
    $Pod.spec.containers[3].volumeMounts += @(
        @{name='station-park-proof';mountPath='/station-park-proof';subPath='private'},
        @{name='station-recipient-eligibility';mountPath='/station-recipient-eligibility';subPath='private'},
        @{name='station-recipient-handoff';mountPath='/station-recipient-handoff';subPath='private'}
    )
    $Pod.spec.containers += @{
        name='station-recipient-control';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
        securityContext=@{runAsNonRoot=$true;runAsUser=65535;runAsGroup=65535;allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
        resources=@{requests=@{cpu='20m';memory='16Mi'};limits=@{cpu='500m';memory='64Mi'}}
        volumeMounts=@(
            @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true},
            @{name='station-recipient-eligibility';mountPath='/station-recipient-eligibility';subPath='private';readOnly=$true},
            @{name='station-recipient-handoff';mountPath='/station-recipient-handoff';subPath='private';readOnly=$true}
        )
    }
}

function Assert-StationRecipientProofContainer($Pod) {
    $container = $Pod.spec.containers[6]
    $security = $container.securityContext
    $status = @($Pod.status.containerStatuses | Where-Object name -CEQ 'station-recipient-control')
    $digest = ($Pod.spec.containers[0].image -split '@')[-1]
    if ($container.name -cne 'station-recipient-control' -or $container.image -cne $Pod.spec.containers[0].image -or
        $container.imagePullPolicy -cne 'Never' -or $container.ports -or $container.volumeDevices -or $container.env -or $container.envFrom -or
        $security.runAsUser -ne 65535 -or $security.runAsGroup -ne 65535 -or !$security.runAsNonRoot -or
        $security.allowPrivilegeEscalation -ne $false -or !$security.readOnlyRootFilesystem -or $security.privileged -or
        $security.capabilities.drop -notcontains 'ALL' -or $security.capabilities.add -or
        $status.Count -ne 1 -or !$status[0].ready -or !$status[0].containerID -or $status[0].restartCount -ne 0 -or
        $status[0].imageID -cnotlike "*@$digest" -or
        (Get-StationRelayMounts $container) -cne 'station-relay-tools,/station-relay-tools,,1|station-recipient-eligibility,/station-recipient-eligibility,private,1|station-recipient-handoff,/station-recipient-handoff,private,1') {
        throw 'The recipient eligibility controller escaped its isolated identity or mount boundary.'
    }
}

function Start-StationRecipientProofActors([string] $Name, [string] $Runtime, [string] $VoicewatchSHA) {
    $witnessScript = @'
set -eu
test "$(id -u):$(id -g)" = 65533:65533
test ! -e /station-relay-input && test ! -e /station-executor && test ! -e /station-recipient-eligibility
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
attempt=0
until test -S /station-park/control/station.sock; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 600
    sleep 0.05
done
exec /station-relay-tools/voicewatch station-witness-park-submit
'@
    $controllerScript = @'
set -eu
test "$(id -u):$(id -g)" = 65535:65535
test ! -e /station-park && test ! -e /station-park-proof && test ! -e /station-relay-input
test ! -e /station-executor && test ! -e /voice-runtime && test ! -e /station-pair-db-auth
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
attempt=0
until test -s /station-recipient-handoff/digest; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 600
    sleep 0.05
done
exec /station-relay-tools/voicewatch station-recipient-eligibility < /station-recipient-handoff/digest
'@
    $witnessLog = Join-Path $Runtime "$Name-park-proof-witness.log"
    $controllerLog = Join-Path $Runtime "$Name-recipient-proof-control.log"
    $controllerScript = $controllerScript.Replace('__SHA__',$VoicewatchSHA)
    $witness = Start-StationRelayExec $Name 'station-witness' ($witnessScript.Replace('__SHA__',$VoicewatchSHA)) $witnessLog
    try {
        $controller = Start-StationRelayExec $Name 'station-recipient-control' $controllerScript $controllerLog
    } catch {
        if (!$witness.HasExited) { Stop-Process -Id $witness.Id -ErrorAction SilentlyContinue }
        $witness.Dispose()
        throw
    }
    return @{Witness=$witness;WitnessLog=$witnessLog;Controller=$controller;ControllerLog=$controllerLog;ControllerScript=$controllerScript}
}

function Confirm-StationRecipientProof([string] $Name, $Actors, [DateTime] $BrowserReadyUntil, [switch] $DeferReplay) {
    if (!$Actors.Witness.WaitForExit(4500) -or $Actors.Witness.ExitCode -ne 0) {
        throw "The actual Park witness did not submit its observation. See $($Actors.WitnessLog)."
    }
    $reply = @(Get-Content -LiteralPath $Actors.WitnessLog)
    if ($reply.Count -ne 1) { throw 'The Park witness did not return exactly one scoped acknowledgment.' }
    $ack = $reply[0] | ConvertFrom-Json
    if (($ack.PSObject.Properties.Name -join '|') -cne 'outcome|digest|recordedAt' -or $ack.outcome -cne 'stored' -or
        $ack.digest -cnotmatch '^[0-9a-f]{64}$' -or !(Get-StationRelayMicros $ack.recordedAt)) {
        throw 'The Park witness acknowledgment did not match the scoped protocol.'
    }
    if ($CallbackStationRecipientProof -ceq 'stale') {
        $expiredBy = [DateTimeOffset]::Parse($ack.recordedAt).UtcDateTime.AddMilliseconds(2050)
        while ([DateTime]::UtcNow -lt $expiredBy) { Start-Sleep -Milliseconds 30 }
    } elseif (!$CallbackStationPhysicalCustody -and [DateTime]::UtcNow -ge $BrowserReadyUntil) {
        throw 'The real Park acknowledgment reached the host after the original readiness cutoff.'
    }
    $stage = @'
set -eu
umask 077
set -C
file=/station-recipient-handoff/digest
printf '%s\n' '__DIGEST__' > "$file.next"
chmod 0440 "$file.next"
mv -T -n "$file.next" "$file"
test ! -e "$file.next"
'@
    if (!$CallbackStationPhysicalCustody) {
        Invoke-StationRelayPodShell $Name 'station-pair-platform' ($stage.Replace('__DIGEST__',$ack.digest)) | Out-Null
    }
    if ($CallbackStationRecipientProof -ceq 'stale') {
        Assert-StationRelayRejected $Actors.Controller $Actors.ControllerLog 'callback Park or eligibility did not receive an exact durable acknowledgment'
        if ((Get-Item -LiteralPath $Actors.ControllerLog).Length -ne 0) { throw 'Stale eligibility returned actionable metadata.' }
        Write-Output 'The authentic Park checkpoint expired before the separate recipient decision. The controller obtained no eligibility.'
        return
    }
    if (!$Actors.Controller.WaitForExit(3500) -or $Actors.Controller.ExitCode -ne 0) {
        throw "The isolated recipient controller did not receive the first eligibility. See $($Actors.ControllerLog)."
    }
    $responses = @(Get-Content -LiteralPath $Actors.ControllerLog)
    if ($responses.Count -ne 1) { throw 'The controller did not return one exact eligibility.' }
    $grant = $responses[0] | ConvertFrom-Json
    if (($grant.PSObject.Properties.Name -join '|') -cne 'outcome|eligibilityId|expiresAt' -or $grant.outcome -cne 'stored' -or
        $grant.eligibilityId -cnotmatch '^[0-9a-f-]{36}$' -or !(Get-StationRelayMicros $grant.expiresAt) -or
        [DateTimeOffset]::Parse($grant.expiresAt).UtcDateTime -gt $BrowserReadyUntil) {
        throw 'The first recipient eligibility exceeded the original scope or readiness cutoff.'
    }
    if (!$DeferReplay) { Confirm-StationRecipientProofReplay $Name $Actors }
}

function Confirm-StationRecipientProofReplay([string] $Name, $Actors) {
    $replay = @(Invoke-StationRelayPodShell $Name 'station-recipient-control' $Actors.ControllerScript)
    if ($replay.Count -ne 1 -or $replay[0] -cne '{"outcome":"replayed"}') { throw 'Eligibility replay returned extra scope.' }
    Write-Output 'One real Park observation produced one bounded recipient eligibility. The replacement controller received only the outcome.'
}
