[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{9,19}$')][string] $SystemIdentifier,
    [Parameter(Mandatory)][uint32] $DatabaseOID,
    [switch] $InstalledDark,
    [switch] $DisposableQA,
    [switch] $Readback,
    [Alias('LateFault')][switch] $InjectLateFailure
)

$ErrorActionPreference = 'Stop'
$installedSystem = '7714077369538420775'
[uint64] $targetSystem = 0
if (![uint64]::TryParse($SystemIdentifier,[ref]$targetSystem) -or $WrapperSHA256 -cnotmatch '^[a-f0-9]{64}$' -or
    $DatabaseOID -eq 0 -or ($InstalledDark.IsPresent -eq $DisposableQA.IsPresent) -or
    ($InstalledDark -and ($SystemIdentifier -cne $installedSystem -or $DatabaseOID -ne 16384)) -or
    ($DisposableQA -and ($SystemIdentifier -ceq $installedSystem -or $DatabaseOID -eq 16384)) -or
    ($InjectLateFailure -and (!$DisposableQA -or $Readback))) {
    throw 'Invalid Station activation render mode or target.'
}

$sqlRoot = Join-Path $PSScriptRoot '../../internal/voice'
$encoding = [Text.UTF8Encoding]::new($false,$true)
$sourceHashes = [ordered]@{
    escrow = '9ac9d34c7d5ccd0642c0e543087fb2b010020cd6485e4b2072ce5fb321560589'
    arm = 'b2e6ace75a3d782a7b9b661c7d5f217ed9e28dfc5a0f87f7ac080650fa64c36d'
    browser = 'd45c17476a62dc50e13b347ab0b8302a5f38754ba3700b65c9b60b736a8069f3'
    park = '057989a78886c7b1f1559a9c48811550f09e8b912f7866aa807d8cde750615a2'
    delivery = '07029e6f4c33dc29460d4322b38cc922bdd0ba596a57320973ad8236eae09086'
}

function Get-StationActivationSHA([byte[]] $Bytes) {
    $hasher = [Security.Cryptography.SHA256]::Create()
    try { return ([BitConverter]::ToString($hasher.ComputeHash($Bytes))).Replace('-','').ToLowerInvariant() }
    finally { $hasher.Dispose() }
}

function Read-StationActivationSource([string] $Name, [string] $Hash) {
    $bytes = [IO.File]::ReadAllBytes((Resolve-Path -LiteralPath (Join-Path $sqlRoot $Name)).Path)
    if ((Get-StationActivationSHA $bytes) -cne $Hash) { throw "Reviewed Station activation SQL drifted for $Name." }
    return $encoding.GetString($bytes)
}

function Replace-StationActivationExact([string] $Source, [string] $Original, [string] $Successor) {
    $position = $Source.IndexOf($Original,[StringComparison]::Ordinal)
    if ($position -lt 0 -or $position -ne $Source.LastIndexOf($Original,[StringComparison]::Ordinal)) {
        throw 'Station activation render anchor did not occur exactly once.'
    }
    return $Source.Substring(0,$position) + $Successor + $Source.Substring($position+$Original.Length)
}

function Get-EscrowDefinitionSHA([string] $EscrowSQL) {
    $marker = '$escrow_prepare$'
    $opening = $EscrowSQL.IndexOf($marker,[StringComparison]::Ordinal)
    $closing = $EscrowSQL.LastIndexOf($marker,[StringComparison]::Ordinal)
    if ($opening -lt 0 -or $closing -le $opening -or
        $EscrowSQL.IndexOf($marker,$opening+$marker.Length,[StringComparison]::Ordinal) -ne $closing) {
        throw 'Station activation could not extract the exact escrow prosrc.'
    }
    $start = $opening + $marker.Length
    return Get-StationActivationSHA ($encoding.GetBytes($EscrowSQL.Substring($start,$closing-$start).Replace("`r",'')))
}

$wrapper = Read-StationActivationSource 'callback_local_station_activation_install.sql' $WrapperSHA256
$escrow = Read-StationActivationSource 'callback_local_station_native_escrow.sql' $sourceHashes.escrow
$arm = Read-StationActivationSource 'callback_local_station_native_arm.sql' $sourceHashes.arm
$browser = Read-StationActivationSource 'callback_local_station_native_browser_facade.sql' $sourceHashes.browser
$park = Read-StationActivationSource 'callback_local_park_receiver_readiness.sql' $sourceHashes.park
$delivery = Read-StationActivationSource 'callback_local_physical_delivery_receiver_readiness.sql' $sourceHashes.delivery

# Bind only the five reviewed target guards. Park and Delivery stay untouched.
$previousEscrowSHA = 'ed25c6d7c71cb32711dd35a2af2f6924c06f1b2e5e01e6a9270d8952d1daacb6'
if ((Get-EscrowDefinitionSHA $escrow) -cne $previousEscrowSHA) {
    throw 'Original escrow prosrc does not match the reviewed arm prerequisite.'
}
$oldInstallGuard = "system_identifier::text<>'$installedSystem'"
$newInstallGuard = "system_identifier::text='$SystemIdentifier'"
$oldOperatorGuard = "(SELECT system_identifier::text FROM pg_control_system())='$installedSystem'"
$newOperatorGuard = "(SELECT system_identifier::text FROM pg_control_system())<>'$SystemIdentifier'" +
    "`n        OR NOT EXISTS (SELECT FROM pg_database WHERE datname=current_database() AND oid=$DatabaseOID)"
$escrow = Replace-StationActivationExact $escrow $oldInstallGuard $newInstallGuard
$arm = Replace-StationActivationExact $arm $oldInstallGuard $newInstallGuard
$browser = Replace-StationActivationExact $browser $oldInstallGuard $newInstallGuard
$escrow = Replace-StationActivationExact $escrow $oldOperatorGuard $newOperatorGuard
$arm = Replace-StationActivationExact $arm $oldOperatorGuard $newOperatorGuard
$arm = Replace-StationActivationExact $arm $previousEscrowSHA (Get-EscrowDefinitionSHA $escrow)

$manifest = ($sourceHashes.GetEnumerator() | ForEach-Object { "$($_.Key)=$($_.Value)" }) -join "`n"
$inputHash = Get-StationActivationSHA ($encoding.GetBytes($manifest))
$accessMode = if ($Readback) { 'READ ONLY' } else { 'READ WRITE' }
$readbackFlag = if ($Readback) { 'true' } else { 'false' }
$lateFault = if ($InjectLateFailure) {
    "DO 'BEGIN RAISE EXCEPTION ''sealed Station activation late rollback probe'' USING ERRCODE=''22012''; END';"
} else { '' }
$slots = [ordered]@{
    '__ACCESS_MODE__' = $accessMode
    '__SYSTEM_IDENTIFIER__' = $SystemIdentifier
    '__DATABASE_OID__' = [string]$DatabaseOID
    '__READBACK__' = $readbackFlag
    '__WRAPPER_SHA256__' = $WrapperSHA256
    '__INPUTS_SHA256__' = $inputHash
    '__ESCROW_MODULE__' = $escrow
    '__ARM_MODULE__' = $arm
    '__BROWSER_MODULE__' = $browser
    '__PARK_MODULE__' = $park
    '__DELIVERY_MODULE__' = $delivery
    '__LATE_FAULT__' = $lateFault
}
foreach ($slot in $slots.GetEnumerator()) {
    $wrapper = Replace-StationActivationExact $wrapper $slot.Key $slot.Value
}
if ($wrapper -cmatch '__[A-Z_]+__') { throw 'Unresolved Station activation SQL template token.' }
return $wrapper
