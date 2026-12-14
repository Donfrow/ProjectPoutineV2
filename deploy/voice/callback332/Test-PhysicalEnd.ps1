function Add-StationPhysicalEnd($Pod, [string] $Image) {
    foreach ($suffix in @('plan','tls','native','spool')) {
        $Pod.spec.volumes += @{name="physical-end-$suffix";emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    }
    $init = $Pod.spec.initContainers[0]
    foreach ($suffix in @('plan','tls','native')) {
        $init.volumeMounts += @{name="physical-end-$suffix";mountPath="/setup/physical-end-$suffix"}
    }
    $init.command[2] += "`n" + @'
for slot in plan tls native; do
    mkdir -m 2750 "/setup/physical-end-$slot/input"
    test "$(stat -c '%u:%g:%a' "/setup/physical-end-$slot/input")" = 65532:65532:2750
done
'@
    $platform = $Pod.spec.containers | Where-Object name -CEQ 'station-pair-platform'
    $platform.volumeMounts += @(
        @{name='physical-end-plan';mountPath='/station-physical-end-plan'},
        @{name='physical-end-tls';mountPath='/station-physical-end-tls'}
    )
    $Pod.spec.containers[0].volumeMounts += @{name='physical-end-native';mountPath='/station-physical-end-native'}
    $Pod.spec.containers += @{
        name='station-physical-end';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec','exec sleep 135')
        securityContext=@{runAsUser=65543;runAsGroup=65532;runAsNonRoot=$true;readOnlyRootFilesystem=$true;
            allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}}
        resources=@{requests=@{cpu='25m';memory='8Mi'};limits=@{cpu='250m';memory='64Mi'}}
        volumeMounts=@(
            @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true},
            @{name='physical-end-plan';mountPath='/station-physical-end-plan';readOnly=$true},
            @{name='physical-end-tls';mountPath='/station-physical-end-tls';readOnly=$true},
            @{name='physical-end-native';mountPath='/station-physical-end-native';readOnly=$true},
            @{name='physical-end-spool';mountPath='/station-physical-end-spool'}
        )
    }
}

function Assert-StationPhysicalEnd($Pod) {
    $worker = @($Pod.spec.containers | Where-Object name -CEQ 'station-physical-end')
    $status = @($Pod.status.containerStatuses | Where-Object name -CEQ 'station-physical-end')
    $digest = ($Pod.spec.containers[0].image -split '@')[-1]
    $mounts = 'station-relay-tools,/station-relay-tools,,1|physical-end-plan,/station-physical-end-plan,,1|physical-end-tls,/station-physical-end-tls,,1|physical-end-native,/station-physical-end-native,,1|physical-end-spool,/station-physical-end-spool,,0'
    if ($worker.Count -ne 1 -or $status.Count -ne 1 -or !$status[0].ready -or $status[0].restartCount -ne 0 -or
        !$status[0].containerID -or $status[0].imageID -cnotlike "*@$digest" -or
        $worker[0].image -cne $Pod.spec.containers[0].image -or $worker[0].imagePullPolicy -cne 'Never' -or
        $worker[0].ports -or $worker[0].env -or $worker[0].envFrom -or $worker[0].volumeDevices -or
        $worker[0].securityContext.runAsUser -ne 65543 -or $worker[0].securityContext.runAsGroup -ne 65532 -or
        !$worker[0].securityContext.runAsNonRoot -or !$worker[0].securityContext.readOnlyRootFilesystem -or
        $worker[0].securityContext.allowPrivilegeEscalation -ne $false -or $worker[0].securityContext.capabilities.drop -cnotcontains 'ALL' -or
        $worker[0].securityContext.capabilities.add -or $worker[0].securityContext.privileged -or
        (Get-StationRelayMounts $worker[0]) -cne $mounts) {
        throw 'The physical End worker escaped its isolated identity or credential boundary.'
    }
}

