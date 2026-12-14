[CmdletBinding()]
param(
    [Parameter(Mandatory)][string] $BrowserResult,
    [Parameter(Mandatory)][ValidatePattern('\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $VoicePodUID,
    [Parameter(Mandatory)][ValidatePattern('\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $VoiceCore,
    [ValidatePattern('\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $CompletionRequestId='00000000-0000-0000-0000-000000000000',
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $ThirdBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $FourthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $FifthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $SixthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $SeventhBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $EighthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $NinthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $TenthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $EleventhBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $TwelfthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $ThirteenthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $FourteenthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $FifteenthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $SixteenthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $SeventeenthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $EighteenthBinding,
    [ValidatePattern('\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z')][string] $NineteenthBinding
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
. (Join-Path $root 'deploy/local/CallbackStationLiveVoicePin.ps1')
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$tenant = 'bbbf2e8f-fdf9-452b-9be5-f7c761376812'
$binding = 'da802946-869b-4b0d-a1df-77c167a1cc32'
$replacement = ''
if (@(@($ThirdBinding,$FourthBinding,$FifthBinding,$SixthBinding,$SeventhBinding,$EighthBinding,$NinthBinding,$TenthBinding,$EleventhBinding,$TwelfthBinding,$ThirteenthBinding,$FourteenthBinding,$FifteenthBinding,$SixteenthBinding,$SeventeenthBinding,$EighteenthBinding,$NineteenthBinding) | Where-Object { $_ }).Count -gt 1) { throw 'Provide one exact replacement binding.' }
if ($ThirdBinding) {
    $tenant = '8bf73100-da1c-4427-9864-1129c14bb619'
    $binding = $ThirdBinding
    $replacement = '332dec13bf'
} elseif ($FourthBinding) {
    $tenant = '67349c79-87c7-431d-bf04-d27844c603d7'
    $binding = $FourthBinding
    $replacement = '332dec13c0'
} elseif ($FifthBinding) {
    $tenant = 'f917bb00-4b49-41b2-9547-d00e0c2d394f'
    $binding = $FifthBinding
    $replacement = '332dec13d1'
} elseif ($SixthBinding) {
    $tenant = '0d1b4ed6-a2dc-4cdc-9adb-a37a79dde4fd'
    $binding = $SixthBinding
    $replacement = $stationDiagnosticImages.replacement
} elseif ($SeventhBinding) {
    $tenant = $stationDiagnosticImages.subsequentTenant
    $binding = $SeventhBinding
    $replacement = $stationDiagnosticImages.subsequentReplacement
} elseif ($EighthBinding) {
    $tenant = $stationDiagnosticImages.protectedTenant
    $binding = $EighthBinding
    $replacement = $stationDiagnosticImages.protectedReplacement
} elseif ($NinthBinding) {
    $tenant = $stationDiagnosticImages.preparedTenant
    $binding = $NinthBinding
    $replacement = $stationDiagnosticImages.preparedReplacement
} elseif ($TenthBinding) {
    $tenant = $stationDiagnosticImages.tenthTenant
    $binding = $TenthBinding
    $replacement = $stationDiagnosticImages.tenthReplacement
    if ($replacement -cne '332dec13f6') { throw 'The tenth replacement scope is not pinned.' }
} elseif ($EleventhBinding) {
    $tenant = $stationDiagnosticImages.eleventhTenant
    $binding = $EleventhBinding
    $replacement = $stationDiagnosticImages.eleventhReplacement
    if ($replacement -cne '332dec13f7') { throw 'The eleventh replacement scope is not pinned.' }
} elseif ($TwelfthBinding) {
    $tenant = $stationDiagnosticImages.twelfthTenant
    $binding = $TwelfthBinding
    $replacement = $stationDiagnosticImages.twelfthReplacement
    if ($replacement -cne '332dec13f8') { throw 'The twelfth replacement scope is not pinned.' }
} elseif ($ThirteenthBinding) {
    $tenant = $stationDiagnosticImages.thirteenthTenant
    $binding = $ThirteenthBinding
    $replacement = $stationDiagnosticImages.thirteenthReplacement
    if ($replacement -cne '332dec13f9') { throw 'The thirteenth replacement scope is not pinned.' }
} elseif ($FourteenthBinding) {
    $tenant = $stationDiagnosticImages.fourteenthTenant
    $binding = $FourteenthBinding
    $replacement = $stationDiagnosticImages.fourteenthReplacement
    if ($replacement -cne '332dec13fa' -or $stationDiagnosticImages.fourteenthPlatform -ceq $stationDiagnosticImages.twelfthPlatform) {
        throw 'The exact fourteenth replacement scope and corrected Platform are not pinned.'
    }
} elseif ($FifteenthBinding) {
    $tenant = $stationDiagnosticImages.fifteenthTenant
    $binding = $FifteenthBinding
    $replacement = $stationDiagnosticImages.fifteenthReplacement
    if ($replacement -cne '332dec13fb' -or $stationDiagnosticImages.fourteenthPlatform -ceq $stationDiagnosticImages.twelfthPlatform) {
        throw 'The exact fifteenth replacement scope and corrected Platform are not pinned.'
    }
} elseif ($SixteenthBinding) {
    $tenant = $stationDiagnosticImages.sixteenthTenant
    $binding = $SixteenthBinding
    $replacement = $stationDiagnosticImages.sixteenthReplacement
    if ($replacement -cne '332dec13fc' -or $stationDiagnosticImages.sixteenthPlatform -ceq $stationDiagnosticImages.fourteenthPlatform) {
        throw 'The exact sixteenth replacement scope and corrected Platform are not pinned.'
    }
} elseif ($SeventeenthBinding) {
    $tenant = $stationDiagnosticImages.seventeenthTenant
    $binding = $SeventeenthBinding
    $replacement = $stationDiagnosticImages.seventeenthReplacement
    if ($replacement -cne '332dec13fd' -or $stationDiagnosticImages.seventeenthPlatform -ceq $stationDiagnosticImages.sixteenthPlatform) {
        throw 'The exact seventeenth replacement scope and corrected Platform are not pinned.'
    }
} elseif ($EighteenthBinding) {
    $tenant = $stationDiagnosticImages.eighteenthTenant
    $binding = $EighteenthBinding
    $replacement = $stationDiagnosticImages.eighteenthReplacement
    if ($replacement -cne '332dec13fe' -or $stationDiagnosticImages.eighteenthPlatform -ceq $stationDiagnosticImages.seventeenthPlatform) {
        throw 'The exact eighteenth replacement scope and corrected Platform are not pinned.'
    }
} elseif ($NineteenthBinding) {
    $tenant = $stationDiagnosticImages.nineteenthTenant
    $binding = $NineteenthBinding
    $replacement = $stationDiagnosticImages.nineteenthReplacement
    if ($replacement -cne '332dec13ff' -or $stationDiagnosticImages.nineteenthPlatform -ceq $stationDiagnosticImages.eighteenthPlatform) {
        throw 'The exact nineteenth replacement scope and corrected Platform are not pinned.'
    }
}
$requireCompletionRequest = $TenthBinding -or $EleventhBinding -or $TwelfthBinding -or $ThirteenthBinding -or $FourteenthBinding -or $FifteenthBinding -or $SixteenthBinding -or $SeventeenthBinding -or $EighteenthBinding -or $NineteenthBinding
$diagnostic = $SixthBinding -or $SeventhBinding -or $EighthBinding -or $NinthBinding -or $requireCompletionRequest
$protected = $EighthBinding -or $NinthBinding -or $requireCompletionRequest
$image = if ($diagnostic) { $stationDiagnosticImages.voice } else { $stationPhysicalVoiceImage }
$flags = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,
    '-n',$namespace,'--request-timeout=6s')
$uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
if ($tenant -cnotmatch $uuid) { throw 'The installed acceptance tenant is not pinned.' }

function Kube {
    $answer = @(& $kubectl @flags @args 2>$null)
    if ($LASTEXITCODE -ne 0) { throw 'A read-only installed Station observation failed.' }
    $answer
}

if ($BrowserResult.Length -gt 900) { throw 'Expected the single installed browser result object.' }
$browser = ConvertFrom-Json -InputObject $BrowserResult
$resultFields = 'interaction|attempt|completeRevision|nextInteraction|outboundPackets|inboundPackets'
if ($requireCompletionRequest) {
    $resultFields += '|completionRequestId'
    if ($browser.completionRequestId -cnotmatch $uuid -or
        ($PSBoundParameters.ContainsKey('CompletionRequestId') -and $CompletionRequestId -cne $browser.completionRequestId)) {
        throw 'The Browser did not return the original Complete request identifier.'
    }
    $CompletionRequestId = $browser.completionRequestId
}
if (($browser.PSObject.Properties.Name -join '|') -cne $resultFields -or
    $browser.interaction -cnotmatch $uuid -or $browser.attempt -cnotmatch $uuid -or $browser.nextInteraction -cnotmatch $uuid -or
    $browser.interaction -ceq $browser.nextInteraction -or $browser.completeRevision -lt 5 -or
    $browser.outboundPackets -le 0 -or $browser.inboundPackets -le 0) { throw 'The signed-in browser result did not include the exact completed and next interactions and reciprocal media.' }

$routeBefore = Kube get configmap voice-route-config -o 'jsonpath={.metadata.uid}|{.metadata.resourceVersion}|{.data.generation}'
if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2' -or
    (Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' -or
    ($routeBefore -split '\|')[-1] -cne $binding) {
    throw 'Expected the exact local V2 database and selected replacement route.'
}
if ($replacement) {
    $platform = Kube get deployment platform-tenant -o json | ConvertFrom-Json
    $expectedPlatform = if ($NineteenthBinding) { $stationDiagnosticImages.nineteenthPlatform }
        elseif ($EighteenthBinding) { $stationDiagnosticImages.eighteenthPlatform }
        elseif ($SeventeenthBinding) { $stationDiagnosticImages.seventeenthPlatform }
        elseif ($SixteenthBinding) { $stationDiagnosticImages.sixteenthPlatform }
        elseif ($FourteenthBinding -or $FifteenthBinding) { $stationDiagnosticImages.fourteenthPlatform }
        elseif ($TwelfthBinding -or $ThirteenthBinding) { $stationDiagnosticImages.twelfthPlatform }
        else { $stationDiagnosticImages.platform }
    if ($platform.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or
        $platform.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne $replacement -or
        ($diagnostic -and ($expectedPlatform -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z' -or
            $platform.spec.template.spec.containers[0].image -cne $expectedPlatform)) -or
        @($platform.spec.template.spec.containers[0].env | Where-Object {
            $_.name -ceq 'V2_CALLBACK_ENROLLMENT_TENANT' -and $_.value -ceq $tenant
        }).Count -ne 1) { throw 'Expected the exact installed Platform replacement scope.' }
}
$pods = @((Kube get pod -l 'app.kubernetes.io/name=voice-switch' -o json | ConvertFrom-Json).items)
if ($pods.Count -ne 1 -or $pods[0].metadata.uid -cne $VoicePodUID -or $pods[0].metadata.deletionTimestamp) {
    throw 'Expected the original Voice Pod.'
}
$pod = $pods[0]
if ($diagnostic -and (Get-CallbackStationLiveVoicePin $pod) -cne $image) { throw 'The exact diagnostic Voice candidate changed.' }
foreach ($name in @('voice-switch','station-physical-end')) {
    $spec = @($pod.spec.containers | Where-Object name -CEQ $name)
    $status = @($pod.status.containerStatuses | Where-Object name -CEQ $name)
    if ($spec.Count -ne 1 -or $status.Count -ne 1 -or $spec[0].image -cne $image -or $status[0].imageID -cne $image -or !$status[0].ready) {
        throw 'The original native core or End actor is unavailable.'
    }
}
$core = Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch
if ($core -cne $VoiceCore) { throw 'The original FreeSWITCH core changed.' }
$protectedSip = if ($protected) {
    & (Join-Path $root 'deploy/local/Read-InstalledCallbackStationProtectedSip.ps1') -VoicePodUID $VoicePodUID `
        -RolloutScope $pod.metadata.annotations.'projectpoutine.station-physical-rollout' | ConvertFrom-Json
}
if ($protected -and ($protectedSip.core -cne $VoiceCore -or $protectedSip.voicePod -cne $VoicePodUID)) {
    throw 'The original core lost its protected SIP configuration.'
}
$variables = @('-v',"tenant=$tenant",'-v',"binding=$binding",'-v',"interaction=$($browser.interaction)",'-v',"attempt=$($browser.attempt)",'-v',"voice_pod=$VoicePodUID",'-v',"strict_ready=$diagnostic",
    '-v',"voice_core=$VoiceCore",'-v',"completion=$CompletionRequestId",'-v',"next_work=$($browser.nextInteraction)")
$sql = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Read-InstalledStationAttemptProof.sql') -Raw
$out = @($sql | & $kubectl @flags exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 @variables 2>$null)
if ($LASTEXITCODE -ne 0 -or $out.Count -ne 1 -or $out[0].Length -gt 6000) { throw 'The installed attempt ledger read failed.' }
$proof = ConvertFrom-Json -InputObject $out[0]
foreach ($stage in @('reservation','park','pickup','end','terminal','completion')) {
    if (!$proof.$stage) { throw "The installed ledger did not match the $stage evidence chain." }
}
if ($proof.sealed_roles -ne 7 -or $proof.retired_original_attempts -ne 1 -or ($replacement -and $proof.retired_second_attempts -ne 1) -or
    (($FourthBinding -or $FifthBinding -or $diagnostic) -and $proof.retired_third_attempts -ne 1) -or
    (($FifthBinding -or $diagnostic) -and $proof.retired_fourth_attempts -ne 1) -or
    ($diagnostic -and $proof.retired_fifth_attempts -ne 1) -or
    $proof.reservation.authority_enabled -ne $false -or
    $proof.completion.completed_revision -ne $browser.completeRevision -or $proof.completion.next_work -cne $browser.nextInteraction -or
    $proof.completion.unrelated_open_capacity -ne 0 -or !$proof.completion.available -or
    $proof.end.request_id -cnotmatch $uuid -or $proof.terminal.station_leg -cnotmatch $uuid -or
    $proof.terminal.recipient_leg -cnotmatch $uuid -or $proof.terminal.station_leg -ceq $proof.terminal.recipient_leg) {
    throw 'The installed completion, capacity, terminal pair, retired evidence, or credential reseal changed.'
}
if ($SeventhBinding -or $protected) {
    $historyFiles = [ordered]@{'retired_sixth_attempts'='Read-CallbackStationSeventhPredecessor.sql'}
    if ($protected) { $historyFiles.retired_seventh_attempts = 'Read-CallbackStationEighthPredecessor.sql' }
    if ($NinthBinding -or $requireCompletionRequest) { $historyFiles.retired_eighth_attempts = 'Read-CallbackStationNinthPredecessor.sql' }
    if ($requireCompletionRequest) { $historyFiles.retired_ninth_attempts = 'Read-CallbackStationTenthPredecessor.sql' }
    $throughSixteenth = $SixteenthBinding -or $SeventeenthBinding -or $EighteenthBinding -or $NineteenthBinding
    if ($EleventhBinding -or $TwelfthBinding -or $ThirteenthBinding -or $FourteenthBinding -or $FifteenthBinding -or $throughSixteenth) { $historyFiles.retired_tenth_attempts = 'Read-CallbackStationEleventhPredecessor.sql' }
    if ($TwelfthBinding -or $ThirteenthBinding -or $FourteenthBinding -or $FifteenthBinding -or $throughSixteenth) { $historyFiles.retired_eleventh_attempts = 'Read-CallbackStationTwelfthPredecessor.sql' }
    if ($ThirteenthBinding -or $FourteenthBinding -or $FifteenthBinding -or $throughSixteenth) { $historyFiles.retired_twelfth_attempts = 'Read-CallbackStationThirteenthPredecessor.sql' }
    if ($FourteenthBinding -or $FifteenthBinding -or $throughSixteenth) { $historyFiles.retired_thirteenth_attempts = 'Read-CallbackStationFourteenthPredecessor.sql' }
    if ($FifteenthBinding -or $throughSixteenth) { $historyFiles.retired_fourteenth_attempts = 'Read-CallbackStationFifteenthPredecessor.sql' }
    if ($throughSixteenth) { $historyFiles.retired_fifteenth_attempts = 'Read-CallbackStationSixteenthPredecessor.sql' }
    if ($SeventeenthBinding -or $EighteenthBinding -or $NineteenthBinding) { $historyFiles.retired_sixteenth_attempts = 'Read-CallbackStationSeventeenthPredecessor.sql' }
    if ($EighteenthBinding -or $NineteenthBinding) { $historyFiles.retired_seventeenth_attempts = 'Read-CallbackStationEighteenthPredecessor.sql' }
    if ($NineteenthBinding) { $historyFiles.retired_eighteenth_attempts = 'Read-CallbackStationNineteenthPredecessor.sql' }
    foreach ($entry in $historyFiles.GetEnumerator()) {
        $history = Get-Content -LiteralPath (Join-Path $root "deploy/local/$($entry.Value)") -Raw
        $matched = Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c "BEGIN READ ONLY;$history ROLLBACK;"
        if ($matched -cne 't') { throw 'An exact installed predecessor history changed.' }
        $proof | Add-Member -NotePropertyName $entry.Key -NotePropertyValue 1
    }
}

$readSpends = @'
set -eu
dir=/station-physical-end-spool/$1_$2
test -d "$dir" && test ! -L "$dir"
test "$(stat -c '%u:%g:%a' "$dir")" = 65543:65532:700
for name in .claim-started.json .native-spent; do
    marker="$dir/$name"
    test -f "$marker" && test ! -L "$marker"
    test "$(stat -c '%u:%g:%a:%h' "$marker")" = 65543:65532:400:1
    test "$(wc -c < "$marker")" -le 2048
    cat "$marker"
    printf '\n'
done
'@
$markers = @($readSpends | & $kubectl @flags exec -i $pod.metadata.name -c station-physical-end '--' /bin/sh -ec `
    "tr -d '\015' | /bin/sh -se -- `$1 `$2" sh $tenant $browser.attempt 2>$null)
if ($LASTEXITCODE -ne 0 -or $markers.Count -ne 2 -or $markers[1] -cne $proof.end.request_id) {
    throw 'The exact persistent native End spend was not readable.'
}
$claim = ConvertFrom-Json -InputObject $markers[0]
if ($claim.tenant -cne $tenant -or $claim.attempt -cne $browser.attempt -or $claim.request -cne $proof.end.request_id) {
    throw 'The persistent claim and native End spends differ from the committed End request.'
}
foreach ($leg in @($proof.terminal.station_leg,$proof.terminal.recipient_leg)) {
    if ((Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x "uuid_exists $leg" voice-switch) -cne 'false') {
        throw 'The original terminal leg was still present on the verified native core.'
    }
}
if ((Kube get pod $pod.metadata.name -o 'jsonpath={.metadata.uid}') -cne $VoicePodUID -or
    (Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $VoiceCore) {
    throw 'The original Voice Pod or core changed during readback.'
}
if ($requireCompletionRequest -and ((Kube get configmap voice-route-config -o 'jsonpath={.metadata.uid}|{.metadata.resourceVersion}|{.data.generation}') -cne $routeBefore -or
    (Kube get deployment platform-tenant -o 'jsonpath={.metadata.resourceVersion}') -cne $platform.metadata.resourceVersion)) {
    throw 'The exact Platform or Voice route changed during readback.'
}
$proof | Add-Member -NotePropertyName browser -NotePropertyValue $browser
$proof | Add-Member -NotePropertyName native_end_spend -NotePropertyValue $proof.end.request_id
if ($protectedSip) { $proof | Add-Member -NotePropertyName protected_sip -NotePropertyValue $protectedSip }
ConvertTo-Json -InputObject $proof -Depth 12 -Compress
