[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidatePattern('\A[a-f0-9]{64}\z')][string] $ApprovedAppSHA256,
    [Parameter(Mandatory)][string] $OriginalRoutingSource
)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$prior = Join-Path $root 'bin/projectpoutine-v2/callback-332-checkout-diagnostics'
$output = Join-Path $root ('bin/projectpoutine-v2/callback-332-browser-answer-' + $ApprovedAppSHA256.Substring(0,12))
$sourceRoot = Join-Path $output 'source'
$parent = Join-Path $prior 'platform.oci.tar'
$sourceManifest = Join-Path $prior 'platform.source-inputs.sha256'
$packagerSource = Join-Path $prior 'package.go'
$oldAppSHA = '0523ace19244ccd6d4ad510dd0faa80827f905043acca1242128f6b2a33632c3'
$routingPath = 'internal/routing/callback_station.go'
$appPath = 'cmd/platform/web/app.js'
$go = (Get-Command go.exe -CommandType Application).Source

function Hash([string] $File) { (Get-FileHash -LiteralPath $File -Algorithm SHA256).Hash.ToLowerInvariant() }

if ((Hash $parent) -cne '6540ec57470aa93cdef2b378661cd04b5dd1d7454ea891719425fc7d3e9ab405' -or
    (Hash $packagerSource) -cne '36e45ec2489717eba246e7501a895626b75cbf7dca39a752142872b2d57eb76e' -or
    (Hash $sourceManifest) -cne '613ba99234b998ca8a71219a4cb1f2dc01d6f47a860aac1e9f41f44c8d829504' -or
    (Hash $OriginalRoutingSource) -cne 'ccca9c7b6b01d8dd757b9a3a7df876849d1bcc84d0a7cc5173c085acad2ee115' -or
    $ApprovedAppSHA256 -ceq $oldAppSHA -or (Hash (Join-Path $root $appPath)) -cne $ApprovedAppSHA256 -or
    (& $go version) -cnotmatch '^go version go1\.27\.0 windows/amd64$') {
    throw 'The approved source, predecessor archive or packager differs from its exact pin.'
}
if (Test-Path -LiteralPath $output) { throw 'An exact candidate output directory already exists.' }
[void][IO.Directory]::CreateDirectory($sourceRoot)
$inputHashes = foreach ($line in [IO.File]::ReadAllLines($sourceManifest)) {
    $fields = $line -split '  ',2
    if ($fields.Count -ne 2 -or $fields[0] -cnotmatch '\A[a-f0-9]{64}\z' -or
        $fields[1] -cnotmatch '\A(?:cmd/platform/[a-z0-9._/-]+|internal/[a-z0-9._/-]+|go\.(?:mod|sum))\z' -or
        $fields[1] -match '(?:^|/)\.\.(?:/|$)') { throw 'An original build input escaped its exact scope.' }
    $relative = $fields[1]
    $inputPath = if ($relative -ceq $routingPath) { $OriginalRoutingSource } else { Join-Path $root $relative }
    $expected = if ($relative -ceq $appPath) { $ApprovedAppSHA256 } else { $fields[0] }
    if ((Hash $inputPath) -cne $expected) { throw "The Platform build input changed at $relative." }
    $destination = Join-Path $sourceRoot $relative
    [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($destination))
    [IO.File]::Copy((Resolve-Path -LiteralPath $inputPath).Path,$destination,$false)
    if ((Hash $destination) -cne $expected) { throw "The isolated build input differs at $relative." }
    "$expected  $relative"
}
if (@($inputHashes).Count -ne 168) { throw 'The exact Platform source inventory count changed.' }
[IO.File]::WriteAllLines((Join-Path $output 'source-inputs.sha256'),$inputHashes)

$packager = [IO.File]::ReadAllText($packagerSource).
    Replace('sha256:4ef6343beb6e2d59b2370c6da97c425a8dc956f3b89388b22ea275a8dde7778c',
        'sha256:0f2f13193ff05b9da130d2d7883c8f12d49dadf1cd5b4bc2180fcc7c8a24f07c').
    Replace('callback-332-checkout-diagnostics-','callback-332-browser-answer-').
    Replace('V2 offline callback 3.32 checkout diagnostic overlay','V2 offline callback 3.32 Browser answer overlay')
