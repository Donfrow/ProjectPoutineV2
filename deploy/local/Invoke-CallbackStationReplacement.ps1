[CmdletBinding()]
param([switch] $Install)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$kubeScope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,
    '-n',$namespace,'--request-timeout=25s')
$replacement = '332dec13ae'
$tenant = 'bbbf2e8f-fdf9-452b-9be5-f7c761376812'
$queue = '8a83c5ea-8159-460d-9e16-953b8ad9182b'
$workflow = '993bc68b-b70e-4b28-a327-ef930999bf69'
$original = 'f5bbc6f9-e004-477e-8953-0788632f00cc'
$oldBinding = 'ca991572-791d-441f-a713-48c1edf8b8a2'
$platformPin = 'sha256:4ef6343beb6e2d59b2370c6da97c425a8dc956f3b89388b22ea275a8dde7778c'

function Kube {
    & $kubectl @kubeScope @args
    if ($LASTEXITCODE -ne 0) { throw 'Exact local V2 Station transition command failed.' }
}
function Catalog([string] $Query) {
    if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne 'e2a52b82-dee8-4499-8cd1-2c998b459b7d') {
        throw 'Original local PostgreSQL Pod identity changed.'
    }
    Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c "BEGIN READ ONLY; $Query ROLLBACK;"
}
function Read-Platform {
    $d = Kube get deployment platform-tenant -o json | ConvertFrom-Json
    if ($d.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or $d.status.readyReplicas -ne 1 -or
        $d.status.observedGeneration -ne $d.metadata.generation -or $d.spec.template.spec.containers.Count -ne 1 -or
        $d.spec.template.spec.containers[0].image -cne "docker.io/projectpoutine-v2/platform@$platformPin") {
        throw 'The exact installed tenant Platform is unavailable.'
    }
    $settings = @{}
    foreach ($value in $d.spec.template.spec.containers[0].env) {
        if ($settings.ContainsKey($value.name)) { throw 'Duplicate installed Platform environment binding.' }
        $settings[$value.name]=$value
    }
    $owner = $settings['V2_CALLBACK_ENROLLMENT_TENANT'].value
    $marker = [string]$d.spec.template.metadata.annotations.'projectpoutine.station-replacement'
    if (($owner -ceq $original -and $marker) -or ($owner -cne $original -and $marker -cne $replacement) -or
        ($owner -and $owner -cnotin @($original,$tenant))) { throw 'An unrelated Platform tenant or handoff is active.' }
    [pscustomobject]@{owner=$owner;bootstrap=$settings['V2_CALLBACK_ENROLLMENT_DB'].valueFrom.secretKeyRef.name;
        delivery=$settings['V2_CALLBACK_PHYSICAL_DELIVERY_NATIVE_DB'].valueFrom.secretKeyRef.name}
}
function Read-RetiredEvidence {
    $state = Catalog @"
SELECT concat_ws('|',
    (SELECT count(*) FROM v2_voice.callback_local_station_operator_plans WHERE tenant_id='$original'),
    (SELECT count(*) FROM v2_voice.callback_enrollment_qa_receipts WHERE tenant_id='$original'),
    (SELECT count(*) FROM v2_voice.callback_reservations WHERE tenant_id='$original' AND state='expired'),
    (SELECT count(*) FROM v2_voice.callback_enrollment_qa_authority WHERE enabled),
    (SELECT count(*) FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected')),
    (SELECT count(*) FROM v2_voice.callback_station_claims WHERE settled_at IS NULL),
    (SELECT count(*) FROM v2_voice.calls WHERE state<>'closed'));
"@
    if ($state -cne '1|1|1|0|0|0|0') { throw 'The retired acceptance or current idle state changed.' }
}
function Read-Binding {
    $config = Kube get configmap voice-route-config -o json | ConvertFrom-Json
    $generation = [string]$config.data.generation
    if (!$generation) { return '' }
    if ($generation -cnotmatch '^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$') { throw 'Voice binding generation is invalid.' }
    if ($generation -ceq $oldBinding) { return $generation }
    $current = Catalog @"
SELECT b.generation FROM v2_voice.bindings b JOIN v2_voice.workflow_bindings w
    ON (w.tenant_id,w.binding,w.queue_id)=(b.tenant_id,b.generation,b.queue_id)
    WHERE b.enabled AND NOT b.drained AND b.local_callback_reservations AND b.local_callback_offers
      AND (b.tenant_id,b.queue_id,b.generation,w.workflow_id,w.revision)=('$tenant','$queue','$generation','$workflow',1);
"@
    if ($current -cne $generation) { throw 'An unrelated Voice route is active.' }
    $generation
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get secret "callback332-acceptance-login-$replacement" -o 'jsonpath={.metadata.uid}|{.immutable}') -cne
        'fa5c1429-3087-400b-a844-5b7fe1c9b884|true') { throw 'Expected the locally commissioned replacement identity.' }
