[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $PhysicalCatalogSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{9,19}$')][string] $SystemIdentifier,
    [Parameter(Mandatory)][ValidateRange(1,4294967295)][uint32] $DatabaseOID,
    [switch] $InstalledDark,
    [switch] $Readback,
    [switch] $LateFault
)

$ErrorActionPreference = 'Stop'
$installedSystemIdentifier = '7714077369538420775'
$installedCatalog = '00598d327547b01e9d9635444d2ef313cc3e8b16b04f244af2538e0f7dd0ac4d'
if (($Readback -and $LateFault) -or ($InstalledDark -and $LateFault)) {
    throw 'Browser binding late fault requires the independent write rehearsal.'
}
if ($InstalledDark) {
    if ($SystemIdentifier -cne $installedSystemIdentifier -or $DatabaseOID -ne 16384 -or $PhysicalCatalogSHA256 -cne $installedCatalog) {
        throw 'Browser binding installed mode requires the exact audited PostgreSQL and physical receipt.'
    }
} elseif ($SystemIdentifier -ceq $installedSystemIdentifier) {
    throw 'Browser binding qualification requires independent PostgreSQL.'
}

$sqlRoot = Join-Path $PSScriptRoot '../../internal/voice'
$epochSHA256 = '80fea577c308d93fcdd13ad5c39becca6dedc8f7dae468d8f9dd412653c56c4d'
$encoding = [Text.UTF8Encoding]::new($false,$true)
$hasher = [Security.Cryptography.SHA256]::Create()
try {
    $sources = @(
        @{Key='Wrapper'; File='callback_sealed_browser_binding.sql'; SHA=$WrapperSHA256},
        @{Key='Epoch'; File='callback_local_browser_binding_epoch.sql'; SHA=$epochSHA256}
    )
    $sql = @{}
    foreach ($source in $sources) {
        $bytes = [IO.File]::ReadAllBytes((Join-Path $sqlRoot $source.File))
        $digest = ([BitConverter]::ToString($hasher.ComputeHash($bytes))).Replace('-','').ToLowerInvariant()
        if ($digest -cne $source.SHA) { throw "Browser binding SQL differs from reviewed bytes: $($source.File)" }
        $sql[$source.Key] = $encoding.GetString($bytes)
    }
} finally { $hasher.Dispose() }

$accessMode = if ($Readback) { 'READ ONLY' } else { 'READ WRITE' }
$readbackFlag = if ($Readback) { 'true' } else { 'false' }
$installedFlag = if ($InstalledDark) { 'true' } else { 'false' }
$fault = if ($LateFault) { "DO `$late`$ BEGIN RAISE EXCEPTION 'Browser binding late rollback probe'; END; `$late`$;" } else { '' }
$transaction = $sql.Wrapper.Replace('__SYSTEM_ID__',$SystemIdentifier).
    Replace('__DATABASE_OID__',$DatabaseOID.ToString([Globalization.CultureInfo]::InvariantCulture)).
    Replace('__PHYSICAL_CATALOG_SHA256__',$PhysicalCatalogSHA256).
    Replace('__ACCESS_MODE__',$accessMode).Replace('__READBACK__',$readbackFlag).Replace('__INSTALLED_DARK__',$installedFlag).
    Replace('__EPOCH_SQL__',$sql.Epoch).Replace('__EPOCH_SHA256__',$epochSHA256).
    Replace('__WRAPPER_SHA256__',$WrapperSHA256).Replace('__LATE_FAULT__',$fault)
if ($transaction -cmatch '__[A-Z0-9_]+__') { throw 'Unresolved Browser binding SQL token.' }
$transaction
