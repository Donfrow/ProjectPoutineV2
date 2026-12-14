function Get-SealedStationTransaction {
    param(
        [Parameter(Mandatory)][string] $Root,
        [Parameter(Mandatory)][ValidatePattern('^(poutine_v2|ppv2_sealed_station_qa_[a-f0-9]{12})$')][string] $Database,
        [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{0,9}$')][string] $DatabaseOID,
        [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{9,19}$')][string] $SystemIdentifier,
        [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
        [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $ModuleSHA256,
        [switch] $InjectLateFailure
    )
    if ($InjectLateFailure -and $Database -ceq 'poutine_v2') { throw 'Fault injection requires the disposable server.' }
    $encoding = [Text.UTF8Encoding]::new($false,$true)
    $hasher = [Security.Cryptography.SHA256]::Create()
    try {
        $contents = @()
        foreach ($item in @(@('callback_sealed_station.sql',$WrapperSHA256), @('callback_station_service.sql',$ModuleSHA256))) {
            $bytes = [IO.File]::ReadAllBytes((Join-Path $Root "internal/voice/$($item[0])"))
            if (([BitConverter]::ToString($hasher.ComputeHash($bytes))).Replace('-','').ToLowerInvariant() -cne $item[1]) {
                throw "Unexpected reviewed SQL hash for $($item[0])."
            }
            $contents += $encoding.GetString($bytes)
        }
    } finally { $hasher.Dispose() }
    $failure = if ($InjectLateFailure) { "DO 'BEGIN RAISE EXCEPTION ''injected sealed Station late failure''; END';" } else { '' }
    $stream = $contents[0].Replace('__DATABASE__',$Database).Replace('__DATABASE_OID__',$DatabaseOID).
        Replace('__SYSTEM_IDENTIFIER__',$SystemIdentifier).Replace('__WRAPPER_SHA256__',$WrapperSHA256).
        Replace('__MODULE_SHA256__',$ModuleSHA256).Replace('__BEFORE_COMMIT__',$failure)
    return $stream.Replace('__STATION_SERVICE_MODULE__',$contents[1])
}