function Get-StationPhysicalEndScript([string] $VoicewatchSHA, [switch] $Connected, [switch] $Dispatch, [switch] $Packaged) {
    if ($VoicewatchSHA -cnotmatch '^[0-9a-f]{64}$') { throw 'Invalid End worker binary digest.' }
    $script = @'
set -eu
test "$(id -u):$(id -g)" = 65543:65532
test ! -e /voice-runtime && test ! -e /station-executor && test ! -e /station-physical-bridge-native
test ! -e /station-recipient-admission-auth && test ! -e /station-pair-db-auth && test ! -e /station-sip-plan
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
for path in /station-relay-tools /station-physical-end-plan /station-physical-end-tls /station-physical-end-native; do
    awk -v path="$path" '$5 == path && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
done
test "$(sha256sum __WORKER__ | cut -d ' ' -f 1)" = __SHA__
printf 'Physical End worker verified at %s\n' '__WORKER__'
attempt=0
until test -s /station-physical-end-tls/input/tls.key && test -s /station-physical-end-native/input/end-key; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 900
    sleep 0.025
done
if test '__COMMAND__' = 'station-dispatch-physical-end'; then
    umask 077
    printf '%s\n' "$$" > /station-physical-end-spool/.fixture-worker-pid
fi
exec __WORKER__ __COMMAND__
'@
    $command = if ($Dispatch) { 'station-dispatch-physical-end' } elseif ($Connected) { 'station-physical-connected-end' } else { 'station-physical-end' }
    $workerPath = if ($Packaged) { '/opt/freeswitch/bin/voicewatch' } else { '/station-relay-tools/voicewatch' }
    return $script.Replace('__SHA__',$VoicewatchSHA).Replace('__COMMAND__',$command).Replace('__WORKER__',$workerPath)
}

function Stop-StationPhysicalEndDispatchFixture([string] $Name, $Worker) {
    Invoke-StationRelayPodShell $Name 'station-physical-end' @'
set -eu
pid="$(cat /station-physical-end-spool/.fixture-worker-pid)"
case "$pid" in ''|*[!0-9]*) exit 1;; esac
test "$pid" -gt 1
command="$(tr '\000' ' ' < "/proc/$pid/cmdline")"
case "$command" in
    '/station-relay-tools/voicewatch station-dispatch-physical-end '|'/opt/freeswitch/bin/voicewatch station-dispatch-physical-end ') ;;
    *) exit 1;;
esac
kill -KILL "$pid"
'@ | Out-Null
    if (!$Worker.WaitForExit(4000) -or $Worker.ExitCode -eq 0) {
        throw 'The selected disposable End dispatch worker did not exit after the crash signal.'
    }
}

function Get-StationPhysicalConnectedEndScript([string] $CoordinatorSHA, [switch] $ReplyLoss, [switch] $RetireFirst) {
    if ($CoordinatorSHA -cnotmatch '^[0-9a-f]{64}$') { throw 'Invalid connected End fixture binary digest.' }
    $script = @'
set -eu
test "$(id -u):$(id -g)" = 65543:65532
test ! -e /voice-runtime && test ! -e /station-executor && test ! -e /station-physical-bridge-native
test ! -e /station-pair-db-auth && test ! -e /station-sip-plan
test ! -e /station-physical-connected-native && test ! -e /station-physical-connected-tls
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
for path in /station-relay-tools /station-physical-end-plan /station-physical-end-native; do
    awk -v path="$path" '$5 == path && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
done
test "$(sha256sum /station-relay-tools/terminal-custody-qa | cut -d ' ' -f 1)" = __SHA__
export V2_CALLBACK_PHYSICAL_CONNECTED_END_QA=1
export V2_CALLBACK_PHYSICAL_CONNECTED_END_REPLY_LOSS_QA=__LOSS__
export V2_CALLBACK_PHYSICAL_CONNECTED_END_RETIRE_FIRST_QA=__RETIRE__
exec /station-relay-tools/terminal-custody-qa -test.run '^(TestStationConnectedEndLostAckHidesFrame|TestStationPhysicalConnectedEndNativeFixture)$' -test.v -test.timeout 55s
'@
    return $script.Replace('__SHA__',$CoordinatorSHA).Replace('__LOSS__',$(if ($ReplyLoss) { '1' } else { '0' })).
        Replace('__RETIRE__',$(if ($RetireFirst) { '1' } else { '0' }))
}

function Send-StationPhysicalConnectedEndBarrier([string] $Name, [string] $Nonce) {
    if ($Nonce -cnotmatch '^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$') { throw 'Invalid connected End barrier nonce.' }
    $gate = '/station-physical-end-plan/input/connected-end-go'
    Invoke-StationRelayPodShell $Name 'station-pair-platform' "umask 027; set -C; printf '%s\n' '$Nonce' > '$gate.next'; chmod 0440 '$gate.next'; mv -T -n '$gate.next' '$gate'; test ! -e '$gate.next'" | Out-Null
}

