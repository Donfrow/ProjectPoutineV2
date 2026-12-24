. (Join-Path $PSScriptRoot 'CallbackStationPreBridgeWorkerLayout.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationCompletionWorkerLayout.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationMiddleWorkerLayout.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationNoAnswerWorkerLayout.ps1')

function New-CallbackStationPhysicalWorkerTemplate {
    [CmdletBinding(DefaultParameterSetName='PreBridgeAndCompletion')]
    param(
        [Parameter(Mandatory)] $Template,
        [Parameter(Mandatory)][string] $DeliveryCredentialScope,
        [Parameter(Mandatory)][string] $NativePinConfigMap,
        [Parameter(Mandatory)][string] $CustodyClaim,
        [Parameter(Mandatory)][string] $RecipientEvidenceClaim,
        [Parameter(Mandatory)][string] $ParkProofClaim,
        [Parameter(Mandatory)][string] $EndSpoolClaim,
        [Parameter(Mandatory)][string] $TerminalSpoolClaim,
        [Parameter(Mandatory,ParameterSetName='AllPhysicalWorkers')][string] $PickupSourceConfigMap,
        [Parameter(Mandatory,ParameterSetName='AllPhysicalWorkers')][string] $ConnectedSignerSecret,
        [Parameter(Mandatory,ParameterSetName='AllPhysicalWorkers')][string] $BridgeSpoolClaim,
        [Parameter(Mandatory,ParameterSetName='AllPhysicalWorkers')][string] $ConnectedSpoolClaim,
        [Parameter(ParameterSetName='AllPhysicalWorkers')][string] $NoAnswerCandidateScope,
        [Parameter(ParameterSetName='AllPhysicalWorkers')][string] $NoAnswerStationSpoolClaim,
        [Parameter(ParameterSetName='AllPhysicalWorkers')][string] $NoAnswerRecipientSpoolClaim
    )

    $preBridge = New-CallbackStationPreBridgeWorkerTemplate -Template $Template -DeliveryCredentialScope $DeliveryCredentialScope `
        -CustodyClaim $CustodyClaim -RecipientEvidenceClaim $RecipientEvidenceClaim -ParkProofClaim $ParkProofClaim
    $completion = New-CallbackStationCompletionWorkerTemplate -Template $Template -DeliveryCredentialScope $DeliveryCredentialScope `
        -NativePinConfigMap $NativePinConfigMap -EndSpoolClaim $EndSpoolClaim -TerminalSpoolClaim $TerminalSpoolClaim
    $candidate = Join-CallbackStationPhysicalWorkerOverlays $Template $preBridge $completion
    if ($PSCmdlet.ParameterSetName -ceq 'AllPhysicalWorkers') {
        $candidate = Add-CallbackStationMiddleWorkerLayout -Template $candidate -DeliveryCredentialScope $DeliveryCredentialScope `
            -PickupSourceConfigMap $PickupSourceConfigMap -ConnectedSignerSecret $ConnectedSignerSecret `
            -BridgeSpoolClaim $BridgeSpoolClaim -ConnectedSpoolClaim $ConnectedSpoolClaim
        Assert-CallbackStationPhysicalWorkerStorage $candidate.spec -IncludeMiddle
        if ($NoAnswerCandidateScope -or $NoAnswerStationSpoolClaim -or $NoAnswerRecipientSpoolClaim) {
            if (!$NoAnswerCandidateScope -or !$NoAnswerStationSpoolClaim -or !$NoAnswerRecipientSpoolClaim) {
                throw 'A no-answer candidate requires its exact scope and both witness spool claims.'
            }
            $candidate = Add-CallbackStationNoAnswerWorkerLayout -Template $candidate -CandidateScope $NoAnswerCandidateScope `
                -DeliveryCredentialScope $DeliveryCredentialScope -StationSpoolClaim $NoAnswerStationSpoolClaim `
                -RecipientSpoolClaim $NoAnswerRecipientSpoolClaim
        }
    }
    $candidate
}

