function Get-TimedIVRSwitchSetup {
    @'
test -d /timed-ivr-observer-control/input
cp "$HOME/transfer-qa-credential" /timed-ivr-observer-control/input/esl.new
chmod 0440 /timed-ivr-observer-control/input/esl.new
mv /timed-ivr-observer-control/input/esl.new /timed-ivr-observer-control/input/esl
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /timed-ivr-db-auth/password.new
test "$(wc -c < /timed-ivr-db-auth/password.new)" -eq 64
test "$(cat /timed-ivr-db-auth/password.new)" != "$(cat "$HOME/transfer-qa-credential")"
chmod 0440 /timed-ivr-db-auth/password.new
mv /timed-ivr-db-auth/password.new /timed-ivr-db-auth/password
'@
}

function Add-TimedIVRContainers($Pod, [string] $Image) {
    $postgresImage = 'docker.io/library/postgres:16.16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37'
    $postgres = @'
set -eu
umask 077
until test -r /timed-ivr-db-auth/password; do sleep 1; done
mkdir -m 700 /qa-db/data
initdb -D /qa-db/data -U station_qa --auth=scram-sha-256 --pwfile=/timed-ivr-db-auth/password --no-locale >/dev/null
exec postgres -D /qa-db/data -h 127.0.0.1 -p 5439 -k /qa-db
'@
    $layout = @'
set -eu
umask 027
for directory in /timed-ivr-observer-control/input /timed-ivr-observer-tls/input; do
  mkdir "$directory"
  chmod 2750 "$directory"
  test "$(stat -c %u:%g:%a "$directory")" = 65532:65532:2750
done
'@
    $observer = @'
set -eu
for attempt in $(seq 1 125); do
  if test -r /timed-ivr-observer-control/esl && test -r /timed-ivr-observer-control/binding &&
     test -r /voice-ingress-tls/ca.crt && test -r /voice-ingress-tls/tls.crt && test -r /voice-ingress-tls/tls.key; then
    export ESL_PASSWORD="$(cat /timed-ivr-observer-control/esl)"
    export VOICE_BINDING_GENERATION="$(cat /timed-ivr-observer-control/binding)"
    exec /opt/freeswitch/bin/voicewatch run
  fi
  sleep 1
done
echo 'The disposable timed IVR observer configuration was not staged.' >&2
exit 1
'@
    $security = { param($id) @{runAsNonRoot=$true;runAsUser=$id;runAsGroup=$id;allowPrivilegeEscalation=$false;
        readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}} }
    $Pod.spec.activeDeadlineSeconds = 210
    $Pod.spec.terminationGracePeriodSeconds = 8
    $Pod.spec.shareProcessNamespace = $false
    $Pod.spec.volumes += @(
        @{name='timed-ivr-db-auth';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='timed-ivr-db';emptyDir=@{sizeLimit='256Mi'}},
        @{name='timed-ivr-observer-control';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='timed-ivr-observer-tls';emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='timed-ivr-observer-journal';emptyDir=@{sizeLimit='24Mi'}}
    )
    foreach ($volume in @('timed-ivr-db-auth','timed-ivr-observer-control','timed-ivr-observer-tls')) {
        $Pod.spec.containers[0].volumeMounts += @{name=$volume;mountPath="/$volume"}
    }
    $Pod.spec.initContainers = @(@{
        name='timed-ivr-layout';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$layout.Replace("`r`n","`n"))
        securityContext=(& $security 65532)
        volumeMounts=@(@{name='timed-ivr-observer-control';mountPath='/timed-ivr-observer-control'},
            @{name='timed-ivr-observer-tls';mountPath='/timed-ivr-observer-tls'})
    })
    $Pod.spec.containers += @(
        @{
            name='timed-ivr-postgres';image=$postgresImage;imagePullPolicy='Never';command=@('/bin/sh','-ec',$postgres.Replace("`r`n","`n"))
            env=@(@{name='HOME';value='/qa-db'},@{name='TMPDIR';value='/qa-db'})
            securityContext=(& $security 999)
            readinessProbe=@{exec=@{command=@('pg_isready','-h','127.0.0.1','-p','5439','-U','station_qa','-d','postgres')};periodSeconds=2;timeoutSeconds=2}
            resources=@{requests=@{cpu='100m';memory='80Mi'};limits=@{cpu='1';memory='256Mi'}}
            volumeMounts=@(@{name='timed-ivr-db-auth';mountPath='/timed-ivr-db-auth';readOnly=$true},@{name='timed-ivr-db';mountPath='/qa-db'})
        },
        @{
            name='timed-ivr-observer';image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$observer.Replace("`r`n","`n"))
            env=@(@{name='VOICE_INGRESS_ADDRESS';valueFrom=@{fieldRef=@{fieldPath='status.podIP'}}})
            securityContext=(& $security 65533)
            resources=@{requests=@{cpu='40m';memory='24Mi'};limits=@{cpu='300m';memory='96Mi'}}
            volumeMounts=@(
                @{name='timed-ivr-observer-control';mountPath='/timed-ivr-observer-control';subPath='input';readOnly=$true},
                @{name='timed-ivr-observer-tls';mountPath='/voice-ingress-tls';subPath='input';readOnly=$true},
                @{name='timed-ivr-observer-journal';mountPath='/voice-observations'}
            )
        }
    )
}