function Confirm-StationPhysicalConnectedEnd([string] $Name, $Coordinator, [string] $CoordinatorLog,
        $Worker, [string] $WorkerLog, $Adapter, [string] $AdapterLog, $Chrome, [string] $BrowserLog,
        [string] $Nonce, [string] $Attempt, [string] $Core, [string] $LegA, [string] $LegB) {
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    foreach ($id in @($Nonce,$Attempt,$Core,$LegA,$LegB)) {
        if ($id -cnotmatch "^$uuid$") { throw 'Invalid native connected End fixture scope.' }
    }
    $connected = Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_CONNECTED_AFTER_SETUP $Attempt ($uuid)$" 1
    $lease = $connected.Groups[1].Value
    if ($Chrome.HasExited -or $Adapter.HasExited -or
        (Select-String -LiteralPath $BrowserLog -Pattern '^CALLBACK_BROWSER_CONNECTED_END_CLOSE ' -Quiet) -or
        (Select-String -LiteralPath $AdapterLog -Pattern '^STATION_BROWSER_ADAPTER_(CLOSED|OWNER_LEASE_ABORT) ' -Quiet)) {
        throw 'The original browser or adapter stopped before the native connected End was armed.'
    }
    $gate = '/station-handoff/control/connected-end'
    Invoke-StationRelayPodShell $Name 'voice-switch' "umask 077; set -C; printf '%s\n' '$Nonce' > '$gate.next'; mv -T -n '$gate.next' '$gate'; test ! -e '$gate.next'" | Out-Null
    [void](Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_CONNECTED_END_OBSERVING $Nonce $Core $LegA $LegB$" 4)
    Send-StationPhysicalConnectedEndBarrier $Name $Nonce
    $micros = '([1-9][0-9]*)'
    [void](Wait-StationRelayMarker $Worker $WorkerLog "^STATION_PHYSICAL_CONNECTED_END_NEGATIVES $Nonce $Attempt$" 5)
    $commit = Wait-StationRelayMarker $Worker $WorkerLog "^STATION_PHYSICAL_CONNECTED_END_COMMITTED $Nonce $Attempt ($uuid) $micros$" 5
    $request = $commit.Groups[1].Value
    if ($CallbackStationPhysicalConnectedEndReplyLoss) {
        [void](Wait-StationRelayMarker $Worker $WorkerLog "^STATION_PHYSICAL_CONNECTED_END_ACK_LOST $Nonce $Attempt $request$" 4)
    }
    [void](Wait-StationRelayMarker $Worker $WorkerLog "^STATION_PHYSICAL_CONNECTED_END_REPLAYED $Nonce $Attempt $request$" 4)
    Assert-StationExecutorExit $Worker $WorkerLog 'TestStationPhysicalConnectedEndNativeFixture'
    [void](Wait-StationRelayMarker $Coordinator $CoordinatorLog "^STATION_PHYSICAL_CONNECTED_END_TERMINAL $Nonce $LegA $LegB $micros $micros$" 7)
    [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_CONNECTED_END $Attempt$" 10)
    [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_CONNECTED_END_CLOSE $Attempt $lease (transport|poll|lease|reservation|at-cutoff) $micros $micros$" 1)
    Write-Output 'Native End after setup drained the original pair. Exact replay preserved the one committed result.'
}

function Confirm-StationPhysicalConnectedEndRetired([string] $Name, $Worker, [string] $WorkerLog,
        [string] $Nonce, [string] $Attempt) {
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    Send-StationPhysicalConnectedEndBarrier $Name $Nonce
    [void](Wait-StationRelayMarker $Worker $WorkerLog "^STATION_PHYSICAL_CONNECTED_END_RETIRE_DENIED $Nonce $Attempt $uuid$" 5)
    Assert-StationExecutorExit $Worker $WorkerLog 'TestStationPhysicalConnectedEndNativeFixture'
    if (Select-String -LiteralPath $WorkerLog -Pattern '^STATION_PHYSICAL_CONNECTED_END_(COMMITTED|REPLAYED) ' -Quiet) {
        throw 'A connected End unexpectedly gained authority after retirement.'
    }
    Write-Output 'After signed retirement drained the original pair, the same lease could not authorize a native End.'
}

function Confirm-StationPhysicalEnd([string] $Name, $Worker, [string] $WorkerLog, $Backend, $Chrome,
        [string] $BrowserLog, [string] $Nonce, [string] $Attempt, [ValidateSet('live','loss')][string] $Mode,
        [string] $Station, [string] $Recipient, [string] $DispatchTenant) {
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    $requested = Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_END_REQUESTED $Nonce $Attempt ($uuid)$" 5
    $request = $requested.Groups[1].Value
    $spool = '/station-physical-end-spool/store'
    if ($DispatchTenant) {
        if ($DispatchTenant -cnotmatch "^$uuid$") { throw 'Invalid disposable End dispatcher tenant.' }
        $spool = "/station-physical-end-spool/${DispatchTenant}_$Attempt"
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_END_DISPATCH_VERIFIED $Nonce $Attempt $request$" 5)
    }
    [void](Wait-StationRelayMarker $Worker $WorkerLog "^STATION_PHYSICAL_END_CLAIM_SPENT $Attempt $request$" 5)
    if ($Mode -ceq 'loss') {
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_END_CLAIM_DROPPED $Nonce $Attempt $request$" 5)
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_END_CLAIM_REPLAYED $Nonce $Attempt $request$" 5)
        if ($DispatchTenant) {
            [void](Wait-StationRelayMarker $Worker $WorkerLog "^STATION_PHYSICAL_END_DISPATCH_CLAIM_UNCONFIRMED $Attempt $request$" 5)
        } else {
            Assert-StationRelayRejected $Worker $WorkerLog 'physical callback End did not receive an exact acknowledgment'
        }
        if (Select-String -LiteralPath $WorkerLog -Pattern '^STATION_PHYSICAL_END_NATIVE_COMMITTED ' -CaseSensitive -Quiet) {
            throw 'The End worker reached native execution after losing the first committed claim response.'
        }
        $audit = "test -s '$spool/.claim-started.json' && test ! -e '$spool/.native-spent'"
        Invoke-StationRelayPodShell $Name 'station-physical-end' $audit | Out-Null
        Confirm-StationPhysicalEndPairVisibility $Name $Station $Recipient 'true'
    } else {
        [void](Wait-StationRelayMarker $Worker $WorkerLog "^STATION_PHYSICAL_END_NATIVE_COMMITTED $Attempt $request [1-9][0-9]*$" 5)
        if (!$DispatchTenant -and (!$Worker.WaitForExit(3500) -or $Worker.ExitCode -ne 0)) {
            throw "The physical End worker did not finish its sole committed command. See $WorkerLog."
        }
        $audit = 'test "$(cat __SPOOL__/.native-spent)" = __REQUEST__'
        Invoke-StationRelayPodShell $Name 'station-physical-end' ($audit.Replace('__SPOOL__',$spool).Replace('__REQUEST__',$request)) | Out-Null
    }
    [void](Wait-StationRelayMarker $Chrome $BrowserLog "^CALLBACK_BROWSER_PHYSICAL_END $Attempt$" 5)
}

function Confirm-StationPhysicalEndPairVisibility([string] $Name, [string] $Station, [string] $Recipient,
        [ValidateSet('true','false')][string] $Expected) {
    $uuid = '^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
    if ($Station -cnotmatch $uuid -or $Recipient -cnotmatch $uuid -or $Station -ceq $Recipient) {
        throw 'The physical End pair does not match its original two leg IDs.'
    }
    $script = @'
set -eu
pair_matches() {
    for leg in '__STATION__' '__RECIPIENT__'; do
        test "$(/opt/freeswitch/bin/fs_cli -n -x "uuid_exists $leg" voice-switch)" = '__EXPECTED__' || return 1
    done
}
attempt=0
until pair_matches; do
    attempt=$((attempt + 1))
    test '__EXPECTED__' = false && test "$attempt" -lt 12
    sleep 0.025
done
'@
    $script = $script.Replace('__STATION__',$Station).Replace('__RECIPIENT__',$Recipient).Replace('__EXPECTED__',$Expected)
    Invoke-StationRelayPodShell $Name 'voice-switch' $script | Out-Null
}