function Join-CallbackStationPhysicalWorkerOverlays($Baseline,$PreBridge,$Completion) {
    function LayoutJSON($Value) { ConvertTo-Json -InputObject $Value -Depth 55 -Compress }
    function LayoutCore($Template) {
        $copy = LayoutJSON $Template | ConvertFrom-Json
        foreach ($field in @('containers','initContainers','volumes')) { $copy.spec.PSObject.Properties.Remove($field) }
        $copy.spec.securityContext.PSObject.Properties.Remove('fsGroupChangePolicy')
        LayoutJSON $copy
    }
    function MountIdentity($Mounts) {
        ($Mounts | ForEach-Object { '{0},{1},{2},{3}' -f $_.name,$_.mountPath,$_.subPath,[int][bool]$_.readOnly }) -join '|'
    }
    function WithoutMounts($Actor) {
        $copy = LayoutJSON $Actor | ConvertFrom-Json
        $copy.PSObject.Properties.Remove('volumeMounts')
        LayoutJSON $copy
    }

    $baseNames = 'voice-switch|voice-observer|voice-browser|station-relay|station-witness|station-browser-adapter'
    $preNames = 'station-prebridge-plan-publisher|station-recipient-control|station-terminal-writer|station-terminal-inspect|station-terminal-proof|station-physical-transfer|station-physical-admission|station-recipient-broker|station-recipient-reader|station-park-proof-reporter'
    $completionNames = 'station-physical-end|station-physical-terminal-pair|station-physical-wrap|station-physical-pickup-project|station-completion-plan-publisher'
    $base = $Baseline.spec
    $pre = $PreBridge.spec
    $post = $Completion.spec
    if (($base.containers.name -join '|') -cne $baseNames -or
        ($base.initContainers.name -join '|') -cne 'station-worker-init' -or
        ($pre.containers.name -join '|') -cne "$baseNames|$preNames" -or
        ($post.containers.name -join '|') -cne "$baseNames|$completionNames" -or
        ($pre.initContainers.name -join '|') -cne 'station-worker-init|station-prebridge-init|station-prebridge-custody-init' -or
        ($post.initContainers.name -join '|') -cne 'station-worker-init|station-completion-worker-init' -or
        $pre.securityContext.fsGroupChangePolicy -cne 'OnRootMismatch' -or $post.securityContext.fsGroupChangePolicy -cne 'OnRootMismatch') {
        throw 'The exact six-process baseline or physical overlay actor order changed.'
    }
    $core = LayoutCore $Baseline
    if ((LayoutCore $PreBridge) -cne $core -or (LayoutCore $Completion) -cne $core -or
        (LayoutJSON $pre.initContainers[0]) -cne (LayoutJSON $base.initContainers[0]) -or
        (LayoutJSON $post.initContainers[0]) -cne (LayoutJSON $base.initContainers[0])) {
        throw 'An overlay changed installed metadata, security settings or the existing initializer.'
    }
    $lastBaseVolume = $base.volumes.Count - 1
    $baseVolumes = LayoutJSON @($base.volumes)
    if ($lastBaseVolume -lt 0 -or $pre.volumes.Count -le $base.volumes.Count -or $post.volumes.Count -le $base.volumes.Count -or
        (LayoutJSON @($pre.volumes[0..$lastBaseVolume])) -cne $baseVolumes -or
        (LayoutJSON @($post.volumes[0..$lastBaseVolume])) -cne $baseVolumes) {
        throw 'An overlay changed a baseline Voice volume.'
    }
    $preVolumes = @($pre.volumes[$base.volumes.Count..($pre.volumes.Count-1)])
    $postVolumes = @($post.volumes[$base.volumes.Count..($post.volumes.Count-1)])
    if (@($preVolumes | Where-Object name -CNotMatch '^prebridge-').Count -or
        @($postVolumes | Where-Object name -CNotMatch '^completion-').Count) {
        throw 'A physical worker overlay escaped its volume namespace.'
    }

    $extraMounts = @{
        'station-relay' = @(
            'prebridge-plans,/station-relay-input/park-challenge,park-challenge,1',
            'prebridge-park-ipc,/station-park,private,0',
            'prebridge-plans,/station-terminal-plan,terminal,1',
            'prebridge-terminal-control,/station-terminal-control,private,1',
            'prebridge-terminal-report,/station-terminal-report,private,0',
            'prebridge-plans,/station-custody-transfer-secret,transfer-secret,1',
            'prebridge-transfer-ready,/station-custody-transfer-ready,private,0',
            'prebridge-admission-handoff,/station-physical-admission-handoff,private,0',
            'prebridge-admission-plan,/station-recipient-admission-plan,,0',
            'prebridge-admission-evidence,/station-recipient-admission-evidence,,1',
            'prebridge-plans,/station-recipient-park-pins/input,receipt-pins,1',
            'prebridge-park-proof-ipc,/station-recipient-park-proof,private,0',
            'prebridge-plans,/station-recipient-park-proof-plan/input,park-proof,1'
        )
        'station-witness' = @(
            'prebridge-park-ipc,/station-park,private,1',
            'prebridge-plans,/station-park-witness,park-witness,1',
            'prebridge-checkpoint-tls,/station-park-proof,private,1',
            'prebridge-plans,/station-park-proof/scope.json,checkpoint.json,1'
        )
    }
    for ($i=0; $i -lt 6; $i++) {
        $actor = $base.containers[$i]
        $preActor = $pre.containers[$i]
        if ((LayoutJSON $post.containers[$i]) -cne (LayoutJSON $actor) -or
            (WithoutMounts $preActor) -cne (WithoutMounts $actor)) {
            throw 'An overlay changed an existing Voice process, environment or credential reference.'
        }
        $mounts = @((MountIdentity $actor.volumeMounts), ($extraMounts[$actor.name] -join '|')) |
            Where-Object { $_ }
        if ((MountIdentity $preActor.volumeMounts) -cne ($mounts -join '|')) {
            throw 'A baseline worker received an unapproved pre-bridge mount.'
        }
    }

    $candidate = LayoutJSON $PreBridge | ConvertFrom-Json
    $spec = $candidate.spec
    $spec.containers += @($post.containers[6..10])
    $spec.initContainers += $post.initContainers[1]
    $spec.volumes += $postVolumes
    $writer = @($spec.containers | Where-Object name -CEQ 'station-terminal-writer')[0]
    $reporter = @($spec.containers | Where-Object name -CEQ 'station-physical-terminal-pair')[0]
    if ($writer.securityContext.runAsUser -ne 65533 -or $writer.securityContext.runAsGroup -ne 65533 -or
        $reporter.securityContext.runAsUser -ne 65544 -or $reporter.securityContext.runAsGroup -ne 65532) {
        throw 'V6 custody exchange requires its original writer and reporter identities.'
    }
    $writer.volumeMounts += @(
        [pscustomobject]@{name='completion-terminal-source';mountPath='/station-physical-terminal-pair-source';readOnly=$false},
        [pscustomobject]@{name='completion-terminal-audit';mountPath='/station-physical-terminal-pair-audit';readOnly=$true}
    )
    Assert-CallbackStationPhysicalWorkerStorage $spec
    $candidate
}

