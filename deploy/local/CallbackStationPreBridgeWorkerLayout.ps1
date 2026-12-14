function New-CallbackStationPreBridgeWorkerTemplate {
    [CmdletBinding(DefaultParameterSetName='Installed')]
    param(
        [Parameter(Mandatory)] $Template,
        [Parameter(Mandatory)][ValidatePattern('\A(?-i:callback-station-delivery-[a-f0-9]{10})\z')][string] $DeliveryCredentialScope,
        [Parameter(Mandatory,ParameterSetName='Installed')][ValidatePattern('\A(?-i:callback-station-custody-[a-f0-9]{10})\z')][string] $CustodyClaim,
        [Parameter(Mandatory,ParameterSetName='Installed')][ValidatePattern('\A(?-i:callback-station-recipient-evidence-[a-f0-9]{10})\z')][string] $RecipientEvidenceClaim,
        [Parameter(Mandatory,ParameterSetName='Installed')][ValidatePattern('\A(?-i:callback-station-park-proof-[a-f0-9]{10})\z')][string] $ParkProofClaim,
        [Parameter(Mandatory,ParameterSetName='Qualification')][switch] $Qualification
    )

    $candidate = ConvertTo-Json -InputObject $Template -Depth 45 -Compress | ConvertFrom-Json
    $spec = $candidate.spec
    $base = @($spec.containers)
    $workerInit = @($spec.initContainers)
    $image = $base[0].image
    $identity = $spec.securityContext
    $baseInit = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'callback-station-worker-init.sh')).Replace([string][char]13,'')
    if ($candidate.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $candidate.metadata.labels.'app.kubernetes.io/name' -cne 'voice-switch' -or
        ($base.name -join '|') -cne 'voice-switch|voice-observer|voice-browser|station-relay|station-witness|station-browser-adapter' -or
        $workerInit.Count -ne 1 -or $workerInit[0].name -cne 'station-worker-init' -or $workerInit[0].image -cne $image -or
        $workerInit[0].imagePullPolicy -cne 'Never' -or $workerInit[0].command.Count -ne 3 -or
        ($workerInit[0].command[0..1] -join '|') -cne '/bin/sh|-ec' -or $workerInit[0].command[2] -cne $baseInit -or
        ($base[0].command -join '|') -cne '/bin/sh|-ec' -or
        ($base[1].command -join '|') -cne '/opt/freeswitch/bin/voicewatch|run' -or
        ($base[2].command -join '|') -cne '/opt/freeswitch/bin/browsermedia|run' -or
        $image -cnotmatch '^docker\.io/projectpoutine-v2/voice@sha256:[a-f0-9]{64}$' -or
        @($base | Where-Object { $_.image -cne $image -or $_.imagePullPolicy -cne 'Never' -or $_.envFrom }).Count -or
        $spec.hostNetwork -or $spec.hostPID -or $spec.hostIPC -or $spec.shareProcessNamespace -or $spec.ephemeralContainers.Count -or
        $spec.automountServiceAccountToken -ne $false -or $spec.enableServiceLinks -ne $false -or
        !$identity.runAsNonRoot -or $identity.runAsUser -ne 65532 -or $identity.runAsGroup -ne 65532 -or
        $identity.fsGroup -ne 65532 -or $identity.seccompProfile.type -cne 'RuntimeDefault') {
        throw 'Expected the exact local six-process Station standby template.'
    }

    $actors = @{}
    foreach ($worker in $base) { $actors[$worker.name] = $worker }
    $standby = @('/bin/sh','-ec','trap "exit 0" TERM INT; while :; do sleep 3600 & wait "$!"; done')
    $expectedMounts = @{
        'station-relay' = 'station-relay-control,/station-relay-input,input,1|station-relay-control,/station-relay,ipc,0'
        'station-witness' = 'station-relay-control,/station-relay,ipc,1|station-pair-witness,/station-pair-witness,private,1|station-witness-scope,/station-pair-witness/scope.json,private/scope.json,1'
        'station-browser-adapter' = 'station-handoff,/station-handoff,private,1|station-sip-plan,/station-sip-plan,private,1|station-browser-adapter-tls,/station-browser-adapter-tls,private,1'
    }
    for ($index = 3; $index -lt 6; $index++) {
        $worker = $base[$index]
        $security = $worker.securityContext
        $mounts = ($worker.volumeMounts | ForEach-Object {
            '{0},{1},{2},{3}' -f $_.name,$_.mountPath,$_.subPath,[int][bool]$_.readOnly
        }) -join '|'
        $uid = 65529 + $index
        if ($mounts -cne $expectedMounts[$worker.name] -or ($worker.command -join '|') -cne ($standby -join '|') -or
            $worker.ports -or $worker.volumeDevices -or
            $security.runAsUser -ne $uid -or $security.runAsGroup -ne $uid -or !$security.runAsNonRoot -or
            !$security.readOnlyRootFilesystem -or $security.allowPrivilegeEscalation -ne $false -or
            $security.privileged -or $security.capabilities.add -or ($security.capabilities.drop -join '|') -cne 'ALL') {
            throw 'Installed Station standby actor confinement changed.'
        }
    }
    $browserFlag = @($base[2].env | Where-Object name -CEQ 'VOICE_BROWSER_ENABLED')
    $address = @($base[0].env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_INGRESS')
    $pin = @($base[0].env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_SERVER_SHA256')
    $ip = $null
    if ($browserFlag.Count -ne 1 -or $browserFlag[0].value -cne 'false' -or $browserFlag[0].valueFrom -or
        $address.Count -ne 1 -or $address[0].valueFrom -or $address[0].value -cnotmatch '^([0-9.]+):9443$' -or
        ![Net.IPAddress]::TryParse($Matches[1],[ref]$ip) -or $ip.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or
        "$($ip.ToString()):9443" -cne $address[0].value -or $pin.Count -ne 1 -or $pin[0].valueFrom -or
        $pin[0].value -cnotmatch '^(?!0{64}$)[a-f0-9]{64}$') {
        throw 'The protected Browser port or pinned private worker ingress changed.'
    }
    $octets = $ip.GetAddressBytes()
    if ($octets[0] -ne 10 -and ($octets[0] -ne 172 -or $octets[1] -lt 16 -or $octets[1] -gt 31) -and
        ($octets[0] -ne 192 -or $octets[1] -ne 168)) { throw 'Expected the private Station ingress.' }
    $native = @($spec.volumes | Where-Object name -CEQ 'callback-station-native')
    $esl = @($spec.volumes | Where-Object name -CEQ 'station-executor-esl-source')
    if ($native.Count -ne 1 -or $native[0].secret.secretName -cnotmatch '^callback-station-native-[a-f0-9]{12}$' -or
        $native[0].secret.optional -or $esl.Count -ne 1 -or $esl[0].secret.secretName -cne 'voice-switch-esl' -or
        $esl[0].secret.optional -or ($esl[0].secret.items.key -join '|') -cne 'password') {
        throw 'Expected the commissioned local Station signer and switch ESL sources.'
    }

    function New-PreBridgeMount([string] $Name,[string] $Path,[string] $SubPath,[switch] $ReadOnly) {
        $mount = @{name=$Name;mountPath=$Path;readOnly=[bool]$ReadOnly}
        if ($SubPath) { $mount.subPath = $SubPath }
        $mount
    }
    function New-PreBridgeSecret([string] $Name,[string] $SecretName,[string[]] $Keys) {
        @{name=$Name;secret=@{secretName=$SecretName;defaultMode=288;optional=$false;items=@(
            foreach ($key in $Keys) { @{key=$key;path=$key} }
        )}}
    }
    function New-PreBridgeSecurity([int] $Uid,[int] $Gid) {
        @{runAsNonRoot=$true;runAsUser=$Uid;runAsGroup=$Gid;allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;
          capabilities=@{drop=@('ALL')}}
    }
    $workerEnv = @(
        @{name='V2_CALLBACK_WORKER_INGRESS';value=$address[0].value},
        @{name='V2_CALLBACK_WORKER_SERVER_SHA256';value=$pin[0].value}
    )
    $resources = @{requests=@{cpu='20m';memory='16Mi'};limits=@{cpu='500m';memory='64Mi'}}
    function New-PreBridgeActor([string] $Name,[int] $Uid,[int] $Gid,[object[]] $Mounts,[object[]] $Environment = @()) {
        $actor = @{name=$Name;image=$image;imagePullPolicy='Never';command=$standby;resources=$resources;
            securityContext=(New-PreBridgeSecurity $Uid $Gid);volumeMounts=$Mounts}
        if ($Environment.Count) { $actor.env = $Environment }
        $actor
    }

    $tlsLanes = [ordered]@{
        checkpoint='recipient-checkpoint'; eligibility='recipient-eligibility'; custody='recipient-custodywitness';
        transfer='recipient-physicaltransfer'; parkproof='park-proof'
    }
    $memory = @('plans','park-ipc','terminal-control','terminal-report','transfer-ready','admission-handoff',
        'admission-plan','admission-auth','admission-control','admission-signer','park-proof-ipc')
    $journals = [ordered]@{ 'custody-journal'=$CustodyClaim; 'admission-evidence'=$RecipientEvidenceClaim; 'park-proof-journal'=$ParkProofClaim }
    $volumes = @(
        foreach ($name in $memory) { @{name="prebridge-$name";emptyDir=@{medium='Memory';sizeLimit='1Mi'}} }
        foreach ($name in $journals.Keys) {
            if ($Qualification) { @{name="prebridge-$name";emptyDir=@{sizeLimit='4Mi'}} }
            else { @{name="prebridge-$name";persistentVolumeClaim=@{claimName=$journals[$name]}} }
        }
        foreach ($lane in $tlsLanes.Keys) {
            @{name="prebridge-$lane-tls";emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
            New-PreBridgeSecret "prebridge-$lane-source" "$DeliveryCredentialScope-$($tlsLanes[$lane])" @('ca.crt','tls.crt','tls.key')
        }
        New-PreBridgeSecret 'prebridge-native-source' $native[0].secret.secretName @('station-qa-key','station-recipient-admission-key')
    )
    if (@($spec.volumes | Where-Object name -CIn $volumes.name).Count) { throw 'The existing template already contains pre-bridge storage.' }
    $spec.volumes += $volumes
    $identity | Add-Member -NotePropertyName fsGroupChangePolicy -NotePropertyValue 'OnRootMismatch' -Force
    $initScript = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'callback-station-prebridge-init.sh')).Replace([string][char]13,'')
    $spec.initContainers += @(
        @{name='station-prebridge-init';image=$image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$initScript);
          securityContext=(New-PreBridgeSecurity 65532 65532);resources=$resources;volumeMounts=@(
            foreach ($name in $memory | Where-Object { $_ -notin @('terminal-control','admission-control') }) {
                New-PreBridgeMount "prebridge-$name" "/prepare/$name"
            }
            foreach ($lane in $tlsLanes.Keys) {
                New-PreBridgeMount "prebridge-$lane-tls" "/prepare/tls/$lane"
                New-PreBridgeMount "prebridge-$lane-source" "/sources/$lane" -ReadOnly
            }
            New-PreBridgeMount 'prebridge-native-source' '/sources/native' -ReadOnly
            New-PreBridgeMount 'station-executor-esl-source' '/sources/esl' -ReadOnly
            New-PreBridgeMount 'station-relay-control' '/prepare/relay-input' 'input'
          )}
        @{name='station-prebridge-custody-init';image=$image;imagePullPolicy='Never';securityContext=(New-PreBridgeSecurity 65533 65533);
          resources=$resources; command=@('/bin/sh','-ec',@'
set -eu
test "$(id -u):$(id -g)" = 65533:65533
mkdir -p /prepare/control/private /prepare/journal/private
chmod 2750 /prepare/control/private
chmod 00700 /prepare/journal/private
test "$(stat -c '%u:%g:%a' /prepare/control/private)" = 65533:65532:2750
test "$(stat -c '%u:%a' /prepare/journal/private)" = 65533:700
'@.Replace([string][char]13,''));volumeMounts=@(
            New-PreBridgeMount 'prebridge-terminal-control' '/prepare/control'
            New-PreBridgeMount 'prebridge-custody-journal' '/prepare/journal'
          )}
    )

    $actors['station-relay'].volumeMounts += @(
        New-PreBridgeMount 'prebridge-plans' '/station-relay-input/park-challenge' 'park-challenge' -ReadOnly
        New-PreBridgeMount 'prebridge-park-ipc' '/station-park' 'private'
        New-PreBridgeMount 'prebridge-plans' '/station-terminal-plan' 'terminal' -ReadOnly
        New-PreBridgeMount 'prebridge-terminal-control' '/station-terminal-control' 'private' -ReadOnly
        New-PreBridgeMount 'prebridge-terminal-report' '/station-terminal-report' 'private'
        New-PreBridgeMount 'prebridge-plans' '/station-custody-transfer-secret' 'transfer-secret' -ReadOnly
        New-PreBridgeMount 'prebridge-transfer-ready' '/station-custody-transfer-ready' 'private'
        New-PreBridgeMount 'prebridge-admission-handoff' '/station-physical-admission-handoff' 'private'
        New-PreBridgeMount 'prebridge-admission-plan' '/station-recipient-admission-plan'
        New-PreBridgeMount 'prebridge-admission-evidence' '/station-recipient-admission-evidence' '' -ReadOnly
        New-PreBridgeMount 'prebridge-plans' '/station-recipient-park-pins/input' 'receipt-pins' -ReadOnly
        New-PreBridgeMount 'prebridge-park-proof-ipc' '/station-recipient-park-proof' 'private'
        New-PreBridgeMount 'prebridge-plans' '/station-recipient-park-proof-plan/input' 'park-proof' -ReadOnly
    )
    $actors['station-witness'].volumeMounts += @(
        New-PreBridgeMount 'prebridge-park-ipc' '/station-park' 'private' -ReadOnly
        New-PreBridgeMount 'prebridge-plans' '/station-park-witness' 'park-witness' -ReadOnly
        New-PreBridgeMount 'prebridge-checkpoint-tls' '/station-park-proof' 'private' -ReadOnly
        New-PreBridgeMount 'prebridge-plans' '/station-park-proof/scope.json' 'checkpoint.json' -ReadOnly
    )
    $spec.containers += @(
        New-PreBridgeActor 'station-prebridge-plan-publisher' 65532 65532 @(
            New-PreBridgeMount 'prebridge-plans' '/station-prebridge-plans'
        )
        New-PreBridgeActor 'station-recipient-control' 65535 65535 @(
            New-PreBridgeMount 'prebridge-eligibility-tls' '/station-recipient-eligibility' 'private' -ReadOnly
            New-PreBridgeMount 'prebridge-plans' '/station-recipient-eligibility/scope.json' 'eligibility.json' -ReadOnly
        ) $workerEnv
        New-PreBridgeActor 'station-terminal-writer' 65533 65533 @(
            New-PreBridgeMount 'prebridge-plans' '/station-terminal-plan' 'terminal' -ReadOnly
            New-PreBridgeMount 'prebridge-terminal-control' '/station-terminal-control' 'private'
            New-PreBridgeMount 'prebridge-custody-journal' '/station-terminal-custody' 'private'
            New-PreBridgeMount 'prebridge-plans' '/station-recipient-park-pins/input' 'receipt-pins' -ReadOnly
        )
        New-PreBridgeActor 'station-terminal-inspect' 65533 65533 @(
            New-PreBridgeMount 'prebridge-custody-journal' '/station-terminal-custody' 'private' -ReadOnly
            New-PreBridgeMount 'prebridge-plans' '/station-recipient-park-pins/input' 'receipt-pins' -ReadOnly
        )
        New-PreBridgeActor 'station-terminal-proof' 65536 65536 @(
            New-PreBridgeMount 'prebridge-plans' '/station-terminal-plan' 'terminal' -ReadOnly
            New-PreBridgeMount 'prebridge-terminal-report' '/station-terminal-report' 'private' -ReadOnly
            New-PreBridgeMount 'prebridge-custody-tls' '/station-custody-proof' 'private' -ReadOnly
        ) $workerEnv
        New-PreBridgeActor 'station-physical-transfer' 65537 65537 @(
            New-PreBridgeMount 'prebridge-transfer-tls' '/station-custody-transfer' 'private' -ReadOnly
            New-PreBridgeMount 'prebridge-plans' '/station-custody-transfer/scope.json' 'transfer.json' -ReadOnly
            New-PreBridgeMount 'prebridge-transfer-ready' '/station-custody-transfer-ready' 'private' -ReadOnly
        ) ($workerEnv + @(@{name='V2_CALLBACK_PHYSICAL_RECIPIENT_REGISTRATION_GATE';value='required'}))
        New-PreBridgeActor 'station-physical-admission' 65538 65538 @(
            New-PreBridgeMount 'prebridge-admission-signer' '/station-physical-admission' 'private' -ReadOnly
            New-PreBridgeMount 'prebridge-plans' '/station-physical-admission/scope.json' 'admission.json' -ReadOnly
            New-PreBridgeMount 'prebridge-admission-handoff' '/station-physical-admission-handoff' 'private' -ReadOnly
        )
        New-PreBridgeActor 'station-recipient-broker' 65539 65532 @(
            New-PreBridgeMount 'prebridge-admission-plan' '/station-recipient-admission-plan' '' -ReadOnly
            New-PreBridgeMount 'prebridge-admission-auth' '/station-recipient-admission-auth/input' 'input' -ReadOnly
            New-PreBridgeMount 'prebridge-admission-control' '/station-recipient-admission'
            New-PreBridgeMount 'prebridge-admission-evidence' '/station-recipient-admission-evidence'
        )
        New-PreBridgeActor 'station-recipient-reader' 65534 65532 @(
            New-PreBridgeMount 'prebridge-admission-plan' '/station-recipient-admission-plan' '' -ReadOnly
            New-PreBridgeMount 'prebridge-admission-control' '/station-recipient-admission' '' -ReadOnly
        )
        New-PreBridgeActor 'station-park-proof-reporter' 65540 65532 @(
            New-PreBridgeMount 'prebridge-plans' '/station-recipient-park-proof-plan/input' 'park-proof' -ReadOnly
            New-PreBridgeMount 'prebridge-parkproof-tls' '/station-recipient-park-proof-tls/input' 'private' -ReadOnly
            New-PreBridgeMount 'prebridge-park-proof-ipc' '/station-recipient-park-proof' 'private' -ReadOnly
            New-PreBridgeMount 'prebridge-park-proof-journal' '/station-recipient-park-proof-spool'
        ) $workerEnv
    )
    $candidate
}
