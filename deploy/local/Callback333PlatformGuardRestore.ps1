. (Join-Path $PSScriptRoot 'Install-CallbackStationPhysicalWorkers.ps1') -LibraryOnly
. (Join-Path $PSScriptRoot 'Switch-CallbackStationPhysicalWorkerTenant.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationLiveVoicePin.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationProtectedSipConfig.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationPlatformStandby.ps1')

function New-Callback333GuardRestorePlan($Deployment,$Pin,$Baseline,$FaultMap) {
    if ($Pin.scope -cnotin @('333dec1604','333dec1605') -or $Pin.rollout -cnotmatch '\A[a-f0-9]{10}\z' -or
        ($Pin.scope -ceq '333dec1605' -and $Pin.rollout -ceq '54feb01873') -or
        $Pin.acceptanceVoiceTemplateSHA256 -cnotmatch '\A(?!0{64})[a-f0-9]{64}\z' -or
        $Deployment.metadata.uid -cne '4a0a8333-d8c8-4ca5-8475-36fb6679e559' -or
        $Deployment.metadata.namespace -cne 'projectpoutine-v2' -or $Deployment.metadata.deletionTimestamp -or
        $Deployment.metadata.resourceVersion -cnotmatch '\A[1-9][0-9]*\z' -or $Deployment.spec.strategy.type -cne 'Recreate' -or
        $Deployment.spec.replicas -ne 1 -or $Deployment.status.readyReplicas -ne 1 -or
        $Deployment.status.observedGeneration -ne $Deployment.metadata.generation) {
        throw 'The exact 04 Ready Voice Deployment or its commissioning is unavailable.'
    }
    $fault = New-CallbackStationPlatformPreflightSipConfigMap -Baseline $Baseline -Scope $Pin.rollout -ReplacementScope $Pin.scope
    Assert-CallbackStationPlatformPreflightSipConfigMap -Candidate $FaultMap -Plan $fault
    if ($FaultMap.metadata.uid -cne $Pin.faultSipUID -or $fault.SHA256 -cne $Pin.faultSipSHA256 -or
        $FaultMap.metadata.labels.'projectpoutine.callback-tenant' -cne $Pin.tenant -or
        $FaultMap.metadata.labels.'projectpoutine.callback-purpose' -cne 'platform-preflight-sip' -or
        $fault.RestorePlan.SHA256 -cne 'f803a962567bb9db94c50cb4726be92e895c4cee7e1bdfaac56041ef53b7a7de') {
        throw 'The original fault ConfigMap or stock guarded XML changed.'
    }
    $restore = $fault.RestorePlan
    $restore.Manifest.metadata.labels['projectpoutine.callback-tenant'] = $Pin.tenant
    $restore.Manifest.metadata.labels['projectpoutine.callback-purpose'] = 'protected-station-sip'
    $template = $Deployment.spec.template
    $spec = $template.spec
    $mount = @($spec.containers[0].volumeMounts | Where-Object mountPath -CEQ '/voice-config')
    $volume = @($spec.volumes | Where-Object name -CEQ 'config')
    if ($template.metadata.annotations.'projectpoutine.station-physical-rollout' -cne $Pin.rollout -or
        $mount.Count -ne 1 -or $mount[0].name -cne 'config' -or !$mount[0].readOnly -or $mount[0].subPath -or $mount[0].subPathExpr -or
        $volume.Count -ne 1 -or $volume[0].configMap.optional -or $volume[0].configMap.items -or
        $volume[0].configMap.name -cnotin @($fault.Manifest.metadata.name,$restore.Manifest.metadata.name)) {
        throw 'The exact 04 public SIP mount changed.'
    }
    $restored = $volume[0].configMap.name -ceq $restore.Manifest.metadata.name
    $index = [Array]::IndexOf(@($spec.volumes.name),'config')
    $faultTemplate = ConvertTo-CallbackStationPhysicalRekeyJson $template | ConvertFrom-Json
    $faultTemplate.spec.volumes[$index].configMap.name = $fault.Manifest.metadata.name
    if ((Get-CallbackStationPhysicalRekeySHA256 $faultTemplate) -cne $Pin.acceptanceVoiceTemplateSHA256) {
        throw 'The 04 Voice template differs from the original fault rollout beyond the allowed mount.'
    }
    $replacement = ConvertTo-CallbackStationPhysicalRekeyJson $faultTemplate | ConvertFrom-Json
    $replacement.spec.volumes[$index].configMap.name = $restore.Manifest.metadata.name
    [pscustomobject]@{Restored=$restored; Restore=$restore; Fault=$fault; Original=$template; Replacement=$replacement;
        Patch=@(@{op='test';path='/metadata/uid';value=$Deployment.metadata.uid},
            @{op='test';path='/metadata/resourceVersion';value=$Deployment.metadata.resourceVersion},
            @{op='test';path='/spec/template';value=$template},
            @{op='replace';path="/spec/template/spec/volumes/$index/configMap/name";value=$restore.Manifest.metadata.name})}
}

