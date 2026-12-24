[CmdletBinding()]
param([switch] $Browser)

$ErrorActionPreference = 'Stop'
if ($Browser -and (!$env:V2_TEST_SYSTEM_USERNAME -or !$env:V2_TEST_SYSTEM_PASSWORD)) {
    throw 'Set V2_TEST_SYSTEM_USERNAME and V2_TEST_SYSTEM_PASSWORD for a System Admin test account with a non-temporary password.'
}
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$nodeExe = (Get-Command node.exe -CommandType Application).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$tenantBase = 'https://localhost:28443'
$operatorBase = 'https://127.0.0.1:28444'
$fixture = 'lab-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $fixture
$ca = Join-Path $scratch 'platform-ca.pem'
$authorization = Join-Path $scratch 'operator-header.txt'
$transport = Join-Path $scratch 'https-test.js'
$tunnels = [System.Collections.Generic.List[System.Diagnostics.Process]]::new()

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=90s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes check failed for $($args[0])." }
}

function Get-PrivateDeployment([string] $Name) {
    $deployment = Invoke-Kube -n $namespace get deployment $Name -o json | ConvertFrom-Json
    $service = Invoke-Kube -n $namespace get service $Name -o json | ConvertFrom-Json
    if ($deployment.metadata.labels.'projectpoutine.version' -ne 'v2' -or
        $service.spec.type -ne 'ClusterIP' -or $service.spec.externalIPs -or $service.spec.ports.nodePort) {
        throw "Unverified V2 deployment ownership or exposure for $Name."
    }
    return $deployment
}

function Test-AdminGateway {
    $name = 'ppv2-admin-gateway'
    if (!(Get-Command docker -ErrorAction SilentlyContinue)) { return $false }
    $installed = docker --context desktop-linux ps -a --filter "name=^/$name$" --format '{{.Names}}'
    if ($LASTEXITCODE -ne 0) { throw 'Could not check the Docker admin gateway.' }
    if ($installed -ne $name) { return $false }
    $ports = docker --context desktop-linux container inspect $name --format '{{json .NetworkSettings.Ports}}' | ConvertFrom-Json
    if ($LASTEXITCODE -ne 0 -or !$ports) { throw 'The installed admin gateway is unavailable.' }
    foreach ($port in @(28443,28444)) {
        $bindings = $ports."$port/tcp"
        if (!$bindings -or $bindings.Count -ne 1 -or $bindings[0].HostIp -ne '127.0.0.1' -or $bindings[0].HostPort -ne "$port") {
            throw "Expected the Docker admin gateway to publish 127.0.0.1:$port."
        }
    }
    return $true
}

function Start-Tunnel([string] $Name, [int] $Port) {
    # The installed gateway follows the Service through pod replacement.
    if ($useGateway) { return }
    $arguments = @('--kubeconfig', ('"{0}"' -f $kubeconfig), '--context', $context, '-n', $namespace,
        'port-forward', '--address', '127.0.0.1', "service/$Name", "${Port}:8443")
    $process = Start-Process -FilePath $kubectl -ArgumentList $arguments -WindowStyle Hidden -PassThru
    $tunnels.Add($process)
    return $process
}

function Stop-Tunnel($Process) {
    if ($Process -and !$Process.HasExited) { Stop-Process -Id $Process.Id -ErrorAction SilentlyContinue }
}

function Wait-Health([string] $Base, $Process) {
    for ($i = 0; $i -lt 30; $i++) {
        if ($Process -and $Process.HasExited) { throw 'A private platform port-forward exited before becoming healthy.' }
        $health = Invoke-Platform -Path /healthz -Base $Base -PermitTransportError
        if ($health.Status -in @(200,204)) { return }
        Start-Sleep -Milliseconds 300
    }
    throw "An HTTPS health check never became ready. Last response code $($health.Status) $($health.TransportError)."
}

function Initialize-Transport {
    @'
const {request} = require('node:https')
const {checkServerIdentity} = require('node:tls')
const fs = require('node:fs')
const input = JSON.parse(fs.readFileSync(0, 'utf8'))
const url = new URL(input.url)
const headers = { Accept: 'application/json' }
const cookieFile = input.cookie
if (cookieFile && fs.existsSync(cookieFile)) {
    const line = fs.readFileSync(cookieFile, 'utf8').trimEnd().split('\t')
    if (line[0] === '#HttpOnly_' + url.hostname && line[1] === 'FALSE' && line[2] === '/' && line[3] === 'TRUE') {
        headers.Cookie = line[5] + '=' + line[6]
    }
}
if (input.authorization) headers.Authorization = fs.readFileSync(input.authorization, 'utf8').trim().slice('Authorization: '.length)
if (input.host) headers.Host = input.host
const body = input.post ? JSON.stringify(input.body) : ''
if (input.post) {
    if (input.origin) headers.Origin = input.origin
    headers['Content-Type'] = 'application/json'
    headers['Content-Length'] = Buffer.byteLength(body)
}
const ca = fs.readFileSync(input.ca)
function send() {
    return new Promise(resolve => {
        const tls = {
            ca, rejectUnauthorized: true,
            servername: url.hostname === '127.0.0.1' ? '' : url.hostname,
            checkServerIdentity: (_name, certificate) => checkServerIdentity(url.hostname, certificate),
        }
        const outgoing = request(url, {...tls, method: input.post ? 'POST' : 'GET', headers}, incoming => {
            let text = ''
            incoming.setEncoding('utf8')
            incoming.on('data', chunk => { text += chunk })
            incoming.on('end', () => {
                const cookie = incoming.headers['set-cookie']?.[0]
                if (cookieFile && cookie) {
                    const parts = cookie.split(';').map(part => part.trim())
                    const [name, value] = parts[0].split('=')
                    const age = Number(parts.find(part => part.startsWith('Max-Age='))?.slice(8))
                    const hostOnly = !parts.some(part => part.toLowerCase().startsWith('domain='))
                    if (value && hostOnly && parts.includes('Secure') && parts.includes('HttpOnly') &&
                        parts.includes('Path=/') && parts.includes('SameSite=Strict')) {
                        fs.writeFileSync(cookieFile, ['#HttpOnly_' + url.hostname, 'FALSE', '/', 'TRUE', age, name, value].join('\t') + '\n')
                    } else {
                        fs.rmSync(cookieFile, {force: true})
                    }
                }
                let data
                try { data = JSON.parse(text) } catch {}
                resolve({Status: incoming.statusCode, Body: data})
            })
        })
        outgoing.setTimeout(9500, () => outgoing.destroy(new Error('request_timeout')))
        outgoing.on('error', error => resolve({Status: 0, TransportError: error.code || error.message}))
        outgoing.end(body)
    })
}
Promise.all(Array.from({length: input.copies}, send)).then(results => console.log(JSON.stringify(results)))
'@ | Set-Content -LiteralPath $transport -Encoding ASCII
}

