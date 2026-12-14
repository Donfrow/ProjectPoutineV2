[CmdletBinding()]
param([switch] $CurrentCatalog)

$ErrorActionPreference = 'Stop'
$voice = 'sha256:fe12e2d6772e2b14a193219e342e5d00b681e2c26904e1ec7842dfabbb12e36a'
$worker = '0e16dee1c0a85e3d4e55715d0359455f7f2a98bbee29ca276f033eb0f6280f2e'
if ($CurrentCatalog) {
    $voice = 'sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec'
    $worker = '5c78da0cbbb3c9e9f8b2329f2da4be09439a33691713a274a5090d96dcffc301'
}
$source = Join-Path $PSScriptRoot 'Get-InstalledProjectorCloneInputs.ps1'
$before = & $source -CurrentCatalog:$CurrentCatalog
$flags = @('V2_CALLBACK_DELIVERY_PROJECTION_QA')
if ($CurrentCatalog) { $flags += 'V2_CALLBACK_PHYSICAL_DELIVERY_TRANSPORT_QA' }
$previous = @{}
$options = @{
    ExpectedDigest=$voice; QualificationImageDigest=$voice; CallbackQualification=$true; CallbackStation=$true
    CallbackStationRelayNativeMode='browser-delivery'; CallbackStationRecipientProof='live'; CallbackStationPhysicalCustody='live'
    CallbackStationCustodyContinuity='live'; CallbackStationPhysicalTransfer='live'; CallbackStationPhysicalAdmission=$true
    CallbackStationPhysicalParkProof='live'; CallbackStationPhysicalParkIntake='live'; CallbackStationPhysicalBridge='live'
    CallbackStationPhysicalPickup='live'; CallbackStationPhysicalConnectedMint='live'; CallbackStationPhysicalConnectedMedia='end-after-setup'
    CallbackStationPhysicalConnectedAgentEnd='live'; CallbackStationPhysicalEndDispatch=$true
    CallbackStationPhysicalWrap='live'; CallbackStationPhysicalComplete='live'; CallbackStationPhysicalCPUHeadroom=$true
    PackagedCallbackBrowserSHA='503d36e0cc5b8b864376c1cfc375f9182385b9ca81f68db2596bd518b2e1c5ad'
    PackagedPhysicalEndWorkerSHA=$worker
}
try {
    foreach ($name in $flags) {
        $previous[$name] = [Environment]::GetEnvironmentVariable($name,'Process')
        [Environment]::SetEnvironmentVariable($name,'1','Process')
    }
    & (Join-Path $PSScriptRoot '../Test-Voice.ps1') @options -CallbackCurrentCatalog:$CurrentCatalog 6>&1 | Tee-Object -Variable proof
    $lines = @($proof | ForEach-Object { $_.ToString() })
    if (!($lines | Where-Object { $_ -cmatch '^Installed-shaped projector clone prepared' }) -or
        !($lines | Where-Object { $_ -cmatch '^Installed-shaped local projector actors verified' })) {
        throw 'Protected projector qualification did not attest to the installed-shaped clone and local projector roles.'
    }
    if ($CurrentCatalog) {
        $backend = @($lines | ForEach-Object {
            if ($_ -cmatch '^Station browser-delivery evidence is in .+\b(voice-qa-[a-f0-9]{12}-callback-pair-platform\.log)\.$') { $Matches[1] }
        })
        if ($backend.Count -ne 1) { throw 'The current catalog run did not identify one exact fixture backend.' }
        $root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
        $proofFile = Join-Path $root "bin/projectpoutine-v2/$($backend[0])"
        $proofLine = 'Dedicated Bridge and four Pickup mTLS lanes verified with five SCRAM roles'
        if (@(Select-String -LiteralPath $proofFile -Pattern ('^' + [regex]::Escape($proofLine) + '$') -CaseSensitive).Count -ne 1) {
            throw 'The current catalog run did not attest to the five exact Bridge and Pickup TLS and SCRAM lanes.'
        }
        Write-Output $proofLine
    }
} finally {
    foreach ($name in $previous.Keys) { [Environment]::SetEnvironmentVariable($name,$previous[$name],'Process') }
    $after = & $source -CurrentCatalog:$CurrentCatalog
    if ($after.Fingerprint -cne $before.Fingerprint) {
        throw 'Installed source schema or prerequisite receipt changed during the projector qualification.'
    }
    Write-Output "Installed source schema and receipt fingerprint $($before.Fingerprint) matched."
}
