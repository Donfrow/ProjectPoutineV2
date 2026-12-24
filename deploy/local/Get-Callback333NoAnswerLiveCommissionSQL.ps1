function Get-Callback333NoAnswerLiveCommissionSQL {
    [CmdletBinding(DefaultParameterSetName='Installed')]
    param(
        [switch] $Successor,
        [Parameter(ParameterSetName='Installed')][switch] $Retry,
        [Parameter(Mandatory,ParameterSetName='Installed')][string] $Cohort,
        [Parameter(Mandatory,ParameterSetName='Installed')][string] $PlatformPod,
        [Parameter(Mandatory,ParameterSetName='Installed')][string] $VoicePod,
        [Parameter(Mandatory,ParameterSetName='Installed')][string] $SwitchCore,
        [Parameter(Mandatory,ParameterSetName='Installed')][string[]] $Leaves,
        [Parameter(Mandatory,ParameterSetName='Installed')][string] $NotBefore,
        [Parameter(Mandatory,ParameterSetName='Installed')][string] $NotAfter,
        [Parameter(Mandatory,ParameterSetName='Installed')][ValidatePattern('\A[a-f0-9]{64}\z')][string] $ColdSourceSHA256,
        [Parameter(Mandatory,ParameterSetName='Clone')][ValidatePattern('\A[1-9][0-9]{14,19}\z')][string] $CloneSystemID,
        [Parameter(Mandatory,ParameterSetName='Clone')][ValidatePattern('\A[1-9][0-9]{0,9}\z')][string] $CloneDatabaseOID
    )
    $live = $PSCmdlet.ParameterSetName -ceq 'Installed'
    $installed = '7714077369538420775'
    $system = if ($live) { $installed } else { $CloneSystemID }
    $oid = if ($live) { '16384' } else { $CloneDatabaseOID }
    if (!$live -and $system -ceq $installed) { throw '06 commission qualification cannot use installed PostgreSQL.' }
    $root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
    $source = [IO.File]::ReadAllText((Join-Path $root 'internal/voice/callback_local_no_answer_operator.sql')).Replace("`r`n","`n")
    $sha = [Security.Cryptography.SHA256]::Create()
    try { $sourceHash = ([BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($source)))).Replace('-','').ToLowerInvariant() }
    finally { $sha.Dispose() }
    if ($sourceHash -cne '0592fed418bd68d84f9f49ba987a923aeb171a97e5f6093cc39cc1517d940c1e') {
        throw 'The reviewed isolated no-answer kernel changed.'
    }
    $kernel = $source.Substring($source.IndexOf('CREATE FUNCTION v2_voice.acquire_callback_no_answer_actors(',[StringComparison]::Ordinal))
    $readKernel = [regex]::Match($kernel,'(?ms)^CREATE FUNCTION v2_voice\.read_callback_no_answer_actor_ownership\(.*?^\$owner\$;\n\n')
    if (!$readKernel.Success) { throw 'The isolated ownership read source boundary changed.' }
    $kernel = $kernel.Remove($readKernel.Index,$readKernel.Length).
        Replace('v2_voice.read_callback_no_answer_actor_ownership(uuid,uuid,uuid),','')
    $kernel = $kernel.Replace('v2_voice.acquire_callback_no_answer_actors(','v2_voice.callback_333_06_live_kernel_acquire(').
        Replace('v2_voice.close_callback_no_answer_actors(','v2_voice.callback_333_06_live_kernel_close(').
        Replace("(SELECT system_identifier FROM pg_control_system())=$installed",
            'NOT v2_voice.callback_333_06_live_owned(p_tenant,p_attempt,p_runtime,p_nonce,p_acquisition)')
    $commission = ''
    if ($live) {
        $pins = ([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json')) | ConvertFrom-Json).installedNoAnswer333
        $uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
        $stamp = '\A[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{0,5}[1-9])?Z\z'
        if ($Retry) {
            . (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')
            $pins = Get-Callback333EleventhIdentity
            if ($Successor -or $Leaves[0] -cne $pins.stationLeaf -or $Leaves[1] -cne $pins.recipientLeaf -or
                $Leaves[2] -cne $pins.applyLeaf) { throw 'Unexpected retry identity or leaves.' }
        } elseif ($Successor) {
            $pins = ([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json')) | ConvertFrom-Json).installedNoAnswer333Successor
            if ($pins.replacementScope -cne '333dec1607' -or
                $pins.tenant -cne 'c7f6483a-b1a1-42fe-8e0e-823160274055' -or $pins.queue -cne '2e5912fb-116a-46bc-8fd6-a2b9cab1ac8c' -or
                $pins.binding -cne 'eb0d3651-d71c-4101-ab23-3977f0b31e73' -or $pins.runtime -cne '96fc19eb-f513-4bf6-af0b-70aa1b6ee287' -or
                $pins.generation -cne '08210b17-c387-46cc-8911-736508e47c68' -or
                $Leaves[0] -cne $pins.stationLeaf -or $Leaves[1] -cne $pins.recipientLeaf -or $Leaves[2] -cne $pins.applyLeaf) {
                throw 'The successor requires its exact realized identity and ordered leaves.'
            }
        } elseif ($pins.replacementScope -cne '333dec1606' -or $pins.tenant -cne 'a98956e3-ae77-4dae-b490-ace2946ead01' -or
            $pins.queue -cne 'd172e812-14c5-4941-bc25-7c7239e480dd' -or $pins.binding -cne 'b49d0438-8af6-41e0-8de8-d2fa1b937a88' -or
            $pins.runtime -cne 'd62fd12f-eaba-4136-bcfb-a235d316ca7a' -or $pins.generation -cne '7d2573b1-9d64-4fb8-8ba4-3ad8603a5417') {
            throw 'The exact 06 identity changed.'
        }
        if (@($Cohort,$PlatformPod,$VoicePod,$SwitchCore | Where-Object { $_ -cnotmatch $uuid }).Count -or
            $pins.podUID -cne $VoicePod -or $pins.acceptanceVoiceCore -cne $SwitchCore -or $pins.acceptancePlatformPod -cne $PlatformPod -or
            $Leaves.Count -ne 3 -or @($Leaves | Sort-Object -Unique).Count -ne 3 -or @($Leaves -cnotmatch '\A(?!0{64}\z)[a-f0-9]{64}\z').Count -or
            $NotBefore -cnotmatch $stamp -or $NotAfter -cnotmatch $stamp) {
            throw 'The exact realized 06 Voice, Platform and three no-answer leaves are not commissioned.'
        }
        $leavesSQL = @($Leaves | ForEach-Object { "decode('$_','hex')" }) -join ','
        $commission = @"
DO `$exact_policy`$
BEGIN
    IF NOT EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,queue_id,generation)=('$($pins.tenant)','$($pins.queue)','$($pins.binding)')
                  AND enabled AND NOT drained AND local_callback_offers AND local_callback_reservations)
       OR (SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained)<>1
       OR EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy
                   WHERE (tenant_id,queue_id,binding)=('$($pins.tenant)','$($pins.queue)','$($pins.binding)'))
       OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
       OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
       OR '$NotBefore'::timestamptz>clock_timestamp()+interval '5 seconds'
       OR '$NotAfter'::timestamptz<=clock_timestamp() THEN
        RAISE EXCEPTION 'The exact idle 06 callback policy boundary changed';
    END IF;
END;
`$exact_policy`$;
INSERT INTO v2_voice.callback_333_06_live_commission VALUES (
    '333dec1606','$Cohort','$($pins.tenant)','$($pins.queue)','$($pins.binding)','$($pins.runtime)','$($pins.generation)',
    '$VoicePod','$PlatformPod','$SwitchCore',ARRAY[$leavesSQL],'$NotBefore','$NotAfter');
INSERT INTO v2_voice.callback_local_deferral_policy
    (tenant_id,queue_id,binding,customer_minutes,max_customer_attempts,platform_minutes,max_platform_faults)
VALUES ('$($pins.tenant)','$($pins.queue)','$($pins.binding)',1,3,5,3);
"@
    }
    $catalog = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333NoAnswerColdCatalogSHA256.sql')).Trim()
    $template = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Callback333NoAnswerLiveCommission.sql'))
    if ($Successor) {
        # Keep the original cold release, catalog digest and advisory lock shared.
        $guard = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Callback333NoAnswerSuccessorGuard.sql'))
        $template = $template.Replace('333_06_live_', '333_07_live_').
            Replace("CHECK (scope='333dec1606')","CHECK (scope='333dec1607')").
            Replace('__EXACT_COMMISSION__', $guard + "`n__EXACT_COMMISSION__")
        $commission = $commission.Replace('333_06_live_', '333_07_live_').Replace('333dec1606','333dec1607')
        $kernel = $kernel.Replace('333_06_live_', '333_07_live_')
    }
    if ($Retry) {
        # Historical registry rows are permanent. Require each historical identity to be disabled and closed.
        $archived = "tenant_id='c7f6483a-b1a1-42fe-8e0e-823160274055' AND attempt_id='d2bdd32a-b3ea-4a27-bc3a-b824cab5c67b' AND runtime_id='96fc19eb-f513-4bf6-af0b-70aa1b6ee287'"
        $settled = "tenant_id='50026b51-5001-4a3b-a9db-000a928e09f6' AND attempt_id='c0966594-35ab-43ab-9636-e1a156fcd6e8' AND runtime_id='f1974792-7431-457b-b944-8ae40d493f79'"
        $guard = @"
DO `$history`$
BEGIN
    IF (SELECT count(*) FROM v2_voice.callback_local_no_answer_actor_ownership WHERE $archived AND closed_at IS NOT NULL)<>1
        OR (SELECT count(*) FROM v2_voice.callback_local_no_answer_receipt_registry WHERE $archived AND NOT enabled)<>2
        OR (SELECT count(*) FROM v2_voice.callback_local_no_answer_apply_registry WHERE $archived AND NOT enabled)<>1
        OR (SELECT count(*) FROM v2_voice.callback_local_no_answer_receipts)<>2
        OR (SELECT count(*) FROM v2_voice.callback_local_no_answer_receipts WHERE $settled AND digest=sha256(canonical_body))<>2
        OR (SELECT count(*) FROM v2_voice.callback_local_no_answer_outcomes)<>1
        OR NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_outcomes f
            JOIN v2_voice.callback_333_10_pair_recovery a USING (tenant_id,attempt_id,runtime_id,interaction_id,station_digest,recipient_digest)
            WHERE $settled AND f.occurred_at=a.applied_at AND a.authorization_id='33b167a5-8e52-4348-a04d-4428206ffdd6')
        OR NOT EXISTS (SELECT FROM v2_voice.callback_333_07_live_commission c
            JOIN v2_voice.callback_station_runtimes r USING (tenant_id,runtime_id)
            JOIN v2_voice.bindings b ON (b.tenant_id,b.generation)=(c.tenant_id,c.binding)
            JOIN v2_voice.callback_station_claims s ON (s.tenant_id,s.runtime_id)=(r.tenant_id,r.runtime_id)
            WHERE s.attempt_id='d2bdd32a-b3ea-4a27-bc3a-b824cab5c67b' AND s.settled_at IS NOT NULL
              AND r.retired_at=r.drained_at AND NOT b.enabled AND b.drained AND c.not_after<clock_timestamp()
              AND c.generation<>'$($pins.generation)' AND c.cohort_id<>'$Cohort'
              AND NOT c.leaves && ARRAY[$leavesSQL]) THEN
        RAISE EXCEPTION 'The retained 07 terminal or 11 trust changed';
    END IF;
END;
`$history`$;
"@
        $parked = "tenant_id='f4a62238-19d4-418c-9228-cf6876564821' AND attempt_id='c792676c-9c82-43cc-8abb-ebec8e604f09' AND runtime_id='0975fa9e-4ad2-4131-b470-39b14d312fb9'"
        $eligible = "tenant_id='c0992620-b20f-491d-9cc2-783e89778a4e' AND attempt_id='ca60efd2-2bae-4d4f-bac8-38b4436449f2' AND runtime_id='8f309fc0-c0c8-4d42-821d-10e6a987d5da'"
        $guard10 = $guard.Replace($archived,$settled).Replace('333_07_live_commission','333_10_live_commission').
            Replace('d2bdd32a-b3ea-4a27-bc3a-b824cab5c67b','c0966594-35ab-43ab-9636-e1a156fcd6e8').Replace('07 terminal','10 terminal')
        $guard09 = $guard.Replace($archived,$eligible).Replace('333_07_live_commission','333_09_live_commission').
            Replace('d2bdd32a-b3ea-4a27-bc3a-b824cab5c67b','ca60efd2-2bae-4d4f-bac8-38b4436449f2').Replace('07 terminal','09 terminal')
        $guard += "`n" + $guard.Replace($archived,$parked).Replace('333_07_live_commission','333_08_live_commission').
            Replace('d2bdd32a-b3ea-4a27-bc3a-b824cab5c67b','c792676c-9c82-43cc-8abb-ebec8e604f09').Replace('07 terminal','08 terminal')
        $guard += "`n" + $guard09
        $guard += "`n" + $guard10
        $archived = "($archived) OR ($parked) OR ($eligible) OR ($settled)"
        $template = $template.Replace('333_06_live_', '333_11_live_').
            Replace("CHECK (scope='333dec1606')","CHECK (scope='333dec1611')").
            Replace('callback_local_no_answer_actor_ownership)',"callback_local_no_answer_actor_ownership WHERE NOT ($archived) OR closed_at IS NULL)").
            Replace('callback_local_no_answer_receipt_registry)',"callback_local_no_answer_receipt_registry WHERE NOT ($archived) OR enabled)").
            Replace('callback_local_no_answer_apply_registry)',"callback_local_no_answer_apply_registry WHERE NOT ($archived) OR enabled)").
            Replace('__EXACT_COMMISSION__', $guard + "`n__EXACT_COMMISSION__")
        $commission = $commission.Replace('333_06_live_', '333_11_live_').Replace('333dec1606','333dec1611')
        $kernel = $kernel.Replace('333_06_live_', '333_11_live_')
    }
    $template.
        Replace('__SYSTEM__',$system).Replace('__OID__',$oid).Replace('__COLD_SHA__',[string]$ColdSourceSHA256).
        Replace('__LIVE__',$(if ($live) { 'true' } else { 'false' })).Replace('__REVIEWED_KERNEL__',$kernel).
        Replace('__COLD_CATALOG__',$catalog).Replace('__EXACT_COMMISSION__',$commission)
}
