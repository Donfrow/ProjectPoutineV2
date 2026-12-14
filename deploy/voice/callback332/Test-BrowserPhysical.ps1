function Install-StationBrowserAdapter([string] $Name, [string] $Runtime) {
    $binary = Join-Path $Runtime "$Name-browsermedia"
    $originalCache = $env:GOMODCACHE
    Push-Location -LiteralPath (Join-Path $root 'deploy/voice/browsermedia')
    try {
        $env:GOMODCACHE = Join-Path $Runtime 'webrtc-transport/modules'
        & go.exe build -mod=readonly -trimpath -o $binary .
        if ($LASTEXITCODE -ne 0) { throw 'Could not build untagged callback browsermedia.' }
    } finally {
        $env:GOMODCACHE = $originalCache
        Pop-Location
    }
    try {
        $sha = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
        Invoke-Kube -n $namespace cp "bin/projectpoutine-v2/$Name-browsermedia" "${Name}:/station-relay-tools/browsermedia" -c voice-switch | Out-Null
        Invoke-StationRelayPodShell $Name 'voice-switch' 'chmod 0550 /station-relay-tools/browsermedia' | Out-Null
        return $sha
    } finally {
        if (Test-Path -LiteralPath $binary -PathType Leaf) { Remove-Item -LiteralPath $binary }
    }
}

