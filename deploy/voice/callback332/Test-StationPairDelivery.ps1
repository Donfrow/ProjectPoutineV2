function Test-StationPairInstalledProjectorMode {
    $mode = $env:V2_CALLBACK_DELIVERY_PROJECTION_QA
    $deliveryTransport = $env:V2_CALLBACK_PHYSICAL_DELIVERY_TRANSPORT_QA
    $deliveryImage = if ($CallbackCurrentCatalog) { $ExpectedDigest } else {
        'sha256:fe12e2d6772e2b14a193219e342e5d00b681e2c26904e1ec7842dfabbb12e36a'
    }
    if ($deliveryTransport -and ($deliveryTransport -cne '1' -or $mode -cne '1' -or
        $env:V2_CALLBACK_PHYSICAL_PARK_TRANSPORT_QA -or $CallbackStationPhysicalBridge -cne 'live' -or
        $CallbackStationPhysicalPickup -cne 'live' -or $QualificationImageDigest -cne $deliveryImage)) {
        throw 'The dedicated Bridge and Pickup transport requires the pinned positive joined fixture.'
    }
    if ($env:V2_CALLBACK_PHYSICAL_PARK_TRANSPORT_QA) {
        if ($env:V2_CALLBACK_PHYSICAL_PARK_TRANSPORT_QA -cne '1' -or $mode -cne '1' -or
            $QualificationImageDigest -cne $recipientParkCandidate -or $CallbackStationRelayNativeMode -cne 'browser-delivery' -or
            $CallbackStationRecipientProof -cne 'live' -or $CallbackStationPhysicalCustody -cne 'live' -or
            $CallbackStationCustodyContinuity -cne 'live' -or $CallbackStationPhysicalTransfer -cne 'live' -or
            !$CallbackStationPhysicalAdmission -or $CallbackStationPhysicalParkProof -cne 'live' -or
            $CallbackStationPhysicalParkIntake -cne 'loss' -or $CallbackStationPhysicalBridge -or $CallbackStationPhysicalPickup -or
            $CallbackStationPhysicalConnectedMedia -or $joinedConnectedEnd -or $CallbackStationPhysicalEnd -or
            $CallbackStationPhysicalWrap -or $CallbackStationPhysicalComplete) {
            throw 'The dedicated Park transport uses only the exact protected recipient Park loss fixture.'
        }
        return $true
    }
    if ([string]::IsNullOrEmpty($mode)) { return $false }
    if ($mode -cne '1' -or !$joinedConnectedEnd -or $CallbackStationPhysicalConnectedAgentEnd -cne 'live' -or
        !$CallbackStationPhysicalEndDispatch -or $CallbackStationPhysicalWrap -cne 'live' -or
        $CallbackStationPhysicalComplete -cne 'live' -or !$CallbackStationPhysicalCPUHeadroom -or
        $CallbackStationPhysicalPickupHistory -or $CallbackStationPhysicalWrapRecipientBye) {
        throw 'The installed-shape projector uses only the approved positive joined physical fixture.'
    }
    return $true
}

