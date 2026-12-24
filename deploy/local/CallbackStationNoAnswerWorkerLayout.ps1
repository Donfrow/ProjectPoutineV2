function Add-CallbackStationNoAnswerWorkerLayout {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory)] $Template,
        [Parameter(Mandatory)][ValidatePattern('\A[a-f0-9]{10}\z')][string] $CandidateScope,
        [Parameter(Mandatory)][ValidatePattern('\Acallback-station-delivery-[a-f0-9]{10}\z')][string] $DeliveryCredentialScope,
        [Parameter(Mandatory)][string] $StationSpoolClaim,
        [Parameter(Mandatory)][string] $RecipientSpoolClaim
    )

    $candidate = ConvertTo-Json -InputObject $Template -Depth 55 -Compress | ConvertFrom-Json
    $spec = $candidate.spec
    $security = $spec.securityContext
    $baseNames = 'voice-switch|voice-observer|voice-browser|station-relay|station-witness|station-browser-adapter|' +
        'station-prebridge-plan-publisher|station-recipient-control|station-terminal-writer|station-terminal-inspect|' +
        'station-terminal-proof|station-physical-transfer|station-physical-admission|station-recipient-broker|' +
        'station-recipient-reader|station-park-proof-reporter|station-physical-end|station-physical-terminal-pair|' +
        'station-physical-wrap|station-physical-pickup-project|station-completion-plan-publisher|' +
        'station-physical-bridge|station-physical-pickup-native|station-physical-connected'
    $initNames = 'station-worker-init|station-prebridge-init|station-prebridge-custody-init|station-completion-worker-init|station-middle-worker-init'
    $image = $spec.containers[0].image
    if ($candidate.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $candidate.metadata.labels.'app.kubernetes.io/name' -cne 'voice-switch' -or
        ($spec.containers.name -join '|') -cne $baseNames -or ($spec.initContainers.name -join '|') -cne $initNames -or
        $image -cnotmatch '\Adocker\.io/projectpoutine-v2/voice@sha256:(?!0{64}\z)[a-f0-9]{64}\z' -or
        @((@($spec.containers) + @($spec.initContainers)) | Where-Object {
            $_.image -cne $image -or $_.imagePullPolicy -cne 'Never' -or $_.envFrom
        }).Count -or $spec.ephemeralContainers -or $spec.hostNetwork -or $spec.hostPID -or $spec.hostIPC -or
        $spec.shareProcessNamespace -or $spec.automountServiceAccountToken -ne $false -or $spec.enableServiceLinks -ne $false -or
        !$security.runAsNonRoot -or $security.runAsUser -ne 65532 -or $security.runAsGroup -ne 65532 -or $security.fsGroup -ne 65532 -or
        $security.fsGroupChangePolicy -cne 'OnRootMismatch' -or $security.seccompProfile.type -cne 'RuntimeDefault') {
        throw 'Expected the exact 24-actor protected V2 Voice template before adding no-answer workers.'
    }
    Assert-CallbackStationPhysicalWorkerStorage $spec -IncludeMiddle
    if ($StationSpoolClaim -cne "callback-station-no-answer-station-spool-$CandidateScope" -or
        $RecipientSpoolClaim -cne "callback-station-no-answer-recipient-spool-$CandidateScope" -or
        @($spec.volumes | Where-Object { $_.persistentVolumeClaim.claimName -cin @($StationSpoolClaim,$RecipientSpoolClaim) }).Count) {
        throw 'No-answer witness spools require separate, unused claims within the exact candidate scope.'
    }
    if ($candidate.metadata.annotations.'projectpoutine.station-no-answer-candidate' -or
        @($spec.volumes | Where-Object name -CLike 'no-answer-*').Count -or
        @($spec.containers.env | Where-Object name -CEQ 'V2_CALLBACK_STATION_PHYSICAL_RINGING').Count) {
        throw 'Expected an unmodified baseline without a no-answer candidate.'
    }
    $voice = $spec.containers[0]
    $esl = @($voice.env | Where-Object name -CEQ 'ESL_PASSWORD')
    $receiver = @($voice.env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_INGRESS')
    $pin = @($voice.env | Where-Object name -CEQ 'V2_CALLBACK_WORKER_SERVER_SHA256')
    $terminalSource = @($spec.volumes | Where-Object name -CEQ 'completion-report-tls-source')
    if ($esl.Count -ne 1 -or $esl[0].valueFrom.secretKeyRef.name -cne 'voice-switch-esl' -or
        $esl[0].valueFrom.secretKeyRef.key -cne 'password' -or $receiver.Count -ne 1 -or $receiver[0].valueFrom -or
        $receiver[0].value -cnotmatch '\A(10\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}|172\.(1[6-9]|2[0-9]|3[01])\.[0-9]{1,3}\.[0-9]{1,3}|192\.168\.[0-9]{1,3}\.[0-9]{1,3}):9443\z' -or
        $pin.Count -ne 1 -or $pin[0].valueFrom -or $pin[0].value -cnotmatch '\A(?!0{64}\z)[a-f0-9]{64}\z' -or
        $terminalSource.Count -ne 1 -or $terminalSource[0].secret.secretName -cne "$DeliveryCredentialScope-terminal-reporter") {
        throw 'Expected the existing scoped private Voice receiver, TLS pin and ESL inputs.'
    }
    $addressText = $receiver[0].value.Split(':')[0]
    $address = $null
    if (![Net.IPAddress]::TryParse($addressText,[ref]$address) -or $address.ToString() -cne $addressText) {
        throw 'The private Voice receiver must have one canonical IPv4 address.'
    }

    $roles = @(
        @{ name='station'; uid=65554; claim=$StationSpoolClaim }
        @{ name='recipient'; uid=65555; claim=$RecipientSpoolClaim }
        @{ name='apply'; uid=65556; claim=$null }
    )
    $identityFiles = @('ca.crt','tls.crt','tls.key')
    $resources = @{requests=@{cpu='25m';memory='8Mi'};limits=@{cpu='250m';memory='64Mi'}}
    $transport = @(
        @{name='V2_CALLBACK_WORKER_INGRESS';value=$receiver[0].value},
        @{name='V2_CALLBACK_WORKER_SERVER_SHA256';value=$pin[0].value},
        @{name='V2_CALLBACK_STATION_PHYSICAL_RINGING';value='1'}
    )
    $standby = 'trap ''exit 0'' TERM INT; while :; do sleep 3600 & wait "$!"; done'
    $spoolStandby = @(
        'set -eu',
        'umask 077',
        'spool=/station-no-answer-spool/private',
        'test ! -L "$spool"',
        'if [ ! -e "$spool" ]; then mkdir "$spool"; chmod g-s "$spool"; chmod 0700 "$spool"; fi',
        'test -d "$spool"',
        'test "$(stat -c ''%u:%g:%a'' "$spool")" = "$(id -u):65532:700"'
    ) -join "`n"
    $gateName = 'no-answer-gate'
    $gatePath = '/station-no-answer-gate'
    $gateStandby = @'
test "$(id -u):$(id -g)" = '65555:65532'
for dir in /station-no-answer-gate/gate /station-no-answer-gate/gate/control; do
    test ! -L "$dir"
    if [ ! -e "$dir" ]; then
        mkdir "$dir"
        chmod 2750 "$dir"
    fi
    test -d "$dir"
    test "$(stat -c '%u:%g:%a' "$dir")" = '65555:65532:2750'
done
'@
    $admission = $spec.containers | Where-Object name -CEQ 'station-physical-admission'
    $publisher = $spec.containers | Where-Object name -CEQ 'station-completion-plan-publisher'
    $prebridgeInit = $spec.initContainers | Where-Object name -CEQ 'station-prebridge-init'
    $signerInitMount = @($prebridgeInit.volumeMounts | Where-Object name -CEQ 'prebridge-admission-signer')
    $admissionParent = @($admission.volumeMounts | Where-Object mountPath -CEQ '/station-physical-admission')
    if ($admission.securityContext.runAsUser -ne 65538 -or $admission.securityContext.runAsGroup -ne 65538 -or
        !$admission.securityContext.readOnlyRootFilesystem -or $admission.securityContext.allowPrivilegeEscalation -ne $false -or
        $publisher.securityContext.runAsUser -ne 65532 -or $publisher.securityContext.runAsGroup -ne 65532 -or
        !$publisher.securityContext.readOnlyRootFilesystem -or $publisher.securityContext.allowPrivilegeEscalation -ne $false -or
        $signerInitMount.Count -ne 1 -or $signerInitMount[0].mountPath -cne '/prepare/admission-signer' -or $signerInitMount[0].readOnly -or
        $admissionParent.Count -ne 1 -or $admissionParent[0].name -cne 'prebridge-admission-signer' -or
        $admissionParent[0].subPath -cne 'private' -or !$admissionParent[0].readOnly -or
        $prebridgeInit.securityContext.runAsUser -ne 65532 -or $prebridgeInit.securityContext.runAsGroup -ne 65532 -or
        $prebridgeInit.command.Count -ne 3 -or $prebridgeInit.command[2] -cnotmatch 'blank_file /prepare/admission-signer/private/scope\.json 440' -or
        @($admission.volumeMounts | Where-Object { $_.mountPath -cin @($gatePath,'/station-physical-admission/no-answer.json') }).Count -or
        @($publisher.volumeMounts | Where-Object mountPath -CEQ '/station-no-answer-admission-scope/input').Count) {
        throw 'The no-answer gate requires the exact isolated admission and publication lanes.'
    }
    # The container runtime must find the nested file mountpoint in the read-only parent.
    $prebridgeInit.command[2] += "`n" + @'
mountpoint=/prepare/admission-signer/private/no-answer.json
test ! -L "$mountpoint"
if [ ! -e "$mountpoint" ]; then
    (set -C; : > "$mountpoint")
    chmod 0440 "$mountpoint"
fi
test -f "$mountpoint" && test "$(stat -c '%u:%g:%a:%h:%s' "$mountpoint")" = '65532:65532:440:1:0'
'@
    $admission.securityContext.runAsGroup = 65532
    $admission.volumeMounts += [pscustomobject]@{name=$gateName;mountPath=$gatePath;readOnly=$true}
    $admission.volumeMounts += [pscustomobject]@{name='no-answer-admission-scope';mountPath='/station-physical-admission/no-answer.json';
        subPath='input/no-answer.json';readOnly=$true}
    $admissionEnv = @($admission.env | Where-Object { $_ }) + @([pscustomobject]@{name='V2_CALLBACK_STATION_PHYSICAL_RINGING';value='1'})
    if ($admission.PSObject.Properties['env']) { $admission.env = $admissionEnv }
    else { $admission | Add-Member -NotePropertyName env -NotePropertyValue $admissionEnv }
    $publisher.volumeMounts += [pscustomobject]@{name='no-answer-admission-scope';mountPath='/station-no-answer-admission-scope/input';
        subPath='input'}
    $addedVolumes = @(
        @{name='no-answer-esl-source';secret=@{secretName='voice-switch-esl';defaultMode=288;optional=$false;
            items=@(@{key='password';path='password'})}},
        @{name=$gateName;emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
        @{name='no-answer-admission-scope';emptyDir=@{medium='Memory';sizeLimit='1Mi'}}
    )
    $initMounts = @(
        @{name='no-answer-esl-source';mountPath='/sources/esl';readOnly=$true},
        @{name='no-answer-admission-scope';mountPath='/setup/admission/scope'}
    )
    foreach ($role in $roles) {
        $lane = "no-answer-$($role.name)"
        $addedVolumes += @(
            @{name="$lane-scope";emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
            @{name="$lane-tls";emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
            @{name="$lane-tls-source";secret=@{secretName="$DeliveryCredentialScope-$lane";defaultMode=288;optional=$false;
                items=@($identityFiles | ForEach-Object { @{key=$_;path=$_} })}}
        )
        $initMounts += @(
            @{name="$lane-scope";mountPath="/setup/$($role.name)/scope"},
            @{name="$lane-tls";mountPath="/setup/$($role.name)/tls"},
            @{name="$lane-tls-source";mountPath="/sources/$($role.name)/tls";readOnly=$true}
        )
        $publisher.volumeMounts += [pscustomobject]@{
            name="$lane-scope";mountPath="/station-$lane-scope/input";subPath='input'
        }
        $mounts = @(
            @{name="$lane-scope";mountPath='/station-no-answer-scope';readOnly=$true},
            @{name="$lane-tls";mountPath='/station-no-answer-tls';readOnly=$true}
        )
        $entry = $standby
        if ($role.claim) {
            $addedVolumes += @(
                @{name="$lane-esl";emptyDir=@{medium='Memory';sizeLimit='1Mi'}},
                @{name="$lane-spool";persistentVolumeClaim=@{claimName=$role.claim}}
            )
            $initMounts += @{name="$lane-esl";mountPath="/setup/$($role.name)/esl"}
            $mounts += @{name="$lane-esl";mountPath='/station-no-answer-scope/input/esl-password';
                subPath='input/esl-password';readOnly=$true}
            $mounts += @{name="$lane-spool";mountPath='/station-no-answer-spool'}
            $entry = $spoolStandby + "`n" + $standby
        }
        if ($role.name -ceq 'recipient') {
            $mounts += @{name=$gateName;mountPath=$gatePath}
            $entry = $spoolStandby + "`n" + $gateStandby + "`n" + $standby
        }
        $spec.containers += [pscustomobject]@{
            name="station-$lane";image=$image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$entry)
            terminationMessagePath='/dev/termination-log';terminationMessagePolicy='File'
            env=$transport;resources=$resources;volumeMounts=$mounts
            securityContext=@{runAsNonRoot=$true;runAsUser=$role.uid;runAsGroup=65532;readOnlyRootFilesystem=$true
                allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}}
        }
    }
    $initializer = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'callback-station-no-answer-worker-init.sh')).Replace([string][char]13,'')
    # A file subPath pins the inode. The isolated publisher must fill this
    # placeholder in place once and seal it to 0440 before releasing admission.
    $initializer += "`n" + @'
