function Wait-CallbackBrowserRestart($Chrome, $Controller, $BrowserLog, $ControllerLog) {
    $by = [DateTime]::UtcNow.AddSeconds(35)
    $pattern = '^CALLBACK_BROWSER_INTENT_RESTART ([0-9a-f-]{36})$'
    do {
        $restart = Select-String -LiteralPath $BrowserLog -Pattern $pattern | Select-Object -Last 1
        if ($restart) {
            $attempt = $restart.Matches[0].Groups[1].Value
            if (!(Select-String -LiteralPath $ControllerLog -Pattern "^CALLBACK_BROWSER_INTENT_FIRST_DROPPED $attempt$" -Quiet)) {
                throw "The Chrome restart request lacked the exact committed response loss. See $ControllerLog."
            }
            return $attempt
        }
        if ($Chrome.HasExited -or $Controller.HasExited) { break }
        Start-Sleep -Milliseconds 100
    } while ([DateTime]::UtcNow -lt $by)
    throw "Chrome did not reach the pending restart checkpoint. See $BrowserLog and $ControllerLog."
}

function Start-CallbackBrowserForward($Work, $Name, $Log) {
    $child = Start-Process -FilePath $kubectl -ArgumentList ($Work + @('port-forward','--address','127.0.0.1',"pod/$Name",'29343:29343')) `
        -WindowStyle Hidden -PassThru -RedirectStandardOutput $Log -RedirectStandardError "$Log.err"
    $null = $child.Handle
    return $child
}

function Invoke-CallbackBrowserIntent($Name, $Runtime) {
    $platform = Join-Path $Runtime "$Name-intent-linux"
    $schema = Join-Path $Runtime "$Name-intent-schema.sql"
    $module = Join-Path $Runtime "$Name-intent.mod"
    $moduleSum = Join-Path $Runtime "$Name-intent.sum"
    $readyFile = Join-Path $Runtime "$Name-intent-restarted"
    $firstLog = Join-Path $Runtime "$Name-intent-first.log"
    $replacementLog = Join-Path $Runtime "$Name-intent-replacement.log"
    $browserLog = Join-Path $Runtime "$Name-intent-chrome.log"
    $firstForwardLog = Join-Path $Runtime "$Name-intent-forward-first.log"
    $replacementForwardLog = Join-Path $Runtime "$Name-intent-forward-replacement.log"
    $work = @('--kubeconfig',('"' + $kubeconfig + '"'),'--context',$context,'-n',$namespace)
    $processes = @()
    try {
        $existing = [Net.NetworkInformation.IPGlobalProperties]::GetIPGlobalProperties().GetActiveTcpListeners() |
            Where-Object Port -EQ 29343
        if ($existing) { throw 'The local HTTPS browser fixture port already has a listener.' }
        Copy-Item -LiteralPath (Join-Path $root 'go.mod') -Destination $module
        Copy-Item -LiteralPath (Join-Path $root 'go.sum') -Destination $moduleSum
        & go.exe test -mod=mod "-modfile=$module" -c -tags=callbackstationqa -trimpath -o $platform ./cmd/platform
        if ($LASTEXITCODE -ne 0) { throw 'Could not compile the pending Chrome Platform fixture.' }

        $sql = @('CREATE ROLE v2_schema_owner NOLOGIN; CREATE ROLE v2_operator NOLOGIN; CREATE ROLE v2_identity NOLOGIN; CREATE ROLE v2_routing NOLOGIN; CREATE ROLE v2_workflow NOLOGIN;')
        foreach ($file in @('identity','routing','workflowauthor','voice')) {
            $sql += Get-Content -LiteralPath (Join-Path $root "internal/$file/schema.sql") -Raw -Encoding UTF8
        }
        [IO.File]::WriteAllText($schema,($sql -join "`n"),[Text.UTF8Encoding]::new($false))
        Invoke-Kube -n $namespace cp "bin/projectpoutine-v2/$Name-intent-schema.sql" "${Name}:/qa-db/browser-intent.sql" -c station-postgres
        Invoke-Kube -n $namespace cp "bin/projectpoutine-v2/$Name-intent-linux" "${Name}:/voice-runtime/callback-browser-intent" -c voice-switch
        $initialize = @'
set -eu
test "$(id -u)" -eq 999
export PGPASSWORD="$(cat /station-db-auth/password)" PGOPTIONS='-c client_min_messages=warning'
createdb -h 127.0.0.1 -p 5439 -U station_qa ppv2_offer_qa_browser_intent
psql -q -v ON_ERROR_STOP=1 -h 127.0.0.1 -p 5439 -U station_qa -d ppv2_offer_qa_browser_intent -f /qa-db/browser-intent.sql
'@
        $payload = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($initialize.Replace("`r`n","`n")))
        $initializeArgs = @('-n',$namespace,'exec',$Name,'-c','station-postgres','--','sh','-ec',"printf %s $payload | base64 -d | sh -se")
        Invoke-Kube @initializeArgs

        $controller = @'
