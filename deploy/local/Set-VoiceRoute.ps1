[CmdletBinding(DefaultParameterSetName = 'Enable')]
param(
    [Parameter(Mandatory, ParameterSetName = 'Enable')]
    [ValidatePattern('^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$')]
    [string] $TenantId,
    [Parameter(Mandatory, ParameterSetName = 'Enable')]
    [ValidatePattern('^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$')]
    [string] $QueueId,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableMedia,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableBrowserMedia,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableHold,
    [Parameter(ParameterSetName = 'Enable')]
    [ValidatePattern('^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$')]
    [string] $TransferAgentId,
    [Parameter(ParameterSetName = 'Enable')]
    [ValidatePattern('^[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$')]
    [string] $TransferQueueId,
    [Parameter(ParameterSetName = 'Enable')]
    [ValidatePattern('^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$')]
    [string] $WorkflowId,
    [Parameter(ParameterSetName = 'Enable')]
    [ValidateRange(1,100)]
    [int] $WorkflowRevision,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableIVR,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableVoicemail,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableCallback,
    [Parameter(ParameterSetName = 'Enable')]
    [switch] $EnableLocalCallbackStation,
    [Parameter(ParameterSetName = 'Enable')]
    [ValidatePattern('\A(?-i:[a-f0-9]{10})\z')]
    [string] $ReplacementScope,
    [Parameter(ParameterSetName = 'Disable')]
    [switch] $RetireThirdScopePredecessor,
    [Parameter(ParameterSetName = 'Disable')]
    [ValidateSet('332dec13bf','332dec13c0','332dec13d1','332dec13e2','332dec13f3','332dec13f4','332dec13f5','332dec13f6','332dec13f7','332dec13f8','332dec13f9','332dec13fa','332dec13fb','332dec13fc','332dec13fd','332dec13fe','332dec13ff')]
    [string] $RetireReplacementPredecessor,
    [Parameter(Mandatory, ParameterSetName = 'Disable')]
    [switch] $Disable
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
. (Join-Path $PSScriptRoot 'CallbackStationThirdRoute.ps1')
$config = Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$hasMedia = $EnableMedia -or $EnableBrowserMedia
if ($EnableHold -and !$hasMedia) { throw 'Agent Hold requires an enabled media route.' }
$transferEnabled = [bool]($TransferAgentId -or $TransferQueueId)
$workflowEnabled = [bool]($WorkflowId -or $WorkflowRevision)
if ($workflowEnabled -and (!$WorkflowId -or !$WorkflowRevision)) {
    throw 'Voice workflow intake requires a workflow ID and an exact published revision.'
}
if ($EnableIVR -and !$workflowEnabled) { throw 'IVR requires an exact published voice workflow.' }
if ($EnableVoicemail -and !$EnableIVR) { throw 'Voicemail requires a pinned local IVR workflow.' }
if ($EnableCallback -and (!$EnableIVR -or $EnableVoicemail)) {
    throw 'Queue callback requires a pinned local IVR workflow on a separate binding from voicemail.'
}
if ($EnableLocalCallbackStation -and (!$EnableCallback -or !$EnableBrowserMedia)) {
    throw 'Local Station offers require callback IVR and Browser media on the same route.'
}
if ($transferEnabled -and (!$TransferAgentId -or !$TransferQueueId -or !$hasMedia -or $TransferQueueId -eq $QueueId)) {
    throw 'Cold transfer requires media, a source Agent and a distinct target queue.'
}

function Invoke-V2Kube {
    & $kubectl --kubeconfig $config --context $context --request-timeout=45s @args
    if ($LASTEXITCODE -ne 0) { throw 'The V2 Kubernetes command failed.' }
}

function Invoke-V2VoiceSql([string] $Sql) {
    $Sql | & $kubectl --kubeconfig $config --context $context -n $namespace --request-timeout=10s `
        exec -i postgres-0 -- psql -XqAt -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1
    if ($LASTEXITCODE -ne 0) { throw 'The V2 voice binding operation failed.' }
}

if (!(Test-Path -LiteralPath $config) -or (Invoke-V2Kube config current-context) -ne $context -or
    (Invoke-V2Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne 'https://127.0.0.1:26472' -or
    (Invoke-V2Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'The dedicated V2 Kubernetes endpoint could not be verified.'
}
foreach ($resource in @('deployment/voice-switch', 'service/voice-ingress', 'secret/voice-ingress-client')) {
    if ((Invoke-V2Kube -n $namespace get $resource -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
        throw "The $resource does not belong to V2."
    }
}
$postgres = Invoke-V2Kube -n $namespace get statefulset postgres -o json | ConvertFrom-Json
$postgresPod = Invoke-V2Kube -n $namespace get pod postgres-0 -o json | ConvertFrom-Json
$postgresOwner = @($postgresPod.metadata.ownerReferences | Where-Object {
    $_.controller -and $_.kind -eq 'StatefulSet' -and $_.uid -eq $postgres.metadata.uid
})
if ($postgres.metadata.namespace -ne $namespace -or $postgres.spec.serviceName -ne 'postgres' -or
    $postgres.spec.template.metadata.labels.'app.kubernetes.io/component' -ne 'foundation-data' -or
    $postgresPod.metadata.labels.'app.kubernetes.io/name' -ne 'postgres' -or $postgresOwner.Count -ne 1) {
    throw 'The PostgreSQL pod does not match the V2 foundation.'
}
$currentJson = Invoke-V2Kube -n $namespace get configmap voice-route-config --ignore-not-found -o json
$current = if ($currentJson) { $currentJson | ConvertFrom-Json } else { $null }
if ($current -and $current.metadata.labels.'projectpoutine.version' -ne 'v2') {
    throw 'The existing voice route configuration does not belong to V2.'
}
$ip = Invoke-V2Kube -n $namespace get service voice-ingress -o 'jsonpath={.spec.clusterIP}'
$address = $null
if (![Net.IPAddress]::TryParse($ip, [ref] $address) -or
    $address.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or [Net.IPAddress]::IsLoopback($address)) {
    throw 'The V2 voice receiver has no valid ClusterIP.'
}
if ($RetireThirdScopePredecessor -and $RetireReplacementPredecessor) {
    throw 'Choose one protected predecessor route.'
}
$retireScope = if ($RetireThirdScopePredecessor) { '332dec13bf' } else { $RetireReplacementPredecessor }
$transition = Get-CallbackStationReplacementTransition $(if ($Disable) { $retireScope } else { $ReplacementScope })
if ($retireScope -and !$transition) { throw 'The exact replacement route transition is unavailable.' }
if ($transition) {
    $configured = [string]$current.data.generation
    if (($retireScope -and $configured -and $configured -cne $transition.binding) -or
        (!$Disable -and (!$EnableLocalCallbackStation -or $TenantId -cin $transition.retiredTenants))) {
        throw 'The protected replacement route has an unrelated binding or tenant.'
    }
    if (!$Disable -and $ReplacementScope -ceq '332dec13fb') {
        $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        if ($TenantId -cne $identity.fifteenthTenant -or $QueueId -cne $identity.fifteenthQueue) {
            throw 'The fifteenth replacement route requires the commissioned tenant and queue.'
        }
    }
    if (!$Disable -and $ReplacementScope -ceq '332dec13fc') {
        $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        if ($TenantId -cne $identity.sixteenthTenant -or $QueueId -cne $identity.sixteenthQueue) {
            throw 'The sixteenth replacement route requires the commissioned tenant and queue.'
        }
    }
    if (!$Disable -and $ReplacementScope -ceq '332dec13fd') {
        $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        if ($TenantId -cne $identity.seventeenthTenant -or $QueueId -cne $identity.seventeenthQueue) {
            throw 'The seventeenth replacement route requires the commissioned tenant and queue.'
        }
    }
    if (!$Disable -and $ReplacementScope -ceq '332dec13fe') {
        $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        if ($TenantId -cne $identity.eighteenthTenant -or $QueueId -cne $identity.eighteenthQueue) {
            throw 'The eighteenth replacement route requires the commissioned tenant and queue.'
        }
    }
    if (!$Disable -and $ReplacementScope -ceq '332dec13ff') {
        $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
        if ($TenantId -cne $identity.nineteenthTenant -or $QueueId -cne $identity.nineteenthQueue) {
            throw 'The nineteenth replacement route requires the commissioned tenant and queue.'
        }
    }
    Assert-CallbackStationThirdRouteConfig $current $ip $configured
    if (!$Disable -and $configured -and (Invoke-V2VoiceSql @"
BEGIN READ ONLY;
SELECT EXISTS(SELECT FROM v2_voice.bindings WHERE enabled AND NOT drained
    AND (generation,tenant_id,queue_id)=('$configured','$TenantId','$QueueId'));
ROLLBACK;
"@) -cne 't') { throw 'The replacement route configuration belongs to another binding.' }
}
function Set-ThirdRouteConfig($Data,[switch] $DryRun) {
    $ops = @(New-CallbackStationThirdRouteCAS $current $Data)
    $patchFile = [IO.Path]::GetTempFileName()
    try {
        [IO.File]::WriteAllText($patchFile,(ConvertTo-Json -InputObject $ops -Depth 12 -Compress))
        $mode = @()
        if ($DryRun) { $mode += '--dry-run=server' }
        Invoke-V2Kube -n $namespace patch configmap voice-route-config --type=json --patch-file $patchFile @mode | Out-Null
    } finally { Remove-Item -LiteralPath $patchFile }
}
$switchStatus = $null
for ($attempt = 0; $attempt -lt 3; $attempt++) {
    $switchStatus = & $kubectl --kubeconfig $config --context $context -n $namespace --request-timeout=10s `
        exec deployment/voice-switch -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    if ($LASTEXITCODE -eq 0) { break }
    if ($attempt -lt 2) { Start-Sleep -Milliseconds 350 }
}
if ($LASTEXITCODE -ne 0) { throw 'The V2 switch channel count could not be read.' }
if (@($switchStatus | Where-Object { $_ -match '^\s*0 total\.\s*$' }).Count -ne 1) {
    throw 'Wait for the V2 test switch to become idle before changing its route.'
}

$generation = $null
if ($Disable) {
    if ($retireScope) {
        if ($configured) { Set-ThirdRouteConfig @{ingressAddress=$ip} -DryRun }
        Invoke-V2VoiceSql (Get-CallbackStationThirdRouteDisableSQL $retireScope) | Out-Null
    } else {
        Invoke-V2VoiceSql @'
BEGIN;
SELECT pg_advisory_xact_lock(7468827104);
SELECT pg_advisory_xact_lock(hashtextextended(tenant_id::text,963634)) FROM v2_voice.bindings WHERE enabled;
UPDATE v2_voice.bindings SET enabled=false, disabled_at=clock_timestamp() WHERE enabled;
COMMIT;
'@ | Out-Null
    }
    $until = [DateTime]::UtcNow.AddSeconds(25)
    do {
        $draining = if ($retireScope) {
            Invoke-V2VoiceSql "SELECT CASE WHEN EXISTS(SELECT FROM v2_voice.bindings WHERE generation='$($transition.binding)' AND NOT enabled AND drained) AND NOT EXISTS(SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained) THEN 0 ELSE 1 END;"
        } else { Invoke-V2VoiceSql 'SELECT count(*) FROM v2_voice.bindings WHERE NOT enabled AND NOT drained;' }
        if ($draining -eq '0') { break }
        Start-Sleep -Milliseconds 250
    } while ([DateTime]::UtcNow -lt $until)
    if ($draining -ne '0') { throw 'The V2 route is disabled and still draining. Retry after tenant platform recovery.' }
} else {
    $switch = Invoke-V2Kube -n $namespace get deployment/voice-switch -o json | ConvertFrom-Json
    $observer = @($switch.spec.template.spec.containers | Where-Object { $_.name -eq 'voice-observer' })
    $fixtureConfig = @($observer.env | Where-Object {
        $_.name -eq 'VOICE_BINDING_GENERATION' -and $_.valueFrom.configMapKeyRef.name -eq 'voice-route-config'
    })
    if ($fixtureConfig.Count -ne 1) { throw 'Install the V2 queue-admission switch and observer before enabling voice intake.' }
    if ($hasMedia -or $workflowEnabled) {
        $platform = Invoke-V2Kube -n $namespace get deployment/platform-tenant -o json | ConvertFrom-Json
        if ($switch.spec.template.metadata.annotations.'projectpoutine.voice-media' -ne 'v2' -or
            $platform.metadata.labels.'projectpoutine.version' -ne 'v2' -or
            $platform.spec.template.metadata.annotations.'projectpoutine.voice-media' -ne 'v2' -or
            $platform.status.observedGeneration -ne $platform.metadata.generation -or
            $platform.status.updatedReplicas -ne $platform.spec.replicas -or
            $platform.status.availableReplicas -ne $platform.spec.replicas -or
            $platform.status.replicas -ne $platform.spec.replicas) {
            throw 'Wait for the V2 Agent media platform and switch to roll out.'
        }
        if ($EnableBrowserMedia -and
            ($switch.spec.template.metadata.annotations.'projectpoutine.browser-media' -ne 'v1' -or
             $platform.spec.template.metadata.annotations.'projectpoutine.browser-media' -ne 'v1' -or
             (Invoke-V2Kube -n $namespace get secret voice-ingress-browser -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2')) {
            throw 'Wait for the V2 browser media platform and switch peer to roll out.'
        }
        if ($transferEnabled -and ($switch.spec.template.metadata.annotations.'projectpoutine.voice-transfer' -ne 'v1' -or
            $platform.spec.template.metadata.annotations.'projectpoutine.voice-transfer' -ne 'v1')) {
            throw 'Wait for the V2 cold transfer platform and observer to roll out.'
        }
        if ($transferEnabled -and $EnableBrowserMedia -and
            ($switch.spec.template.metadata.annotations.'projectpoutine.browser-transfer' -ne 'v1' -or
             $platform.spec.template.metadata.annotations.'projectpoutine.browser-transfer' -ne 'v1')) {
            throw 'Wait for the V2 browser-transfer platform and adapter to roll out.'
        }
        if ($EnableHold -and ($switch.spec.template.metadata.annotations.'projectpoutine.voice-hold' -ne 'v1' -or
            $platform.spec.template.metadata.annotations.'projectpoutine.voice-hold' -ne 'v1')) {
            throw 'Wait for the V2 Hold platform and observer to roll out.'
        }
    }
    if ($workflowEnabled -and $platform.spec.template.metadata.annotations.'projectpoutine.voice-workflow' -ne 'v1') {
        throw 'Wait for the V2 pinned voice workflow platform to roll out.'
    }
    if ($EnableIVR -and ($switch.spec.template.metadata.annotations.'projectpoutine.voice-ivr' -ne 'v1' -or
        $platform.spec.template.metadata.annotations.'projectpoutine.voice-ivr' -ne 'v1')) {
        throw 'Wait for the V2 IVR platform and observer to roll out.'
    }
    if ($EnableVoicemail -and ($switch.spec.template.metadata.annotations.'projectpoutine.voice-voicemail' -ne 'v1' -or
        $platform.spec.template.metadata.annotations.'projectpoutine.voice-voicemail' -ne 'v1')) {
        throw 'Wait for the V2 voicemail capture and private archive to roll out.'
    }
    if ($EnableCallback -and ($switch.spec.template.metadata.annotations.'projectpoutine.voice-callback' -ne 'v1' -or
        $platform.spec.template.metadata.annotations.'projectpoutine.voice-callback' -ne 'v1')) {
        throw 'Wait for the V2 callback workflow platform and observer to roll out.'
    }
    if ($EnableLocalCallbackStation) {
        $profile = @{
            V2_CALLBACK_ENROLLMENT_PROFILE='installed-local'; V2_CALLBACK_ENROLLMENT_PROMOTION_PATHS='true'
            V2_CALLBACK_ENROLLMENT_TENANT=$TenantId.ToLowerInvariant(); V2_CALLBACK_BROWSER_BINDING_PROFILE='installed-local'
            V2_CALLBACK_BROWSER_ACTIVATION_PROFILE='installed-local'; V2_CALLBACK_STATION_ACTIVATION_PROFILE='installed-local'
        }
        $platformContainer = @($platform.spec.template.spec.containers | Where-Object name -CEQ 'platform')
        if ($platformContainer.Count -ne 1 -or $platformContainer[0].envFrom) { throw 'Expected one local Station Platform container.' }
        foreach ($name in $profile.Keys) {
            $settings = @($platformContainer[0].env | Where-Object name -CEQ $name)
            if ($settings.Count -ne 1 -or $settings[0].valueFrom -or $settings[0].value -cne $profile[$name]) {
                throw "Local Station requires the installed callback profile for the exact tenant at $name."
            }
        }
        if ([string]$platform.spec.template.metadata.annotations.'projectpoutine.station-replacement' -cne [string]$ReplacementScope) {
            throw 'Voice route does not match the verified V2 replacement scope.'
        }
        $launcherArgs = if ($ReplacementScope) { @{ReplacementScope=$ReplacementScope;TenantId=$TenantId.ToLowerInvariant()} } else { @{} }
        & (Join-Path $PSScriptRoot 'Install-CallbackStationLauncher.ps1') -Readback @launcherArgs | Out-Null
    }
    foreach ($component in @('history-relay', 'history-projector')) {
        $history = Invoke-V2Kube -n $namespace get "deployment/$component" -o json | ConvertFrom-Json
        $supported = if ($EnableCallback) { @('v5') } elseif ($transferEnabled) { @('v4','v5') }
            elseif ($hasMedia) { @('v3','v4','v5') } else { @('v1','v2','v3','v4','v5') }
        if ($history.metadata.labels.'projectpoutine.version' -ne 'v2' -or
            $history.spec.template.metadata.annotations.'projectpoutine.voice-events' -notin $supported -or
            $history.status.observedGeneration -ne $history.metadata.generation -or
            $history.status.updatedReplicas -ne $history.spec.replicas -or
            $history.status.availableReplicas -ne $history.spec.replicas -or
            $history.status.replicas -ne $history.spec.replicas) {
            throw "Wait for the compatible V2 $component to roll out before enabling voice intake."
        }
    }
    $routeSql = @'
BEGIN;
SELECT pg_advisory_xact_lock(7468827104);
SELECT pg_advisory_xact_lock(hashtextextended('V2_TENANT_ID'::uuid::text,963634)) WHERE V2_LOCAL_STATION;
DO $route$
BEGIN
    IF V2_LOCAL_STATION AND (
        current_database()<>'poutine_v2' OR SESSION_USER<>'v2_bootstrap' OR current_user<>'v2_bootstrap'
        OR (SELECT system_identifier FROM pg_control_system())<>7714077369538420775
        OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384
        OR to_regprocedure('v2_voice.stage_local_callback_station_operator_plan(jsonb)') IS NULL
        OR NOT V2_BROWSER_ENABLED OR NOT V2_CB_ENABLED OR NOT V2_IVR_ENABLED
        OR EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE tenant_id='V2_TENANT_ID'::uuid)
        OR EXISTS (SELECT FROM v2_voice.callback_browser_link_epochs WHERE tenant_id='V2_TENANT_ID'::uuid
                   AND (epoch<>0 OR control_role_oid<>'v2_callback_browser_link_control'::regrole::oid))) THEN
        RAISE EXCEPTION 'Local Station requires its original unclaimed tenant and installed operator catalog';
    END IF;
    IF EXISTS (SELECT FROM v2_voice.bindings WHERE NOT enabled AND NOT drained) THEN
        RAISE EXCEPTION 'The previous local voice route is still draining';
    END IF;
    IF EXISTS (SELECT FROM v2_voice.bindings b LEFT JOIN v2_voice.workflow_bindings p ON p.binding=b.generation
        WHERE b.enabled AND (b.tenant_id <> 'V2_TENANT_ID'::uuid OR b.queue_id <> 'V2_QUEUE_ID'::uuid
            OR b.media_enabled <> V2_MEDIA_ENABLED OR b.browser_enabled <> V2_BROWSER_ENABLED OR b.hold_enabled <> V2_HOLD_ENABLED
            OR b.local_callback_offers <> V2_LOCAL_STATION OR b.local_callback_reservations <> V2_LOCAL_STATION
            OR b.transfer_agent_id IS DISTINCT FROM V2_XFER_AGENT OR b.transfer_queue_id IS DISTINCT FROM V2_XFER_QUEUE
            OR p.workflow_id IS DISTINCT FROM V2_WORKFLOW_ID OR p.revision IS DISTINCT FROM V2_WORKFLOW_REVISION
            OR coalesce(p.effects_enabled,false) <> V2_IVR_ENABLED OR coalesce(p.voicemail_enabled,false) <> V2_VM_ENABLED
            OR coalesce(p.callback_enabled,false) <> V2_CB_ENABLED)) THEN
        RAISE EXCEPTION 'Disable and drain the active voice route before rebinding';
    END IF;
    IF V2_XFER_AGENT IS NOT NULL AND (NOT EXISTS (SELECT FROM v2_routing.queue_members qm
        JOIN v2_identity.users u ON u.tenant_id=qm.tenant_id AND u.id=qm.agent_id
        WHERE qm.tenant_id='V2_TENANT_ID'::uuid AND qm.queue_id='V2_QUEUE_ID'::uuid AND qm.agent_id=V2_XFER_AGENT
          AND u.active AND u.role='agent') OR NOT EXISTS (SELECT FROM v2_routing.queues q
        WHERE q.tenant_id='V2_TENANT_ID'::uuid AND q.id=V2_XFER_QUEUE)) THEN
        RAISE EXCEPTION 'The transfer grant requires an active source member and a target in the same tenant';
    END IF;
    INSERT INTO v2_voice.bindings (generation,tenant_id,queue_id,enabled,media_enabled,browser_enabled,hold_enabled,transfer_agent_id,
        transfer_queue_id,local_callback_offers,local_callback_reservations)
        SELECT gen_random_uuid(),'V2_TENANT_ID'::uuid,'V2_QUEUE_ID'::uuid,true,V2_MEDIA_ENABLED,V2_BROWSER_ENABLED,V2_HOLD_ENABLED,
               V2_XFER_AGENT,V2_XFER_QUEUE,V2_LOCAL_STATION,V2_LOCAL_STATION
        WHERE NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled);
    IF V2_WORKFLOW_ID IS NOT NULL THEN
        INSERT INTO v2_voice.workflow_bindings (tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,voicemail_enabled,callback_enabled)
        SELECT b.tenant_id,b.generation,b.queue_id,r.workflow_id,r.number,r.digest,r.snapshot,V2_IVR_ENABLED,V2_VM_ENABLED,V2_CB_ENABLED
        FROM v2_voice.bindings b
        JOIN v2_workflow.workflows w ON w.tenant_id=b.tenant_id AND w.id=V2_WORKFLOW_ID
        JOIN v2_workflow.publications p ON p.tenant_id=w.tenant_id AND p.workflow_id=w.id AND p.number=V2_WORKFLOW_REVISION
        JOIN v2_workflow.revisions r ON r.tenant_id=p.tenant_id AND r.workflow_id=p.workflow_id AND r.number=p.number
        WHERE b.enabled AND w.channel='voice' AND w.role='standard'
          AND NOT EXISTS (SELECT FROM jsonb_array_elements(convert_from(r.snapshot,'UTF8')::jsonb->'nodes') n
            WHERE n->>'kind' IN ('enqueue','voicemail','callback') AND n->'config'->>'queueId' IS DISTINCT FROM b.queue_id::text)
          AND (V2_IVR_ENABLED OR NOT EXISTS (SELECT FROM jsonb_array_elements(convert_from(r.snapshot,'UTF8')::jsonb->'nodes') n
            WHERE n->>'kind' IN ('audio','menu','musicOnHold','voicemail','callback')))
          AND (V2_VM_ENABLED OR NOT EXISTS (SELECT FROM jsonb_array_elements(convert_from(r.snapshot,'UTF8')::jsonb->'nodes') n
            WHERE n->>'kind'='voicemail'))
          AND (V2_CB_ENABLED = EXISTS (SELECT FROM jsonb_array_elements(convert_from(r.snapshot,'UTF8')::jsonb->'nodes') n
            WHERE n->>'kind'='callback'))
        ON CONFLICT (binding) DO NOTHING;
        IF NOT EXISTS (SELECT FROM v2_voice.bindings b JOIN v2_voice.workflow_bindings p ON p.binding=b.generation
            WHERE b.enabled AND p.workflow_id=V2_WORKFLOW_ID AND p.revision=V2_WORKFLOW_REVISION) THEN
            RAISE EXCEPTION 'Use a published standard voice workflow matching this tenant, authorized queue and enabled voice effects';
        END IF;
    END IF;
    IF V2_LOCAL_STATION THEN
        INSERT INTO v2_voice.callback_browser_link_epochs (tenant_id,epoch)
        VALUES ('V2_TENANT_ID'::uuid,0) ON CONFLICT (tenant_id) DO NOTHING;
        IF NOT EXISTS (SELECT FROM v2_voice.callback_browser_link_epochs WHERE tenant_id='V2_TENANT_ID'::uuid
                       AND epoch=0 AND control_role_oid='v2_callback_browser_link_control'::regrole::oid) THEN
            RAISE EXCEPTION 'Local Station route did not retain its original Browser control epoch';
        END IF;
    END IF;
END
$route$;
SELECT generation FROM v2_voice.bindings WHERE enabled;
COMMIT;
'@
    $mediaSql = if ($hasMedia) { 'true' } else { 'false' }
    $browserSql = if ($EnableBrowserMedia) { 'true' } else { 'false' }
    $holdSql = if ($EnableHold) { 'true' } else { 'false' }
    $transferAgentSql = if ($transferEnabled) { "'$TransferAgentId'::uuid" } else { 'NULL::uuid' }
    $transferQueueSql = if ($transferEnabled) { "'$TransferQueueId'::uuid" } else { 'NULL::uuid' }
    $workflowIdSql = if ($workflowEnabled) { "'$WorkflowId'::uuid" } else { 'NULL::uuid' }
    $workflowRevisionSql = if ($workflowEnabled) { "${WorkflowRevision}::bigint" } else { 'NULL::bigint' }
    $ivrSql = if ($EnableIVR) { 'true' } else { 'false' }
    $voicemailSql = if ($EnableVoicemail) { 'true' } else { 'false' }
    $callbackSql = if ($EnableCallback) { 'true' } else { 'false' }
    $localStationSql = if ($EnableLocalCallbackStation) { 'true' } else { 'false' }
    $generation = Invoke-V2VoiceSql ($routeSql.Replace('V2_TENANT_ID', $TenantId).Replace('V2_QUEUE_ID', $QueueId).
        Replace('V2_MEDIA_ENABLED', $mediaSql).Replace('V2_BROWSER_ENABLED', $browserSql).Replace('V2_HOLD_ENABLED', $holdSql).
        Replace('V2_XFER_AGENT', $transferAgentSql).Replace('V2_XFER_QUEUE', $transferQueueSql).
        Replace('V2_WORKFLOW_ID', $workflowIdSql).Replace('V2_WORKFLOW_REVISION', $workflowRevisionSql).Replace('V2_IVR_ENABLED', $ivrSql).
        Replace('V2_VM_ENABLED', $voicemailSql).Replace('V2_CB_ENABLED', $callbackSql).Replace('V2_LOCAL_STATION', $localStationSql)) |
        Where-Object { $_ -match '^[0-9a-f-]{36}$' }
    if (@($generation).Count -ne 1) { throw 'The voice route generation could not be resolved.' }
}

$mediaConfig = if ($generation -and $hasMedia) { 'true' } else { $null }
$browserConfig = if ($generation -and $EnableBrowserMedia) { 'true' } else { $null }
if ($current.data.generation -ne $generation -or $current.data.ingressAddress -ne $ip -or
    $current.data.mediaEnabled -ne $mediaConfig -or $current.data.browserEnabled -ne $browserConfig) {
    # Keep the private destination available so a disabled edge can drain older receipts.
    $data = @{ ingressAddress = $ip }
    if ($generation) { $data.generation = [string] $generation }
    if ($mediaConfig) { $data.mediaEnabled = $mediaConfig }
    if ($browserConfig) { $data.browserEnabled = $browserConfig }
    if ($transition) {
        Set-ThirdRouteConfig $data -DryRun
        Set-ThirdRouteConfig $data
    } else {
        @{
            apiVersion = 'v1'; kind = 'ConfigMap'; data = $data
            metadata = @{
                name = 'voice-route-config'; namespace = $namespace; labels = @{ 'projectpoutine.version' = 'v2' }
            }
        } | ConvertTo-Json -Compress -Depth 6 |
            & $kubectl --kubeconfig $config --context $context -n $namespace apply -f -
        if ($LASTEXITCODE -ne 0) { throw 'The V2 route config was not applied. Rerun the same operation to reconcile it.' }
    }
}
Invoke-V2Kube -n $namespace rollout restart deployment/voice-switch
Invoke-V2Kube -n $namespace rollout status deployment/voice-switch --timeout=40s
if ($generation) { Write-Output "V2 local voice route enabled. Generation $generation." }
else { Write-Output 'V2 local voice route disabled and drained.' }