function Assert-Callback333RestoredGuardMap($Map,$Plan,$Pin) {
    Assert-CallbackStationProtectedSipConfigMap -Candidate $Map -Plan $Plan.Restore
    if ($Map.metadata.labels.'projectpoutine.callback-tenant' -cne $Pin.tenant -or
        $Map.metadata.labels.'projectpoutine.callback-purpose' -cne 'protected-station-sip') {
        throw 'The existing guarded ConfigMap is outside the exact 04 tenant scope.'
    }
}

function Get-Callback333GuardDispositionArguments([string] $EvidencePath,[switch] $FailedReadyPreflight,
    [string] $AcceptanceScope = '333dec1604') {
    if ($AcceptanceScope -cnotin @('333dec1604','333dec1605')) { throw 'The guard restoration scope is not commissioned.' }
    if ($FailedReadyPreflight) {
        if ($EvidencePath -or $AcceptanceScope -cne '333dec1604') { throw 'Failed Ready restoration uses only the exact abandoned 04 proof.' }
        return @{ProofOnly=$true;FailedReadyPreflight=$true}
    }
    if (!$EvidencePath) { throw 'Successful platform retry restoration requires its acceptance evidence.' }
    @{ProofOnly=$true;EvidencePath=$EvidencePath;AcceptanceScope=$AcceptanceScope}
}

