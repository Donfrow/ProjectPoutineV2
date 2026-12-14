function Add-RecipientAdmissionProvenance($Pod, [string] $Image, [switch] $PhysicalPark) {
    $volumes = @{
        'recipient-admission-plan' = @('/station-recipient-admission-plan','1Mi')
        'recipient-admission-auth' = @('/station-recipient-admission-auth','1Mi')
        'recipient-admission-control' = @('/station-recipient-admission','1Mi')
        'recipient-admission-evidence' = @('/station-recipient-admission-evidence','1Mi')
        'recipient-admission-tools' = @('/station-recipient-admission-tools','32Mi')
    }
    foreach ($name in ($volumes.Keys | Sort-Object)) {
        $Pod.spec.volumes += @{name=$name;emptyDir=@{medium='Memory';sizeLimit=$volumes[$name][1]}}
        $Pod.spec.containers[0].volumeMounts += @{
            name=$name;mountPath=$volumes[$name][0];readOnly=($name -in @('recipient-admission-control','recipient-admission-evidence') -or
                ($PhysicalPark -and $name -ceq 'recipient-admission-plan'))
        }
    }
    $roles = @(
        @{name='station-recipient-broker';uid=65539;read=@('plan','auth','tools');write=@('control','evidence')},
        @{name='station-recipient-reader';uid=65534;read=@('plan','control','tools');write=@()},
        @{name='station-recipient-inspect';uid=65535;read=@('plan','evidence','tools');write=@()}
    )
    foreach ($role in $roles) {
        $mounts = @(foreach ($kind in ($role.read + $role.write)) {
            $volume = 'recipient-admission-' + $kind
            @{name=$volume;mountPath=$volumes[$volume][0];readOnly=$kind -cin $role.read}
        })
        $Pod.spec.containers += @{
            name=$role.name;image=$Image;imagePullPolicy='Never';command=@('/bin/sh','-ec','exec sleep 135')
            securityContext=@{runAsUser=$role.uid;runAsGroup=65532;runAsNonRoot=$true;readOnlyRootFilesystem=$true;
                allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}}
            resources=@{requests=@{cpu='25m';memory='8Mi'};limits=@{cpu='250m';memory='64Mi'}}
            volumeMounts=$mounts
        }
    }
    if ($PhysicalPark) {
        $Pod.spec.volumes += @{name='recipient-park-pins';emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
        $pinMount = @{name='recipient-park-pins';mountPath='/station-recipient-park-pins';readOnly=$true}
        $Pod.spec.containers[0].volumeMounts += @{name=$pinMount.name;mountPath=$pinMount.mountPath}
        foreach ($name in @('station-terminal-writer','station-terminal-inspect','station-relay')) {
            $actor = $Pod.spec.containers | Where-Object { $_.name -ceq $name }
            $actor.volumeMounts += $pinMount
        }
        $relay = $Pod.spec.containers | Where-Object { $_.name -ceq 'station-relay' }
        $relay.volumeMounts += @(
            @{name='recipient-admission-plan';mountPath='/station-recipient-admission-plan'},
            @{name='recipient-admission-evidence';mountPath='/station-recipient-admission-evidence';readOnly=$true}
        )
    }
}

function Assert-RecipientAdmissionProvenance($Pod) {
    $expected = @{
        'station-recipient-broker' = @{uid=65539;ro=@('auth','plan','tools');rw=@('control','evidence')}
        'station-recipient-reader' = @{uid=65534;ro=@('control','plan','tools');rw=@()}
        'station-recipient-inspect' = @{uid=65535;ro=@('evidence','plan','tools');rw=@()}
    }
    foreach ($name in $expected.Keys) {
        $actor = @($Pod.spec.containers | Where-Object name -CEQ $name)
        if ($actor.Count -ne 1) { throw "Missing exact isolated recipient role $name." }
        $role = $expected[$name]
        $security = $actor[0].securityContext
        $read = @($actor[0].volumeMounts | Where-Object readOnly | ForEach-Object name | Sort-Object)
        $write = @($actor[0].volumeMounts | Where-Object { !$_.readOnly } | ForEach-Object name | Sort-Object)
        $expectedRead = @($role.ro | ForEach-Object { 'recipient-admission-' + $_ })
        if ($CallbackStationPhysicalPickup -and $name -ceq 'station-recipient-reader') {
            $expectedRead = @('physical-pickup-audit','physical-pickup-recipient-tls') + $expectedRead
        }
        if ($security.runAsUser -ne $role.uid -or $security.runAsGroup -ne 65532 -or !$security.runAsNonRoot -or
            !$security.readOnlyRootFilesystem -or $security.allowPrivilegeEscalation -ne $false -or
            $security.capabilities.drop -cnotcontains 'ALL' -or $security.capabilities.add -or $actor[0].ports -or
            ($read -join '|') -cne ($expectedRead -join '|') -or
            ($write -join '|') -cne (($role.rw | ForEach-Object { 'recipient-admission-' + $_ }) -join '|')) {
            throw "Unexpected identity or mounts for isolated recipient role $name."
        }
    }
}

