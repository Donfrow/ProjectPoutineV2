[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('^sha256:[a-f0-9]{64}$')][string] $VoiceDigest,
    [Parameter(Mandatory)][string] $Probe
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$scope = @('--kubeconfig',(Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'),
    '--context','k3d-projectpoutine-v2-dev','--request-timeout=12s')
$namespace = 'ppv2-preflight-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,10)
$probePath = (Resolve-Path -LiteralPath $Probe).Path

function Invoke-PreflightKube {
    & kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw 'Disposable native preflight Kubernetes command failed.' }
}

function Publish-PreflightObject($Object) {
    ($Object | ConvertTo-Json -Depth 20 -Compress) | & kubectl @scope create -f -
    if ($LASTEXITCODE -ne 0) { throw 'Could not create the disposable native preflight object.' }
}

if ((Invoke-PreflightKube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Invoke-PreflightKube get namespace projectpoutine-v2 -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Expected the dedicated local V2 cluster.'
}
$voiceYaml = Get-Content -Raw -LiteralPath (Join-Path $root 'deploy/voice/voice.yaml')
$start = $voiceYaml.IndexOf('<document type="freeswitch/xml">')
$finish = $voiceYaml.IndexOf('</document>', $start)
if ($start -lt 0 -or $finish -le $start) { throw 'The local fixed switch XML is unavailable.' }
$xml = [xml]$voiceYaml.Substring($start,$finish-$start+'</document>'.Length)
$profiles = $xml.SelectSingleNode('/document/section[@name="configuration"]/configuration[@name="sofia.conf"]/profiles')
$guard = $profiles.SelectSingleNode('profile[@name="voice-switch"]').CloneNode($true)
$guard.SetAttribute('name','voice-callback-guard')
$settings = $guard.SelectSingleNode('settings')
$settings.SelectSingleNode('param[@name="sip-port"]').SetAttribute('value','5072')
$bind = $xml.CreateElement('param')
$bind.SetAttribute('name','bind-params')
$bind.SetAttribute('value','transport=udp')
$null = $settings.AppendChild($bind)
$null = $profiles.AppendChild($guard)

$image = "docker.io/projectpoutine-v2/voice@$VoiceDigest"
$startup = @'
set -eu
umask 077
mkdir -p "$HOME/conf" "$HOME/log" "$HOME/run" "$HOME/db" "$HOME/tmp" "$HOME/cache" "$HOME/storage" "$HOME/recordings"
secret=$(od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n')
printf %s "$secret" > "$HOME/preflight-password"
sed "s/__VOICE_ESL_PASSWORD__/$secret/" /fixture/freeswitch.xml > "$HOME/conf/freeswitch.xml"
printf '[probe]\nhost => 127.0.0.1\nport => 8021\npassword => %s\n' "$secret" > "$HOME/.fs_cli_conf"
unset secret
exec /opt/freeswitch/bin/freeswitch -nf -nc -nonat -nonatmap -base "$HOME" -conf "$HOME/conf" -mod /opt/freeswitch/mod -log "$HOME/log" -run "$HOME/run" -db "$HOME/db" -temp "$HOME/tmp" -cache "$HOME/cache" -storage "$HOME/storage" -recordings "$HOME/recordings"
'@

$labels = @{'projectpoutine.version'='v2';'projectpoutine.fixture'=$namespace}
$uid = $null
try {
    Publish-PreflightObject @{apiVersion='v1';kind='Namespace';metadata=@{name=$namespace;labels=$labels}}
    $uid = Invoke-PreflightKube get namespace $namespace -o 'jsonpath={.metadata.uid}'
    $meta = @{name='preflight';namespace=$namespace;labels=$labels}
    Publish-PreflightObject @{apiVersion='networking.k8s.io/v1';kind='NetworkPolicy';metadata=$meta
        spec=@{podSelector=@{};policyTypes=@('Ingress','Egress');ingress=@();egress=@()}}
    Publish-PreflightObject @{apiVersion='v1';kind='ConfigMap';metadata=$meta;immutable=$true;data=@{'freeswitch.xml'=$xml.OuterXml}}
    Publish-PreflightObject @{apiVersion='v1';kind='Pod';metadata=$meta;spec=@{
        activeDeadlineSeconds=90;restartPolicy='Never';automountServiceAccountToken=$false;enableServiceLinks=$false
        securityContext=@{runAsNonRoot=$true;runAsUser=65532;runAsGroup=65532;fsGroup=65532;seccompProfile=@{type='RuntimeDefault'}}
        containers=@(@{name='switch';image=$image;imagePullPolicy='Never';command=@('/bin/sh','-ec');args=@($startup.Replace("`r`n","`n"))
            env=@(@{name='HOME';value='/voice-runtime'})
            securityContext=@{allowPrivilegeEscalation=$false;readOnlyRootFilesystem=$true;capabilities=@{drop=@('ALL')}}
            resources=@{requests=@{cpu='25m';memory='64Mi'};limits=@{cpu='1';memory='256Mi'}}
            volumeMounts=@(@{name='fixture';mountPath='/fixture';readOnly=$true},@{name='runtime';mountPath='/voice-runtime'})
            readinessProbe=@{exec=@{command=@('/bin/sh','-ec',"/opt/freeswitch/bin/fs_cli -n -x 'sofia status profile voice-callback-guard' probe | grep -q 'voice-callback-guard'")};periodSeconds=1}
        })
        volumes=@(@{name='fixture';configMap=@{name='preflight'}},@{name='runtime';emptyDir=@{sizeLimit='64Mi'}})
    }}
    Invoke-PreflightKube -n $namespace wait pod/preflight --for=condition=Ready --timeout=35s
    $id = Invoke-PreflightKube -n $namespace get pod preflight -o 'jsonpath={.status.containerStatuses[0].imageID}'
    if ($id -cnotlike "*@$VoiceDigest") { throw 'The disposable switch image did not match the requested digest.' }
    Push-Location -LiteralPath (Split-Path -Parent $probePath)
    try { Invoke-PreflightKube -n $namespace cp (Split-Path -Leaf $probePath) 'preflight:/voice-runtime/probe' }
    finally { Pop-Location }
    Invoke-PreflightKube -n $namespace exec preflight '--' chmod 0500 /voice-runtime/probe
    Invoke-PreflightKube -n $namespace exec preflight '--' env V2_CALLBACK_PREFLIGHT_NATIVE_QA=present /voice-runtime/probe '-test.run=^TestNativeRecipientProfilePreflight$' '-test.v'
    # Sofia refuses profile stop until the profile has been up for ten seconds.
    Start-Sleep -Seconds 10
    Invoke-PreflightKube -n $namespace exec preflight '--' /opt/freeswitch/bin/fs_cli -n -x 'sofia profile voice-callback-guard stop wait' probe
    Invoke-PreflightKube -n $namespace exec preflight '--' env V2_CALLBACK_PREFLIGHT_NATIVE_QA=absent /voice-runtime/probe '-test.run=^TestNativeRecipientProfilePreflight$' '-test.v'
} finally {
    if ($uid -and (Invoke-PreflightKube get namespace $namespace -o 'jsonpath={.metadata.uid}') -ceq $uid) {
        Invoke-PreflightKube delete namespace $namespace --wait=false
    }
}
