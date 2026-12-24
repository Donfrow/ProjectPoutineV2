function Get-CallbackCompletedStationRetirementSQL {
    $root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
    $source = [IO.File]::ReadAllText((Join-Path $root 'internal/voice/callback_physical_completion_pilot.sql')).Replace("`r`n", "`n")
    $marker = '__COMPLETION_SCOPE_SQL__'
    $pattern = '(?ms)^CREATE OR REPLACE FUNCTION v2_voice\.callback_physical_completion_scope\(.*? AS \$scope\$(?<body>.*?)^\$scope\$;'
    $scope = [regex]::Matches($source, $pattern)
    $template = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'CallbackCompletedStationRetirement.sql')).Replace("`r`n", "`n")
    if ($scope.Count -ne 1 -or [regex]::Matches($template, $marker).Count -ne 1) {
        throw 'Expected exactly one completed Station scope and retirement template.'
    }
    $digest = [Security.Cryptography.SHA256]::Create()
    try {
        $scopeHash = [BitConverter]::ToString($digest.ComputeHash([Text.Encoding]::UTF8.GetBytes($scope[0].Groups['body'].Value)))
    } finally { $digest.Dispose() }
    [pscustomobject]@{
        SQL = $template.Replace($marker, $scope[0].Value)
        ScopeHash = $scopeHash.Replace('-', '').ToLowerInvariant()
    }
}
