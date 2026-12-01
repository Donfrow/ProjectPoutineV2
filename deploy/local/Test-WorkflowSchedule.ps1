[CmdletBinding()]
param([switch] $Browser, [string] $ExpectedDigest)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$docker = 'C:/Program Files/Docker/Docker/resources/bin/docker.exe'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$node = (Get-Command node.exe -CommandType Application).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$run = 'schedule-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $run
$transport = Join-Path $scratch 'https.js'
$ca = Join-Path $scratch 'ca.pem'
$tunnels = @{}
$tenantBase = 'https://localhost:28443'
$operatorBase = 'https://127.0.0.1:28444'
$collection = '/api/admin/workflows'
$workflowBase = ''

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=80s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes workflow QA failed for $($args[0])." }
}

function Invoke-DockerRead {
    & $docker --context desktop-linux @args
    if ($LASTEXITCODE -ne 0) { throw 'Docker inventory could not be verified.' }
}

function Get-ExternalInventory {
    $ids = @(Invoke-DockerRead ps -aq --no-trunc)
    $inventory = [ordered]@{
        containers = @()
        networks = @(Invoke-DockerRead network ls --no-trunc --format '{{.ID}} {{.Name}}' |
            Where-Object { ($_ -split ' ')[1] -ne $context } | Sort-Object)
        volumes = @(Invoke-DockerRead volume ls --format '{{.Name}}' |
            Where-Object { $_ -notin @('projectpoutine-v2-dev-storage',"$context-images") } | Sort-Object)
        kubeconfig = 'absent'
    }
    if ($ids.Count) {
        $inventory.containers = @(Invoke-DockerRead inspect --format '{{.Id}} {{.Name}} {{.Image}} {{.State.Status}} {{json .HostConfig.PortBindings}} {{json .Mounts}} {{json .NetworkSettings.Networks}}' @ids |
            Where-Object { ($_ -split ' ')[1] -notlike "/$context-*" } | Sort-Object)
    }
    $defaultConfig = Join-Path ([Environment]::GetFolderPath('UserProfile')) '.kube/config'
    if (Test-Path -LiteralPath $defaultConfig) { $inventory.kubeconfig = (Get-FileHash -LiteralPath $defaultConfig).Hash }
    return $inventory | ConvertTo-Json -Depth 5 -Compress
}

function Get-Dependencies {
    $pods = Invoke-Kube -n $namespace get pod -o json | ConvertFrom-Json
    $claims = Invoke-Kube -n $namespace get pvc -o json | ConvertFrom-Json
    $identities = @()
    foreach ($name in @('postgres','redis','jetstream','workflow','voice-switch','platform-tenant','history-relay','history-projector','platform-system')) {
        $matched = @($pods.items | Where-Object { $_.metadata.labels.'app.kubernetes.io/name' -eq $name -and !$_.metadata.deletionTimestamp })
        if ($matched.Count -ne 1 -or !$matched[0].status.containerStatuses[0].ready) { throw "$name is not Ready exactly once." }
        $identities += "$name=$($matched[0].metadata.uid):$($matched[0].status.containerStatuses[0].imageID)"
    }
    foreach ($name in @('data-postgres-0','data-redis-0','data-jetstream-0')) {
        $matched = @($claims.items | Where-Object { $_.metadata.name -eq $name -and $_.status.phase -eq 'Bound' })
        if ($matched.Count -ne 1 -or !$matched[0].spec.volumeName) { throw "$name is not bound." }
        $identities += "$name=$($matched[0].metadata.uid):$($matched[0].spec.volumeName)"
    }
    return $identities -join '|'
}

function Start-Tunnel([string] $Service, [int] $Port, [int] $TargetPort = 8443) {
    if ($tunnels[$Service] -and !$tunnels[$Service].HasExited) { return }
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $Port)
    try { $listener.Start() } catch { return } finally { $listener.Stop() }
    $argsList = @('--kubeconfig',('"{0}"' -f $kubeconfig),'--context',$context,'-n',$namespace,
        'port-forward','--address','127.0.0.1',"service/$Service","${Port}:${TargetPort}")
    $tunnels[$Service] = Start-Process -FilePath $kubectl -ArgumentList $argsList -WindowStyle Hidden -PassThru
}

