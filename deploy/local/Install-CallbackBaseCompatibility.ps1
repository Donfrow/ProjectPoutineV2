[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9]{64}$')][string] $MigrationSHA256,
    [Parameter(Mandatory)][ValidatePattern('^[a-f0-9-]{36}$')][string] $ExpectedPostgresUID
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubeconfig = Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$scope = @('--kubeconfig',$kubeconfig,'--context',$context,'-n','projectpoutine-v2','--request-timeout=25s')
$migration = Join-Path $root 'internal/voice/callback_base_compatibility.sql'
$platform = 'docker.io/projectpoutine-v2/platform@sha256:fd299966dbf8fd6891024348bf8b3288affe14eee4a3487899b6f10d9d06ffed'
$voice = 'docker.io/projectpoutine-v2/voice@sha256:9230a8e6a8f32cf3fff0e3880b04708acd8a61cf2514d68fe468b25280d2557e'

function Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Scoped local V2 Kubernetes command failed.' }
}

function Assert-ExactPostgres {
    $installedPostgresUID = Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}'
    if ($installedPostgresUID -cne $ExpectedPostgresUID) { throw 'The installed PostgreSQL pod identity changed.' }
}

if ((Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace projectpoutine-v2 -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'The target is outside the dedicated local V2 environment.'
}
Assert-ExactPostgres
foreach ($name in @('platform-system','platform-tenant','voice-switch')) {
    $deployment = (Kube get deployment $name -o json) | ConvertFrom-Json
    $pin = if ($name -ceq 'voice-switch') { $voice } else { $platform }
    if ($deployment.status.readyReplicas -ne 1 -or @($deployment.spec.template.spec.containers | Where-Object { $_.image -cne $pin }).Count) {
        throw "The currently installed $name deployment is outside its reviewed baseline."
    }
}
$moduleBytes = [IO.File]::ReadAllBytes($migration)
$hasher = [Security.Cryptography.SHA256]::Create()
try { $moduleDigest = ([BitConverter]::ToString($hasher.ComputeHash($moduleBytes))).Replace('-','').ToLowerInvariant() }
finally { $hasher.Dispose() }
if ($moduleDigest -cne $MigrationSHA256) {
    throw 'The additive migration does not match the reviewed SHA-256.'
}
$module = [Text.UTF8Encoding]::new($false,$true).GetString($moduleBytes)

$preflight = @'
BEGIN ISOLATION LEVEL REPEATABLE READ;
SET LOCAL synchronous_commit=on;
SET LOCAL client_min_messages=warning;
SET LOCAL lock_timeout='750ms';
SET LOCAL statement_timeout='5s';
SET LOCAL idle_in_transaction_session_timeout='10s';
LOCK TABLE v2_voice.bindings IN ACCESS EXCLUSIVE MODE NOWAIT;
LOCK TABLE v2_voice.calls IN SHARE MODE NOWAIT;
DO $$
BEGIN
    IF current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR NOT pg_try_advisory_xact_lock(332032) THEN
        RAISE EXCEPTION 'installed base compatibility target or migration lock did not match';
    END IF;
    IF EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
        OR EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
        OR to_regclass('v2_voice.callback_physical_end_pilot_intents') IS NOT NULL
        OR to_regclass('v2_voice.callback_base_compatibility_install') IS NOT NULL THEN
        RAISE EXCEPTION 'installed voice is not idle or compatibility objects already exist';
    END IF;
END;
$$;
CREATE TEMP VIEW callback_base_existing_rows AS
SELECT 'routing' AS kind, to_jsonb(i)::text AS row_data FROM v2_routing.interactions i
UNION ALL SELECT 'chat',to_jsonb(c)::text FROM v2_chat.threads c
UNION ALL SELECT 'sessions',to_jsonb(s)::text FROM v2_identity.sessions s
UNION ALL SELECT 'requests',(to_jsonb(r)-'inbound_ended_at')::text FROM v2_voice.callback_requests r
UNION ALL SELECT 'bindings',(to_jsonb(b)-'local_callback_offers'-'local_callback_reservations')::text FROM v2_voice.bindings b;
CREATE TEMP TABLE callback_base_rehearsal_invariant ON COMMIT DROP AS
SELECT count(*) AS row_count, sha256(convert_to(string_agg(kind||row_data,E'\n' ORDER BY kind,row_data),'UTF8')) AS digest
FROM callback_base_existing_rows;
SET LOCAL ROLE v2_schema_owner;
'@
$postflight = @'
CREATE TABLE v2_voice.callback_base_compatibility_install (
    version integer PRIMARY KEY CHECK (version=1),
    sha256 text NOT NULL CHECK (sha256 ~ '^[a-f0-9]{64}$'),
    installed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON v2_voice.callback_base_compatibility_install FROM PUBLIC;
INSERT INTO v2_voice.callback_base_compatibility_install (version,sha256) VALUES (1,'__SHA256__');
RESET ROLE;
DO $$
DECLARE expected record;
DECLARE observed record;
BEGIN
    SELECT * INTO STRICT expected FROM pg_temp.callback_base_rehearsal_invariant;
    SELECT count(*) AS row_count, sha256(convert_to(string_agg(kind||row_data,E'\n' ORDER BY kind,row_data),'UTF8')) AS digest
        INTO STRICT observed FROM pg_temp.callback_base_existing_rows;
    IF expected IS DISTINCT FROM observed OR EXISTS (SELECT FROM v2_voice.bindings WHERE local_callback_offers OR local_callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.callback_reservations)
        OR EXISTS (SELECT FROM v2_voice.callback_station_runtimes)
        OR EXISTS (SELECT FROM v2_voice.callback_station_claims)
        OR NOT has_function_privilege('v2_routing','v2_identity.lock_agent_session(uuid,uuid,bytea)','EXECUTE') THEN
        RAISE EXCEPTION 'compatibility migration changed existing data or enabled callback routing';
    END IF;
END;
$$;
COMMIT;
'@
$stream = @($preflight,$module,$postflight.Replace('__SHA256__',$MigrationSHA256)) -join "`n"
$stream | & $kubectl @scope exec -i postgres-0 '--' psql -Xq -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE -ne 0) { throw 'The migration did not receive an exact acknowledgment. Inspect its marker and catalog before retrying.' }
Assert-ExactPostgres
$receipt = Kube exec postgres-0 '--' psql -XqAt -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 `
    -c 'SELECT sha256 FROM v2_voice.callback_base_compatibility_install WHERE version=1'
if ($receipt -cne $MigrationSHA256) { throw 'A fresh PostgreSQL connection did not verify the committed manifest.' }
Write-Output "Installed additive callback base compatibility on PostgreSQL $ExpectedPostgresUID. Exact committed SHA-256 $receipt."
