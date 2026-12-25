[CmdletBinding()]
param([switch] $Browser)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$docker = 'C:/Program Files/Docker/Docker/resources/bin/docker.exe'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$node = (Get-Command node.exe -CommandType Application).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$run = 'ops-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $run
$transport = Join-Path $scratch 'https.js'
$ca = Join-Path $scratch 'ca.pem'
$tunnels = @{}
$tenantBase = 'https://localhost:28443'
$operatorBase = 'https://127.0.0.1:28444'

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=80s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes operations QA failed for $($args[0])." }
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
    foreach ($name in @('postgres','redis','jetstream','workflow','history-relay','history-projector','platform-system')) {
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

function Start-Tunnel([string] $Service, [int] $Port) {
    if ($tunnels[$Service] -and !$tunnels[$Service].HasExited) { return }
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $Port)
    try { $listener.Start() } catch { return } finally { $listener.Stop() }
    $argsList = @('--kubeconfig',('"{0}"' -f $kubeconfig),'--context',$context,'-n',$namespace,
        'port-forward','--address','127.0.0.1',"service/$Service","${Port}:8443")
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
const {request} = require('node:https')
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
        const req = request(url,{ca, method:body?'POST':'GET', headers, rejectUnauthorized:true}, response => {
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
    if ($LASTEXITCODE -ne 0) { throw 'Operations HTTPS harness failed.' }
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

function Assert-UUID([string] $Value) {
    if ($Value -notmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$') { throw 'Expected an exact QA UUID.' }
}

function Get-PlatformTenantPod {
    $items = (Invoke-Kube -n $namespace get pod -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json).items
    $pods = @($items | Where-Object { !$_.metadata.deletionTimestamp })
    if ($pods.Count -ne 1 -or $pods[0].metadata.labels.'projectpoutine.version' -ne 'v2' -or
        $pods[0].metadata.name -notmatch '^platform-tenant-[a-z0-9]+-[a-z0-9]+$' -or !$pods[0].status.containerStatuses[0].ready) {
        throw 'Could not establish one Ready V2 tenant pod.'
    }
    return $pods[0]
}

function Invoke-Database([string] $SQL) {
    $shell = 'export PGPASSWORD=$POSTGRES_PASSWORD; exec psql -XAtq -v ON_ERROR_STOP=1 -h 127.0.0.1 -U $POSTGRES_USER -d $POSTGRES_DB'
    $argsList = @('--kubeconfig',$kubeconfig,'--context',$context,'-n',$namespace,
        'exec','-i','postgres-0','--','sh','-ec',$shell)
    $output = $SQL | & $kubectl @argsList
    if ($LASTEXITCODE -ne 0) { throw 'Operations database verification failed.' }
    return $output
}

function New-OperationsTenant([string] $Suffix) {
    $slug = "$run-$Suffix"
    $email = 'ops-admin@example.invalid'
    $password = 'OpsQa!' + [Guid]::NewGuid().ToString('N')
    $tenant = Expect-Http (Invoke-Http /api/tenants @{slug=$slug;name="Operations QA $Suffix";email=$email;password=$password;displayName="Ops Admin $Suffix"} -Operator) @(201) 'Provision synthetic operations tenant'
    $login = Invoke-Http /api/login @{tenant=$slug;email=$email;password=$password}
    Expect-Http $login @(200) 'Sign in synthetic operations administrator' | Out-Null
    return @{Id=$tenant.id;Slug=$slug;Cookie=$login.cookie}
}

function New-Role($Tenant, [string] $Role, [string] $Suffix) {
    $email = "$Role-$Suffix@example.invalid"
    $password = 'OpsQa!' + [Guid]::NewGuid().ToString('N')
    $name = "Ops QA $Role $Suffix"
    if ($Role -eq 'agent') {
        $user = Expect-Http (Invoke-Http /api/admin/agents @{email=$email;password=$password;displayName=$name} $Tenant.Cookie) @(201) 'Create synthetic Agent'
    } else {
        $user = Expect-Http (Invoke-Http /api/admin/operations/users @{role=$Role;email=$email;password=$password;displayName=$name} $Tenant.Cookie) @(201) "Create synthetic $Role"
    }
    $login = Invoke-Http /api/login @{tenant=$Tenant.Slug;email=$email;password=$password}
    $session = Expect-Http $login @(200) "Sign in synthetic $Role"
    if ($session.role -ne $Role -or !$user.id -or $login.cookie -notlike '__Host-poutinev2=*') {
        throw "Expected a real signed-in $Role fixture."
    }
    return @{Id=$user.id;Cookie=$login.cookie;Name=$name}
}

function New-Queue($Tenant, [string] $Name) {
    return Expect-Http (Invoke-Http /api/admin/queues @{name=$Name} $Tenant.Cookie) @(201) 'Create QA operations queue'
}

function Set-QueueScope($Tenant, $Supervisor, [string[]] $IDs, [int[]] $Status = @(200)) {
    return Expect-Http (Invoke-Http /api/admin/operations/scopes @{supervisorId=$Supervisor.Id;queueIds=@($IDs)} $Tenant.Cookie) $Status 'Replace exact supervisor queue scope'
}

function New-SyntheticWork($Tenant, $Queue, [string] $Suffix) {
    return Expect-Http (Invoke-Http /api/admin/interactions @{queueId=$Queue.id;externalId="$run-$Suffix";subject="Operations synthetic $Suffix"} $Tenant.Cookie) @(201) 'Admit QA routing work'
}

function Assert-SupervisorQueue($Supervisor, $Queue, [int] $Pending = 0, [int] $Offered = 0, [int] $Active = 0, [int] $Wrap = 0) {
    $view = Expect-Http (Invoke-Http /api/supervisor -Cookie $Supervisor.Cookie) @(200) 'Read isolated Supervisor snapshot'
    if ($view.queues.Count -ne 1 -or !$view.asOf -or $view.queues[0].id -ne $Queue.id) {
        throw 'Supervisor snapshot did not exclusively expose its own authorized queue.'
    }
    $data = $view.queues[0]
    if ($data.pending -ne $Pending -or $data.offered -ne $Offered -or $data.active -ne $Active -or $data.wrapUp -ne $Wrap) {
        throw "Unexpected scoped Supervisor stage counts: $($data.pending), $($data.offered), $($data.active), $($data.wrapUp)."
    }
    if (($Pending -gt 0 -and ($null -eq $data.oldestWaitSeconds -or $data.oldestWaitSeconds -lt 0)) -or
        ($Pending -eq 0 -and $null -ne $data.oldestWaitSeconds)) {
        throw 'Oldest pending wait did not use the current authorized queue cohort.'
    }
    foreach ($agent in $view.agents) {
        if ($agent.queueIds.Count -ne 1 -or $agent.queueIds[0] -ne $Queue.id) { throw 'A scoped agent record exposed an ungranted queue.' }
    }
    return $view
}

function Report-URL([DateTimeOffset] $From, [DateTimeOffset] $To) {
    $start = [Uri]::EscapeDataString($From.ToUniversalTime().ToString('o'))
    $finish = [Uri]::EscapeDataString($To.ToUniversalTime().ToString('o'))
    return "/api/reporting?from=$start&to=$finish"
}

function Get-Report($Reporter, [DateTimeOffset] $From, [DateTimeOffset] $To) {
    return Expect-Http (Invoke-Http (Report-URL $From $To) -Cookie $Reporter.Cookie) @(200) 'Read signed-in bounded routing metrics'
}

function Assert-Measure($Measure, [int] $Count, [double] $Seconds, [string] $Name) {
    if ($Measure.measured -ne $Count) { throw "$Name has an incorrect measured denominator." }
    if ($Count -eq 0) {
        if ($null -ne $Measure.averageSeconds) { throw "$Name used zero for an unavailable duration." }
    } elseif ($null -eq $Measure.averageSeconds -or [Math]::Abs([double] $Measure.averageSeconds - $Seconds) -gt 0.002) {
        throw "$Name did not match independent durable event timestamps."
    }
}

function Read-ProjectedTimeline($Tenant, [string] $WorkID, [int] $Count) {
    Assert-UUID $Tenant.Id
    Assert-UUID $WorkID
    $sql = @"
SELECT kind || '|' || to_char(occurred_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')
FROM v2_history.events WHERE tenant_id='$($Tenant.Id)' AND interaction_id='$WorkID' ORDER BY revision;
"@
    for ($attempt=0;$attempt -lt 40;$attempt++) {
        $records = @(Invoke-Database $sql)
        if ($records.Count -eq $Count) {
            $timeline = @{}
            foreach ($line in $records) {
                $fields = $line -split '\|',2
                $timeline[$fields[0]] = [DateTimeOffset] $fields[1]
            }
            return $timeline
        }
        if ($records.Count -gt $Count) { throw 'Unexpected duplicate projected fixture events.' }
        Start-Sleep -Milliseconds 300
    }
    throw 'Expected fixture routing events did not reach historical storage.'
}

function Add-SyntheticMissingDurations($Tenant, $Work) {
    Assert-UUID $Tenant.Id
    Assert-UUID $Work.id
    if ($Tenant.Slug -cne "$run-b" -or $Tenant.Slug -cnotmatch '^ops-qa-[a-f0-9]{12}-b$') {
        throw 'Refusing to insert a partial history fixture outside this generated tenant.'
    }
    $event = [Guid]::NewGuid().ToString()
    $sql = @"
INSERT INTO v2_history.events (tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest,stream_sequence)
SELECT i.tenant_id,'$event',i.id,2,'interaction.completed',clock_timestamp(),sha256(convert_to('$event','UTF8')),1
FROM v2_routing.interactions AS i JOIN v2_identity.tenants AS t ON t.id=i.tenant_id
WHERE i.tenant_id='$($Tenant.Id)' AND i.id='$($Work.id)' AND t.slug='$($Tenant.Slug)'
  AND i.external_id='$run-foreign' AND i.state='pending'
  AND (SELECT count(*)=2 AND count(*) FILTER (WHERE kind='task.received' AND revision=0)=1
          AND count(*) FILTER (WHERE kind='interaction.enqueued' AND revision=1)=1
       FROM v2_history.events e WHERE (e.tenant_id,e.interaction_id)=(i.tenant_id,i.id))
RETURNING event_id;
"@
    if ((Invoke-Database $sql) -cne $event) { throw 'Exact synthetic missing-evidence fixture was not inserted.' }
}

function Test-OperationsBrowser($Supervisor, $Reporter, [DateTimeOffset] $Entered, [DateTimeOffset] $Completed) {
    $chrome = 'C:/Program Files/Google/Chrome/Application/chrome.exe'
    $leaf = Invoke-Kube -n $namespace get secret platform-tenant-tls -o 'jsonpath={.data.tls\.crt}'
    $driver = Join-Path $scratch 'browser.js'
    $config = @{
        chrome=$chrome;leaf=$leaf;url=$tenantBase;profile=(Join-Path $scratch 'browser-profile')
        supervisor=$Supervisor.Cookie;reporter=$Reporter.Cookie
        from=$Entered.UtcDateTime.ToString('yyyy-MM-dd');to=$Completed.UtcDateTime.Date.AddDays(1).ToString('yyyy-MM-dd')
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
    const login = async cookie => {
        const [name,value] = cookie.split('=')
        await call('Network.setCookie',{name,value,url:input.url,path:'/',secure:true,httpOnly:true,sameSite:'Strict'})
        await call('Page.navigate',{url:input.url})
    }
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false})
    await login(input.supervisor)
    await waitFor(()=>evaluate('document.querySelector("#supervisor-queues")?.innerText.includes("Ops QA Beta")'),'Expected scoped Supervisor control and queue row.')
    if (!await evaluate('document.querySelector("#reporting").hidden && !document.querySelector("#navigation [data-section=reporting]") && !document.querySelector("#supervisor-queues").innerText.includes("Ops QA Alpha")')) {
        throw new Error('Supervisor UI showed an ungranted queue or Reporting surface.')
    }
    await login(input.reporter)
    await waitFor(()=>evaluate('!document.querySelector("#reporting")?.hidden'),'Signed-in Reporting role did not render.')
    await waitFor(()=>evaluate('document.querySelector("#report-status")?.innerText==="Report loaded."'),'Initial Reporting request did not complete.')
    await evaluate('(()=>{const f=document.querySelector("#report-form");f.elements.from.value='+JSON.stringify(input.from)+';f.elements.to.value='+JSON.stringify(input.to)+';f.requestSubmit()})()')
    await waitFor(()=>evaluate('document.querySelector("#report-entered")?.innerText==="2" && document.querySelector("#report-completed")?.innerText==="1"'),'Measured fixture Reporting counts were not visible.')
    if (!await evaluate('document.querySelector("#supervisor").hidden && document.documentElement.scrollWidth<=window.innerWidth+1')) {
        throw new Error('Reporting showed the Supervisor view or overflowed at 390 CSS pixels.')
    }
    console.log('Chrome Supervisor queue scope, Reporting metrics and role-specific narrow layout passed.')
    await call('Browser.close').catch(()=>{})
}
run().catch(error=>{console.error(error.message);process.exitCode=1}).finally(()=>{
    if (socket?.readyState===WebSocket.OPEN) socket.close()
    if (chrome.exitCode===null) chrome.kill()
})
'@ | Set-Content -LiteralPath $driver -Encoding ASCII
    $config | ConvertTo-Json -Compress | & $node $driver
    if ($LASTEXITCODE -ne 0) { throw 'Optional Supervisor and Reporting browser check failed.' }
}

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -ne $context -or
    $configuration.clusters[0].cluster.server -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to run operations QA outside the V2 local cluster.'
}
$externalBefore = Get-ExternalInventory
$dependenciesBefore = Get-Dependencies
New-Item -ItemType Directory -Path $scratch | Out-Null
try {
    Initialize-Transport
    $publicCA = Invoke-Kube -n $namespace get secret platform-tls -o 'jsonpath={.data.tls\.crt}'
    [IO.File]::WriteAllBytes($ca,[Convert]::FromBase64String($publicCA))
    $encoded = Invoke-Kube -n $namespace get secret platform-operator -o 'jsonpath={.data.token}'
    $operatorToken = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($encoded))
    Wait-Health platform-system 28444 -Operator
    Wait-Health platform-tenant 28443

    Write-Output "Provisioning isolated operations tenants $run-a and $run-b."
    $a = New-OperationsTenant a
    $b = New-OperationsTenant b
    $q1 = New-Queue $a 'Ops QA Alpha'
    $q2 = New-Queue $a 'Ops QA Beta'
    $qb = New-Queue $b 'Ops QA Foreign'
    $sup1 = New-Role $a supervisor alpha
    $sup2 = New-Role $a supervisor beta
    $supB = New-Role $b supervisor foreign
    $reportA = New-Role $a reporting a
    $reportB = New-Role $b reporting b
    $shared = New-Role $a agent shared
    $agentBeta = New-Role $a agent beta
    foreach ($queue in @($q1,$q2)) {
        Expect-Http (Invoke-Http /api/admin/members @{queueId=$queue.id;agentId=$shared.Id} $a.Cookie) @(200) 'Assign shared agent' | Out-Null
    }
    Expect-Http (Invoke-Http /api/admin/members @{queueId=$q2.id;agentId=$agentBeta.Id} $a.Cookie) @(200) 'Assign Beta-only agent' | Out-Null

    Set-QueueScope $a $sup1 @($q1.id) | Out-Null
    Set-QueueScope $a $sup2 @($q2.id) | Out-Null
    Set-QueueScope $b $supB @($qb.id) | Out-Null
    $directory = Expect-Http (Invoke-Http /api/admin/operations -Cookie $a.Cookie) @(200) 'Tenant Admin operations setup directory'
    if ($directory.scopes.Count -ne 2 -or $directory.queues.Count -ne 2 -or
        @($directory.people | Where-Object role -eq 'reporting').Count -ne 1 -or
        $directory.queues.id -contains $qb.id) {
        throw 'Operations directory exposed another tenant or omitted scoped roles.'
    }
    Set-QueueScope $a $sup1 @($q2.id,$qb.id) @(404) | Out-Null
    Set-QueueScope $b $sup1 @($qb.id) @(404) | Out-Null
    Set-QueueScope $a $reportA @($q1.id) @(404) | Out-Null

    $work1 = New-SyntheticWork $a $q1 'alpha'
    $work2 = New-SyntheticWork $a $q2 'beta'
    $foreignWork = New-SyntheticWork $b $qb 'foreign'
    $alphaPending = Assert-SupervisorQueue $sup1 $q1 1
    $betaPending = Assert-SupervisorQueue $sup2 $q2 1
    $foreignPending = Assert-SupervisorQueue $supB $qb 1
    if ($alphaPending.agents.Count -ne 1 -or $alphaPending.agents[0].id -ne $shared.Id -or
        $betaPending.agents.Count -ne 2 -or $betaPending.agents.id -notcontains $agentBeta.Id -or
        $foreignPending.agents.Count -ne 0) {
        throw 'Disjoint queue grants or deduplicated/filtered shared agent membership failed.'
    }
    $now = [DateTimeOffset]::UtcNow
    $genericReport = Report-URL $now.AddDays(-1) $now.AddDays(1)
    Expect-Http (Invoke-Http /api/supervisor -Cookie $a.Cookie) @(403) 'Admin cannot enter Supervisor API automatically' | Out-Null
    Expect-Http (Invoke-Http /api/supervisor -Cookie $reportA.Cookie) @(403) 'Reporter denied Supervisor API' | Out-Null
    Expect-Http (Invoke-Http $genericReport -Cookie $sup1.Cookie) @(403) 'Supervisor denied Reporting API' | Out-Null
    Expect-Http (Invoke-Http $genericReport -Cookie $shared.Cookie) @(403) 'Agent denied Reporting API' | Out-Null
    Expect-Http (Invoke-Http /api/admin/operations -Cookie $sup1.Cookie) @(403) 'Supervisor denied Admin scope management' | Out-Null
    Expect-Http (Invoke-Http /api/admin/history -Cookie $reportA.Cookie) @(403) 'Reporter denied raw routing chronology' | Out-Null

    Expect-Http (Invoke-Http /api/agent/availability @{available=$true} $shared.Cookie) @(200) 'Make shared Agent available' | Out-Null
    $offer = (Expect-Http (Invoke-Http /api/agent/next @{} $shared.Cookie) @(200) 'Offer oldest authorized fixture').work
    if ($offer.id -ne $work1.id) { throw 'Expected the older Alpha fixture to be offered.' }
    $alphaOffer = Assert-SupervisorQueue $sup1 $q1 0 1
    if (!$alphaOffer.agents[0].available) { throw 'Live supervisor availability is missing.' }
    $active = (Expect-Http (Invoke-Http /api/agent/accept @{id=$offer.id;revision=$offer.revision} $shared.Cookie) @(200) 'Accept measured workload').work
    Assert-SupervisorQueue $sup1 $q1 0 0 1 | Out-Null
    $wrapping = (Expect-Http (Invoke-Http /api/agent/wrap @{id=$active.id;revision=$active.revision} $shared.Cookie) @(200) 'Enter measured wrap-up').work
    Assert-SupervisorQueue $sup1 $q1 0 0 0 1 | Out-Null
    Expect-Http (Invoke-Http /api/agent/complete @{id=$wrapping.id;revision=$wrapping.revision} $shared.Cookie) @(200) 'Complete measured workload' | Out-Null
    Assert-SupervisorQueue $sup1 $q1 | Out-Null

    Set-QueueScope $a $sup1 @() | Out-Null
    $revoked = Expect-Http (Invoke-Http /api/supervisor -Cookie $sup1.Cookie) @(200) 'Same authenticated Supervisor after scope revocation'
    if ($revoked.queues.Count -ne 0 -or $revoked.agents.Count -ne 0) { throw 'Revocation did not remove all scope immediately.' }
    Set-QueueScope $a $sup1 @($q2.id) | Out-Null
    Assert-SupervisorQueue $sup1 $q2 1 | Out-Null
    Write-Output 'Admin scope replacement, disjoint queue/agent grants, live lifecycle counts and immediate revocation passed.'

    $history = Read-ProjectedTimeline $a $work1.id 6
    $historySecond = Read-ProjectedTimeline $a $work2.id 2
    $historyB = Read-ProjectedTimeline $b $foreignWork.id 2
    foreach ($timeline in @($history,$historySecond,$historyB)) {
        if (!$timeline['task.received'] -or !$timeline['interaction.enqueued'] -or $timeline['task.received'] -gt $timeline['interaction.enqueued']) {
            throw 'Missing or out-of-order synthetic intake and queue admission.'
        }
    }
    $received = $history['task.received']
    $entered = $history['interaction.enqueued']
    $accepted = $history['offer.accepted']
    $wrap = $history['interaction.wrap_up']
    $completed = $history['interaction.completed']
    if (!$entered -or !$accepted -or !$wrap -or !$completed -or $accepted -lt $entered -or $wrap -lt $accepted -or $completed -lt $wrap) {
        throw 'Fixture awaits a valid chronological sequence for independent metric checks.'
    }
    $end = $completed.AddSeconds(1)
    if ($received -lt $entered) {
        $intakeOnly = Get-Report $reportA $received $entered
        if ($intakeOnly.entered -ne 0 -or $intakeOnly.completed -ne 0) { throw 'Intake was counted as a routing event.' }
        Assert-Measure $intakeOnly.wait 0 0 'No queue wait before admission'
    }
    $inclusive = Get-Report $reportA $entered $end
    if ($inclusive.entered -ne 2 -or $inclusive.completed -ne 1 -or !$inclusive.asOf -or !$inclusive.latestReceivedAt) {
        throw 'Full period mix or metric freshness did not match exact tenant fixture events.'
    }
    $crossWindow = Get-Report $reportA $completed $end
    if ($crossWindow.entered -ne 0 -or $crossWindow.completed -ne 1) { throw 'Exact inclusive start failed to retain only the cross-window completion.' }
    Assert-Measure $crossWindow.wait 1 (($accepted-$entered).TotalSeconds) 'Queue wait'
    Assert-Measure $crossWindow.handling 1 (($wrap-$accepted).TotalSeconds) 'Handling excluding wrap-up'
    Assert-Measure $crossWindow.wrapUp 1 (($completed-$wrap).TotalSeconds) 'Wrap-up'
    $exclusive = Get-Report $reportA $entered $completed
    if ($exclusive.entered -ne 2 -or $exclusive.completed -ne 0) { throw 'Exact exclusive end incorrectly included the completion.' }
    Assert-Measure $exclusive.wait 0 0 'No completed wait'
    Assert-Measure $exclusive.handling 0 0 'No completed handling'
    Assert-Measure $exclusive.wrapUp 0 0 'No completed wrap-up'
    $bReport = Get-Report $reportB $entered $end
    if ($bReport.entered -ne 1 -or $bReport.completed -ne 0) { throw 'Foreign report included measured Tenant A results.' }
    Expect-Http (Invoke-Http (Report-URL $entered $entered) -Cookie $reportA.Cookie) @(422) 'Reject zero-size report window' | Out-Null
    Expect-Http (Invoke-Http (Report-URL $entered $entered.AddDays(32)) -Cookie $reportA.Cookie) @(422) 'Reject overlong report window' | Out-Null
    Expect-Http (Invoke-Http "$genericReport&tenantId=$($b.Id)" -Cookie $reportA.Cookie) @(422) 'Reject caller-supplied tenant scope' | Out-Null

    Add-SyntheticMissingDurations $b $foreignWork
    $partial = Read-ProjectedTimeline $b $foreignWork.id 3
    $bComplete = $partial['interaction.completed']
    $missing = Get-Report $reportB $bComplete $bComplete.AddSeconds(1)
    if ($missing.entered -ne 0 -or $missing.completed -ne 1) { throw 'Incomplete history did not retain its completion count.' }
    Assert-Measure $missing.wait 0 0 'Missing accept wait'
    Assert-Measure $missing.handling 0 0 'Missing accept/wrap handling'
    Assert-Measure $missing.wrapUp 0 0 'Missing wrap-up'
    Write-Output 'Reporting half-open UTC bounds, cross-window metrics, exact denominators, missing evidence and tenant boundaries passed.'

    if ($Browser) { Test-OperationsBrowser $sup1 $reportA $entered $completed }
    $previousPod = Get-PlatformTenantPod
    Stop-Tunnel platform-tenant
    Invoke-Kube -n $namespace delete pod $previousPod.metadata.name --timeout=65s
    Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=70s
    $presentPod = Get-PlatformTenantPod
    if ($previousPod.metadata.uid -eq $presentPod.metadata.uid -or
        $previousPod.status.containerStatuses[0].imageID -ne $presentPod.status.containerStatuses[0].imageID) {
        throw 'Exact V2 platform pod recreation did not hold its image.'
    }
    Wait-Health platform-tenant 28443
    Assert-SupervisorQueue $sup1 $q2 1 | Out-Null
    $reportAfter = Get-Report $reportA $completed $end
    if ($reportAfter.completed -ne 1 -or $reportAfter.entered -ne 0) { throw 'Routing report did not persist across restart.' }
    Assert-Measure $reportAfter.handling 1 (($wrap-$accepted).TotalSeconds) 'Restart handling'
    if ((Get-ExternalInventory) -ne $externalBefore -or (Get-Dependencies) -ne $dependenciesBefore) {
        throw 'V1 metadata, default kubeconfig, or the protected V2 dependency identities changed.'
    }
    Write-Output "Operations scopes, role sessions and measured history survived restart. V1/data unchanged. Synthetic fixtures retained for $run."
} finally {
    foreach ($service in @($tunnels.Keys)) { Stop-Tunnel $service }
    if (Test-Path -LiteralPath $scratch) {
        $directory = Get-Item -LiteralPath $scratch
        if ($directory.FullName -ne (Join-Path (Resolve-Path -LiteralPath $runtime).Path $run) -or
            ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Refusing to remove an unverified operations QA directory.'
        }
        Remove-Item -LiteralPath $scratch -Recurse -Force
    }
}