function Stop-Tunnel([string] $Service) {
    $process = $tunnels[$Service]
    if ($process -and !$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
}

function Wait-Health([string] $Service, [int] $Port, [switch] $Operator) {
    for ($i = 0; $i -lt 40; $i++) {
        Start-Tunnel $Service $Port
        $response = Invoke-Http /healthz -Operator:$Operator
        if ($response.status -eq 204) { return }
        Start-Sleep -Milliseconds 400
    }
    throw "$Service HTTPS health did not return 204."
}

function Initialize-Transport {
    @'
const fs = require('node:fs')
const http = require('node:http')
const https = require('node:https')
const input = JSON.parse(fs.readFileSync(0,'utf8'))
const ca = fs.readFileSync(input.ca)
function send(call) {
    return new Promise(resolve => {
        const url = new URL(call.url)
        const body = call.body ? JSON.stringify(call.body) : ''
        const headers = {Accept:'application/json'}
        if (call.bearer) headers.Authorization = 'Bearer ' + call.bearer
        if (call.cookie) headers.Cookie = call.cookie
        if (body) Object.assign(headers,{Origin:url.origin,'Content-Type':'application/json','Content-Length':Buffer.byteLength(body)})
        const req = (url.protocol === 'https:' ? https : http).request(url,{ca, method:body?'POST':'GET', headers, rejectUnauthorized:true}, response => {
            let text = ''
            response.setEncoding('utf8')
            response.on('data', part => {text += part})
            response.on('end', () => {
                let value
                try {value = JSON.parse(text)} catch {}
                resolve({status:response.statusCode,value,cookie:response.headers['set-cookie']?.[0]?.split(';')[0]})
            })
        })
        req.on('error', error => resolve({status:0,error:error.code}))
        req.setTimeout(8000, () => req.destroy(new Error('timeout')))
        req.end(body)
    })
}
Promise.all(input.calls.map(send)).then(results=>console.log(JSON.stringify(results)))
'@ | Set-Content -LiteralPath $transport -Encoding ASCII
}

function New-Call([string] $Path, [hashtable] $Data, [string] $Cookie, [switch] $Operator) {
    $base = if ($Operator) { $operatorBase } else { $tenantBase }
    $value = @{url="$base$Path";body=$Data;cookie=$Cookie}
    if ($Operator) { $value.bearer = $operatorToken }
    return $value
}

function Invoke-Calls([object[]] $Calls) {
    $output = @{ca=$ca;calls=$Calls} | ConvertTo-Json -Compress -Depth 30 | & $node $transport
    if ($LASTEXITCODE -ne 0) { throw 'Workflow Schedule transport failed.' }
    $results = $output | ConvertFrom-Json
    return $results
}

function Invoke-Http([string] $Path, [hashtable] $Data, [string] $Cookie, [switch] $Operator) {
    return Invoke-Calls @((New-Call $Path $Data $Cookie -Operator:$Operator))
}

function Expect-Http($Response, [int[]] $Codes, [string] $Scenario) {
    if ($Response.status -notin $Codes) {
        throw "$Scenario returned HTTP $($Response.status), expected $($Codes -join '/')."
    }
    return $Response.value
}

function Invoke-Private([string] $Path, [hashtable] $Data) {
    return Invoke-Calls @(@{url="$workflowBase$Path";body=$Data})
}

function Wait-PrivateWorkflow {
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, 0)
    $listener.Start()
    $port = $listener.LocalEndpoint.Port
    $listener.Stop()
    $script:workflowBase = "http://127.0.0.1:$port"
    Start-Tunnel workflow $port 8080
    if (!$tunnels.workflow) { throw 'Could not start the isolated Workflow service tunnel.' }
    for ($attempt = 0; $attempt -lt 30; $attempt++) {
        if ($tunnels.workflow.HasExited) { break }
        if ((Invoke-Private /healthz).status -eq 204) { return }
        Start-Sleep -Milliseconds 300
    }
    throw 'Private Workflow service did not return healthy.'
}

