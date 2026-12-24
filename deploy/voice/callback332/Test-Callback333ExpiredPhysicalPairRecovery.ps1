$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../../..')).Path
$local = Join-Path $root 'deploy/local'
$base = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2')
$image = 'docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
$pg = & kubectl @base get pod postgres-0 -o json | ConvertFrom-Json
if ($LASTEXITCODE -or $pg.metadata.uid -cne '36740ce8-b923-4849-82e0-903180fd8c94' -or !$pg.status.containerStatuses[0].ready -or
    $pg.status.containerStatuses[0].imageID -cne $image) { throw 'Expected the exact installed catalog and original read-only source.' }
$exec = $base + @('exec','postgres-0','--')
$roles = & kubectl @exec psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c "SELECT 'CREATE ROLE '||quote_ident(rolname)||' NOLOGIN NOINHERIT;' FROM pg_roles WHERE rolname ~ '^v2_[a-z0-9_]+$' AND rolname<>'v2_bootstrap';"
if ($LASTEXITCODE -or !$roles -or ($roles -cnotmatch '^CREATE ROLE v2_[a-z0-9_]+ NOLOGIN NOINHERIT;$')) { throw 'Unexpected role shape.' }
$schema = & kubectl @exec pg_dump --schema-only --no-password --lock-wait-timeout=2s -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -or !$schema -or ($schema -cmatch '^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE )')) { throw 'Unexpected schema-only restore data.' }

$tenant = '1248ef6c-2b59-4a36-b496-772549d4ac45'
$attempt = '17ab01da-f83e-43c3-a7ef-12771359dc48'
$runtime = '58de509d-1f5d-4838-ba43-fe9712ebaef8'
$interaction = '0c4db951-7f25-4feb-a6c6-e3aa3ed3b4f9'
$source = '51ea478d-0b86-47ce-b56b-e9e03b98475e'
$owned = [ordered]@{
    'v2_voice.bindings' = "generation='29a3e4f4-f570-469b-a58c-9297babc6184'"
    'v2_routing.interactions' = "id IN ('$interaction','$source')"
    'v2_routing.agent_state' = "agent_id='28310f5f-74f3-4702-b56d-1e33f9421f4d'"
    'v2_voice.callback_reservations' = "attempt_id='$attempt'"
    'v2_voice.callback_requests' = "callback_task='$interaction'"
    'v2_voice.callback_station_claims' = "attempt_id='$attempt'"
    'v2_voice.callback_station_runtimes' = "runtime_id='$runtime'"
    'v2_voice.callback_local_station_native_arms' = "attempt_id='$attempt'"
    'v2_voice.callback_local_station_operator_plans' = 'true'
    'v2_voice.callback_enrollment_qa_authority' = 'true'
    'v2_voice.callback_physical_terminal_pilot_receipts' = "attempt_id='$attempt'"
    'v2_voice.callback_physical_terminal_pilot_registry' = "attempt_id='$attempt'"
    'v2_voice.callback_physical_end_pilot_intents' = "attempt_id='$attempt'"
    'v2_voice.callback_physical_end_pilot_claims' = "attempt_id='$attempt'"
    'v2_routing.outbox' = "interaction_id='$interaction'"
}
$extract = @('BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;') + @($owned.GetEnumerator() | ForEach-Object {
    $table = $_.Key
    "SELECT format('INSERT INTO $table SELECT (jsonb_populate_record(NULL::$table,convert_from(decode(%L,''hex''),''UTF8'')::jsonb)).*;', encode(convert_to(to_jsonb(t)::text,'UTF8'),'hex')) FROM $table t WHERE tenant_id='$tenant' AND ($($_.Value));"
}) + @('ROLLBACK;')
$rows = @($extract | & kubectl @base exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2)
if ($LASTEXITCODE -or $rows.Count -lt 14 -or ($rows -cnotmatch '^INSERT INTO v2_(voice|routing)\.[a-z_]+ SELECT .*decode\(''[a-f0-9]+''')) {
    throw 'Could not capture scoped immutable evidence in a read-only snapshot.'
}
$planPath = Join-Path $root ".cache/installed-callback332-$interaction.json"
$plan = [Convert]::ToBase64String([IO.File]::ReadAllBytes($planPath))
$planSQL = "convert_from(decode('$plan','base64'),'UTF8')::jsonb"
$proof = (Get-Content -LiteralPath (Join-Path $local 'Read-Callback333ExpiredPhysicalPair.sql') -Raw).Trim().TrimEnd(';').Replace('__PLAN__',$planSQL)
$release = (Get-Content -LiteralPath (Join-Path $local 'Recover-Callback333ExpiredPhysicalPair.sql') -Raw).
    Replace('__EXACT_PROOF__',$proof).Replace('__PLAN__',$planSQL)