$launcherArgs = @{ReplacementScope=$replacement;TenantId=$tenant;ExpectedLauncherUID='311dc9e3-526c-4ad1-965a-38005342a0b5'}
$null = & (Join-Path $PSScriptRoot 'Install-CallbackStationLauncher.ps1') -Readback @launcherArgs
Read-RetiredEvidence
$platform = Read-Platform
$binding = Read-Binding
if (!$Install) {
    if ($platform.owner -cne $tenant) {
        & (Join-Path $PSScriptRoot 'Set-CallbackStationPlatformStandby.ps1') -ReplacementScope $replacement
        Write-Output 'Verified the original profile, its expired evidence, and the distinct replacement launcher.'
    } elseif ($platform.bootstrap -cmatch '^callback-station-bootstrap-[a-f0-9]{10}$' -and
        $platform.delivery -cmatch '^callback-station-delivery-[a-f0-9]{10}$' -and $binding -and $binding -cne $oldBinding) {
        $rekeyOptions = @{TenantId=$tenant;QueueId=$queue;BindingGeneration=$binding;
            BootstrapCredentialScope=$platform.bootstrap;DeliveryCredentialScope=$platform.delivery}
        & (Join-Path $PSScriptRoot 'Install-CallbackStationPhysicalWorkerRekey.ps1') @rekeyOptions
    } else {
        Write-Output 'The exact replacement bootstrap is present. The route and delivery qualification are pending.'
    }
    return
}

if ($platform.owner -ceq $original) {
    if ($binding -and $binding -cne $oldBinding) { throw 'The old tenant is still installed on an unrelated route.' }
    if ($binding) { & (Join-Path $PSScriptRoot 'Set-VoiceRoute.ps1') -Disable }
    $binding = Read-Binding
}
if ($platform.owner -ceq $original -or !$platform.owner) {
    if ($binding) { throw 'The original route is still selected during the Platform standby phase.' }
    & (Join-Path $PSScriptRoot 'Set-CallbackStationPlatformStandby.ps1') -ReplacementScope $replacement -Apply
    $platform = Read-Platform
}
$profileOptions = @{TenantId=$tenant;PlatformDigest=$platformPin;ReplacementScope=$replacement}
if (!$platform.owner) {
    if ($binding) { throw 'The unprofiled standby still has an enabled route.' }
    $null = & (Join-Path $PSScriptRoot 'Install-CallbackStationBootstrapProfile.ps1') @profileOptions
    $platform = Read-Platform
}
if ($platform.owner -cne $tenant -or $platform.bootstrap -cnotmatch '^callback-station-bootstrap-[a-f0-9]{10}$') {
    throw 'The replacement bootstrap profile is not Ready.'
}
if (!$binding) {
    $routeOptions = @{TenantId=$tenant;QueueId=$queue;ReplacementScope=$replacement;EnableBrowserMedia=$true;
        WorkflowId=$workflow;WorkflowRevision=1;EnableIVR=$true;EnableCallback=$true;EnableLocalCallbackStation=$true}
    & (Join-Path $PSScriptRoot 'Set-VoiceRoute.ps1') @routeOptions
    $binding = Read-Binding
}
if (!$binding -or $binding -ceq $oldBinding) { throw 'The replacement route was not selected.' }
if (!$platform.delivery) {
    $null = & (Join-Path $PSScriptRoot 'Install-CallbackStationBootstrapProfile.ps1') -DeliveryBinding $binding @profileOptions
    $platform = Read-Platform
}
if ($platform.delivery -cnotmatch '^callback-station-delivery-[a-f0-9]{10}$') { throw 'The replacement delivery profile is not Ready.' }
Read-RetiredEvidence
$rekeyOptions = @{TenantId=$tenant;QueueId=$queue;BindingGeneration=$binding;
    BootstrapCredentialScope=$platform.bootstrap;DeliveryCredentialScope=$platform.delivery}
& (Join-Path $PSScriptRoot 'Install-CallbackStationPhysicalWorkerRekey.ps1') @rekeyOptions