function New-Interval([int] $Day, [string] $Start, [string] $End) {
    return @{day=$Day;start=$Start;end=$End}
}

function New-Weekly([string] $Zone, [object[]] $Intervals) {
    return @{mode='weekly';zone=$Zone;checkAtVariable='instant';intervals=$Intervals}
}

function New-ScheduleGraph([hashtable] $Config, [string[]] $Exits = @('open','closed','evaluationError','error')) {
    $named = @{otherwise='otherwise-route'}
    foreach ($exit in $Exits) { $named[$exit] = "$exit-route" }
    $nodes = @(
        @{id='start';kind='start';exits=@{next='schedule'}},
        @{id='schedule';kind='schedule';exits=$named;config=$Config}
    )
    foreach ($target in $named.Values | Sort-Object) { $nodes += @{id=$target;kind='disconnect'} }
    return @{revision='schedule-qa';channel='voice';role='standard';nodes=$nodes}
}

function New-ScheduleCase([string] $Name, [string] $Instant, [string] $Exit) {
    return @{name=$Name;variables=@{instant=$Instant};exit=$Exit}
}

function Assert-ScheduleOutcome($Result, [string] $ExpectedExit, [string] $Scenario) {
    $status = if ($ExpectedExit -eq '') { 'evaluation_error' } elseif ($ExpectedExit -eq 'legacy') { 'runtime_required' } else { 'completed' }
    $trace = @($Result.trace)
    if ($Result.status -cne $status -or $trace.Count -lt 2 -or
        $trace[0].kind -cne 'start' -or $trace[1].kind -cne 'schedule' -or $trace[1].nodeId -cne 'schedule') {
        throw "$Scenario returned status $($Result.status), expected $status, or missed Schedule."
    }
    if ($status -eq 'completed') {
        if ($trace.Count -ne 3 -or $trace[1].exit -cne $ExpectedExit -or
            $trace[2].kind -cne 'disconnect' -or $trace[2].nodeId -cne "$ExpectedExit-route") {
            throw "$Scenario routed through $($trace[1].exit) to $($trace[2].nodeId), expected $ExpectedExit."
        }
    } elseif ($trace.Count -ne 2 -or $trace[1].exit) {
        throw "$Scenario should stop at Schedule with no exit."
    }
}

function Assert-PrivateInputs($Result, [hashtable] $Variables, [string] $Scenario) {
    $json = $Result | ConvertTo-Json -Depth 25 -Compress
    if ($Result.PSObject.Properties.Name -contains 'variables' -or ($Variables.instant -is [string] -and $json.Contains($Variables.instant))) {
        throw "$Scenario leaked an input variable in the result."
    }
}

function Test-Preview([hashtable] $Graph, [hashtable] $Case, [string] $Cookie) {
    $input = @{graph=$Graph;variables=$Case.variables}
    $privateCall = @{url="$workflowBase/v1/workflows/preview";body=$input}
    $adminCall = New-Call "$collection/preview" $input $Cookie
    $responses = Invoke-Calls @($privateCall,$adminCall)
    $private = Expect-Http $responses[0] @(200) "Private Preview: $($Case.name)"
    $admin = Expect-Http $responses[1] @(200) "Admin Preview: $($Case.name)"
    Assert-ScheduleOutcome $private $Case.exit "Private Preview: $($Case.name)"
    Assert-ScheduleOutcome $admin $Case.exit "Admin Preview: $($Case.name)"
    Assert-PrivateInputs $private $Case.variables 'Private Preview'
    Assert-PrivateInputs $admin $Case.variables 'Admin Preview'
    if ($private.digest -cne $admin.digest -or $private.digest -notmatch '^[0-9a-f]{64}$') {
        throw "$($Case.name) returned inconsistent Preview digests."
    }
    return $private.digest
}

