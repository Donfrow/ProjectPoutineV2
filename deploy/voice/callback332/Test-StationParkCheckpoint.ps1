function Add-StationParkCheckpointMounts($Pod) {
    $Pod.spec.volumes += @(
        @{name='station-park-ipc';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-park-witness';emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    )
    $init = $Pod.spec.initContainers[0]
    $init.volumeMounts += @(
        @{name='station-park-ipc';mountPath='/setup/park'},
        @{name='station-park-witness';mountPath='/setup/park-witness'}
    )
    $init.command[2] += "`n" + @'
mkdir /setup/park/private /setup/park/private/control /setup/park-witness/private
chmod 2750 /setup/park/private /setup/park/private/control /setup/park-witness/private
test "$(stat -c '%u:%g:%a' /setup/park/private /setup/park/private/control /setup/park-witness/private | sort -u)" = 65532:65532:2750
'@
    $Pod.spec.containers[0].volumeMounts += @{name='station-park-witness';mountPath='/station-park-witness';subPath='private'}
    $Pod.spec.containers[1].volumeMounts += @{name='station-park-ipc';mountPath='/station-park';subPath='private'}
    $Pod.spec.containers[2].volumeMounts += @(
        @{name='station-park-ipc';mountPath='/station-park';subPath='private';readOnly=$true},
        @{name='station-park-witness';mountPath='/station-park-witness';subPath='private';readOnly=$true}
    )
}

function Start-StationParkCheckpoint($Pod, [string] $Runtime, [string] $Nonce, [string] $RelayScript, [string] $VoicewatchSHA,
        [string] $PreparedChallenge, [switch] $WaitForRelayScope) {
    $name = $Pod.metadata.name
    $raw = Invoke-StationRelayPodShell $name 'voice-switch' 'cat /station-executor/provision.json'
    $provision = $raw | ConvertFrom-Json
    $uuid = '^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
    if ($provision.nonce -cne $Nonce -or $provision.tenant -cnotmatch $uuid -or $provision.attempt -cnotmatch $uuid -or
        $provision.runtime -cnotmatch $uuid -or $provision.switchCore -cnotmatch $uuid -or $provision.adapterBoot -cnotmatch $uuid -or
        $raw -cnotmatch '"deadline":"([0-9T:.Z-]+)"') { throw 'The Park checkpoint lacks the exact station provision.' }
    $deadline = $Matches[1]
    if (!(Get-StationRelayMicros $deadline) -or [DateTimeOffset]::Parse($deadline).UtcDateTime -le [DateTime]::UtcNow) {
        throw 'The original Park checkpoint cutoff is closed.'
    }
    $challenge = if ($PreparedChallenge) { $PreparedChallenge } else { [Guid]::NewGuid().ToString() }
    if ($challenge -cnotmatch $uuid) { throw 'The Park checkpoint challenge is invalid.' }
    $expected = [ordered]@{challenge=$challenge;tenant=$provision.tenant;attempt=$provision.attempt;runtime=$provision.runtime;
        core=$provision.switchCore;generation=$provision.adapterBoot;deadline=$deadline}
    $expectedBody = $expected | ConvertTo-Json -Compress
    $stage = @'
set -eu
test "$(stat -c '%u:%g:%a' /station-relay-control/input)" = 65532:65532:700
test "$(stat -c '%u:%g:%a' /station-park-witness)" = 65532:65532:2750
umask 077
set -C
file=/station-relay-control/input/park-challenge
printf %s '__CHALLENGE__' > "$file.next"
chmod 0400 "$file.next"
mv -T -n "$file.next" "$file"
test ! -e "$file.next"
file=/station-park-witness/scope.json
printf %s '__EXPECTED__' > "$file.next"
chmod 0440 "$file.next"
mv -T -n "$file.next" "$file"
test ! -e "$file.next"
'@
    Invoke-StationRelayPodShell $name 'voice-switch' ($stage.Replace('__CHALLENGE__',$challenge).Replace('__EXPECTED__',$expectedBody)) | Out-Null
    $log = Join-Path $Runtime "$name-park-checkpoint.log"
    $script = $RelayScript.Replace('exec /station-relay-tools/voicewatch station-relay',@'
test ! -e /station-park-witness
test "$(stat -c '%u:%g:%a' /station-park /station-park/control | sort -u)" = 65532:65532:2750
exec /station-relay-tools/voicewatch station-relay-park
'@)
    $process = Start-StationRelayExec $name 'station-relay' $script $log
    if (!$WaitForRelayScope) {
        try {
            [void](Wait-StationRelayMarker $process $log "^STATION_RELAY_PARK_SUBSCRIBED $($provision.attempt)$" 5)
        } catch {
            if (!$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
            $process.Dispose()
            throw
        }
    }
    $witness = @'
set -eu
test "$(id -u):$(id -g)" = 65533:65533
test ! -e /station-relay-input && test ! -e /station-executor && test ! -e /station-pair-db-auth
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
exec /station-relay-tools/voicewatch station-witness-park
'@
    return @{Process=$process;Log=$log;Scope=$expected;Witness=$witness.Replace('__SHA__',$VoicewatchSHA)}
}

function Confirm-StationParkCheckpoint($Pod, $Checkpoint, $NativePark) {
    $name = $Pod.metadata.name
    $scope = $Checkpoint.Scope
    [void](Wait-StationRelayMarker $Checkpoint.Process $Checkpoint.Log "^STATION_RELAY_PARK_AVAILABLE $($scope.attempt)$" 4)
    $reply = @(Invoke-StationRelayPodShell $name 'station-witness' $Checkpoint.Witness)
    if ($reply.Count -ne 1) { throw 'The Park witness did not produce one exact typed observation.' }
    $event = $reply[0] | ConvertFrom-Json
    if (($event.PSObject.Properties.Name -join '|') -cne 'tenant|attempt|runtime|core|generation|park|commitAt' -or
        ($event.park.PSObject.Properties.Name -join '|') -cne 'leg|sequence|rawAt' -or
        $event.tenant -cne $scope.tenant -or $event.attempt -cne $scope.attempt -or $event.runtime -cne $scope.runtime -or
        $event.core -cne $scope.core -or $event.generation -cne $scope.generation -or
        $event.core -cne $NativePark.Groups[1].Value -or $event.park.leg -cne $NativePark.Groups[2].Value -or
        [string] $event.park.sequence -cne $NativePark.Groups[3].Value -or
        (Get-StationRelayMicros $event.park.rawAt) -cne $NativePark.Groups[4].Value -or
        (Get-StationRelayMicros $event.commitAt) -cne $NativePark.Groups[5].Value) {
        throw 'The Park checkpoint differed from the independent native or signed guard observation.'
    }
    Write-Output 'The isolated witness obtained one exact live Park observation before native BYE.'
}

function Confirm-StationParkCheckpointDeniedRoles($Pod, $Checkpoint) {
    $name = $Pod.metadata.name
    $body = $Checkpoint.Scope | ConvertTo-Json -Compress
    $probe = "/station-relay-tools/station-sip -test.run '^TestNativeCallbackStationParkRejectedRead$' -test.v -test.timeout 3s"
    $wrongUser = @(Invoke-StationRelayPodShell $name 'station-relay' "V2_VOICE_CALLBACK_PARK_PROBE=wrong-uid V2_VOICE_CALLBACK_PARK_PROBE_SCOPE='$body' $probe")
    if ($wrongUser -cnotcontains 'PASS') { throw 'The connected wrong-UID Park probe did not pass.' }
    $wrongChallenge = @(Invoke-StationRelayPodShell $name 'station-witness' "V2_VOICE_CALLBACK_PARK_PROBE=wrong-challenge $probe")
    if ($wrongChallenge -cnotcontains 'PASS') { throw 'The wrong-challenge Park probe did not pass.' }
}

function Assert-StationParkCheckpointUnavailable($Pod, [string] $Runtime, $Checkpoint) {
    $name = $Pod.metadata.name
    $log = Join-Path $Runtime "$name-park-unavailable.log"
    $reader = Start-StationRelayExec $name 'station-witness' $Checkpoint.Witness $log
    try {
        if (!$reader.WaitForExit(3500) -or $reader.ExitCode -eq 0 -or (Get-Item -LiteralPath $log).Length -ne 0 -or
            @(Select-String -LiteralPath "$log.err" -SimpleMatch -Pattern 'stat station relay socket: no such file or directory' -CaseSensitive).Count -ne 1) {
            throw "A spent or terminated Park checkpoint exposed evidence. See $log."
        }
    } finally {
        if (!$reader.HasExited) { Stop-Process -Id $reader.Id -ErrorAction SilentlyContinue }
        $reader.Dispose()
    }
}
