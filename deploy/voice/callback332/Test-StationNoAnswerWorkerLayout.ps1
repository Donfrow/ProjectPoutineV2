[CmdletBinding()]
param([Parameter(Mandatory)][string] $BaselineTemplate)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot '../../local/CallbackStationPhysicalWorkerLayout.ps1')

function ExactJson($Value) { ConvertTo-Json -InputObject $Value -Depth 55 -Compress }
function Reject-Layout([scriptblock] $Run) {
    try { $null = & $Run } catch { return }
    throw 'An invalid no-answer candidate rendered successfully.'
}

$baseline = Get-Content -LiteralPath $BaselineTemplate -Raw | ConvertFrom-Json
$original = ExactJson $baseline
$delivery = ($baseline.spec.volumes | Where-Object name -CEQ 'completion-report-tls-source').secret.secretName
$install = @{
    CandidateScope = '333dec1601'
    DeliveryCredentialScope = $delivery -creplace '-terminal-reporter\z',''
    StationSpoolClaim = 'callback-station-no-answer-station-spool-333dec1601'
    RecipientSpoolClaim = 'callback-station-no-answer-recipient-spool-333dec1601'
}
$candidate = Add-CallbackStationNoAnswerWorkerLayout -Template $baseline @install
if ((ExactJson $baseline) -cne $original -or $baseline.spec.containers.Count -ne 24 -or
    $candidate.spec.containers.Count -ne 27 -or $candidate.spec.initContainers.Count -ne 6 -or
    $candidate.metadata.annotations.'projectpoutine.station-no-answer-candidate' -cne $install.CandidateScope) {
    throw 'The no-answer overlay changed the default layout or created the wrong candidate.'
}

$spec = $candidate.spec
Assert-CallbackStationPhysicalWorkerStorage $spec -IncludeMiddle -IncludeNoAnswer
Reject-Layout { Assert-CallbackStationPhysicalWorkerStorage $spec -IncludeMiddle }
foreach ($lane in 'admission','station','recipient','apply') {
    $altered = ExactJson $spec | ConvertFrom-Json
    $sender = $altered.containers | Where-Object name -CEQ 'station-completion-plan-publisher'
    $scopeMount = $sender.volumeMounts | Where-Object name -CEQ "no-answer-$lane-scope"
    $scopeMount.subPath = 'private'
    Reject-Layout { Assert-CallbackStationPhysicalWorkerStorage $altered -IncludeMiddle -IncludeNoAnswer }
}
$roles = [ordered]@{station=65554;recipient=65555;apply=65556}
$publisher = $spec.containers | Where-Object name -CEQ 'station-completion-plan-publisher'
$initializer = $spec.initContainers | Where-Object name -CEQ 'station-no-answer-worker-init'
if ($initializer.securityContext.runAsUser -ne 65532 -or !$initializer.securityContext.readOnlyRootFilesystem -or
    $initializer.securityContext.allowPrivilegeEscalation -ne $false -or $initializer.env -or
    ($initializer.securityContext.capabilities.drop -join '|') -cne 'ALL' -or
    @($initializer.volumeMounts | Where-Object name -CLike '*-spool').Count) {
    throw 'The TLS initializer escaped its restricted input-copy boundary.'
}

$gate = @($spec.volumes | Where-Object name -CEQ 'no-answer-gate')
$gateOwners = @($spec.containers | Where-Object { $_.volumeMounts.name -ccontains 'no-answer-gate' })
$sender = $spec.containers | Where-Object name -CEQ 'station-physical-admission'
$recipient = $spec.containers | Where-Object name -CEQ 'station-no-answer-recipient'
$sendGate = @($sender.volumeMounts | Where-Object name -CEQ 'no-answer-gate')
$receiveGate = @($recipient.volumeMounts | Where-Object name -CEQ 'no-answer-gate')
if ($gate.Count -ne 1 -or $gate[0].emptyDir.medium -cne 'Memory' -or $gate[0].emptyDir.sizeLimit -cne '1Mi' -or
    ($gateOwners.name -join '|') -cne 'station-physical-admission|station-no-answer-recipient' -or
    @($spec.initContainers | Where-Object { $_.volumeMounts.name -ccontains 'no-answer-gate' }).Count -or
    $sender.securityContext.runAsUser -ne 65538 -or $sender.securityContext.runAsGroup -ne 65532 -or
    $recipient.securityContext.runAsUser -ne 65555 -or $sendGate.Count -ne 1 -or $receiveGate.Count -ne 1 -or
    $sendGate[0].mountPath -cne '/station-no-answer-gate' -or $receiveGate[0].mountPath -cne '/station-no-answer-gate' -or
    $sendGate[0].readOnly -ne $true -or ($receiveGate[0].PSObject.Properties['readOnly'] -and $receiveGate[0].readOnly -ne $false) -or
    $sendGate[0].subPath -or $receiveGate[0].subPath -or $sendGate[0].subPathExpr -or $receiveGate[0].subPathExpr -or
    $recipient.command[2] -cnotmatch 'chmod 2750' -or $recipient.command[2] -cnotmatch '65555:65532:2750' -or
    $recipient.command[2] -cnotmatch '/station-no-answer-gate/gate/control') {
    throw 'The two-role memory-backed gate did not preserve its isolated ownership and mount modes.'
}