function Invoke-Platform(
    [string] $Path,
    [hashtable] $Data,
    [string] $Cookie,
    [switch] $Operator,
    [string] $Origin = $tenantBase,
    [string] $Base,
    [string] $RequestHost,
    [ValidateRange(1,2)] [int] $Copies = 1,
    [switch] $PermitTransportError
) {
    if (!$Base) { $Base = if ($Operator) { $operatorBase } else { $tenantBase } }
    $request = @{
        url = "$Base$Path"; ca = $ca; cookie = $Cookie; post = ($null -ne $Data)
        body = $Data; origin = $Origin; host = $RequestHost; copies = $Copies
    }
    if ($Operator) { $request.authorization = $authorization }
    $json = $request | ConvertTo-Json -Depth 12 -Compress | & $nodeExe $transport
    if ($LASTEXITCODE -ne 0) { throw "HTTPS test transport failed for $Path." }
    $responses = $json | ConvertFrom-Json
    if (!$PermitTransportError -and @($responses | Where-Object Status -eq 0).Count -gt 0) {
        $errors = @($responses | Where-Object Status -eq 0 | ForEach-Object TransportError)
        throw "TLS-verified request failed for $Path ($($errors -join ', '))."
    }
    return $responses
}

function Assert-Status($Response, [int[]] $Expected, [string] $Scenario) {
    if ($Response.Status -notin $Expected) {
        throw "$Scenario returned HTTP $($Response.Status), expected $($Expected -join '/')."
    }
}

function Get-Entity($Response, [string[]] $Fields) {
    foreach ($field in $Fields) {
        if ($Response.Body.$field -and $Response.Body.$field.id) { return $Response.Body.$field }
    }
    if ($Response.Body.id) { return $Response.Body }
    throw 'Expected an identified API result.'
}

function Invoke-Admin([string] $Action, [hashtable] $Data, [string] $Cookie) {
    return Invoke-Platform -Path "/api/admin/$Action" -Data $Data -Cookie $Cookie
}

function Invoke-Agent([string] $Action, [hashtable] $Data, [string] $Cookie) {
    return Invoke-Platform -Path "/api/agent/$Action" -Data $Data -Cookie $Cookie
}

function Open-Session([string] $Slug, [string] $Email, [string] $Password, [string] $Cookie) {
    return Invoke-Platform -Path /api/login -Data @{ tenant = $Slug; email = $Email; password = $Password } -Cookie $Cookie
}

function New-LabTenant([string] $Suffix) {
    $slug = "$fixture-$Suffix"
    $email = 'admin@example.invalid'
    $password = 'Qa2!' + [Guid]::NewGuid().ToString('N')
    $cookie = Join-Path $scratch "$Suffix-admin.cookie"
    $create = @{
        slug = $slug; name = "V2 QA $slug"; email = $email; password = $password; displayName = "QA Admin $Suffix"
    }
    $response = Invoke-Platform -Path /api/tenants -Data $create -Operator -Origin $operatorBase
    Assert-Status $response @(200,201) "Operator provisioned tenant $Suffix"
    $retry = Invoke-Platform -Path /api/tenants -Data $create -Operator -Origin $operatorBase
    Assert-Status $retry @(200,201) "Operator provisioning replay for $Suffix"
    if ((Get-Entity $retry @('tenant')).id -ne (Get-Entity $response @('tenant')).id) {
        throw 'Provisioning replay produced multiple tenant identities.'
    }
    $conflict = $create.Clone()
    $conflict.name = 'Conflicting tenant name'
    Assert-Status (Invoke-Platform -Path /api/tenants -Data $conflict -Operator -Origin $operatorBase) @(409) "Conflicting provisioning for $Suffix"
    $login = Open-Session $slug $email $password $cookie
    Assert-Status $login @(200) "Tenant $Suffix admin sign-in"
    return @{Slug=$slug; Email=$email; Password=$password; Cookie=$cookie}
}

function Accept-Concurrently($Offer, [string] $Cookie) {
    Invoke-Platform -Path /api/agent/accept -Data @{id=$Offer.id; revision=$Offer.revision} -Cookie $Cookie -Copies 2
}

