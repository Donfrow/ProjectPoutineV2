[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('\A(?-i:[a-f0-9]{10})\z')][string] $ReplacementScope,
    [switch] $Run
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
. (Join-Path $root 'deploy/local/CallbackStationLiveVoicePin.ps1')
. (Join-Path $root 'deploy/local/CallbackStationReplacementTransition.ps1')
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$config = Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$flags = @('--kubeconfig',$config,'--context',$context,'-n',$namespace,'--request-timeout=8s')
$uuid = '\A(?!00000000-0000-0000-0000-000000000000\z)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\z'
$voiceUID = '4a0a8333-d8c8-4ca5-8475-36fb6679e559'
$platformUID = '53183434-8527-418d-b7d5-0410d96e5c8b'
$postgresUID = 'e2a52b82-dee8-4499-8cd1-2c998b459b7d'
$replacementAnnotation = 'projectpoutine.station-replacement'
$rolloutAnnotation = 'projectpoutine.station-physical-rollout'

function Kube {
    & $kubectl @flags @args
    if ($LASTEXITCODE -ne 0) { throw "Exact V2 intake Kubernetes command failed ($($args[0]))." }
}
function Read-SQL([string] $Query) {
    if ((Kube get pod postgres-0 -o 'jsonpath={.metadata.uid}') -cne $postgresUID) { throw 'The installed V2 PostgreSQL pod changed.' }
    Kube exec postgres-0 '--' psql -XqAtw -v ON_ERROR_STOP=1 -U v2_bootstrap -d poutine_v2 -c "BEGIN READ ONLY;$Query ROLLBACK;"
}
function Read-Literal($Container,[string] $Name) {
    $setting = @($Container.env | Where-Object name -CEQ $Name)
    if ($setting.Count -ne 1 -or $setting[0].valueFrom -or !$setting[0].value) { throw "Missing exact installed setting $Name." }
    $setting[0].value
}
function Read-OwnedPod($Deployment,[string] $App,[string] $ExpectedUID) {
    $pods = @((Kube get pod -l "app.kubernetes.io/name=$App" -o json | ConvertFrom-Json).items)
    if ($Deployment.metadata.uid -cne $ExpectedUID -or $Deployment.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $Deployment.status.readyReplicas -ne 1 -or $Deployment.status.observedGeneration -ne $Deployment.metadata.generation -or
        $pods.Count -ne 1 -or $pods[0].metadata.uid -cnotmatch $uuid -or $pods[0].metadata.deletionTimestamp -or
        $pods[0].spec.nodeName -cne "$context-server-0" -or $pods[0].metadata.labels.'projectpoutine.version' -cne 'v2') {
        throw "The exact $App workload is not Ready."
    }
    $pod = $pods[0]
    $owners = @($pod.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' })
    if ($owners.Count -ne 1) { throw "The exact $App pod lost its controller." }
    $rs = Kube get rs $owners[0].name -o json | ConvertFrom-Json
    if ($rs.metadata.uid -cne $owners[0].uid -or
        @($rs.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'Deployment' -and $_.uid -ceq $ExpectedUID }).Count -ne 1) {
        throw "The $App pod is outside the pinned Deployment lineage."
    }
    $pod
}
function Read-IntakeTarget {
    $deployment = Kube get deployment voice-switch -o json | ConvertFrom-Json
    $pod = Read-OwnedPod $deployment 'voice-switch' $voiceUID
    $rollout = $pod.metadata.annotations.$rolloutAnnotation
    $nineteenthScope = $ReplacementScope -ceq $stationDiagnosticImages.nineteenthReplacement
    $eighteenthScope = $ReplacementScope -ceq $stationDiagnosticImages.eighteenthReplacement
    $seventeenthScope = $ReplacementScope -ceq $stationDiagnosticImages.seventeenthReplacement
    $sixteenthScope = $ReplacementScope -ceq $stationDiagnosticImages.sixteenthReplacement
    $fifteenthScope = $ReplacementScope -ceq $stationDiagnosticImages.fifteenthReplacement
    $fourteenthScope = $ReplacementScope -ceq $stationDiagnosticImages.fourteenthReplacement
    $thirteenthScope = $ReplacementScope -ceq $stationDiagnosticImages.thirteenthReplacement
    $twelfthScope = $ReplacementScope -ceq $stationDiagnosticImages.twelfthReplacement
    $eleventhScope = $ReplacementScope -ceq $stationDiagnosticImages.eleventhReplacement
    $tenthScope = $ReplacementScope -ceq $stationDiagnosticImages.tenthReplacement
    $preparedScope = $ReplacementScope -ceq $stationDiagnosticImages.preparedReplacement
    $protectedScope = $nineteenthScope -or $eighteenthScope -or $seventeenthScope -or $sixteenthScope -or $fifteenthScope -or $fourteenthScope -or $thirteenthScope -or $twelfthScope -or $eleventhScope -or $tenthScope -or $preparedScope -or $ReplacementScope -ceq $stationDiagnosticImages.protectedReplacement
    $diagnostic = $protectedScope -or $ReplacementScope -cin @($stationDiagnosticImages.replacement,$stationDiagnosticImages.subsequentReplacement)
    $diagnosticTenant = if ($nineteenthScope) {
        $stationDiagnosticImages.nineteenthTenant
    } elseif ($eighteenthScope) {
        $stationDiagnosticImages.eighteenthTenant
    } elseif ($seventeenthScope) {
        $stationDiagnosticImages.seventeenthTenant
    } elseif ($sixteenthScope) {
        $stationDiagnosticImages.sixteenthTenant
    } elseif ($fifteenthScope) {
        $stationDiagnosticImages.fifteenthTenant
    } elseif ($fourteenthScope) {
        $stationDiagnosticImages.fourteenthTenant
    } elseif ($thirteenthScope) {
        $stationDiagnosticImages.thirteenthTenant
    } elseif ($twelfthScope) {
        $stationDiagnosticImages.twelfthTenant
    } elseif ($eleventhScope) {
        $stationDiagnosticImages.eleventhTenant
    } elseif ($tenthScope) {
        $stationDiagnosticImages.tenthTenant
    } elseif ($preparedScope) {
        $stationDiagnosticImages.preparedTenant
    } elseif ($protectedScope) {
        $stationDiagnosticImages.protectedTenant
    } elseif ($ReplacementScope -ceq $stationDiagnosticImages.subsequentReplacement) {
        $stationDiagnosticImages.subsequentTenant
    } else { '0d1b4ed6-a2dc-4cdc-9adb-a37a79dde4fd' }
    $diagnosticQueue = if ($nineteenthScope) {
        $stationDiagnosticImages.nineteenthQueue
    } elseif ($eighteenthScope) {
        $stationDiagnosticImages.eighteenthQueue
    } elseif ($seventeenthScope) {
        $stationDiagnosticImages.seventeenthQueue
    } elseif ($sixteenthScope) {
        $stationDiagnosticImages.sixteenthQueue
    } elseif ($fifteenthScope) {
        $stationDiagnosticImages.fifteenthQueue
    } elseif ($fourteenthScope) {
        $stationDiagnosticImages.fourteenthQueue
    } elseif ($thirteenthScope) {
        $stationDiagnosticImages.thirteenthQueue
    } elseif ($twelfthScope) {
        $stationDiagnosticImages.twelfthQueue
    } elseif ($eleventhScope) {
        $stationDiagnosticImages.eleventhQueue
    } elseif ($tenthScope) {
        $stationDiagnosticImages.tenthQueue
    } elseif ($preparedScope) {
        $stationDiagnosticImages.preparedQueue
    } elseif ($protectedScope) {
        $stationDiagnosticImages.protectedQueue
    } elseif ($ReplacementScope -ceq $stationDiagnosticImages.subsequentReplacement) {
        $stationDiagnosticImages.subsequentQueue
    } else { '8622d1a1-97f7-417a-b832-cafcebae5176' }
    $physicalImage = if ($diagnostic) {
        $stationDiagnosticImages.voice
    } else { $stationPhysicalVoiceImage }
    if ((Get-CallbackStationLiveVoicePin $pod) -cne $physicalImage -or
        $rollout -cnotmatch '\A[a-f0-9]{10}\z' -or $rollout -cin @('db7cb79948',$ReplacementScope) -or
        $deployment.spec.template.metadata.annotations.$rolloutAnnotation -cne $rollout -or
        $deployment.spec.template.spec.containers[0].image -cne $physicalImage -or
        $pod.spec.hostNetwork -or $pod.spec.hostPID -or $pod.spec.hostIPC -or $pod.spec.shareProcessNamespace -or
        $pod.spec.automountServiceAccountToken -ne $false) { throw 'Expected the exact independently scoped 24-worker Voice candidate.' }
    $switch = $pod.spec.containers[0]
    $native = @($pod.spec.volumes | Where-Object name -CEQ 'callback-station-native')
    $nativeMount = @($switch.volumeMounts | Where-Object name -CEQ 'callback-station-native')
    $runtimeMount = @($switch.volumeMounts | Where-Object mountPath -CEQ '/voice-runtime')
    if ($native.Count -ne 1 -or $native[0].secret.secretName -cnotmatch '\Acallback-station-native-[a-f0-9]{12}\z' -or
        $native[0].secret.optional -or $nativeMount.Count -ne 1 -or $nativeMount[0].mountPath -cne '/callback-station-native' -or
        !$nativeMount[0].readOnly -or $nativeMount[0].subPath -or $nativeMount[0].subPathExpr -or
        $runtimeMount.Count -ne 1 -or $runtimeMount[0].readOnly -or $runtimeMount[0].subPath -or $runtimeMount[0].subPathExpr -or
        @($pod.spec.volumes | Where-Object { $_.name -ceq $runtimeMount[0].name -and $_.emptyDir }).Count -ne 1 -or
        (Kube get secret $native[0].secret.secretName -o 'jsonpath={.immutable}|{.metadata.labels.projectpoutine\.version}|{.type}') -cne 'true|v2|Opaque') {
        throw 'The native credential mount or disposable Voice runtime scope changed.'
    }
    $platform = Kube get deployment platform-tenant -o json | ConvertFrom-Json
    $live = Read-OwnedPod $platform 'platform-tenant' $platformUID
    $platformImage = 'docker.io/projectpoutine-v2/platform@sha256:4ef6343beb6e2d59b2370c6da97c425a8dc956f3b89388b22ea275a8dde7778c'
    if ($twelfthScope -or $thirteenthScope -or $fourteenthScope -or $fifteenthScope -or $sixteenthScope -or $seventeenthScope -or $eighteenthScope -or $nineteenthScope) {
        $platformImage = if ($sixteenthScope -or $seventeenthScope -or $eighteenthScope -or $nineteenthScope) { Get-CallbackStationDiagnosticPlatformImage $ReplacementScope } elseif ($fourteenthScope -or $fifteenthScope) { $stationDiagnosticImages.fourteenthPlatform } else { $stationDiagnosticImages.twelfthPlatform }
        if ($platformImage -ceq $stationDiagnosticImages.platform -or
            $platformImage -cnotmatch '\Adocker\.io/projectpoutine-v2/platform@sha256:[a-f0-9]{64}\z') {
            throw 'The Browser answer Platform image is not commissioned.'
        }
    } elseif ($diagnostic) {
        $platformImage = $stationDiagnosticImages.platform
    }
    if ($platform.spec.template.metadata.annotations.$replacementAnnotation -cne $ReplacementScope -or
        $live.metadata.annotations.$replacementAnnotation -cne $ReplacementScope -or
        ($platform.spec.template.spec.containers.name -join '|') -cne 'platform' -or
        ($live.spec.containers.name -join '|') -cne 'platform' -or $live.spec.containers[0].envFrom -or
        $platform.spec.template.spec.containers[0].image -cne $platformImage -or
        $live.status.containerStatuses.Count -ne 1 -or !$live.status.containerStatuses[0].ready -or
        $live.status.containerStatuses[0].imageID -cne $platformImage) { throw 'Expected the pinned replacement Tenant Platform profile.' }
    $tenant = Read-Literal $platform.spec.template.spec.containers[0] 'V2_CALLBACK_ENROLLMENT_TENANT'
    if ($tenant -cnotmatch $uuid -or $tenant -ceq 'f5bbc6f9-e004-477e-8953-0788632f00cc' -or
        ($diagnostic -and $tenant -cne $diagnosticTenant) -or
        (Read-Literal $live.spec.containers[0] 'V2_CALLBACK_ENROLLMENT_TENANT') -cne $tenant) {
        throw 'The replacement tenant identity did not match its active Platform.'
    }
    foreach ($actor in @($platform.spec.template.spec.containers[0],$live.spec.containers[0])) {
        if ((Read-Literal $actor 'V2_CALLBACK_ENROLLMENT_PROFILE') -cne 'installed-local' -or
            (Read-Literal $actor 'V2_CALLBACK_BROWSER_ACTIVATION_PROFILE') -cne 'installed-local' -or
            (Read-Literal $actor 'V2_CALLBACK_PHYSICAL_DELIVERY_TENANT') -cne $tenant -or
            @($actor.env | Where-Object { $_.name -ceq 'V2_CALLBACK_PHYSICAL_END_WORKER_DB' -and
                $_.valueFrom.secretKeyRef.name -ceq "callback-station-delivery-$rollout" -and
                $_.valueFrom.secretKeyRef.key -ceq 'V2_CALLBACK_PHYSICAL_END_WORKER_DB' -and !$_.valueFrom.secretKeyRef.optional }).Count -ne 1) {
            throw 'The Platform delivery authority is outside the exact physical rollout.'
        }
    }
    $credential = (Kube get secret "callback332-acceptance-login-$ReplacementScope" -o 'jsonpath={.metadata.uid}|{.immutable}|{.type}|{.metadata.labels.projectpoutine\.version}|{.metadata.labels.projectpoutine\.acceptance}|{.metadata.labels.projectpoutine\.callback-replacement}|{.data.tenantSlug}') -split '\|',7
    if ($credential.Count -ne 7 -or $credential[0] -cnotmatch $uuid -or ($credential[1..5] -join '|') -cne "true|Opaque|v2|callback332|$ReplacementScope") {
        throw 'The replacement acceptance credential is outside its exact opaque Secret scope.'
    }
    $slug = [Text.Encoding]::ASCII.GetString([Convert]::FromBase64String($credential[6]))
    if ($slug -cnotmatch "\Acallback332-$ReplacementScope[0-9a-f]{10}\z") { throw 'The replacement synthetic tenant slug changed.' }
    $pickupMap = "callback-station-pickup-sources-$rollout"
    $signer = "callback-station-connected-signer-$rollout"
    $resourceFormat = 'jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\.version}|{.metadata.labels.projectpoutine\.callback-tenant}|{.metadata.labels.projectpoutine\.station-physical-rollout}'
    if ((Kube get configmap $pickupMap -o $resourceFormat) -cnotmatch "^[a-f0-9-]{36}\|true\|v2\|$tenant\|$rollout$" -or
        (Kube get secret $signer -o "$resourceFormat|{.type}") -cnotmatch "^[a-f0-9-]{36}\|true\|v2\|$tenant\|$rollout\|Opaque$" -or
        @($pod.spec.volumes | Where-Object { $_.name -ceq 'middle-pickup-source-config' -and $_.configMap.name -ceq $pickupMap }).Count -ne 1 -or
        @($pod.spec.volumes | Where-Object { $_.name -ceq 'middle-signer-source' -and $_.secret.secretName -ceq $signer }).Count -ne 1) {
        throw 'The exact protected physical worker resource mounts changed.'
    }
    $route = Kube get configmap voice-route-config -o json | ConvertFrom-Json
    $binding = $route.data.generation
    $ingress = Read-Literal $switch 'V2_CALLBACK_WORKER_INGRESS'
    if ($route.metadata.labels.'projectpoutine.version' -cne 'v2' -or $binding -cnotmatch $uuid -or
        $route.data.browserEnabled -cne 'true' -or $route.data.mediaEnabled -cne 'true' -or
        $ingress -cne "$($route.data.ingressAddress):9443") { throw 'The active scoped browser and callback route changed.' }
    $queue = Read-SQL @"
SELECT b.queue_id FROM v2_voice.bindings b
JOIN v2_identity.tenants t ON t.id=b.tenant_id
JOIN v2_voice.workflow_bindings w ON (w.tenant_id,w.binding,w.queue_id)=(b.tenant_id,b.generation,b.queue_id)
JOIN v2_voice.callback_browser_link_epochs e ON e.tenant_id=t.id
WHERE (b.tenant_id,b.generation,t.slug)=('$tenant','$binding','$slug')
  AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
  AND w.revision=1 AND w.effects_enabled AND w.callback_enabled AND NOT w.voicemail_enabled
  AND e.epoch=0 AND e.control_role_oid='v2_callback_browser_link_control'::regrole::oid
  AND (SELECT count(*) FROM v2_voice.bindings WHERE enabled)=1
  AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
  AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled OR tenant_id='$tenant')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_operator_plans WHERE tenant_id='$tenant')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected') OR tenant_id='$tenant')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
  AND NOT EXISTS (SELECT FROM v2_routing.interactions WHERE tenant_id='$tenant' AND work_kind='callback');
