$ErrorActionPreference = 'Stop'
$work = (Resolve-Path "$PSScriptRoot/../../../bin/projectpoutine-v2/callback-332-offline").Path.Replace('\','/')
$probe = "$work/../digitprobe"
$env:GOCACHE = "$work/../digitcache"
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
go test -c -o "$probe/receiver.test" ./internal/protecteddigits
if ($LASTEXITCODE) { throw 'Cannot build receiver probe' }
$recipe = "$work/Dockerfile.probe"
$stages = (Get-Content "$PSScriptRoot/Stages" -Raw).Split([string[]]@('FROM builder'),2,[StringSplitOptions]::None)[0]
[IO.File]::WriteAllText($recipe, ($stages + (Get-Content "$PSScriptRoot/TestStages" -Raw)))
docker --context desktop-linux buildx build --builder desktop-linux --platform linux/amd64 --progress plain --provenance=false --sbom=false `
    --build-context "pinned=oci-layout://$work/base@sha256:ab3b3c8c5159eebfca4376430132d53c4d425f869c765ecbe47177a030da575d" `
    --build-context "protected=$PSScriptRoot" --build-context "probe=$probe" -f $recipe --output type=cacheonly $probe
if ($LASTEXITCODE) { throw 'Loopback probe failed' }
