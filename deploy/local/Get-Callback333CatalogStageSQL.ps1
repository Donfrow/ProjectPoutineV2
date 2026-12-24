function Get-Callback333CatalogStageSQL {
    $root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
    $modules = [ordered]@{
        'callback_local_deferral.sql' = 'a65b33c49dc30501f6213db6b0d2c47dd54b1b250e7fa34c9eabbf8a0e3fa074'
        'callback_local_manual_deferral.sql' = 'cb12ceaaf4405ab4089830934e7f256bbfc8dded99ba69ee63984124ac234f68'
        'callback_local_preflight_fault.sql' = '7eeb204515f6836a4b86d961848aa25d48fd18d3616afd877a6f4afab9f7f74a'
        'callback_local_physical_no_answer_receipts.sql' = '1c9d6cf30300c7bf2e0982a4e8c9da1e534dc265af1d8b166aed3d67f8abd61b'
        'callback_local_physical_no_answer_apply.sql' = 'ee4184ec51e615b3a5f53f04a4ed5f14739f01bac783b961150db8f8eda8883c'
    }
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $parts = foreach ($module in $modules.GetEnumerator()) {
            $source = [IO.File]::ReadAllText((Join-Path $root "internal/voice/$($module.Key)")).Replace("`r`n", "`n")
            $hex = [BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($source))).Replace('-', '').ToLowerInvariant()
            if ($hex -cne $module.Value) { throw "Unexpected reviewed 3.33 module $($module.Key)." }
            $source
        }
        $manifest = [BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes(($modules.Values -join "`n")))).Replace('-', '').ToLowerInvariant()
        # Keep the original five-module manifest stable for replay. Verify the
        # subsequent custody trigger migration independently.
        $custody = [IO.File]::ReadAllText((Join-Path $root 'internal/voice/callback_local_no_answer_custody.sql')).Replace("`r`n", "`n")
        if ([BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($custody))).Replace('-', '').ToLowerInvariant() -cne
            '6cce15c8cfdb775ee2bd74053c08f109f22f15697a12f85d64d42c71f75901dd') { throw 'Unexpected custody terminal migration.' }
    } finally { $sha.Dispose() }
    $template = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Callback333CatalogStage.sql')).Replace("`r`n", "`n")
    $template.Replace('__REVIEWED_CATALOG_MODULES__', ($parts -join "`n")).Replace('__REVIEWED_CATALOG_MANIFEST__', $manifest).Replace('__CUSTODY_TERMINAL_MIGRATION__',$custody)
}
