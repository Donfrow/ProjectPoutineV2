$stationStandbyVoiceImage = 'docker.io/projectpoutine-v2/voice@sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec'
$stationPhysicalVoiceImage = 'docker.io/projectpoutine-v2/voice@sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481'
$stationDiagnosticImages = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json

function Get-CallbackStationLiveVoicePin($Pod, [switch] $RestartReadback, [switch] $SuccessorPreparation) {
    $actors = 'voice-switch|voice-observer|voice-browser|station-relay|station-witness|station-browser-adapter'
    $scope = $Pod.metadata.annotations.'projectpoutine.station-physical-rollout'
    $candidateScope = $Pod.metadata.annotations.'projectpoutine.station-no-answer-candidate'
    $noAnswer = $stationDiagnosticImages.installedNoAnswer333
    $next = $stationDiagnosticImages.installedNoAnswer333Successor
    if ($candidateScope -ceq '333dec1607' -and $SuccessorPreparation) {
        $next = $stationDiagnosticImages.installedNoAnswer333Retry
    }
    if ($candidateScope -ceq '333dec1608' -and $SuccessorPreparation) {
        $next = $stationDiagnosticImages.installedNoAnswer333Ninth
    }
    if ($candidateScope -ceq '333dec1609' -and $SuccessorPreparation) {
        $next = $stationDiagnosticImages.installedNoAnswer333Tenth
    }
    if ($candidateScope -ceq '333dec1610' -and $SuccessorPreparation) {
        $next = $stationDiagnosticImages.installedNoAnswer333Eleventh
    }
    if ($SuccessorPreparation -and ($RestartReadback -or $candidateScope -cnotin @('333dec1606','333dec1607','333dec1608','333dec1609','333dec1610') -or
        @($Pod.metadata.ownerReferences).Count -ne 1 -or
        !(($Pod.metadata.uid -ceq $next.preparedVoicePod -and $Pod.metadata.ownerReferences[0].uid -ceq $next.preparedVoiceReplicaSet) -or
          ($Pod.metadata.uid -ceq $next.deliveryVoiceUID -and $Pod.metadata.ownerReferences[0].uid -ceq $next.deliveryVoiceReplicaSet)))) {
        throw 'Expected the exact 07 native preparation or Delivery pod.'
    }
    if ($candidateScope -cin @('333dec1607','333dec1608','333dec1609','333dec1610','333dec1611') -and !$RestartReadback) {
        $noAnswer = if ($candidateScope -ceq '333dec1611') { $stationDiagnosticImages.installedNoAnswer333Eleventh } elseif ($candidateScope -ceq '333dec1610') { $stationDiagnosticImages.installedNoAnswer333Tenth } elseif ($candidateScope -ceq '333dec1609') { $stationDiagnosticImages.installedNoAnswer333Ninth } elseif ($candidateScope -ceq '333dec1608') { $stationDiagnosticImages.installedNoAnswer333Retry } else { $stationDiagnosticImages.installedNoAnswer333Successor }
        if (!$noAnswer.podUID) { throw 'Missing the no-answer Voice pin.' }
    }
    $isNoAnswer = $candidateScope -cin @('333dec1606','333dec1607','333dec1608','333dec1609','333dec1610','333dec1611') -and $noAnswer.replacementScope -ceq $candidateScope -and
        $noAnswer.candidateScope -ceq $candidateScope -and $scope -ceq $noAnswer.rollout
    if ($RestartReadback -and (!$isNoAnswer -or $Pod.metadata.name -cne 'voice-switch-845db8d84c-7fv49' -or
        $Pod.metadata.uid -cne '7d7fbc05-eecd-41a2-8c86-12449ecdc787' -or
        @($Pod.metadata.ownerReferences).Count -ne 1 -or
        $Pod.metadata.ownerReferences[0].uid -cne $noAnswer.replicaSetUID)) {
        throw 'Expected the exact restarted 06 Voice pod.'
    }
    if (($candidateScope -and !$isNoAnswer) -or ($scope -and $scope -ceq $noAnswer.rollout -and !$isNoAnswer)) {
        throw 'The installed no-answer annotation is outside the exact 06 rollout.'
    }
    $image = $stationStandbyVoiceImage
    $init = 'station-worker-init'
    if ($scope) {
        if ($scope -cnotmatch '\A[a-f0-9]{10}\z') { throw 'Invalid physical Station rollout scope.' }
        $image = if ($isNoAnswer) {
            if ($noAnswer.voice -cne 'docker.io/projectpoutine-v2/voice@sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74' -or
                $noAnswer.browserSHA256 -cne 'fd0068821a2968d84790bae8734e4094c48389a87046d0e592c84aea16abd00e' -or
                $noAnswer.voicewatchSHA256 -cne 'b28e56c546c4aab94e3304806ea6e9261b7ecb51e680175b50eb957995773ebf' -or
                (!$SuccessorPreparation -and !$RestartReadback -and $noAnswer.podUID -and $Pod.metadata.uid -cne $noAnswer.podUID)) {
                throw 'The exact 06 no-answer Voice image or Pod is not commissioned.'
            }
            $noAnswer.voice
        } elseif ($scope -ceq $stationDiagnosticImages.manual333.rollout) {
            $stationDiagnosticImages.manual333.voice
        } elseif ($scope -ceq $stationDiagnosticImages.manual333Retry.rollout) {
            $stationDiagnosticImages.manual333Retry.voice
        } elseif ($scope -ceq $stationDiagnosticImages.manual333Next.rollout) {
            $stationDiagnosticImages.manual333Next.voice
        } elseif ($scope -cin @($stationDiagnosticImages.platformPreflight333.rollout,$stationDiagnosticImages.platformPreflight333Retry.rollout)) {
            $firstFault = $scope -ceq $stationDiagnosticImages.platformPreflight333.rollout
            $fault = if ($firstFault) { $stationDiagnosticImages.platformPreflight333 } else { $stationDiagnosticImages.platformPreflight333Retry }
            $requiredScope = if ($firstFault) { '333dec1604' } else { '333dec1605' }
            if ($fault.scope -cne $requiredScope -or $fault.voice -cne
                'docker.io/projectpoutine-v2/voice@sha256:542cb0c2a2a00d2f1ed0f410b82c8e3f40b78287b7afaa7f52ec77bf3da5f811') {
                throw 'The exact platform preflight Voice image is not commissioned.'
            }
            $fault.voice
        } elseif ($Pod.spec.containers[0].image -ceq $stationDiagnosticImages.voice) {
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
        if ($isNoAnswer) {
            $actors += '|station-no-answer-station|station-no-answer-recipient|station-no-answer-apply'
            $init += '|station-no-answer-worker-init'
            $witnessClaims = @('station','recipient') | ForEach-Object { "callback-station-no-answer-$_-spool-$candidateScope" }
            $claims = @($Pod.spec.volumes.persistentVolumeClaim.claimName | Where-Object { $_ })
            if ($claims.Count -ne 10 -or @($claims | Sort-Object -Unique).Count -ne 10 -or
                @($witnessClaims | Where-Object { $_ -cnotin $claims }).Count -or 'voice-observations' -cnotin $claims) {
                throw 'The exact 06 Voice observations, ordinary claims or independent witness claims changed.'
            }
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
