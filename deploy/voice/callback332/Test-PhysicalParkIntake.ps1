function Add-StationPhysicalParkIntake($Pod, [string] $Image) {
    foreach ($suffix in @('control','plan','tls','spool')) {
        $Pod.spec.volumes += @{name="recipient-park-proof-$suffix";emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    }
    $init = $Pod.spec.initContainers[0]
    $init.volumeMounts += @(
        @{name='recipient-park-proof-control';mountPath='/setup/recipient-park-proof'},
        @{name='recipient-park-proof-plan';mountPath='/setup/recipient-park-proof-plan'},
        @{name='recipient-park-proof-tls';mountPath='/setup/recipient-park-proof-tls'}
    )
    $init.command[2] += "`n" + @'
mkdir -m 2750 /setup/recipient-park-proof/private
mkdir -m 2750 /setup/recipient-park-proof/private/control
test "$(stat -c '%u:%g:%a' /setup/recipient-park-proof/private/control)" = 65532:65532:2750
mkdir -m 2750 /setup/recipient-park-proof-plan/input /setup/recipient-park-proof-tls/input
'@
    $platform = $Pod.spec.containers | Where-Object name -CEQ 'station-pair-platform'
    $platform.volumeMounts += @(
        @{name='recipient-park-pins';mountPath='/station-recipient-park-pins';readOnly=$true},
        @{name='recipient-park-proof-plan';mountPath='/station-recipient-park-proof-plan'},
        @{name='recipient-park-proof-tls';mountPath='/station-recipient-park-proof-tls'}
    )
    $relay = $Pod.spec.containers | Where-Object name -CEQ 'station-relay'
    $relay.volumeMounts += @(
        @{name='recipient-park-proof-control';mountPath='/station-recipient-park-proof';subPath='private'},
        @{name='recipient-park-proof-plan';mountPath='/station-recipient-park-proof-plan';readOnly=$true}
    )
    $Pod.spec.containers += @{
        name='station-park-proof-reporter';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec','exec sleep 135')
        securityContext=@{runAsUser=65540;runAsGroup=65532;runAsNonRoot=$true;readOnlyRootFilesystem=$true;
            allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}}
        resources=@{requests=@{cpu='25m';memory='8Mi'};limits=@{cpu='250m';memory='64Mi'}}
        volumeMounts=@(
            @{name='recipient-admission-tools';mountPath='/station-recipient-admission-tools';readOnly=$true},
            @{name='recipient-park-proof-control';mountPath='/station-recipient-park-proof';subPath='private';readOnly=$true},
            @{name='recipient-park-proof-plan';mountPath='/station-recipient-park-proof-plan';readOnly=$true},
            @{name='recipient-park-proof-tls';mountPath='/station-recipient-park-proof-tls';readOnly=$true},
            @{name='recipient-park-proof-spool';mountPath='/station-recipient-park-proof-spool'}
        )
    }
}

function Assert-StationPhysicalParkIntake($Pod) {
    $actor = @($Pod.spec.containers | Where-Object name -CEQ 'station-park-proof-reporter')
    $status = @($Pod.status.containerStatuses | Where-Object name -CEQ 'station-park-proof-reporter')
    $imageDigest = ($Pod.spec.containers[0].image -split '@')[-1]
    $mounts = 'recipient-admission-tools,/station-recipient-admission-tools,,1|recipient-park-proof-control,/station-recipient-park-proof,private,1|recipient-park-proof-plan,/station-recipient-park-proof-plan,,1|recipient-park-proof-tls,/station-recipient-park-proof-tls,,1|recipient-park-proof-spool,/station-recipient-park-proof-spool,,0'
    if ($CallbackStationPhysicalBridge) {
        $mounts += '|physical-bridge-plan,/station-physical-bridge-plan,,1|physical-bridge-handoff,/station-physical-bridge-handoff,,0'
    }
    if ($actor.Count -ne 1 -or $status.Count -ne 1 -or !$status[0].ready -or $status[0].restartCount -ne 0 -or
        $status[0].imageID -cnotlike "*@$imageDigest" -or $actor[0].imagePullPolicy -cne 'Never' -or $actor[0].ports -or $actor[0].env -or
        $actor[0].securityContext.runAsUser -ne 65540 -or $actor[0].securityContext.runAsGroup -ne 65532 -or
        !$actor[0].securityContext.runAsNonRoot -or !$actor[0].securityContext.readOnlyRootFilesystem -or
        $actor[0].securityContext.allowPrivilegeEscalation -ne $false -or $actor[0].securityContext.capabilities.drop -cnotcontains 'ALL' -or
        (Get-StationRelayMounts $actor[0]) -cne $mounts) {
        throw 'The physical Park proof reporter escaped its isolated identity or credential boundary.'
    }
}

