$ErrorActionPreference = 'Stop'
$root = (Resolve-Path "$PSScriptRoot/../../../bin/projectpoutine-v2").Path
$work = "$root/digit-native"
$layout = "$root/digit-oci"
$archive = "$root/callback-332-offline/protected-14871d21ba314736a11d8e1e9a9c41bb.oci.tar"
if ((Get-FileHash $archive).Hash -ne '5B0C68C477FDBB75D1650FC2095264CDD1026127560CD1872FC740F1C00AB416'){throw 'Candidate mismatch'}
New-Item -ItemType Directory -Force -Path $work,$layout | Out-Null
if (!(Test-Path "$layout/index.json")) {tar -xf $archive -C $layout; if ($LASTEXITCODE) {throw 'Bad OCI'}}
$layout=$layout.Replace('\','/')
$env:GOCACHE="$root/digitcache"
$env:GOOS='linux'
$env:GOARCH='amd64'
$env:CGO_ENABLED='0'
go test -c -o "$work/receiver.test" ./internal/protecteddigits
if ($LASTEXITCODE) {throw 'Build failed'}
$source=(Get-Content "$PSScriptRoot/../voice.yaml" -Raw)
$config=$source.Substring($source.IndexOf('<document'),$source.IndexOf('<extension name="voice-switch-echo"')-$source.IndexOf('<document')).Replace('</modules>','<load module="mod_lua"/><load module="mod_sndfile"/></modules>')
$config+=@"
<extension name="protected"><condition field="destination_number" expression="^7002$">
<action application="session_loglevel" data="crit"/>
<action application="set" data="sensitive_dtmf=true"/>
<action application="set" data="park_timeout=20"/>
<action application="answer"/>
<action application="park"/>
</condition></extension></context></section></document>
"@
Set-Content -Path "$work/freeswitch.xml" -Value $config -Encoding ascii
docker --context desktop-linux buildx build --builder desktop-linux --platform linux/amd64 --network none --provenance=false --sbom=false --build-context "fscandidate=oci-layout://$layout@sha256:19aba3d88655573e2547ea63cd16cf4a026eb715b2caa0531ac9d8afdac36022" -f "$PSScriptRoot/Native" --load --iidfile "$root/digit-candidate.id" $work
if ($LASTEXITCODE) {throw 'Image failed'}

$image=(Get-Content "$root/digit-candidate.id").Trim()
& "$PSScriptRoot/Run.ps1" -Image $image
docker --context desktop-linux image tag $image projectpoutine-v2/digit-lab:local
if ($LASTEXITCODE) {throw "Image installation failed"}
Set-Content "$root/digit-image.id" $image -Encoding ascii
Write-Output "Installed $image"

