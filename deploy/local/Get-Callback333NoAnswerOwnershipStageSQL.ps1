function Get-Callback333NoAnswerOwnershipStageSQL([string] $Closed04Proof = 'SELECT false',
    [ValidateSet('clone','failed-ready-abandoned','platform-retry-resumed')][string] $ProofMode = 'clone') {
    $root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
    $moduleName = Join-Path $root 'internal/voice/callback_local_no_answer_operator.sql'
    $module = [IO.File]::ReadAllText($moduleName).Replace("`r`n","`n")
    $template = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Callback333NoAnswerOwnershipStage.sql')).Replace("`r`n","`n")
    $sha = [Security.Cryptography.SHA256]::Create()
    try {
        $sourceHash = [BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($module))).Replace('-','').ToLowerInvariant()
        if ($sourceHash -cne '0592fed418bd68d84f9f49ba987a923aeb171a97e5f6093cc39cc1517d940c1e') {
            throw 'The reviewed clone-only no-answer ownership source changed.'
        }
        $digest = [BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes("$sourceHash`n$template"))).Replace('-','').ToLowerInvariant()
    } finally { $sha.Dispose() }
    $guard = [regex]::Match($module,'(?ms)^(DO \$target\$\n.*?^\$target\$;\n)')
    if (!$guard.Success) { throw 'The original clone deployment guard is unavailable.' }
    # The four original function bodies remain unchanged, including all installed-target denials.
    $ddl = $module.Remove($guard.Index,$guard.Length)
    $template.Replace('__REVIEWED_OWNERSHIP_MODULE__',$ddl).
        Replace('__OWNERSHIP_STAGE_DIGEST__',$digest).Replace('__PROOF_MODE__',$ProofMode).
        Replace('__EXACT_04_CLOSED_PROOF__',$Closed04Proof.Trim().TrimEnd(';'))
}