$docker = @('--context','desktop-linux')
$id = & docker @docker run --detach --network none --label ppv2.fixture=expired-callback333-pair `
    --env POSTGRES_USER=v2_bootstrap --env POSTGRES_DB=poutine_v2 --env POSTGRES_HOST_AUTH_METHOD=trust $image
if ($LASTEXITCODE -or $id -cnotmatch '^[a-f0-9]{64}$') { throw 'Could not start the disposable no-network PostgreSQL clone.' }
try {
    for ($n=0; $n -lt 40; $n++) {
        & docker @docker exec $id pg_isready -q -h 127.0.0.1 -U v2_bootstrap -d poutine_v2
        if (!$LASTEXITCODE) { break }
        Start-Sleep -Milliseconds 250
    }
    $p = $docker + @('exec','-i',$id,'sh','-ec','tr -d ''\r'' | psql "$@"','sh','-XqAtw','-v','ON_ERROR_STOP=1','-U','v2_bootstrap','-d','poutine_v2')
    $identity = 'SELECT system_identifier::text||''|''||oid::text FROM pg_control_system(),pg_database WHERE datname=current_database();' | & docker @p
    if ($LASTEXITCODE -or $identity -cnotmatch '^([0-9]{15,20})\|([0-9]{1,10})$' -or $Matches[1] -ceq '7714077369538420775') { throw 'The exact isolation fence failed.' }
    $system,$oid = $identity.Split('|')
    function Invoke-ExpiredPairCloneSQL([string[]]$sql,[string[]]$options=@()) {
        $response = @($sql | & docker @p @options)
        if ($LASTEXITCODE) { throw 'Disposable recovery SQL failed.' }
        $response
    }
    $null = Invoke-ExpiredPairCloneSQL $roles
    $null = Invoke-ExpiredPairCloneSQL $schema
    $null = Invoke-ExpiredPairCloneSQL (@("BEGIN; SET LOCAL session_replication_role='replica';")+$rows+@('COMMIT;'))
    $checkProof = "SELECT count(*) FROM ($proof) intact;"
    if ((Invoke-ExpiredPairCloneSQL $checkProof) -cne '1') { throw 'Expected one original stranded pair in disposable snapshot.' }
    $matcherSource = [IO.File]::ReadAllText((Join-Path $root 'internal/routing/callback.go'))
    $eligibility = [regex]::Match($matcherSource,'(?s)const callbackOfferLive = `([^`]+)`')
    if (!$eligibility.Success) { throw 'Could not read the original production matcher gate.' }
    $matcherGate = $eligibility.Groups[1].Value
    $beforeGate = "SELECT (i.revision=4 AND $matcherGate) FROM v2_routing.interactions i WHERE (i.tenant_id,i.id)=('$tenant','$interaction');"
    $afterGate = "SELECT (i.revision=5 AND i.state='callback_waiting' AND NOT ($matcherGate)) FROM v2_routing.interactions i WHERE (i.tenant_id,i.id)=('$tenant','$interaction');"
    if ((Invoke-ExpiredPairCloneSQL $beforeGate) -cne 't') { throw 'Fixture did not establish the original eligible binding and rank.' }
    $ack = "STATION_MANUAL_GENERATION_RETIRED|$attempt|$runtime"
    $vars = @('-v',"expected_system=$system",'-v',"expected_db_oid=$oid",'-v','live=false','-v',"native_ack=$ack")
    $fingerprint = @'
SELECT encode(sha256(convert_to((SELECT jsonb_agg(data ORDER BY data::text) FROM (
 SELECT to_jsonb(t) data FROM v2_voice.callback_physical_terminal_pilot_receipts t UNION ALL
 SELECT to_jsonb(t) FROM v2_voice.callback_physical_end_pilot_intents t UNION ALL
 SELECT to_jsonb(t) FROM v2_voice.callback_physical_end_pilot_claims t UNION ALL
 SELECT to_jsonb(t) FROM v2_routing.outbox t
) facts)::text,'UTF8')),'hex');
'@
    $before = Invoke-ExpiredPairCloneSQL $fingerprint
    $rolled = $release -creplace '(?m)^COMMIT;\r?$','ROLLBACK;'
    if ((Invoke-ExpiredPairCloneSQL $rolled $vars) -cne 'released' -or (Invoke-ExpiredPairCloneSQL $checkProof) -cne '1') {
        throw 'Rollback did not leave the original stranded state intact.'
    }
    if ((Invoke-ExpiredPairCloneSQL $release $vars) -cne 'released' -or (Invoke-ExpiredPairCloneSQL $release $vars) -cne 'replayed' -or
        (Invoke-ExpiredPairCloneSQL $fingerprint) -cne $before) { throw 'Release did not preserve original immutable facts or exact replay.' }
    if ((Invoke-ExpiredPairCloneSQL $afterGate) -cne 't') { throw 'The neutral waiting revision would still accept a stale matcher offer.' }
    $after = Invoke-ExpiredPairCloneSQL @'
SELECT count(*)=1 AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps)
   AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_completions) AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)
   AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes) FROM v2_voice.callback_333_expired_pair_release;
'@
    if ($after -cne 't') { throw 'Release did not remain neutral.' }
    Write-Output 'Exact 02 isolated recovery passed rollback, one release, original End/terminal/outbox preservation, stale matcher denial and honest replay.'
} finally {
    & docker @docker rm --force --volumes $id | Out-Null
}
