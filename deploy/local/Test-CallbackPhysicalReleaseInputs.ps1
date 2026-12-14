[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path

# Order matches the disposable migration rehearsal. A dash denotes an empty field.
$manifest = @'
callback_station_service|bffebc2d71dce14124c1c18e51f5218b5a4777fbf35e6c575aec5bb0e2816b8d|-|-
callback_browser_station_link_pilot|91dc45372036719199e4a12ea7436e0b517f8b09dabd0097efdd34c36e6c7ace|-|-
callback_recipient_eligibility_pilot|ac7f36c7c1f99b7702062d1d44d0085569dc7809137516fe5dd1fb0610026d1c|-|-
callback_custody_transfer_pilot|bfecc05c52f9e01b32b69dc62efcf03014a1913eb5877083643670aa7479ba65|-|-
callback_physical_park_proof_pilot|43a66f0c8b28d00aa68a02c3e9ded3f8a29e0ff2b9e70776b42544a52698154d|ppv2_offer_qa_|v2_callback_physical_park_proof_runtime_qa
callback_physical_bridge_grant_pilot|1622519c0b35f18964bd71646290c6ffdad05d88ea3d2cca0c9c0c6db28bfe57|ppv2_offer_qa_|v2_callback_physical_bridge_grant_runtime_qa
callback_physical_pickup_pilot|0f11375aa0de91a5b618bf551275960a52b323ce8b1539f6e618d817ab25520e|ppv2_offer_qa_|v2_callback_pickup_native_witness_qa,v2_callback_pickup_physical_runtime_qa,v2_callback_pickup_recipient_media_qa,v2_callback_pickup_station_media_qa
callback_physical_connected_lease_pilot|c8eb201ffa31175b0e7b75edddd7bbd6dd8c89b8394b34c75321f1315d61f752|-|v2_callback_pickup_physical_runtime_qa
callback_physical_connected_broker_pilot|af413a9f5a63ee5196d2944684fba5ada52ffef1c5858dcf4e332c8eeb60cdf1|-|v2_callback_connected_broker_qa
callback_physical_end_pilot|6e0966c8c58a08ff8fdbfaa478aafbc2441c2f6b8170133520751654ee736247|ppv2_offer_qa_|v2_callback_physical_end_worker_qa
callback_physical_terminal_wrap_pilot|7fc38c98013a7778d4e3ef7c9f10778df069932ed8fcbd9d848ea21eac3c2c7e|ppv2_offer_qa_|v2_callback_physical_terminal_report_runtime_qa,v2_callback_physical_terminal_wrap_runtime_qa
callback_physical_connected_end_pilot|db021c84332089bd4339635f6a7d59c3500968c508fb0b4e71b3099678fa60f7|ppv2_offer_qa_|v2_callback_physical_end_worker_qa
callback_physical_end_dispatch_pilot|ad2287c224707fd1034120be0e5ecd8cd51cf1c0ae17a0bccf15b40997ac3b40|ppv2_offer_qa_|v2_callback_physical_end_worker_qa
callback_physical_completion_pilot|0c22952819a3ac748c8bd53cbb26350d8b815fd31e0c983977e77186efcb9098|ppv2_offer_qa_|v2_callback_physical_terminal_report_runtime_qa,v2_callback_physical_terminal_wrap_runtime_qa
'@ | ConvertFrom-Csv -Delimiter '|' -Header Module,SHA256,ScratchDatabase,ScratchRoles

function Get-Literals([string] $Source, [string] $Pattern) {
    @([regex]::Matches($Source,$Pattern) | ForEach-Object Value | Sort-Object -Unique)
}

function Confirm-Literals([string[]] $Actual, [string] $Expected, [string] $Label) {
    if ($Expected -ceq '-') { $Expected = '' }
    if (($Actual -join ',') -cne $Expected) {
        throw "Unchecked scratch literals in $Label."
    }
}

$dependencies = @{}
foreach ($entry in $manifest) {
    $path = Join-Path $root "internal/voice/$($entry.Module).sql"
    if ((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant() -cne $entry.SHA256) {
        throw "Unreviewed input for $($entry.Module)."
    }
    $source = Get-Content -LiteralPath $path -Encoding UTF8 -Raw
    $roles = @(Get-Literals $source '\bv2_[a-z0-9_]+_qa\b')
    $databases = @(Get-Literals $source '\bppv2_[a-z0-9_]+')
    Confirm-Literals $roles $entry.ScratchRoles $entry.Module
    Confirm-Literals $databases $entry.ScratchDatabase $entry.Module

    $uses = @(Get-Literals $source '\bv2_(?:voice|identity|routing)\.[a-z_][a-z0-9_]*')
    $upstream = @($uses | ForEach-Object { $dependencies[$_] } | Where-Object { $_ } | Sort-Object -Unique)
    foreach ($declaration in [regex]::Matches($source, '(?im)^CREATE\s+(?:(?:OR REPLACE|IF NOT EXISTS)\s+)?(?:TABLE|FUNCTION)\s+(?:IF NOT EXISTS\s+)?(v2_(?:voice|identity|routing)\.[a-z_][a-z0-9_]*)')) {
        if (!$dependencies.ContainsKey($declaration.Groups[1].Value)) {
            $dependencies[$declaration.Groups[1].Value] = $entry.Module
        }
    }
    [pscustomobject]@{
        Module = $entry.Module
        SHA256 = $entry.SHA256
        PriorModuleReferences = $upstream
        ScratchOnlyDatabase = $databases
        ScratchActorRoles = $roles
    }
}