function Assert-CallbackStationPhysicalWorkerStorage($Spec,[switch]$IncludeMiddle,[switch]$IncludeNoAnswer) {
    $all = @($Spec.containers) + @($Spec.initContainers)
    $actorNames = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    $claimNames = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    $volumes = @{}
    foreach ($volume in $Spec.volumes) {
        if ($volume.name -cnotmatch '^[a-z0-9][a-z0-9-]*$' -or $volumes.ContainsKey($volume.name)) {
            throw 'The physical worker topology contains a colliding or invalid volume name.'
        }
        if ($volume.persistentVolumeClaim -and ($volume.persistentVolumeClaim.claimName -cnotmatch '^[a-z0-9][a-z0-9-]*$' -or
            !$claimNames.Add($volume.persistentVolumeClaim.claimName))) {
            throw 'Physical worker journals must have distinct exact claim names.'
        }
        $volumes[$volume.name] = $volume
    }

    $allowed = @{
        'completion-terminal-source'=@{
            'station-terminal-writer'='/station-physical-terminal-pair-source,,0'
            'station-physical-terminal-pair'='/station-physical-terminal-pair-source,,1'
        }
        'completion-terminal-audit'=@{
            'station-terminal-writer'='/station-physical-terminal-pair-audit,,1'
            'station-completion-plan-publisher'='/station-physical-terminal-pair-audit/input,input,0'
            'station-completion-worker-init'='/setup/report/audit,,0'
        }
    }
    $consumed = @{ 'completion-terminal-source'=0; 'completion-terminal-audit'=0 }
    $publisherVolumes = @{
        'station-prebridge-plan-publisher'=@('prebridge-plans')
        'station-completion-plan-publisher'=@('completion-end-plan','completion-report-plan','completion-wrap-plan','completion-pickup-plan','completion-terminal-audit')
    }
    $middlePublication = @{}
    if ($IncludeMiddle) {
        $middlePublication = @{
            'middle-bridge-plan'='/station-physical-bridge-plan/input,input,0'
            'middle-connected-plan'='/station-physical-connected-plan/input,input,0'
            'middle-pickup-media-audit'='/station-physical-pickup-audit/input,input,0'
            'middle-native-source-id'='/station-pickup-source-ids/native,private/source-id,1'
            'middle-station-source-id'='/station-pickup-source-ids/station,private/source-id,1'
            'middle-recipient-source-id'='/station-pickup-source-ids/recipient,private/source-id,1'
        }
        $publisherVolumes['station-completion-plan-publisher'] += @($middlePublication.Keys)
    }
    if ($IncludeNoAnswer) {
        if (!$IncludeMiddle) { throw 'The no-answer worker requires the middle publisher.' }
        $publisherVolumes['station-completion-plan-publisher'] += 'no-answer-admission-scope'
        $allowed['no-answer-admission-scope'] = @{
            'station-physical-admission'='/station-physical-admission/no-answer.json,input/no-answer.json,1'
            'station-completion-plan-publisher'='/station-no-answer-admission-scope/input,input,0'
            'station-no-answer-worker-init'='/setup/admission/scope,,0'
        }
        $consumed['no-answer-admission-scope'] = 0
        foreach ($role in 'station','recipient','apply') {
            $scopeName = "no-answer-$role-scope"
            $publisherVolumes['station-completion-plan-publisher'] += $scopeName
            $allowed[$scopeName] = @{
                "station-no-answer-$role"='/station-no-answer-scope,,1'
                'station-completion-plan-publisher'="/station-$scopeName/input,input,0"
                'station-no-answer-worker-init'="/setup/$role/scope,,0"
            }
            $consumed[$scopeName] = 0
        }
    }
    $privateInitializers = @{
        prebridge='station-prebridge-init';completion='station-completion-worker-init';middle='station-middle-worker-init'
    }
    foreach ($actor in $all) {
        if ($actor.name -cnotmatch '^[a-z0-9][a-z0-9-]*$' -or !$actorNames.Add($actor.name)) {
            throw 'The physical worker topology contains a colliding or invalid actor name.'
        }
        if ($publisherVolumes.ContainsKey($actor.name) -and
            (@($actor.volumeMounts).Count -ne $publisherVolumes[$actor.name].Count -or
                @($actor.volumeMounts | Where-Object { $_.name -cnotin $publisherVolumes[$actor.name] }).Count -or
                $actor.env -or $actor.envFrom -or $actor.securityContext.runAsUser -ne 65532 -or
                $actor.securityContext.runAsGroup -ne 65532 -or !$actor.securityContext.readOnlyRootFilesystem -or
                $actor.securityContext.allowPrivilegeEscalation -ne $false)) {
            throw 'A physical plan publisher escaped its plan-only boundary.'
        }
        $paths = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
        $publisherNames = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
        foreach ($mount in $actor.volumeMounts) {
            if (!$volumes.ContainsKey($mount.name) -or $mount.mountPath -cnotmatch '^/[a-zA-Z0-9_.-]+(/[a-zA-Z0-9_.-]+)*$' -or
                @($mount.mountPath.Split('/') | Where-Object { $_ -cin @('.','..') }).Count -or
                $mount.subPathExpr -or $mount.mountPropagation -or !$paths.Add($mount.mountPath)) {
                throw 'The physical worker topology contains a colliding or invalid mount.'
            }
            if ($mount.subPath -and ($mount.subPath -cnotmatch '^[a-zA-Z0-9_.-]+(/[a-zA-Z0-9_.-]+)*$' -or
                @($mount.subPath.Split('/') | Where-Object { $_ -cin @('.','..') }).Count)) {
                throw 'A physical worker mount has an invalid subpath.'
            }
            if ($publisherVolumes.ContainsKey($actor.name) -and !$publisherNames.Add($mount.name)) {
                throw 'A physical plan publisher has duplicated or substituted a plan mount.'
            }
            $identity = '{0},{1},{2}' -f $mount.mountPath,$mount.subPath,[int][bool]$mount.readOnly
            if ($publisherVolumes.ContainsKey($actor.name)) {
                if ($middlePublication.ContainsKey($mount.name)) {
                    if ($identity -cne $middlePublication[$mount.name]) { throw 'A middle plan or source-ID publication mount changed.' }
                } elseif ($mount.readOnly) { throw 'A physical plan publisher escaped its plan-only boundary.' }
            }
            if (($volumes[$mount.name].secret -or $volumes[$mount.name].configMap) -and $mount.name -cmatch '^(prebridge|completion|middle)-') {
                if ($actor.name -cne $privateInitializers[$Matches[1]] -or !$mount.readOnly) {
                    throw 'An overlay projected a private source outside its restricted initializer.'
                }
            }
            if ($allowed.ContainsKey($mount.name)) {
                if ($allowed[$mount.name][$actor.name] -cne $identity) {
                    throw 'An actor has unauthorized access to a V6 custody exchange volume.'
                }
                $consumed[$mount.name]++
            }
        }
    }
    foreach ($name in $allowed.Keys) {
        if ($volumes[$name].emptyDir.medium -cne 'Memory' -or $consumed[$name] -ne $allowed[$name].Count) {
            throw 'The exact V6 custody exchange volumes or mounts are incomplete.'
        }
    }
}
