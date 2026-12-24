function Get-Callback333NoAnswerInstalledCohortSQL {
    [CmdletBinding(DefaultParameterSetName='Installed')]
    param(
        [Parameter(Mandatory,ParameterSetName='Installed')][string] $EvidencePath,
        [Parameter(Mandatory,ParameterSetName='Clone')][ValidatePattern('\A[1-9][0-9]{14,19}\z')][string] $CloneSystemID,
        [Parameter(Mandatory,ParameterSetName='Clone')][ValidatePattern('\A[1-9][0-9]{0,9}\z')][string] $CloneDatabaseOID
    )
    $live = $PSCmdlet.ParameterSetName -ceq 'Installed'
    $installedSystem = '7714077369538420775'
    $system = if ($live) { $installedSystem } else { $CloneSystemID }
    $oid = if ($live) { '16384' } else { $CloneDatabaseOID }
    if (!$live -and $system -ceq $installedSystem) { throw 'The no-answer rehearsal cannot target installed PostgreSQL.' }
    $root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
    $modules = [ordered]@{
        'callback_local_no_answer_operator.sql'='0592fed418bd68d84f9f49ba987a923aeb171a97e5f6093cc39cc1517d940c1e'
        'callback_local_no_answer_installed_cohort.sql'='6f184030789d6eb442e7dc22d9b65cf1321d288cf81b2d1f9edd1d1fa7902a3b'
    }
    $source = foreach ($module in $modules.GetEnumerator()) {
        $body = [IO.File]::ReadAllText((Join-Path $root "internal/voice/$($module.Key)")).Replace("`r`n","`n")
        $sha = [Security.Cryptography.SHA256]::Create()
        try { $hash = [BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($body))).Replace('-','').ToLowerInvariant() }
        finally { $sha.Dispose() }
        if ($hash -cne $module.Value) { throw 'The reviewed no-answer operator source changed.' }
        $body
    }
    $proof = 'SELECT true'
    $identity = "NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid,NULL::uuid"
    if ($live) {
        $pins = ([IO.File]::ReadAllText((Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json')) | ConvertFrom-Json).installedNoAnswer333
        $uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
        if ($pins.replacementScope -cne '333dec1606' -or $pins.tenant -cne 'a98956e3-ae77-4dae-b490-ace2946ead01' -or
            $pins.queue -cne 'd172e812-14c5-4941-bc25-7c7239e480dd' -or $pins.binding -cne 'b49d0438-8af6-41e0-8de8-d2fa1b937a88' -or
            $pins.runtime -cne 'd62fd12f-eaba-4136-bcfb-a235d316ca7a' -or $pins.generation -cne '7d2573b1-9d64-4fb8-8ba4-3ad8603a5417' -or
            @($pins.preparedVoicePod,$pins.preparedReplicaSet,$pins.preparedCore,$pins.nativeSecretUID | Where-Object { $_ -cnotmatch $uuid }).Count -or
            $pins.preparedTemplateSHA256 -cnotmatch '\A[a-f0-9]{64}\z' -or $pins.nativeSecret -cne 'callback-station-native-d62fd12feaba') {
            throw 'The exact fresh 06 identity is unavailable.'
        }
        $identity = "'$($pins.tenant)'::uuid,'$($pins.queue)'::uuid,'$($pins.binding)'::uuid,'$($pins.runtime)'::uuid,'$($pins.generation)'::uuid"
        $proof = (& (Join-Path $PSScriptRoot 'Close-Callback333CompletedPlatformRoute.ps1') -AcceptanceScope '333dec1605' -EvidencePath $EvidencePath -ProofOnly).Trim().TrimEnd(';')
        if ($proof -cnotmatch '^SELECT count\(\*\)=1') { throw 'The exact completed 05 result proof is unavailable.' }
        $proof = "SELECT ($proof) AND EXISTS (SELECT FROM v2_voice.bindings WHERE (tenant_id,generation)=('d1baf3e5-28e1-483f-ada1-68b50cfd7841','53f972eb-8f8d-4c13-b24a-7b37676b93d2') AND NOT enabled AND drained)"
    }
    $kernelStart = $source[0].IndexOf('CREATE FUNCTION v2_voice.acquire_callback_no_answer_actors(',[StringComparison]::Ordinal)
    $cohortStart = $source[1].IndexOf('CREATE TABLE v2_voice.callback_333_no_answer_installed_cohort',[StringComparison]::Ordinal)
    if ($kernelStart -lt 0 -or $cohortStart -lt 0) { throw 'The reviewed no-answer source boundaries changed.' }
    $kernel = $source[0].Substring($kernelStart)
    $cohort = $source[1].Substring($cohortStart)
    $routines = @{
        acquire_callback_no_answer_actors='callback_333_06_kernel_acquire'
        read_callback_no_answer_actor_ownership='callback_333_06_kernel_read'
        close_callback_no_answer_actors='callback_333_06_kernel_close'
    }
    foreach ($routine in $routines.GetEnumerator()) {
        $kernel = $kernel.Replace("v2_voice.$($routine.Key)(","v2_voice.$($routine.Value)(")
        $cohort = $cohort.Replace("v2_voice.$($routine.Key)(","v2_voice.$($routine.Value)(")
    }
    # The old routines and their release digests stay intact. Only the generated
    # names, installation gate, and exact cohort gate differ in the successor.
    $gate = 'v2_voice.callback_333_06_no_answer_scope(p_tenant,p_attempt,p_runtime)'
    $kernel = $kernel.Replace("(SELECT system_identifier FROM pg_control_system())=$installedSystem","NOT $gate").
        Replace("(SELECT system_identifier FROM pg_control_system())<>$installedSystem",$gate)
    $cohort = $cohort.Replace("(SELECT system_identifier FROM pg_control_system())=$installedSystem","NOT $gate").
        Replace("(SELECT system_identifier FROM pg_control_system())<>$installedSystem",$gate)
    $lock = '    instant:=clock_timestamp();'
    $point = $kernel.IndexOf($lock,[StringComparison]::Ordinal)
    if ($point -lt 0) { throw 'The exact kernel acquisition lock boundary changed.' }
    $kernel = $kernel.Insert($point,@'
    IF NOT EXISTS (SELECT FROM v2_voice.callback_333_no_answer_installed_cohort c
        WHERE (c.tenant_id,c.attempt_id,c.runtime_id,c.station_leaf,c.recipient_leaf,c.apply_leaf)=
              (p_tenant,p_attempt,p_runtime,p_station_leaf,p_recipient_leaf,p_apply_leaf)
          AND c.not_before<=clock_timestamp() AND clock_timestamp()<p_forward AND p_apply<=c.not_after)
        THEN RETURN false; END IF;

'@)
    $template = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Callback333NoAnswerInstalledCohort.sql')).Replace("`r`n","`n")
    $catalog = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-Callback333NoAnswerColdCatalogSHA256.sql')).Replace("`r`n","`n").Trim()
    $rendered = $template.Replace('__SYSTEM__',$system).Replace('__OID__',$oid).
        Replace('__INSTALLED__',$(if ($live) { 'true' } else { 'false' })).Replace('__IDENTITY__',$identity).
        Replace('__EXACT_PREDECESSOR__',$proof).Replace('__KERNEL__',$kernel).Replace('__COHORT__',$cohort).
        Replace('__CATALOG_SHA256__',$catalog)
    $sha = [Security.Cryptography.SHA256]::Create()
    try { $sourceHash = ([BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes($rendered)))).Replace('-','').ToLowerInvariant() }
    finally { $sha.Dispose() }
    $rendered.Replace('__SOURCE_SHA256__',$sourceHash)
}
