[CmdletBinding()]
param([switch] $Apply, [switch] $Readback)
$ErrorActionPreference='Stop'
if ($Apply -and $Readback) { throw 'Choose one operation.' }
$k=@('--kubeconfig',(Join-Path $PSScriptRoot '../../bin/projectpoutine-v2/kubeconfig.yaml'),
    '--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2','--request-timeout=25s')
function Read-Identity {
    $value=& kubectl.exe @k @args
    if ($LASTEXITCODE) { throw 'Unable to read V2 identity.' }
    $value
}
if ((Read-Identity config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Read-Identity get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne '86ef0fae-7166-41d5-9391-5ddd881b969b') {
    throw 'The dedicated V2 database identity changed.'
}
$read=@'
SELECT json_build_object('authorizationId',a.authorization_id,'tenant',a.tenant_id,'attempt',a.attempt_id,'runtime',a.runtime_id,
  'interaction',a.interaction_id,'agent',f.agent_id,'revision',f.revision,'customerAttemptCount',f.customer_attempt_count,
  'stationDigest',encode(a.station_digest,'hex'),'recipientDigest',encode(a.recipient_digest,'hex'),
  'originalEnqueuedAt',to_char(f.original_enqueued_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
  'recoveredAt',to_char(a.applied_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
  'occurredAt',to_char(f.occurred_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
  'dueAt',to_char(f.due_at,'YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))
FROM v2_voice.callback_333_10_pair_recovery a
JOIN v2_voice.callback_local_no_answer_outcomes f USING (tenant_id,attempt_id,runtime_id,interaction_id,station_digest,recipient_digest,due_at)
WHERE a.applied_at=f.occurred_at AND a.authorization_id='33b167a5-8e52-4348-a04d-4428206ffdd6';
'@
if ($Readback) { $sql="BEGIN READ ONLY; SET LOCAL timezone='UTC'; $read ROLLBACK;" }
else {
    if ((Read-Identity get pod -l app.kubernetes.io/name=voice-switch -o 'jsonpath={.items[*].metadata.uid}') -cne '5080ef24-80e3-4605-8f44-7dd5d5f3a2c0' -or
        (Read-Identity get pod -l app.kubernetes.io/name=platform-tenant -o 'jsonpath={.items[*].metadata.uid}') -cne '43780213-3067-492d-9c20-1c6180477992') {
        throw 'The exact 10 workloads changed.'
    }
    $fix=[IO.File]::ReadAllText((Join-Path $PSScriptRoot '../../internal/voice/callback_local_no_answer_custody.sql'))
    $finish=if ($Apply) { "COMMIT; BEGIN READ ONLY; SET LOCAL timezone='UTC'; $read ROLLBACK;" } else { "$read ROLLBACK;" }
    $sql=[IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Recover-Callback333TenthPair.sql')).Replace('__TRIGGER_FIX__',$fix).Replace('__FINISH__',$finish)
}
$result=@($sql | & kubectl.exe @k exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2)
if ($LASTEXITCODE -or $result.Count -ne 1) { throw 'Pair recovery did not verify. After ambiguous commit use -Readback.' }
$item=$result[0] | ConvertFrom-Json
$item | Add-Member -NotePropertyName mode -NotePropertyValue $(if ($Apply){'applied'} elseif ($Readback){'readback'} else {'rolled-back-preview'})
$item | ConvertTo-Json -Compress
