[CmdletBinding()]
param([switch] $Apply)

$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'Get-Callback333CatalogStageSQL.ps1')
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
$kube = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),'--context','k3d-projectpoutine-v2-dev','-n','projectpoutine-v2')

function Read-StageWorkloads {
    & (Join-Path $PSScriptRoot 'Retire-CompletedCallbackStation332.ps1') | Out-Null
    $rollouts = & kubectl @kube get deployment voice-switch platform-tenant -o json | ConvertFrom-Json
    if ($LASTEXITCODE -or $rollouts.items.Count -ne 2) { throw 'Could not read the two pinned V2 workloads.' }
    $voice = $rollouts.items | Where-Object { $_.metadata.uid -ceq '4a0a8333-d8c8-4ca5-8475-36fb6679e559' }
    $platform = $rollouts.items | Where-Object { $_.metadata.uid -ceq '53183434-8527-418d-b7d5-0410d96e5c8b' }
    $switch = @($voice.spec.template.spec.containers | Where-Object name -CEQ 'voice-switch')
    $tenant = @($platform.spec.template.spec.containers | Where-Object name -CEQ 'platform')
    if ($switch.Count -ne 1 -or $tenant.Count -ne 1 -or
        $switch[0].image -cne 'docker.io/projectpoutine-v2/voice@sha256:ae4eded49da99f5d8b5b9b6ef0a7b0d1f77744a2b73ba77c478adf2b7a46211b' -or
        $tenant[0].image -cne 'docker.io/projectpoutine-v2/platform@sha256:a8b8b3989a01461c481c9709c9da7387767f2accaa8d40cfa8b0ec75c5b4cb52' -or
        @($rollouts.items.spec.template.spec.containers.env | Where-Object name -CMatch 'V2_CALLBACK_(CALL_LATER|PLATFORM_PREFLIGHT|NO_ANSWER|STATION_PREFLIGHT_FAULT|STATION_PHYSICAL_RINGING)').Count) {
        throw 'An installed callback workload or its feature settings are outside the reviewed cold stage.'
    }
    $worker = & kubectl @kube get deployment callback-deferral --ignore-not-found -o name
    if ($LASTEXITCODE -or $worker) { throw 'An installed due worker is already present.' }
    $pods = & kubectl @kube get pods -l app.kubernetes.io/name=callback-deferral -o name
    if ($LASTEXITCODE -or $pods) { throw 'An installed due worker Pod is already present.' }
    "$($voice.metadata.generation)|$($platform.metadata.generation)"
}

$before = Read-StageWorkloads
if (!$Apply) {
    Write-Output 'Verified the exact installed V2 workloads and the absence of an active 3.33 worker or feature flags.'
    return
}

$psql = @('exec','-i','postgres-0','--','psql','-XqAtw','-U','v2_bootstrap','-d','poutine_v2',
    '-v','expected_system=7714077369538420775','-v','expected_db_oid=16384','-v','live=true')
$result = Get-Callback333CatalogStageSQL | & kubectl @kube @psql
if ($LASTEXITCODE -or $result -cnotin @('staged','replayed')) { throw 'The 3.33 catalog transaction did not confirm staging.' }
if ((Read-StageWorkloads) -cne $before) { throw 'The installed V2 workload generation changed during catalog staging.' }
Write-Output "3.33 catalog $result with sealed roles, empty policies and unchanged V2 workloads."