$admissionInput = @($spec.volumes | Where-Object name -CEQ 'no-answer-admission-scope')
$inputOwners = @($spec.containers | Where-Object { $_.volumeMounts.name -ccontains 'no-answer-admission-scope' })
$sendInput = @($sender.volumeMounts | Where-Object name -CEQ 'no-answer-admission-scope')
$publishInput = @($publisher.volumeMounts | Where-Object name -CEQ 'no-answer-admission-scope')
$senderOptIn = @($sender.env | Where-Object name -CEQ 'V2_CALLBACK_STATION_PHYSICAL_RINGING')
if ($admissionInput.Count -ne 1 -or $admissionInput[0].emptyDir.medium -cne 'Memory' -or $admissionInput[0].emptyDir.sizeLimit -cne '1Mi' -or
    ($inputOwners.name -join '|') -cne 'station-physical-admission|station-completion-plan-publisher' -or
    (@($spec.initContainers | Where-Object { $_.volumeMounts.name -ccontains 'no-answer-admission-scope' }).name -join '|') -cne 'station-no-answer-worker-init' -or
    $sendInput.Count -ne 1 -or $publishInput.Count -ne 1 -or $senderOptIn.Count -ne 1 -or $senderOptIn[0].value -cne '1' -or $senderOptIn[0].valueFrom -or
    $sendInput[0].mountPath -cne '/station-physical-admission/no-answer.json' -or $sendInput[0].subPath -cne 'input/no-answer.json' -or !$sendInput[0].readOnly -or
    $publishInput[0].mountPath -cne '/station-no-answer-admission-scope/input' -or $publishInput[0].subPath -cne 'input' -or $publishInput[0].readOnly -or
    $initializer.command[2] -cnotmatch '/setup/admission/scope/input/no-answer.json' -or $initializer.command[2] -cnotmatch '65532:65532:440:1') {
    throw 'Admission did not receive exactly one sealed, read-only plan file from its separate publisher.'
}

foreach ($role in $roles.GetEnumerator()) {
    $lane = "no-answer-$($role.Key)"
    $actor = $spec.containers | Where-Object name -CEQ "station-$lane"
    $mounts = @($actor.volumeMounts)
    $claims = @($mounts | Where-Object { !$_.readOnly -and $_.name -cne 'no-answer-gate' })
    $security = $actor.securityContext
    $envNames = $actor.env.name -join '|'
    if ($security.runAsUser -ne $role.Value -or $security.runAsGroup -ne 65532 -or !$security.runAsNonRoot -or
        !$security.readOnlyRootFilesystem -or $security.allowPrivilegeEscalation -ne $false -or
        ($security.capabilities.drop -join '|') -cne 'ALL' -or $actor.ports -or $actor.envFrom -or
        $envNames -cne 'V2_CALLBACK_WORKER_INGRESS|V2_CALLBACK_WORKER_SERVER_SHA256|V2_CALLBACK_STATION_PHYSICAL_RINGING' -or
        $actor.command[2] -notmatch 'while :;' -or $actor.command[2] -match 'voicewatch|station-apply-no-answer') {
        throw "The $($role.Key) process escaped its idle, least-privilege boundary."
    }
    $identity = $spec.volumes | Where-Object name -CEQ "$lane-tls-source"
    if ($identity.secret.secretName -cne "$($install.DeliveryCredentialScope)-$lane" -or
        ($identity.secret.items.key -join '|') -cne 'ca.crt|tls.crt|tls.key' -or
        ($mounts[0].name -cne "$lane-scope" -or $mounts[0].mountPath -cne '/station-no-answer-scope' -or !$mounts[0].readOnly) -or
        ($mounts[1].name -cne "$lane-tls" -or $mounts[1].mountPath -cne '/station-no-answer-tls' -or !$mounts[1].readOnly) -or
        @($spec.containers | Where-Object { $_.name -cne $actor.name -and $_.volumeMounts.name -ccontains "$lane-tls" }).Count) {
        throw "The $($role.Key) scope or TLS material is shared or incorrect."
    }
    $publishMount = @($publisher.volumeMounts | Where-Object name -CEQ "$lane-scope")
    if ($publishMount.Count -ne 1 -or $publishMount[0].mountPath -cne "/station-$lane-scope/input" -or
        $publishMount[0].subPath -cne 'input' -or $publishMount[0].readOnly) { throw 'Invalid scope publisher mount.' }
    if ($role.Key -ceq 'apply') {
        if ($claims.Count -or $mounts.Count -ne 2) { throw 'The applier received a durable spool or an extra mount.' }
    } elseif ($claims.Count -ne 1 -or $mounts.Count -ne (4 + [int]($role.Key -ceq 'recipient')) -or $claims[0].name -cne "$lane-spool" -or
        $claims[0].mountPath -cne '/station-no-answer-spool' -or $actor.command[2] -notmatch '/station-no-answer-spool/private' -or
        ($mounts[2].name -cne "$lane-esl" -or $mounts[2].mountPath -cne '/station-no-answer-scope/input/esl-password' -or
         $mounts[2].subPath -cne 'input/esl-password' -or !$mounts[2].readOnly) -or
        @($spec.containers | Where-Object { $_.name -cne $actor.name -and $_.volumeMounts.name -ccontains "$lane-esl" }).Count) {
        throw 'A witness lacks its own private durable spool or restricted ESL file.'
    }
}

