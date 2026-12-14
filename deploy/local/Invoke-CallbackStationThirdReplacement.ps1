[CmdletBinding()]
param(
    [ValidatePattern('\A(?-i:[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $TenantId,
    [ValidatePattern('\A(?-i:[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $QueueId,
    [ValidatePattern('\A(?-i:[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $WorkflowId,
    [ValidatePattern('\A(?-i:[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $CredentialSecretUID,
    [ValidatePattern('\A(?-i:[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12})\z')][string] $LauncherUID,
    [ValidateSet('332dec13bf','332dec13c0','332dec13d1','332dec13e2','332dec13f3','332dec13f4','332dec13f5','332dec13f6','332dec13f7','332dec13f8','332dec13f9','332dec13fa','332dec13fb','332dec13fc','332dec13fd','332dec13fe','332dec13ff')][string] $ReplacementScope = '332dec13bf',
    [switch] $InstallPlatform
)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'CallbackStationThirdRoute.ps1')
. (Join-Path $PSScriptRoot 'CallbackStationPlatformStandby.ps1')
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$kubeScope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context',$context,
    '-n',$namespace,'--request-timeout=25s')
$replacement = $ReplacementScope
$transition = Get-CallbackStationReplacementTransition $replacement
if (!$transition) { throw 'The exact replacement scope was not commissioned.' }
$predecessorImage = 'docker.io/projectpoutine-v2/platform@sha256:4ef6343beb6e2d59b2370c6da97c425a8dc956f3b89388b22ea275a8dde7778c'
if ($replacement -cin @('332dec13f3','332dec13f4','332dec13f5','332dec13f6','332dec13f7','332dec13f8','332dec13f9','332dec13fa','332dec13fb','332dec13fc','332dec13fd','332dec13fe','332dec13ff')) {
    $predecessorImage = Get-CallbackStationDiagnosticPlatformImage $transition.priorScope
}
$diagnosticImage = Get-CallbackStationDiagnosticPlatformImage $replacement
$profileImage = if ($diagnosticImage) { $diagnosticImage } else { $predecessorImage }
$platformPin = ($profileImage -split '@',2)[1]
$targetFields = @($TenantId,$QueueId,$WorkflowId,$CredentialSecretUID,$LauncherUID | Where-Object { $_ })
if ($targetFields.Count -notin @(0,5) -or ($InstallPlatform -and $targetFields.Count -ne 5) -or
    $TenantId -cin $transition.retiredTenants) {
    throw 'Provide all five approved fresh object IDs together for the replacement Platform installation.'
}
if ($replacement -ceq '332dec13fb' -and $targetFields.Count) {
    $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
    if ($TenantId -cne $identity.fifteenthTenant -or $QueueId -cne $identity.fifteenthQueue) {
        throw 'The fifteenth replacement Platform requires the commissioned tenant and queue.'
    }
}
if ($replacement -ceq '332dec13fc' -and $targetFields.Count) {
    $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
    if ($TenantId -cne $identity.sixteenthTenant -or $QueueId -cne $identity.sixteenthQueue) {
        throw 'The sixteenth replacement Platform requires the commissioned tenant and queue.'
    }
}
if ($replacement -ceq '332dec13fd' -and $targetFields.Count) {
    $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
    if ($TenantId -cne $identity.seventeenthTenant -or $QueueId -cne $identity.seventeenthQueue) {
        throw 'The seventeenth replacement Platform requires the commissioned tenant and queue.'
    }
}
if ($replacement -ceq '332dec13fe' -and $targetFields.Count) {
    $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
    if ($TenantId -cne $identity.eighteenthTenant -or $QueueId -cne $identity.eighteenthQueue) {
        throw 'The eighteenth replacement Platform requires the commissioned tenant and queue.'
    }
}
if ($replacement -ceq '332dec13ff' -and $targetFields.Count) {
    $identity = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'CallbackStationDiagnosticImages.json') -Raw | ConvertFrom-Json
    if ($TenantId -cne $identity.nineteenthTenant -or $QueueId -cne $identity.nineteenthQueue) {
        throw 'The nineteenth replacement Platform requires the commissioned tenant and queue.'
    }
}

function Kube {
    & $kubectl @kubeScope @args
    if ($LASTEXITCODE -ne 0) { throw 'Replacement scope V2 Kubernetes readback failed.' }
}
function Catalog([string] $Query) {
    if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne 'e2a52b82-dee8-4499-8cd1-2c998b459b7d') {
        throw 'The original V2 PostgreSQL Pod changed.'
    }
    "BEGIN READ ONLY;`n$Query`nROLLBACK;" | & $kubectl @kubeScope exec -i postgres-0 '--' psql `
        -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2
    if ($LASTEXITCODE -ne 0) { throw 'The exact replacement catalog check failed.' }
}
function Assert-RetiredEvidence {
    $proof = @($transition.historyFiles | ForEach-Object { [IO.File]::ReadAllText((Join-Path $PSScriptRoot $_)) }) -join [Environment]::NewLine
    $expected = (@('t') * $transition.historyFiles.Count) -join '|'
    if (((Catalog $proof) -join '|') -cne $expected) { throw 'The exact retired Station histories or idle V2 state changed.' }
}
function Read-Platform {
    $d = Kube get deployment platform-tenant -o json | ConvertFrom-Json
    if ($d.metadata.uid -cne '53183434-8527-418d-b7d5-0410d96e5c8b' -or $d.status.readyReplicas -ne 1 -or
        $d.status.observedGeneration -ne $d.metadata.generation -or $d.spec.template.spec.containers.Count -ne 1) {
        throw 'The exact installed V2 Platform is unavailable.'
    }
    $settings = @{}
    foreach ($value in $d.spec.template.spec.containers[0].env) {
        if ($settings.ContainsKey($value.name)) { throw 'Duplicate V2 Platform environment setting.' }
        $settings[$value.name]=$value
    }
    $owner = [string]$settings['V2_CALLBACK_ENROLLMENT_TENANT'].value
    $marker = [string]$d.spec.template.metadata.annotations.'projectpoutine.station-replacement'
    $image = $d.spec.template.spec.containers[0].image
    if (($owner -ceq $transition.tenant -and $marker -cne $transition.priorScope) -or
        ($owner -cne $transition.tenant -and $marker -cne $replacement) -or
        ($owner -and $owner -cnotin @($transition.tenant,$TenantId)) -or
        ($owner -ceq $transition.tenant -and $image -cne $predecessorImage) -or
        ($owner -and $owner -cne $transition.tenant -and $image -cne $profileImage) -or
        (!$owner -and $image -cnotin @($predecessorImage,$profileImage))) {
        throw 'The V2 Platform tenant or replacement annotation left the approved transition.'
    }
    [pscustomobject]@{owner=$owner;image=$image;deployment=$d;bootstrap=[string]$settings['V2_CALLBACK_ENROLLMENT_DB'].valueFrom.secretKeyRef.name;
        delivery=[string]$settings['V2_CALLBACK_PHYSICAL_DELIVERY_NATIVE_DB'].valueFrom.secretKeyRef.name}
}
function Assert-FreshIdentity {
    $name = "callback332-acceptance-login-$replacement"
    $values = (Kube get secret $name -o 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.deletionTimestamp}|{.metadata.labels.projectpoutine\.callback-replacement}|{.data.tenantSlug}') -split '\|'
    if ($values.Count -ne 5 -or ($values[0..3] -join '|') -cne "$CredentialSecretUID|true||$replacement") {
        throw 'The approved immutable replacement login Secret changed.'
    }
    $slug = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($values[4]))
    if ($slug -cnotmatch "\Acallback332-$replacement[a-f0-9]{10}\z") { throw 'Invalid replacement synthetic tenant slug.' }
    if ((Catalog @"
SELECT EXISTS (SELECT FROM v2_identity.tenants t JOIN v2_routing.queues q ON q.tenant_id=t.id
    JOIN v2_workflow.workflows w ON w.tenant_id=t.id
    JOIN v2_workflow.publications p ON (p.tenant_id,p.workflow_id)=(w.tenant_id,w.id)
    JOIN v2_workflow.revisions r ON (r.tenant_id,r.workflow_id,r.number)=(p.tenant_id,p.workflow_id,p.number)
    WHERE (t.id,t.slug,q.id,w.id,p.number)=('$TenantId','$slug','$QueueId','$WorkflowId',1)
      AND w.channel='voice' AND w.role='standard'
      AND EXISTS (SELECT FROM jsonb_array_elements(convert_from(r.snapshot,'UTF8')::jsonb->'nodes') n
          WHERE n->>'kind'='callback' AND n->'config'->>'queueId'=q.id::text))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_operator_plans WHERE tenant_id='$TenantId')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE tenant_id='$TenantId');
"@) -cne 't') { throw 'The replacement tenant, queue, or published callback workflow differs from the approved identity.' }
    $launcher = @{ReplacementScope=$replacement;TenantId=$TenantId;ExpectedLauncherUID=$LauncherUID}
    $null = & (Join-Path $PSScriptRoot 'Install-CallbackStationLauncher.ps1') -Readback @launcher
}
function Read-Binding {
    $map = Kube get configmap voice-route-config -o json | ConvertFrom-Json
    $address = Kube get service voice-ingress -o 'jsonpath={.spec.clusterIP}'
    $generation = [string]$map.data.generation
    Assert-CallbackStationThirdRouteConfig $map $address $generation
    if (!$generation -or $generation -ceq $transition.binding) { return $generation }
    if (!$TenantId -or (Catalog @"
SELECT b.generation FROM v2_voice.bindings b JOIN v2_voice.workflow_bindings w USING (tenant_id,queue_id)
    WHERE b.enabled AND NOT b.drained AND b.local_callback_reservations AND b.local_callback_offers
      AND (b.tenant_id,b.queue_id,b.generation,w.binding,w.workflow_id,w.revision)=
          ('$TenantId','$QueueId','$generation','$generation','$WorkflowId',1);
"@) -cne $generation) { throw 'An unrelated V2 route is selected.' }
    $generation
}

function Assert-DiagnosticStandbySealed {
    Assert-RetiredEvidence
    $roles = (Get-CallbackStationReceiverRoleScope).Values | ForEach-Object { "'$_'" }
    $roleSQL = $roles -join ','
    if ((Catalog @"
SELECT NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
   AND (SELECT count(*) FROM pg_authid WHERE rolname IN ($roleSQL) AND NOT rolcanlogin AND rolpassword IS NULL
       AND NOT (rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
       AND NOT EXISTS (SELECT FROM pg_auth_members m WHERE pg_authid.oid IN (m.roleid,m.member)))=12
   AND NOT EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ($roleSQL));
"@) -cne 't' -or (Read-Binding)) { throw 'The Platform image swap requires the drained route and twelve sealed receiver roles.' }
    $native = @(Kube exec deployment/voice-switch -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch)
    if (@($native | Where-Object { $_ -cmatch '^\s*0 total\.\s*$' }).Count -ne 1) { throw 'The Platform image swap requires zero native channels.' }
}

function Read-DiagnosticStandbyPod([string] $Image) {
    $end = [DateTime]::UtcNow.AddSeconds(38)
    do {
        $pods = @((Kube get pod -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json).items)
        if ($pods.Count -eq 1 -and !$pods[0].metadata.deletionTimestamp) { break }
        Start-Sleep -Milliseconds 400
    } while ([DateTime]::UtcNow -lt $end)
    if ($pods.Count -ne 1 -or $pods[0].metadata.deletionTimestamp -or
        $pods[0].spec.nodeName -cne "$context-server-0" -or $pods[0].metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $pods[0].metadata.annotations.'projectpoutine.station-replacement' -cne $replacement -or
        $pods[0].status.containerStatuses.Count -ne 1 -or !$pods[0].status.containerStatuses[0].ready -or
        $pods[0].status.containerStatuses[0].imageID -cne $Image) { throw 'Expected the exact Ready Platform standby pod and image.' }
    $owners = @($pods[0].metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    if ($owners.Count -ne 1) { throw 'Expected the controlled Platform standby pod.' }
    $set = Kube get replicaset $owners[0].name -o json | ConvertFrom-Json
    if ($set.metadata.uid -cne $owners[0].uid -or
        @($set.metadata.ownerReferences | Where-Object { $_.controller -and $_.uid -ceq '53183434-8527-418d-b7d5-0410d96e5c8b' }).Count -ne 1) {
        throw 'The Platform standby pod left the original Deployment controller.'
    }
    $pods[0].metadata.uid
}

function Switch-DiagnosticStandby($Platform,[switch] $ReadbackOnly) {
    $backup = Get-Item -LiteralPath (Join-Path $root ".cache/platform-station-replacement-$replacement.json") -Force
    if ($backup.PSIsContainer -or ($backup.Attributes -band [IO.FileAttributes]::ReparsePoint) -or $backup.Length -gt 100000) {
        throw 'The original template backup is unavailable.'
    }
    $original = [IO.File]::ReadAllText($backup.FullName) | ConvertFrom-Json
    $standby = New-CallbackStationDiagnosticStandby $original $replacement
    Assert-DiagnosticStandbySealed
    if ($Platform.image -cne $diagnosticImage) {
        if ($ReadbackOnly) { throw 'The diagnostic standby is not installed.' }
        $podBefore = Read-DiagnosticStandbyPod $predecessorImage
        $patch = Join-Path $root ('.cache/platform-station-image-cas-' + [Guid]::NewGuid().ToString('N') + '.json')
        try {
            $operations = @(New-CallbackStationDiagnosticPlatformPatch $Platform.deployment $original $replacement)
            [IO.File]::WriteAllText($patch,(ConvertTo-Json -InputObject $operations -Depth 65 -Compress))
            Kube patch deployment/platform-tenant --type=json --patch-file $patch --dry-run=server | Out-Null
            Assert-DiagnosticStandbySealed
            Kube patch deployment/platform-tenant --type=json --patch-file $patch | Out-Null
        } finally {
            if (Test-Path -LiteralPath $patch) { Remove-Item -LiteralPath $patch }
        }
        Kube rollout status deployment/platform-tenant --timeout=75s | Out-Null
        $Platform = Read-Platform
    }
    $readyPod = Read-DiagnosticStandbyPod $diagnosticImage
    if ($Platform.owner -or $Platform.image -cne $diagnosticImage -or
        (Get-CallbackStationStandbyTemplateSHA $Platform.deployment.spec.template) -cne (Get-CallbackStationStandbyTemplateSHA $standby) -or
        ($podBefore -and $readyPod -ceq $podBefore)) {
        throw 'The exact unprofiled diagnostic template was not admitted on a replacement pod.'
    }
    Assert-DiagnosticStandbySealed
    $Platform
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated localhost V2 Kubernetes context.'
}
if ($InstallPlatform -and $replacement -cin @('332dec13fa','332dec13fc','332dec13fd','332dec13fe','332dec13ff')) {
    $node = "$context-server-0"
    if ((Kube get node $node -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
        throw 'The commissioned Platform image must be present on the exact V2 node.'
    }
    $docker = 'C:/Program Files/Docker/Docker/resources/bin/docker.exe'
    $installedImages = @(& $docker --context desktop-linux exec $node ctr --namespace k8s.io images ls 2>$null)
    $descriptor = ($profileImage -split '@',2)[1]
    $imageRow = '\A' + [regex]::Escape($profileImage) + '\s+\S+\s+' + [regex]::Escape($descriptor) + '\s'
    if ($LASTEXITCODE -ne 0 -or @($installedImages | Where-Object { $_ -cmatch $imageRow }).Count -ne 1) {
        throw 'The commissioned Platform digest has no exact imported local containerd image.'
    }
}
Assert-RetiredEvidence
if ($targetFields.Count) { Assert-FreshIdentity }
$platform = Read-Platform
$binding = Read-Binding
if (!$InstallPlatform) {
    if (!$platform.owner -and $diagnosticImage -and $platform.image -ceq $diagnosticImage -and
        $predecessorImage -cne $diagnosticImage) {
        $null = Switch-DiagnosticStandby $platform -ReadbackOnly
    } elseif ($platform.owner -ceq $transition.tenant -or !$platform.owner) {
        & (Join-Path $PSScriptRoot 'Set-CallbackStationPlatformStandby.ps1') -ReplacementScope $replacement
    }
    [ordered]@{action='platform-preview';scope=$replacement;platformOwner=$platform.owner;binding=$binding;
        bootstrap=$platform.bootstrap;delivery=$platform.delivery;image=$platform.image;profileImage=$profileImage;
        freshIdentityVerified=[bool]$targetFields.Count} | ConvertTo-Json -Compress
    return
}

if ($platform.owner -ceq $transition.tenant -or (!$platform.owner -and $platform.image -ceq $predecessorImage)) {
    if ($binding -and $binding -cne $transition.binding) { throw 'A foreign route is selected before standby.' }
    if ($binding -or $platform.owner -ceq $transition.tenant) {
        & (Join-Path $PSScriptRoot 'Set-VoiceRoute.ps1') -Disable -RetireReplacementPredecessor $replacement
    }
    if (Read-Binding) { throw 'The old Voice route still has a selected generation.' }
    Assert-RetiredEvidence
    & (Join-Path $PSScriptRoot 'Set-CallbackStationPlatformStandby.ps1') -ReplacementScope $replacement -Apply
    $platform = Read-Platform
    $binding = ''
}
if ($diagnosticImage -and !$platform.owner) { $platform = Switch-DiagnosticStandby $platform }
$profile = @{TenantId=$TenantId;PlatformDigest=$platformPin;ReplacementScope=$replacement}
if (!$platform.owner) {
    Assert-FreshIdentity
    $null = & (Join-Path $PSScriptRoot 'Install-CallbackStationBootstrapProfile.ps1') @profile
    $platform = Read-Platform
}
if ($platform.owner -cne $TenantId -or $platform.bootstrap -cnotmatch '\Acallback-station-bootstrap-[a-f0-9]{10}\z' -or
    $platform.bootstrap -ceq $transition.bootstrap) {
    throw 'The exact fresh Platform bootstrap is unavailable.'
}
if (!$binding) {
    $route = @{TenantId=$TenantId;QueueId=$QueueId;ReplacementScope=$replacement;EnableBrowserMedia=$true;
        WorkflowId=$WorkflowId;WorkflowRevision=1;EnableIVR=$true;EnableCallback=$true;EnableLocalCallbackStation=$true}
    & (Join-Path $PSScriptRoot 'Set-VoiceRoute.ps1') @route
    $binding = Read-Binding
}
if (!$binding -or $binding -ceq $transition.binding) { throw 'The exact fresh Voice route was not selected.' }
if (!$platform.delivery) {
    $null = & (Join-Path $PSScriptRoot 'Install-CallbackStationBootstrapProfile.ps1') -DeliveryBinding $binding @profile
    $platform = Read-Platform
}
if ($platform.delivery -cnotmatch '\Acallback-station-delivery-[a-f0-9]{10}\z' -or
    $platform.delivery -ceq $transition.delivery) {
    throw 'The exact fresh Platform delivery profile is unavailable.'
}
Assert-FreshIdentity
Assert-RetiredEvidence
[ordered]@{action=$transition.readyAction;scope=$replacement;tenant=$TenantId;queue=$QueueId;binding=$binding;
    bootstrap=$platform.bootstrap;delivery=$platform.delivery;image=$platform.image} | ConvertTo-Json -Compress
