[CmdletBinding()]
param(
    [Parameter(Mandatory)][string] $CandidateArchive,
    [Parameter(Mandatory)][ValidatePattern('^sha256:[0-9a-f]{64}$')][string] $ImageDigest,
    [Parameter(Mandatory)][ValidatePattern('^[0-9a-f]{64}$')][string] $ArchiveSHA256,
    [switch] $ExportProof,
    [switch] $OrdinarySip
)

$ErrorActionPreference = 'Stop'
if ($OrdinarySip -and $ExportProof) { throw 'The ordinary SIP suite produces no physical ringing receipt.' }
$root = (Resolve-Path (Join-Path $PSScriptRoot '../../..')).Path
$archive = (Resolve-Path -LiteralPath $CandidateArchive).Path
if ((Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash.ToLowerInvariant() -cne $ArchiveSHA256) {
    throw 'The physical ringing candidate archive does not match its pinned checksum.'
}
$tar = (Get-Command tar.exe -CommandType Application).Source
$docker = (Get-Command docker.exe -CommandType Application).Source
$index = & $tar -xOf $archive index.json | ConvertFrom-Json
if ($LASTEXITCODE -or @($index.manifests).Count -ne 1 -or $index.manifests[0].digest -cne $ImageDigest -or
    $index.manifests[0].platform.os -cne 'linux' -or $index.manifests[0].platform.architecture -cne 'amd64') {
    throw 'Expected the exact native Linux candidate manifest.'
}

$startup = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'physical-ringing-start.sh')) -replace '\r', ''
if ($startup -cnotmatch 'exec /opt/freeswitch/bin/freeswitch -nf -nc -nonat -nonatmap') {
    throw 'The protected SIP fixture configuration could not be located.'
}

