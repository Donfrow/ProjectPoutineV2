function Get-SealedBrowserStationIntentSlice([string] $Root) {
    $encoding = [Text.UTF8Encoding]::new($false,$true)
    $source = $encoding.GetString([IO.File]::ReadAllBytes((Join-Path $Root 'internal/voice/schema.sql')))
    $opening = '-- An intent records one exact browser offer hash under the original reservation.'
    $closing = 'CREATE OR REPLACE FUNCTION v2_voice.preserve_callback_station_stop()'
    $start = $source.IndexOf($opening,[StringComparison]::Ordinal)
    $end = $source.IndexOf($closing,[StringComparison]::Ordinal)
    if ($start -lt 0 -or $end -le $start -or $source.LastIndexOf($opening,[StringComparison]::Ordinal) -ne $start -or
        $source.LastIndexOf($closing,[StringComparison]::Ordinal) -ne $end) {
        throw 'Canonical Browser intent slice boundaries changed.'
    }
    return $source.Substring($start,$end-$start)
}

function Get-SealedBrowserStationTransaction {
    param(
        [Parameter(Mandatory)][string] $Root,
        [Parameter(Mandatory)][ValidatePattern('^(poutine_v2|ppv2_sealed_browser_qa_[a-f0-9]{12})$')][string] $Database,
        [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{0,9}$')][string] $DatabaseOID,
        [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{9,19}$')][string] $SystemIdentifier,
        [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
        [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $IntentSHA256,
        [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $LinkSHA256,
        [switch] $InjectLateFailure
    )
    if ($InjectLateFailure -and $Database -ceq 'poutine_v2') { throw 'Fault injection requires the independent disposable server.' }
    $encoding = [Text.UTF8Encoding]::new($false,$true)
    $inputs = @(
        @{name='wrapper'; hash=$WrapperSHA256; bytes=[IO.File]::ReadAllBytes((Join-Path $Root 'internal/voice/callback_sealed_browser_station.sql'))},
        @{name='intent slice'; hash=$IntentSHA256; bytes=$encoding.GetBytes((Get-SealedBrowserStationIntentSlice $Root))},
        @{name='link module'; hash=$LinkSHA256; bytes=[IO.File]::ReadAllBytes((Join-Path $Root 'internal/voice/callback_browser_station_link_pilot.sql'))}
    )
    $hasher = [Security.Cryptography.SHA256]::Create()
    try {
        foreach ($inputSQL in $inputs) {
            $digest = ([BitConverter]::ToString($hasher.ComputeHash($inputSQL.bytes))).Replace('-','').ToLowerInvariant()
            if ($digest -cne $inputSQL.hash) { throw "Unexpected reviewed Browser Station SQL hash for $($inputSQL.name)." }
        }
    } finally { $hasher.Dispose() }
    $failure = if ($InjectLateFailure) { "DO 'BEGIN RAISE EXCEPTION ''injected sealed Browser Station late failure''; END';" } else { '' }
    return $encoding.GetString($inputs[0].bytes).Replace('__DATABASE__',$Database).Replace('__DATABASE_OID__',$DatabaseOID).
        Replace('__SYSTEM_IDENTIFIER__',$SystemIdentifier).Replace('__WRAPPER_SHA256__',$WrapperSHA256).
        Replace('__INTENT_SHA256__',$IntentSHA256).Replace('__LINK_SHA256__',$LinkSHA256).
        Replace('__BEFORE_COMMIT__',$failure).Replace('__BROWSER_INTENT_SLICE__',$encoding.GetString($inputs[1].bytes)).
        Replace('__BROWSER_LINK_MODULE__',$encoding.GetString($inputs[2].bytes))
}