function Get-FoundationEvidence {
    $resources = Invoke-Kube -n $namespace get 'statefulset,deployment' -o json | ConvertFrom-Json
    $evidence = @()
    foreach ($item in $resources.items | Where-Object { $_.metadata.name -in @('postgres','redis','jetstream','workflow') }) {
        if ($item.status.readyReplicas -ne 1) { throw "$($item.metadata.name) is not Ready." }
        $evidence += "$($item.metadata.name):$($item.metadata.uid):$($item.spec.template.spec.containers[0].image)"
    }
    if ($evidence.Count -ne 4) { throw 'Expected three Ready data dependencies and the Workflow deployment.' }
    return ($evidence | Sort-Object) -join '|'
}

function Test-PlatformBrowser($Admin, [string] $AgentEmail, [string] $AgentPassword) {
    $chrome = 'C:/Program Files/Google/Chrome/Application/chrome.exe'
    $node = (Get-Command node.exe -CommandType Application).Source
    if (!(Test-Path -LiteralPath $chrome)) { throw 'Chrome is required for the optional browser check.' }
    $publicLeaves = @()
    foreach ($surface in @('system','tenant')) {
        $leafPath = Join-Path $scratch "$surface-leaf.pem"
        $leaf = Invoke-Kube -n $namespace get secret "platform-$surface-tls" -o 'jsonpath={.data.tls\.crt}'
        [IO.File]::WriteAllBytes($leafPath, [Convert]::FromBase64String($leaf))
        $publicLeaves += $leafPath
    }
    $inputFile = Join-Path $scratch 'browser-input.json'
    @{
        chrome = $chrome; certificates = $publicLeaves; profile = (Join-Path $scratch 'browser-profile')
        tenantUrl = $tenantBase; systemUrl = $operatorBase; tenant = $Admin.Slug
        adminEmail = $Admin.Email; adminPassword = $Admin.Password
        agentEmail = $AgentEmail; agentPassword = $AgentPassword
    } | ConvertTo-Json -Compress | Set-Content -LiteralPath $inputFile -Encoding ASCII
    $driver = @'
const {spawn} = require('node:child_process')
const {X509Certificate, createHash} = require('node:crypto')
const {readFile} = require('node:fs/promises')
const {setTimeout: sleep} = require('node:timers/promises')
const {join} = require('node:path')

async function waitFor(check, failure) {
    for (let i = 0; i < 60; i++) {
        try {
            const value = await check()
            if (value) return value
        } catch {}
        await sleep(150)
    }
    throw new Error(failure)
}

async function run() {
    const config = JSON.parse(await readFile(process.argv[2], 'utf8'))
    const username = process.env.V2_TEST_SYSTEM_USERNAME
    const password = process.env.V2_TEST_SYSTEM_PASSWORD
    delete process.env.V2_TEST_SYSTEM_USERNAME
    delete process.env.V2_TEST_SYSTEM_PASSWORD
    const pins = await Promise.all(config.certificates.map(async path => {
        const cert = new X509Certificate(await readFile(path))
        return createHash('sha256').update(cert.publicKey.export({format: 'der', type: 'spki'})).digest('base64')
    }))
    const chrome = spawn(config.chrome, [
        '--headless=new', '--no-first-run', '--no-proxy-server', '--disable-background-networking',
        '--disable-component-update', '--disable-default-apps', '--disable-sync',
        '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1',
        '--remote-debugging-port=0', '--remote-debugging-address=127.0.0.1',
        '--ignore-certificate-errors-spki-list=' + pins.join(','),
        '--user-data-dir=' + config.profile, 'about:blank',
    ], {stdio: 'ignore', windowsHide: true})
    let socket
    try {
        const port = await waitFor(
            async () => parseInt((await readFile(join(config.profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0], 10),
            'Headless Chrome failed to start.'
        )
        const target = await waitFor(async () => {
            const tabs = await (await fetch('http://127.0.0.1:' + port + '/json/list')).json()
            return tabs.find(tab => tab.type === 'page')
        }, 'Chrome did not expose a test tab.')
        socket = new WebSocket(target.webSocketDebuggerUrl)
        await waitFor(() => socket.readyState === WebSocket.OPEN, 'Chrome devtools did not connect.')
        let nextId = 0
        const call = (method, params = {}) => new Promise((resolve, reject) => {
            const id = ++nextId
            const timeout = setTimeout(() => {
                socket.removeEventListener('message', listener)
                reject(new Error('Browser command timed out.'))
            }, 4000)
            const listener = event => {
                const reply = JSON.parse(event.data)
                if (reply.id !== id) return
                clearTimeout(timeout)
                socket.removeEventListener('message', listener)
                if (reply.error) reject(new Error('Browser command failed.'))
                else resolve(reply.result)
            }
            socket.addEventListener('message', listener)
            socket.send(JSON.stringify({id, method, params}))
        })
        const evaluate = async expression => {
            const reply = await call('Runtime.evaluate', {expression, returnByValue: true})
            if (reply.exceptionDetails) throw new Error('Browser evaluation failed.')
            return reply.result.value
        }
        const visible = id => waitFor(
            () => evaluate('document.getElementById(' + JSON.stringify(id) + ')?.getClientRects().length > 0'),
            'Expected workspace surface never became visible: ' + id
        )
        const submit = async (formID, fields) => {
            await visible(formID)
            await waitFor(() => evaluate(formID==='operator-login' ? '!document.querySelector("main[aria-busy=true]")' : '!busy'), 'Workspace session check did not complete.')
            await evaluate('(() => { const form = document.getElementById(' + JSON.stringify(formID) + ');' +
                'for (const [name, value] of Object.entries(' + JSON.stringify(fields) + ')) form.elements[name].value = value;' +
                'form.requestSubmit(); })()')
        }
        const click = id => evaluate('document.getElementById(' + JSON.stringify(id) + ').click()')
        const reflows = () => evaluate('document.documentElement.scrollWidth <= window.innerWidth + 1')
        const viewport = (width, height) => call('Emulation.setDeviceMetricsOverride', {width, height, deviceScaleFactor: 1, mobile: false})
        await viewport(1365, 900)
        await call('Page.navigate', {url: config.tenantUrl})
        await submit('tenant-login', {tenant: config.tenant, email: config.adminEmail, password: config.adminPassword})
        await visible('admin')
        if (await evaluate('!document.getElementById("system").hidden')) throw new Error('Operator view exposed in tenant console.')
        await evaluate('document.querySelector("[data-section=queues]").click()')
        await visible('admin-queues')
        await waitFor(() => evaluate('document.getElementById("queue-rows").innerText.includes("QA queue A")'), 'Admin queue did not load.')
        await viewport(390, 844)
        if (!await reflows()) throw new Error('Admin view horizontally overflows at 390 CSS pixels.')
        await click('signout')
        await visible('tenant-login')
        await submit('tenant-login', {tenant: config.tenant, email: config.agentEmail, password: config.agentPassword})
        await visible('agent')
        await waitFor(() => evaluate('!document.getElementById("toggle-availability").disabled'), 'Agent availability did not load.')
        if (!await reflows()) throw new Error('Agent view horizontally overflows at 390 CSS pixels.')
        await click('signout')
        await visible('tenant-login')
        await call('Page.navigate', {url: config.systemUrl})
        await submit('operator-login', {username, password})
        await visible('system')
        await visible('tenant-rows')
        const section = async key => {
            await evaluate('document.querySelector("[data-section=' + key + ']").click()')
            await waitFor(() => evaluate('!document.querySelector("main[aria-busy=true]")'), 'Console busy')
            if (await evaluate('!!document.querySelector("#notice[data-error=true]:not([hidden])")')) throw new Error('Console error on '+key)
            if (!await reflows()) throw new Error('Console overflow on '+key)
        }
        await section('tenants')
        await waitFor(() => evaluate('document.querySelector("#workspace table").innerText.includes(' + JSON.stringify(config.tenant) + ')'), 'System tenant directory did not load.')
        await section('telephony')
        await evaluate('document.getElementById("choose-tenant").click()')
        await waitFor(() => evaluate('document.getElementById("tenant-picker").open'), 'Missing tenant picker')
        await evaluate(`(() => {
            const choice = Array.from(document.querySelectorAll("#picker-list button span")).find(x=>x.textContent===${JSON.stringify(config.tenant)});
            if (!choice) throw Error("Missing QA tenant");
            choice.parentElement.click();
        })()`)
        await waitFor(() => evaluate('!document.querySelector("main[aria-busy=true]")'), 'Tenant unavailable')
        await section('did')
        if (await evaluate('!!document.querySelector("#workspace [name=extension]") || !document.querySelector("#workspace [name=trunk]")')) throw Error("DID ownership error")
        await section('plan')
        await waitFor(() => evaluate('!!document.querySelector(".dial-presets")'), 'Dial editor missing')
        for (const [choice,count] of [["0",3],["1",1],["2",1],["3",1],["4",21],["area",6]]) {
            await evaluate(`(() => {
                const box=document.querySelector(".dial-presets");
                const preset=box.querySelector("select");
                document.querySelector("textarea[name=patterns]").value="";
                preset.value=${JSON.stringify(choice)};
                preset.dispatchEvent(new Event("change"));
                box.querySelector("input").value="416, 905";
                box.querySelector("button").click();
            })()`)
            await waitFor(() => evaluate('!document.querySelector("main[aria-busy=true]") && !!document.querySelector(".dial-preview:not([hidden])")'), 'NANP preview unavailable')
            const lines=await evaluate('document.querySelector(".dial-preview").textContent')
            if(lines.split("\n").length!==count || !lines.includes("[2-9]") || !await reflows()) throw Error("NANP preview mismatch "+choice)
        }
        console.log('Six NANP draft previews passed.')
        for (const key of ['domain','provider','trunk','extension','callerid','messaging','smsprovider','smsnumber','calls','events','failures','audit','system-users']) await section(key)
        if (!await evaluate('["username","firstName","lastName","email"].every(key=>!!document.getElementById("system-create-user")?.elements[key])')) throw Error("Missing admin profile fields")
        await section("password")
        if (!await reflows()) throw new Error('System Admin horizontally overflows at 390 CSS pixels.')
        await click('signout')
        await visible('operator-login')
        console.log('Headless Chrome signed-in System Admin, Admin and Agent journeys and narrow viewport checks passed.')
        await call('Browser.close').catch(() => {})
    } finally {
        if (socket?.readyState === WebSocket.OPEN) socket.close()
        if (chrome.exitCode === null) chrome.kill()
    }
}

run().catch(error => {
    console.error(error.message)
    process.exitCode = 1
})
'@
    $driver | & $node - $inputFile
    if ($LASTEXITCODE -ne 0) { throw 'Optional V2 browser verification failed.' }
}

function Test-DataIsolation([string] $TenantA, [string] $TenantB, [string] $WorkId) {
    if ($TenantA -notmatch '^lab-qa-[a-f0-9]{12}-a$' -or $TenantB -notmatch '^lab-qa-[a-f0-9]{12}-b$' -or
        $WorkId -notmatch '^[0-9a-f-]{36}$') { throw 'Invalid synthetic identifiers for database checks.' }
    $sql = @'
\set ON_ERROR_STOP on
SELECT set_config('qa.tenant_a', (SELECT id::text FROM v2_identity.tenants WHERE slug = :'tenant_a'), false);
SELECT set_config('qa.tenant_b', (SELECT id::text FROM v2_identity.tenants WHERE slug = :'tenant_b'), false);
SELECT set_config('qa.work', :'work_id', false);
DO $check_roles$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname IN ('v2_operator','v2_identity','v2_routing') AND (rolsuper OR rolbypassrls))
       OR EXISTS (SELECT FROM pg_tables WHERE schemaname IN ('v2_identity','v2_routing') AND tableowner IN ('v2_operator','v2_identity','v2_routing'))
       OR has_column_privilege('v2_operator','v2_identity.users','password_hash','SELECT')
       OR has_table_privilege('v2_operator','v2_routing.interactions','SELECT')
       OR has_column_privilege('v2_identity','v2_identity.tenants','slug','INSERT') THEN
        RAISE EXCEPTION 'Expected separate non-owner runtime grants.';
    END IF;
END $check_roles$;
SET ROLE v2_routing;
BEGIN READ ONLY;
SELECT set_config('app.current_tenant', current_setting('qa.tenant_a'), true);
DO $check_a$
BEGIN
    IF (SELECT count(*) FROM v2_routing.interactions WHERE id=current_setting('qa.work')::uuid AND state='completed') <> 1
       OR (SELECT count(*) FROM v2_routing.outbox WHERE interaction_id=current_setting('qa.work')::uuid) <> 5
       OR EXISTS (SELECT FROM v2_routing.interactions WHERE tenant_id<>current_setting('qa.tenant_a')::uuid) THEN
        RAISE EXCEPTION 'Expected one completed interaction and five scoped event intents.';
    END IF;
END $check_a$;
COMMIT;
BEGIN READ ONLY;
DO $check_unset$
BEGIN
    IF EXISTS (SELECT FROM v2_routing.interactions) THEN RAISE EXCEPTION 'Unset tenant context exposed work.'; END IF;
END $check_unset$;
SELECT set_config('app.current_tenant', current_setting('qa.tenant_b'), true);
DO $check_b$
BEGIN
    IF EXISTS (SELECT FROM v2_routing.interactions WHERE id=current_setting('qa.work')::uuid OR tenant_id<>current_setting('qa.tenant_b')::uuid)
       OR NOT EXISTS (SELECT FROM v2_routing.interactions WHERE state='pending') THEN
        RAISE EXCEPTION 'Second tenant should only see its own pending work.';
    END IF;
END $check_b$;
ROLLBACK;
DO $check_reset$
BEGIN
    IF EXISTS (SELECT FROM v2_routing.interactions) THEN RAISE EXCEPTION 'Tenant context survived rollback.'; END IF;
END $check_reset$;
'@
    $arguments = @('--kubeconfig', $kubeconfig, '--context', $context, '-n', $namespace,
        'exec', '-i', 'postgres-0', '--', 'sh', '-ec',
        'export PGPASSWORD=$POSTGRES_PASSWORD; exec psql -X -q -h 127.0.0.1 -U $POSTGRES_USER -d $POSTGRES_DB $@',
        'qa', '-v', "tenant_a=$TenantA", '-v', "tenant_b=$TenantB", '-v', "work_id=$WorkId")
    $sql | & $kubectl @arguments | Out-Null
    if ($LASTEXITCODE -ne 0) { throw 'Read-only runtime-role DB checks failed.' }
    Write-Output 'Database runtime role scope, grant isolation, pool context reset and outbox counts passed.'
}

function Test-ExpiryWhileWaiting([string] $Slug, $Offer, [string] $Cookie) {
    if ($Slug -notmatch '^lab-qa-[a-f0-9]{12}-a$') { throw 'Invalid synthetic tenant scope for offer expiry check.' }
    $deadline = [DateTimeOffset] $Offer.offerExpiresAt
    $holdInput = Join-Path $scratch 'hold-tenant-lock.sql'
    $holdOutput = Join-Path $scratch 'hold-tenant-lock.out'
    $holdError = Join-Path $scratch 'hold-tenant-lock.err'
    @'
\set ON_ERROR_STOP on
BEGIN READ ONLY;
SELECT pg_advisory_xact_lock(hashtextextended(id::text, 963634)) FROM v2_identity.tenants WHERE slug=:'tenant';
\echo qa-lock-acquired
SELECT pg_sleep(6);
COMMIT;
\echo qa-lock-released
'@ | Set-Content -LiteralPath $holdInput -Encoding ASCII
    $wait = [Math]::Ceiling(($deadline - [DateTimeOffset]::UtcNow).TotalMilliseconds - 4100)
    if ($wait -gt 31000 -or $wait -lt 0) { throw 'Expected enough time within the bounded offer lifetime to exercise the lock.' }
    Start-Sleep -Milliseconds ([int] $wait)
    $command = 'export PGPASSWORD=$POSTGRES_PASSWORD; exec psql -X -q -h 127.0.0.1 -U $POSTGRES_USER -d $POSTGRES_DB $@'
    $arguments = @('--kubeconfig', ('"{0}"' -f $kubeconfig), '--context', $context, '-n', $namespace,
        'exec', '-i', 'postgres-0', '--', 'sh', '-ec', ('"{0}"' -f $command), 'qa', '-v', "tenant=$Slug")
    $locker = Start-Process -FilePath $kubectl -ArgumentList $arguments -WindowStyle Hidden -PassThru `
        -RedirectStandardInput $holdInput -RedirectStandardOutput $holdOutput -RedirectStandardError $holdError
    try {
        $acquired = $false
        while (!$locker.HasExited -and ([DateTimeOffset]::UtcNow -lt $deadline.AddMilliseconds(-500))) {
            if ((Get-Content -LiteralPath $holdOutput -ErrorAction SilentlyContinue) -contains 'qa-lock-acquired') {
                $acquired = $true
                break
            }
            Start-Sleep -Milliseconds 50
        }
        if (!$acquired) { throw 'Could not establish the held synthetic tenant lock before the offer deadline.' }
        $response = Invoke-Agent 'accept' @{id=$Offer.id; revision=$Offer.revision} $Cookie
        Assert-Status $response @(409) 'Accept started before the deadline and completed after waiting past expiry'
        if ([DateTimeOffset]::UtcNow -lt $deadline) { throw 'Accept unexpectedly returned before the offer deadline.' }
        if (!$locker.WaitForExit(5000) -or (Get-Content -LiteralPath $holdOutput) -notcontains 'qa-lock-released') {
            throw 'The held synthetic tenant transaction did not confirm that it released its lock.'
        }
    } finally {
        Stop-Tunnel $locker
    }
}

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -ne $context -or
    $configuration.clusters[0].cluster.server -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to verify the platform outside the V2 local cluster.'
}
Get-PrivateDeployment platform-system | Out-Null
Get-PrivateDeployment platform-tenant | Out-Null
$useGateway = Test-AdminGateway
if ($useGateway) {
    Write-Output 'Testing through the installed Docker admin gateway.'
} else {
    foreach ($port in @(28443,28444)) {
        $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $port)
        try { $listener.Start() } catch { throw "QA loopback port $port is in use." } finally { $listener.Stop() }
    }
}
$foundationBefore = Get-FoundationEvidence
New-Item -ItemType Directory -Path $scratch | Out-Null

try {
    Initialize-Transport
    $tlsCertificate = Invoke-Kube -n $namespace get secret platform-tls -o 'jsonpath={.data.tls\.crt}'
    [IO.File]::WriteAllBytes($ca, [Convert]::FromBase64String($tlsCertificate))
    $operatorSecret = Invoke-Kube -n $namespace get secret platform-operator -o 'jsonpath={.data.token}'
    $token = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($operatorSecret))
    if ($token -notmatch '^[A-Za-z0-9_-]{20,}$') { throw 'Operator credential shape is invalid.' }
    [IO.File]::WriteAllText($authorization, "Authorization: Bearer $token`n", [Text.Encoding]::ASCII)
    $operatorSecret = $null
    $token = $null

    $systemTunnel = Start-Tunnel platform-system 28444
    $tenantTunnel = Start-Tunnel platform-tenant 28443
    Wait-Health $operatorBase $systemTunnel
    Wait-Health $tenantBase $tenantTunnel
    foreach ($wrongAddress in @('https://localhost:28444','https://127.0.0.1:28443')) {
        $wrongTLS = Invoke-Platform -Path /healthz -Base $wrongAddress -PermitTransportError
        if ($wrongTLS.TransportError -ne 'ERR_TLS_CERT_ALTNAME_INVALID') {
            throw 'Each endpoint must reject the other host at the TLS layer.'
        }
    }

    Assert-Status (Invoke-Platform -Path /api/tenants -Base $operatorBase) @(401) 'Unauthenticated operator'
    Assert-Status (Invoke-Platform -Path /api/tenants -Operator) @(200) 'Operator tenant list'
    Assert-Status (Invoke-Platform -Path /api/session) @(401) 'Unauthenticated tenant session'
    Assert-Status (Invoke-Platform -Path /api/tenants) @(404) 'Operator API absent on tenant service'
    Assert-Status (Invoke-Platform -Path /api/session -Base $operatorBase) @(404) 'Tenant session API absent on operator service'
    Assert-Status (Invoke-Platform -Path /api/tenants -Operator -RequestHost 'localhost:28444') @(403) 'Wrong operator host'
    Assert-Status (Invoke-Platform -Path /api/session -RequestHost '127.0.0.1:28443') @(403) 'Wrong tenant host'
    Assert-Status (Invoke-Platform -Path /api/login -Data @{} -Origin $operatorBase) @(403) 'Wrong tenant mutation Origin'
    Assert-Status (Invoke-Platform -Path /api/login -Data @{} -Origin '') @(403) 'Missing tenant mutation Origin'

    Write-Output "Provisioning synthetic test tenants $fixture-a and $fixture-b."
    $a = New-LabTenant a
    $b = New-LabTenant b
    Assert-Status (Open-Session $b.Slug $a.Email $a.Password (Join-Path $scratch 'wrong-tenant.cookie')) @(401) 'Credentials reused across tenants'
    Assert-Status (Invoke-Platform -Path /api/admin -Cookie $a.Cookie) @(200) 'Tenant A admin dashboard'
    Assert-Status (Invoke-Platform -Path /api/admin -Cookie $b.Cookie) @(200) 'Tenant B admin dashboard'
    Assert-Status (Invoke-Platform -Path /api/agent -Cookie $a.Cookie) @(403) 'Admin on agent-only API'
    Assert-Status (Invoke-Platform -Path /api/tenants -Base $operatorBase -Cookie $a.Cookie) @(401) 'Tenant cookie on System Admin'

    $qa = Invoke-Admin 'queues' @{name='QA queue A'} $a.Cookie
    $qb = Invoke-Admin 'queues' @{name='QA queue B'} $b.Cookie
    Assert-Status $qa @(200,201) 'Create queue A'
    Assert-Status $qb @(200,201) 'Create queue B'
    $queueA = (Get-Entity $qa @('queue')).id
    $queueB = (Get-Entity $qb @('queue')).id
    if ($queueA -eq $queueB) { throw 'Queues are not distinct.' }

    $agentEmail = 'agent@example.invalid'
    $agentPassword = 'Qa2!' + [Guid]::NewGuid().ToString('N')
    $agentCookie = Join-Path $scratch 'a-agent.cookie'
    $createdAgent = Invoke-Admin 'agents' @{email=$agentEmail; displayName='QA Agent A'; password=$agentPassword} $a.Cookie
    Assert-Status $createdAgent @(200,201) 'Create Agent A'
    $agentId = (Get-Entity $createdAgent @('agent','user')).id
    Assert-Status (Invoke-Admin 'members' @{queueId=$queueB; agentId=$agentId} $a.Cookie) @(404) 'Foreign queue membership mutation'
    Assert-Status (Invoke-Admin 'members' @{queueId=$queueA; agentId=$agentId} $a.Cookie) @(200,201,204) 'Add A agent to queue A'
    Assert-Status (Open-Session $a.Slug $agentEmail $agentPassword $agentCookie) @(200) 'Agent A sign-in'
    if (!(Get-Content -LiteralPath $agentCookie | Where-Object { $_ -match '^#HttpOnly_localhost\s+FALSE\s+/\s+TRUE\s+' })) {
        throw 'Tenant cookie is missing Secure, HttpOnly, SameSite=Strict or host-only localhost scope.'
    }
    Assert-Status (Invoke-Platform -Path /api/admin -Cookie $agentCookie) @(403) 'Agent denied Admin dashboard'
    Assert-Status (Invoke-Agent 'availability' @{available=$true} $agentCookie) @(200,204) 'Agent marks available'

    $otherEmail = 'later-agent@example.invalid'
    $otherPassword = 'Qa2!' + [Guid]::NewGuid().ToString('N')
    $otherCookie = Join-Path $scratch 'a-later-agent.cookie'
    $otherAgent = Invoke-Admin 'agents' @{email=$otherEmail; displayName='QA Later Agent'; password=$otherPassword} $a.Cookie
    Assert-Status $otherAgent @(201) 'Create second eligible agent'
    $otherID = (Get-Entity $otherAgent @('agent','user')).id
    Assert-Status (Invoke-Admin 'members' @{queueId=$queueA; agentId=$otherID} $a.Cookie) @(200,201,204) 'Add second agent to queue A'
    Assert-Status (Open-Session $a.Slug $otherEmail $otherPassword $otherCookie) @(200) 'Second agent signs in'
    Assert-Status (Invoke-Agent 'availability' @{available=$true} $otherCookie) @(200) 'Second agent marks available later'
    $blockedQueue = Invoke-Admin 'queues' @{name='QA queue with no agents'} $a.Cookie
    Assert-Status $blockedQueue @(201) 'Create queue with no agents'
    $blockedID = (Get-Entity $blockedQueue @('queue')).id
    Assert-Status (Invoke-Admin 'interactions' @{queueId=$blockedID; externalId="$fixture-blocked"; subject='QA older blocked work'} $a.Cookie) @(201) 'Queue older ineligible work first'

    $intake = @{ queueId = $queueA; externalId = "$fixture-intake"; subject = 'QA synthetic routed interaction' }
    Assert-Status (Invoke-Admin 'interactions' @{queueId=$queueB; externalId="$fixture-forbidden"; subject='QA foreign attempt'} $a.Cookie) @(404) 'Foreign queue intake'
    $created = Invoke-Admin 'interactions' $intake $a.Cookie
    $replayed = Invoke-Admin 'interactions' $intake $a.Cookie
    Assert-Status $created @(200,201) 'Synthetic work intake'
    Assert-Status $replayed @(200,201) 'Idempotent intake replay'
    $work = Get-Entity $created @('interaction','work')
    if ((Get-Entity $replayed @('interaction','work')).id -ne $work.id) { throw 'Idempotent intake produced a second work ID.' }
    $changed = $intake.Clone()
    $changed.subject = 'QA different immutable payload'
    Assert-Status (Invoke-Admin 'interactions' $changed $a.Cookie) @(409) 'Conflicting intake replay'
    $workB = Invoke-Admin 'interactions' @{queueId=$queueB; externalId=$intake.externalId; subject='QA same ID in B'} $b.Cookie
    Assert-Status $workB @(200,201) 'External ID independently scoped to tenant B'
    $foreign = Get-Entity $workB @('interaction','work')
    Assert-Status (Invoke-Agent 'accept' @{id=$foreign.id; revision=$foreign.revision} $agentCookie) @(404) 'Foreign interaction accept'
    $offered = Invoke-Agent 'next' @{} $agentCookie
    Assert-Status $offered @(200) 'Get next offer'
    $offer = Get-Entity $offered @('offer','interaction','work')
    if ($offer.id -ne $work.id -or $offer.state -ne 'offered' -or !$offer.revision -or !$offer.offerExpiresAt) {
        throw 'The oldest eligible work should go to the longest-idle available agent, skipping the blocked queue.'
    }
    $otherView = Invoke-Platform -Path /api/agent -Cookie $otherCookie
    Assert-Status $otherView @(200) 'Second eligible agent snapshot'
    if ($otherView.Body.work) { throw 'The same eligible work was offered to two agents.' }
    Assert-Status (Invoke-Agent 'availability' @{available=$false} $otherCookie) @(200) 'Second agent becomes unavailable'
    $accepts = @(Accept-Concurrently $offer $agentCookie)
    $winner = @($accepts | Where-Object Status -eq 200)
    $loser = @($accepts | Where-Object Status -eq 409)
    if ($winner.Count -ne 1 -or $loser.Count -ne 1) { throw 'Concurrent accept must resolve to one success and one conflict.' }
    $active = Get-Entity $winner[0] @('interaction','work')
    if ($active.id -ne $work.id -or $active.state -ne 'active' -or $active.revision -le $offer.revision) {
        throw 'Winning accept did not produce an advanced active revision.'
    }
    $wrap = Invoke-Agent 'wrap' @{id=$active.id; revision=$active.revision} $agentCookie
    Assert-Status $wrap @(200) 'Enter wrap-up'
    $wrapping = Get-Entity $wrap @('interaction','work')
    if ($wrapping.state -ne 'wrap_up') { throw 'The interaction did not enter wrap-up.' }
    $complete = Invoke-Agent 'complete' @{id=$wrapping.id; revision=$wrapping.revision} $agentCookie
    Assert-Status $complete @(200) 'Complete interaction'

    $second = Invoke-Admin 'interactions' @{queueId=$queueA; externalId="$fixture-expiry"; subject='QA expiry follow-up'} $a.Cookie
    Assert-Status $second @(200,201) 'Create later synthetic work'
    $laterWork = Get-Entity $second @('interaction','work')
    $nextOffer = Invoke-Agent 'next' @{} $agentCookie
    Assert-Status $nextOffer @(200) 'Get second FIFO offer'
    $expiring = Get-Entity $nextOffer @('offer','interaction','work')
    if ($expiring.id -ne $laterWork.id -or $expiring.state -ne 'offered' -or !$expiring.offerExpiresAt) {
        throw 'Expected the next work after the first item completed.'
    }
    Test-DataIsolation $a.Slug $b.Slug $work.id
    Test-ExpiryWhileWaiting $a.Slug $expiring $agentCookie
    $afterExpiry = Invoke-Platform -Path /api/agent -Cookie $agentCookie
    Assert-Status $afterExpiry @(200) 'Agent state after expiry'
    if ($afterExpiry.Body.available -or $afterExpiry.Body.work) {
        throw 'The expired offer should clear work and mark the agent unavailable.'
    }
    Assert-Status (Invoke-Agent 'availability' @{available=$true} $agentCookie) @(200) 'Agent marks available after expiry'
    $reoffer = Invoke-Agent 'next' @{} $agentCookie
    Assert-Status $reoffer @(200) 'Get replacement offer'
    $fresh = Get-Entity $reoffer @('offer','interaction','work')
    if ($fresh.id -ne $expiring.id -or $fresh.revision -le $expiring.revision -or $fresh.state -ne 'offered') {
        throw 'Expired work did not return with the same identity and a fresh offer revision.'
    }
    Assert-Status (Invoke-Agent 'decline' @{id=$fresh.id; revision=$fresh.revision} $agentCookie) @(200) 'Decline replacement offer'
    $savedSession = Join-Path $scratch 'previous-agent.cookie'
    Copy-Item -LiteralPath $agentCookie -Destination $savedSession
    $logout = Invoke-Platform -Path /api/logout -Data @{} -Cookie $agentCookie
    Assert-Status $logout @(200,204) 'Agent logout'
    Assert-Status (Invoke-Platform -Path /api/session -Cookie $agentCookie) @(401) 'Logged-out session'
    Assert-Status (Invoke-Platform -Path /api/session -Cookie $savedSession) @(401) 'Revoked session cookie replay'
    Assert-Status (Invoke-Platform -Path /api/logout -Data @{} -Cookie $otherCookie) @(200,204) 'Second agent logout'
    Write-Output 'Two-tenant HTTPS authentication, host/origin and role isolation, intake deduplication, parallel acceptance, wrap-up and expiry passed.'

    $beforePods = Invoke-Kube -n $namespace get pod -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json
    $beforePod = @($beforePods.items | Where-Object { !$_.metadata.deletionTimestamp })
    if ($beforePod.Count -ne 1 -or $beforePod[0].metadata.name -notmatch '^platform-tenant-[a-z0-9]+-[a-z0-9]+$') {
        throw 'Tenant pod ownership could not be established for the restart check.'
    }
    Stop-Tunnel $tenantTunnel
    Invoke-Kube -n $namespace delete pod $beforePod[0].metadata.name --timeout=65s
    Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=65s
    $afterPods = Invoke-Kube -n $namespace get pod -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json
    $afterPod = @($afterPods.items | Where-Object { !$_.metadata.deletionTimestamp })
    if ($afterPod.Count -ne 1 -or $afterPod[0].metadata.uid -eq $beforePod[0].metadata.uid -or
        $afterPod[0].status.containerStatuses[0].imageID -ne $beforePod[0].status.containerStatuses[0].imageID) {
        throw 'Expected a recreated tenant pod running the verified image.'
    }
    $tenantTunnel = Start-Tunnel platform-tenant 28443
    Wait-Health $tenantBase $tenantTunnel
    Assert-Status (Invoke-Platform -Path /api/admin -Cookie $a.Cookie) @(200) 'Tenant session persists through restart'
    $persisted = Invoke-Admin 'interactions' $intake $a.Cookie
    Assert-Status $persisted @(200,201) 'Replayed intake persists through restart'
    $sameWork = Get-Entity $persisted @('interaction','work')
    if ($sameWork.id -ne $work.id -or $sameWork.state -ne 'completed') { throw 'Intake identity or completed state changed after restart.' }
    if ((Get-FoundationEvidence) -ne $foundationBefore) { throw 'Workflow or stored dependency changed during platform QA.' }
    if ($Browser) { Test-PlatformBrowser $a $agentEmail $agentPassword }
    Write-Output "V2 tenant restart and existing dependency health passed. Synthetic fixture tenants retained: $($a.Slug), $($b.Slug)."
} finally {
    foreach ($tunnel in $tunnels) { Stop-Tunnel $tunnel }
    if (Test-Path -LiteralPath $scratch) {
        $item = Get-Item -LiteralPath $scratch
        if ($item.FullName -ne (Join-Path (Resolve-Path -LiteralPath $runtime).Path $fixture) -or
            ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Refusing to remove an unverified test scratch directory.'
        }
        Remove-Item -LiteralPath $scratch -Recurse -Force
    }
}
