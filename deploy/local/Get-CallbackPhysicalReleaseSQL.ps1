[CmdletBinding()]
param(
    [Parameter(Mandatory)][Alias('DatabaseOID')][ValidateRange(1,4294967295)][uint32] $TargetDatabaseOid,
    [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{9,19}$')][string] $SystemIdentifier,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $CustodyWrapperSHA256,
    [switch] $InstalledDark,
    [switch] $Readback
)

$ErrorActionPreference = 'Stop'
$installedSystemIdentifier = '7714077369538420775'
if ($InstalledDark) {
    if ($SystemIdentifier -cne $installedSystemIdentifier -or $TargetDatabaseOid -ne 16384) {
        throw 'Installed dark physical release requires the exact audited PostgreSQL identity.'
    }
} elseif ($SystemIdentifier -ceq $installedSystemIdentifier) {
    throw 'Physical release qualification requires independent PostgreSQL.'
}

$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$audit = @(& (Join-Path $PSScriptRoot 'Test-CallbackPhysicalReleaseInputs.ps1'))
$order = @(
    'callback_physical_park_proof_pilot'
    'callback_physical_bridge_grant_pilot'
    'callback_physical_pickup_pilot'
    'callback_physical_connected_lease_pilot'
    'callback_physical_connected_broker_pilot'
    'callback_physical_end_pilot'
    'callback_physical_terminal_wrap_pilot'
    'callback_physical_connected_end_pilot'
    'callback_physical_end_dispatch_pilot'
    'callback_physical_completion_pilot'
)
$modules = @($audit | Where-Object { $_.Module -in $order })
if (($modules.Module -join ',') -cne ($order -join ',')) {
    throw 'The audited physical modules are out of order.'
}
$scratchActors = @(
    'v2_callback_connected_broker_qa'
    'v2_callback_physical_bridge_grant_runtime_qa'
    'v2_callback_physical_end_worker_qa'
    'v2_callback_physical_park_proof_runtime_qa'
    'v2_callback_physical_terminal_report_runtime_qa'
    'v2_callback_physical_terminal_wrap_runtime_qa'
    'v2_callback_pickup_native_witness_qa'
    'v2_callback_pickup_physical_runtime_qa'
    'v2_callback_pickup_recipient_media_qa'
    'v2_callback_pickup_station_media_qa'
)
$auditedActors = @($modules.ScratchActorRoles | Sort-Object -Unique)
if (($auditedActors -join ',') -cne ($scratchActors -join ',')) {
    throw 'The audited physical actor roles changed.'
}
$definers = @(
    'v2_callback_connected_broker_definer'
    'v2_callback_physical_bridge_grant_definer'
    'v2_callback_physical_completion_definer'
    'v2_callback_physical_end_definer'
    'v2_callback_physical_park_proof_definer'
    'v2_callback_physical_pickup_definer'
    'v2_callback_physical_terminal_report_definer'
    'v2_callback_physical_terminal_wrap_definer'
)

$encoding = [Text.UTF8Encoding]::new($false,$true)
$hasher = [Security.Cryptography.SHA256]::Create()
function Get-BytesDigest([byte[]] $Bytes) {
    return ([BitConverter]::ToString($hasher.ComputeHash($Bytes))).Replace('-','').ToLowerInvariant()
}
function Format-SQLTextArray([string[]] $Items) {
    if (!$Items -or @($Items -cnotmatch '^[a-z0-9_.]+$').Count -ne 0) {
        throw 'The reviewed SQL inventory contains an unexpected identifier.'
    }
    return ("ARRAY['" + ($Items -join "','") + "']::text[]")
}

try {
    $custody = Join-Path $root 'internal/voice/callback_sealed_recipient_custody.sql'
    if ((Get-BytesDigest ([IO.File]::ReadAllBytes($custody))) -cne $CustodyWrapperSHA256) {
        throw 'The custody wrapper does not match the approved receipt hash.'
    }
    $wrapper = [IO.File]::ReadAllBytes((Join-Path $root 'internal/voice/callback_sealed_physical_qualification.sql'))
    $rendered = @()
    $tableNames = @()
    $functionNames = @()
    $references = @()
    $guardCount = 0
    $originalGuard = "IF current_database() !~ '^ppv2_offer_qa_[a-z0-9_]+$' THEN"
    $qualifiedGuard = "IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap' THEN"
    foreach ($entry in $modules) {
        $path = Join-Path $root "internal/voice/$($entry.Module).sql"
        $bytes = [IO.File]::ReadAllBytes($path)
        if ((Get-BytesDigest $bytes) -cne $entry.SHA256) {
            throw "Audited input changed before rendering $($entry.Module)."
        }
        $sql = $encoding.GetString($bytes)
        $guards = [regex]::Matches($sql,[regex]::Escape($originalGuard)).Count
        if ($entry.ScratchOnlyDatabase.Count -ne $guards -or $guards -gt 1) {
            throw "Unexpected qualification guard in $($entry.Module)."
        }
        if ($guards -eq 1) {
            $sql = $sql.Replace($originalGuard,$qualifiedGuard)
            $guardCount++
        }
        foreach ($role in $entry.ScratchActorRoles) {
            $sql = [regex]::Replace($sql,("\b" + [regex]::Escape($role) + "\b"),($role -creplace '_qa$','_local'))
        }
        if ($sql -cmatch '\bv2_[a-z0-9_]+_qa\b|\bppv2_offer_qa_') {
            throw "Untranslated qualification literal in $($entry.Module)."
        }
        $tableNames += [regex]::Matches($sql,'(?m)^CREATE TABLE (?:IF NOT EXISTS )?(v2_voice\.[a-z0-9_]+)') |
            ForEach-Object { $_.Groups[1].Value }
        $functionNames += [regex]::Matches($sql,'(?m)^CREATE (?:OR REPLACE )?FUNCTION v2_voice\.([a-z0-9_]+)') |
            ForEach-Object { $_.Groups[1].Value }
        $references += [regex]::Matches($sql,'\bv2_(?:voice|identity|routing)\.[a-z_][a-z0-9_]*') |
            ForEach-Object Value
        $rendered += $sql
    }
    if ($guardCount -ne 8) {
        throw 'The release input no longer contains exactly eight qualification guards.'
    }

    $inputsSHA = Get-BytesDigest ($encoding.GetBytes((($modules | ForEach-Object { "$($_.Module)|$($_.SHA256)" }) -join "`n") + "`n"))
    $localActors = @($scratchActors -creplace '_qa$','_local')
    $physicalModules = $rendered -join "`n`n"
    if ((Get-BytesDigest ($encoding.GetBytes($physicalModules))) -cne 'e417680c63cbbd45cfbf2e120d2e5e4d12a4981588c2932cbc0596ea95c10cce') {
        throw 'The previously qualified physical module body changed.'
    }
    $installedMode = if ($InstalledDark) { 'true' } else { 'false' }
    $stream = $encoding.GetString($wrapper).
        Replace('__DATABASE_OID__',$TargetDatabaseOid.ToString([Globalization.CultureInfo]::InvariantCulture)).
        Replace('__SYSTEM_IDENTIFIER__',$SystemIdentifier).
        Replace('__INSTALLED_SYSTEM_IDENTIFIER__',$installedSystemIdentifier).
        Replace('__INSTALLED_DARK__',$installedMode).
        Replace('__CUSTODY_WRAPPER_SHA256__',$CustodyWrapperSHA256).
        Replace('__WRAPPER_SHA256__',(Get-BytesDigest $wrapper)).
        Replace('__INPUTS_SHA256__',$inputsSHA).
        Replace('__NEW_ROLES__',(Format-SQLTextArray @($localActors + $definers))).
        Replace('__NEW_ACTORS__',(Format-SQLTextArray $localActors)).
        Replace('__SCRATCH_ACTORS__',(Format-SQLTextArray $scratchActors)).
        Replace('__NEW_TABLES__',(Format-SQLTextArray @($tableNames | Sort-Object -Unique))).
        Replace('__NEW_FUNCTIONS__',(Format-SQLTextArray @($functionNames | Sort-Object -Unique))).
        Replace('__REFERENCED_RELATIONS__',(Format-SQLTextArray @($references | Sort-Object -Unique))).
        Replace('__PHYSICAL_MODULES__',$physicalModules)
    if (!$Readback) { return $stream }

    $blocks = foreach ($label in @('physical_target','physical_baseline','physical_verify','physical_receipt')) {
        $tag = [regex]::Escape('$' + $label + '$')
        $block = [regex]::Match($stream,"(?ms)^DO $tag[^\S\r\n]*\r?\n.*?^$tag;")
        if (!$block.Success) { throw "The physical release readback block $label is missing." }
        $block.Value
    }
    $catalog = [regex]::Match($stream,'(?ms)^WITH relations AS \(.*?^\\gset\s*$')
    $capture = [regex]::Match($stream,"(?m)^SELECT set_config\('app\.physical_qualification_catalog'[^\r\n]*")
    if (!$catalog.Success -or !$capture.Success) { throw 'The exact physical release fingerprint query is missing.' }
    return @"
\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL READ COMMITTED READ ONLY;
SET LOCAL search_path TO pg_catalog,pg_temp;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
$($blocks[0])
$($blocks[1])
$($blocks[2])
$($catalog.Value.TrimEnd())
$($capture.Value)
$($blocks[3])
SELECT concat_ws('|',wrapper_sha256,inputs_sha256,catalog_sha256)
FROM v2_voice.callback_sealed_physical_install WHERE version=1;
ROLLBACK;
"@
} finally {
    $hasher.Dispose()
}