$remaining = ExactJson $candidate | ConvertFrom-Json
$remaining.spec.containers = @($remaining.spec.containers | Where-Object name -CNotLike 'station-no-answer-*')
$remaining.spec.initContainers = @($remaining.spec.initContainers | Where-Object name -CNE 'station-no-answer-worker-init')
$remaining.spec.volumes = @($remaining.spec.volumes | Where-Object name -CNotLike 'no-answer-*')
$init = $remaining.spec.initContainers | Where-Object name -CEQ 'station-prebridge-init'
$originalInit = $baseline.spec.initContainers | Where-Object name -CEQ 'station-prebridge-init'
$suffix = @'
mountpoint=/prepare/admission-signer/private/no-answer.json
test ! -L "$mountpoint"
if [ ! -e "$mountpoint" ]; then
    (set -C; : > "$mountpoint")
    chmod 0440 "$mountpoint"
fi
test -f "$mountpoint" && test "$(stat -c '%u:%g:%a:%h:%s' "$mountpoint")" = '65532:65532:440:1:0'
'@
if ($init.command[2].Replace("`r",'') -cne ($originalInit.command[2] + "`n" + $suffix).Replace("`r",'')) {
    throw 'The admission mountpoint changed outside the exact protected initializer.'
}
$init.command[2] = $originalInit.command[2]
$oldPublisher = $remaining.spec.containers | Where-Object name -CEQ 'station-completion-plan-publisher'
$oldPublisher.volumeMounts = @($oldPublisher.volumeMounts | Where-Object name -CNotLike 'no-answer-*')
$oldAdmission = $remaining.spec.containers | Where-Object name -CEQ 'station-physical-admission'
$baselineAdmission = $baseline.spec.containers | Where-Object name -CEQ 'station-physical-admission'
$oldAdmission.volumeMounts = @($oldAdmission.volumeMounts | Where-Object name -CNotLike 'no-answer-*')
$oldAdmission.securityContext.runAsGroup = $baselineAdmission.securityContext.runAsGroup
if ($baselineAdmission.PSObject.Properties['env']) {
    $oldAdmission.env = @($oldAdmission.env | Where-Object name -CNE 'V2_CALLBACK_STATION_PHYSICAL_RINGING')
} else {
    $oldAdmission.PSObject.Properties.Remove('env')
}
$remaining.metadata.annotations.PSObject.Properties.Remove('projectpoutine.station-no-answer-candidate')
if (!$baseline.metadata.PSObject.Properties['annotations']) { $remaining.metadata.PSObject.Properties.Remove('annotations') }
if ((ExactJson $remaining) -cne $original) { throw 'The candidate changed a baseline field.' }

Reject-Layout { Add-CallbackStationNoAnswerWorkerLayout -Template $candidate @install }
$wrong = $install.Clone()
$wrong.RecipientSpoolClaim = $wrong.StationSpoolClaim
Reject-Layout { Add-CallbackStationNoAnswerWorkerLayout -Template $baseline @wrong }
$wrong = $install.Clone()
$wrong.DeliveryCredentialScope = 'callback-station-delivery-0000000000'
Reject-Layout { Add-CallbackStationNoAnswerWorkerLayout -Template $baseline @wrong }
$wrong = ExactJson $baseline | ConvertFrom-Json
$wrong.spec | Add-Member -NotePropertyName shareProcessNamespace -NotePropertyValue $true -Force
Reject-Layout { Add-CallbackStationNoAnswerWorkerLayout -Template $wrong @install }
$wrong = ExactJson $baseline | ConvertFrom-Json
($wrong.spec.containers | Where-Object name -CEQ 'station-physical-admission').securityContext.runAsGroup = 65532
Reject-Layout { Add-CallbackStationNoAnswerWorkerLayout -Template $wrong @install }
$wrong = ExactJson $baseline | ConvertFrom-Json
($wrong.spec.containers | Where-Object name -CEQ 'station-completion-plan-publisher').volumeMounts +=
    [pscustomobject]@{name='physical-foreign-plan';mountPath='/station-no-answer-admission-scope/input';readOnly=$false}
Reject-Layout { Add-CallbackStationNoAnswerWorkerLayout -Template $wrong @install }

Write-Output 'Rendered 27-actor candidate passed role, gate, mount, credential and spool isolation. The 24-actor baseline is unchanged.'