function Publish-Fixture([hashtable] $Graph, [string] $Name, [string] $Cookie, [switch] $Invalid) {
    $created = Expect-Http (Invoke-Http $collection @{name="Schedule QA $Name";graph=$Graph} $Cookie) @(201) "Save $Name draft"
    $published = Invoke-Http "$collection/$($created.id)/publish" @{expectedHead=1;expectedActive=0} $Cookie
    if ($Invalid) {
        Expect-Http $published @(422) "Block $Name publication" | Out-Null
        $verified = Expect-Http (Invoke-Http "$collection/$($created.id)" -Cookie $Cookie) @(200) "Verify $Name remains draft"
        if ($verified.active -ne 0) { throw "$Name unexpectedly has a published revision." }
        return
    }
    $verified = Expect-Http $published @(200) "Publish $Name"
    if ($verified.active -ne 1 -or $verified.revision.number -ne 1 -or
        $verified.revision.digest -cne $created.revision.digest -or $verified.revision.digest -notmatch '^[0-9a-f]{64}$') {
        throw "$Name did not publish the exact saved revision."
    }
    return $verified
}

function Test-Published($Published, [hashtable] $Case, [string] $Cookie, [switch] $Replay) {
    $endpoint = "$collection/$($Published.id)/runs"
    $request = @{requestId=[Guid]::NewGuid().ToString();expectedActive=1;variables=$Case.variables}
    $result = Expect-Http (Invoke-Http $endpoint $request $Cookie) @(201) "Published run: $($Case.name)"
    Assert-ScheduleOutcome $result $Case.exit "Published run: $($Case.name)"
    Assert-PrivateInputs $result $Case.variables 'Published run'
    if ($result.revision -ne 1 -or $result.requestId -cne $request.requestId -or
        $result.digest -cne $Published.revision.digest) {
        throw "$($Case.name) did not preserve the published pin and run request identity."
    }
    if ($Replay) {
        $same = Expect-Http (Invoke-Http $endpoint $request $Cookie) @(201) 'Replay exact Schedule run'
        if (($same | ConvertTo-Json -Compress -Depth 12) -cne ($result | ConvertTo-Json -Compress -Depth 12)) {
            throw 'Exact replay changed the original Schedule run.'
        }
        $request.variables = @{instant='2026-11-30T12:34:56.123456789Z'}
        Expect-Http (Invoke-Http $endpoint $request $Cookie) @(409) 'Reject a changed timestamp under the same request ID' | Out-Null
        $listed = Expect-Http (Invoke-Http $endpoint -Cookie $Cookie) @(200) 'Read saved Schedule run'
        Assert-PrivateInputs $listed $Case.variables 'Schedule run history'
        Assert-PrivateInputs $listed $request.variables 'Schedule run history'
        $matching = @($listed.runs | Where-Object requestId -CEQ $request.requestId)
        if ($matching.Count -ne 1 -or $matching[0].digest -cne $result.digest) {
            throw 'Run history did not preserve one exact idempotent result.'
        }
    }
}

function New-Tenant([string] $Suffix) {
    $email = 'schedule-admin@example.invalid'
    $password = 'Schedule!' + [Guid]::NewGuid().ToString('N')
    $slug = "$run-$Suffix"
    $tenant = Expect-Http (Invoke-Http /api/tenants @{slug=$slug;name="Schedule QA $Suffix";email=$email;password=$password;displayName="Schedule QA $Suffix"} -Operator) @(201) 'Provision synthetic tenant'
    $login = Invoke-Http /api/login @{tenant=$slug;email=$email;password=$password}
    Expect-Http $login @(200) 'Sign in tenant administrator' | Out-Null
    if (!$tenant.id -or $login.cookie -notlike '__Host-poutinev2=*') { throw 'Synthetic tenant sign-in did not return a session.' }
    return @{Id=$tenant.id;Slug=$slug;Cookie=$login.cookie}
}


