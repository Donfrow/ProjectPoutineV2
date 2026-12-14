function New-CallbackStationWorkerTemplate {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)] $Template,
        [Parameter(Mandatory)][ValidatePattern('^callback-station-bootstrap-[0-9a-f]{10}$')][string] $CredentialScope,
        [Parameter(Mandatory)][ValidatePattern('^[0-9a-f]{64}$')][string] $IngressServerSHA256,
        [Parameter(Mandatory)][ValidatePattern('^(\d{1,3}\.){3}\d{1,3}:9443$')][string] $IngressAddress,
        [switch] $ReserveProtectedBrowserPort
    )

    $address = $null
    $hostAddress = $IngressAddress.Split(':')[0]
    if (![Net.IPAddress]::TryParse($hostAddress, [ref]$address) -or $address.ToString() -cne $hostAddress -or
        $IngressServerSHA256 -cnotmatch '^[0-9a-f]{64}$' -or $IngressServerSHA256 -ceq ('0' * 64) -or
        $CredentialScope -cnotmatch '^callback-station-bootstrap-[0-9a-f]{10}$') {
        throw 'Expected an exact local Station credential and ingress identity.'
    }
    $octets = $address.GetAddressBytes()
    if ($octets[0] -ne 10 -and ($octets[0] -ne 172 -or $octets[1] -lt 16 -or $octets[1] -gt 31) -and
        ($octets[0] -ne 192 -or $octets[1] -ne 168)) {
        throw 'The Station worker ingress must be a private IPv4 endpoint on port 9443.'
    }

    $candidate = ConvertTo-Json -InputObject $Template -Depth 45 -Compress | ConvertFrom-Json
    $spec = $candidate.spec
    $identity = $spec.securityContext
    if ($candidate.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $candidate.metadata.labels.'app.kubernetes.io/name' -cne 'voice-switch' -or
        ($spec.containers.name -join '|') -cne 'voice-switch|voice-observer|voice-browser' -or
        $spec.initContainers.Count -ne 0 -or $spec.ephemeralContainers.Count -ne 0 -or
        $spec.hostNetwork -or $spec.hostPID -or $spec.hostIPC -or $spec.shareProcessNamespace -or
        $spec.automountServiceAccountToken -ne $false -or $spec.enableServiceLinks -ne $false -or
        !$identity.runAsNonRoot -or $identity.runAsUser -ne 65532 -or $identity.runAsGroup -ne 65532 -or
        $identity.fsGroup -ne 65532 -or $identity.seccompProfile.type -cne 'RuntimeDefault') {
        throw 'The installed V2 Voice template does not match the Stock Station worker boundary.'
    }
    $switch = $spec.containers[0]
    $browser = $spec.containers[2]
    $image = $switch.image
    $watch = '/opt/freeswitch/bin/voicewatch'
    $browserTool = '/opt/freeswitch/bin/browsermedia'
    if ($image -cnotmatch '^(docker\.io/)?projectpoutine-v2/voice@sha256:[0-9a-f]{64}$' -or
        @($spec.containers | Where-Object { $_.image -cne $image -or $_.imagePullPolicy -cne 'Never' -or $_.envFrom }).Count -or
        ($switch.command -join '|') -cne '/bin/sh|-ec' -or
        ($spec.containers[1].command -join '|') -cne "$watch|run" -or
        ($browser.command -join '|') -cne "$browserTool|run") {
        throw 'Expected the three original Voice processes and a common digest-pinned local image.'
    }

    $native = @($spec.volumes | Where-Object name -CEQ 'callback-station-native')
    $nativeMount = @($switch.volumeMounts | Where-Object name -CEQ 'callback-station-native')
    $esl = @($switch.env | Where-Object name -CEQ 'ESL_PASSWORD')
    if ($native.Count -ne 1 -or $native[0].secret.secretName -cnotmatch '^callback-station-native-[0-9a-f]{12}$' -or
        $native[0].secret.optional -or $nativeMount.Count -ne 1 -or !$nativeMount[0].readOnly -or
        $nativeMount[0].mountPath -cne '/callback-station-native' -or
        $switch.args.Count -ne 1 -or !$switch.args[0].Contains('POUTINE_STATION_KEY_FILE') -or
        $esl.Count -ne 1 -or $esl[0].valueFrom.secretKeyRef.name -cne 'voice-switch-esl' -or
        $esl[0].valueFrom.secretKeyRef.key -cne 'password') {
        throw 'The commissioned V2 Station core or exact switch ESL Secret reference is unavailable.'
    }

    if ($ReserveProtectedBrowserPort) {
        $browserFlag = @($browser.env | Where-Object name -CEQ 'VOICE_BROWSER_ENABLED')
        if ($browserFlag.Count -ne 1 -or $browserFlag[0].valueFrom.configMapKeyRef.name -cne 'voice-route-config' -or
            $browserFlag[0].valueFrom.configMapKeyRef.key -cne 'browserEnabled') {
            throw 'The stock Browser loopback listener does not have its expected local route switch.'
        }
        $browser.env = @(foreach ($setting in $browser.env) {
            if ($setting.name -ceq 'VOICE_BROWSER_ENABLED') { @{name=$setting.name;value='false'} } else { $setting }
        })
    }

    $workerEnv = @(
        @{name='V2_CALLBACK_WORKER_INGRESS';value=$IngressAddress},
        @{name='V2_CALLBACK_WORKER_SERVER_SHA256';value=$IngressServerSHA256}
    )
    if (@($switch.env | Where-Object name -CIn $workerEnv.name).Count) {
        throw 'The switch already contains a scoped callback worker ingress setting.'
    }

    function New-StationLayoutMemory([string] $Name) {
        @{name=$Name;emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    }

    function New-StationLayoutSecret([string] $Name, [string] $SecretName, [string[]] $Paths) {
        @{name=$Name;secret=@{secretName=$SecretName;defaultMode=288;optional=$false;items=@(
            foreach ($file in $Paths) { @{key=$file;path=$file} }
        )}}
    }

    function New-StationLayoutSecurity([int] $Uid) {
        @{runAsNonRoot=$true;runAsUser=$Uid;runAsGroup=$Uid;allowPrivilegeEscalation=$false;
            readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
    }

    $tlsFiles = @('ca.crt','tls.crt','tls.key')
    $addedVolumes = @(
        New-StationLayoutMemory 'station-executor-input'
        New-StationLayoutMemory 'station-relay-control'
        New-StationLayoutMemory 'station-handoff'
        New-StationLayoutMemory 'station-sip-plan'
        New-StationLayoutMemory 'station-pair-executor'
        New-StationLayoutMemory 'station-pair-witness'
        New-StationLayoutMemory 'station-witness-scope'
        New-StationLayoutMemory 'station-browser-adapter-tls'
        New-StationLayoutSecret 'station-claim-tls-source' "$CredentialScope-claim" $tlsFiles
        New-StationLayoutSecret 'station-witness-tls-source' "$CredentialScope-witness" $tlsFiles
        New-StationLayoutSecret 'station-browser-tls-source' "$CredentialScope-browser" $tlsFiles
        New-StationLayoutSecret 'station-executor-key-source' $native[0].secret.secretName @('station-qa-key')
        New-StationLayoutSecret 'station-executor-esl-source' $esl[0].valueFrom.secretKeyRef.name @('password')
    )
    if (@($spec.volumes | Where-Object name -CIn $addedVolumes.name).Count -or
        @($spec.containers.volumeMounts | Where-Object mountPath -Match '^/station-').Count) {
        throw 'The Voice template already contains Station worker mounts.'
    }
    $spec.volumes += $addedVolumes
    # The executor sees only the input it publishes. The relay owns IPC.
    $switch.volumeMounts += @(
        @{name='station-executor-input';mountPath='/station-executor';subPath='private'},
        @{name='station-relay-control';mountPath='/station-relay-control/input';subPath='input'},
        @{name='station-handoff';mountPath='/station-handoff';subPath='private'},
        @{name='station-sip-plan';mountPath='/station-sip-plan';subPath='private'},
        @{name='station-pair-executor';mountPath='/station-pair-executor';subPath='private';readOnly=$true},
        @{name='station-witness-scope';mountPath='/station-witness-provision';subPath='private'}
    )
    $switch.env += $workerEnv

    $resources = @{requests=@{cpu='20m';memory='16Mi'};limits=@{cpu='500m';memory='64Mi'}}
    $initScript = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'callback-station-worker-init.sh')).Replace([string][char]13,'')
    $init = @{
        name='station-worker-init';image=$image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$initScript)
        securityContext=(New-StationLayoutSecurity 65532);resources=$resources
        volumeMounts=@(
            @{name='station-executor-input';mountPath='/setup/native-executor'},
            @{name='station-relay-control';mountPath='/provision'},
            @{name='station-handoff';mountPath='/setup/handoff'},
            @{name='station-sip-plan';mountPath='/setup/sip-plan'},
            @{name='station-pair-executor';mountPath='/setup/claim'},
            @{name='station-pair-witness';mountPath='/setup/witness'},
            @{name='station-witness-scope';mountPath='/setup/witness-scope'},
            @{name='station-browser-adapter-tls';mountPath='/setup/browser'},
            @{name='station-claim-tls-source';mountPath='/sources/claim';readOnly=$true},
            @{name='station-witness-tls-source';mountPath='/sources/witness';readOnly=$true},
            @{name='station-browser-tls-source';mountPath='/sources/browser';readOnly=$true},
            @{name='station-executor-key-source';mountPath='/sources/native';readOnly=$true},
            @{name='station-executor-esl-source';mountPath='/sources/esl';readOnly=$true}
        )
    }
    $spec | Add-Member -NotePropertyName initContainers -NotePropertyValue @($init) -Force

    # Each worker is invoked once for the enrolled attempt by the installed operator.
    $standby = @('/bin/sh','-ec','trap "exit 0" TERM INT; while :; do sleep 3600 & wait "$!"; done')
    $spec.containers += @(
        @{name='station-relay';image=$image;imagePullPolicy='Never';command=$standby
            securityContext=(New-StationLayoutSecurity 65532);resources=$resources
            volumeMounts=@(
                @{name='station-relay-control';mountPath='/station-relay-input';subPath='input';readOnly=$true},
                @{name='station-relay-control';mountPath='/station-relay';subPath='ipc'}
            )
        },
        @{name='station-witness';image=$image;imagePullPolicy='Never';command=$standby;env=$workerEnv
            securityContext=(New-StationLayoutSecurity 65533);resources=$resources
            volumeMounts=@(
                @{name='station-relay-control';mountPath='/station-relay';subPath='ipc';readOnly=$true},
                @{name='station-pair-witness';mountPath='/station-pair-witness';subPath='private';readOnly=$true},
                @{name='station-witness-scope';mountPath='/station-pair-witness/scope.json';subPath='private/scope.json';readOnly=$true}
            )
        },
        @{name='station-browser-adapter';image=$image;imagePullPolicy='Never';command=$standby;env=$workerEnv
            securityContext=(New-StationLayoutSecurity 65534);resources=$resources
            volumeMounts=@(
                @{name='station-handoff';mountPath='/station-handoff';subPath='private';readOnly=$true},
                @{name='station-sip-plan';mountPath='/station-sip-plan';subPath='private';readOnly=$true},
                @{name='station-browser-adapter-tls';mountPath='/station-browser-adapter-tls';subPath='private';readOnly=$true}
            )
        }
    )
    return $candidate
}