function Add-StationPairDeliveryContainers($Pod, [string] $Image) {
    $Pod.spec.volumes += @(
        @{name='station-pair-control';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-pair-executor';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-pair-witness';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-pair-db-auth';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='station-pair-db';emptyDir=@{sizeLimit='256Mi'}}
    )
    $init = $Pod.spec.initContainers[0]
    $init.volumeMounts += @(
        @{name='station-pair-control';mountPath='/setup/control'},
        @{name='station-pair-executor';mountPath='/setup/executor'},
        @{name='station-pair-witness';mountPath='/setup/witness'},
        @{name='station-pair-db-auth';mountPath='/setup/db-auth'}
    )
    $init.command[2] += "`n" + @'
for directory in /setup/control /setup/executor /setup/witness /setup/db-auth; do
    mkdir "$directory/private"
    chmod 2750 "$directory/private"
    test "$(stat -c '%u:%g:%a' "$directory/private")" = 65532:65532:2750
done
'@
    $Pod.spec.containers[0].volumeMounts += @(
        @{name='station-pair-control';mountPath='/station-pair-control';subPath='private'},
        @{name='station-pair-executor';mountPath='/station-pair-executor';subPath='private';readOnly=$true}
    )
    $Pod.spec.containers[2].volumeMounts += @(
        @{name='station-pair-witness';mountPath='/station-pair-witness';subPath='private';readOnly=$true}
    )
    $postgres = @'
set -eu
test "$(id -u):$(id -g)" = 999:999
umask 077
mkdir -m 0700 /station-pair-db/data
until test -s /station-pair-db-auth/password; do sleep 0.2; done
initdb -D /station-pair-db/data -U station_qa --auth=scram-sha-256 --pwfile=/station-pair-db-auth/password --no-locale >/dev/null
exec postgres -D /station-pair-db/data -h 127.0.0.1 -p 5439 -k /station-pair-db
'@
    if (Test-StationPairInstalledProjectorMode) {
        $postgres = $postgres.Replace('-U station_qa --auth=','-U v2_bootstrap --auth=')
    }
    $postgresMemory = '256Mi'
    if ($CallbackStationPhysicalBridge) {
        $postgresMemory = '384Mi'
        $postgres = $postgres.Replace('exec postgres -D', 'exec postgres -c shared_buffers=32MB -c work_mem=2MB -c max_connections=24 -c jit=off -D')
    }
    if ($CallbackStationPhysicalEnd -or $CallbackStationPhysicalWrap -or $CallbackStationPhysicalPickupHistory -or $CallbackStationPhysicalConnectedMedia) {
        $postgres = $postgres.Replace('max_connections=24', 'max_connections=32')
    }
    if ($CallbackStationPhysicalPickupHistory -or $CallbackStationPhysicalConnectedMedia) {
        $postgresMemory = '448Mi'
    }
    if ($CallbackStationPhysicalWrap) {
        $postgresMemory = '448Mi'
        $postgres = $postgres.Replace('max_connections=32', 'max_connections=40 -c log_error_verbosity=terse')
    }
    if ($CallbackStationPhysicalComplete) {
        $postgresMemory = '576Mi'
    }
    $platformCPU = if ($CallbackStationPhysicalCPUHeadroom) { '500m' } else { '40m' }
    $postgresCPU = if ($CallbackStationPhysicalCPUHeadroom) { '500m' } else { '100m' }
    $cpuLimit = if ($CallbackStationPhysicalCPUHeadroom) { '2' } else { '1' }
    $Pod.spec.containers += @(
        @{
            name='station-pair-platform';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec',"exec sleep $($Pod.spec.activeDeadlineSeconds)")
            securityContext=@{runAsNonRoot=$true;runAsUser=65532;runAsGroup=65532;allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
            resources=@{requests=@{cpu=$platformCPU;memory='40Mi'};limits=@{cpu=$cpuLimit;memory='192Mi'}}
            volumeMounts=@(
                @{name='station-relay-tools';mountPath='/station-relay-tools';readOnly=$true},
                @{name='station-pair-control';mountPath='/station-pair-control';subPath='private'},
                @{name='station-pair-executor';mountPath='/station-pair-executor';subPath='private'},
                @{name='station-pair-witness';mountPath='/station-pair-witness';subPath='private'},
                @{name='station-pair-db-auth';mountPath='/station-pair-db-auth';subPath='private'}
            )
        },
        @{
            name='station-pair-postgres';image='docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
            imagePullPolicy='Never';command=@('/bin/sh','-ec',$postgres.Replace("`r`n","`n"))
            env=@(@{name='HOME';value='/station-pair-db'},@{name='TMPDIR';value='/station-pair-db'})
            securityContext=@{runAsNonRoot=$true;runAsUser=999;runAsGroup=999;allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
            resources=@{requests=@{cpu=$postgresCPU;memory='80Mi'};limits=@{cpu=$cpuLimit;memory=$postgresMemory}}
            volumeMounts=@(
                @{name='station-pair-db-auth';mountPath='/station-pair-db-auth';subPath='private';readOnly=$true},
                @{name='station-pair-db';mountPath='/station-pair-db'}
            )
        }
    )
}

function Assert-StationPairDeliveryContainers($Pod) {
    $platform = $Pod.spec.containers[3]
    $postgres = $Pod.spec.containers[4]
    $platformMounts = 'station-relay-tools,/station-relay-tools,,1|station-pair-control,/station-pair-control,private,0|station-pair-executor,/station-pair-executor,private,0|station-pair-witness,/station-pair-witness,private,0|station-pair-db-auth,/station-pair-db-auth,private,0'
    if ($stationBrowserNative) {
        $platformMounts += '|station-browser-adapter-tls,/station-browser-adapter-tls,private,0|station-sip-plan,/station-sip-plan,private,0'
    }
    if ($CallbackStationRecipientProof) {
        $platformMounts += '|station-park-proof,/station-park-proof,private,0|station-recipient-eligibility,/station-recipient-eligibility,private,0|station-recipient-handoff,/station-recipient-handoff,private,0'
    }
    if ($CallbackStationPhysicalCustody) {
        $platformMounts += '|station-terminal-plan,/station-terminal-plan,private,0|station-custody-proof,/station-custody-proof,private,0'
    }
    if ($CallbackStationPhysicalTransfer) {
        $platformMounts += '|station-custody-transfer-secret,/station-custody-transfer-secret,private,0|station-custody-transfer,/station-custody-transfer,private,0'
    }
    if ($CallbackStationPhysicalParkIntake) {
        $platformMounts += '|recipient-park-pins,/station-recipient-park-pins,,1|recipient-park-proof-plan,/station-recipient-park-proof-plan,,0|recipient-park-proof-tls,/station-recipient-park-proof-tls,,0'
    }
    if ($CallbackStationPhysicalBridge) {
        $platformMounts += '|physical-bridge-plan,/station-physical-bridge-plan,,0|physical-bridge-tls,/station-physical-bridge-tls,,0|physical-bridge-audit,/station-physical-bridge-audit,,0'
    }
    if ($CallbackStationPhysicalPickup) {
        $platformMounts += '|physical-pickup-audit,/station-physical-pickup-audit,,0|physical-pickup-native-tls,/station-physical-pickup-native-tls,,0|physical-pickup-station-tls,/station-physical-pickup-station-tls,,0|physical-pickup-recipient-tls,/station-physical-pickup-recipient-tls,,0'
    }
    $additionalEndActors = 0
    if ($CallbackStationPhysicalConnectedMedia) {
        $platformMounts += '|physical-connected-plan,/station-physical-connected-plan,,0|physical-connected-tls,/station-physical-connected-tls,,0|physical-connected-attestation,/station-physical-connected-attestation,,0'
        $additionalEndActors++
    }
    if ($physicalEndFixture) {
        $platformMounts += '|physical-end-plan,/station-physical-end-plan,,0|physical-end-tls,/station-physical-end-tls,,0'
        $additionalEndActors++
    }
    if ($CallbackStationPhysicalWrap) {
        $platformMounts += '|physical-terminal-pair-audit,/station-physical-terminal-pair-audit,,0|physical-terminal-pair-plan,/station-physical-terminal-pair-plan,,0|physical-terminal-pair-tls,/station-physical-terminal-pair-tls,,0'
        $additionalEndActors++
    }
    $volumeNames = @($Pod.spec.volumes | Select-Object -Skip 4 -First 5 -ExpandProperty name)
    if (($Pod.spec.containers.Count - $additionalEndActors) -ne $(if ($CallbackStationPhysicalPickup) { 18 } elseif ($CallbackStationPhysicalBridge) { 17 } elseif ($CallbackStationPhysicalParkIntake) { 16 } elseif ($CallbackStationPhysicalParkProof) { 15 } elseif ($CallbackStationPhysicalAdmission) { 12 } elseif ($CallbackStationPhysicalTransfer) { 11 } elseif ($CallbackStationPhysicalCustody) { 10 } elseif ($CallbackStationRecipientProof) { 7 } elseif ($stationExecutorNative) { 6 } else { 5 }) -or
        ($volumeNames -join '|') -cne 'station-pair-control|station-pair-executor|station-pair-witness|station-pair-db-auth|station-pair-db' -or
        $platform.name -cne 'station-pair-platform' -or $platform.image -cne $Pod.spec.containers[0].image -or $platform.env -or
        $postgres.name -cne 'station-pair-postgres' -or $postgres.image -cne 'docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37' -or
        (Get-StationRelayMounts $platform) -cne $platformMounts -or
        (Get-StationRelayMounts $postgres) -cne 'station-pair-db-auth,/station-pair-db-auth,private,1|station-pair-db,/station-pair-db,,0') {
        throw 'The private station pair platform or database escaped its disposable volume boundary.'
    }
    foreach ($index in 4..7) {
        if ($Pod.spec.volumes[$index].emptyDir.medium -cne 'Memory' -or $Pod.spec.volumes[$index].emptyDir.sizeLimit -cne '1Mi') {
            throw 'Station pair provisioning requires bounded scratch mounts.'
        }
    }
    if ($Pod.spec.volumes[8].emptyDir.sizeLimit -cne '256Mi') { throw 'Station pair requires disposable PostgreSQL storage.' }
    foreach ($actor in @($platform,$postgres)) {
        $uid = if ($actor.name -ceq 'station-pair-platform') { 65532 } else { 999 }
        $request = if ($CallbackStationPhysicalCPUHeadroom) { '500m' } elseif ($uid -eq 65532) { '40m' } else { '100m' }
        $limit = if ($CallbackStationPhysicalCPUHeadroom) { '2' } else { '1' }
        $actual = @($Pod.status.containerStatuses | Where-Object name -CEQ $actor.name)
        $security = $actor.securityContext
        $digest = ($actor.image -split '@')[-1]
        if ($actor.imagePullPolicy -cne 'Never' -or $actor.ports -or $actor.envFrom -or $actor.volumeDevices -or
            $actor.resources.requests.cpu -cne $request -or $actor.resources.limits.cpu -cne $limit -or
            $security.runAsUser -ne $uid -or $security.runAsGroup -ne $uid -or !$security.runAsNonRoot -or
            $security.allowPrivilegeEscalation -ne $false -or !$security.readOnlyRootFilesystem -or $security.privileged -or
            $security.capabilities.drop -notcontains 'ALL' -or $security.capabilities.add -or
            $actual.Count -ne 1 -or !$actual[0].ready -or !$actual[0].containerID -or $actual[0].restartCount -ne 0 -or
            $actual[0].imageID -cnotlike "*@$digest") {
            throw 'A station pair actor has unexpected process, credential or image authority.'
        }
    }
}

function Write-StationPairCPUSample([string] $Name, [string] $Phase, [string] $Log) {
    foreach ($actor in @('station-pair-platform','station-pair-postgres')) {
        $sample = Invoke-StationRelayPodShell $Name $actor 'cat /sys/fs/cgroup/cpu.max /sys/fs/cgroup/cpu.stat'
        "CPU $Phase $actor $([DateTime]::UtcNow.ToString('o'))" | Add-Content -LiteralPath $Log
        $sample | Add-Content -LiteralPath $Log
    }
}

function Write-StationPairDatabasePassword([string] $Name) {
    $credential = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test "$(stat -c '%u:%g:%a' /station-pair-db-auth)" = 65532:65532:2750
umask 077
set -C
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /station-pair-db-auth/password.new
test "$(wc -c < /station-pair-db-auth/password.new)" -eq 64
chmod 0440 /station-pair-db-auth/password.new
ln /station-pair-db-auth/password.new /station-pair-db-auth/password
rm /station-pair-db-auth/password.new
'@
    Invoke-StationRelayPodShell $Name 'station-pair-platform' $credential | Out-Null
}

function Install-StationPairProjectorSQL([string] $Name, [string] $Component, [string[]] $SQL) {
    if ($Name -cnotmatch '^voice-qa-[a-f0-9]{12}-callback$' -or $Component -cnotin @('roles','schema','receipts','delivery','verify','grants','park','delivery-readiness') -or
        !$SQL -or ($SQL -join '').Length -gt 3000000) {
        throw 'Unexpected installed-shape projector SQL artifact.'
    }
    $relative = "bin/projectpoutine-v2/$Name-projector-$Component.sql"
    $file = Join-Path $root $relative
    [IO.File]::WriteAllText($file,($SQL -join "`n"),[Text.UTF8Encoding]::new($false))
    try {
        $digest = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash.ToLowerInvariant()
        $target = if ($Component -ceq 'roles') { 'postgres' } else { 'poutine_v2' }
        $destination = "/station-pair-db/projector-$Component.sql"
        Invoke-Kube -n $namespace cp $relative "${Name}:$destination" -c station-pair-postgres | Out-Null
        $script = @'
set -eu
export PGPASSWORD="$(cat /station-pair-db-auth/password)"
test "$(sha256sum '__PATH__' | cut -d ' ' -f1)" = '__SHA__'
psql -XqAt -w -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U v2_bootstrap -d '__TARGET__' -f '__PATH__'
'@
        return Invoke-StationRelayPodShell $Name 'station-pair-postgres' ($script.Replace('__PATH__',$destination).Replace('__SHA__',$digest).Replace('__TARGET__',$target))
    } finally {
        Remove-Item -LiteralPath $file
    }
}

function Initialize-StationPairInstalledProjector([string] $Name) {
    $inputScript = Join-Path $root 'deploy/voice/callback332/Get-InstalledProjectorCloneInputs.ps1'
    $grantScript = Join-Path $root 'deploy/voice/callback332/Get-InstalledProjectorCloneRoleGrants.ps1'
    $deliveryScript = Join-Path $root 'deploy/local/Get-CallbackDeliveryCompatibilitySQL.ps1'
    $deliverySHA = '4815d534e4388011f762ad39fd0224dfb13ec44656984c937d60b4dde5a5633d'
    $parkTransport = $env:V2_CALLBACK_PHYSICAL_PARK_TRANSPORT_QA -ceq '1'
    $deliveryTransport = $env:V2_CALLBACK_PHYSICAL_DELIVERY_TRANSPORT_QA -ceq '1'
    $postDelivery = $parkTransport -or $deliveryTransport -or $CallbackCurrentCatalog
    if ($postDelivery -and !$CallbackCurrentCatalog) {
        $inputScript = Join-Path $root 'bin/projectpoutine-v2/callback-332-protected-release/Get-ParkInstalledCloneInputs.ps1'
    }
    $inputArgs = if ($CallbackCurrentCatalog) { @{CurrentCatalog=$true} } else { @{} }
    $clone = & $inputScript @inputArgs
    if ($clone.Fingerprint -cnotmatch '^[a-f0-9]{64}$' -or !$clone.Roles -or !$clone.Schema -or !$clone.Receipts) {
        throw 'Could not obtain an exact read-only installed callback catalog snapshot.'
    }
    $wait = @'
set -eu
export PGPASSWORD="$(cat /station-pair-db-auth/password)"
attempt=0
until pg_isready -h 127.0.0.1 -p 5439 -U v2_bootstrap -d postgres -q; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 60
    sleep .25
done
psql -XqAt -w -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U v2_bootstrap -d postgres -c "SELECT
    system_identifier::text, current_setting('listen_addresses'),inet_server_addr()
    FROM pg_control_system()"
'@
    $target = (Invoke-StationRelayPodShell $Name 'station-pair-postgres' $wait) -split '\|'
    if ($target.Count -ne 3 -or $target[0] -cnotmatch '^[1-9][0-9]{9,19}$' -or
        $target[0] -ceq '7714077369538420775' -or $target[1] -cne '127.0.0.1' -or $target[2] -cne '127.0.0.1') {
        throw 'The installed-shape projector database did not prove its independent loopback identity.'
    }
    $null = Install-StationPairProjectorSQL $Name 'roles' $clone.Roles
    $create = @'
set -eu
export PGPASSWORD="$(cat /station-pair-db-auth/password)"
psql -XqAt -w -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U v2_bootstrap -d postgres -c 'CREATE DATABASE projector_identity_guard OWNER v2_bootstrap'
psql -XqAt -w -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U v2_bootstrap -d postgres -c 'CREATE DATABASE poutine_v2 OWNER v2_bootstrap'
printf "CREATE ROLE station_qa LOGIN SUPERUSER NOINHERIT PASSWORD '%s';\n" "$PGPASSWORD" |
    psql -XqAt -w -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U v2_bootstrap -d postgres
psql -XqAt -w -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U v2_bootstrap -d poutine_v2 -c 'GRANT CREATE ON DATABASE poutine_v2 TO v2_schema_owner'
psql -XqAt -w -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U v2_bootstrap -d poutine_v2 -c 'ALTER DATABASE poutine_v2 SET join_collapse_limit=1'
psql -XqAt -w -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U v2_bootstrap -d poutine_v2 -c "SELECT
    (SELECT oid FROM pg_database WHERE datname=current_database()), current_setting('join_collapse_limit')"
'@
    $created = (Invoke-StationRelayPodShell $Name 'station-pair-postgres' $create) -split '\|'
    if ($created.Count -ne 2 -or $created[0] -cnotmatch '^[1-9][0-9]{0,9}$' -or $created[0] -ceq '16384' -or $created[1] -cne '1') {
        throw 'Could not identify the exact disposable projector database or verify its planning limit.'
    }
    $null = Install-StationPairProjectorSQL $Name 'schema' (@('BEGIN;') + @($clone.Schema) + @('COMMIT;'))
    $null = Install-StationPairProjectorSQL $Name 'receipts' $clone.Receipts
    $renderArguments = @{WrapperSHA256=$deliverySHA;SystemIdentifier=$target[0];DatabaseOID=[uint32]$created[0]}
    if (!$postDelivery) { $apply = Install-StationPairProjectorSQL $Name 'delivery' (& $deliveryScript @renderArguments) }
    $readback = Install-StationPairProjectorSQL $Name 'verify' (& $deliveryScript @renderArguments -Readback)
    if ((!$postDelivery -and (!$apply -or ($apply -join '|') -cne ($readback -join '|'))) -or
        ($readback -join '|') -cnotmatch "^$deliverySHA\|") {
        throw 'The exact delivery compatibility migration did not return fresh matching receipt evidence.'
    }
    $source = & $inputScript @inputArgs
    if ($source.Fingerprint -cne $clone.Fingerprint) { throw 'The installed projector source catalog changed during clone preparation.' }
    $grants = & $grantScript -SystemIdentifier $target[0] -DatabaseOID ([uint32]$created[0])
    if ($parkTransport) {
        $parkSQL = Join-Path $root 'internal/voice/callback_local_park_receiver_readiness.sql'
        $parkSHA = (Get-FileHash -LiteralPath $parkSQL -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($parkSHA -cne '057989a78886c7b1f1559a9c48811550f09e8b912f7866aa807d8cde750615a2') {
            throw 'The disposable Park transport readiness SQL changed from the qualified bytes.'
        }
        $null = Install-StationPairProjectorSQL $Name 'park' (@('BEGIN;') + @([IO.File]::ReadAllText($parkSQL)) + @('COMMIT;'))
        $grants = $grants -replace '(?m)(v2_voice.callback_browser_intent[^\r\n]+),\r?\n(?:    v2_voice.pilot_[^\r\n]+\r?\n){3}', "`$1`n"
    }
    if ($deliveryTransport -and !$CallbackCurrentCatalog) {
        $transportSQL = Join-Path $root 'internal/voice/callback_local_physical_delivery_receiver_readiness.sql'
        $transportSHA = (Get-FileHash -LiteralPath $transportSQL -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($transportSHA -cne '07029e6f4c33dc29460d4322b38cc922bdd0ba596a57320973ad8236eae09086') {
            throw 'The disposable Bridge and Pickup readiness SQL differs from the independently reviewed bytes.'
        }
        $null = Install-StationPairProjectorSQL $Name 'delivery-readiness' (@('BEGIN;') + @([IO.File]::ReadAllText($transportSQL)) + @('COMMIT;'))
    }
    $null = Install-StationPairProjectorSQL $Name 'grants' $grants
    Write-Host "Installed-shaped projector clone prepared. Independent PostgreSQL system $($target[0]) OID $($created[0]); installed schema fingerprint $($clone.Fingerprint); exact delivery wrapper $deliverySHA."
    return @{SystemIdentifier=$target[0];DatabaseOID=$created[0]}
}

function Start-StationPairDelivery([string] $Name, [string] $Runtime,
        [ValidateSet('pair-delivery','executor-delivery','executor-stale-ready','browser-delivery','browser-stale-ready')][string] $Mode) {
    $binary = "bin/projectpoutine-v2/$Name-pair-platform-linux"
    $schema = "bin/projectpoutine-v2/$Name-pair-schema.sql"
    $log = Join-Path $Runtime "$Name-pair-platform.log"
    $module = Join-Path $Runtime "$Name-pair-platform.mod"
    $moduleSum = Join-Path $Runtime "$Name-pair-platform.sum"
    $projector = Test-StationPairInstalledProjectorMode
    try {
        if ($stationBrowserNative) {
            Copy-Item -LiteralPath (Join-Path $root 'go.mod') -Destination $module
            Copy-Item -LiteralPath (Join-Path $root 'go.sum') -Destination $moduleSum
            & go.exe test -mod=mod "-modfile=$module" -tags=callbackstationqa -c -trimpath -o $binary ./cmd/platform
        } else {
            & go.exe test -mod=readonly -c -trimpath -o $binary ./cmd/platform
        }
        if ($LASTEXITCODE -ne 0) { throw 'Could not build the untagged private station pair Platform fixture.' }
        $sha = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
        Invoke-Kube -n $namespace cp $binary "${Name}:/station-relay-tools/pair-platform" -c voice-switch | Out-Null
        Invoke-StationRelayPodShell $Name 'voice-switch' 'chmod 0550 /station-relay-tools/pair-platform' | Out-Null
        Write-StationPairDatabasePassword $Name
        if (!$projector) {
            $roles = 'CREATE ROLE v2_schema_owner NOLOGIN; CREATE ROLE v2_operator NOLOGIN; CREATE ROLE v2_identity NOLOGIN; CREATE ROLE v2_routing NOLOGIN; CREATE ROLE v2_workflow NOLOGIN; CREATE ROLE v2_chat NOLOGIN;'
            $migrations = @('identity','routing','workflowauthor','voice') | ForEach-Object {
                Get-Content -LiteralPath (Join-Path $root "internal/$_/schema.sql") -Raw -Encoding UTF8
            }
            if ($CallbackStationPhysicalPickupHistory) {
                $roles += ' CREATE ROLE v2_event_relay LOGIN NOINHERIT; CREATE ROLE v2_event_projector LOGIN NOINHERIT; CREATE ROLE v2_ops_scope NOLOGIN; CREATE ROLE v2_ops_supervisor NOLOGIN;'
                foreach ($schemaName in @('history','operations')) {
                    $migrations += Get-Content -LiteralPath (Join-Path $root "internal/$schemaName/schema.sql") -Raw -Encoding UTF8
                }
            }
            [IO.File]::WriteAllText((Join-Path $root $schema),($roles + "`n" + ($migrations -join "`n")),[Text.UTF8Encoding]::new($false))
            Invoke-Kube -n $namespace cp $schema "${Name}:/station-pair-db/schema.sql" -c station-pair-postgres | Out-Null
            Invoke-Kube -n $namespace cp internal/voice/callback_station_service.sql "${Name}:/station-pair-db/station-service.sql" -c station-pair-postgres | Out-Null
            if ($stationBrowserNative) {
                Invoke-Kube -n $namespace cp internal/voice/callback_browser_station_link_pilot.sql "${Name}:/station-pair-db/browser-link.sql" -c station-pair-postgres | Out-Null
            }
            if ($CallbackStationRecipientProof) {
                Invoke-Kube -n $namespace cp internal/voice/callback_recipient_eligibility_pilot.sql "${Name}:/station-pair-db/recipient-eligibility.sql" -c station-pair-postgres | Out-Null
            }
            if ($CallbackStationPhysicalCustody) {
                Invoke-Kube -n $namespace cp internal/voice/callback_custody_transfer_pilot.sql "${Name}:/station-pair-db/custody-transfer.sql" -c station-pair-postgres | Out-Null
            }
            if ($CallbackStationPhysicalParkIntake) {
                Invoke-Kube -n $namespace cp internal/voice/callback_physical_park_proof_pilot.sql "${Name}:/station-pair-db/physical-park-proof.sql" -c station-pair-postgres | Out-Null
            }
            if ($CallbackStationPhysicalBridge) {
                Invoke-Kube -n $namespace cp internal/voice/callback_physical_bridge_grant_pilot.sql "${Name}:/station-pair-db/physical-bridge-grant.sql" -c station-pair-postgres | Out-Null
            }
            if ($CallbackStationPhysicalPickup) {
                Invoke-Kube -n $namespace cp internal/voice/callback_physical_pickup_pilot.sql "${Name}:/station-pair-db/physical-pickup.sql" -c station-pair-postgres | Out-Null
            }
            if ($CallbackStationPhysicalConnectedMint) {
                Invoke-Kube -n $namespace cp internal/voice/callback_physical_connected_lease_pilot.sql "${Name}:/station-pair-db/physical-connected-lease.sql" -c station-pair-postgres | Out-Null
                Invoke-Kube -n $namespace cp internal/voice/callback_physical_connected_broker_pilot.sql "${Name}:/station-pair-db/physical-connected-broker.sql" -c station-pair-postgres | Out-Null
            }
            if ($CallbackStationPhysicalEnd -or $CallbackStationPhysicalConnectedEndAuthority -or $joinedConnectedEnd) {
                Invoke-Kube -n $namespace cp internal/voice/callback_physical_end_pilot.sql "${Name}:/station-pair-db/physical-end.sql" -c station-pair-postgres | Out-Null
            }
            if ($CallbackStationPhysicalWrap -or $CallbackStationPhysicalConnectedEndAuthority -or $joinedConnectedEnd) {
                Invoke-Kube -n $namespace cp internal/voice/callback_physical_terminal_wrap_pilot.sql "${Name}:/station-pair-db/physical-wrap.sql" -c station-pair-postgres | Out-Null
            }
            if ($CallbackStationPhysicalConnectedEndAuthority -or $joinedConnectedEnd) {
                Invoke-Kube -n $namespace cp internal/voice/callback_physical_connected_end_pilot.sql "${Name}:/station-pair-db/physical-connected-end.sql" -c station-pair-postgres | Out-Null
            }
            if ($CallbackStationPhysicalEndDispatch) {
                Invoke-Kube -n $namespace cp internal/voice/callback_physical_end_dispatch_pilot.sql "${Name}:/station-pair-db/physical-end-dispatch.sql" -c station-pair-postgres | Out-Null
            }
            if ($CallbackStationPhysicalComplete) {
                Invoke-Kube -n $namespace cp internal/voice/callback_physical_completion_pilot.sql "${Name}:/station-pair-db/physical-complete.sql" -c station-pair-postgres | Out-Null
            }
            if ($CallbackStationPhysicalPickupHistory) {
                Invoke-Kube -n $namespace cp internal/voice/callback_receipt_ingress_pilot.sql "${Name}:/station-pair-db/history-receipts.sql" -c station-pair-postgres | Out-Null
                Invoke-Kube -n $namespace cp internal/history/callback_pickup_qualified_pilot.sql "${Name}:/station-pair-db/history-qualified.sql" -c station-pair-postgres | Out-Null
                Invoke-Kube -n $namespace cp internal/history/callback_pickup_physical_qualified_pilot.sql "${Name}:/station-pair-db/history-physical.sql" -c station-pair-postgres | Out-Null
            }
        }
        $bootstrap = @'
set -eu
test "$(id -u):$(id -g)" = 999:999
export PGPASSWORD="$(cat /station-pair-db-auth/password)" PGOPTIONS='-c client_min_messages=warning'
attempt=0
until pg_isready -h 127.0.0.1 -p 5439 -U station_qa -d postgres -q; do
    attempt=$((attempt + 1))
    test "$attempt" -lt 60
    sleep 0.25
done
database=ppv2_offer_qa_station_pair_physical
createdb -h 127.0.0.1 -p 5439 -U station_qa "$database"
psql -q -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/schema.sql
for migration in 1 2; do
    psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/station-service.sql
    if test __BROWSER__ = 1; then
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/browser-link.sql
    fi
    if test -n '__RECIPIENT_PROOF__'; then
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/recipient-eligibility.sql
    fi
    if test -n '__PHYSICAL_CUSTODY__'; then
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/custody-transfer.sql
    fi
    if test -n '__PARK_INTAKE__'; then
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/physical-park-proof.sql
    fi
    if test -n '__PHYSICAL_BRIDGE__'; then
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/physical-bridge-grant.sql
    fi
    if test -n '__PHYSICAL_PICKUP__'; then
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/physical-pickup.sql
    fi
    if test -n '__CONNECTED_MINT__'; then
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/physical-connected-lease.sql
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/physical-connected-broker.sql
    fi
    if test -n '__PHYSICAL_END__' || test __CONNECTED_END_AUTHORITY__ = 1; then
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/physical-end.sql
    fi
    if test -n '__PHYSICAL_WRAP__' || test __CONNECTED_END_AUTHORITY__ = 1; then
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/physical-wrap.sql
    fi
    if test __CONNECTED_END_AUTHORITY__ = 1; then
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/physical-connected-end.sql
    fi
    if test __PHYSICAL_END_DISPATCH__ = 1; then
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/physical-end-dispatch.sql
    fi
    if test -n '__PHYSICAL_COMPLETE__'; then
        psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f /station-pair-db/physical-complete.sql
    fi
    if test __PICKUP_HISTORY__ = 1; then
        for sql in history-receipts history-qualified history-physical; do
            psql -q -1 -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -f "/station-pair-db/$sql.sql"
        done
    fi
done
if test __CONNECTED_END_AUTHORITY__ = 1; then
    # Bound cold planning in this disposable database before any fixture actor connects.
    psql -q -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" \
        -c 'ALTER DATABASE ppv2_offer_qa_station_pair_physical SET join_collapse_limit TO 1'
    planner_limit="$(psql -At -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d "$database" -c 'SHOW join_collapse_limit')"
    test "$planner_limit" = 1
fi
'@
        $browserFlag = if ($stationBrowserNative) { '1' } else { '0' }
        $recipientProof = [string] $CallbackStationRecipientProof
        $custodyMode = [string] $CallbackStationPhysicalCustody
        $parkIntake = [string] $CallbackStationPhysicalParkIntake
        $physicalBridge = if ($CallbackStationPhysicalBridge -ceq 'native-ack-loss') { 'live' } else { [string] $CallbackStationPhysicalBridge }
        $physicalPickup = [string] $CallbackStationPhysicalPickup
        $connectedMint = [string] $CallbackStationPhysicalConnectedMint
        $connectedBroker = if ($CallbackStationPhysicalConnectedMedia -cin @('adapter-loss','generation-retire','end-after-setup')) { 'live' } else { [string] $CallbackStationPhysicalConnectedMedia }
        $physicalEnd = [string] $CallbackStationPhysicalEnd
        $physicalWrap = [string] $CallbackStationPhysicalWrap
        $physicalComplete = [string] $CallbackStationPhysicalComplete
        $connectedEndAuthority = if ($CallbackStationPhysicalConnectedEndAuthority) { '1' } else { '0' }
        $endDispatch = if ($CallbackStationPhysicalEndDispatch) { '1' } else { '0' }
        $pickupHistory = if ($CallbackStationPhysicalPickupHistory) { '1' } else { '0' }
        $bootstrap = $bootstrap.Replace('__CONNECTED_MINT__',$connectedMint).Replace('__PHYSICAL_END__',$physicalEnd).Replace('__PHYSICAL_WRAP__',$physicalWrap).
            Replace('__PHYSICAL_COMPLETE__',$physicalComplete).Replace('__PICKUP_HISTORY__',$pickupHistory).
            Replace('__CONNECTED_END_AUTHORITY__',$(if ($joinedConnectedEnd) { '1' } else { $connectedEndAuthority })).
            Replace('__PHYSICAL_END_DISPATCH__',$endDispatch)
        $projectorIdentity = @{SystemIdentifier='';DatabaseOID=''}
        if ($projector) {
            $projectorIdentity = Initialize-StationPairInstalledProjector $Name
        } else {
            Invoke-StationRelayPodShell $Name 'station-pair-postgres' ($bootstrap.Replace('__BROWSER__',$browserFlag).Replace('__RECIPIENT_PROOF__',$recipientProof).Replace('__PHYSICAL_CUSTODY__',$custodyMode).Replace('__PARK_INTAKE__',$parkIntake).Replace('__PHYSICAL_BRIDGE__',$physicalBridge).Replace('__PHYSICAL_PICKUP__',$physicalPickup)) | Out-Null
        }
        if ($CallbackStationPhysicalConnectedEndAuthority -or $joinedConnectedEnd) {
            Write-Host 'A fresh connection verified join_collapse_limit=1 on the disposable connected End database.'
        }
        $backend = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /voice-runtime && test ! -e /station-relay-input
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-relay-tools/pair-platform | cut -d ' ' -f 1)" = __SHA__
export V2_CALLBACK_STATION_PHYSICAL_PAIR_TEST=1 V2_CALLBACK_STATION_PHYSICAL_PAIR_MODE=__MODE__
export V2_CALLBACK_OFFER_TEST_DSN="postgres://station_qa:$(cat /station-pair-db-auth/password)@127.0.0.1:5439/__PAIR_DATABASE__?sslmode=disable"
if test __PROJECTOR__ = 1; then
    export V2_CALLBACK_DELIVERY_PROJECTION_QA=1
    export V2_CALLBACK_DELIVERY_PROJECTION_SYSTEM_ID=__PROJECTOR_SYSTEM_ID__
    export V2_CALLBACK_DELIVERY_PROJECTION_DATABASE_OID=__PROJECTOR_DATABASE_OID__
    printf 'Installed-shaped projector clone prepared\n'
fi
if test __PARK_TRANSPORT__ = 1; then
    export V2_CALLBACK_PHYSICAL_PARK_TRANSPORT_QA=1
fi
if test __DELIVERY_TRANSPORT__ = 1; then
    export V2_CALLBACK_PHYSICAL_DELIVERY_TRANSPORT_QA=1
fi
if test __BROWSER__ = 1; then
    export V2_CALLBACK_BROWSER_LINK_PHYSICAL_TEST=1 V2_CALLBACK_BROWSER_LINK_PHYSICAL_MODE=__MODE__
    export V2_CALLBACK_BROWSER_STOP_FILE=/station-pair-control/browser-stop
    export V2_CALLBACK_RECIPIENT_ELIGIBILITY_PHYSICAL='__RECIPIENT_PROOF__'
    export V2_CALLBACK_PHYSICAL_CUSTODY_QA='__PHYSICAL_CUSTODY__'
    export V2_CALLBACK_PHYSICAL_CUSTODY_TRANSFER_QA='__PHYSICAL_TRANSFER__'
    export V2_CALLBACK_PHYSICAL_RECIPIENT_QA='__PHYSICAL_ADMISSION__'
    export V2_CALLBACK_PHYSICAL_PARK_PROOF_QA='__PARK_INTAKE__'
    export V2_CALLBACK_PHYSICAL_BRIDGE_QA='__PHYSICAL_BRIDGE__'
    export V2_CALLBACK_PHYSICAL_PICKUP_QA='__PHYSICAL_PICKUP__'
    export V2_CALLBACK_PHYSICAL_CONNECTED_LEASE_QA='__CONNECTED_MINT__'
    export V2_CALLBACK_PHYSICAL_CONNECTED_BROKER_QA='__CONNECTED_BROKER__'
    export V2_CALLBACK_PHYSICAL_ADAPTER_LOSS_QA='__ADAPTER_LOSS__'
    export V2_CALLBACK_PHYSICAL_GENERATION_RETIRE_QA='__GENERATION_RETIRE__'
    export V2_CALLBACK_PHYSICAL_CONNECTED_END_QA='__CONNECTED_END__'
    export V2_CALLBACK_PHYSICAL_CONNECTED_END_AUTHORITY_QA='__CONNECTED_END_AUTHORITY__'
    export V2_CALLBACK_PHYSICAL_CONNECTED_AGENT_END_QA='__CONNECTED_AGENT_END__'
    export V2_CALLBACK_PHYSICAL_END_QA='__PHYSICAL_END__'
    export V2_CALLBACK_PHYSICAL_END_DISPATCH_QA='__PHYSICAL_END_DISPATCH__'
    export V2_CALLBACK_PHYSICAL_WRAP_QA='__PHYSICAL_WRAP__'
    export V2_CALLBACK_PHYSICAL_WRAP_RECIPIENT_BYE_QA='__PHYSICAL_WRAP_RECIPIENT_BYE__'
    export V2_CALLBACK_PHYSICAL_COMPLETE_QA='__PHYSICAL_COMPLETE__'
    export V2_CALLBACK_PHYSICAL_PICKUP_HISTORY_QA='__PICKUP_HISTORY__'
    exec /station-relay-tools/pair-platform -test.run '^TestCallbackBrowserLinkChromePhysicalPostgres$' -test.v -test.timeout 90s
fi
exec /station-relay-tools/pair-platform -test.run '^TestCallbackStationPhysicalPairPostgres$' -test.v -test.timeout 65s
'@
        $process = Start-StationRelayExec $Name 'station-pair-platform' ($backend.Replace('__SHA__',$sha).Replace('__MODE__',$Mode).
            Replace('__PAIR_DATABASE__',$(if ($projector) { 'poutine_v2' } else { 'ppv2_offer_qa_station_pair_physical' })).
            Replace('__PROJECTOR__',$(if ($projector) { '1' } else { '0' })).
            Replace('__PARK_TRANSPORT__',$(if ($env:V2_CALLBACK_PHYSICAL_PARK_TRANSPORT_QA -ceq '1') { '1' } else { '0' })).
            Replace('__DELIVERY_TRANSPORT__',$(if ($env:V2_CALLBACK_PHYSICAL_DELIVERY_TRANSPORT_QA -ceq '1') { '1' } else { '0' })).
            Replace('__PROJECTOR_SYSTEM_ID__',$projectorIdentity.SystemIdentifier).
            Replace('__PROJECTOR_DATABASE_OID__',$projectorIdentity.DatabaseOID).
            Replace('__BROWSER__',$browserFlag).Replace('__RECIPIENT_PROOF__',$recipientProof).Replace('__PHYSICAL_CUSTODY__',$custodyMode).
            Replace('__PHYSICAL_TRANSFER__',[string]$CallbackStationPhysicalTransfer).
            Replace('__PARK_INTAKE__',$parkIntake).
            Replace('__PHYSICAL_BRIDGE__',$physicalBridge).
            Replace('__PHYSICAL_PICKUP__',$physicalPickup).
            Replace('__CONNECTED_MINT__',$connectedMint).
            Replace('__CONNECTED_BROKER__',$connectedBroker).
            Replace('__ADAPTER_LOSS__',$(if ($CallbackStationPhysicalConnectedMedia -ceq 'adapter-loss') { '1' } else { '' })).
            Replace('__GENERATION_RETIRE__',$(if ($CallbackStationPhysicalConnectedMedia -ceq 'generation-retire') { '1' } else { '' })).
            Replace('__CONNECTED_END__',$(if ($postSetupNativeEnd) { '1' } else { '' })).
            Replace('__CONNECTED_END_AUTHORITY__',$connectedEndAuthority).
            Replace('__CONNECTED_AGENT_END__',[string]$CallbackStationPhysicalConnectedAgentEnd).
            Replace('__PHYSICAL_END__',$physicalEnd).
            Replace('__PHYSICAL_END_DISPATCH__',$endDispatch).
            Replace('__PHYSICAL_WRAP__',$physicalWrap).
            Replace('__PHYSICAL_WRAP_RECIPIENT_BYE__',$(if ($CallbackStationPhysicalWrapRecipientBye) { '1' } else { '' })).
            Replace('__PHYSICAL_COMPLETE__',$physicalComplete).
            Replace('__PICKUP_HISTORY__',$pickupHistory).
            Replace('__PHYSICAL_ADMISSION__',$(if ($CallbackStationPhysicalAdmission) { $CallbackStationPhysicalTransfer } else { '' }))) $log
        return @{Process=$process; Log=$log}
    } finally {
        foreach ($file in @($binary,$schema,$module,$moduleSum)) {
            if (Test-Path -LiteralPath $file -PathType Leaf) { Remove-Item -LiteralPath $file }
        }
    }
}

function Confirm-StationPairDelivery([string] $Name, [string] $Runtime, [string] $Nonce, $Backend, [string] $WitnessScript, $Expected) {
    $submit = $WitnessScript.Replace('__WITNESS__',@'
test ! -e /station-pair-control && test ! -e /station-pair-executor && test ! -e /station-pair-db-auth
awk '$5 == "/station-pair-witness" && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
exec /station-relay-tools/voicewatch station-witness-submit
'@)
    $firstLog = Join-Path $Runtime "$Name-pair-first-witness.log"
    $first = Start-StationRelayExec $Name 'station-witness' $submit $firstLog
    try {
        if (!$first.WaitForExit(8000) -or $first.ExitCode -eq 0 -or (Get-Item -LiteralPath $firstLog).Length -ne 0 -or
            @(Select-String -LiteralPath "$firstLog.err" -SimpleMatch -Pattern 'station pair did not receive an exact durable acknowledgment').Count -ne 1) {
            throw 'The first station witness did not lose the response before receiving any acknowledgment.'
        }
    } finally {
        if (!$first.HasExited) { Stop-Process -Id $first.Id -ErrorAction SilentlyContinue }
        $first.Dispose()
    }
    $digestPattern = '[0-9a-f]{64}'
    $durable = Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_PAIR_TLS_ACK_DROPPED $Nonce ($digestPattern)$" 5
    $exactFacts = @(for ($index=1; $index -le 7; $index++) { $Expected.Groups[$index].Value })
    $factsPattern = [regex]::Escape($exactFacts -join ' ')
    [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_PAIR_DB_RAW $Nonce $factsPattern $($durable.Groups[1].Value)$" 5)
    $second = @(Invoke-StationRelayPodShell $Name 'station-witness' $submit)
    if ($second.Count -ne 1) { throw 'The replacement witness did not receive exactly one response.' }
    $ack = $second[0] | ConvertFrom-Json
    if (($ack.PSObject.Properties.Name -join '|') -cne 'outcome|digest|recordedAt' -or $ack.outcome -cne 'replayed' -or
        $ack.digest -cne $durable.Groups[1].Value -or !(Get-StationRelayMicros $ack.recordedAt)) {
        throw 'The replacement witness did not recover the original digest and receipt timestamp.'
    }
    [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_PAIR_TLS_REPLAY_VERIFIED $Nonce $($ack.digest)$" 5)
    if (!$stationBrowserNative) {
        if (!$Backend.Process.WaitForExit(4000) -or $Backend.Process.ExitCode -ne 0 -or
            @(Select-String -LiteralPath $Backend.Log -Pattern '^--- PASS: TestCallbackStationPhysicalPairPostgres ' -CaseSensitive).Count -ne 1) {
            throw "The independent Platform claim and evidence audit failed. See $($Backend.Log)."
        }
    }
    Write-Output "The first station witness received no response after PostgreSQL committed both facts. A fresh witness recovered digest $($ack.digest) without releasing the held slot."
}

function Confirm-StationPairDeniedAfterPhysicalTransfer([string] $Name, [string] $Runtime, [string] $Nonce, [string] $Attempt,
        $Backend, [string] $WitnessScript, $Native, [string] $CoordinatorSHA) {
    $bridged = $CallbackStationPhysicalBridge -cin @('live','native-ack-loss')
    $witness = @'
test ! -e /station-pair-control && test ! -e /station-pair-executor && test ! -e /station-pair-db-auth
test ! -e /station-custody-transfer && test ! -e /station-custody-transfer-secret
awk '$5 == "/station-pair-witness" && $6 ~ /^ro,/ {found=1} END {exit !found}' /proc/self/mountinfo
'@
    if ($bridged) {
        $uuid = '^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
        if ($Native.Groups.Count -ne 8 -or $Attempt -cnotmatch $uuid -or $Nonce -cnotmatch $uuid -or
            $CoordinatorSHA -cnotmatch '^[0-9a-f]{64}$') { throw 'Invalid physical bridge legacy witness identity.' }
        $fields = @(1..7 | ForEach-Object { $Native.Groups[$_].Value })
        if ($fields[0] -cnotmatch $uuid -or $fields[1] -cnotmatch $uuid -or
            $fields[0] -ceq $fields[1] -or $fields[1] -ceq $Attempt) {
            throw 'Invalid independent native switch or station identity.'
        }
        $numbers = @(foreach ($field in $fields[2..6]) {
            [long] $number = 0
            if ($field -cnotmatch '^[1-9][0-9]*$' -or ![long]::TryParse($field, [ref] $number)) {
                throw 'Invalid independent native sequence or clock.'
            }
            $number
        })
        if ($numbers[3] -le $numbers[0]) { throw 'The independent native terminal does not follow the original Park.' }
        $tagged = @'
test "$(sha256sum /station-relay-tools/terminal-custody-qa | cut -d ' ' -f 1)" = __DRIVER__
export V2_CALLBACK_LEGACY_PAIR_ATTEMPT='__ATTEMPT__'
export V2_CALLBACK_LEGACY_PAIR_NATIVE='__NATIVE__'
exec /station-relay-tools/terminal-custody-qa -test.run '^TestStationPhysicalBridgeRejectsLegacyPair$' -test.v -test.timeout 7s
'@
        $witness += "`n" + $tagged.Replace('__DRIVER__',$CoordinatorSHA).Replace('__ATTEMPT__',$Attempt).Replace('__NATIVE__',($fields -join ' '))
    } else {
        $witness += "`n" + @'
exec /station-relay-tools/voicewatch station-witness-submit
'@
    }
    $submit = $WitnessScript.Replace('__WITNESS__',$witness)
    $log = Join-Path $Runtime "$Name-pair-denied-after-transfer.log"
    $process = Start-StationRelayExec $Name 'station-witness' $submit $log
    try {
        if ($bridged) {
            [void](Wait-StationRelayMarker $process $log "^STATION_LEGACY_BRIDGED_PAIR_DENIED $Attempt $($fields[1]) $($fields[5]) $($fields[6])$" 6)
            Assert-StationExecutorExit $process $log 'TestStationPhysicalBridgeRejectsLegacyPair'
        } else {
            Assert-StationRelayRejected $process $log 'station pair did not receive an exact durable acknowledgment'
            if ((Get-Item -LiteralPath $log).Length -ne 0) { throw 'Station-only delivery revealed a result after ownership transferred.' }
        }
        [void](Wait-StationRelayMarker $Backend.Process $Backend.Log "^STATION_BROWSER_CUSTODY_OLD_P3_DENIED $Nonce $Attempt $($Native.Groups[2].Value) $($Native.Groups[6].Value) $($Native.Groups[7].Value)$" 5)
    } finally {
        if (!$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
        $process.Dispose()
    }
    Write-Output 'The committed transfer preserved held ownership and blocked the exact independent station-only receipt.'
}
