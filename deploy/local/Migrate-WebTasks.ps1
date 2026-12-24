[CmdletBinding()]
param([Parameter(Mandatory)][ValidateSet('Stop','Restore','Validate')][string]$Action)

# Only migrate the four legacy web tasks for this checkout. Leave the
# independent switch verification job and any ad hoc test tunnels alone.
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$runtime = Join-Path $root 'bin\projectpoutine-v2'
$stateFile = Join-Path $runtime 'web-tasks.json'
$watch = Join-Path $PSScriptRoot 'Watch-WebAccess.ps1'
$shell = Join-Path $env:SystemRoot 'System32\WindowsPowerShell\v1.0\powershell.exe'
$kubectl = Join-Path $env:ProgramFiles 'Docker\Docker\resources\bin\kubectl.exe'
$config = Join-Path $PSScriptRoot '..\..\bin\projectpoutine-v2\kubeconfig.yaml'
$expected = @{}
foreach ($row in @(
    @('Web system','system',28444),
    @('Web tenant','tenant',28443),
    @('Tenant Admin Setup','setup',28446)
)) {
    $label,$portal,$port = $row
    $expected["ProjectPoutine V2 $label"] = @{
        Executable = $shell
        Arguments = '-NoProfile -NonInteractive -WindowStyle Hidden -File "{0}" -Portal {1}' -f $watch,$portal
        Child = '"{0}" --kubeconfig {1} --context k3d-projectpoutine-v2-dev -n projectpoutine-v2 port-forward --address 127.0.0.1 service/platform-{2} {3}:8443' -f $kubectl,$config,$portal,$port
    }
}
$expected['ProjectPoutine V2 Tenant URLs'] = @{
    Executable = Join-Path $runtime 'tenantportal.exe'
    Arguments = '--runtime "{0}"' -f $runtime
}

if ($Action -eq 'Restore' -and !(Test-Path -LiteralPath $stateFile)) { return }
$tasks = @(Get-ScheduledTask -TaskPath '\' | Where-Object { $expected.ContainsKey($_.TaskName) })
if (!$tasks.Count -and !(Test-Path -LiteralPath $stateFile)) { return }
foreach ($task in $tasks) {
    $spec = $expected[$task.TaskName]
    if ($task.Actions.Count -ne 1 -or $task.Actions[0].Execute -ne $spec.Executable -or
        $task.Actions[0].Arguments -ne $spec.Arguments -or $task.State -notin 'Ready','Running','Disabled') {
        throw "Unexpected legacy task action or state for $($task.TaskName)."
    }
}

# Never replace the original rollback record when retrying a partial cutover.
if (Test-Path -LiteralPath $stateFile) {
    $saved = Get-Content -LiteralPath $stateFile -Raw | ConvertFrom-Json
    if ($saved.Root -ne $root -or $saved.Tasks.Count -ne $tasks.Count) {
        throw 'Legacy web task inventory changed since migration.'
    }
    foreach ($task in $tasks) {
        $entry = @($saved.Tasks | Where-Object { $_.Name -eq $task.TaskName })
        if ($entry.Count -ne 1 -or $entry[0].State -notin 'Ready','Running','Disabled') {
            throw "Invalid rollback entry for $($task.TaskName)."
        }
    }
} elseif ($Action -eq 'Stop') {
    $saved = @{ Root=$root; Tasks=@(foreach ($task in $tasks) {
        @{ Name=$task.TaskName; State=[string]$task.State }
    }) }
    $temp = Join-Path $runtime ([IO.Path]::GetRandomFileName())
    $saved | ConvertTo-Json -Depth 4 | Set-Content -LiteralPath $temp -Encoding UTF8
    [IO.File]::Move($temp,$stateFile)
}
if ($Action -eq 'Restore') {
    foreach ($entry in $saved.Tasks) {
        if ($entry.State -eq 'Disabled') { continue }
        $task = Enable-ScheduledTask -TaskPath '\' -TaskName $entry.Name
        if ($entry.State -eq 'Running' -and $task.State -ne 'Running') {
            Start-ScheduledTask -TaskPath '\' -TaskName $entry.Name
        }
    }
    Remove-Item -LiteralPath $stateFile
    return
}

# Record exact watcher/child pairs before Task Scheduler releases the parent.
$processes = @(Get-CimInstance Win32_Process -Filter "Name='powershell.exe' OR Name='kubectl.exe'")
$children = foreach ($task in $tasks) {
    $spec = $expected[$task.TaskName]
    if (!$spec.ContainsKey('Child')) { continue }
    $command = '"{0}" {1}' -f $spec.Executable,$spec.Arguments
    $parents = @($processes | Where-Object { $_.ExecutablePath -eq $shell -and $_.CommandLine -eq $command })
    if (!$parents.Count) { continue }
    $processes | Where-Object {
        $_.ExecutablePath -eq $kubectl -and $_.CommandLine -eq $spec.Child -and $_.ParentProcessId -in $parents.ProcessId
    }
}
if ($Action -eq 'Validate') {
    Write-Output ("Verified {0} legacy web tasks and {1} matching tunnel children." -f $tasks.Count,@($children).Count)
    return
}
foreach ($task in $tasks) {
    if ($task.State -eq 'Disabled') { continue }
    Disable-ScheduledTask -TaskPath '\' -TaskName $task.TaskName | Out-Null
    Stop-ScheduledTask -TaskPath '\' -TaskName $task.TaskName
}
foreach ($child in $children) {
    $current = Get-CimInstance Win32_Process -Filter "ProcessId=$($child.ProcessId)"
    if ($current -and $current.CreationDate -eq $child.CreationDate -and
        $current.ExecutablePath -eq $kubectl -and $current.CommandLine -eq $child.CommandLine) {
        Stop-Process -Id $child.ProcessId -ErrorAction SilentlyContinue
    }
}