function Get-StationPhysicalParkReporterScript([string] $VoicewatchSHA, [switch] $Replay) {
    $script = @'
set -eu
test "$(id -u):$(id -g)" = 65540:65532
test ! -e /voice-runtime && test ! -e /station-relay-input && test ! -e /station-recipient-admission-auth
test ! -e /station-pair-db-auth && test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-recipient-admission-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
attempt=0
until test -s /station-recipient-park-proof-plan/input/scope.json && test -s /station-recipient-park-proof-tls/input/tls.key; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 900
    sleep 0.025
done
exec /station-recipient-admission-tools/voicewatch __ACTION__
'@
    $action = if ($Replay) { 'station-recipient-park-proof-replay' } else { 'station-recipient-park-proof-submit' }
    return $script.Replace('__SHA__',$VoicewatchSHA).Replace('__ACTION__',$action)
}

function Confirm-StationPhysicalParkIntake([string] $Name, $Reporter, [string] $Log, $Backend,
        [string] $Nonce, [string] $Attempt, [string] $ProofDigest, [string] $VoicewatchSHA) {
    if ($CallbackStationPhysicalParkIntake -ceq 'preack') {
        Invoke-StationRelayPodShell $Name 'station-park-proof-reporter' 'test ! -e /station-recipient-park-proof-spool/store/envelope.json' | Out-Null
        if (Select-String -LiteralPath $Log -Pattern '^STATION_RECIPIENT_PARK_PROOF_REPORTER_SYNCED ' -Quiet) {
            throw 'The reporter received a proof before the original V5 acknowledgment.'
        }
        return
    }
    [void](Wait-StationRelayMarker $Reporter $Log "^STATION_RECIPIENT_PARK_PROOF_REPORTER_SYNCED $Attempt $ProofDigest$" 4)
    if (!$Reporter.WaitForExit(4000)) { throw 'The physical Park proof reporter did not finish.' }
    $expected = 'stored'
    if ($CallbackStationPhysicalParkIntake -ceq 'loss') {
        if ($Reporter.ExitCode -eq 0 -or (Select-String -LiteralPath $Log -Pattern '^\{' -Quiet)) {
            throw 'The original proof reporter unexpectedly received a response before TLS loss.'
        }
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PARK_PROOF_ACK_DROPPED $Nonce $Attempt $ProofDigest$" 4)
        $lines = @(Invoke-StationRelayPodShell $Name 'station-park-proof-reporter' (Get-StationPhysicalParkReporterScript $VoicewatchSHA -Replay))
        $expected = 'replayed'
    } else {
        if ($Reporter.ExitCode -ne 0) { throw "The physical Park proof was unacknowledged. See $Log." }
        $lines = @(Get-Content -LiteralPath $Log | Where-Object { $_ -cmatch '^\{' })
    }
    if ($lines.Count -ne 1) { throw 'The physical Park proof reporter returned an unexpected acknowledgment count.' }
    $ack = $lines[0] | ConvertFrom-Json
    if (($ack.PSObject.Properties.Name -join '|') -cne 'outcome|digest|recordedAt' -or $ack.outcome -cne $expected -or
        $ack.digest -cne $ProofDigest -or !(Get-StationRelayMicros $ack.recordedAt)) {
        throw 'The proof acknowledgment did not match the original V5 proof digest.'
    }
}