function Read-Callback333GuardNativeInputs([string] $EvidencePath,[string] $Proof,$Pin) {
    $file = Get-Item -LiteralPath $EvidencePath -Force
    if ($file.PSIsContainer -or $file.Length -lt 1 -or $file.Length -gt 12160 -or
        ($file.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'The exact 05 acceptance evidence file changed.' }
    $evidence = [IO.File]::ReadAllText($file.FullName) | ConvertFrom-Json
    $published = $evidence.nativeInputs
    $uid = '\A(?!0{8}-(?:0{4}-){3}0{12}\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
    $sha = '\A(?!0{64}\z)[a-f0-9]{64}\z'
    if ((($published.PSObject.Properties.Name | Sort-Object) -join '|') -cne 'browserDigest|executorDigest|nonce' -or
        @(@($published.nonce,$evidence.attempt,$evidence.proof.requestId) | Where-Object { $_ -cnotmatch $uid }).Count -or
        @(@($published.executorDigest,$published.browserDigest,$evidence.proof.bodyDigest) | Where-Object { $_ -cnotmatch $sha }).Count -or
        $published.executorDigest -ceq $published.browserDigest -or $evidence.voicePod -cne $Pin.acceptanceVoicePod -or
        $evidence.switchCore -cne $Pin.acceptanceVoiceCore -or $evidence.runtime -cne $Pin.runtime -or $evidence.binding -cne $Pin.binding -or
        !$Proof.Contains("'$($evidence.attempt)'") -or !$Proof.Contains("'$($evidence.proof.requestId)'") -or
        !$Proof.Contains("decode('$($evidence.proof.bodyDigest)','hex')")) {
        throw 'The retained 05 inputs do not belong to its exact successful preflight proof.'
    }
    [pscustomobject]@{Attempt=$evidence.attempt; Request=$evidence.proof.requestId; Nonce=$published.nonce;
        ExecutorDigest=$published.executorDigest; BrowserDigest=$published.browserDigest; Runtime=$Pin.runtime; Tenant=$Pin.tenant}
}

function Assert-Callback333GuardIdle($Pod,$Delivery,[bool] $Restored,[switch] $FailedReadyPreflight,$SuccessfulInputs) {
    $native = @('exec',$Pod.metadata.name,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x')
    $channels = Kube @native 'show channels count' voice-switch
    $observed = Kube exec $Pod.metadata.name -c voice-observer '--' /opt/freeswitch/bin/voicewatch snapshot | ConvertFrom-Json
    if (@($channels | Where-Object { $_ -cmatch '^\s*0 total\.\s*$' }).Count -ne 1 -or
        $null -eq $Delivery.pending -or $Delivery.pending -ne 0 -or $observed.connection -cne 'listening' -or
        @($observed.observations | Where-Object state -CEQ 'open').Count -or
        @([Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners() | Where-Object Port -EQ 28572).Count) {
        throw 'The retired 04 Voice Pod has an active channel, observation, delivery, or Browser forward.'
    }
    $empty = @'
test ! -e /station-executor/provision.json && test ! -L /station-executor/provision.json
test ! -e /station-sip-plan/browser.json && test ! -L /station-sip-plan/browser.json
test ! -s /station-witness-provision/scope.json && test ! -L /station-witness-provision/scope.json
'@
    $retained = @'
exact_file() {
    test -f "$1" && test ! -L "$1"
    test "$(stat -c '%u:%g:%a:%h:%s' "$1")" = "$2"
    test "$(sha256sum "$1" | cut -d ' ' -f 1)" = "$3"
}
exact_file /station-executor/provision.json 65532:65532:400:1:723 ed7b954c7c226f03cd75999e297cfff617bf266c871d35bf4623e7e131d3eb60
exact_file /station-sip-plan/browser.json 65532:65532:440:1:500 21e3bf0a84134607969ed50c876ad8f5ac6e599f22583bdcbce474b0b4c46735
exact_file /station-witness-provision/scope.json 65532:65532:440:1:0 e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
'@
    $common = @'
for entry in /station-executor/ready /station-executor/ready.consumed /station-relay-control/input/scope.json; do
    test ! -e "$entry" && test ! -L "$entry"
done
for entry in /proc/[0-9]*/comm; do
    name=$(cat "$entry" 2>/dev/null) || continue
    case "$name" in voicewatch|browsermedia|timeout) exit 1 ;; esac
done
'@
    if ($FailedReadyPreflight -or $SuccessfulInputs) {
        $attempt = if ($FailedReadyPreflight) { 'b48cd7e0-cf60-4458-9081-791c63eb3ea3' } else { $SuccessfulInputs.Attempt }
        if ((Kube @native "poutine_callback_guard recipient-status $attempt" voice-switch) -cne '-ERR unknown-permit' -or
            (Kube @native "poutine_callback_guard status $attempt" voice-switch) -cne '-ERR unknown-permit') {
            throw 'The exact preflight attempt now has a native permit.'
        }
    }
    $checks = if ($Restored) { $empty } elseif ($FailedReadyPreflight) { $retained } elseif ($SuccessfulInputs) {
        @'
file() {
    test -f "$1" && test ! -L "$1"
    test "$(stat -c '%u:%g:%a:%h' "$1")" = "$2"
    test "$(sha256sum "$1" | cut -d ' ' -f 1)" = "$3"
    grep -Fq '"tenant":"__TENANT__","attempt":"__ATTEMPT__","runtime":"__RUNTIME__"' "$1"
    grep -Fq '"nonce":"__NONCE__"' "$1"
}
file /station-executor/provision.json 65532:65532:400:1 __EXECUTOR__
grep -Fq '"request":"__REQUEST__"' /station-executor/provision.json
file /station-sip-plan/browser.json 65532:65532:440:1 __BROWSER__
test -f /station-witness-provision/scope.json && test ! -L /station-witness-provision/scope.json
test "$(stat -c '%u:%g:%a:%h:%s' /station-witness-provision/scope.json)" = '65532:65532:440:1:0'
'@.Replace('__ATTEMPT__',$SuccessfulInputs.Attempt).Replace('__REQUEST__',$SuccessfulInputs.Request).Replace('__RUNTIME__',$SuccessfulInputs.Runtime).
            Replace('__NONCE__',$SuccessfulInputs.Nonce).Replace('__TENANT__',$SuccessfulInputs.Tenant).
            Replace('__EXECUTOR__',$SuccessfulInputs.ExecutorDigest).Replace('__BROWSER__',$SuccessfulInputs.BrowserDigest)
    } else { $empty }
    $encoded = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes(("$checks`n$common" -replace "`r",'')))
    Kube exec $Pod.metadata.name -c voice-switch '--' /bin/sh -ec "printf %s $encoded | base64 -d | /bin/sh -se" | Out-Null
}

function Read-Callback333GuardBoundary([string] $EvidencePath,[switch] $FailedReadyPreflight,[string] $AcceptanceScope = '333dec1604') {
    $proofArguments = Get-Callback333GuardDispositionArguments -EvidencePath $EvidencePath -FailedReadyPreflight:$FailedReadyPreflight -AcceptanceScope $AcceptanceScope
    $pin = Get-Callback333PlatformPreflightIdentity $AcceptanceScope
    $identity = if ($AcceptanceScope -ceq '333dec1605') { $stationDiagnosticImages.platformPreflight333Retry } else { $stationDiagnosticImages.platformPreflight333 }
    if ($pin.tenant -cne $identity.tenant -or $pin.binding -cne $identity.binding -or
        (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
        (Kube get namespace projectpoutine-v2 -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
        (Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $pin.postgresPod) {
        throw 'The exact local 04 restoration target changed.'
    }
    $route = Kube get configmap voice-route-config -o json | ConvertFrom-Json
    if ($route.metadata.uid -cne '9e7e9c29-619f-48f3-a621-f4222c0ca1d2' -or $route.metadata.deletionTimestamp -or
        $route.metadata.labels.'projectpoutine.version' -cne 'v2' -or $route.data.ingressAddress -cne '10.43.44.85' -or
        ($route.data.PSObject.Properties.Name -join '|') -cne 'ingressAddress') { throw 'The exact 04 route ConfigMap is not closed.' }
    $proofResult = @(& (Join-Path $PSScriptRoot 'Close-Callback333CompletedPlatformRoute.ps1') @proofArguments)
    if ($proofResult.Count -ne 1 -or $proofResult[0] -isnot [string] -or !$proofResult[0].Trim()) {
        throw 'The exact 04 disposition did not render one database proof.'
    }
    $proof = $proofResult[0].Trim().TrimEnd(';')
    $successfulInputs = if ($AcceptanceScope -ceq '333dec1605') { Read-Callback333GuardNativeInputs $EvidencePath $proof $pin }
    $receiver = Get-CallbackStationReceiverRoleScope
    $roles = ($receiver.Values | ForEach-Object { "'$_'" }) -join ','
    $sql = @"
BEGIN READ ONLY;
SELECT SESSION_USER='v2_bootstrap' AND CURRENT_USER='v2_bootstrap' AND current_database()='poutine_v2'
    AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
    AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384 AND ($proof)
    AND EXISTS (SELECT FROM v2_voice.bindings WHERE (generation,tenant_id,queue_id)=('$($pin.binding)','$($pin.tenant)','$($pin.queue)')
       AND NOT enabled AND drained AND disabled_at IS NOT NULL)
    AND NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
    AND (SELECT count(*) FROM pg_authid WHERE rolname IN ($roles) AND NOT rolcanlogin AND rolpassword IS NULL)=$($receiver.Count)
    AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ($roles));
ROLLBACK;
"@
    $verified = $sql | & $kubectl @kubeScope exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
    if ($LASTEXITCODE -or $verified -cne 't') { throw 'The exact 04 disposition, drained route or sealed receivers failed readback.' }
    $platform = Kube get deployment platform-tenant -o json | ConvertFrom-Json
    $platformPod = Get-ControlledPod $platform 'platform-tenant' 'platform' $pin.platform
    if ($platform.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or $platform.metadata.deletionTimestamp -or
        $platformPod.metadata.uid -cne $pin.standbyPlatformPod -or
        (Get-CallbackStationStandbyTemplateSHA $platform.spec.template) -cne $pin.standbyPlatformTemplateSHA256 -or
        @(@($platform.spec.template.spec.containers) + @($platformPod.spec.containers) | ForEach-Object { $_.env } |
            Where-Object name -CMatch '^(V2_CALLBACK_|VOICE_CALLBACK_)').Count) {
        throw 'The exact neutral Ready 04 Platform is unavailable.'
    }
    $deployment = Get-Target
    $pod = Get-ControlledPod $deployment 'voice-switch' ($deployment.spec.template.spec.containers.name -join '|') $pin.voice
    if ((Get-CallbackStationLiveVoicePin $pod) -cne $pin.voice) { throw 'Unexpected Voice worker layout.' }
    $services = (Kube get services -o json | ConvertFrom-Json).items
    foreach ($service in $services) {
        $selector = @($service.spec.selector.PSObject.Properties | Where-Object { $_ })
        if ($selector.Count -and @($selector | Where-Object { $pod.metadata.labels.($_.Name) -cne $_.Value }).Count -eq 0) {
            throw 'A Service selects the protected 04 Voice workload.'
        }
    }
    $network = Kube get networkpolicy voice-switch -o json | ConvertFrom-Json
    if ($network.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $network.spec.podSelector.matchLabels.'app.kubernetes.io/name' -cne 'voice-switch' -or
        $network.spec.podSelector.matchLabels.'projectpoutine.version' -cne 'v2' -or
        $network.spec.policyTypes -cnotcontains 'Ingress' -or $network.spec.policyTypes -cnotcontains 'Egress' -or
        $network.spec.ingress -or $network.spec.egress -or $pod.spec.hostNetwork -or
        @($pod.spec.containers.ports | Where-Object { $_.hostPort }).Count) { throw 'The 04 Voice network isolation changed.' }
    $faultMap = Kube get configmap "voice-station-platform-fault-$($pin.rollout)" -o json | ConvertFrom-Json
    $plan = New-Callback333GuardRestorePlan $deployment $pin (Kube get configmap voice-switch -o json | ConvertFrom-Json) $faultMap
    foreach ($field in @('volumes','containers','initContainers','securityContext')) {
        if (!(Same $pod.spec.$field $plan.Original.spec.$field)) { throw "The Ready 04 Voice Pod changed its exact $field." }
    }
    $core = Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch
    $owner = @($pod.metadata.ownerReferences | Where-Object controller)
    $uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
    if (@(@($pin.acceptanceVoicePod,$pin.acceptanceVoiceReplicaSet,$pin.acceptanceVoiceCore,$core) |
        Where-Object { $_ -cnotmatch $uuid }).Count) { throw 'The original and current 04 Voice identities must be exact.' }
    $newMapJSON = Kube get configmap $plan.Restore.Manifest.metadata.name --ignore-not-found -o json
    $newMap = if ($newMapJSON) { $newMapJSON | ConvertFrom-Json }
    if ($newMap) { Assert-Callback333RestoredGuardMap $newMap $plan $pin }
    if ($plan.Restored) {
        if (!$newMap -or $pod.metadata.uid -ceq $pin.acceptanceVoicePod -or $core -ceq $pin.acceptanceVoiceCore) {
            throw 'The guarded configuration has no fresh Ready Voice core.'
        }
        $program = Get-CallbackStationProtectedSipNativeProbe -SHA256 $plan.Restore.SHA256
        $marker = 'protected-station-sip-ready'
    } else {
        if ($pod.metadata.uid -cne $pin.acceptanceVoicePod -or $core -cne $pin.acceptanceVoiceCore -or
            $owner.Count -ne 1 -or $owner[0].uid -cne $pin.acceptanceVoiceReplicaSet) { throw 'The exact original 04 fault core or workload changed.' }
        $program = Get-CallbackStationPlatformPreflightSipNativeProbe -SHA256 $plan.Fault.SHA256
        $marker = 'platform-preflight-station-sip-ready'
    }
    $program64 = [Convert]::ToBase64String([Text.Encoding]::ASCII.GetBytes($program.Replace("`r",'')))
    if ((Kube exec $pod.metadata.name -c voice-switch '--' /bin/bash -ec "source <(printf %s $program64 | base64 -d)") -cne $marker) {
        throw 'The mounted 04 SIP profiles or UDP listeners failed their native proof.'
    }
    $timer = [Diagnostics.Stopwatch]::StartNew()
    do {
        $delivery = Kube exec $pod.metadata.name -c voice-observer '--' /opt/freeswitch/bin/voicewatch delivery-status | ConvertFrom-Json
        if ($plan.Restored -and ($delivery.enabled -or $delivery.mediaEnabled -or $delivery.observing)) {
            throw 'The restored observer still has active authority.'
        }
        if (!$plan.Restored -or $delivery.pending -eq 0) { break }
        Start-Sleep -Milliseconds 250
    } while ($timer.ElapsedMilliseconds -lt 5000)
    Assert-Callback333GuardIdle $pod $delivery $plan.Restored -FailedReadyPreflight:$FailedReadyPreflight -SuccessfulInputs $successfulInputs
    if (!$plan.Restored -and $delivery.enabled -and
        (Kube exec $pod.metadata.name -c voice-observer '--' printenv VOICE_BINDING_GENERATION) -cne $pin.binding) {
        throw 'The retired observer inherited a different binding.'
    }
    $claims = [ordered]@{}
    foreach ($name in @($pod.spec.volumes.persistentVolumeClaim.claimName | Where-Object { $_ })) { $claims[$name] = Assert-BoundClaim $name '' }
    if ($claims.Count -ne 8 -or
        (Kube get pod $pod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $pod.metadata.uid -or
        (Kube get deployment voice-switch -o 'jsonpath={.metadata.resourceVersion}') -cne $deployment.metadata.resourceVersion -or
        (Kube get configmap voice-route-config -o 'jsonpath={.metadata.resourceVersion}') -cne $route.metadata.resourceVersion) {
        throw 'The guarded restoration source changed during readback.'
    }
    $disposition = if ($FailedReadyPreflight) { 'failed-ready-abandoned' } else { 'platform-retry-resumed' }
    [pscustomobject]@{Pin=$pin;Plan=$plan;Pod=$pod;Core=$core;Claims=$claims;Map=$newMap;PlatformPod=$platformPod.metadata.uid;
        Disposition=$disposition}
}

function New-Callback333GuardPatchFile($Plan) {
    $path = Join-Path $root ('.cache/callback333-guard-restore-' + [Guid]::NewGuid().ToString('N') + '.json')
    [IO.File]::WriteAllText($path,(ConvertTo-CallbackStationPhysicalRekeyJson $Plan.Patch))
    $path
}

function Assert-Callback333GuardServerAdmission($Boundary) {
    if ($Boundary.Plan.Restored) { return }
    $manifest = $Boundary.Plan.Restore.Manifest
    if (!$Boundary.Map) {
        $reply = (Json $manifest) | & $kubectl @kubeScope create --dry-run=server -f - -o json 2>$null
        if ($LASTEXITCODE -or !$reply) { throw 'Server dry-run refused the exact guarded SIP ConfigMap.' }
        $map = $reply | ConvertFrom-Json
        if ($map.kind -cne 'ConfigMap' -or !$map.immutable -or $map.metadata.name -cne $manifest.metadata.name -or
            $map.metadata.namespace -cne $manifest.metadata.namespace -or $map.metadata.ownerReferences -or $map.binaryData -or
            @($map.metadata.labels.PSObject.Properties).Count -ne $manifest.metadata.labels.Count -or
            @($manifest.metadata.labels.GetEnumerator() | Where-Object { $map.metadata.labels.($_.Key) -cne $_.Value }).Count -or
            $map.metadata.annotations.'projectpoutine.station-sip-sha256' -cne $Boundary.Plan.Restore.SHA256 -or
            @($map.data.PSObject.Properties).Count -ne 1 -or $map.data.'freeswitch.xml' -cne $manifest.data.'freeswitch.xml') {
            throw 'Server dry-run changed the exact guarded SIP ConfigMap.'
        }
    }
    $file = New-Callback333GuardPatchFile $Boundary.Plan
    try {
        $reply = Kube patch deployment voice-switch --type=json --patch-file $file --dry-run=server -o json | ConvertFrom-Json
        if (!(Same $reply.spec.template $Boundary.Plan.Replacement)) { throw 'Server dry-run changed more than the exact guarded SIP mount.' }
    } finally { Remove-Item -LiteralPath $file }
}

function Read-Callback333GuardResult($Boundary,[string] $Action) {
    [ordered]@{action=$Action;disposition=$Boundary.Disposition;scope=$Boundary.Pin.scope;rollout=$Boundary.Pin.rollout;voicePod=$Boundary.Pod.metadata.uid;
        core=$Boundary.Core;platformPod=$Boundary.PlatformPod;configMap=$Boundary.Plan.Restore.Manifest.metadata.name;
        configUID=$Boundary.Map.metadata.uid;guardedSHA256=$Boundary.Plan.Restore.SHA256;faultConfigUID=$Boundary.Pin.faultSipUID;
        templateSHA256=(Get-CallbackStationPhysicalRekeySHA256 $Boundary.Plan.Replacement)} | ConvertTo-Json -Compress
}