function Start-RecipientAdmissionProvenance($Pod, [string] $Runtime, [string] $Binary, [string] $SHA, [switch] $Park, [switch] $RelayPlan) {
    $name = $Pod.metadata.name
    $tool = '/station-recipient-admission-tools/voicewatch'
    Invoke-Kube -n $namespace cp $Binary "${name}:$tool" -c voice-switch | Out-Null
    $setup = @'
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test "$(sha256sum /station-recipient-admission-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
chmod 0550 /station-recipient-admission-tools/voicewatch
mkdir -m 2750 __PIN_DIR__ /station-recipient-admission-auth/input
install -m 0440 /voice-runtime/station-recipient-admission-key /station-recipient-admission-auth/input/admission-key
install -m 0440 /voice-runtime/transfer-qa-credential /station-recipient-admission-auth/input/esl-password
public_key="$(/station-recipient-admission-tools/voicewatch station-recipient-admission-public-key)"
printf '%s' "$public_key" > __PIN_DIR__/public-key
grep -Eq '^[a-f0-9]{64}$' __PIN_DIR__/public-key
chmod 0440 __PIN_DIR__/public-key
'@
    $pinDirectory = if ($RelayPlan) { '/station-recipient-park-pins/input' } else { '/station-recipient-admission-plan/input' }
    Invoke-RecipientAdmissionPodShell $name 'voice-switch' ($setup.Replace('__SHA__',$sha).Replace('__PIN_DIR__',$pinDirectory)) | Out-Null
    $shell = @'
set -eu
test "$(id -u):$(id -g)" = __UID__:65532
test ! -e /voice-runtime && test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum /station-recipient-admission-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
if [ __PARK__ = 0 ]; then
    attempt=0
    until test -s /station-recipient-admission-plan/input/scope.json; do
        attempt=$((attempt + 1))
        test "$attempt" -lt 1000
        sleep 0.03
    done
fi
exec /station-recipient-admission-tools/voicewatch __ACTION__
'@
    $actors = @()
    try {
        foreach ($role in @(
            @{container='station-recipient-broker';uid=65539;action='station-recipient-admission-broker'},
            @{container='station-recipient-reader';uid=65534;action='station-recipient-admission-read'}
        )) {
            $log = Join-Path $Runtime "$name-$($role.container).log"
            $action = if ($Park) { $role.action + '-park' } else { $role.action }
            if ($CallbackStationPhysicalBridge -and $role.container -ceq 'station-recipient-reader') {
                $action = 'station-recipient-admission-read-bridge-media'
            }
            $roleShell = $shell
            if ($CallbackStationPhysicalPickup -and $role.container -ceq 'station-recipient-reader') {
                $roleShell = "export V2_CALLBACK_PHYSICAL_PICKUP_MEDIA=1`n$roleShell"
                if ($CallbackStationPhysicalConnectedMedia -cin @('live','adapter-loss','generation-retire','end-after-setup')) { $roleShell = "export V2_CALLBACK_PHYSICAL_CONNECTED_MEDIA=1`n$roleShell" }
                if ($CallbackStationPhysicalPickup -ceq 'one-way') { $roleShell = "export V2_CALLBACK_PHYSICAL_PICKUP_ONE_WAY=1`n$roleShell" }
                if ($naturalPhysicalWrap) { $roleShell = "export V2_CALLBACK_PHYSICAL_RECIPIENT_BYE=1`n$roleShell" }
            }
            $body = ConvertTo-RecipientAdmissionShell ($roleShell.Replace('__UID__',"$($role.uid)").Replace('__SHA__',$sha).
                Replace('__ACTION__',$action).Replace('__PARK__',$(if ($Park) { '1' } else { '0' })))
            $args = @('--kubeconfig',('"' + $kubeconfig + '"'),'--context',$context,'-n',$namespace,'--request-timeout=70s',
                'exec',$name,'-c',$role.container,'--','sh','-ec',('"' + $body + '"'))
            $process = Start-Process -FilePath $kubectl -ArgumentList $args -WindowStyle Hidden -PassThru `
                -RedirectStandardOutput $log -RedirectStandardError "$log.err"
            $null = $process.Handle
            $actors += @{Container=$role.container;Process=$process;Log=$log}
        }
        return @{Actors=$actors;Digest=$sha}
    } catch {
        Stop-RecipientAdmissionProvenance $actors
        throw
    }
}

function ConvertTo-RecipientAdmissionShell([string] $Script) {
    $base64 = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($Script.Replace("`r`n","`n")))
    return "printf %s $base64 | base64 -d | sh -se"
}

function Invoke-RecipientAdmissionPodShell([string] $Name, [string] $Container, [string] $Script) {
    $arguments = @('-n',$namespace,'exec',$Name,'-c',$Container,'--','sh','-ec',(ConvertTo-RecipientAdmissionShell $Script))
    Invoke-Kube @arguments
}

function Stop-RecipientAdmissionProvenance($Actors) {
    foreach ($actor in $Actors) {
        if (!$actor.Process.HasExited) { Stop-Process -Id $actor.Process.Id -ErrorAction SilentlyContinue }
        $actor.Process.Dispose()
    }
}

function Confirm-RecipientAdmissionProvenance([string] $Name, $Run, [string] $Case) {
    $reader = $Run.Actors | Where-Object Container -CEQ 'station-recipient-reader'
    $broker = $Run.Actors | Where-Object Container -CEQ 'station-recipient-broker'
    if ($Case -ceq 'late') {
        Invoke-RecipientAdmissionPodShell $Name 'station-recipient-inspect' `
            'test ! -e /station-recipient-admission-evidence/store/receipt.json' | Out-Null
        if (Select-String -LiteralPath $reader.Log -Pattern '^\{' -Quiet) { throw 'The late recipient emitted a receipt.' }
        return
    }
    if (!$reader.Process.WaitForExit(3500) -or $reader.Process.ExitCode -ne 0) {
        throw "The original recipient reader did not drain its exact SIP dialog. See $($reader.Log)."
    }
    $readLog = @(Get-Content -LiteralPath $reader.Log)
    $receipt = @($readLog -cmatch '^\{')
    $brokerMarker = if ($Case -ceq 'park') { '^STATION_RECIPIENT_PARK_BROKER_LISTENING$' } else { '^STATION_RECIPIENT_ADMISSION_BROKER_READY ' }
    if ($receipt.Count -ne 1 -or @($readLog -cmatch '^STATION_RECIPIENT_ADMISSION_DRAINED ').Count -ne 1 -or
        @(Get-Content -LiteralPath $broker.Log | Where-Object { $_ -cmatch $brokerMarker }).Count -ne 1) {
        throw 'The isolated roles did not produce one exact receipt and drain the original dialog.'
    }
    $inspect = @'
set -eu
test "$(id -u):$(id -g)" = 65535:65532
test ! -e /voice-runtime && test ! -e /station-recipient-admission-auth && test ! -e /station-recipient-admission/control
test "$(sha256sum /station-recipient-admission-tools/voicewatch | cut -d ' ' -f 1)" = __SHA__
awk '$5 == "/station-recipient-admission-evidence" && $6 ~ /^ro,/ {seen=1} END {exit !seen}' /proc/self/mountinfo
exec /station-recipient-admission-tools/voicewatch station-recipient-admission-inspect
'@
    if ($Case -ceq 'park') { $inspect = $inspect.Replace('station-recipient-admission-inspect','station-recipient-admission-inspect-park') }
    $recovered = @(Invoke-RecipientAdmissionPodShell $Name 'station-recipient-inspect' ($inspect.Replace('__SHA__',$Run.Digest)))
    if ($recovered.Count -ne 1 -or $recovered[0] -cne $receipt[0]) {
        throw 'The isolated public-key inspector did not recover the exact original signed receipt.'
    }
    Write-Output 'The independent public-key inspector recovered the same signed native receipt after the original SIP dialog drained.'
}