prepare_input /setup/admission/scope/input
admission=/setup/admission/scope/input/no-answer.json
test ! -L "$admission"
if [ ! -e "$admission" ]; then (set -C; : > "$admission"); fi
chmod 0440 "$admission"
test -f "$admission" && test ! -s "$admission"
test "$(stat -c '%u:%g:%a:%h' "$admission")" = '65532:65532:440:1'
'@
    $spec.initContainers += [pscustomobject]@{
        name='station-no-answer-worker-init';image=$image;imagePullPolicy='Never';command=@('/bin/sh','-ec',$initializer)
        terminationMessagePath='/dev/termination-log';terminationMessagePolicy='File'
        resources=$resources;volumeMounts=$initMounts
        securityContext=@{runAsNonRoot=$true;runAsUser=65532;runAsGroup=65532;readOnlyRootFilesystem=$true
            allowPrivilegeEscalation=$false;capabilities=@{drop=@('ALL')}}
    }
    $spec.volumes += $addedVolumes
    if (!$candidate.metadata.PSObject.Properties['annotations'] -or $null -eq $candidate.metadata.annotations) {
        $candidate.metadata | Add-Member -NotePropertyName annotations -NotePropertyValue ([pscustomobject]@{}) -Force
    }
    $candidate.metadata.annotations | Add-Member -NotePropertyName 'projectpoutine.station-no-answer-candidate' -NotePropertyValue $CandidateScope
    return $candidate
}
