[CmdletBinding(DefaultParameterSetName='CallerEnd')]
param(
    [Parameter(Mandatory)][ValidateSet('Caller','Station')][string] $Role,
    [Parameter(Mandatory)][ValidatePattern('^sha256:[0-9a-f]{64}$')][string] $ExpectedDigest,
    [Parameter(ParameterSetName='StationEnd')][switch] $StationEndsCall,
    [Parameter(ParameterSetName='AgentEnd')][switch] $AgentEndsCall,
    [Parameter(ParameterSetName='BrowserMedia')][switch] $BrowserMedia
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$scope = @('--kubeconfig',$kubeconfig,'--context',$context,'-n',$namespace,'--request-timeout=60s')
$fixtureId = 'voice-media-' + [Guid]::NewGuid().ToString('N')
$binary = Join-Path $runtime $fixtureId
$remote = "/voice-runtime/$fixtureId"

function Invoke-V2Kube {
    & $kubectl @scope @args
    if ($LASTEXITCODE -ne 0) { throw "V2 station fixture failed while running kubectl $($args[0])." }
}

function Get-VerifiedVoicePod {
    $selector = 'app.kubernetes.io/name=voice-switch,projectpoutine.version=v2'
    $pods = Invoke-V2Kube get pods -l $selector -o json | ConvertFrom-Json
    $running = @($pods.items | Where-Object { !$_.metadata.deletionTimestamp })
    if ($running.Count -ne 1) { throw 'Expected exactly one running V2 voice pod.' }
    $voice = $running[0]
    $container = @($voice.spec.containers | Where-Object name -CEQ 'voice-switch')
    $status = @($voice.status.containerStatuses | Where-Object name -CEQ 'voice-switch')
    if ($voice.metadata.name -cnotmatch '^voice-switch-[a-z0-9-]+$' -or $voice.metadata.namespace -cne $namespace -or
        $voice.spec.hostNetwork -or $voice.spec.hostPID -or $voice.spec.automountServiceAccountToken -ne $false -or
        $container.Count -ne 1 -or $status.Count -ne 1 -or !$status[0].ready -or
        $container[0].image -cnotlike "*@$ExpectedDigest" -or $status[0].imageID -cnotlike "*$ExpectedDigest") {
        throw 'The private V2 switch identity or expected image digest did not match.'
    }
    $deployment = Invoke-V2Kube get deployment voice-switch -o json | ConvertFrom-Json
    $owner = $voice.metadata.ownerReferences | Where-Object { $_.controller -and $_.kind -ceq 'ReplicaSet' }
    if ($deployment.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $deployment.spec.replicas -ne 1 -or $deployment.spec.strategy.type -cne 'Recreate' -or !$owner) {
        throw 'Unexpected V2 voice deployment ownership.'
    }
    $replicaSet = Invoke-V2Kube get replicaset $owner.name -o json | ConvertFrom-Json
    if ($replicaSet.metadata.uid -cne $owner.uid -or
        $replicaSet.metadata.ownerReferences[0].uid -cne $deployment.metadata.uid) {
        throw 'Voice pod is outside the verified V2 deployment.'
    }
    return $voice
}

function Start-VoicePodExec([string] $PodName, [string] $Command) {
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = $kubectl
    $commandFormat = '--kubeconfig "{0}" --context {1} -n {2} --request-timeout=60s exec -i {3} -c voice-switch -- {4}'
    $start.Arguments = $commandFormat -f $kubeconfig,$context,$namespace,$PodName,$Command
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardInput = $true
    return [Diagnostics.Process]::Start($start)
}

function Stop-VoicePodExec($Process) {
    if (!$Process.HasExited) { $Process.Kill() }
    $Process.Dispose()
}

function Write-StationCode([IO.Stream] $Stream, [Security.SecureString] $Code) {
    $length = 32
    if ($Code.Length -ne $length) { throw 'Expected a 32-character lowercase hexadecimal station code.' }
    $pointer = [Runtime.InteropServices.Marshal]::SecureStringToGlobalAllocUnicode($Code)
    $bytes = [byte[]]::new($length + 1)
    try {
        for ($index = 0; $index -lt $length; $index++) {
            $character = [Runtime.InteropServices.Marshal]::ReadInt16($pointer, 2 * $index)
            if (!(($character -ge 48 -and $character -le 57) -or ($character -ge 97 -and $character -le 102))) {
                throw 'Expected a 32-character lowercase hexadecimal station code.'
            }
            $bytes[$index] = [byte]$character
        }
        $bytes[$length] = 10
        $Stream.Write($bytes, 0, $bytes.Length)
        $Stream.Flush()
    } finally {
        [Array]::Clear($bytes, 0, $bytes.Length)
        [Runtime.InteropServices.Marshal]::ZeroFreeGlobalAllocUnicode($pointer)
    }
}

if (!(Test-Path -LiteralPath $kubeconfig -PathType Leaf) -or
    (Invoke-V2Kube config current-context) -cne $context -or
    (Invoke-V2Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -cne 'https://127.0.0.1:26472' -or
    (Invoke-V2Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Could not verify the standalone V2 cluster.'
}
$config = Invoke-V2Kube get configmap voice-route-config -o json | ConvertFrom-Json
if ($config.metadata.labels.'projectpoutine.version' -cne 'v2') {
    throw 'The voice fixture configuration does not belong to V2.'
}
if ($BrowserMedia -and ($Role -ne 'Caller' -or $config.data.browserEnabled -cne 'true')) {
    throw 'Browser media requires the Caller role and a browser-enabled isolated V2 test queue.'
}
if ($config.data.mediaEnabled -cne 'true') {
    throw 'Enable media on an isolated V2 test queue first.'
}
$pod = Get-VerifiedVoicePod
$mode = if ($BrowserMedia) { 'browser-caller' } elseif ($Role -eq 'Caller') {
    if ($StationEndsCall -or $AgentEndsCall) { 'bridge-caller-remote-bye' } else { 'bridge-caller' }
} else {
    if ($StationEndsCall) { 'bridge-station-bye' } else { 'bridge-station' }
}

$settings = @{
    GOOS='linux'; GOARCH='amd64'; CGO_ENABLED='0'; GOCACHE=(Join-Path $runtime 'go-cache')
    GOTOOLCHAIN='local'; GOPROXY='off'; GOSUMDB='off'; GOENV='off'; GOWORK='off'; GOFLAGS=''
}
$previous = @{}
$staged = $false
Push-Location -LiteralPath $root
try {
    foreach ($entry in $settings.GetEnumerator()) {
        $previous[$entry.Key] = [Environment]::GetEnvironmentVariable($entry.Key, 'Process')
        [Environment]::SetEnvironmentVariable($entry.Key, $entry.Value, 'Process')
    }
    & go.exe build -trimpath -ldflags '-s -w' -o $binary ./deploy/voice/mediaqa
    if ($LASTEXITCODE -ne 0) { throw 'Could not compile the local two-leg SIP fixture.' }
    $sha = (Get-FileHash -LiteralPath $binary -Algorithm SHA256).Hash.ToLowerInvariant()
    $stageScript = @'
set -eu
test "$(id -u)" = 65532
umask 077
mkdir __ROOT__
cleanup() { rm -f __ROOT__/fixture; rmdir __ROOT__; }
trap cleanup EXIT
cat > __ROOT__/fixture
printf '%s  %s\n' __SHA__ __ROOT__/fixture | sha256sum -c --status -
chmod 0700 __ROOT__/fixture
trap - EXIT
'@
    $stageScript = $stageScript.Replace('__ROOT__',$remote).Replace('__SHA__',$sha).Replace([string][char]13,'')
    $encoded = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($stageScript))
    $stageCommand = 'sh -ec "eval \"$(printf %s ' + $encoded + ' | base64 -d)\""'
    $stage = Start-VoicePodExec $pod.metadata.name $stageCommand
    try {
        $file = [IO.File]::OpenRead($binary)
        try {
            if (!$file.CopyToAsync($stage.StandardInput.BaseStream).Wait(15000)) {
                throw 'Interrupted while staging the local SIP fixture.'
            }
        } finally {
            $file.Dispose()
            $stage.StandardInput.Close()
        }
        if (!$stage.WaitForExit(20000) -or $stage.ExitCode -ne 0) { throw 'Could not stage the fixture on the V2 switch.' }
        $staged = $true
    } finally { Stop-VoicePodExec $stage }

    $stationCode = $null
    try {
        if ($Role -eq 'Station') {
            $stationCode = Read-Host 'Paste the station code from the Agent workspace' -AsSecureString
        }
        $launchUID = Invoke-V2Kube get pod $pod.metadata.name -o 'jsonpath={.metadata.uid}'
        if ($launchUID -cne $pod.metadata.uid) { throw 'The V2 voice pod changed during setup.' }
        $call = Start-VoicePodExec $pod.metadata.name "timeout 55 $remote/fixture $mode"
        try {
            if ($stationCode) { Write-StationCode $call.StandardInput.BaseStream $stationCode }
            $call.StandardInput.Close()
            if (!$call.WaitForExit(56000) -or $call.ExitCode -ne 0) { throw 'The local SIP media fixture did not complete.' }
        } finally { Stop-VoicePodExec $call }
    } finally { if ($stationCode) { $stationCode.Dispose() } }
} finally {
    Pop-Location
    foreach ($entry in $previous.GetEnumerator()) {
        [Environment]::SetEnvironmentVariable($entry.Key, $entry.Value, 'Process')
    }
    if (Test-Path -LiteralPath $binary -PathType Leaf) { Remove-Item -LiteralPath $binary }
    if ($staged) {
        $cleanupArgs = @('exec',$pod.metadata.name,'-c','voice-switch','--','sh','-ec',"rm -f $remote/fixture; rmdir $remote")
        $current = Invoke-V2Kube get pod $pod.metadata.name --ignore-not-found -o 'jsonpath={.metadata.uid}'
        if ($current -ceq $pod.metadata.uid) { Invoke-V2Kube @cleanupArgs }
    }
}