function Assert-TimedIVRContainers($Pod, [string] $Digest) {
    $identities = @{
        'timed-ivr-layout'=@{id=65532;digest=$Digest;mounts='timed-ivr-observer-control|timed-ivr-observer-tls'}
        'timed-ivr-observer'=@{id=65533;digest=$Digest;mounts='timed-ivr-observer-control|timed-ivr-observer-tls|timed-ivr-observer-journal'}
        'timed-ivr-postgres'=@{id=999;digest='sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37';mounts='timed-ivr-db-auth|timed-ivr-db'}
    }
    if ($Pod.spec.initContainers.Count -ne 1 -or $Pod.spec.securityContext.fsGroup -ne 65532) {
        throw 'The disposable timed IVR isolation layout changed.'
    }
    foreach ($name in $identities.Keys) {
        $expected = $identities[$name]
        $config = @(@($Pod.spec.initContainers) + @($Pod.spec.containers) | Where-Object name -CEQ $name)
        $actual = @(@($Pod.status.initContainerStatuses) + @($Pod.status.containerStatuses) | Where-Object name -CEQ $name)
        if ($config.Count -ne 1 -or $actual.Count -ne 1) { throw "Expected one exact timed IVR actor $name." }
        $actor = $config[0]
        $security = $actor.securityContext
        if ($actual[0].imageID -cnotlike "*@$($expected.digest)" -or $actual[0].restartCount -ne 0 -or
            $actor.imagePullPolicy -cne 'Never' -or $actor.ports -or $actor.envFrom -or $actor.volumeDevices -or
            $security.runAsUser -ne $expected.id -or $security.runAsGroup -ne $expected.id -or !$security.runAsNonRoot -or
            !$security.readOnlyRootFilesystem -or $security.allowPrivilegeEscalation -ne $false -or
            $security.capabilities.add -or $security.capabilities.drop -notcontains 'ALL' -or
            ($actor.volumeMounts.name -join '|') -cne $expected.mounts) {
            throw "The disposable timed IVR actor $name has unexpected authority or an unpinned image."
        }
        if ($name -ceq 'timed-ivr-layout') {
            if (!$actual[0].state.terminated -or $actual[0].state.terminated.exitCode -ne 0) { throw 'Timed IVR layout did not exit successfully.' }
        } elseif (!$actual[0].ready -or !$actor.volumeMounts[0].readOnly) {
            throw "The disposable timed IVR actor $name was not ready with read-only credentials."
        }
        if ($name -ceq 'timed-ivr-observer' -and (!$actor.volumeMounts[1].readOnly -or
            $actor.volumeMounts[0].subPath -cne 'input' -or $actor.volumeMounts[1].subPath -cne 'input' -or
            $actor.volumeMounts[1].mountPath -cne '/voice-ingress-tls' -or $actor.volumeMounts[2].readOnly -or
            $actor.env.Count -ne 1 -or $actor.env[0].name -cne 'VOICE_INGRESS_ADDRESS' -or
            $actor.env[0].valueFrom.fieldRef.fieldPath -cne 'status.podIP')) {
            throw 'The timed IVR observer credential, journal or Pod-IP trust boundary changed.'
        }
    }
}

