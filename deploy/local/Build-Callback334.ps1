param([ValidateSet("events","platform")][string[]]$Targets=@("events","platform"))
$ErrorActionPreference='Stop'
$node='k3d-projectpoutine-v2-dev-server-0'
function Invoke-V2BuildDocker {
    docker.exe --context desktop-linux @args
    if ($LASTEXITCODE) { throw "Docker failed" }
}
if ((Invoke-V2BuildDocker context inspect desktop-linux --format '{{.Endpoints.docker.Host}}') -ne 'npipe:////./pipe/dockerDesktopLinuxEngine') {throw 'Unexpected Docker endpoint'}
$env:CGO_ENABLED='0'
$env:GOOS='linux'
$env:GOARCH='amd64'
$env:GOPROXY='off'
$env:GOTOOLCHAIN='local'
$env:GOWORK='off'
$env:GOENV='off'
$env:GOFLAGS=''
$env:GOSUMDB='off'
$env:GOCACHE=Join-Path $PWD 'bin/projectpoutine-v2/go-cache'
$env:GOMODCACHE=Join-Path $PWD 'bin/projectpoutine-v2/go-module-cache'
foreach ($target in $Targets) {
    $id=[guid]::NewGuid().ToString('N')
    $repo="docker.io/projectpoutine-v2/$target"
    $tag="${repo}:local-334-$id"
    $name=if ($target -eq 'events') {'history'} else {'platform'}
    $folder=Join-Path $PWD "bin/projectpoutine-v2/_334-build-$id"
    $context=Join-Path $folder 'context'
    New-Item -ItemType Directory -Path $context | Out-Null
    go.exe build -trimpath -buildvcs=false -ldflags '-s -w -buildid=' -o (Join-Path $context $name) "./cmd/$target"
    if ($LASTEXITCODE) {throw 'Build failed'}
    @"
FROM scratch
LABEL projectpoutine.version="v2"
COPY --chmod=0555 $name /$name
USER 65532:65532
ENTRYPOINT ["/$name"]
"@ | Set-Content -Encoding ascii (Join-Path $context Dockerfile)
    Invoke-V2BuildDocker buildx build --builder desktop-linux --platform linux/amd64 --pull=false --network none --provenance=false --sbom=false --load --tag $tag $context
    $archive=Join-Path $folder "$name.tar"
    $remote="/tmp/$name-$id.tar"
    Invoke-V2BuildDocker save --output $archive $tag
    Invoke-V2BuildDocker cp $archive "${node}:$remote"
    Invoke-V2BuildDocker exec $node /bin/ctr --namespace k8s.io images import --platform linux/amd64 $remote
    Invoke-V2BuildDocker exec $node rm -f $remote
    $entry=@(Invoke-V2BuildDocker exec $node /bin/ctr --namespace k8s.io images ls | Where-Object {($_ -split '\s+')[0] -eq $tag})
    if ($entry.Count -ne 1 -or ($entry[0] -split '\s+')[2] -notmatch '^sha256:[a-f0-9]{64}$') {throw 'Missing image'}
    $digest=($entry[0] -split '\s+')[2]
    $ref="$repo@$digest"
    if ($ref -notin @(Invoke-V2BuildDocker exec $node /bin/ctr --namespace k8s.io images ls --quiet)) {
        Invoke-V2BuildDocker exec $node /bin/ctr --namespace k8s.io images tag $tag $ref
    }
    $verified=@(Invoke-V2BuildDocker exec $node /bin/ctr --namespace k8s.io images ls | Where-Object {($_ -split '\s+')[0] -eq $ref})
    if ($verified.Count -ne 1 -or ($verified[0] -split '\s+')[2] -ne $digest) {throw 'Wrong ref'}
    Write-Output "VERIFIED $ref"
}

