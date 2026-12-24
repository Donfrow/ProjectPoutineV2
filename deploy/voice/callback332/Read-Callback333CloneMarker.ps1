function Read-Callback333CloneMarker {
    param([string]$Root, [string[]]$KubeExec)

    $comment = & kubectl @KubeExec psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c "SELECT CASE WHEN to_regclass('v2_voice.callback_local_deferral_install') IS NULL THEN 'unstaged' ELSE coalesce(obj_description(to_regclass('v2_voice.callback_local_deferral_install'),'pg_class'),'unrecognized') END;"
    if ($LASTEXITCODE -or !$comment) { throw 'Could not identify the exact installed catalog stage.' }
    if ($comment -ceq 'unstaged') { return }

    . (Join-Path $Root 'deploy/local/Get-Callback333CatalogStageSQL.ps1')
    $expected = [regex]::Match((Get-Callback333CatalogStageSQL),"(?m)^COMMENT ON TABLE v2_voice\.callback_local_deferral_install IS '(3\.33 reviewed catalog [a-f0-9]{64})';$")
    if (!$expected.Success -or $comment -cne $expected.Groups[1].Value) { throw 'Installed 3.33 stage marker differs from the reviewed catalog.' }
    $rows = & kubectl @KubeExec pg_dump --data-only --inserts --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2 -t v2_voice.callback_local_deferral_install
    $version = 'INSERT INTO v2_voice.callback_local_deferral_install VALUES (1);'
    if ($LASTEXITCODE -or @($rows -cmatch '^INSERT INTO ').Count -ne 1 -or @($rows -ceq $version).Count -ne 1) {
        throw 'Expected exactly one nonsecret 3.33 version row.'
    }
    return $version
}
