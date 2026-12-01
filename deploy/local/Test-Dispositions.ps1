[CmdletBinding()]
param([switch] $Browser, [switch] $RestartTenant, [string] $ExpectedDigest)

$ErrorActionPreference = 'Stop'
$OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$docker = 'C:/Program Files/Docker/Docker/resources/bin/docker.exe'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$node = (Get-Command node.exe -CommandType Application).Source
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$run = 'disposition-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $run
$transport = Join-Path $scratch 'https.js'
$ca = Join-Path $scratch 'ca.pem'
$tunnels = @{}
$tenantBase = 'https://localhost:28443'
$operatorBase = 'https://127.0.0.1:28444'
$catalogPath = '/api/admin/dispositions'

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
    foreach ($name in @('postgres','redis','jetstream','workflow','voice-switch','history-relay','history-projector','platform-system')) {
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
    if ($LASTEXITCODE -ne 0) { throw 'Disposition QA HTTPS transport failed.' }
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

function New-Tenant([string] $Suffix) {
    $email = 'disposition-admin@example.invalid'
    $password = 'Disposition!' + [Guid]::NewGuid().ToString('N')
    $slug = "$run-$Suffix"
    $tenant = Expect-Http (Invoke-Http /api/tenants @{slug=$slug;name="Disposition QA $Suffix";email=$email;password=$password;displayName="Disposition QA $Suffix"} -Operator) @(201) 'Provision synthetic tenant'
    $login = Invoke-Http /api/login @{tenant=$slug;email=$email;password=$password}
    Expect-Http $login @(200) 'Sign in tenant administrator' | Out-Null
    if (!$tenant.id -or $login.cookie -notlike '__Host-poutinev2=*') { throw 'Synthetic tenant sign-in did not return a session.' }
    return @{Id=$tenant.id;Slug=$slug;Cookie=$login.cookie}
}

function Assert-UUID([string] $Value) {
    if ($Value -notmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$') { throw 'Expected an exact QA UUID.' }
}

function Invoke-Database([string] $SQL) {
    $shell = 'export PGPASSWORD=$POSTGRES_PASSWORD; exec psql -XAtq -v ON_ERROR_STOP=1 -h 127.0.0.1 -U $POSTGRES_USER -d $POSTGRES_DB'
    $argsList = @('--kubeconfig',$kubeconfig,'--context',$context,'-n',$namespace,
        'exec','-i','postgres-0','--','sh','-ec',$shell)
    $output = $SQL | & $kubectl @argsList
    if ($LASTEXITCODE -ne 0) { throw 'Disposition database verification failed.' }
    return $output
}

function New-DispositionAgent($Tenant, [string] $Suffix, [object[]] $Queues) {
    $email = "disposition-agent-$Suffix@example.invalid"
    $password = 'DispositionQa!' + [Guid]::NewGuid().ToString('N')
    $agent = Expect-Http (Invoke-Http /api/admin/agents @{email=$email;password=$password;displayName="Disposition Agent $Suffix"} $Tenant.Cookie) @(201) 'Create disposition QA Agent'
    $login = Invoke-Http /api/login @{tenant=$Tenant.Slug;email=$email;password=$password}
    Expect-Http $login @(200) 'Sign in disposition QA Agent' | Out-Null
    Assert-UUID $agent.id
    foreach ($queue in $Queues) {
        Expect-Http (Invoke-Http /api/admin/members @{queueId=$queue.id;agentId=$agent.id} $Tenant.Cookie) @(200) 'Assign disposition Agent membership' | Out-Null
    }
    return @{Id=$agent.id;Cookie=$login.cookie}
}

function New-DispositionQueue($Tenant, [string] $Suffix) {
    return Expect-Http (Invoke-Http /api/admin/queues @{name="Disposition QA $Suffix"} $Tenant.Cookie) @(201) 'Create disposition QA queue'
}

function New-DispositionWork($Tenant, $Queue, [string] $Suffix) {
    $work = Expect-Http (Invoke-Http /api/admin/interactions @{queueId=$Queue.id;externalId="$run-$Suffix";subject="Disposition QA $Suffix"} $Tenant.Cookie) @(201) 'Admit disposition QA interaction'
    Assert-UUID $work.id
    return $work
}

function Get-V2TenantPod([string] $Digest) {
    $deployment = Invoke-Kube -n $namespace get deployment platform-tenant -o json | ConvertFrom-Json
    $pods = Invoke-Kube -n $namespace get pods -l 'app.kubernetes.io/name=platform-tenant' -o json | ConvertFrom-Json
    $ready = @($pods.items | Where-Object { !$_.metadata.deletionTimestamp -and $_.status.containerStatuses[0].ready })
    if ($deployment.metadata.namespace -cne $namespace -or $deployment.metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $deployment.spec.replicas -ne 1 -or $ready.Count -ne 1 -or
        $ready[0].metadata.labels.'projectpoutine.version' -cne 'v2' -or
        $ready[0].metadata.ownerReferences[0].kind -cne 'ReplicaSet') {
        throw 'Could not verify the single V2 Platform tenant deployment and pod.'
    }
    $pod = $ready[0]
    $owner = Invoke-Kube -n $namespace get replicaSet $pod.metadata.ownerReferences[0].name -o json | ConvertFrom-Json
    if ($owner.metadata.ownerReferences[0].uid -cne $deployment.metadata.uid -or
        ($Digest -and $pod.status.containerStatuses[0].imageID -notmatch ([Regex]::Escape($Digest) + '$'))) {
        throw 'V2 Platform tenant pod ownership or expected image digest did not match.'
    }
    return $pod
}

function Invoke-AgentAction([string] $Action, [hashtable] $Body, $Agent, [int[]] $Codes, [string] $Scenario) {
    return Expect-Http (Invoke-Http "/api/agent/$Action" $Body $Agent.Cookie) $Codes $Scenario
}

function Start-DispositionWork($Tenant, $Queue, $Agent, [string] $Suffix) {
    $created = New-DispositionWork $Tenant $Queue $Suffix
    $offered = (Invoke-AgentAction next @{} $Agent @(200) "Offer $Suffix").work
    if ($offered.id -cne $created.id -or $offered.state -cne 'offered') { throw "$Suffix did not receive the next offer." }
    $active = Invoke-AgentAction accept @{id=$offered.id;revision=$offered.revision} $Agent @(200) "Accept $Suffix"
    if ($active.work.state -cne 'active' -or $active.dispositions) { throw "$Suffix exposed a disposition before wrap-up." }
    return $active.work
}

function Move-ToWrap($Work, $Agent) {
    $snapshot = Invoke-AgentAction wrap @{id=$Work.id;revision=$Work.revision} $Agent @(200) "Wrap $($Work.subject)"
    if ($snapshot.work.id -cne $Work.id -or $snapshot.work.state -cne 'wrap_up') { throw 'Work did not enter wrap-up.' }
    return $snapshot
}

function Get-AdminInteraction($Tenant, [string] $Identifier) {
    $snapshot = Expect-Http (Invoke-Http /api/admin -Cookie $Tenant.Cookie) @(200) 'Read Admin interactions'
    $match = @($snapshot.interactions | Where-Object id -CEQ $Identifier)
    if ($match.Count -ne 1) { throw 'Expected one tenant-visible interaction.' }
    return $match[0]
}

function New-Disposition([string] $Identifier, [string] $Label, $Tenant, [int[]] $Codes = @(201)) {
    return Expect-Http (Invoke-Http $catalogPath @{id=$Identifier;label=$Label} $Tenant.Cookie) $Codes "Create disposition $Identifier"
}

function Assert-CompletionEvent($Tenant, $Agent, $Wrap) {
    foreach ($uuid in @($Tenant.Id,$Agent.Id,$Wrap.id)) { Assert-UUID $uuid }
    $revision = [long] $Wrap.revision + 1
    $sql = @"
BEGIN READ ONLY;
SELECT (SELECT count(*)=1 FROM v2_routing.interactions WHERE tenant_id='$($Tenant.Id)' AND id='$($Wrap.id)' AND state='completed' AND assigned_agent_id='$($Agent.Id)' AND revision=$revision)
   AND (SELECT count(*)=1 FROM v2_routing.outbox WHERE tenant_id='$($Tenant.Id)' AND interaction_id='$($Wrap.id)' AND event_kind='interaction.completed' AND agent_id='$($Agent.Id)' AND revision=$revision)
   AND (SELECT count(*)=5 FROM v2_routing.outbox WHERE tenant_id='$($Tenant.Id)' AND interaction_id='$($Wrap.id)')
   AND (SELECT available AND idle_since IS NOT NULL FROM v2_routing.agent_state WHERE tenant_id='$($Tenant.Id)' AND agent_id='$($Agent.Id)');
ROLLBACK;
"@
    if ((Invoke-Database $sql) -ne 't') { throw 'Completion did not commit exactly one revision and outbox event with released capacity.' }
}

function Assert-ReceiptIsolation($Tenant, $OtherTenant, $Agent, $Wrap, $Legacy, $Uncoded, [string] $Request, [string] $UncodedRequest) {
    foreach ($uuid in @($Tenant.Id,$OtherTenant.Id,$Agent.Id,$Wrap.id,$Legacy.id,$Uncoded.id,$Request,$UncodedRequest)) { Assert-UUID $uuid }
    $revision = [long] $Wrap.revision
    $uncodedRevision = [long] $Uncoded.revision
    $sql = @"
BEGIN READ ONLY;
SELECT count(*)=2 AND bool_and(relrowsecurity AND relforcerowsecurity AND pg_get_userbyid(relowner)<>'v2_routing')
FROM pg_class WHERE oid IN ('v2_routing.dispositions'::regclass,'v2_routing.completion_receipts'::regclass);
SELECT NOT (rolsuper OR rolbypassrls)
    AND NOT has_table_privilege('v2_routing','v2_routing.dispositions','UPDATE,DELETE')
    AND NOT has_table_privilege('v2_routing','v2_routing.completion_receipts','UPDATE,DELETE')
FROM pg_roles WHERE rolname='v2_routing';
SET LOCAL ROLE v2_routing;
SET LOCAL app.current_tenant='$($Tenant.Id)';
SELECT (SELECT count(*)=1 FROM v2_routing.completion_receipts
        WHERE tenant_id='$($Tenant.Id)' AND interaction_id='$($Wrap.id)' AND request_id='$Request'
        AND agent_id='$($Agent.Id)' AND from_revision=$revision AND disposition_id='primary-code' AND disposition_label='Resolved')
    AND (SELECT count(*)=1 FROM v2_routing.completion_receipts
        WHERE tenant_id='$($Tenant.Id)' AND interaction_id='$($Uncoded.id)' AND request_id='$UncodedRequest'
        AND agent_id='$($Agent.Id)' AND from_revision=$uncodedRevision AND disposition_id IS NULL AND disposition_label IS NULL)
    AND NOT EXISTS(SELECT FROM v2_routing.completion_receipts WHERE interaction_id='$($Legacy.id)')
    AND NOT EXISTS(SELECT FROM v2_routing.dispositions WHERE id='foreign-only' OR tenant_id<>'$($Tenant.Id)')
    AND NOT EXISTS(SELECT FROM v2_routing.completion_receipts WHERE tenant_id<>'$($Tenant.Id)');
SET LOCAL app.current_tenant='$($OtherTenant.Id)';
SELECT (SELECT count(*)=1 FROM v2_routing.dispositions WHERE id='foreign-only')
    AND NOT EXISTS(SELECT FROM v2_routing.dispositions WHERE id='primary-code')
    AND NOT EXISTS(SELECT FROM v2_routing.completion_receipts WHERE interaction_id='$($Wrap.id)');
SET LOCAL app.current_tenant='';
SELECT NOT EXISTS(SELECT FROM v2_routing.dispositions) AND NOT EXISTS(SELECT FROM v2_routing.completion_receipts);
ROLLBACK;
"@
    $checks = @(Invoke-Database $sql)
    if ($checks.Count -ne 5 -or @($checks | Where-Object { $_ -cne 't' }).Count) {
        throw 'Disposition schema, immutable receipts or non-owner tenant RLS did not match the expected evidence.'
    }
}

function Test-DispositionBrowser($Tenant, $Agent, $Wrap) {
    $chrome = 'C:/Program Files/Google/Chrome/Application/chrome.exe'
    $leaf = Invoke-Kube -n $namespace get secret platform-tenant-tls -o 'jsonpath={.data.tls\.crt}'
    $driver = Join-Path $scratch 'browser.js'
    $config = @{
        chrome=$chrome;leaf=$leaf;url=$tenantBase;profile=(Join-Path $scratch 'browser-profile')
        admin=$Tenant.Cookie;agent=$Agent.Cookie;subject=$Wrap.subject
        disposition='ui-resolved';label='Reviewed <exercise>'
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
    const signIn=async cookie=>{
        const [name,value] = cookie.split('=')
        await call('Network.setCookie',{name,value,url:input.url,path:'/',secure:true,httpOnly:true,sameSite:'Strict'})
        await call('Page.navigate',{url:input.url})
    }
    const quotedLabel=JSON.stringify(input.label)
    const quotedCode=JSON.stringify(input.disposition)
    const quotedWork=JSON.stringify(input.subject)
    await signIn(input.admin)
    await waitFor(()=>evaluate('Array.from(document.querySelectorAll("button")).some(x=>x.textContent.trim()==="Dispositions" && x.getClientRects().length)'),'Signed-in Admin disposition navigation was unavailable.')
    await evaluate('Array.from(document.querySelectorAll("button")).find(x=>x.textContent.trim()==="Dispositions" && x.getClientRects().length).click()')
    await waitFor(()=>evaluate('document.querySelector("#disposition-rows").innerText.includes("primary-code") && !document.querySelector("#admin-refresh").disabled'),'The initial Admin catalog did not finish loading.')
    await evaluate('(() => {const form=document.querySelector("#disposition-form");form.elements.id.value='+quotedCode+';form.elements.label.value='+quotedLabel+';form.requestSubmit()})()')
    await waitFor(()=>evaluate('document.querySelector("#disposition-rows").innerText.includes('+quotedLabel+')'),'Admin did not see the browser-created disposition.')
    if (await evaluate('!!document.querySelector("#disposition-rows exercise")')) throw new Error('Disposition label rendered as HTML.')

    await signIn(input.agent)
    await waitFor(()=>evaluate('Array.from(document.querySelector("#work-disposition").options).some(x=>x.value==='+quotedCode+') && !document.querySelector("#work-disposition-field").hidden && !document.querySelector("#work-actions [data-action=complete]").disabled'),'Agent wrap-up picker did not include the active disposition.')
    if (!await evaluate('document.querySelector("#work-disposition").options[0].value==="" && document.querySelector("#work-disposition").options[0].textContent.trim()==="No disposition"')) {
        throw new Error('Agent picker lacks the optional no-disposition default.')
    }
    await evaluate(`(() => {
        window.qaCompletionCalls = [];
        const original = window.fetch.bind(window);
        window.fetch = async (path, options) => {
            if (new URL(path, location.href).pathname !== "/api/agent/complete") return original(path, options);
            const result = await original(path, options);
            window.qaCompletionCalls.push({body:options.body,status:result.status});
            if (window.qaCompletionCalls.length === 1 && result.ok) throw new TypeError("QA lost reply after committed response");
            return result;
        };
    })()`)
    await evaluate('document.querySelector("#work-disposition").value='+quotedCode+';document.querySelector("#work-actions [data-action=complete]").click()')
    await waitFor(()=>evaluate('window.qaCompletionCalls?.[0]?.status===200 && !document.querySelector("#work-completion-pending").hidden && !document.querySelector("#work-completion-retry").disabled'),'A committed completion with lost reply did not expose the explicit retry.')
    await evaluate('document.querySelector("#work-completion-retry").click()')
    await waitFor(()=>evaluate('window.qaCompletionCalls?.[1]?.status===200 && document.querySelector("#work-completion-pending").hidden'),'Completion retry did not reconcile the original committed request.')
    if (!await evaluate('window.qaCompletionCalls.length===2 && window.qaCompletionCalls[0].body===window.qaCompletionCalls[1].body && typeof JSON.parse(window.qaCompletionCalls[0].body).requestId==="string" && JSON.parse(window.qaCompletionCalls[0].body).dispositionId==='+quotedCode)) {
        throw new Error('Browser retry changed its request identity, revision or selected disposition.')
    }
    if (await evaluate('Array.from(document.querySelectorAll("button")).some(x=>x.textContent.trim()==="Dispositions" && x.getClientRects().length)')) throw new Error('Agent can see the Admin catalog link.')

    await signIn(input.admin)
    await waitFor(()=>evaluate('!!document.querySelector("[data-section=interactions]") && document.querySelector("[data-section=interactions]").getClientRects().length'),'Admin interaction navigation was unavailable.')
    await evaluate('document.querySelector("[data-section=interactions]").click()')
    await waitFor(()=>evaluate('Array.from(document.querySelectorAll("#interaction-rows tr")).some(x=>x.textContent.includes('+quotedWork+') && x.textContent.includes('+quotedLabel+'))'),'Admin did not see the saved completion disposition.')
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false})
    if (!await evaluate('document.documentElement.scrollWidth<=window.innerWidth+1')) throw new Error('Disposition workspace overflowed at 390 CSS pixels.')
    console.log('Chrome Admin catalog and interaction history, optional Agent picker, and exact retry after a committed lost reply passed.')
    await call('Browser.close').catch(()=>{})
}
run().catch(error=>{console.error(error.message);process.exitCode=1}).finally(()=>{
    if (socket?.readyState===WebSocket.OPEN) socket.close()
    if (chrome.exitCode===null) chrome.kill()
})
'@ | Set-Content -LiteralPath $driver -Encoding ASCII
    $config | ConvertTo-Json -Compress | & $node $driver
    if ($LASTEXITCODE -ne 0) { throw 'Optional disposition browser check failed.' }
}

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -cne $context -or
    $configuration.clusters[0].cluster.server -cne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -cne 'v2') {
    throw 'Refusing to run disposition QA outside the V2 local cluster.'
}
if (($ExpectedDigest -and $ExpectedDigest -notmatch '^sha256:[0-9a-f]{64}$') -or ($RestartTenant -and !$ExpectedDigest)) {
    throw 'Provide an exact V2 Platform digest for release verification and any requested restart.'
}
$originalPod = Get-V2TenantPod $ExpectedDigest
$externalBefore = Get-ExternalInventory
$dependenciesBefore = Get-Dependencies
New-Item -ItemType Directory -Path $scratch | Out-Null
try {
    Initialize-Transport
    $publicCA = Invoke-Kube -n $namespace get secret platform-tls -o 'jsonpath={.data.tls\.crt}'
    [IO.File]::WriteAllBytes($ca,[Convert]::FromBase64String($publicCA))
    $secret = Invoke-Kube -n $namespace get secret platform-operator -o 'jsonpath={.data.token}'
    $operatorToken = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($secret))
    Wait-Health platform-system 28444 -Operator
    Wait-Health platform-tenant 28443

    $a = New-Tenant a
    $b = New-Tenant b
    $queue = New-DispositionQueue $a routed
    $agent = New-DispositionAgent $a assigned @($queue)
    $other = New-DispositionAgent $a unassigned @()
    $foreign = New-DispositionAgent $b foreign @()
    Expect-Http (Invoke-Http $catalogPath) @(401) 'Anonymous catalog denied' | Out-Null
    Expect-Http (Invoke-Http $catalogPath -Cookie $agent.Cookie) @(403) 'Agent catalog denied' | Out-Null
    Expect-Http (Invoke-Http $catalogPath @{id='forbidden';label='Forbidden'} $agent.Cookie) @(403) 'Agent catalog mutation denied' | Out-Null
    $initial = Expect-Http (Invoke-Http $catalogPath -Cookie $a.Cookie) @(200) 'Read initially empty catalog'
    if ($initial.dispositions.Count -ne 0) { throw 'New tenant inherited disposition codes.' }
    $primary = New-Disposition 'primary-code' '  Resolved  ' $a
    if ($primary.id -cne 'primary-code' -or $primary.label -cne 'Resolved') { throw 'Disposition create did not preserve the ID and trim the label.' }
    New-Disposition 'other-code' 'Reviewed' $a | Out-Null
    New-Disposition 'foreign-only' 'Resolved' $b | Out-Null
    New-Disposition 'primary-code' 'Different label' $a @(409) | Out-Null
    New-Disposition 'another-unique-id' '  rEsOlVeD ' $a @(409) | Out-Null
    New-Disposition 'DgRp-reserved' 'Reserved' $a @(422) | Out-Null
    New-Disposition ' leading-space' 'Whitespace code' $a @(422) | Out-Null
    New-Disposition 'must-not-exist' ('L' * 101) $a @(422) | Out-Null
    New-Disposition 'blank-label' '    ' $a @(422) | Out-Null
    New-Disposition 'unicode-code' ([string] [char] 0x00C9 + 'change') $a | Out-Null
    New-Disposition 'case-folded-code' ([string] [char] 0x00E9 + 'change') $a @(409) | Out-Null
    $listed = Expect-Http (Invoke-Http $catalogPath -Cookie $a.Cookie) @(200) 'Read the isolated active catalog'
    if ($listed.dispositions.Count -ne 3 -or $listed.dispositions.id -contains 'foreign-only') { throw 'Catalog did not preserve the expected tenant options.' }
    Invoke-AgentAction availability @{available=$true} $agent @(200) 'Agent activates availability' | Out-Null
    $active = Start-DispositionWork $a $queue $agent first
    $request = [Guid]::NewGuid().ToString()
    Invoke-AgentAction complete @{id=$active.id;revision=$active.revision;requestId=$request;dispositionId='primary-code'} $agent @(409) 'Reject disposition before wrap-up' | Out-Null
    $snapshot = Move-ToWrap $active $agent
    $first = $snapshot.work
    $fresh = Expect-Http (Invoke-Http /api/agent -Cookie $agent.Cookie) @(200) 'Read own current wrap-up'
    if ($snapshot.dispositions.Count -ne 3 -or
        ($fresh.dispositions.id -join '|') -cne ($listed.dispositions.id -join '|') -or
        ($fresh.dispositions.label -join '|') -cne ($listed.dispositions.label -join '|')) {
        throw 'The Agent picker did not use the Admin tenant catalog in wrap-up.'
    }
    $body = @{id=$first.id;revision=$first.revision;requestId=$request;dispositionId='primary-code'}
    Invoke-AgentAction complete $body $other @(404) 'Non-owner denied during wrap-up' | Out-Null
    Invoke-AgentAction complete $body $foreign @(404) 'Other tenant Agent denied direct completion' | Out-Null
    Expect-Http (Invoke-Http /api/agent/complete $body $a.Cookie) @(403) 'Admin cannot complete Agent work' | Out-Null
    $withoutUUID = @{id=$first.id;revision=$first.revision;dispositionId='primary-code'}
    Invoke-AgentAction complete $withoutUUID $agent @(422) 'Selection requires request UUID' | Out-Null
    $stale = $body.Clone()
    $stale.revision--
    Invoke-AgentAction complete $stale $agent @(409) 'Reject stale wrap-up revision' | Out-Null
    $outside = $body.Clone()
    $outside.dispositionId = 'foreign-only'
    Invoke-AgentAction complete $outside $agent @(409) 'Reject catalog ID from another tenant' | Out-Null
    $outside.dispositionId = 'unknown-code'
    Invoke-AgentAction complete $outside $agent @(409) 'Reject unknown catalog ID' | Out-Null
    $stillWrapping = Expect-Http (Invoke-Http /api/agent -Cookie $agent.Cookie) @(200) 'Verify rejected mutations left wrap-up active'
    if ($stillWrapping.work.id -cne $first.id -or $stillWrapping.work.revision -ne $first.revision) { throw 'A rejected completion changed wrap-up.' }
    $replies = Invoke-Calls @((New-Call /api/agent/complete $body $agent.Cookie),(New-Call /api/agent/complete $body $agent.Cookie))
    foreach ($reply in $replies) {
        $done = Expect-Http $reply @(200) 'Concurrent exact completion'
        if ($done.work -or $done.dispositions -or !$done.available) { throw 'Completion did not release the work and hide the picker.' }
    }
    Invoke-AgentAction complete $body $other @(404) 'Non-owner denied after completion' | Out-Null
    $changed = $body.Clone()
    $changed.dispositionId = 'other-code'
    Invoke-AgentAction complete $changed $agent @(409) 'Conflicting replay changes selection' | Out-Null
    $changed = $body.Clone()
    $changed.Remove('dispositionId')
    Invoke-AgentAction complete $changed $agent @(409) 'Conflicting replay removes selection' | Out-Null
    $recorded = Get-AdminInteraction $a $first.id
    if ($recorded.disposition.id -cne 'primary-code' -or $recorded.disposition.label -cne 'Resolved' -or $recorded.state -cne 'completed') {
        throw 'Admin could not read the immutable completion label and identifier.'
    }
    $otherView = Expect-Http (Invoke-Http /api/admin -Cookie $b.Cookie) @(200) 'Read foreign Admin snapshot'
    if ($otherView.interactions.id -contains $first.id) { throw 'Foreign Admin could see the completed item.' }
    Assert-CompletionEvent $a $agent $first

    $legacy = (Move-ToWrap (Start-DispositionWork $a $queue $agent legacy) $agent).work
    $previous = Invoke-AgentAction complete $body $agent @(200) 'Exact old receipt returns current snapshot without changes'
    if ($previous.work.id -cne $legacy.id -or $previous.work.revision -ne $legacy.revision) { throw 'Replay did not return the currently assigned snapshot.' }
    $reuse = @{id=$legacy.id;revision=$legacy.revision;requestId=$request;dispositionId='primary-code'}
    Invoke-AgentAction complete $reuse $agent @(409) 'Cannot reuse a completion request ID for different work' | Out-Null
    $legacyBody = @{id=$legacy.id;revision=$legacy.revision}
    Invoke-AgentAction complete $legacyBody $agent @(200) 'Legacy no-key no-code completes once' | Out-Null
    Invoke-AgentAction complete $legacyBody $agent @(409) 'Legacy replay retains stale-conflict behavior' | Out-Null
    if ((Get-AdminInteraction $a $legacy.id).disposition) { throw 'Legacy handler recorded a disposition unexpectedly.' }
    Assert-CompletionEvent $a $agent $legacy

    $uncoded = (Move-ToWrap (Start-DispositionWork $a $queue $agent uncoded) $agent).work
    $uncodedID = [Guid]::NewGuid().ToString()
    $uncodedBody = @{id=$uncoded.id;revision=$uncoded.revision;requestId=$uncodedID}
    Invoke-AgentAction complete $uncodedBody $agent @(200) 'Optional no-code keyed completion' | Out-Null
    Invoke-AgentAction complete $uncodedBody $agent @(200) 'Replay optional no-code keyed completion' | Out-Null
    if ((Get-AdminInteraction $a $uncoded.id).disposition) { throw 'The optional no-code completion reported a disposition unexpectedly.' }
    Assert-CompletionEvent $a $agent $uncoded
    Assert-ReceiptIsolation $a $b $agent $first $legacy $uncoded $request $uncodedID
    Write-Output 'Disposition API, exact and conflicting replay, one outbox event per completion, released capacity, and non-owner database RLS passed.'

    if ($Browser) {
        $ui = (Move-ToWrap (Start-DispositionWork $a $queue $agent browser) $agent).work
        Test-DispositionBrowser $a $agent $ui
        Assert-CompletionEvent $a $agent $ui
    }

    $catalog = Expect-Http (Invoke-Http $catalogPath -Cookie $a.Cookie) @(200) 'Read catalog before cap test'
    $remaining = 100 - $catalog.dispositions.Count
    for ($index = 0; $index -lt $remaining - 1; $index += 8) {
        $calls = @()
        for ($offset = 0; $offset -lt 8 -and ($index+$offset) -lt $remaining-1; $offset++) {
            $number = $index+$offset
            $calls += New-Call $catalogPath @{id="capacity-$number";label=("Capacity {0:000}" -f $number)} $a.Cookie
        }
        foreach ($reply in (Invoke-Calls $calls)) { Expect-Http $reply @(201) 'Create bounded QA catalog fixture' | Out-Null }
    }
    $capRace = Invoke-Calls @(
        (New-Call $catalogPath @{id='cap-first';label='Cap first'} $a.Cookie),
        (New-Call $catalogPath @{id='cap-second';label='Cap second'} $a.Cookie)
    )
    if (($capRace.status | Sort-Object) -join ',' -ne '201,429') { throw 'Concurrent writes did not enforce the exact catalog capacity.' }
    New-Disposition 'overflow' 'Capacity overflow' $a @(429) | Out-Null
    New-Disposition 'other-capacity' 'Other tenant remains below capacity' $b | Out-Null
    if ((Expect-Http (Invoke-Http $catalogPath -Cookie $a.Cookie) @(200) 'Read full catalog').dispositions.Count -ne 100) {
        throw 'Exact tenant catalog capacity did not remain at 100.'
    }

    if ($RestartTenant) {
        $currentPod = Get-V2TenantPod $ExpectedDigest
        if ($currentPod.metadata.uid -cne $originalPod.metadata.uid) { throw 'The expected original V2 tenant pod changed before the authorized restart.' }
        Stop-Tunnel platform-tenant
        Invoke-Kube -n $namespace rollout restart deployment/platform-tenant | Out-Null
        Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=85s | Out-Null
        $replacement = Get-V2TenantPod $ExpectedDigest
        if ($replacement.metadata.uid -ceq $originalPod.metadata.uid -or
            $replacement.status.containerStatuses[0].imageID -cne $originalPod.status.containerStatuses[0].imageID) {
            throw 'The authorized tenant restart did not yield a new pod on the same image.'
        }
        Wait-Health platform-tenant 28443
        $durable = Get-AdminInteraction $a $first.id
        if ($durable.disposition.id -cne $recorded.disposition.id -or $durable.disposition.label -cne $recorded.disposition.label) {
            throw 'Recorded disposition did not survive Platform tenant recreation.'
        }
        Invoke-AgentAction complete $body $agent @(200) 'Exact keyed completion survives tenant recreation' | Out-Null
        Invoke-AgentAction complete $uncodedBody $agent @(200) 'Exact uncoded receipt survives tenant recreation' | Out-Null
        Invoke-AgentAction complete $legacyBody $agent @(409) 'Legacy stale conflict survives tenant recreation' | Out-Null
        Assert-CompletionEvent $a $agent $first
        Assert-ReceiptIsolation $a $b $agent $first $legacy $uncoded $request $uncodedID
        Write-Output 'V2 tenant pod recreated on the same digest. Catalog attribution, completion receipts and replay remained durable.'
    }
    if ((Get-ExternalInventory) -cne $externalBefore -or (Get-Dependencies) -cne $dependenciesBefore) {
        throw 'V1 metadata, default kubeconfig or protected V2 dependencies changed during disposition verification.'
    }
    Write-Output "Disposition QA passed. Catalog cap and protected inventory matched. Synthetic fixture tenants retained in $($a.Slug) and $($b.Slug)."
} finally {
    foreach ($service in @($tunnels.Keys)) { Stop-Tunnel $service }
    if (Test-Path -LiteralPath $scratch) {
        $directory = Get-Item -LiteralPath $scratch
        if ($directory.FullName -ne (Join-Path (Resolve-Path -LiteralPath $runtime).Path $run) -or
            ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Refusing to remove an unverified disposition QA directory.'
        }
        Remove-Item -LiteralPath $scratch -Recurse -Force
    }
}
