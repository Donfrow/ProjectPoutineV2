$ErrorActionPreference = 'Stop'
$work = (Resolve-Path "$PSScriptRoot/../../../bin/projectpoutine-v2/callback-332-offline").Path.Replace('\','/')
$source = "$work/context/Dockerfile.callback332-secure-pause"
if ((Get-FileHash $source).Hash -ne 'C4FA2599BC5B0B6299E3061DA582881DAE7BE337450B020D09C20B27CFE23A9B') { throw 'Unexpected parent recipe' }
$recipe = "$work/Dockerfile.protected"
$extra = Get-Content "$PSScriptRoot/Stages" -Raw
[IO.File]::WriteAllText($recipe, ([IO.File]::ReadAllText($source) + "`n" + $extra))
$archive = "$work/protected-$([guid]::NewGuid().ToString('N')).oci.tar"
docker --context desktop-linux buildx build --builder desktop-linux --platform linux/amd64 --progress plain --provenance=false --sbom=false `
    --build-context "pinned=oci-layout://$work/base@sha256:ab3b3c8c5159eebfca4376430132d53c4d425f869c765ecbe47177a030da575d" `
    --build-context "recipientruntime=oci-layout://$work/station-recipient-runtime@sha256:ebb661056c958b41e1c8e9a4383cb22413646e2ee6e80ebc083f8d5368474318" `
    --build-context "protected=$PSScriptRoot" -f $recipe --output "type=oci,dest=$archive" "$work/context"
if ($LASTEXITCODE) { throw 'Candidate failed' }
Get-FileHash $archive
