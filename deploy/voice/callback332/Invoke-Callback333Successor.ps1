[CmdletBinding()]
param([Parameter(Mandatory)][ValidateSet('Intake','Preflight','Attempt')][string] $Phase)

$ErrorActionPreference='Stop'
$root=(Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
. (Join-Path $root 'deploy/local/CallbackStationReplacementTransition.ps1')
$pin=Get-Callback333EleventhIdentity
$scope=$pin.replacementScope
$work=Join-Path $root '.cache/ppv2-333-installed-candidate'
$prefix=Join-Path $work 'no-answer-eleventh'
$driver=Join-Path $PSScriptRoot 'installed-physical-acceptance.cjs'
$intake=Join-Path $PSScriptRoot 'Invoke-InstalledCallbackIntake.ps1'
$utf8=[Text.UTF8Encoding]::new($false)
function Save-Once([string]$File,[string]$Body) {
    $stream=[IO.File]::Open($File,[IO.FileMode]::CreateNew,[IO.FileAccess]::Write,[IO.FileShare]::None)
    try {
        $data=$utf8.GetBytes($Body)
        $stream.Write($data,0,$data.Length)
        $stream.Flush($true)
    } finally { $stream.Dispose() }
}
function Check-Intake($Record) {
    if ($Record.action -cne 'callback-waiting' -or $Record.replacementScope -cne $scope -or
        $Record.binding -cne $pin.binding -or $Record.voicePod -cne $pin.podUID -or
        $Record.interaction -cnotmatch '\A[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z') {
        throw 'The installed intake does not match the commissioned successor.'
    }
}
if ($Phase -ceq 'Intake') {
    & $intake -ReplacementScope $scope | Out-Null
    Save-Once "$prefix-intake.started" $pin.binding
    $output=& $intake -ReplacementScope $scope -Run
    Save-Once "$prefix-intake.json" ($output -join [char]10)
    Check-Intake ($output | ConvertFrom-Json)
    return $output
}
$record=Get-Content -Raw -LiteralPath "$prefix-intake.json" | ConvertFrom-Json
Check-Intake $record
$check=& node.exe $driver $record.interaction --preflight $scope
if ($LASTEXITCODE) { throw 'Successor preflight stopped before the offer.' }
$state=$check | ConvertFrom-Json
if (!$state.ready -or $state.core -cne $pin.acceptanceVoiceCore -or $state.tenant -cne $pin.tenant -or
    $state.replacementScope -cne $scope -or $state.queue -cne $pin.queue) { throw 'Successor preflight changed.' }
if ($Phase -ceq 'Preflight') { return $check }
Save-Once "$prefix-attempt.started" $record.interaction
$output=& node.exe $driver $record.interaction --run-no-answer $scope
if ($LASTEXITCODE) { throw 'Read the original attempt and custody state before recovery.' }
Save-Once "$prefix-installed.json" ($output -join [char]10)
$result=$output | ConvertFrom-Json
if ($result.interaction -cne $record.interaction -or !$result.sealed -or !$result.resume.observedBeforeDue -or
    $result.proof.outcome.customerAttemptCount -ne 1) { throw 'No-answer outcome or resume evidence missing.' }
return $output