$settings = @{
    GOOS = 'linux'; GOARCH = 'amd64'; CGO_ENABLED = '0'; GOENV = 'off'; GOFLAGS = ''
    GOWORK = 'off'; GOTOOLCHAIN = 'local'; GOPROXY = 'off'; GOSUMDB = 'off'; GOTELEMETRY = 'off'
    GOCACHE = (Join-Path $root 'bin/projectpoutine-v2/go-cache')
    GOMODCACHE = (Join-Path $root 'bin/projectpoutine-v2/go-module-cache')
}
$original = @{}
$work = New-Item -ItemType Directory -Path (Join-Path $root ('.cache/physical-ringing-' + [guid]::NewGuid().ToString('N')))
$utf8 = [Text.UTF8Encoding]::new($false)
Push-Location -LiteralPath $root
try {
    foreach ($setting in $settings.GetEnumerator()) {
        $original[$setting.Key] = [Environment]::GetEnvironmentVariable($setting.Key, 'Process')
        [Environment]::SetEnvironmentVariable($setting.Key, $setting.Value, 'Process')
    }
    & go.exe test -tags callbackstationqa -c -o (Join-Path $work.FullName 'ringing.test') ./cmd/voicewatch
    if ($LASTEXITCODE) { throw 'Physical ringing fixture compilation failed.' }
    if ($OrdinarySip) {
        # Match the private callback dialplan and timing in Test-Voice.ps1.
        $body = [regex]::Match($startup, '(?s)<document\b.*?</document>')
        if (!$body.Success) { throw 'Missing fixture dialplan.' }
        [xml] $xml = $body.Value
        $xml.SelectSingleNode('//context[@name="voice-switch"]/extension[@name="voice-switch-station"]/condition/action[@data="park_timeout=8:ALLOTTED_TIMEOUT"]').SetAttribute('data','park_timeout=15:ALLOTTED_TIMEOUT')
        $xml.SelectSingleNode('//configuration[@name="switch.conf"]/settings/param[@name="sessions-per-second"]').SetAttribute('value','4')
        $xml.SelectSingleNode('//context[@name="voice-callback-qualification"]/extension/condition/action[@data="park_timeout=22:ALLOTTED_TIMEOUT"]').SetAttribute('data','park_timeout=5:ALLOTTED_TIMEOUT')
        $startup = $startup.Replace($body.Value,$xml.OuterXml)
    }
    [IO.File]::WriteAllText((Join-Path $work.FullName 'start.sh'), $startup, $utf8)
    $runner = @'
set -eu
/bin/sh /qa/start.sh >/voice-runtime/switch.out 2>&1 &
switch_pid=$!
trap 'kill -TERM "$switch_pid" 2>/dev/null || true' EXIT
for i in $(seq 1 30); do
  if /opt/freeswitch/bin/fs_cli -n -x status voice-switch 2>/dev/null | grep -q '^UP '; then break; fi
  sleep 0.3
done
kill -0 "$switch_pid"
/opt/freeswitch/bin/fs_cli -n -x status voice-switch 2>/dev/null | grep -q '^UP '
export V2_CALLBACK_DISPOSABLE_PHYSICAL_RINGING=1
V2_VOICE_CALLBACK_QA_PASSWORD=$(cat /voice-runtime/transfer-qa-credential)
export V2_VOICE_CALLBACK_QA_PASSWORD
/qa/ringing.test -test.v -test.run=^TestNativePhysicalCallbackRinging$ -test.timeout=60s
'@
    if ($OrdinarySip) {
        $runner = $runner.Replace('V2_CALLBACK_DISPOSABLE_PHYSICAL_RINGING=1','V2_VOICE_CALLBACK_QA=1 TMPDIR=/voice-runtime/temp').
            Replace('^TestNativePhysicalCallbackRinging$ -test.timeout=60s','^TestNativeCallbackQualification$ -test.timeout=90s')
    }
    [IO.File]::WriteAllText((Join-Path $work.FullName 'run.sh'), ($runner -replace '\r', ''), $utf8)
    & $docker --context desktop-linux image load -i $archive
    if ($LASTEXITCODE) { throw 'Could not import the pinned offline native candidate.' }
    $image = "projectpoutine-v2/voice@$ImageDigest"
    $importedId = & $docker --context desktop-linux image inspect --format '{{.Id}}' $image
    if ($LASTEXITCODE -or $importedId -cne $ImageDigest) { throw 'Imported native candidate did not preserve its exact identity.' }
    $arguments = @('--context', 'desktop-linux', 'run', '--rm', '--pull', 'never', '--network', 'none', '--read-only',
        '--user', '65532:65532', '--cap-drop', 'ALL', '--security-opt', 'no-new-privileges',
        '--tmpfs', '/voice-runtime:rw,nosuid,nodev,uid=65532,gid=65532,mode=0700', '--env', 'HOME=/voice-runtime',
        '--mount', "type=bind,source=$($work.FullName),target=/qa,readonly")
    if ($ExportProof) { $arguments += @('--env', 'V2_CALLBACK_DISPOSABLE_PHYSICAL_RINGING_EXPORT=1') }
    $arguments += @('--entrypoint', '/bin/sh', $image, '/qa/run.sh')
    if ($OrdinarySip) {
        $output = @(& $docker @arguments)
        $output
        if (@($output -cmatch '^\s+--- PASS: TestNativeCallbackQualification/').Count -ne 6 -or
            !($output -cmatch '^--- PASS: TestNativeCallbackQualification \(')) {
            throw 'The ordinary SIP suite did not pass all six scenarios.'
        }
    } else {
        & $docker @arguments
    }
    if ($LASTEXITCODE) { throw 'The isolated native callback qualification failed.' }
} finally {
    Pop-Location
    foreach ($name in $original.Keys) {
        [Environment]::SetEnvironmentVariable($name, $original[$name], 'Process')
    }
    foreach ($name in @('ringing.test','start.sh','run.sh')) {
        $item = Join-Path $work.FullName $name
        if (Test-Path -LiteralPath $item -PathType Leaf) { Remove-Item -LiteralPath $item }
    }
    Remove-Item -LiteralPath $work.FullName
}