function Invoke-StationBrowserPhysicalScenario($Pod, [string] $Runtime, [string] $Mode, $Backend,
        [string] $VoicewatchSHA, [string] $CoordinatorScript, [string] $RelayScript, [string] $WitnessScript, [string] $CoordinatorSHA, $RecipientActors) {
    $name = $Pod.metadata.name
    $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
    $number = '[1-9][0-9]*'
    $sha = '[0-9a-f]{64}'
    $children = @()
    $proofActors = $null
    $custody = $null
    $checkpoint = $null
    $parkProofReporter = $null
    $parkProofReporterLog = Join-Path $Runtime "$name-park-proof-reporter.log"
    $bridgeBroker = $null
    $bridgeBrokerLog = Join-Path $Runtime "$name-physical-bridge-broker.log"
    $pickupReporter = $null
    $pickupReporterLog = Join-Path $Runtime "$name-physical-pickup-native.log"
    $connectedWorker = $null
    $connectedWorkerLog = Join-Path $Runtime "$name-physical-connected-worker.log"
    $endWorker = $null
    $endWorkerLog = Join-Path $Runtime "$name-physical-end-worker.log"
    $coordinatorLog = Join-Path $Runtime "$name-browser-coordinator.log"
    $relayLog = Join-Path $Runtime "$name-browser-relay.log"
    $executorLog = Join-Path $Runtime "$name-browser-executor.log"
    $replayLog = Join-Path $Runtime "$name-browser-executor-replay.log"
    $adapterLog = Join-Path $Runtime "$name-browser-adapter.log"
    $browserLog = Join-Path $Runtime "$name-browser-chrome.log"
    $forwardLog = Join-Path $Runtime "$name-browser-forward.log"
    $mediaForwardLog = Join-Path $Runtime "$name-browser-media-forward.log"
    $readinessLog = Join-Path $Runtime "$name-browser-readiness-clock.log"
    $cpuLog = Join-Path $Runtime "$name-station-pair-cpu.log"
    $endReadyFile = Join-Path $Runtime "$name-browser-connected-end-ready"
    $work = @('--kubeconfig',('"' + $kubeconfig + '"'),'--context',$context,'-n',$namespace)
    $adapterLoss = $CallbackStationPhysicalConnectedMedia -ceq 'adapter-loss'
    $generationRetire = $CallbackStationPhysicalConnectedMedia -ceq 'generation-retire'
    $execute = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /station-browser-adapter-tls && test ! -e /station-pair-db-auth && test ! -e /station-pair-witness
test "$(sha256sum /station-relay-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
exec /station-relay-tools/voicewatch station-execute
'@
    $execute = $execute.Replace('__SHA__',$VoicewatchSHA)
    $adapterScript = @'
set -eu
test "$(id -u):$(id -g)" = 65534:65534
test ! -e /station-executor && test ! -e /station-relay-input && test ! -e /voice-runtime
test ! -e /station-pair-executor && test ! -e /station-pair-witness && test ! -e /station-pair-db-auth
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
for path in /station-handoff /station-sip-plan /station-browser-adapter-tls; do
    awk -v path="$path" '$5 == path && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
done
test "$(sha256sum __ADAPTER__ | cut -d ' ' -f 1)" = __SHA__
printf 'Callback browser adapter verified at %s\n' '__ADAPTER__'
exec __ADAPTER__ callback-station
'@
    $relayBarrier = @'
attempt=0
until test -s /station-relay-input/scope.json && test -s /station-relay-input/esl-password; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 500
    sleep 0.08
done
'@
    try {
        $existing = [Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners() |
            Where-Object { $_.Port -in @(29343,28572) }
        if ($existing) { throw 'A local process already controls a browser qualification port.' }
        if ($packagedCallbackTools) {
            $adapterSHA = $PackagedCallbackBrowserSHA
            $adapterScript = $adapterScript.Replace('__ADAPTER__','/opt/freeswitch/bin/browsermedia')
            Invoke-StationRelayPodShell $name 'voice-switch' @'
set -eu
for target in /opt/freeswitch/bin/freeswitch /opt/freeswitch/mod/mod_commands.so /opt/freeswitch/mod/mod_sofia.so; do
    loaded="$(ldd "$target")"
    if printf '%s\n' "$loaded" | grep -q 'not found'; then exit 1; fi
    printf '%s\n' "$loaded" | grep -q '/opt/freeswitch/lib/libfreeswitch.so'
done
'@ | Out-Null
            Write-Output 'Packaged FreeSWITCH and both replaced modules resolved their shared libraries.'
        } else {
            $adapterSHA = Install-StationBrowserAdapter $name $Runtime
            $adapterScript = $adapterScript.Replace('__ADAPTER__','/station-relay-tools/browsermedia')
        }
        if ($CallbackStationRecipientProof) {
            Confirm-StationRelayNativePod $Pod
            $proofActors = Start-StationRecipientProofActors $name $Runtime $VoicewatchSHA
            $children += @($proofActors.Witness,$proofActors.Controller)
        }
        if ($naturalPhysicalWrap) {
            $CoordinatorScript = "export V2_CALLBACK_NATURAL_RECIPIENT_HANGUP_QA=1`n$CoordinatorScript"
        }
        if ($adapterLoss) {
            $CoordinatorScript = "export V2_CALLBACK_PHYSICAL_ADAPTER_LOSS_QA=1`n$CoordinatorScript"
        }
        if ($generationRetire) {
            $CoordinatorScript = "export V2_CALLBACK_PHYSICAL_GENERATION_RETIRE_QA=1`n$CoordinatorScript"
        }
        if ($CallbackStationPhysicalConnectedEndAuthority -or ($joinedConnectedEnd -and $generationRetire)) {
            $CoordinatorScript = "export V2_CALLBACK_PHYSICAL_CONNECTED_END_AUTHORITY_QA=1`n$CoordinatorScript"
        }
        if ($postSetupNativeEnd) {
            $CoordinatorScript = "export V2_CALLBACK_PHYSICAL_CONNECTED_END_QA=1`n$CoordinatorScript"
        }
        if ($CallbackStationPhysicalConnectedEndRetireFirst) {
            $CoordinatorScript = "export V2_CALLBACK_PHYSICAL_CONNECTED_END_RETIRE_FIRST_QA=1`n$CoordinatorScript"
        }
        $coordinator = Start-StationRelayExec $name 'voice-switch' $CoordinatorScript $coordinatorLog
        $children += $coordinator
        $nonce = (Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PAIR_NATIVE_READY ($uuid)$" 8).Groups[1].Value
        if ($adapterLoss) {
            if ($CoordinatorSHA -cnotmatch "^$sha$") { throw 'Invalid adapter-loss supervisor binary digest.' }
            $supervisor = @'
test "$(sha256sum /station-relay-tools/terminal-custody-qa | cut -d ' ' -f 1)" = __QA_SHA__
export V2_CALLBACK_PHYSICAL_ADAPTER_LOSS_QA=1 V2_CALLBACK_PHYSICAL_ADAPTER_LOSS_NONCE=__NONCE__ V2_CALLBACK_PHYSICAL_ADAPTER_LOSS_SHA=__SHA__
exec /station-relay-tools/terminal-custody-qa -test.run '^TestStationPhysicalAdapterLossSupervisor$' -test.v -test.timeout 45s
'@
            $adapterScript = $adapterScript.Replace('exec /station-relay-tools/browsermedia callback-station',
                $supervisor.Replace('__QA_SHA__',$CoordinatorSHA).Replace('__NONCE__',$nonce))
        }
        $forward = Start-CallbackBrowserForward $work $name $forwardLog
        $children += $forward
        $mediaForward = Start-Process -FilePath $kubectl -ArgumentList ($work + @('port-forward','--address','127.0.0.1',"pod/$name",'28572:28572')) `
            -WindowStyle Hidden -PassThru -RedirectStandardOutput $mediaForwardLog -RedirectStandardError "$mediaForwardLog.err"
        $null = $mediaForward.Handle
        $children += $mediaForward
        $tenant = Wait-StationBrowser $Backend.Process $forward $Backend.Log $forwardLog 1
        [void](Wait-StationRelayMarker $mediaForward $mediaForwardLog '^Forwarding from 127\.0\.0\.1:28572' 5)
        $waitingRelayScript = "set -eu`n" + $relayBarrier + "`n" + $RelayScript
        $relay = Start-StationRelayExec $name 'station-relay' $waitingRelayScript $relayLog
        $children += $relay
        if ($CallbackStationPhysicalCustody) {
            $custody = Start-StationPhysicalCustodyActors $name $Runtime $VoicewatchSHA $CoordinatorSHA $waitingRelayScript
            $children += $custody.Processes
        }
        if ($CallbackStationPhysicalParkIntake) {
            $parkProofReporter = Start-StationRelayExec $name 'station-park-proof-reporter' `
                (Get-StationPhysicalParkReporterScript $VoicewatchSHA) $parkProofReporterLog
            $children += $parkProofReporter
        }
        if ($CallbackStationPhysicalBridge) {
            $bridgeScript = Get-StationPhysicalBridgeScript $VoicewatchSHA $CoordinatorSHA
            if ($CallbackStationPhysicalPickup) {
                $bridgeScript = "export V2_CALLBACK_PHYSICAL_PICKUP_NATIVE=1`n$bridgeScript"
            }
            $bridgeBroker = Start-StationRelayExec $name 'station-physical-bridge' `
                $bridgeScript $bridgeBrokerLog
            $children += $bridgeBroker
        }
        if ($CallbackStationPhysicalPickup) {
            $pickupReporter = Start-StationRelayExec $name 'station-physical-pickup-native' `
                (Get-StationPhysicalPickupReporterScript $VoicewatchSHA) $pickupReporterLog
            $children += $pickupReporter
            $adapterScript = "export V2_CALLBACK_PHYSICAL_PICKUP_MEDIA=1`n$adapterScript"
        }
        if ($CallbackStationPhysicalConnectedMedia) {
            $connectedWorker = Start-StationRelayExec $name 'station-physical-connected' `
                (Get-StationPhysicalConnectedScript $VoicewatchSHA $CoordinatorSHA $CallbackStationPhysicalConnectedMedia) $connectedWorkerLog
            $children += $connectedWorker
        }
        if ($CallbackStationPhysicalEnd -or $joinedConnectedEnd) {
            Assert-StationPhysicalEnd $Pod
            $endSHA = if ($packagedCallbackTools) { $PackagedPhysicalEndWorkerSHA } else { $VoicewatchSHA }
            $endWorkerScript = Get-StationPhysicalEndScript $endSHA -Connected:$joinedConnectedEnd `
                -Dispatch:$CallbackStationPhysicalEndDispatch -Packaged:$packagedCallbackTools
            $endWorker = Start-StationRelayExec $name 'station-physical-end' $endWorkerScript $endWorkerLog
            $children += $endWorker
        }
        if ($postSetupNativeEnd -and !$joinedConnectedEnd) {
            Assert-StationPhysicalEnd $Pod
            $workerScript = Get-StationPhysicalConnectedEndScript $CoordinatorSHA -ReplyLoss:$CallbackStationPhysicalConnectedEndReplyLoss `
                -RetireFirst:$CallbackStationPhysicalConnectedEndRetireFirst
            $connectedEndWorker = Start-StationRelayExec $name 'station-physical-end' `
                $workerScript $endWorkerLog
            $children += $connectedEndWorker
        }
        $terminalWrap = $null
        if ($CallbackStationPhysicalWrap) {
            $terminalWrap = Start-StationPhysicalTerminalWrap $name $Runtime $VoicewatchSHA
            $children += $terminalWrap.Process
        }
        $probe = Join-Path $root 'deploy/voice/callback332/browser-station-qa.cjs'
        $browserMode = if ($CallbackStationPhysicalBridge -cin @('live','native-ack-loss')) { 'browser-physical-bridge' } else { $Mode }
        if ($CallbackStationPhysicalPickup) {
            $browserMode = if ($CallbackStationPhysicalPickup -ceq 'one-way') { 'browser-physical-pickup-one-way' } else { 'browser-physical-pickup' }
        }
        if ($CallbackStationPhysicalConnectedMedia) {
            $browserMode = switch ($CallbackStationPhysicalConnectedMedia) {
                'claim-loss' { 'browser-physical-connected-claim-loss' }
                'native-ack-loss' { 'browser-physical-connected-native-ack-loss' }
                'adapter-loss' { 'browser-physical-connected-adapter-loss' }
                'generation-retire' { 'browser-physical-connected-generation-retire' }
                'end-after-setup' {
                    if ($CallbackStationPhysicalConnectedEndRetireFirst) { 'browser-physical-connected-generation-retire' }
                    else { 'browser-physical-connected-end' }
                }
                default { 'browser-physical-connected' }
            }
        }
        if ($CallbackStationPhysicalEnd) {
            $browserMode = if ($CallbackStationPhysicalEnd -ceq 'loss') { 'browser-physical-end-claim-loss' } else { 'browser-physical-end' }
        }
        if ($CallbackStationPhysicalComplete) {
            $browserMode = if ($CallbackStationPhysicalComplete -ceq 'loss') { 'browser-physical-complete-loss' } else { 'browser-physical-complete' }
        }
        if ($joinedConnectedEnd) {
            $browserMode = if ($generationRetire) { 'browser-physical-connected-agent-end-claim-loss' } else { 'browser-physical-connected-agent-end' }
        }
        $browserArgs = @(('"' + $probe + '"'),'https://localhost:29343',$tenant,$browserMode)
        if ($joinedConnectedEnd) { $browserArgs += ('"' + $endReadyFile + '"') }
        $chrome = Start-Process -FilePath (Get-Command node.exe).Source `
            -ArgumentList $browserArgs `
            -WindowStyle Hidden -PassThru -RedirectStandardOutput $browserLog -RedirectStandardError "$browserLog.err"
        $null = $chrome.Handle
        $children += $chrome
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_PAIR_BACKEND_READY $nonce$" 12)
        [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_EXECUTOR_PROVISIONED $nonce$" 7)
        $attempt = (Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_BACKEND_PREPARED $nonce ($uuid)$" 10).Groups[1].Value
        $dispatchTenant = ''
        if ($CallbackStationPhysicalEndDispatch) {
            $endScope = Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_END_DISPATCH_SCOPE $nonce ($uuid) ($uuid)$" 4
            $dispatchTenant = $endScope.Groups[1].Value
            $dispatchReady = "^STATION_PHYSICAL_END_DISPATCH_READY $dispatchTenant $($endScope.Groups[2].Value)$"
            $dispatchScan = "^STATION_PHYSICAL_END_DISPATCH_FIRST_SCAN_COMPLETE $dispatchTenant $($endScope.Groups[2].Value)$"
            [void](Wait-StationRelayMarker $endWorker $endWorkerLog $dispatchReady 4)
            [void](Wait-StationRelayMarker $endWorker $endWorkerLog $dispatchScan 4)
            Stop-StationPhysicalEndDispatchFixture $name $endWorker
            $endWorkerLog = Join-Path $Runtime "$name-physical-end-worker-restarted.log"
            $endWorker = Start-StationRelayExec $name 'station-physical-end' $endWorkerScript $endWorkerLog
            $children += $endWorker
            [void](Wait-StationRelayMarker $endWorker $endWorkerLog $dispatchReady 4)
        } elseif ($endWorker) {
            [void](Wait-StationRelayMarker $endWorker $endWorkerLog '^STATION_PHYSICAL_END_WAITING$' 4)
        }
        if ($postSetupNativeEnd -and !$joinedConnectedEnd) {
            [void](Wait-StationRelayMarker $connectedEndWorker $endWorkerLog '^STATION_PHYSICAL_CONNECTED_END_WAITING$' 4)
        }
        if ($connectedWorker) {
            [void](Wait-StationRelayMarker $connectedWorker $connectedWorkerLog '^STATION_PHYSICAL_CONNECTED_WAITING$' 5)
        }
        if ($CallbackStationRecipientProof) {
            $recipientStage = Invoke-StationRelayPodShell $name 'station-pair-platform' 'cat /station-pair-control/recipient-stage.json' | ConvertFrom-Json
            if (($recipientStage.PSObject.Properties.Name -join '|') -cne 'attempt|challenge' -or
                $recipientStage.attempt -cne $attempt -or $recipientStage.challenge -cnotmatch "^$uuid$") {
                throw 'The recipient witness staging did not match the exact original browser attempt.'
            }
            $checkpoint = Start-StationParkCheckpoint $Pod $Runtime $nonce $waitingRelayScript $VoicewatchSHA -PreparedChallenge $recipientStage.challenge -WaitForRelayScope
            $children += $checkpoint.Process
        }
        if ($parkProofReporter -and !$connectedWorker) {
            [void](Wait-StationRelayMarker $parkProofReporter $parkProofReporterLog "^STATION_RECIPIENT_PARK_PROOF_REPORTER_WAITING $attempt$" 3)
        }
        if ($bridgeBroker -and !$connectedWorker) {
            [void](Wait-StationRelayMarker $bridgeBroker $bridgeBrokerLog "^STATION_PHYSICAL_BRIDGE_GRANT_WAITING $attempt$" 3)
        }
        if ($pickupReporter -and !$connectedWorker) {
            [void](Wait-StationRelayMarker $pickupReporter $pickupReporterLog "^STATION_PHYSICAL_PICKUP_NATIVE_REPORTER_READY $uuid$" 3)
        }
        if ($CallbackStationPhysicalCPUHeadroom) { Write-StationPairCPUSample $name 'before-adapter' $cpuLog }
        $adapter = Start-StationRelayExec $name 'station-sip' ($adapterScript.Replace('__SHA__',$adapterSHA)) $adapterLog
        $children += $adapter
        if ($adapterLoss) {
            [void](Wait-StationRelayMarker $adapter $adapterLog "^STATION_PHYSICAL_ADAPTER_LOSS_ARMED $nonce$" 4)
        }
        [void](Wait-StationRelayMarker $adapter $adapterLog "^STATION_BROWSER_ADAPTER_LISTENING $nonce$" 4)
        $ready = Wait-StationRelayMarker $adapter $adapterLog "^STATION_BROWSER_ADAPTER_READY $nonce $attempt ($uuid) ($number) ($number)$" 15
        $deadline = [DateTime]::new(621355968000000000 + 10 * [long] $ready.Groups[2].Value,[DateTimeKind]::Utc)
        $readyBy = [DateTime]::new(621355968000000000 + 10 * [long] $ready.Groups[3].Value,[DateTimeKind]::Utc)
        if ($readyBy -gt $deadline -or $readyBy -le [DateTime]::UtcNow) { throw 'The exact adapter readiness already expired.' }
        "Adapter ready checked $([DateTime]::UtcNow.ToString('o')) / $($readyBy.ToString('o'))" | Add-Content -LiteralPath $readinessLog
        $executor = Start-StationRelayExec $name 'voice-switch' $execute $executorLog
        $children += $executor
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_PAIR_DB_CLAIM_COMMITTED $nonce $($ready.Groups[2].Value)$" 5)
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_DB_READY $nonce $attempt $($ready.Groups[3].Value)$" 5)
        if ($connectedWorker) {
            [void](Wait-StationRelayMarker $parkProofReporter $parkProofReporterLog "^STATION_RECIPIENT_PARK_PROOF_REPORTER_WAITING $attempt$" 3)
            [void](Wait-StationRelayMarker $bridgeBroker $bridgeBrokerLog "^STATION_PHYSICAL_BRIDGE_GRANT_WAITING $attempt$" 3)
            [void](Wait-StationRelayMarker $pickupReporter $pickupReporterLog "^STATION_PHYSICAL_PICKUP_NATIVE_REPORTER_READY $uuid$" 3)
        }
        $digest = (Wait-StationRelayMarker $executor $executorLog "^STATION_EXECUTOR_RELAY_SCOPE $nonce ($sha)$" 5).Groups[1].Value
        $identity = Wait-StationRelayMarker $relay $relayLog "^STATION_RELAY_PROCESS ($number) ($number)$" 5
        [void](Wait-StationRelayMarker $relay $relayLog '^station relay subscribed$' 5)
        [void](Wait-StationRelayMarker $relay $relayLog "^STATION_RELAY_SCOPE $digest$" 5)
        if ($checkpoint) {
            [void](Wait-StationRelayMarker $checkpoint.Process $checkpoint.Log "^STATION_RELAY_PARK_SUBSCRIBED $attempt$" 4)
        }
        if ($custody) {
            [void](Wait-StationRelayMarker $custody.Writer $custody.WriterLog "^STATION_TERMINAL_WRITER_LISTENING $attempt$" 3)
            [void](Wait-StationRelayMarker $custody.Relay $custody.RelayLog "^STATION_TERMINAL_RELAY_READY $attempt$" 3)
        }
        if ($CallbackStationPhysicalAdmission) {
            [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PHYSICAL_RECIPIENT_LISTENING $nonce$" 3)
            [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PHYSICAL_RECIPIENT_SIGNER_READY $nonce $attempt$" 3)
            [void](Wait-StationRelayMarker $custody.Admission $custody.AdmissionLog "^STATION_PHYSICAL_ADMISSION_READY $attempt$" 3)
        }
        "Subscriptions checked $([DateTime]::UtcNow.ToString('o'))" | Add-Content -LiteralPath $readinessLog
        Confirm-StationExecutorSubscriber $Pod ($identity.Groups[1].Value) ($identity.Groups[2].Value) -SkipPodRefresh:([bool] $proofActors)
        "Subscriber identity checked $([DateTime]::UtcNow.ToString('o'))" | Add-Content -LiteralPath $readinessLog

        if ($Mode -ceq 'browser-stale-ready') {
            while ([DateTime]::UtcNow -lt $readyBy -and !$adapter.HasExited) { Start-Sleep -Milliseconds 50 }
            Assert-StationRelayRejected $adapter $adapterLog 'protected callback browser did not receive its one-use station handoff'
            if ($readyBy -gt [DateTime]::UtcNow) { throw 'The withheld readiness case did not reach the original adapter cutoff.' }
            Set-StationExecutorSignal $name 'ready' $nonce $digest
            Assert-StationRelayRejected $executor $executorLog 'station executor readiness was not qualified before native setup'
            if ((Select-String -LiteralPath $executorLog -Pattern '^STATION_EXECUTOR_(ARMED|HANDOFF) ' -Quiet) -or
                (Select-String -LiteralPath $adapterLog -Pattern '^STATION_BROWSER_ADAPTER_ESTABLISHED ' -Quiet)) {
                throw 'The expired browser qualification reached native Arm, handoff or SIP establishment.'
            }
            Set-StationRelayBarrier $name 'rejected' $nonce
            [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_RELAY_NO_DISPATCH $nonce$" 6)
            Set-StationExecutorSignal $name 'no-dispatch' $nonce
            [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_PAIR_EXECUTOR_HELD $nonce$" 7)
        } else {
            if ($readyBy -le [DateTime]::UtcNow) { throw 'Relay verification missed the original browser readiness window.' }
            Set-StationExecutorSignal $name 'ready' $nonce $digest
            "Executor acknowledged $([DateTime]::UtcNow.ToString('o'))" | Add-Content -LiteralPath $readinessLog
            [void](Wait-StationRelayMarker $executor $executorLog "^STATION_EXECUTOR_HANDOFF $nonce$" 5)
            if (!$executor.WaitForExit(3500) -or $executor.ExitCode -ne 0) { throw "The station executor did not finish. See $executorLog." }
            [void](Wait-StationRelayMarker $adapter $adapterLog "^STATION_BROWSER_ADAPTER_ESTABLISHED $nonce$" 6)
            $park = Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_RELAY_PARKED $nonce ($uuid) ($uuid) ($number) ($number) ($number)$" 6
            if ($custody) { Confirm-StationPhysicalCustody $name $custody $attempt $park $VoicewatchSHA $CoordinatorSHA }
            if ($CallbackStationPhysicalTransfer) { Confirm-StationPhysicalTransfer $custody $Backend $nonce $attempt $park $readyBy }
            if ($proofActors) {
                Confirm-StationRecipientProof $name $proofActors $readyBy -DeferReplay:([bool]$pickupReporter)
                if (!$checkpoint.Process.WaitForExit(3500) -or $checkpoint.Process.ExitCode -ne 0) {
                    throw "The one-use live Park relay did not finish. See $($checkpoint.Log)."
                }
            }
            [void](Wait-StationRelayMarker $chrome $browserLog "^CALLBACK_BROWSER_PHYSICAL_MEDIA $attempt$" 5)
            if ($naturalPhysicalWrap) {
                [void](Wait-StationRelayMarker $chrome $browserLog "^CALLBACK_BROWSER_PHYSICAL_PICKUP $attempt$" 5)
                [void](Wait-StationRelayMarker $custody.Writer $custody.WriterLog "^STATION_PHYSICAL_TERMINAL_V6_ANCHORED $attempt $sha$" 3)
                $peer = $RecipientActors.Actors | Where-Object Container -CEQ 'station-recipient-reader'
                if (!$peer.Process -or !$peer.Log) { throw 'The original recipient SIP actor is unavailable for natural Wrap-up.' }
                Invoke-StationRelayPodShell $name 'station-pair-platform' @'
set -eu
cd /station-physical-pickup-audit/input
test -s recipient-bye.prepared && test ! -e recipient-bye.json
mv recipient-bye.prepared recipient-bye.json
'@ | Out-Null
                [void](Wait-StationRelayMarker $peer.Process $peer.Log "^STATION_PHYSICAL_RECIPIENT_BYE_ACK $attempt $($custody.Grant.recipient) $number$" 5)
                Set-StationRelayBarrier $name 'hangup' $nonce
            }
            if ($CallbackStationPhysicalTransfer) {
                if (!$CallbackStationPhysicalConnectedEndAuthority -and !$joinedConnectedEnd) {
                    [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_CUSTODY_TRANSFER_REPLAY_VERIFIED $nonce $attempt$" 5)
                }
            } else {
                $replay = Start-StationRelayExec $name 'voice-switch' $execute $replayLog
                $children += $replay
                Assert-StationRelayRejected $replay $replayLog 'station executor has no fresh acknowledged claim'
                [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_PAIR_EXECUTOR_REPLAY $nonce$" 5)
                if ((Get-Item -LiteralPath $replayLog).Length -ne 0) { throw 'The replacement executor emitted actionable output.' }
            }
            if ($CallbackStationPhysicalAdmission) {
                Confirm-StationPhysicalAdmission $name $custody $coordinator $coordinatorLog $nonce $attempt $park $VoicewatchSHA
            }
            if ($CallbackStationPhysicalParkProof) {
                Confirm-StationPhysicalParkProof $name $custody $attempt $park $VoicewatchSHA $CoordinatorSHA
            }
            if ($parkProofReporter) {
                Confirm-StationPhysicalParkIntake $name $parkProofReporter $parkProofReporterLog $Backend $nonce $attempt $custody.ProofDigest $VoicewatchSHA
            }
            if ($bridgeBroker) {
                Confirm-StationPhysicalBridge $name $bridgeBroker $bridgeBrokerLog $Backend $coordinator $coordinatorLog `
                    $chrome $browserLog $RecipientActors $custody $nonce $attempt
                if ($pickupReporter) {
                    [void](Wait-StationRelayMarker $bridgeBroker $bridgeBrokerLog "^STATION_PHYSICAL_BRIDGE_GRANT_AUDIT_PUBLISHED $attempt ($uuid)$" 5)
                }
            }
            if ($connectedWorker) {
                Confirm-StationPhysicalConnected $name $connectedWorker $connectedWorkerLog $Backend $chrome $browserLog `
                    $nonce $attempt $CallbackStationPhysicalConnectedMedia $pickupReporter $pickupReporterLog $RecipientActors $VoicewatchSHA $adapter $adapterLog
            } elseif ($pickupReporter) {
                Confirm-StationPhysicalPickup $pickupReporter $pickupReporterLog $Backend $chrome $browserLog $nonce $attempt
            }
            if ($endWorker -and !$joinedConnectedEnd) {
                $endPair = @($park.Groups[2].Value,$custody.Grant.recipient)
                Confirm-StationPhysicalEnd $name $endWorker $endWorkerLog $Backend $chrome $browserLog $nonce $attempt $CallbackStationPhysicalEnd @endPair
                if ($CallbackStationPhysicalEnd -ceq 'live') {
                    [void](Wait-StationRelayMarker $adapter $adapterLog "^STATION_BROWSER_ADAPTER_CLOSED $nonce$" 5)
                    Confirm-StationPhysicalEndPairVisibility $name $endPair[0] $endPair[1] 'false'
                }
            }
            if ($proofActors -and $pickupReporter) {
                Confirm-StationRecipientProofReplay $name $proofActors
            }
            if ($CallbackStationPhysicalConnectedEndAuthority) {
                $sqlGate = '/station-pair-control/connected-end-authority-go'
                Invoke-StationRelayPodShell $name 'station-pair-platform' "umask 027; set -C; printf '%s\n' '$nonce' > '$sqlGate.next'; mv -T -n '$sqlGate.next' '$sqlGate'; test ! -e '$sqlGate.next'" | Out-Null
                [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_CONNECTED_END_SQL_VERIFIED $nonce $attempt$" 12)
            }
            if ($joinedConnectedEnd) {
                $endPair = @($park.Groups[2].Value,$custody.Grant.recipient)
                if (!$generationRetire) {
                    $gate = '/station-handoff/control/connected-end'
                    Invoke-StationRelayPodShell $name 'voice-switch' "umask 077; set -C; printf '%s\n' '$nonce' > '$gate.next'; mv -T -n '$gate.next' '$gate'; test ! -e '$gate.next'" | Out-Null
                    [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PHYSICAL_CONNECTED_END_OBSERVING $nonce $($park.Groups[1].Value) $($endPair[0]) $($endPair[1])$" 4)
                }
                [IO.File]::WriteAllText($endReadyFile, "$attempt`n")
                Confirm-StationPhysicalEnd $name $endWorker $endWorkerLog $Backend $chrome $browserLog $nonce $attempt $CallbackStationPhysicalConnectedAgentEnd @endPair -DispatchTenant $dispatchTenant
                if ($CallbackStationPhysicalEndDispatch) {
                    Stop-StationPhysicalEndDispatchFixture $name $endWorker
                    $afterClaimLog = Join-Path $Runtime "$name-physical-end-worker-after-claim.log"
                    $endWorker = Start-StationRelayExec $name 'station-physical-end' $endWorkerScript $afterClaimLog
                    $children += $endWorker
                    [void](Wait-StationRelayMarker $endWorker $afterClaimLog $dispatchReady 4)
                    [void](Wait-StationRelayMarker $endWorker $afterClaimLog $dispatchScan 4)
                    if (Select-String -LiteralPath $afterClaimLog -Pattern '^STATION_PHYSICAL_END_(CLAIM_SPENT|NATIVE_COMMITTED) ' -Quiet) {
                        throw 'The replacement End dispatcher attempted a second claim or native command.'
                    }
                    Stop-StationPhysicalEndDispatchFixture $name $endWorker
                    Write-Output 'The disposable End dispatcher recovered before claim and restarted after claim without a second spend.'
                }
                if (!$generationRetire) {
                    Confirm-StationPhysicalEndPairVisibility $name $endPair[0] $endPair[1] 'false'
                }
            }
            if ($adapterLoss) {
                Confirm-StationPhysicalAdapterLoss $name $coordinator $coordinatorLog $adapter $adapterLog `
                    $chrome $browserLog $nonce $attempt $park.Groups[2].Value $custody.Grant.recipient
            } elseif ($generationRetire -or $CallbackStationPhysicalConnectedEndRetireFirst) {
                Confirm-StationPhysicalGenerationRetire $name $coordinator $coordinatorLog $adapter $adapterLog `
                    $chrome $browserLog $nonce $attempt $park.Groups[1].Value $ready.Groups[1].Value $park.Groups[2].Value $custody.Grant.recipient
                if ($CallbackStationPhysicalConnectedEndRetireFirst) {
                    Confirm-StationPhysicalConnectedEndRetired $name $connectedEndWorker $endWorkerLog $nonce $attempt
                }
            } elseif ($postSetupNativeEnd -and !$joinedConnectedEnd) {
                Confirm-StationPhysicalConnectedEnd $name $coordinator $coordinatorLog $connectedEndWorker $endWorkerLog `
                    $adapter $adapterLog $chrome $browserLog $nonce $attempt $park.Groups[1].Value $park.Groups[2].Value $custody.Grant.recipient
            } elseif (!$naturalPhysicalWrap -and !$joinedConnectedEnd) {
                Set-StationRelayBarrier $name 'hangup' $nonce
            }
            if ($adapterLoss -or $generationRetire -or $postSetupNativeEnd) {
                $recipientReader = $RecipientActors.Actors | Where-Object Container -CEQ 'station-recipient-reader'
                [void](Wait-StationRelayMarker $recipientReader.Process $recipientReader.Log "^STATION_RECIPIENT_ADMISSION_DRAINED $attempt$" 4)
                if (!$recipientReader.Process.WaitForExit(4000) -or $recipientReader.Process.ExitCode -ne 0) {
                    throw 'The original passive SIP recipient did not acknowledge the exact remote teardown.'
                }
            }
            if (!$adapterLoss) {
                [void](Wait-StationRelayMarker $adapter $adapterLog "^STATION_BROWSER_ADAPTER_CLOSED $nonce$" 6)
                if (!$adapter.WaitForExit(4000) -or $adapter.ExitCode -ne 0) { throw "The active browser adapter did not finish. See $adapterLog." }
            }
            $expected = Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_RELAY_EXPECTED $nonce ($uuid) ($uuid) ($number) ($number) ($number) ($number) ($number)$" 7
            if ($CallbackStationPhysicalAdmission) {
                $nativeB = $null
                if ($CallbackStationPhysicalTransfer -ceq 'live') {
                    $nativeB = Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PHYSICAL_RECIPIENT_TERMINAL $nonce $($custody.Grant.recipient) ($number) ($number)$" 3
                }
                Confirm-StationPhysicalAdmissionTerminals $name $custody $attempt $park $expected $nativeB $VoicewatchSHA $CoordinatorSHA
            } elseif ($CallbackStationCustodyContinuity) {
                Confirm-StationPhysicalCustodyTerminal $name $custody $attempt $park $expected $VoicewatchSHA $CoordinatorSHA
            }
            if ($CallbackStationPhysicalTransfer) {
                if ($CallbackStationPhysicalBridge -cin @('live','native-ack-loss')) {
                    Assert-StationRelayRejected $relay $relayLog 'station relay observed a bridge touching the protected station'
                }
                Confirm-StationPairDeniedAfterPhysicalTransfer $name $Runtime $nonce $attempt $Backend $WitnessScript $expected $CoordinatorSHA
            } else {
                Confirm-StationPairDelivery $name $Runtime $nonce $Backend $WitnessScript $expected
            }
            if ($CallbackStationRecipientProof) {
                [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_RECIPIENT_VERIFIED $nonce $attempt $CallbackStationRecipientProof$" 5)
            }
            if ($custody) {
                [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_CUSTODY_VERIFIED $nonce $attempt $CallbackStationPhysicalCustody$" 5)
            }
            if ($CallbackStationPhysicalTransfer) {
                [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_CUSTODY_TRANSFER_VERIFIED $nonce $attempt $CallbackStationPhysicalTransfer$" 5)
            }
            Set-StationRelayBarrier $name 'delivered' $nonce
            [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PAIR_NATIVE_DRAINED $nonce$" 6)
        }
        Assert-StationExecutorExit $coordinator $coordinatorLog 'TestNativeCallbackStationRelayQualification'
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_BACKEND_VERIFIED $nonce $attempt$" 7)
        if (!$CallbackStationPhysicalComplete -and (!$chrome.WaitForExit(12000) -or $chrome.ExitCode -ne 0)) {
            throw "Signed-in physical browser failed. See $browserLog."
        }
        $backendStop = @('-n',$namespace,'exec',$name,'-c','station-pair-platform','--','touch','/station-pair-control/browser-stop')
        Invoke-Kube @backendStop
        if ($parkProofReporter) {
            [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PARK_PROOF_VERIFIED $nonce $attempt $CallbackStationPhysicalParkIntake$" 5)
        }
        if ($bridgeBroker) {
            $backendBridgeMode = if ($CallbackStationPhysicalBridge -ceq 'native-ack-loss') { 'live' } else { $CallbackStationPhysicalBridge }
            [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_BRIDGE_GRANT_VERIFIED $nonce $attempt $backendBridgeMode$" 5)
        }
        if ($pickupReporter) {
            [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PICKUP_VERIFIED $nonce $attempt $CallbackStationPhysicalPickup$" 5)
        }
        if ($CallbackStationPhysicalConnectedMint) {
            [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_CONNECTED_LEASE_VERIFIED $nonce $attempt $CallbackStationPhysicalConnectedMint$" 5)
            Write-Output "The exact physical pickup transaction passed the connected lease mint check ($CallbackStationPhysicalConnectedMint)."
        }
        if ($connectedWorker) {
            $brokerMode = if ($adapterLoss -or $generationRetire -or $postSetupNativeEnd) { 'live' } else { $CallbackStationPhysicalConnectedMedia }
            [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_CONNECTED_BROKER_VERIFIED $nonce $attempt $brokerMode$" 5)
            if ($adapterLoss) {
                $authority = Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_ADAPTER_LOSS_AUTHORITY $nonce $attempt ($number)$" 5
                $cutoff = $authority.Groups[1].Value
                [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PHYSICAL_ADAPTER_LOSS_LIVE $nonce $uuid $uuid $cutoff$" 1)
            }
            if ($generationRetire -or $CallbackStationPhysicalConnectedEndRetireFirst) {
                $marker = if ($generationRetire) { 'STATION_BROWSER_PHYSICAL_GENERATION_RETIRE_AUTHORITY' } else { 'STATION_BROWSER_PHYSICAL_CONNECTED_END_AUTHORITY' }
                $authority = Wait-StationRelayMarker $Backend.Process $Backend.Log "^$marker $nonce $attempt ($number)$" 5
                $cutoff = $authority.Groups[1].Value
                [void](Wait-StationRelayMarker $coordinator $coordinatorLog "^STATION_PHYSICAL_GENERATION_RETIRE_LIVE $nonce $uuid $uuid $uuid $uuid $cutoff$" 1)
            }
            if ($postSetupNativeEnd -and !$CallbackStationPhysicalConnectedEndRetireFirst) {
                [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_CONNECTED_END_AUTHORITY $nonce $attempt $number$" 5)
            }
            Write-Output "The original media peer and exact connected broker passed the $CallbackStationPhysicalConnectedMedia case."
        }
        if ($CallbackStationPhysicalPickupHistory) {
            [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_PHYSICAL_PICKUP_HISTORY_VERIFIED $nonce $attempt $uuid$" 10)
            Write-Output 'The exact physical pickup counted once after History delivery replay.'
        }
        if ($terminalWrap) {
            try {
                if ($CallbackStationPhysicalWrap -cin @('partial','preack')) {
                    Confirm-StationPhysicalTerminalWriterHeld $name $terminalWrap $Backend $nonce $attempt
                } else {
                    $reportMode = if ($CallbackStationPhysicalWrap -ceq 'loss') { 'loss' } else { 'live' }
                    $wrap = Confirm-StationPhysicalTerminalWrap $name $terminalWrap $Backend $nonce $attempt $reportMode
                    Write-Output "The original completed physical pair entered Wrap-up at revision $($wrap.WrapRevision)."
                }
            } finally {
                if ($terminalWrap.Replay) { $children += $terminalWrap.Replay }
            }
        }
        if ($CallbackStationPhysicalComplete) {
            [void](Wait-StationRelayMarker $chrome $browserLog "^CALLBACK_BROWSER_PHYSICAL_COMPLETE $attempt$" 18)
            if (!$chrome.WaitForExit(5000) -or $chrome.ExitCode -ne 0) { throw "Signed-in physical completion failed. See $browserLog." }
        }
        Assert-StationExecutorExit $Backend.Process $Backend.Log 'TestCallbackBrowserLinkChromePhysicalPostgres'
        Confirm-StationRelayNativePod $Pod
        Get-Content -LiteralPath $browserLog
        Write-Output "Station $Mode evidence is in $coordinatorLog, $adapterLog and $($Backend.Log)."
    } catch {
        if ($CallbackStationPhysicalWrap -or $CallbackStationPhysicalConnectedMedia) {
            try {
                $currentPod = Invoke-Kube -n $namespace get pod $name -o json | ConvertFrom-Json
                $database = $currentPod.status.containerStatuses | Where-Object name -CEQ 'station-pair-postgres'
                $database | Select-Object name,restartCount,state,lastState | ConvertTo-Json -Depth 8 |
                    Set-Content -LiteralPath (Join-Path $Runtime "$name-postgres-on-failure.json") -Encoding UTF8
                Invoke-Kube -n $namespace logs $name -c station-pair-postgres --tail=32 |
                    Set-Content -LiteralPath (Join-Path $Runtime "$name-postgres-on-failure.log") -Encoding UTF8
            } catch {
                Write-Verbose 'The disposable PostgreSQL state was unavailable before cleanup.'
            }
        }
        throw
    } finally {
        if ($CallbackStationPhysicalCPUHeadroom -and (Test-Path -LiteralPath $cpuLog)) {
            try { Write-StationPairCPUSample $name 'after-scenario' $cpuLog }
            catch { Write-Verbose 'Could not collect final disposable CPU counters.' }
        }
        foreach ($child in $children) {
            if (!$child.HasExited) { Stop-Process -Id $child.Id -ErrorAction SilentlyContinue }
            $child.Dispose()
        }
        if ($joinedConnectedEnd -and (Test-Path -LiteralPath $endReadyFile -PathType Leaf)) {
            Remove-Item -LiteralPath $endReadyFile
        }
    }
}