set -eu
test "$(id -u)" -eq 65532
test "$(sha256sum /voice-runtime/callback-browser-intent | cut -d ' ' -f 1)" = __PLATFORM_SHA__
chmod 700 /voice-runtime/callback-browser-intent
export V2_CALLBACK_OFFER_TEST_DSN="postgres://station_qa:$(cat /station-db-auth/password)@127.0.0.1:5439/ppv2_offer_qa_browser_intent?sslmode=disable"
export V2_CALLBACK_BROWSER_INTENT_TEST=1 V2_CALLBACK_BROWSER_INTENT_MODE=__PHASE__
export V2_CALLBACK_BROWSER_STOP_FILE=/voice-runtime/callback-browser-intent-stop-__PHASE__
exec /voice-runtime/callback-browser-intent -test.run '^TestCallbackBrowserIntentChromePostgres$' -test.v -test.timeout 100s
'@
        $controller = $controller.Replace('__PLATFORM_SHA__',(Get-FileHash -LiteralPath $platform -Algorithm SHA256).Hash.ToLowerInvariant())
        $first = Start-StationExec $work $Name 'voice-switch' ($controller.Replace('__PHASE__','first')) $firstLog
        $processes += $first
        $forward = Start-CallbackBrowserForward $work $Name $firstForwardLog
        $processes += $forward
        $tenant = Wait-StationBrowser $first $forward $firstLog $firstForwardLog 1
        $probe = Join-Path $root 'deploy/voice/callback332/browser-station-qa.cjs'
        $chrome = Start-Process -FilePath (Get-Command node.exe).Source `
            -ArgumentList @(('"' + $probe + '"'),'https://localhost:29343',$tenant,'browser-intent',('"' + $readyFile + '"')) `
            -WindowStyle Hidden -PassThru -RedirectStandardOutput $browserLog -RedirectStandardError "$browserLog.err"
        $null = $chrome.Handle
        $processes += $chrome

        $attempt = Wait-CallbackBrowserRestart $chrome $first $browserLog $firstLog
        $stopFirst = @('-n',$namespace,'exec',$Name,'-c','voice-switch','--','touch','/voice-runtime/callback-browser-intent-stop-first')
        Invoke-Kube @stopFirst
        Assert-StationExit $first $firstLog
        if (!$forward.HasExited) { Stop-Process -Id $forward.Id }
        if (!$forward.WaitForExit(4000)) { throw "Could not stop the first HTTPS forward. See $firstForwardLog." }

        $replacement = Start-StationExec $work $Name 'voice-switch' ($controller.Replace('__PHASE__','replacement')) $replacementLog
        $processes += $replacement
        $replacementForward = Start-CallbackBrowserForward $work $Name $replacementForwardLog
        $processes += $replacementForward
        if ((Wait-StationBrowser $replacement $replacementForward $replacementLog $replacementForwardLog 1) -cne $tenant) {
            throw "The replacement Platform process did not recover the exact tenant. See $replacementLog."
        }
        [IO.File]::WriteAllText("$readyFile.tmp", "$attempt`n", [Text.UTF8Encoding]::new($false))
        Move-Item -LiteralPath "$readyFile.tmp" -Destination $readyFile
        if (!$chrome.WaitForExit(60000) -or $chrome.ExitCode -ne 0) {
            throw "Signed-in Chrome pending qualification failed. See $browserLog and $browserLog.err."
        }
        $stopReplacement = @('-n',$namespace,'exec',$Name,'-c','voice-switch','--','touch','/voice-runtime/callback-browser-intent-stop-replacement')
        Invoke-Kube @stopReplacement
        Assert-StationExit $replacement $replacementLog
        if (!$replacementForward.HasExited) { Stop-Process -Id $replacementForward.Id }
        if (!$replacementForward.WaitForExit(4000)) { throw "Could not stop the replacement HTTPS forward. See $replacementForwardLog." }
        Get-Content -LiteralPath $browserLog
        Write-Output "Independent pending intent audits passed. See $firstLog and $replacementLog."

        $disabledController = @'
set -eu
export V2_CALLBACK_OFFER_TEST_DSN="postgres://station_qa:$(cat /station-db-auth/password)@127.0.0.1:5439/ppv2_offer_qa_browser_intent?sslmode=disable"
export V2_CALLBACK_BROWSER_FIXTURE=1 V2_CALLBACK_BROWSER_PORT=29343
export V2_CALLBACK_BROWSER_STOP_FILE=/voice-runtime/callback-browser-intent-stop-disabled
exec /voice-runtime/callback-browser-intent -test.run '^TestCallbackReservationHTTPPostgres$' -test.v -test.timeout 65s
'@
        $disabledLog = Join-Path $Runtime "$Name-intent-disabled.log"
        $disabled = Start-StationExec $work $Name 'voice-switch' $disabledController $disabledLog
        $processes += $disabled
        $disabledForwardLog = Join-Path $Runtime "$Name-intent-forward-disabled.log"
        $disabledForward = Start-CallbackBrowserForward $work $Name $disabledForwardLog
        $processes += $disabledForward
        $disabledTenant = Wait-StationBrowser $disabled $disabledForward $disabledLog $disabledForwardLog 1
        & node.exe $probe https://localhost:29343 $disabledTenant no-dispatch
        if ($LASTEXITCODE -ne 0) { throw "Default-off Chrome reservation regression failed. See $disabledLog." }
        $stopDisabled = @('-n',$namespace,'exec',$Name,'-c','voice-switch','--','touch','/voice-runtime/callback-browser-intent-stop-disabled')
        Invoke-Kube @stopDisabled
        Assert-StationExit $disabled $disabledLog
        if ((Invoke-PodScript $Name '/opt/freeswitch/bin/fs_cli -n -x "show channels count"' 'voice-switch') -notcontains '0 total.') {
            throw 'The pending qualification unexpectedly left a switch channel open.'
        }
    } finally {
        foreach ($child in $processes) {
            if (!$child.HasExited) { Stop-Process -Id $child.Id -ErrorAction SilentlyContinue }
            [void] $child.WaitForExit(4000)
            $child.Dispose()
        }
        foreach ($file in @($platform,$schema,$module,$moduleSum,$readyFile,"$readyFile.tmp")) {
            if (Test-Path -LiteralPath $file) { Remove-Item -LiteralPath $file }
        }
    }
}
