[CmdletBinding()]
param(
    [Parameter(Mandatory)][string] $NativeArchive,
    [Parameter(Mandatory)][ValidatePattern('^sha256:[a-f0-9]{64}$')][string] $NativeImageDigest,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $NativeArchiveSHA256,
    [Parameter(Mandatory)][ValidatePattern('^sha256:[a-f0-9]{64}$')][string] $PreflightImageDigest,
    [Parameter(Mandatory)][string] $LinuxStationRelayTest
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$work = New-Item -ItemType Directory -Path (Join-Path $root ('.cache/callback-333-suite-' + [Guid]::NewGuid().ToString('N')))
$proof = Join-Path $work.FullName 'native-no-answer.log'

& (Join-Path $PSScriptRoot 'Test-NativePlatformPreflight.ps1') -VoiceDigest $PreflightImageDigest -Probe $LinuxStationRelayTest
& (Join-Path $PSScriptRoot 'Test-DisposableCallLaterChrome.ps1')
& (Join-Path $PSScriptRoot 'Test-DisposableCallLaterChrome.ps1') -PlatformPreflight
& (Join-Path $PSScriptRoot 'Test-PhysicalRingingNative.ps1') -CandidateArchive $NativeArchive -ImageDigest $NativeImageDigest -ArchiveSHA256 $NativeArchiveSHA256 -ExportProof |
    Tee-Object -FilePath $proof
& (Join-Path $PSScriptRoot 'Test-DisposableCallLaterChrome.ps1') -CustomerNoAnswer -NativeNoAnswerEvidence $proof
Write-Output "Disposable native, Chrome and PostgreSQL qualification complete. Native proof $proof."
