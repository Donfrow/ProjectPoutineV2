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
    ($LateFault -and $SystemIdentifier -ceq '7714077369538420775')) {
    throw 'Invalid callback delivery compatibility render mode or target.'
}
$path = Join-Path $PSScriptRoot '../../internal/routing/callback_delivery_compatibility_install.sql'
$bytes = [IO.File]::ReadAllBytes((Resolve-Path -LiteralPath $path).Path)
$hasher = [Security.Cryptography.SHA256]::Create()
try { $digest = ([BitConverter]::ToString($hasher.ComputeHash($bytes))).Replace('-','').ToLowerInvariant() }
finally { $hasher.Dispose() }
if ($digest -cne $WrapperSHA256) { throw 'Callback delivery compatibility wrapper differs from the reviewed bytes.' }

$mode = if ($Readback) { 'READ ONLY' } else { 'READ WRITE' }
$readOnly = if ($Readback) { 'true' } else { 'false' }
$fault = if ($LateFault) { 'DO $$ BEGIN RAISE EXCEPTION ''callback delivery compatibility late rollback probe''; END $$;' } else { '' }
$encoding = [Text.UTF8Encoding]::new($false,$true)
$sql = $encoding.GetString($bytes).Replace('__ACCESS_MODE__',$mode).Replace('__READBACK__',$readOnly).
    Replace('__SYSTEM_IDENTIFIER__',$SystemIdentifier).Replace('__DATABASE_OID__',[string]$DatabaseOID).
    Replace('__WRAPPER_SHA256__',$WrapperSHA256).Replace('__LATE_FAULT__',$fault).
    Replace('__DELIVERY_CHECKS_SHA__','230bf02b74676d8b5a261861c711d67e8cfefac2c4b8bfc9cd49580a1c11acd6').
    Replace('__DELIVERY_GUARD_SHA__','92a57d720a94e72ef1a14ef00ee5cbf3b1d90e2c86c7321a844e2758ccbcb261')
if ($sql -cmatch '__[A-Z_]+__') { throw 'Unresolved callback delivery compatibility template token.' }
$sql
