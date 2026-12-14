function Get-SealedEnrollmentPromotionTransaction {
    param(
        [Parameter(Mandatory)][string] $Root,
        [Parameter(Mandatory)][ValidatePattern('^(poutine_v2|ppv2_sealed_enrollment_qa_[a-f0-9]{12})$')][string] $Database,
        [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{0,9}$')][string] $DatabaseOID,
        [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{9,19}$')][string] $SystemIdentifier,
        [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
        [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $PreparationSHA256,
        [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $PromotionSHA256,
        [switch] $InjectLateFailure
    )
    if ($InjectLateFailure -and $Database -ceq 'poutine_v2') { throw 'Fault injection requires the independent disposable server.' }
    if ($PreparationSHA256 -cne '14fce908220055e92a08a9bcfb8492849287187d39e53952048e01ed048a2c71' -or
        $PromotionSHA256 -cne 'adfedc6387679e58df4e87f867ae853e759f19b647040176ff83cc46774107fc') {
        throw 'The preparation and promotion hashes do not match the reviewed modules.'
    }
    $encoding = [Text.UTF8Encoding]::new($false,$true)
    $inputs = @(
        @{file='callback_sealed_enrollment_promotion.sql';hash=$WrapperSHA256},
        @{file='callback_station_enrollment_preparation.sql';hash=$PreparationSHA256},
        @{file='callback_station_enrollment_promotion.sql';hash=$PromotionSHA256}
    )
    $hasher = [Security.Cryptography.SHA256]::Create()
    $sql = @{}
    try {
        foreach ($inputSQL in $inputs) {
            $bytes = [IO.File]::ReadAllBytes((Join-Path $Root ("internal/voice/" + $inputSQL.file)))
            $digest = ([BitConverter]::ToString($hasher.ComputeHash($bytes))).Replace('-','').ToLowerInvariant()
            if ($digest -cne $inputSQL.hash) { throw "Unexpected reviewed SQL hash for $($inputSQL.file)." }
            $sql[$inputSQL.file] = $encoding.GetString($bytes)
        }
    } finally { $hasher.Dispose() }
    $guard = "current_database() !~ '^ppv2_enrollment_qa_[a-f0-9]{12}$'"
    $target = "(current_database()<>'$Database' OR (SELECT system_identifier FROM pg_catalog.pg_control_system())<>$SystemIdentifier " +
        "OR NOT EXISTS (SELECT FROM pg_catalog.pg_database WHERE datname=current_database() AND oid=$DatabaseOID))"
    $executor = '\bv2_callback_enrollment_executor_qa\b'
    $preparation = $sql['callback_station_enrollment_preparation.sql']
    $promotion = $sql['callback_station_enrollment_promotion.sql']
    $routingGrant = 'GRANT EXECUTE ON FUNCTION v2_voice\.pilot_callback_browser_intent\(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea\)\r?\n    TO v2_routing;'
    if ([regex]::Matches($preparation,[regex]::Escape($guard)).Count -ne 1 -or
        [regex]::Matches($promotion,[regex]::Escape($guard)).Count -ne 1 -or
        [regex]::Matches($preparation,$executor).Count -ne 5 -or [regex]::Matches($promotion,$executor).Count -ne 4 -or
        [regex]::Matches($promotion,$routingGrant).Count -ne 1) {
        throw 'The audited target, executor and routing grant tokens did not match exactly.'
    }
    $preparation = [regex]::Replace($preparation.Replace($guard,$target),$executor,'v2_callback_enrollment_executor_local')
    $promotion = [regex]::Replace($promotion.Replace($guard,$target),$executor,'v2_callback_enrollment_executor_local')
    $promotion = [regex]::Replace($promotion,$routingGrant,'')
    $failure = if ($InjectLateFailure) { "DO 'BEGIN RAISE EXCEPTION ''injected sealed enrollment promotion late failure''; END';" } else { '' }
    return $sql['callback_sealed_enrollment_promotion.sql'].Replace('__DATABASE__',$Database).Replace('__DATABASE_OID__',$DatabaseOID).
        Replace('__SYSTEM_IDENTIFIER__',$SystemIdentifier).Replace('__WRAPPER_SHA256__',$WrapperSHA256).
        Replace('__PREPARATION_SHA256__',$PreparationSHA256).Replace('__PROMOTION_SHA256__',$PromotionSHA256).
        Replace('__BEFORE_COMMIT__',$failure).Replace('__PREPARATION_MODULE__',$preparation).
        Replace('__PROMOTION_MODULE__',$promotion)
}

function Get-SealedEnrollmentPromotionReadback([string] $Transaction) {
    $probe = [regex]::Match($Transaction,'(?s)(DO \$target\$\r?\n.*?\r?\n\$target\$;)')
    $baseline = [regex]::Match($Transaction,'(?s)(DO \$baseline\$\r?\n.*?\r?\n\$baseline\$;)')
    $verification = [regex]::Match($Transaction,'(?s)(DO \$verify\$\r?\n.*?\r?\n\$verify\$;)')
    if (!$probe.Success -or !$baseline.Success -or !$verification.Success) {
        throw 'The exact sealed enrollment promotion readback blocks are unavailable.'
    }
    return @"
BEGIN READ ONLY;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='5s';
$($probe.Value)
$($baseline.Value)
$($verification.Value)
SELECT concat_ws('|',wrapper_sha256,preparation_sha256,promotion_sha256)
FROM v2_voice.callback_sealed_enrollment_promotion_install WHERE version=1;
ROLLBACK;
"@
}