function Start-TimedIVRActor([string] $Name, [string] $Script, [string] $Log) {
    $body = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n")))
    $arguments = @('--kubeconfig',$kubeconfig,'--context',$context,'-n',$namespace,'--request-timeout=150s',
        'exec',$Name,'-c','voice-switch','--','sh','-ec',("`"printf %s $body | base64 -d | sh -se`""))
    $child = Start-Process -FilePath $kubectl -ArgumentList $arguments -WindowStyle Hidden -PassThru `
        -RedirectStandardOutput $Log -RedirectStandardError "$Log.err"
    $null = $child.Handle
    $child
}

function Invoke-TimedIVRPodScript([string] $Name, [string] $Container, [string] $Script) {
    $body = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n")))
    $arguments = @('-n',$namespace,'exec',$Name,'-c',$Container,'--','sh','-ec',"printf %s $body | base64 -d | sh -se")
    Invoke-Kube @arguments
}

function Wait-TimedIVRMarker($Actor, [string] $Log, [string] $Pattern, [DateTime] $By) {
    do {
        $match = Select-String -LiteralPath $Log -Pattern $Pattern -CaseSensitive | Select-Object -First 1
        if ($match) { return $match.Matches[0] }
        if ($Actor.HasExited) { break }
        Start-Sleep -Milliseconds 50
    } while ([DateTime]::UtcNow -lt $By)
    throw "The timed IVR actor did not emit $Pattern. See $Log and $Log.err."
}

function Assert-TimedIVRActorExit($Actor, [string] $Log, [string] $TestName) {
    if (!$Actor.WaitForExit(12000) -or $Actor.ExitCode -ne 0 -or
        !(Select-String -LiteralPath $Log -Pattern ('^--- PASS: ' + $TestName + '(?: |$)') -CaseSensitive -Quiet)) {
        throw "The timed IVR test $TestName did not pass. See $Log and $Log.err."
    }
}

function Initialize-TimedIVRDatabase([string] $Name, [string] $Schema) {
    $databaseRoles = 'CREATE ROLE v2_schema_owner NOLOGIN; CREATE ROLE v2_operator NOLOGIN; CREATE ROLE v2_identity NOLOGIN; CREATE ROLE v2_routing NOLOGIN; CREATE ROLE v2_workflow NOLOGIN; CREATE ROLE v2_chat NOLOGIN;'
    $migrations = @('identity','routing','workflowauthor','voice') | ForEach-Object {
        Get-Content -LiteralPath (Join-Path $root "internal/$_/schema.sql") -Raw -Encoding UTF8
    }
    [IO.File]::WriteAllText((Join-Path $root $Schema),($databaseRoles + "`n" + ($migrations -join "`n")),[Text.UTF8Encoding]::new($false))
    Invoke-Kube -n $namespace cp $Schema "${Name}:/qa-db/schema.sql" -c timed-ivr-postgres | Out-Null
    $initialize = @'
set -eu
export PGPASSWORD="$(cat /timed-ivr-db-auth/password)"
createdb -h 127.0.0.1 -p 5439 -U station_qa ppv2_offer_qa_timed_ivr
psql -X -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d ppv2_offer_qa_timed_ivr -f /qa-db/schema.sql >/qa-db/schema.log
'@
    Invoke-TimedIVRPodScript $Name 'timed-ivr-postgres' $initialize | Out-Null
}

function Confirm-TimedIVRParks($Native, $Platform, [string] $NativeLog, [string] $PlatformLog,
    [string] $Phase, [string] $UUID, [DateTime] $By) {
    $nativePark = Wait-TimedIVRMarker $Native $NativeLog "^TIMED_IVR_NATIVE_PARK $Phase ($UUID) ($UUID) ([1-9][0-9]*)$" $By
    $platformPark = Wait-TimedIVRMarker $Platform $PlatformLog "^TIMED_IVR_PLATFORM_PARK $Phase ($UUID) ($UUID) ([1-9][0-9]*) ([1-9][0-9]*)$" $By
    $core = $nativePark.Groups[1].Value
    $leg = $nativePark.Groups[2].Value
    $park = [Int64]$nativePark.Groups[3].Value
    if ($core -cne $platformPark.Groups[1].Value -or $leg -cne $platformPark.Groups[2].Value -or
        $park -ne [Int64]$platformPark.Groups[3].Value -or [Int64]$platformPark.Groups[4].Value -ne ($park + 20000000)) {
        throw "Independent native Park and persisted observer arrival did not match for $Phase."
    }
    @{core=$core;leg=$leg;park=$park}
}

function Invoke-TimedIVRQualification($Pod, [string] $Runtime, [string] $NativeBinary, [string] $NativeSHA, [string] $Digest) {
    $name = $Pod.metadata.name
    $podIP = $Pod.status.podIP
    if ($podIP -cnotmatch '^(10\.|172\.(1[6-9]|2[0-9]|3[01])\.|192\.168\.)([0-9]{1,3}\.)?[0-9]{1,3}\.[0-9]{1,3}$' -or
        [Net.IPAddress]::Parse($podIP).AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork) {
        throw 'The timed IVR listener requires the exact private IPv4 Pod address.'
    }
    $platformBinary = "bin/projectpoutine-v2/$name-platform-linux"
    $schema = "bin/projectpoutine-v2/$name-timed-ivr-schema.sql"
    $nativeLog = Join-Path $Runtime "$name-native.log"
    $platformLog = Join-Path $Runtime "$name-platform.log"
    $observerLog = Join-Path $Runtime "$name-observer.log"
    $actors = @()
    try {
        & go.exe test '-tags=callbackstationqa,timedivrqa' -c -trimpath -o $platformBinary ./cmd/platform
        if ($LASTEXITCODE -ne 0) { throw 'Could not compile the tagged timed IVR Platform fixture.' }
        $platformSHA = (Get-FileHash -LiteralPath $platformBinary -Algorithm SHA256).Hash.ToLowerInvariant()
        Invoke-Kube -n $namespace cp $platformBinary "${name}:/voice-runtime/timed-ivr-platform" -c voice-switch | Out-Null
        Invoke-Kube -n $namespace cp $NativeBinary "${name}:/voice-runtime/timed-ivr-native" -c voice-switch | Out-Null
        Initialize-TimedIVRDatabase $name $schema
        $minimum = [DateTime]::UtcNow.AddSeconds(15)
        $boundary = $minimum.AddTicks(-($minimum.Ticks % [TimeSpan]::TicksPerMinute)).AddMinutes(1)
        $boundaryText = $boundary.ToString("yyyy-MM-dd'T'HH:mm:ss'Z'", [Globalization.CultureInfo]::InvariantCulture)
        $boundaryMicros = ([DateTimeOffset]$boundary).ToUnixTimeMilliseconds() * 1000L
        $platformScript = @'
set -eu
test "$(id -u)" -eq 65532
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /voice-runtime/timed-ivr-platform | cut -d ' ' -f 1)" = __SHA__
chmod 0500 /voice-runtime/timed-ivr-platform
export V2_TIMED_IVR_QA=1 V2_TIMED_IVR_POD_IP=__POD_IP__ V2_IVR_TIMED_QA_BOUNDARY=__BOUNDARY__
export V2_CALLBACK_OFFER_TEST_DSN="postgres://station_qa:$(cat /timed-ivr-db-auth/password)@127.0.0.1:5439/ppv2_offer_qa_timed_ivr?sslmode=disable"
exec /voice-runtime/timed-ivr-platform -test.run '^TestTimedIVRPlatformPostgres$' -test.v -test.timeout 120s
'@
        $platform = Start-TimedIVRActor $name $platformScript.Replace('__SHA__',$platformSHA).Replace('__POD_IP__',$podIP).Replace('__BOUNDARY__',$boundaryText) $platformLog
        $actors += $platform
        $uuid = '[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}'
        $startBy = [DateTime]::UtcNow.AddSeconds(10)
        $ready = Wait-TimedIVRMarker $platform $platformLog "^TIMED_IVR_PLATFORM_READY ($uuid)$" $startBy
        $binding = $ready.Groups[1].Value
        $null = Wait-TimedIVRMarker $platform $platformLog "^TIMED_IVR_PLATFORM_OBSERVER_OPEN $binding ($uuid)$" $startBy
        $nativeScript = @'
set -eu
test "$(id -u)" -eq 65532
test "$(sha256sum /voice-runtime/timed-ivr-native | cut -d ' ' -f 1)" = __SHA__
chmod 0500 /voice-runtime/timed-ivr-native
export V2_IVR_TIMED_QA=1 V2_IVR_TIMED_QA_SYNC=1 V2_IVR_TIMED_QA_BOUNDARY=__BOUNDARY__
export V2_IVR_TIMED_QA_PASSWORD="$(cat /voice-runtime/transfer-qa-credential)"
exec /voice-runtime/timed-ivr-native -test.run '^TestNativeTimedIVRQualification$' -test.v -test.timeout 110s
'@
        $native = Start-TimedIVRActor $name $nativeScript.Replace('__SHA__',$NativeSHA).Replace('__BOUNDARY__',$boundaryText) $nativeLog
        $actors += $native
        $null = Wait-TimedIVRMarker $native $nativeLog "^TIMED_IVR_NATIVE_READY $boundaryMicros$" $boundary.AddSeconds(-1)

        $open = Confirm-TimedIVRParks $native $platform $nativeLog $platformLog 'open' $uuid $boundary.AddSeconds(5)
        if ($open.park -ge $boundaryMicros) { throw 'The open synthetic caller did not actually park before the boundary.' }
        $openPair = "$($open.core) $($open.leg)"
        $play = Wait-TimedIVRMarker $native $nativeLog "^TIMED_IVR_NATIVE_PLAYBACK $openPair ($uuid) ([1-9][0-9]*) ([1-9][0-9]*) ([1-9][0-9]*)$" $boundary.AddSeconds(12)
        $arm = Wait-TimedIVRMarker $platform $platformLog "^TIMED_IVR_PLATFORM_MENU_ARMED $openPair ($uuid) ([1-9][0-9]*)$" $boundary.AddSeconds(12)
        $menu = $arm.Groups[1].Value
        $digit = Wait-TimedIVRMarker $native $nativeLog "^TIMED_IVR_NATIVE_DIGIT $openPair $menu ([1-9][0-9]*) ([1-9][0-9]*) ([0-9]+) ([0-9]+)$" $boundary.AddSeconds(12)
        if ([Int64]$play.Groups[2].Value -lt $boundaryMicros -or
            [Int64]$arm.Groups[2].Value -lt [Int64]$play.Groups[3].Value -or
            [Int64]$digit.Groups[1].Value -lt [Int64]$arm.Groups[2].Value -or
            [int]$play.Groups[4].Value -lt 12 -or $menu -ceq $play.Groups[1].Value) {
            throw 'Native playback and Menu did not follow the exact persisted timed IVR order.'
        }
        $null = Wait-TimedIVRMarker $platform $platformLog "^TIMED_IVR_PLATFORM_PHASE_VERIFIED open $openPair$" $boundary.AddSeconds(15)
        Invoke-TimedIVRPodScript $name 'voice-switch' 'touch /voice-runtime/timed-ivr-open-checked' | Out-Null

        $closed = Confirm-TimedIVRParks $native $platform $nativeLog $platformLog 'closed' $uuid $boundary.AddSeconds(24)
        if ($closed.park -lt $boundaryMicros -or $closed.core -cne $open.core -or $closed.leg -ceq $open.leg) {
            throw 'The closed synthetic caller did not park after cutoff on the same switch with its own leg.'
        }
        $closedPair = "$($closed.core) $($closed.leg)"
        $null = Wait-TimedIVRMarker $platform $platformLog "^TIMED_IVR_PLATFORM_PHASE_VERIFIED closed $closedPair$" $boundary.AddSeconds(30)
        Invoke-TimedIVRPodScript $name 'voice-switch' 'touch /voice-runtime/timed-ivr-closed-checked' | Out-Null
        $endBy = $boundary.AddSeconds(48)
        $null = Wait-TimedIVRMarker $native $nativeLog "^TIMED_IVR_NATIVE_TERMINAL open $openPair [1-9][0-9]*$" $endBy
        $null = Wait-TimedIVRMarker $native $nativeLog "^TIMED_IVR_NATIVE_TERMINAL closed $closedPair [1-9][0-9]*$" $endBy
        $null = Wait-TimedIVRMarker $platform $platformLog "^TIMED_IVR_PLATFORM_VERIFIED $binding$" $endBy
        Assert-TimedIVRActorExit $native $nativeLog 'TestNativeTimedIVRQualification'
        Assert-TimedIVRActorExit $platform $platformLog 'TestTimedIVRPlatformPostgres'

        $statusScript = @'
set -eu
export VOICE_BINDING_GENERATION="$(cat /timed-ivr-observer-control/binding)"
exec /opt/freeswitch/bin/voicewatch delivery-status
'@
        $drainBy = [DateTime]::UtcNow.AddSeconds(5)
        do {
            $observer = Invoke-TimedIVRPodScript $name 'timed-ivr-observer' $statusScript
            $delivery = $observer | ConvertFrom-Json
            if ($delivery.enabled -and $delivery.observing -and $delivery.pending -eq 0) { break }
            Start-Sleep -Milliseconds 100
        } while ([DateTime]::UtcNow -lt $drainBy)
        $observer | Set-Content -LiteralPath $observerLog -Encoding UTF8
        if (!$delivery.enabled -or !$delivery.observing -or $delivery.pending -ne 0) {
            throw "The isolated timed IVR observer did not drain every receipt. See $observerLog."
        }
        $channels = Invoke-TimedIVRPodScript $name 'voice-switch' '/opt/freeswitch/bin/fs_cli -n -x "show channels count" voice-switch'
        if ($channels -notcontains '0 total.') { throw 'The disposable timed IVR switch did not drain its channels.' }
        Get-Content -LiteralPath $nativeLog,$platformLog
        Write-Output "Timed IVR candidate $Digest. Native fixture SHA-256 $NativeSHA. Platform fixture SHA-256 $platformSHA."
        Write-Output "TIMED_IVR_QUALIFICATION_VERIFIED $binding $boundaryText"
    } finally {
        foreach ($actor in $actors) {
            if (!$actor.HasExited) { Stop-Process -Id $actor.Id -ErrorAction SilentlyContinue }
            $actor.Dispose()
        }
        foreach ($path in @($platformBinary,$schema)) {
            if (Test-Path -LiteralPath $path -PathType Leaf) { Remove-Item -LiteralPath $path }
        }
    }
}
