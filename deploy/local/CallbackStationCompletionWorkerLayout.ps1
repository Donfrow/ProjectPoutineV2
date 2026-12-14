function New-CallbackStationCompletionWorkerTemplate {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)] $Template,
        [Parameter(Mandatory)][ValidatePattern('^callback-station-delivery-[a-f0-9]{10}$')][string] $DeliveryCredentialScope,
        [Parameter(Mandatory)][ValidatePattern('^callback-station-completion-pin-[a-f0-9]{10}$')][string] $NativePinConfigMap,
        [Parameter(Mandatory)][ValidatePattern('^callback-station-end-spool-[a-f0-9]{10}$')][string] $EndSpoolClaim,
        [Parameter(Mandatory)][ValidatePattern('^callback-station-terminal-spool-[a-f0-9]{10}$')][string] $TerminalSpoolClaim
    )

    $candidate = ConvertTo-Json -InputObject $Template -Depth 45 -Compress | ConvertFrom-Json
    $spec = $candidate.spec
    $identity = $spec.securityContext
    if ($candidate.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $candidate.metadata.labels.'app.kubernetes.io/name' -cne 'voice-switch' -or
        ($spec.containers.name -join '|') -cne 'voice-switch|voice-observer|voice-browser|station-relay|station-witness|station-browser-adapter' -or
        ($spec.initContainers.name -join '|') -cne 'station-worker-init' -or $spec.ephemeralContainers -or
        $spec.hostNetwork -or $spec.hostPID -or $spec.hostIPC -or $spec.shareProcessNamespace -or
        $spec.automountServiceAccountToken -ne $false -or $spec.enableServiceLinks -ne $false -or
        !$identity.runAsNonRoot -or $identity.runAsUser -ne 65532 -or $identity.runAsGroup -ne 65532 -or
        $identity.fsGroup -ne 65532 -or $identity.seccompProfile.type -cne 'RuntimeDefault') {
        throw 'Expected the restricted V2 Voice template with the three commissioned Station standby workers.'
    }

    $switch = $spec.containers[0]
    $image = $switch.image
    $native = @($spec.volumes | Where-Object name -CEQ 'callback-station-native')
    $esl = @($switch.env | Where-Object name -CEQ 'ESL_PASSWORD')
    $route = @($spec.containers[2].env | Where-Object name -CEQ 'VOICE_BROWSER_ENABLED')
    $ingress = @($switch.env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_INGRESS')
    $pin = @($switch.env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_SERVER_SHA256')
    $address = $null
    $addressParts = $ingress.value -split ':'
    if ($image -cnotmatch '^(docker\.io/)?projectpoutine-v2/voice@sha256:[a-f0-9]{64}$' -or
        @((@($spec.containers) + @($spec.initContainers)) | Where-Object { $_.image -cne $image -or $_.imagePullPolicy -cne 'Never' }).Count -or
        $native.Count -ne 1 -or $native[0].secret.secretName -cnotmatch '^callback-station-native-[a-f0-9]{12}$' -or
        $native[0].secret.optional -or $esl.Count -ne 1 -or $esl[0].valueFrom.secretKeyRef.name -cne 'voice-switch-esl' -or
        $esl[0].valueFrom.secretKeyRef.key -cne 'password' -or $route.Count -ne 1 -or $route[0].value -cne 'false' -or
        $route[0].valueFrom -or $ingress.Count -ne 1 -or $pin.Count -ne 1 -or $ingress[0].valueFrom -or $pin[0].valueFrom -or
        $addressParts.Count -ne 2 -or $addressParts[1] -cne '9443' -or
        ![Net.IPAddress]::TryParse($addressParts[0], [ref]$address) -or $address.ToString() -cne $addressParts[0] -or
        $address.AddressFamily -ne [Net.Sockets.AddressFamily]::InterNetwork -or
        $pin[0].value -cnotmatch '^(?!0{64}$)[a-f0-9]{64}$') {
        throw 'The native credential sources, protected Browser port, or private Voice receiver do not match.'
    }
    $octets = $address.GetAddressBytes()
    if ($octets[0] -ne 10 -and ($octets[0] -ne 172 -or $octets[1] -lt 16 -or $octets[1] -gt 31) -and
        ($octets[0] -ne 192 -or $octets[1] -ne 168)) { throw 'Expected the private V2 receiver address.' }

    $lanes = @(
        @{name='station-physical-end';lane='end';prefix='station-physical-end';tls='end-worker';uid=65543;child='input'},
        @{name='station-physical-terminal-pair';lane='report';prefix='station-physical-terminal-pair';tls='terminal-reporter';uid=65544;child='input'},
        @{name='station-physical-wrap';lane='wrap';prefix='station-wrap';tls='terminal-projector';uid=65548;child='private'},
        @{name='station-physical-pickup-project';lane='pickup';prefix='station-pickup-project';tls='delivery-project';uid=65549;child='private'}
    )
    $resources = @{requests=@{cpu='25m';memory='8Mi'};limits=@{cpu='250m';memory='64Mi'}}
    $standby = @('/bin/sh','-ec','trap "exit 0" TERM INT; while :; do sleep 3600 & wait "$!"; done')
    $transport = @(
        @{name='V2_CALLBACK_WORKER_INGRESS';value=$ingress[0].value},
        @{name='V2_CALLBACK_WORKER_SERVER_SHA256';value=$pin[0].value}
    )

    function New-CompletionWorker([string] $Name, [int] $User, $Mounts) {
        @{name=$Name;image=$image;imagePullPolicy='Never';command=$standby;resources=$resources;volumeMounts=$Mounts;
            securityContext=@{runAsNonRoot=$true;runAsUser=$User;runAsGroup=65532;readOnlyRootFilesystem=$true;
                allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}}}
    }
    function New-CompletionMemory([string] $Name) {
        @{name=$Name;emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    }
    function New-CompletionSecret([string] $Name, [string] $Source, [string[]] $Keys) {
        @{name=$Name;secret=@{secretName=$Source;defaultMode=288;optional=$false;items=@(
            $Keys | ForEach-Object { @{key=$_;path=$_} }
        )}}
    }

    $addedVolumes = @(
        New-CompletionMemory 'completion-end-native'
        New-CompletionMemory 'completion-terminal-pin'
        New-CompletionMemory 'completion-terminal-source'
        New-CompletionMemory 'completion-terminal-audit'
        New-CompletionSecret 'completion-end-key-source' $native[0].secret.secretName @('station-physical-end-key')
        New-CompletionSecret 'completion-end-esl-source' $esl[0].valueFrom.secretKeyRef.name @('password')
        @{name='completion-terminal-pin-source';configMap=@{name=$NativePinConfigMap;defaultMode=288;optional=$false;
            items=@(@{key='public-key';path='public-key'})}}
        @{name='completion-end-spool';persistentVolumeClaim=@{claimName=$EndSpoolClaim}}
        @{name='completion-terminal-spool';persistentVolumeClaim=@{claimName=$TerminalSpoolClaim}}
    )
    $initMounts = @(
        @{name='completion-end-native';mountPath='/setup/end/native'},
        @{name='completion-terminal-pin';mountPath='/setup/report/pin'},
        @{name='completion-terminal-audit';mountPath='/setup/report/audit'},
        @{name='completion-end-key-source';mountPath='/sources/end/key';readOnly=$true},
        @{name='completion-end-esl-source';mountPath='/sources/end/esl';readOnly=$true},
        @{name='completion-terminal-pin-source';mountPath='/sources/report/pin';readOnly=$true}
    )
    $publisherMounts = @(@{name='completion-terminal-audit';mountPath='/station-physical-terminal-pair-audit/input';subPath='input'})
    foreach ($entry in $lanes) {
        $lane = $entry.lane
        $plan = "completion-$lane-plan"
        $tls = "completion-$lane-tls"
        $source = "$tls-source"
        $prefix = "/$($entry.prefix)"
        $addedVolumes += @(
            New-CompletionMemory $plan
            New-CompletionMemory $tls
            New-CompletionSecret $source "$DeliveryCredentialScope-$($entry.tls)" @('ca.crt','tls.crt','tls.key')
        )
        $initMounts += @(
            @{name=$plan;mountPath="/setup/$lane/plan"},
            @{name=$tls;mountPath="/setup/$lane/tls"},
            @{name=$source;mountPath="/sources/$lane/tls";readOnly=$true}
        )
        $mounts = @(
            @{name=$plan;mountPath="$prefix-plan";readOnly=$true},
            @{name=$tls;mountPath="$prefix-tls";readOnly=$true}
        )
        $publisherPath = "$prefix-plan"
        if ($entry.child -ceq 'private') {
            foreach ($mount in $mounts) { $mount.subPath = 'private' }
        } else { $publisherPath += '/input' }
        $publisherMounts += @{name=$plan;mountPath=$publisherPath;subPath=$entry.child}
        if ($lane -ceq 'end') {
            $mounts += @(
                @{name='completion-end-native';mountPath='/station-physical-end-native';readOnly=$true},
                @{name='completion-end-spool';mountPath='/station-physical-end-spool'}
            )
        } elseif ($lane -ceq 'report') {
            $mounts += @(
                @{name='completion-terminal-pin';mountPath='/station-recipient-park-pins';readOnly=$true},
                @{name='completion-terminal-source';mountPath='/station-physical-terminal-pair-source';readOnly=$true},
                @{name='completion-terminal-spool';mountPath='/station-physical-terminal-pair-spool'}
            )
        }
        $worker = New-CompletionWorker $entry.name $entry.uid $mounts
        if ($lane -cin @('end','report')) { $worker.env = $transport }
        $spec.containers += $worker
    }
    $spec.containers += New-CompletionWorker 'station-completion-plan-publisher' 65532 $publisherMounts

    $init = New-CompletionWorker 'station-completion-worker-init' 65532 $initMounts
    $script = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'callback-station-completion-worker-init.sh')).Replace([string][char]13,'')
    $init.command = @('/bin/sh','-ec',$script)
    $spec.initContainers += $init
    if (@($spec.volumes | Where-Object name -CIn $addedVolumes.name).Count -or
        @($spec.volumes | Where-Object { $_.persistentVolumeClaim.claimName -cin @($EndSpoolClaim,$TerminalSpoolClaim) }).Count) {
        throw 'The completion worker volumes must be distinct from every existing input and claim.'
    }
    # Reapplying fsGroup recursively on every mount changes the sealed spool file modes.
    $identity | Add-Member -NotePropertyName fsGroupChangePolicy -NotePropertyValue 'OnRootMismatch' -Force
    $spec.volumes += $addedVolumes
    return $candidate
}
