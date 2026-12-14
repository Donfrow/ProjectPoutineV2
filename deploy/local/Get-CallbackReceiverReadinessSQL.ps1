[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{0,19}$')][string] $SystemIdentifier,
    [Parameter(Mandatory)][uint32] $DatabaseOID,
    [switch] $Readback,
    [switch] $LateFault
)

$ErrorActionPreference = 'Stop'
if ($DatabaseOID -eq 0 -or ($Readback -and $LateFault) -or
    ($LateFault -and $SystemIdentifier -ceq '7714077369538420775')) { throw 'Invalid readiness render target or mode.' }
$sqlRoot = Join-Path $PSScriptRoot '../../internal/voice'
$wrapper = Join-Path $sqlRoot 'callback_sealed_receiver_readiness.sql'
if ((Get-FileHash -LiteralPath $wrapper).Hash.ToLowerInvariant() -cne $WrapperSHA256) {
    throw 'Receiver readiness wrapper differs from the reviewed bytes.'
}
$sources = @(
    @{ Token='__END_SQL__'; File='callback_local_end_receiver_readiness.sql'; SHA='0c5f54ccd19832ff9e91be18c7dcfa5f28b5fdf50a60635437b0a856f0ab25dc' },
    @{ Token='__TERMINAL_SQL__'; File='callback_local_terminal_receiver_readiness.sql'; SHA='cfc83c313991f32d55094d2c9856d474ef089cf3dab07005d70f0a6876838674' },
    @{ Token='__ENROLLMENT_SQL__'; File='callback_local_enrollment_receiver_readiness.sql'; SHA='95f4976d304881d71e89a4ec4462c3707b169443db40312d29c1cc400d71ea69' }
)
$transaction = [IO.File]::ReadAllText((Resolve-Path -LiteralPath $wrapper).Path)
foreach ($source in $sources) {
    $path = (Resolve-Path -LiteralPath (Join-Path $sqlRoot $source.File)).Path
    if ((Get-FileHash -LiteralPath $path).Hash.ToLowerInvariant() -cne $source.SHA) {
        throw "Receiver readiness module $($source.File) differs from the reviewed bytes."
    }
    $transaction = $transaction.Replace($source.Token, [IO.File]::ReadAllText($path))
}
$mode = if ($Readback) { 'READ ONLY' } else { 'READ WRITE' }
$check = if ($Readback) { 'true' } else { 'false' }
$fault = if ($LateFault) { 'DO $fault$ BEGIN RAISE EXCEPTION ''readiness late rollback probe''; END; $fault$;' } else { '' }
$transaction = $transaction.Replace('__SYSTEM_ID__',$SystemIdentifier).Replace('__DATABASE_OID__',[string] $DatabaseOID).
    Replace('__WRAPPER_SHA256__',$WrapperSHA256).Replace('__ACCESS_MODE__',$mode).Replace('__READBACK__',$check).
    Replace('__LATE_FAULT__',$fault)
if ($transaction -cmatch '__[A-Z_]+__') { throw 'Unresolved receiver readiness template token.' }
$transaction