$packagerPath = Join-Path $output 'package.go'
[IO.File]::WriteAllText($packagerPath,$packager)

$environment = @{}
foreach ($name in @('GOOS','GOARCH','CGO_ENABLED','GOFLAGS','GOPROXY','GOSUMDB','GOTOOLCHAIN','GOWORK','GOCACHE')) {
    $environment[$name] = [Environment]::GetEnvironmentVariable($name,'Process')
}
try {
    $env:GOOS = 'linux'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    $env:GOFLAGS = ''
    $env:GOPROXY = 'off'
    $env:GOSUMDB = 'off'
    $env:GOTOOLCHAIN = 'local'
    $env:GOWORK = 'off'
    $jobs = foreach ($replica in @('a','b')) {
        $env:GOCACHE = Join-Path $output "cache-$replica"
        $binary = Join-Path $output "platform-$replica.elf"
        $job = Start-Process -FilePath $go -WorkingDirectory $sourceRoot -WindowStyle Hidden -PassThru `
            -ArgumentList @('build','-mod=readonly','-buildvcs=false','-trimpath','-ldflags','"-s -w -buildid="','-o',('"' + $binary + '"'),'./cmd/platform') `
            -RedirectStandardOutput (Join-Path $output "build-$replica.out") -RedirectStandardError (Join-Path $output "build-$replica.err")
        $null = $job.Handle
        $job
    }
    foreach ($job in $jobs) {
        $job.WaitForExit()
        if ($job.ExitCode -ne 0) { throw 'An isolated Platform build failed. Its exact stderr is retained.' }
    }
    $binaryA = Join-Path $output 'platform-a.elf'
    $binaryB = Join-Path $output 'platform-b.elf'
    if ((Hash $binaryA) -cne (Hash $binaryB)) { throw 'The independent Platform executables differ.' }
    $env:GOOS = 'windows'
    $env:GOCACHE = $environment['GOCACHE']
    $abi = & $go version -m $binaryA
    if ($LASTEXITCODE -ne 0) { throw 'The Platform executable ABI could not be read.' }
    [IO.File]::WriteAllLines((Join-Path $output 'platform.build-info.txt'),[string[]]$abi)
    foreach ($replica in @('a','b')) {
        $built = & $go run $packagerPath platform $parent (Join-Path $output "platform-$replica.elf") (Join-Path $output "platform-$replica.oci.tar")
        if ($LASTEXITCODE -ne 0) { throw 'The static Platform overlay could not be independently packaged.' }
        [IO.File]::WriteAllLines((Join-Path $output "platform-$replica.evidence.txt"),[string[]]$built)
    }
    $archiveA = Join-Path $output 'platform-a.oci.tar'
    $archiveB = Join-Path $output 'platform-b.oci.tar'
    if ((Hash $archiveA) -cne (Hash $archiveB)) { throw 'The two independent OCI archives differ.' }
    $manifest = @(Get-Content -LiteralPath (Join-Path $output 'platform-a.evidence.txt') | Where-Object { $_ -cmatch '^manifest=sha256:[a-f0-9]{64}$' })
    if ($manifest.Count -ne 1) { throw 'The independent OCI package has no exact manifest digest.' }
    $receipt = [ordered]@{
        platform='docker.io/projectpoutine-v2/platform@' + $manifest[0].Substring(9)
        sourceInputSHA256=(Hash (Join-Path $output 'source-inputs.sha256'))
        appSHA256=$ApprovedAppSHA256
        routingSHA256=(Hash $OriginalRoutingSource)
        executableSHA256=(Hash $binaryA)
        archiveSHA256=(Hash $archiveA)
        predecessorArchiveSHA256=(Hash $parent)
        packagerSHA256=(Hash $packagerPath)
        archive=$archiveA
        independentCacheReproduced=$true
    }
    $receipt | ConvertTo-Json -Compress | Tee-Object -FilePath (Join-Path $output 'platform.reproduced.json')
} finally {
    foreach ($name in $environment.Keys) { [Environment]::SetEnvironmentVariable($name,$environment[$name],'Process') }
}
