[CmdletBinding()]
param([switch] $Apply)
$ErrorActionPreference='Stop'
. (Join-Path $PSScriptRoot 'Get-Callback333ColdFailureProof.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')
$pin=Get-Callback333NoAnswerIdentity
$proof=Get-Callback333ColdFailureProof
Assert-Callback333ColdRestart $pin
$k=@('--kubeconfig',(Join-Path $PSScriptRoot '../../bin/projectpoutine-v2/kubeconfig.yaml'),
    '--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2','--request-timeout=15s')
function Read-ColdObject {
    $result=& kubectl.exe @k get @args -o json
    if ($LASTEXITCODE) { throw 'Cannot read cold trial boundary.' }
    $result | ConvertFrom-Json
}
$pods=@((Read-ColdObject pods -l app.kubernetes.io/name=platform-tenant).items)
if ($pods.Count -ne 1 -or $pods[0].metadata.uid -cne $pin.acceptancePlatformPod -or
    $pods[0].metadata.ownerReferences[0].uid -cne $pin.acceptancePlatformReplicaSet -or
    !$pods[0].status.containerStatuses[0].ready -or $pods[0].status.containerStatuses[0].imageID -cne $pin.acceptancePlatformImage -or
    (Read-ColdObject pod postgres-0).metadata.uid -cne $pin.postgresPod -or
    (Read-ColdObject cm voice-route-config).data.generation -cne $pin.binding) { throw 'Cold trial workload mismatch.' }
$finish=if ($Apply) {'COMMIT'} else {'ROLLBACK'}
$scope="(tenant_id,attempt_id,runtime_id)=('$($pin.tenant)','a85d3895-d28f-4a64-b724-d86e7c164b49','$($pin.runtime)')"
# Evaluate all predecessor checks after the drain, inside the same transaction.
$body=@"
BEGIN ISOLATION LEVEL SERIALIZABLE;
SET LOCAL lock_timeout='500ms';
SET LOCAL statement_timeout='8s';
DO `$retire`$
BEGIN
    PERFORM pg_advisory_xact_lock(963634);
    PERFORM pg_advisory_xact_lock(hashtextextended('$($pin.tenant)',963634));
    IF NOT EXISTS (SELECT FROM v2_voice.bindings WHERE generation='$($pin.binding)' AND enabled AND NOT drained)
        OR NOT EXISTS (SELECT FROM v2_voice.callback_333_06_live_commission WHERE scope='333dec1606'
            AND runtime_id='$($pin.runtime)' AND not_after<clock_timestamp()) THEN
        RAISE EXCEPTION 'Expected the original expired commission and binding';
    END IF;
    IF ($proof) THEN RETURN; END IF;
    UPDATE v2_voice.callback_recipient_eligibility_preparations SET enabled=false WHERE $scope AND enabled AND not_after<clock_timestamp();
    IF NOT FOUND THEN RAISE EXCEPTION 'Eligibility changed'; END IF;
    UPDATE v2_voice.callback_custody_preparations SET enabled=false WHERE $scope AND enabled AND not_after<clock_timestamp();
    IF NOT FOUND THEN RAISE EXCEPTION 'Custody changed'; END IF;
    UPDATE v2_voice.callback_station_service_intents SET enabled=false WHERE $scope AND enabled AND claimed_at IS NULL;
    IF NOT FOUND THEN RAISE EXCEPTION 'Intent changed'; END IF;
    UPDATE v2_voice.callback_station_runtimes SET retired_at=statement_timestamp(),drained_at=statement_timestamp()
        WHERE tenant_id='$($pin.tenant)' AND runtime_id='$($pin.runtime)' AND retired_at IS NULL AND drained_at IS NULL;
    IF NOT FOUND OR ($proof) IS NOT TRUE THEN RAISE EXCEPTION 'Retirement proof failed'; END IF;
END;
`$retire`$;
$finish;
"@
$body | & kubectl.exe @k exec -i postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
if ($LASTEXITCODE) { throw 'Cold trial retirement failed.' }
Write-Output "Cold 06 retirement verified ($finish)."
