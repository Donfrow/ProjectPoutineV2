[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $SourceSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{9,19}$')][string] $SystemIdentifier,
    [Parameter(Mandatory)][uint32] $DatabaseOID,
    [switch] $DisposableQA
)

$ErrorActionPreference = 'Stop'
$installedSystem = '7714077369538420775'
[uint64] $systemId = 0
if (![uint64]::TryParse($SystemIdentifier,[ref]$systemId) -or $DatabaseOID -eq 0 -or
    ($DisposableQA -and ($SystemIdentifier -ceq $installedSystem -or $DatabaseOID -eq 16384)) -or
    (!$DisposableQA -and ($SystemIdentifier -cne $installedSystem -or $DatabaseOID -ne 16384))) {
    throw 'The Station operator catalog target does not match the selected release mode.'
}
$path = Join-Path $PSScriptRoot '../../internal/voice/callback_local_station_operator_plan.sql'
if ((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant() -cne $SourceSHA256) {
    throw 'The Station operator catalog differs from the reviewed bytes.'
}
$source = [IO.File]::ReadAllText((Resolve-Path -LiteralPath $path).Path,[Text.UTF8Encoding]::new($false,$true))
foreach ($token in @('__OPERATOR_SYSTEM_IDENTIFIER__','__OPERATOR_DATABASE_OID__')) {
    if ([regex]::Matches($source,[regex]::Escape($token)).Count -ne 3) { throw 'The exact Station operator target guards changed.' }
}
$rendered = $source.Replace('__OPERATOR_SYSTEM_IDENTIFIER__',$SystemIdentifier).Replace('__OPERATOR_DATABASE_OID__',[string]$DatabaseOID)
@('BEGIN ISOLATION LEVEL READ COMMITTED;', 'SET LOCAL synchronous_commit=on;', "SET LOCAL statement_timeout='8s';",
    $rendered, 'COMMIT;') -join "`n"
