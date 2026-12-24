# Use a fresh powershell.exe -NoProfile -File process.
[CmdletBinding()]param([switch]$ProofLoss,[switch]$CurrentC1,[switch]$C9History)
$ErrorActionPreference='Stop'
if($C9History -and !$CurrentC1){throw 'C9 requires the C1 qualification image'}
$root=(Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$kubectl='C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$kubeconfig=Join-Path $root 'bin/projectpoutine-v2/kubeconfig.yaml'
$context='k3d-projectpoutine-v2-dev'
$namespace='projectpoutine-v2'
$run='voice-qa-'+[Guid]::NewGuid().ToString('N').Substring(0,12)
$CallbackQualification=$CallbackStation=$CallbackStationBrowser=$CallbackStationBrowserBridge=$true
$CallbackStationProofLoss=$ProofLoss.IsPresent
$QualificationImageDigest='sha256:cad3ae9e196f235556f8a75e3feacef02e88b3fb5b1f22ebede18b312ad81d87'
# Reuse only the disposable functions. Verify the current C1 baseline separately.
$tokens=$errors=$null
$source=Join-Path $root 'deploy/voice/Test-Voice.ps1'
$ast=[Management.Automation.Language.Parser]::ParseFile($source,[ref]$tokens,[ref]$errors)
if($errors.Count){throw 'Invalid qualification source'}
foreach($fn in 'Invoke-Kube','Invoke-PodScript','Assert-CallbackNetwork','Test-NativeVoiceQualification'){
    $match=@($ast.EndBlock.Statements | Where-Object {$_ -is [Management.Automation.Language.FunctionDefinitionAst] -and $_.Name -ceq $fn})
    if($match.Count -ne 1){throw "Missing fixture function $fn"}
    . ([scriptblock]::Create($match[0].Extent.Text.Replace([string][char]13,'')))
}
. (Join-Path $root 'deploy/voice/callback332/Test-BrowserStation.ps1')
function Read-C3Baseline {
    $check=@'
const assert=require("node:assert/strict");
const s=require("./deploy/local/Release-State.cjs");
const c=require("./deploy/local/Release-CallbackC1.cjs");
const v=require("./deploy/local/Release-VoiceU1.cjs");
s.guard();
const base=c.current().voice,p=v.ready(),{v:d}=c.templates();
assert.equal(base.pod,p.metadata.uid);
assert.equal(s.hash(JSON.stringify(d.spec.template)),base.templateHash);
assert.equal(v.fence(p),base.journal);
console.log(JSON.stringify({uid:p.metadata.uid,name:p.metadata.name,image:p.spec.containers.find(x=>x.name==="voice-switch").image}));
'@
    $result=$check | node.exe
    if($LASTEXITCODE){throw 'Current C1 voice baseline is not idle or changed'}
    return ($result | ConvertFrom-Json)
}
Push-Location $root
try {
    $before=Read-C3Baseline
    $ExpectedDigest=($before.image -split '@')[1]
    if($CurrentC1){
        $QualificationImageDigest='sha256:dbe3d8312690e73c5a8acc8d9fc777fb4ef34e54ff8de226604cb3dbac5ba236'
        if($ExpectedDigest -cne $QualificationImageDigest){throw 'C1 image pin mismatch'}
    }
    $pod=Invoke-Kube -n $namespace get pod $before.name -o json | ConvertFrom-Json
    if($pod.metadata.uid -cne $before.uid){throw 'Switch changed'}
    Write-Output "C3 disposable $run-callback, installed $ExpectedDigest, qualification $QualificationImageDigest"
    try { Test-NativeVoiceQualification $pod -Callback }
    finally {
        $after=Read-C3Baseline
        if($after.uid -cne $before.uid){throw 'Installed switch replaced during qualification'}
        $left=Invoke-Kube -n $namespace get 'pod,configmap,networkpolicy' -l "projectpoutine.callback-qualification=$run-callback" -o name
        if($left){throw 'Disposable resources remain'}
    }
    Write-Output 'C3 Chrome callback passed. Installed switch stayed idle and fixture cleanup was verified.'
} finally {Pop-Location}