"@
    if ($queue -cnotmatch $uuid -or $queue -ceq '8583d7d5-420e-4197-bc1e-b9dedc099f26' -or
        ($diagnostic -and $queue -cne $diagnosticQueue)) {
        throw 'No fresh idle replacement queue matched the exact active callback workflow.'
    }
    $channels = Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch
    $core = Kube exec $pod.metadata.name -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch
    if (@($channels | Where-Object { $_ -cmatch '^\s*0 total\.\s*$' }).Count -ne 1 -or $core -cnotmatch $uuid) {
        throw 'The original installed FreeSWITCH core is not idle.'
    }
    if ($protectedScope) {
        $protectedSip = & (Join-Path $root 'deploy/local/Read-InstalledCallbackStationProtectedSip.ps1') `
            -VoicePodUID $pod.metadata.uid -RolloutScope $rollout | ConvertFrom-Json
        if ($protectedSip.voicePod -cne $pod.metadata.uid -or $protectedSip.core -cne $core -or $protectedSip.rollout -cne $rollout) {
            throw 'The protected SIP proof did not match the original native intake core.'
        }
    }
    [pscustomobject]@{tenant=$tenant;queue=$queue;binding=$binding;core=$core;pod=$pod.metadata.name;voicePod=$pod.metadata.uid;
        rolloutScope=$rollout;routeVersion=$route.metadata.resourceVersion;platformVersion=$platform.metadata.resourceVersion}
}

function Invoke-IntakeProbe($Target,[string] $Binary,[string] $SHA,[string] $Remote) {
    $body = @'
set -eu
test "$(id -u)" = 65532
umask 077
scratch=__REMOTE__
lock=/voice-runtime/callback332-intake-__REPLACEMENT__.lock
mkdir -- "$lock"
scratch_created=0
cleanup() {
    if [ "$scratch_created" = 1 ]; then rm -f -- "$scratch/probe"; rmdir -- "$scratch"; fi
    rmdir -- "$lock"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
test "$(/opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch)" = __CORE__
test "$(/opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch | awk '$2 == "total." {print $1}')" = 0
mkdir -- "$scratch"
scratch_created=1
cat > "$scratch/probe"
printf '%s  %s\n' __SHA__ "$scratch/probe" | sha256sum -c --status -
chmod 0700 "$scratch/probe"
export V2_CALLBACK332_SYNTHETIC_INTAKE=1
timeout 18 "$scratch/probe" -test.run '^TestInstalledLocalCallbackIntake$' -test.v
'@
    $body = $body.Replace('__CORE__',$Target.core).Replace('__SHA__',$SHA).Replace('__REMOTE__',$Remote).
        Replace('__REPLACEMENT__',$ReplacementScope).Replace([string][char]13,'')
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($body))
    $command = '"eval \"$(printf %s ' + $encoded + ' | base64 -d)\""'
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = $kubectl
    $head = '--kubeconfig "' + $config + '" --context ' + $context + ' -n ' + $namespace
    $start.Arguments = "$head --request-timeout=28s exec -i $($Target.pod) -c voice-switch -- /bin/sh -ec $command"
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardInput = $true
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    $child = [Diagnostics.Process]::Start($start)
    try {
        $stdout = $child.StandardOutput.ReadToEndAsync()
        $stderr = $child.StandardError.ReadToEndAsync()
        $file = [IO.File]::OpenRead($Binary)
        try { $copy = $file.CopyToAsync($child.StandardInput.BaseStream); if (!$copy.Wait(8000)) { throw 'The native intake probe upload timed out.' } }
        finally { $file.Dispose(); $child.StandardInput.Close() }
        if (!$child.WaitForExit(25000) -or $child.ExitCode -ne 0) { throw 'The native installed intake test failed or exceeded its bound.' }
        $output = $stdout.GetAwaiter().GetResult()
        if ($output.Length -gt 16384 -or $stderr.GetAwaiter().GetResult().Length -gt 16384) { throw 'The native intake output exceeded its bound.' }
        $output
    } finally {
        if (!$child.HasExited) { $child.Kill() }
        $child.Dispose()
    }
}

if ((Kube config current-context) -cne $context -or
    (Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') { throw 'Expected the exact local V2 intake target.' }
$target = Read-IntakeTarget
if (!$Run) {
    [ordered]@{action='preview';replacementScope=$ReplacementScope;tenant=$target.tenant;queue=$target.queue;binding=$target.binding;
        core=$target.core;voicePod=$target.voicePod;rolloutScope=$target.rolloutScope} | ConvertTo-Json -Compress
    return
}

$nonce = [Guid]::NewGuid().ToString('N')
$cache = Join-Path $root '.cache'
$null = [IO.Directory]::CreateDirectory($cache)
$binary = Join-Path $cache "callback332-intake-$nonce-linux"
$remote = "/voice-runtime/callback332-intake-$nonce"
$build = @{GOOS='linux';GOARCH='amd64';CGO_ENABLED='0';GOCACHE=(Join-Path $cache 'go-build');GOTOOLCHAIN='local';
    GOPROXY='off';GOSUMDB='off';GOENV='off';GOWORK='off';GOFLAGS=''}
$previous = @{}
$uploaded = $false
Push-Location -LiteralPath $root
try {
    foreach ($name in $build.Keys) {
        $previous[$name] = [Environment]::GetEnvironmentVariable($name,'Process')
        [Environment]::SetEnvironmentVariable($name,$build[$name],'Process')
    }
    & go.exe test -c -tags timedivrqa -trimpath -buildvcs=false -o $binary ./cmd/voicewatch | Out-Null
    if ($LASTEXITCODE -ne 0 -or !(Test-Path -LiteralPath $binary -PathType Leaf)) { throw 'Could not compile the exact existing Linux intake test.' }
    $sha = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
    $again = Read-IntakeTarget
    if (($again | ConvertTo-Json -Compress) -cne ($target | ConvertTo-Json -Compress)) { throw 'The verified intake scope changed during compilation.' }
    $uploaded = $true
    $output = Invoke-IntakeProbe $target $binary $sha $remote
} finally {
    Pop-Location
    foreach ($name in $previous.Keys) { [Environment]::SetEnvironmentVariable($name,$previous[$name],'Process') }
    if (Test-Path -LiteralPath $binary -PathType Leaf) { Remove-Item -LiteralPath $binary }
    if ($uploaded) {
        if ((Kube get pod $target.pod -o 'jsonpath={.metadata.uid}') -cne $target.voicePod) {
            throw 'The original native probe pod disappeared before cleanup could verify.'
        }
        Kube exec $target.pod -c voice-switch '--' /bin/sh -ec 'test ! -e "$1" && test ! -L "$1"' sh $remote | Out-Null
    }
}
$pattern = '\ACALLBACK332_INTAKE ([a-f0-9-]{36}) ([a-f0-9-]{36}) ([a-f0-9-]{36})\z'
$lines = @($output -split '\r?\n')
$markers = @($lines | Where-Object { $_ -cmatch $pattern })
if ($markers.Count -ne 1 -or @($lines | Where-Object { $_ -cmatch '^--- PASS: TestInstalledLocalCallbackIntake \(' }).Count -ne 1) {
    throw 'The exact installed intake pass and native marker were not acknowledged.'
}
$parts = $markers[0].Split(' ')
$callerLeg = $parts[2]
if ($parts[1] -cne $target.core -or $callerLeg -cnotmatch $uuid -or $parts[3] -cnotmatch $uuid) {
    throw 'The native marker did not identify the original core, caller and menu.'
}
$interaction = $null
$clock = [Diagnostics.Stopwatch]::StartNew()
do {
    $rows = @(Read-SQL @"
SELECT i.id FROM v2_voice.callback_requests q
JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id)=(q.tenant_id,q.callback_task,q.queue_id)
JOIN v2_routing.interactions src ON (src.tenant_id,src.id,src.queue_id)=(q.tenant_id,q.source_task,q.queue_id)
JOIN v2_voice.calls c ON (c.tenant_id,c.id,c.binding,c.queue_id)=(q.tenant_id,q.call_id,q.binding,q.queue_id)
JOIN v2_voice.observations o ON (o.tenant_id,o.id,o.binding)=(c.tenant_id,c.observation,c.binding)
JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(q.tenant_id,q.binding,q.queue_id)
WHERE (q.tenant_id,q.queue_id,q.binding,c.core_uuid,c.caller_leg)=('$($target.tenant)','$($target.queue)','$($target.binding)','$($target.core)','$callerLeg')
  AND b.enabled AND NOT b.drained AND b.local_callback_offers AND b.local_callback_reservations
  AND c.state='closed' AND o.retired_at IS NULL AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
  AND i.work_kind='callback' AND i.state='callback_waiting' AND i.external_id='callback:'||q.id::text
  AND src.work_kind='standard' AND src.state='callback_converted' AND src.external_id='voice:'||q.call_id::text
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'));
"@)
    if ($rows.Count -gt 1) { throw 'The native marker matched more than one waiting interaction.' }
    if ($rows.Count -eq 1 -and $rows[0] -cmatch $uuid) { $interaction=$rows[0]; break }
    Start-Sleep -Milliseconds 200
} while ($clock.ElapsedMilliseconds -lt 7000)
if (!$interaction -or (Kube get pod $target.pod -o 'jsonpath={.metadata.uid}') -cne $target.voicePod -or
    (Kube exec $target.pod -c voice-switch '--' /opt/freeswitch/bin/fs_cli -n -x 'global_getvar core_uuid' voice-switch) -cne $target.core -or
    (Kube get configmap voice-route-config -o 'jsonpath={.metadata.resourceVersion}') -cne $target.routeVersion -or
    (Kube get deployment platform-tenant -o 'jsonpath={.metadata.resourceVersion}') -cne $target.platformVersion) {
    throw 'No exact fresh callback interaction was verified on the original route and Voice pod.'
}
[ordered]@{action='callback-waiting';interaction=$interaction;replacementScope=$ReplacementScope;tenant=$target.tenant;
    queue=$target.queue;binding=$target.binding;core=$target.core;callerLeg=$callerLeg;voicePod=$target.voicePod;
    rolloutScope=$target.rolloutScope} | ConvertTo-Json -Compress
