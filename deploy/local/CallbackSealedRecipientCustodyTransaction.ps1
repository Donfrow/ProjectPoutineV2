function Get-SealedRecipientCustodyTransaction {
    param(
        [Parameter(Mandatory)][string] $Root,
        [Parameter(Mandatory)][ValidatePattern('^(poutine_v2|ppv2_sealed_custody_qa_[a-f0-9]{12})$')][string] $Database,
        [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{0,9}$')][string] $DatabaseOID,
        [Parameter(Mandatory)][ValidatePattern('^[1-9][0-9]{9,19}$')][string] $SystemIdentifier,
        [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $WrapperSHA256,
        [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $RecipientSHA256,
        [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $CustodySHA256,
        [switch] $InjectLateFailure
    )
    if ($InjectLateFailure -and $Database -ceq 'poutine_v2') { throw 'Fault injection requires the independent disposable server.' }
    if ($RecipientSHA256 -cne 'ac7f36c7c1f99b7702062d1d44d0085569dc7809137516fe5dd1fb0610026d1c' -or
        $CustodySHA256 -cne 'bfecc05c52f9e01b32b69dc62efcf03014a1913eb5877083643670aa7479ba65') {
        throw 'The recipient and custody hashes do not match the reviewed modules.'
    }
    $encoding = [Text.UTF8Encoding]::new($false,$true)
    $inputs = @(
        @{file='callback_sealed_recipient_custody.sql';hash=$WrapperSHA256},
        @{file='callback_recipient_eligibility_pilot.sql';hash=$RecipientSHA256},
        @{file='callback_custody_transfer_pilot.sql';hash=$CustodySHA256}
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
    $failure = if ($InjectLateFailure) { "DO 'BEGIN RAISE EXCEPTION ''injected sealed recipient custody late failure''; END';" } else { '' }
    return $sql['callback_sealed_recipient_custody.sql'].Replace('__DATABASE__',$Database).Replace('__DATABASE_OID__',$DatabaseOID).
        Replace('__SYSTEM_IDENTIFIER__',$SystemIdentifier).Replace('__WRAPPER_SHA256__',$WrapperSHA256).
        Replace('__RECIPIENT_SHA256__',$RecipientSHA256).Replace('__CUSTODY_SHA256__',$CustodySHA256).
        Replace('__BEFORE_COMMIT__',$failure).Replace('__RECIPIENT_MODULE__',$sql['callback_recipient_eligibility_pilot.sql']).
        Replace('__CUSTODY_MODULE__',$sql['callback_custody_transfer_pilot.sql'])
}

function Get-SealedRecipientCustodyReadback([string] $Transaction) {
    $probe = [regex]::Match($Transaction,'(?s)(DO \$target\$\r?\n.*?\r?\n\$target\$;)')
    $baseline = [regex]::Match($Transaction,'(?s)(DO \$baseline\$\r?\n.*?\r?\n\$baseline\$;)')
    $verification = [regex]::Match($Transaction,'(?s)(DO \$verify\$\r?\n.*?\r?\n\$verify\$;)')
    if (!$probe.Success -or !$baseline.Success -or !$verification.Success) {
        throw 'The exact sealed recipient custody readback blocks are unavailable.'
    }
    return @"
BEGIN READ ONLY;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='5s';
$($probe.Value)
$($baseline.Value)
$($verification.Value)
SELECT concat_ws('|',wrapper_sha256,recipient_sha256,custody_sha256)
FROM v2_voice.callback_sealed_recipient_custody_install WHERE version=1;
ROLLBACK;
"@
}
