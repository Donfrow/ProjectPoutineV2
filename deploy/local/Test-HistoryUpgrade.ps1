# Offline installer tripwires. Extract the two upgrade loops and database
# probes without running either installer or reading any cluster credentials.
$ErrorActionPreference = 'Stop'
$namespace = 'fixture'
$image = 'worker'
$manifestDigest = 'fixture'
$documents = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'history.yaml') -Raw) -split '\r?\n---\r?\n'
$steps = [Collections.Generic.List[string]]::new()

function Apply-HistoryManifest([string] $Document) {
    if ($Document -notmatch "projectpoutine.intake-history: 'v1'" -or $Document -notmatch "(?m)^  name: history-$mode\r?$") {
        throw 'Wrong worker manifest or missing contract version'
    }
    $steps.Add("apply-$mode")
}

function Invoke-Kube {
    if ($args -contains 'exec') {
        if ($args -notcontains '--' -or $args -notcontains 'psql') { throw 'Missing kubectl exec separator or psql' }
        return 't'
    }
    if ($args -contains 'rollout') {
        $steps.Add("wait-$mode")
        return
    }
    $metadata = @{labels=@{'projectpoutine.version'='v2'};annotations=@{'projectpoutine.intake-history'='v1'}}
    if ($args -contains "deployment/history-$mode") {
        if ($scenario -eq 'fresh') { return }
        if ($scenario -eq 'old-template') { $metadata.annotations.Clear() }
        return @{spec=@{template=@{metadata=$metadata}}} | ConvertTo-Json -Depth 8
    }
    if ($args -notcontains 'pods') { throw 'Unexpected Kubernetes operation' }
    $steps.Add("check-$mode")
    if ($scenario -eq 'old-pod') { $metadata.annotations.Clear() }
    $pods = @(@{metadata=$metadata;spec=@{containers=@(@{image=$image})}
        status=@{containerStatuses=@(@{ready=($scenario -ne 'unready');imageID="$image@$manifestDigest"})}})
    if ($scenario -eq 'fresh') { $pods = @() }
    if ($scenario -eq 'mixed') { $pods += @{metadata=@{deletionTimestamp='now'}} }
    return @{items=$pods} | ConvertTo-Json -Depth 8
}

function Get-UpgradeLoop([string] $Script, [string] $Probe) {
    $errors = $null
    $file = Join-Path $PSScriptRoot $Script
    $tree = [Management.Automation.Language.Parser]::ParseFile($file, [ref]$null, [ref]$errors)
    if ($errors) { throw $errors[0] }
    $probeNode = @($tree.FindAll({param($n)
        $n -is [Management.Automation.Language.AssignmentStatementAst] -and $n.Left.Extent.Text -eq $Probe
    }, $false))
    $loop = @($tree.FindAll({param($n)
        $n -is [Management.Automation.Language.ForEachStatementAst] -and
            $n.Variable.VariablePath.UserPath -eq 'mode' -and $n.Condition.Extent.Text -match 'projector'
    }, $false))
    if ($probeNode.Count -ne 1 -or $loop.Count -ne 1) { throw "Missing upgrade check in $Script" }
    & ([scriptblock]::Create($probeNode[0].Extent.Text))
    return [scriptblock]::Create($loop[0].Extent.Text)
}

$install = Get-UpgradeLoop 'Start-History.ps1' '$intakeReady'
$preflight = Get-UpgradeLoop 'Start-Platform.ps1' '$baseCompatible'
foreach ($scenario in @('fresh','current')) { & $preflight }
foreach ($scenario in @('old-template','old-pod')) {
    try { & $preflight; throw 'Accepted obsolete history worker' }
    catch { if ($_.Exception.Message -notlike 'Upgrade history-*') { throw } }
}
foreach ($scenario in @('mixed','unready','current')) {
    $steps.Clear()
    try { & $install }
    catch { if ($scenario -eq 'current' -or $_.Exception.Message -notlike 'The running V2 history-projector*') { throw } }
    $expected = 'apply-projector,wait-projector,check-projector'
    if ($scenario -eq 'current') { $expected += ',apply-relay,wait-relay,check-relay' }
    if (($steps -join ',') -ne $expected) { throw "Unexpected rollout sequence for $scenario" }
}
Write-Output 'History upgrade order and compatibility checks passed offline.'
