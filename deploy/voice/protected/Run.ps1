param([string]$Image)
$ErrorActionPreference='Stop'
if (!$Image) {
    $Image=(Get-Content "$PSScriptRoot/../../../bin/projectpoutine-v2/digit-image.id").Trim()
    $installed=docker --context desktop-linux image inspect --format '{{.Id}}' projectpoutine-v2/digit-lab:local
    if ($LASTEXITCODE -or $installed -ne $Image) {throw 'Installed version mismatch'}
}
if ($Image -cnotmatch '^sha256:[0-9a-f]{64}$'){throw 'Invalid image ID'}
docker --context desktop-linux run --pull never --rm --network none --read-only --cap-drop ALL --security-opt no-new-privileges --tmpfs /voice-runtime:uid=65532,gid=65532,mode=0700 --tmpfs /run/protected-digits:uid=65532,gid=65532,mode=0700 --tmpfs /tmp:uid=65532,gid=65532,mode=0700 $Image
if ($LASTEXITCODE) {throw 'Native fixture failed'}
