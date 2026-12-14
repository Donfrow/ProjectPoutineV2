function Add-CallbackStationMiddleWorkerLayout {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)] $Template,
        [Parameter(Mandatory)][ValidatePattern('\A(?-i:callback-station-delivery-[a-f0-9]{10})\z')][string] $DeliveryCredentialScope,
        [Parameter(Mandatory)][ValidatePattern('\A(?-i:callback-station-pickup-sources-[a-f0-9]{10})\z')][string] $PickupSourceConfigMap,
        [Parameter(Mandatory)][ValidatePattern('\A(?-i:callback-station-connected-signer-[a-f0-9]{10})\z')][string] $ConnectedSignerSecret,
        [Parameter(Mandatory)][ValidatePattern('\A(?-i:callback-station-bridge-spool-[a-f0-9]{10})\z')][string] $BridgeSpoolClaim,
        [Parameter(Mandatory)][ValidatePattern('\A(?-i:callback-station-connected-spool-[a-f0-9]{10})\z')][string] $ConnectedSpoolClaim
    )

    $candidate = ConvertTo-Json -InputObject $Template -Depth 45 -Compress | ConvertFrom-Json
    $spec = $candidate.spec
    $security = $spec.securityContext
    $image = $spec.containers[0].image
    $expected = 'voice-switch|voice-observer|voice-browser|station-relay|station-witness|station-browser-adapter|' +
        'station-prebridge-plan-publisher|station-recipient-control|station-terminal-writer|station-terminal-inspect|' +
        'station-terminal-proof|station-physical-transfer|station-physical-admission|station-recipient-broker|' +
        'station-recipient-reader|station-park-proof-reporter|station-physical-end|station-physical-terminal-pair|' +
        'station-physical-wrap|station-physical-pickup-project|station-completion-plan-publisher'
    $initNames = 'station-worker-init|station-prebridge-init|station-prebridge-custody-init|station-completion-worker-init'
    if ($candidate.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $candidate.metadata.labels.'app.kubernetes.io/name' -cne 'voice-switch' -or
        ($spec.containers.name -join '|') -cne $expected -or ($spec.initContainers.name -join '|') -cne $initNames -or
        $image -cnotmatch '^docker\.io/projectpoutine-v2/voice@sha256:[a-f0-9]{64}$' -or
        @((@($spec.containers) + @($spec.initContainers)) | Where-Object {
            $_.image -cne $image -or $_.imagePullPolicy -cne 'Never' -or $_.envFrom
        }).Count -or $spec.ephemeralContainers -or $spec.hostNetwork -or $spec.hostPID -or $spec.hostIPC -or
        $spec.shareProcessNamespace -or $spec.automountServiceAccountToken -ne $false -or $spec.enableServiceLinks -ne $false -or
        !$security.runAsNonRoot -or $security.runAsUser -ne 65532 -or $security.runAsGroup -ne 65532 -or $security.fsGroup -ne 65532 -or
        $security.fsGroupChangePolicy -cne 'OnRootMismatch' -or $security.seccompProfile.type -cne 'RuntimeDefault') {
        throw 'Expected the exact composed V2 Station worker template with private spool remount policy.'
    }

    $actors = @{}
    foreach ($item in $spec.containers) { $actors[$item.name] = $item }
    foreach ($pair in @(@('station-relay',65532),@('station-browser-adapter',65534),@('station-recipient-reader',65534),
            @('station-park-proof-reporter',65540),@('station-terminal-writer',65533),@('station-completion-plan-publisher',65532))) {
        $actor = $actors[$pair[0]]
        $guard = $actor.securityContext
        if ($guard.runAsUser -ne $pair[1] -or !$guard.runAsNonRoot -or !$guard.readOnlyRootFilesystem -or
            $guard.allowPrivilegeEscalation -ne $false -or $guard.privileged -or
            ($guard.capabilities.drop -join '|') -cne 'ALL' -or $guard.capabilities.add -or $actor.ports) {
            throw "Actor $($pair[0]) escaped the commissioned process boundary."
        }
    }
    $terminalWriter = $actors.'station-terminal-writer'
    $writerHandoffs = @($terminalWriter.volumeMounts | Where-Object name -CIn @('completion-terminal-source','completion-terminal-audit'))
    $handoffSpec = @($writerHandoffs | ForEach-Object { "$($_.name),$($_.mountPath),$($_.subPath),$([int][bool]$_.readOnly)" } | Sort-Object) -join '|'
    if ($handoffSpec -cne ('completion-terminal-audit,/station-physical-terminal-pair-audit,,1|' +
        'completion-terminal-source,/station-physical-terminal-pair-source,,0')) {
        throw 'The original terminal writer requires its exact composed audit and source handoffs.'
    }

    $native = @($spec.volumes | Where-Object name -CEQ 'callback-station-native')
    $esl = @($spec.containers[0].env | Where-Object name -CEQ 'ESL_PASSWORD')
    $ingress = @($spec.containers[0].env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_INGRESS')
    $pin = @($spec.containers[0].env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_SERVER_SHA256')
    $deliveryConsumers = @($spec.volumes | Where-Object name -CIn @('completion-end-tls-source','completion-report-tls-source'))
    $address = $null
    $parts = $ingress.value -split ':'
    if ($native.Count -ne 1 -or $native[0].secret.secretName -cnotmatch '^callback-station-native-[a-f0-9]{12}$' -or
        $native[0].secret.optional -or $esl.Count -ne 1 -or $esl[0].valueFrom.secretKeyRef.name -cne 'voice-switch-esl' -or
        $esl[0].valueFrom.secretKeyRef.key -cne 'password' -or $ingress.Count -ne 1 -or $pin.Count -ne 1 -or
        $ingress[0].valueFrom -or $pin[0].valueFrom -or $parts.Count -ne 2 -or $parts[1] -cne '9443' -or
        ![Net.IPAddress]::TryParse($parts[0],[ref]$address) -or $address.ToString() -cne $parts[0] -or
        $address.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or
        $pin[0].value -cnotmatch '^(?!0{64}$)[a-f0-9]{64}$' -or $deliveryConsumers.Count -ne 2 -or
        ($deliveryConsumers | Where-Object name -CEQ 'completion-end-tls-source').secret.secretName -cne "$DeliveryCredentialScope-end-worker" -or
        ($deliveryConsumers | Where-Object name -CEQ 'completion-report-tls-source').secret.secretName -cne "$DeliveryCredentialScope-terminal-reporter") {
        throw 'The native credential sources, delivery identity scope, or private ingress pin did not match.'
    }
    $octets = $address.GetAddressBytes()
    if ($octets[0] -ne 10 -and ($octets[0] -ne 172 -or $octets[1] -lt 16 -or $octets[1] -gt 31) -and
        ($octets[0] -ne 192 -or $octets[1] -ne 168)) { throw 'Expected the private V2 receiver address.' }

    $transport = @(
        @{name='V2_CALLBACK_WORKER_INGRESS';value=$ingress[0].value},
        @{name='V2_CALLBACK_WORKER_SERVER_SHA256';value=$pin[0].value}
    )
    $standby = @('/bin/sh','-ec','trap "exit 0" TERM INT; while :; do sleep 3600 & wait "$!"; done')
    $resources = @{requests=@{cpu='25m';memory='8Mi'};limits=@{cpu='250m';memory='64Mi'}}
    function New-MiddleMemory([string] $Name) { @{name=$Name;emptyDir=@{medium='Memory';sizeLimit='1Mi'}} }
    function New-MiddleSecret([string] $Name, [string] $Source, [string[]] $Keys) {
        @{name=$Name;secret=@{secretName=$Source;defaultMode=288;optional=$false;items=@(
            $Keys | ForEach-Object { @{key=$_;path=$_} }
        )}}
    }
    function New-MiddleActor([string] $Name,[int] $UID,$Mounts) {
        @{name=$Name;image=$image;imagePullPolicy='Never';command=$standby;resources=$resources;volumeMounts=$Mounts;
            securityContext=@{runAsNonRoot=$true;runAsUser=$UID;runAsGroup=65532;readOnlyRootFilesystem=$true;
                allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}}}
    }
    function Add-MiddleMount($Actor,[string] $Name,[string] $Path,[string] $SubPath,[switch] $ReadOnly) {
        if (@($Actor.volumeMounts | Where-Object { $_.name -ceq $Name -or $_.mountPath -ceq $Path }).Count) {
            throw "Middle worker mount overlaps $($Actor.name)."
        }
        $mount = @{name=$Name;mountPath=$Path;readOnly=[bool]$ReadOnly}
        if ($SubPath) { $mount.subPath = $SubPath }
        $Actor.volumeMounts += [pscustomobject]$mount
    }
    function Add-MiddleEnv($Actor,[string] $Name,[string] $Value) {
        $existing = @($Actor.env | Where-Object name -CEQ $Name)
        if ($existing.Count -eq 1 -and !$existing[0].valueFrom -and $existing[0].value -ceq $Value) { return }
        if ($existing.Count) { throw "Middle worker input conflicts with $($Actor.name)." }
        if (!$Actor.PSObject.Properties['env']) { $Actor | Add-Member -NotePropertyName env -NotePropertyValue @() }
        $Actor.env += [pscustomobject]@{name=$Name;value=$Value}
    }

    $addedVolumes = @(
        New-MiddleMemory 'middle-bridge-plan'
        New-MiddleMemory 'middle-bridge-native'
        New-MiddleMemory 'middle-bridge-handoff'
        New-MiddleMemory 'middle-bridge-grant-audit'
        New-MiddleMemory 'middle-pickup-media-audit'
        New-MiddleMemory 'middle-pickup-native-handoff'
        New-MiddleMemory 'middle-connected-plan'
        New-MiddleMemory 'middle-connected-native'
        New-MiddleMemory 'middle-connected-attestation'
        New-MiddleSecret 'middle-native-source' $native[0].secret.secretName @('station-bridge-key','station-connected-media-key')
        New-MiddleSecret 'middle-esl-source' $esl[0].valueFrom.secretKeyRef.name @('password')
        New-MiddleSecret 'middle-signer-source' $ConnectedSignerSecret @('seed')
        @{name='middle-pickup-source-config';configMap=@{name=$PickupSourceConfigMap;defaultMode=288;optional=$false;items=@(
            'native','station','recipient' | ForEach-Object { @{key=$_;path=$_} }
        )}}
        @{name='middle-bridge-spool';persistentVolumeClaim=@{claimName=$BridgeSpoolClaim}}
        @{name='middle-connected-spool';persistentVolumeClaim=@{claimName=$ConnectedSpoolClaim}}
    )
    $initMounts = @(
        @{name='middle-bridge-plan';mountPath='/setup/bridge/plan'},
        @{name='middle-bridge-native';mountPath='/setup/bridge/native'},
        @{name='middle-bridge-grant-audit';mountPath='/setup/bridge/grant-audit'},
        @{name='middle-pickup-media-audit';mountPath='/setup/pickup/media-audit'},
        @{name='middle-pickup-native-handoff';mountPath='/setup/pickup/handoff'},
        @{name='middle-connected-plan';mountPath='/setup/connected/plan'},
        @{name='middle-connected-native';mountPath='/setup/connected/native'},
        @{name='middle-connected-attestation';mountPath='/setup/connected/attestation'},
        @{name='middle-native-source';mountPath='/sources/native';readOnly=$true},
        @{name='middle-esl-source';mountPath='/sources/esl';readOnly=$true},
        @{name='middle-signer-source';mountPath='/sources/signer';readOnly=$true},
        @{name='middle-pickup-source-config';mountPath='/sources/pickup';readOnly=$true}
    )
    $lanes = [ordered]@{bridge='delivery-bridge';native='delivery-native';station='delivery-station';recipient='delivery-recipient';connected='connected-broker'}
    foreach ($lane in $lanes.GetEnumerator()) {
        $tls = "middle-$($lane.Key)-tls"
        $addedVolumes += @(
            New-MiddleMemory $tls
            New-MiddleSecret "$tls-source" "$DeliveryCredentialScope-$($lane.Value)" @('ca.crt','tls.crt','tls.key')
        )
        $initMounts += @(
            @{name=$tls;mountPath="/setup/$($lane.Key)/tls"},
            @{name="$tls-source";mountPath="/sources/$($lane.Key)/tls";readOnly=$true}
        )
        if ($lane.Key -cin @('native','station','recipient')) {
            $source = "middle-$($lane.Key)-source-id"
            $addedVolumes += New-MiddleMemory $source
            $initMounts += @{name=$source;mountPath="/setup/$($lane.Key)/id"}
        }
    }
    if (@($spec.volumes | Where-Object name -CIn $addedVolumes.name).Count -or @($spec.volumes | Where-Object {
        $_.persistentVolumeClaim.claimName -cin @($BridgeSpoolClaim,$ConnectedSpoolClaim)
    }).Count) { throw 'Expected distinct and unused middle worker volumes and claims.' }

    $bridge = New-MiddleActor 'station-physical-bridge' 65541 @(
        @{name='middle-bridge-plan';mountPath='/station-physical-bridge-plan';readOnly=$true},
        @{name='middle-bridge-tls';mountPath='/station-physical-bridge-tls';readOnly=$true},
        @{name='middle-bridge-native';mountPath='/station-physical-bridge-native';readOnly=$true},
        @{name='middle-bridge-handoff';mountPath='/station-physical-bridge-handoff';readOnly=$true},
        @{name='middle-bridge-grant-audit';mountPath='/station-physical-bridge-grant-audit'},
        @{name='middle-bridge-spool';mountPath='/station-physical-bridge-spool'}
    )
    $bridge.env = $transport + @(@{name='V2_CALLBACK_PHYSICAL_PICKUP_NATIVE';value='1'})
    $pickup = New-MiddleActor 'station-physical-pickup-native' 65542 @(
        @{name='middle-native-tls';mountPath='/station-physical-pickup-native-tls';readOnly=$true},
        @{name='middle-native-source-id';mountPath='/station-physical-pickup-native-tls/input/source-id';subPath='private/source-id';readOnly=$true},
        @{name='middle-bridge-grant-audit';mountPath='/station-physical-bridge-grant-audit';readOnly=$true},
        @{name='middle-pickup-native-handoff';mountPath='/station-physical-pickup-native-handoff';subPath='private';readOnly=$true}
    )
    $pickup.env = $transport
    $connected = New-MiddleActor 'station-physical-connected' 65545 @(
        @{name='middle-connected-plan';mountPath='/station-physical-connected-plan';readOnly=$true},
        @{name='middle-connected-tls';mountPath='/station-physical-connected-tls';readOnly=$true},
        @{name='middle-connected-native';mountPath='/station-physical-connected-native';readOnly=$true},
        @{name='middle-connected-attestation';mountPath='/station-physical-connected-attestation';readOnly=$true},
        @{name='middle-connected-spool';mountPath='/station-physical-connected-spool'}
    )
    $connected.env = $transport

    Add-MiddleMount $actors.'station-park-proof-reporter' 'middle-bridge-plan' '/station-physical-bridge-plan' '' -ReadOnly
    Add-MiddleMount $actors.'station-park-proof-reporter' 'middle-bridge-handoff' '/station-physical-bridge-handoff' ''
    Add-MiddleMount $actors.'station-relay' 'middle-bridge-grant-audit' '/station-physical-bridge-grant-audit' '' -ReadOnly
    Add-MiddleMount $actors.'station-relay' 'middle-pickup-native-handoff' '/station-physical-pickup-native-handoff' 'private'
    Add-MiddleEnv $actors.'station-relay' 'V2_CALLBACK_PHYSICAL_PICKUP_NATIVE' '1'
    Add-MiddleEnv $actors.'station-relay' 'V2_CALLBACK_PHYSICAL_TERMINAL_CUSTODY_V6' '1'
    Add-MiddleEnv $actors.'station-terminal-writer' 'V2_CALLBACK_PHYSICAL_TERMINAL_CUSTODY_V6' '1'

    foreach ($media in @(@('station','station-browser-adapter'),@('recipient','station-recipient-reader'))) {
        $actor = $actors[$media[1]]
        Add-MiddleMount $actor "middle-$($media[0])-tls" '/station-physical-pickup-media-tls' '' -ReadOnly
        Add-MiddleMount $actor "middle-$($media[0])-source-id" '/station-physical-pickup-media-tls/input/source-id' 'private/source-id' -ReadOnly
        Add-MiddleMount $actor 'middle-pickup-media-audit' '/station-physical-pickup-audit' '' -ReadOnly
        Add-MiddleEnv $actor 'V2_CALLBACK_PHYSICAL_PICKUP_MEDIA' '1'
        foreach ($setting in $transport) { Add-MiddleEnv $actor $setting.name $setting.value }
    }
    $publisher = $actors.'station-completion-plan-publisher'
    Add-MiddleMount $publisher 'middle-bridge-plan' '/station-physical-bridge-plan/input' 'input'
    Add-MiddleMount $publisher 'middle-connected-plan' '/station-physical-connected-plan/input' 'input'
    Add-MiddleMount $publisher 'middle-pickup-media-audit' '/station-physical-pickup-audit/input' 'input'
    foreach ($lane in @('native','station','recipient')) {
        Add-MiddleMount $publisher "middle-$lane-source-id" "/station-pickup-source-ids/$lane" 'private/source-id' -ReadOnly
    }

    $init = New-MiddleActor 'station-middle-worker-init' 65532 $initMounts
    $script = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'callback-station-middle-worker-init.sh')).Replace([string][char]13,'')
    $init.command = @('/bin/sh','-ec',$script)
    $spec.initContainers += $init
    $spec.containers += @($bridge,$pickup,$connected)
    $spec.volumes += $addedVolumes
    return $candidate
}