function Test-ScheduleBrowser($Tenant, [string] $WorkflowID, [string] $Digest) {
    $chrome = 'C:/Program Files/Google/Chrome/Application/chrome.exe'
    $leaf = Invoke-Kube -n $namespace get secret platform-tenant-tls -o 'jsonpath={.data.tls\.crt}'
    $driver = Join-Path $scratch 'browser.js'
    $config = @{
        chrome=$chrome;leaf=$leaf;url=$tenantBase;profile=(Join-Path $scratch 'browser-profile')
        cookie=$Tenant.Cookie;workflow=$WorkflowID;digest=$Digest
    }
    @'
const {spawn} = require('node:child_process')
const {X509Certificate, createHash} = require('node:crypto')
const {readFileSync} = require('node:fs')
const {join} = require('node:path')
const {setTimeout: sleep} = require('node:timers/promises')
const input = JSON.parse(readFileSync(0,'utf8'))
const leaf = new X509Certificate(Buffer.from(input.leaf,'base64'))
const pin = createHash('sha256').update(leaf.publicKey.export({format:'der',type:'spki'})).digest('base64')
const chrome = spawn(input.chrome, [
    '--headless=new','--no-first-run','--disable-background-networking','--disable-component-update',
    '--disable-default-apps','--disable-sync','--no-proxy-server',
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1',
    '--remote-debugging-port=0','--remote-debugging-address=127.0.0.1',
    '--ignore-certificate-errors-spki-list='+pin,'--user-data-dir='+input.profile,'about:blank'
], {stdio:'ignore',windowsHide:true})
let socket
async function waitFor(check, message) {
    for (let i=0;i<45;i++) {
        try {
            const result = await check()
            if (result) return result
        } catch {}
        await sleep(150)
    }
    throw new Error(message)
}

async function run() {
    const port = await waitFor(() => Number(readFileSync(join(input.profile,'DevToolsActivePort'),'utf8').split('\n')[0]),'Chrome could not start.')
    const target = await waitFor(async () => {
        const list = await (await fetch('http://127.0.0.1:'+port+'/json/list')).json()
        return list.find(item=>item.type==='page')
    },'Chrome test tab was unavailable.')
    socket = new WebSocket(target.webSocketDebuggerUrl)
    await waitFor(() => socket.readyState===WebSocket.OPEN,'Chrome connection was unavailable.')
    let id=0
    const call = (method,params={}) => new Promise((resolve,reject)=>{
        const next = ++id
        const timer = setTimeout(()=>{socket.removeEventListener('message',receive);reject(new Error('Browser command timed out.'))},3000)
        const receive = event => {
            const reply=JSON.parse(event.data)
            if (reply.id!==next) return
            socket.removeEventListener('message',receive)
            clearTimeout(timer)
            if (reply.error) reject(new Error('Browser command failed.'))
            else resolve(reply.result)
        }
        socket.addEventListener('message',receive)
        socket.send(JSON.stringify({id:next,method,params}))
    })
    const evaluate=async expression=>{
        const reply=await call('Runtime.evaluate',{expression,returnByValue:true})
        if (reply.exceptionDetails) throw new Error('Browser evaluation failed.')
        return reply.result.value
    }
    const [name,value] = input.cookie.split('=')
    await call('Network.setCookie',{name,value,url:input.url,path:'/',secure:true,httpOnly:true,sameSite:'Strict'})
    await call('Page.navigate',{url:input.url})
    await waitFor(()=>evaluate('!!document.querySelector("[data-section=workflows]")'),'Signed-in Workflows navigation was unavailable.')
    await evaluate('document.querySelector("[data-section=workflows]").click()')
    const workflowId=JSON.stringify(input.workflow)
    await waitFor(()=>evaluate('Array.from(document.querySelector("#open-workflow").elements.id.options).some(x=>x.value==='+workflowId+')'),'Synthetic workflow did not appear in its library.')
    await evaluate('(() => {const form=document.querySelector("#open-workflow");form.elements.id.value='+workflowId+';form.requestSubmit()})()')
    await waitFor(()=>evaluate('!!document.querySelector("#workflow-graph").value && !document.querySelector("#workflow-run-form button").disabled'),'The published graph did not become available.')
    await evaluate('Array.from(document.querySelectorAll("summary")).find(x=>x.textContent.includes("Weekly Schedule")).click()')
    if (!await evaluate('Array.from(document.querySelectorAll("details[open]")).some(x=>x.textContent.includes("checkAtVariable") && x.textContent.includes("24:00"))')) {
        throw new Error('The weekly schedule help example was not readable.')
    }
    const variables=JSON.stringify(JSON.stringify({instant:'2026-11-01T06:20:00Z'}))
    await evaluate('document.querySelector("#workflow-variables").value='+variables+';document.querySelector("#workflow-preview").click()')
    await waitFor(()=>evaluate('document.querySelector("#workflow-trace").innerText.includes("open-route")'),'The repeated-hour Schedule preview did not take its open exit.')
    await evaluate('(() => {const form=document.querySelector("#workflow-run-form");form.elements.variables.value='+variables+';form.requestSubmit()})()')
    await waitFor(()=>evaluate('document.querySelector("#workflow-run-result-digest").innerText.includes('+JSON.stringify(input.digest)+') && document.querySelector("#workflow-run-trace").innerText.includes("open-route")'),'The browser run did not show the published digest and open exit.')
    if (!await evaluate('document.querySelector("#workflow-run-form").elements.variables.value.trim()==="{}" && !document.querySelector("#workflow-run-result").innerText.includes("2026-11-01T06:20:00Z")')) {
        throw new Error('The completed browser run exposed the synthetic timestamp.')
    }
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false})
    if (!await evaluate('document.documentElement.scrollWidth<=window.innerWidth+1')) throw new Error('Workflow authoring overflowed at 390 CSS pixels.')
    console.log('Signed-in Chrome displayed Schedule help, repeated-hour preview, pinned run, cleared input and narrow layout.')
    await call('Browser.close').catch(()=>{})
}
run().catch(error=>{console.error(error.message);process.exitCode=1}).finally(()=>{
    if (socket?.readyState===WebSocket.OPEN) socket.close()
    if (chrome.exitCode===null) chrome.kill()
})
'@ | Set-Content -LiteralPath $driver -Encoding ASCII
    $config | ConvertTo-Json -Compress | & $node $driver
    if ($LASTEXITCODE -ne 0) { throw 'Optional weekly Schedule browser check failed.' }
}

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -ne $context -or
    $configuration.clusters[0].cluster.server -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to run weekly Schedule QA outside the V2 local cluster.'
}
$externalBefore = Get-ExternalInventory
$dependenciesBefore = Get-Dependencies
if ($ExpectedDigest) {
    if ($ExpectedDigest -notmatch '^sha256:[0-9a-f]{64}$') { throw 'Supply the Platform digest as sha256 followed by its 64 characters.' }
    foreach ($name in @('platform-tenant','platform-system')) {
        if (($dependenciesBefore -split '\|' | Where-Object { $_ -like "$name=*" }) -notmatch ([Regex]::Escape($ExpectedDigest) + '$')) {
            throw "$name image does not match the expected Schedule release."
        }
    }
}
New-Item -ItemType Directory -Path $scratch | Out-Null
try {
    Initialize-Transport
    $publicCA = Invoke-Kube -n $namespace get secret platform-tls -o 'jsonpath={.data.tls\.crt}'
    [IO.File]::WriteAllBytes($ca,[Convert]::FromBase64String($publicCA))
    $secret = Invoke-Kube -n $namespace get secret platform-operator -o 'jsonpath={.data.token}'
    $operatorToken = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($secret))
    Wait-Health platform-system 28444 -Operator
    Wait-Health platform-tenant 28443
    Wait-PrivateWorkflow
    $admin = New-Tenant schedule
    $cookie = $admin.Cookie

    $utcIntervals = @(
        (New-Interval 1 '09:00' '17:00'),
        (New-Interval 1 '12:00' '16:00'),
        (New-Interval 1 '23:00' '24:00'),
        (New-Interval 7 '23:00' '02:00')
    )
    $utc = New-ScheduleGraph (New-Weekly UTC $utcIntervals)
    $utcCases = @(
        (New-ScheduleCase 'One nanosecond before start' '2026-11-30T08:59:59.999999999Z' 'closed'),
        (New-ScheduleCase 'Exact inclusive start' '2026-11-30T09:00:00Z' 'open'),
        (New-ScheduleCase 'Equivalent explicit offset' '2026-11-30T04:00:00-05:00' 'open'),
        (New-ScheduleCase 'Overlap remains open' '2026-11-30T13:00:00Z' 'open'),
        (New-ScheduleCase 'Exact exclusive end' '2026-11-30T17:00:00Z' 'closed'),
        (New-ScheduleCase 'Sunday rollover tail' '2026-11-30T01:59:59Z' 'open'),
        (New-ScheduleCase 'Sunday rollover exact end' '2026-11-30T02:00:00Z' 'closed'),
        (New-ScheduleCase 'Midnight-end last moment' '2026-11-30T23:59:59Z' 'open'),
        (New-ScheduleCase 'Midnight exact 24:00 end' '2026-12-01T00:00:00Z' 'closed'),
        (New-ScheduleCase 'Invalid offset minute' '2026-11-30T09:00:00+01:60' 'evaluationError'),
        (New-ScheduleCase 'Invalid offset hour' '2026-11-30T09:00:00+24:00' 'evaluationError'),
        (New-ScheduleCase 'Disallowed unknown offset' '2026-11-30T09:00:00-00:00' 'evaluationError'),
        (New-ScheduleCase 'Overlong fractional seconds' '2026-11-30T09:00:00.1234567891Z' 'evaluationError'),
        (New-ScheduleCase 'Impossible date' '2026-11-31T09:00:00Z' 'evaluationError'),
        (New-ScheduleCase 'Missing offset' '2026-11-30T09:00:00' 'evaluationError'),
        @{name='Absent timestamp';variables=@{};exit='evaluationError'},
        @{name='Wrong timestamp type';variables=@{instant=42};exit='evaluationError'}
    )
    $utcPublished = Publish-Fixture $utc 'UTC boundaries' $cookie
    $previousDigest = ''
    foreach ($case in $utcCases) {
        $digest = Test-Preview $utc $case $cookie
        if ($previousDigest -and $previousDigest -cne $digest) { throw 'Preview input affected the graph digest.' }
        $previousDigest = $digest
        Test-Published $utcPublished $case $cookie -Replay:($case.name -eq 'Exact inclusive start')
    }

    $nyIntervals = @(
        (New-Interval 1 '09:00' '09:00'),
        (New-Interval 7 '01:15' '01:30'),
        (New-Interval 7 '02:15' '02:45')
    )
    $ny = New-ScheduleGraph (New-Weekly 'America/New_York' $nyIntervals)
    $nyCases = @(
        (New-ScheduleCase 'Spring transition before skipped hour' '2026-03-08T06:59:59Z' 'closed'),
        (New-ScheduleCase 'Spring transition after skipped hour' '2026-03-08T07:00:00Z' 'closed'),
        (New-ScheduleCase 'Autumn 01:20 daylight time' '2026-11-01T05:20:00Z' 'open'),
        (New-ScheduleCase 'Autumn 01:20 standard time' '2026-11-01T06:20:00Z' 'open'),
        (New-ScheduleCase 'Autumn first exact end' '2026-11-01T05:30:00Z' 'closed'),
        (New-ScheduleCase 'Autumn second exact end' '2026-11-01T06:30:00Z' 'closed'),
        (New-ScheduleCase 'Equal-endpoint before start' '2026-11-30T13:59:59Z' 'closed'),
        (New-ScheduleCase 'Equal-endpoint inclusive start' '2026-11-30T14:00:00Z' 'open'),
        (New-ScheduleCase 'Equal-endpoint before next-day end' '2026-12-01T13:59:59Z' 'open'),
        (New-ScheduleCase 'Equal-endpoint exact next-day end' '2026-12-01T14:00:00Z' 'closed')
    )
    $nyPublished = Publish-Fixture $ny 'New York clock transitions' $cookie
    foreach ($case in $nyCases) {
        Test-Preview $ny $case $cookie | Out-Null
        Test-Published $nyPublished $case $cookie
    }

    $empty = New-ScheduleGraph (New-Weekly UTC @()) @('error')
    $emptyPublished = Publish-Fixture $empty 'Empty and generic error' $cookie
    $fallbackCases = @(
        (New-ScheduleCase 'Empty is closed, no closed edge uses otherwise' '2026-11-30T09:00:00Z' 'otherwise'),
        (New-ScheduleCase 'Generic error follows absent evaluationError' 'invalid-synthetic-instant' 'error')
    )
    foreach ($case in $fallbackCases) {
        Test-Preview $empty $case $cookie | Out-Null
        Test-Published $emptyPublished $case $cookie
    }
    $onlyOtherwise = New-ScheduleGraph (New-Weekly UTC $utcIntervals) @()
    $otherwisePublished = Publish-Fixture $onlyOtherwise 'Open and terminal fallbacks' $cookie
    $otherwiseCases = @(
        (New-ScheduleCase 'Open without edge uses otherwise' '2026-11-30T09:00:00Z' 'otherwise'),
        (New-ScheduleCase 'Missing both technical edges stops' 'invalid-synthetic-instant' '')
    )
    foreach ($case in $otherwiseCases) {
        Test-Preview $onlyOtherwise $case $cookie | Out-Null
        Test-Published $otherwisePublished $case $cookie
    }

    $invalidConfigurations = @(
        @{name='Omitted intervals';config=@{mode='weekly';zone='UTC';checkAtVariable='instant'};exit='evaluationError'},
        @{name='Null intervals';config=(New-Weekly UTC $null);exit='evaluationError'},
        @{name='Wrong ISO day';config=(New-Weekly UTC @((New-Interval 0 '09:00' '17:00')));exit='evaluationError'},
        @{name='Invalid schedule HH:MM';config=(New-Weekly UTC @((New-Interval 1 '9:00' '17:00')));exit='evaluationError'},
        @{name='24:00 invalid as start';config=(New-Weekly UTC @((New-Interval 1 '24:00' '17:00')));exit='evaluationError'},
        @{name='Host configured time zone';config=(New-Weekly Local @());exit='evaluationError'},
        @{name='Legacy shape';config=@{profileId='synthetic-legacy-profile'};exit='legacy'},
        @{name='Unsupported mode';config=@{mode='opaque-runtime-profile'};exit='legacy'}
    )
    foreach ($invalid in $invalidConfigurations) {
        $graph = New-ScheduleGraph $invalid.config
        $case = New-ScheduleCase $invalid.name '2026-11-30T09:00:00Z' $invalid.exit
        Test-Preview $graph $case $cookie | Out-Null
        Publish-Fixture $graph $invalid.name $cookie -Invalid
    }
    Expect-Http (Invoke-Http "$collection/$($nyPublished.id)/runs") @(401) 'Anonymous Schedule history' | Out-Null
    Expect-Http (Invoke-Http "$collection/preview" @{graph=$ny;variables=@{instant='2026-11-01T06:20:00Z'}}) @(401) 'Anonymous tenant Schedule preview' | Out-Null
    if ($Browser) { Test-ScheduleBrowser $admin $nyPublished.id $nyPublished.revision.digest }
    if ((Get-ExternalInventory) -cne $externalBefore -or (Get-Dependencies) -cne $dependenciesBefore) {
        throw 'V1 metadata, default kubeconfig or protected V2 dependencies changed during Schedule verification.'
    }
    Write-Output "Weekly Schedule passed private Workflow Preview, authenticated Admin Preview and pinned published runs, including boundaries, DST, error routing, draft gates, input privacy and exact replay. V1 metadata and V2 dependencies matched. Synthetic fixtures retained in $($admin.Slug)."
} finally {
    foreach ($service in @($tunnels.Keys)) { Stop-Tunnel $service }
    if (Test-Path -LiteralPath $scratch) {
        $directory = Get-Item -LiteralPath $scratch
        if ($directory.FullName -ne (Join-Path (Resolve-Path -LiteralPath $runtime).Path $run) -or
            ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Refusing to remove an unverified Schedule QA directory.'
        }
        Remove-Item -LiteralPath $scratch -Recurse -Force
    }
}
