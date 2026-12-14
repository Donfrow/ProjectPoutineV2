$stationStandbyVoiceImage = 'docker.io/projectpoutine-v2/voice@sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec'
$stationPhysicalVoiceImage = 'docker.io/projectpoutine-v2/voice@sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481'
$stationDiagnosticImages = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json

function Get-CallbackStationLiveVoicePin($Pod) {
    $actors = 'voice-switch|voice-observer|voice-browser|station-relay|station-witness|station-browser-adapter'
    $scope = $Pod.metadata.annotations.'projectpoutine.station-physical-rollout'
    $image = $stationStandbyVoiceImage
    $init = 'station-worker-init'
    if ($scope) {
        if ($scope -cnotmatch '\A[a-f0-9]{10}\z') { throw 'Invalid physical Station rollout scope.' }
        $image = if ($Pod.spec.containers[0].image -ceq $stationDiagnosticImages.voice) {
            $stationDiagnosticImages.voice
        } else { $stationPhysicalVoiceImage }
        $actors += '|station-prebridge-plan-publisher|station-recipient-control|station-terminal-writer|station-terminal-inspect' +
            '|station-terminal-proof|station-physical-transfer|station-physical-admission|station-recipient-broker|station-recipient-reader' +
            '|station-park-proof-reporter|station-physical-end|station-physical-terminal-pair|station-physical-wrap|station-physical-pickup-project' +
            '|station-completion-plan-publisher|station-physical-bridge|station-physical-pickup-native|station-physical-connected'
        $init += '|station-prebridge-init|station-prebridge-custody-init|station-completion-worker-init|station-middle-worker-init'
        if ($Pod.spec.securityContext.fsGroupChangePolicy -cne 'OnRootMismatch') { throw 'Physical Station spool ownership policy changed.' }
        $claims = @('custody','recipient-evidence','park-proof','end-spool','terminal-spool','bridge-spool','connected-spool') |
            ForEach-Object { "callback-station-$_-$scope" }
        $present = @($Pod.spec.volumes | Where-Object { $_.persistentVolumeClaim.claimName -cin $claims })
        if ($present.Count -ne 7 -or @($present.persistentVolumeClaim.claimName | Sort-Object -Unique).Count -ne 7) {
            throw 'Physical Station spool claims changed.'
        }
    }
    if ($Pod.metadata.labels.'projectpoutine.version' -cne 'v2' -or $Pod.metadata.deletionTimestamp -or
        ($Pod.spec.containers.name -join '|') -cne $actors -or ($Pod.spec.initContainers.name -join '|') -cne $init -or
        @($Pod.status.containerStatuses).Count -ne $Pod.spec.containers.Count -or
        @($Pod.status.initContainerStatuses).Count -ne $Pod.spec.initContainers.Count -or
        @((@($Pod.spec.containers) + @($Pod.spec.initContainers)) | Where-Object { $_.image -cne $image -or $_.imagePullPolicy -cne 'Never' }).Count -or
        @($Pod.status.containerStatuses | Where-Object { !$_.ready -or $_.imageID -cne $image }).Count -or
        @($Pod.status.initContainerStatuses | Where-Object { $_.imageID -cne $image -or
            !$_.state.terminated -or $_.state.terminated.exitCode -ne 0 }).Count) {
        throw 'Expected the exact Ready installed Station Voice image and actor layout.'
    }
    $image
}
