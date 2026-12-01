[CmdletBinding()]
param(
    [switch] $Browser,
    [switch] $RestartTenant,
    [string] $ExpectedDigest,
    [string] $ExpectedOriginalPodUID
)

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
$run = 'group-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $run
$transport = Join-Path $scratch 'https.js'
$ca = Join-Path $scratch 'ca.pem'
$tunnels = @{}
$tenantBase = 'https://localhost:28443'
$operatorBase = 'https://127.0.0.1:28444'
$catalogPath = '/api/admin/dispositions'
$groupPath = "/api/admin/disposition-groups"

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
    if ($LASTEXITCODE -ne 0) { throw 'Disposition Groups QA HTTPS transport failed.' }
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
    $email = 'group-admin@example.invalid'
    $password = 'Groups!' + [Guid]::NewGuid().ToString('N')
    $slug = "$run-$Suffix"
    $tenant = Expect-Http (Invoke-Http /api/tenants @{slug=$slug;name="Disposition Groups QA $Suffix";email=$email;password=$password;displayName="Disposition Groups QA $Suffix"} -Operator) @(201) 'Provision synthetic tenant'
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
    return Expect-Http (Invoke-Http /api/admin/queues @{name="Disposition Groups QA $Suffix"} $Tenant.Cookie) @(201) 'Create disposition QA queue'
}

function New-DispositionWork($Tenant, $Queue, [string] $Suffix) {
    $work = Expect-Http (Invoke-Http /api/admin/interactions @{queueId=$Queue.id;externalId="$run-$Suffix";subject="Disposition Groups QA $Suffix"} $Tenant.Cookie) @(201) 'Admit disposition QA interaction'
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

function New-Group($Tenant, [string] $Name, [object[]] $Members, [int[]] $Codes = @(201)) {
    return Expect-Http (Invoke-Http $groupPath @{name=$Name;memberIds=$Members} $Tenant.Cookie) $Codes "Create group $Name"
}

function Get-QueueGroupPath($Queue) {
    Assert-UUID $Queue.id
    return "/api/admin/queues/$($Queue.id)/disposition-groups"
}

function Get-QueueGroups($Tenant, $Queue) {
    return Expect-Http (Invoke-Http (Get-QueueGroupPath $Queue) -Cookie $Tenant.Cookie) @(200) 'Read assigned queue disposition groups'
}

function Set-QueueGroups($Tenant, $Queue, [object[]] $Expected, [object[]] $New, [int[]] $Codes = @(200)) {
    return Expect-Http (Invoke-Http (Get-QueueGroupPath $Queue) @{expectedGroupIds=$Expected;groupIds=$New} $Tenant.Cookie) $Codes 'Replace queue disposition groups'
}

function Assert-GroupIDs([object[]] $Actual, [object[]] $Expected, [string] $Scenario) {
    $actualSet = @($Actual | Sort-Object) -join '|'
    $expectedSet = @($Expected | Sort-Object) -join '|'
    if ($actualSet -cne $expectedSet) { throw "$Scenario expected [$expectedSet], received [$actualSet]." }
}

function Assert-AgentOptions($Agent, [object[]] $Codes) {
    $snapshot = Expect-Http (Invoke-Http /api/agent -Cookie $Agent.Cookie) @(200) 'Read permitted wrap-up options'
    if ($snapshot.work.state -cne 'wrap_up') { throw 'Synthetic interaction was not in wrap-up.' }
    Assert-GroupIDs $snapshot.dispositions.id $Codes 'Agent wrap-up union'
}

function Assert-AssignedIsolation($Tenant, $OtherTenant, $Queue, $Group, $ForeignQueue, $ForeignGroup) {
    foreach ($id in @($Tenant.Id,$OtherTenant.Id,$Queue.id,$ForeignQueue.id)) { Assert-UUID $id }
    if ($Group.id -cnotmatch '^dgrp-[0-9a-f]{32}$' -or $ForeignGroup.id -cnotmatch '^dgrp-[0-9a-f]{32}$') {
        throw 'Generated group ID did not match its reserved grammar.'
    }
    $sql = @"
BEGIN READ ONLY;
SELECT count(*)=3 AND bool_and(relrowsecurity AND relforcerowsecurity AND pg_get_userbyid(relowner)<>'v2_routing')
FROM pg_class WHERE oid IN ('v2_routing.disposition_groups'::regclass,'v2_routing.disposition_group_members'::regclass,'v2_routing.queue_disposition_groups'::regclass);
SELECT NOT (rolsuper OR rolbypassrls)
    AND NOT has_table_privilege('v2_routing','v2_routing.disposition_groups','UPDATE,DELETE')
    AND NOT has_table_privilege('v2_routing','v2_routing.disposition_group_members','UPDATE,DELETE')
FROM pg_roles WHERE rolname='v2_routing';
SET LOCAL ROLE v2_routing;
SET LOCAL app.current_tenant='$($Tenant.Id)';
SELECT (SELECT count(*)=1 FROM v2_routing.queue_disposition_groups WHERE queue_id='$($Queue.id)' AND group_id='$($Group.id)')
   AND (SELECT array_agg(disposition_id ORDER BY disposition_id)=ARRAY['code-c','code-d'] FROM v2_routing.disposition_group_members WHERE group_id='$($Group.id)')
   AND NOT EXISTS(SELECT FROM v2_routing.disposition_groups WHERE id='$($ForeignGroup.id)')
   AND NOT EXISTS(SELECT FROM v2_routing.queue_disposition_groups WHERE queue_id='$($ForeignQueue.id)');
SET LOCAL app.current_tenant='$($OtherTenant.Id)';
SELECT (SELECT count(*)=1 FROM v2_routing.queue_disposition_groups WHERE queue_id='$($ForeignQueue.id)' AND group_id='$($ForeignGroup.id)')
   AND NOT EXISTS(SELECT FROM v2_routing.disposition_group_members WHERE group_id='$($Group.id)')
   AND NOT EXISTS(SELECT FROM v2_routing.queue_disposition_groups WHERE queue_id='$($Queue.id)');
SET LOCAL app.current_tenant='';
SELECT NOT EXISTS(SELECT FROM v2_routing.disposition_groups)
   AND NOT EXISTS(SELECT FROM v2_routing.disposition_group_members)
   AND NOT EXISTS(SELECT FROM v2_routing.queue_disposition_groups);
ROLLBACK;
"@
    $checks = @(Invoke-Database $sql)
    if ($checks.Count -ne 5 -or @($checks | Where-Object { $_ -cne 't' }).Count) {
        throw 'Disposition group ownership, immutable member grants or queue assignment RLS did not match expected evidence.'
    }
}

function Test-GroupBrowser($Tenant, $Agent, $Wrap, $Queue, $OriginalGroup, $ReplacementGroup) {
    $chrome = 'C:/Program Files/Google/Chrome/Application/chrome.exe'
    $leaf = Invoke-Kube -n $namespace get secret platform-tenant-tls -o 'jsonpath={.data.tls\.crt}'
    $driver = Join-Path $scratch 'browser.js'
    $config = @{
        chrome=$chrome;leaf=$leaf;ca=$ca;url=$tenantBase;profile=(Join-Path $scratch 'browser-profile')
        admin=$Tenant.Cookie;agent=$Agent.Cookie;subject=$Wrap.subject;queue=$Queue.id
        original=$OriginalGroup.id;replacement=$ReplacementGroup.id;disposition='code-a'
    }
    @'
const {spawn} = require('node:child_process')
const {X509Certificate, createHash} = require('node:crypto')
const {request} = require('node:https')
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
    const quotedCode=JSON.stringify(input.disposition)
    const quotedWork=JSON.stringify(input.subject)
    const quotedQueue=JSON.stringify(input.queue)
    const quotedOriginal=JSON.stringify(input.original)
    const quotedReplacement=JSON.stringify(input.replacement)
    const groupName='Browser group <example>'
    await signIn(input.admin)
    await waitFor(()=>evaluate('Array.from(document.querySelectorAll("button")).some(x=>x.textContent.trim()==="Dispositions" && x.getClientRects().length)'),'Signed-in Admin disposition navigation was unavailable.')
    await evaluate('Array.from(document.querySelectorAll("button")).find(x=>x.textContent.trim()==="Dispositions" && x.getClientRects().length).click()')
    await waitFor(()=>evaluate('!!document.querySelector("#disposition-group-form [name=memberId][value=code-c]") && !document.querySelector("#admin-refresh").disabled'),'The initial Admin group catalog did not finish loading.')
    await evaluate('(() => {const form=document.querySelector("#disposition-group-form");form.elements.name.value='+JSON.stringify(groupName)+';form.querySelector("[name=memberId][value=code-c]").click();form.requestSubmit()})()')
    await waitFor(()=>evaluate('document.querySelector("#disposition-group-rows").innerText.includes('+JSON.stringify(groupName)+')'),'Admin did not see the browser-created group.')
    if (await evaluate('!!document.querySelector("#disposition-group-rows example")')) throw new Error('Group name rendered as HTML.')
    await evaluate('(() => {const queue=document.querySelector("#disposition-queue-form select[name=queueId]");queue.value='+quotedQueue+';queue.dispatchEvent(new Event("change",{bubbles:true}))})()')
    const originalChecked='Array.from(document.querySelectorAll("#disposition-queue-form [name=groupId]")).some(x=>x.value==='+quotedOriginal+' && x.checked)'
    await waitFor(()=>evaluate(originalChecked),'The Admin queue editor did not load its current assignment.')
    await evaluate('(() => {const form=document.querySelector("#disposition-queue-form");Array.from(form.querySelectorAll("[name=groupId]")).find(x=>x.value==='+quotedReplacement+').click();form.requestSubmit()})()')
    const status='document.querySelector("#disposition-queue-status").innerText'
    await waitFor(()=>evaluate('!document.querySelector("#disposition-queue-form button[type=submit]").disabled && /sav|updat/i.test('+status+')'),'Admin did not receive confirmation of the replacement.')

    await signIn(input.agent)
    await waitFor(()=>evaluate('Array.from(document.querySelector("#work-disposition").options).some(x=>x.value==='+quotedCode+') && !document.querySelector("#work-disposition-field").hidden && !document.querySelector("#work-actions [data-action=complete]").disabled'),'Agent wrap-up picker did not include the active disposition.')
    await evaluate('(() => {const picker=document.querySelector("#work-disposition");picker.value='+quotedCode+';picker.dispatchEvent(new Event("change",{bubbles:true}))})()')
    await evaluate(`(() => {
        window.qaCompletionCalls = [];
        const original = window.fetch.bind(window);
        window.fetch = async (path, options) => {
            if (new URL(path, location.href).pathname !== "/api/agent/complete") return original(path, options);
            const result = await original(path, options);
            window.qaCompletionCalls.push({body:options.body,status:result.status});
            return result;
        };
    })()`)
    const body=JSON.stringify({expectedGroupIds:[input.original,input.replacement],groupIds:[input.replacement]})
    const assigned=await new Promise((resolve,reject)=>{
        const target=new URL('/api/admin/queues/'+encodeURIComponent(input.queue)+'/disposition-groups',input.url)
        const send=request(target,{ca:readFileSync(input.ca),method:'POST',headers:{Origin:target.origin,Cookie:input.admin,'Content-Type':'application/json','Content-Length':Buffer.byteLength(body)}}, response=>{
            response.resume()
            resolve(response.statusCode)
        })
        send.on('error',reject)
        send.setTimeout(5000,()=>send.destroy(new Error('Queue assignment timed out.')))
        send.end(body)
    })
    if (assigned!==200) throw new Error('The second Admin session could not replace the assigned groups.')
    await waitFor(()=>evaluate('!document.querySelector("#work-disposition-notice").hidden && document.querySelector("#work-actions [data-action=complete]").disabled'),'A removed Agent choice did not become visibly invalid and block completion.')
    await evaluate('document.querySelector("#work-actions [data-action=complete]").click()')
    if (!await evaluate('window.qaCompletionCalls.length===0 && document.querySelector("#work-disposition").value==="!choose" && document.querySelector("#work-disposition").selectedOptions[0].disabled')) throw new Error('A stale selection silently became no disposition.')
    await evaluate('(() => {const picker=document.querySelector("#work-disposition");picker.value="";picker.dispatchEvent(new Event("change",{bubbles:true}))})()')
    await waitFor(()=>evaluate('!document.querySelector("#work-actions [data-action=complete]").disabled'),'Explicit no disposition did not enable safe completion.')
    await evaluate('document.querySelector("#work-actions [data-action=complete]").click()')
    await waitFor(()=>evaluate('window.qaCompletionCalls?.[0]?.status===200'),'Explicit no disposition did not complete.')
    if (!await evaluate('window.qaCompletionCalls.length===1 && !JSON.parse(window.qaCompletionCalls[0].body).dispositionId')) throw new Error('Browser did not send exactly one confirmed no-code completion.')
    if (await evaluate('Array.from(document.querySelectorAll("button")).some(x=>x.textContent.trim()==="Dispositions" && x.getClientRects().length)')) throw new Error('Agent can see the Admin catalog link.')

    await signIn(input.admin)
    await waitFor(()=>evaluate('!!document.querySelector("[data-section=interactions]") && document.querySelector("[data-section=interactions]").getClientRects().length'),'Admin interaction navigation was unavailable.')
    await evaluate('document.querySelector("[data-section=interactions]").click()')
    await waitFor(()=>evaluate('Array.from(document.querySelectorAll("#interaction-rows tr")).some(x=>x.textContent.includes('+quotedWork+') && x.textContent.includes("Completed"))'),'Admin did not see the completed interaction.')
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false})
    if (!await evaluate('document.documentElement.scrollWidth<=window.innerWidth+1')) throw new Error('Disposition workspace overflowed at 390 CSS pixels.')
    console.log('Chrome Admin group creation and queue assignment, stale Agent selection blocking, and explicit no-code completion passed.')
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
    throw 'Refusing to run disposition group QA outside the V2 local cluster.'
}
if (($ExpectedDigest -and $ExpectedDigest -notmatch '^sha256:[0-9a-f]{64}$') -or ($RestartTenant -and !$ExpectedDigest)) {
    throw 'Provide an exact V2 Platform digest for release verification and any requested restart.'
}
$originalPod = Get-V2TenantPod $ExpectedDigest
if ($RestartTenant -and (!$ExpectedOriginalPodUID -or $originalPod.metadata.uid -cne $ExpectedOriginalPodUID)) {
    throw 'Provide the exact independently read current V2 tenant pod UID for any requested restart.'
}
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
    $queue = New-DispositionQueue $a scoped
    $foreignQueue = New-DispositionQueue $b foreign
    $agent = New-DispositionAgent $a assigned @($queue)
    $other = New-DispositionAgent $a unassigned @()
    $queuePath = Get-QueueGroupPath $queue
    Expect-Http (Invoke-Http $groupPath) @(401) 'Anonymous group catalog denied' | Out-Null
    Expect-Http (Invoke-Http $groupPath -Cookie $agent.Cookie) @(403) 'Agent group catalog denied' | Out-Null
    Expect-Http (Invoke-Http $queuePath @{expectedGroupIds=@();groupIds=@()} $agent.Cookie) @(403) 'Agent assignment write denied' | Out-Null
    Expect-Http (Invoke-Http $queuePath -Cookie $b.Cookie) @(404) 'Other tenant queue read denied' | Out-Null
    Expect-Http (Invoke-Http $queuePath @{expectedGroupIds=@();groupIds=@()} $b.Cookie) @(404) 'Other tenant queue write denied' | Out-Null
    foreach ($code in @('code-a','code-b','code-c','code-d')) { New-Disposition $code $code $a | Out-Null }
    New-Disposition 'foreign-code' 'Foreign only' $b | Out-Null
    $onlyB = New-Group $b 'Support' @('foreign-code')
    Set-QueueGroups $b $foreignQueue @() @($onlyB.id) | Out-Null
    $g1 = New-Group $a '  Support  ' @('code-b','code-a')
    $g2 = New-Group $a 'Review' @('code-c','code-b')
    $g3 = New-Group $a 'Resolved' @('code-d','code-c')
    $unicode = New-Group $a ([string] [char] 0x00C9 + 'quipe') @('code-a')
    if ($g1.name -cne 'Support' -or $g1.id -cnotmatch '^dgrp-[0-9a-f]{32}$' -or
        ($g1.memberIds -join '|') -cne 'code-a|code-b' -or $g1.id -ceq $onlyB.id) {
        throw 'Group creation did not return normalized immutable metadata and generated ID.'
    }
    New-Group $a 'sUpPoRt' @('code-a') @(409) | Out-Null
    New-Group $a ([string] [char] 0x00E9 + 'quipe') @('code-a') @(409) | Out-Null
    New-Group $a 'Empty members' @() @(422) | Out-Null
    New-Group $a 'Duplicate members' @('code-a','code-a') @(422) | Out-Null
    New-Group $a 'Foreign members' @('foreign-code') @(409) | Out-Null
    New-Group $a 'Unknown members' @('unknown-code') @(409) | Out-Null
    New-Group $a ('G' * 101) @('code-a') @(422) | Out-Null
    $membersOver = @(1..101 | ForEach-Object { "check-$_" })
    New-Group $a 'Oversized members' $membersOver @(422) | Out-Null
    $listA = Expect-Http (Invoke-Http $groupPath -Cookie $a.Cookie) @(200) 'Read tenant A group catalog'
    Assert-GroupIDs $listA.groups.id @($g1.id,$g2.id,$g3.id,$unicode.id) 'Scoped group list'
    Assert-GroupIDs (Get-QueueGroups $a $queue).groupIds @() 'Initial queue assignment'
    Assert-GroupIDs (Set-QueueGroups $a $queue @() @($g2.id,$g1.id)).groupIds @($g1.id,$g2.id) 'Initial group set'
    Assert-GroupIDs (Set-QueueGroups $a $queue @($g2.id,$g1.id) @($g1.id,$g2.id)).groupIds @($g1.id,$g2.id) 'Order-independent full-set CAS'
    Set-QueueGroups $a $queue @($g1.id) @() @(409) | Out-Null
    Set-QueueGroups $a $queue @($g1.id,$g2.id) @($g1.id,$onlyB.id) @(409) | Out-Null
    Set-QueueGroups $a $queue @($g1.id,$g2.id) @($g1.id,$g1.id) @(422) | Out-Null
    Set-QueueGroups $a $queue @($g1.id,$g1.id) @($g3.id) @(422) | Out-Null
    Set-QueueGroups $a $queue @($g1.id,$g2.id) @('dgrp-malformed') @(422) | Out-Null
    Expect-Http (Invoke-Http $queuePath @{groupIds=@()} $a.Cookie) @(422) 'Missing expected full set' | Out-Null
    Expect-Http (Invoke-Http $queuePath @{expectedGroupIds=@($g1.id,$g2.id);groupIds=$null} $a.Cookie) @(422) 'Null replacement is not clear' | Out-Null
    Assert-GroupIDs (Get-QueueGroups $a $queue).groupIds @($g1.id,$g2.id) 'Invalid replacement preserved the entire old set'
    $concurrent = Invoke-Calls @(
        (New-Call $queuePath @{expectedGroupIds=@($g1.id,$g2.id);groupIds=@($g1.id)} $a.Cookie),
        (New-Call $queuePath @{expectedGroupIds=@($g2.id,$g1.id);groupIds=@($g3.id)} $a.Cookie)
    )
    if (($concurrent.status | Sort-Object) -join ',' -cne '200,409') { throw 'Competing full-set assignments did not give one success and one conflict.' }
    $winning = @($concurrent | Where-Object status -eq 200)[0].value.groupIds
    Assert-GroupIDs (Get-QueueGroups $a $queue).groupIds $winning 'Only the winning complete set was committed'
    Set-QueueGroups $a $queue $winning @($g1.id,$g2.id) | Out-Null
    Set-QueueGroups $a $queue @($g2.id,$g1.id) @() | Out-Null
    Set-QueueGroups $a $queue @() @($g1.id,$g2.id) | Out-Null
    Assert-GroupIDs (Set-QueueGroups $a $queue @($g2.id,$g1.id) @($g1.id,$g2.id)).groupIds @($g1.id,$g2.id) 'A repeated set matches by value after returning to the original set'
    Invoke-AgentAction availability @{available=$true} $agent @(200) 'Enable Agent availability' | Out-Null
    $first = (Move-ToWrap (Start-DispositionWork $a $queue $agent group-first) $agent).work
    Assert-AgentOptions $agent @('code-a','code-b','code-c')
    $withoutScope = @{id=$first.id;revision=$first.revision;requestId=[Guid]::NewGuid().ToString();dispositionId='code-d'}
    Invoke-AgentAction complete $withoutScope $agent @(409) 'Known tenant code outside the group union does not complete' | Out-Null
    $chosen = @{id=$first.id;revision=$first.revision;requestId=[Guid]::NewGuid().ToString();dispositionId='code-a'}
    Invoke-AgentAction complete $chosen $other @(404) 'Non-owner cannot use group option' | Out-Null
    Invoke-AgentAction complete $chosen $agent @(200) 'Record the applicable group selection' | Out-Null
    Set-QueueGroups $a $queue @($g2.id,$g1.id) @($g3.id) | Out-Null
    Invoke-AgentAction complete $chosen $agent @(200) 'Exact prior receipt replay after policy removes its code' | Out-Null
    $firstResult = Get-AdminInteraction $a $first.id
    if ($firstResult.disposition.id -cne 'code-a' -or $firstResult.disposition.label -cne 'code-a') { throw 'Policy change altered the immutable prior selected code.' }
    Assert-CompletionEvent $a $agent $first

    Set-QueueGroups $a $queue @($g3.id) @() | Out-Null
    $unrestricted = (Move-ToWrap (Start-DispositionWork $a $queue $agent unrestricted) $agent).work
    Assert-AgentOptions $agent @('code-a','code-b','code-c','code-d')
    Invoke-AgentAction complete @{id=$unrestricted.id;revision=$unrestricted.revision} $agent @(200) 'Legacy no-code allowed with no assignment' | Out-Null
    Assert-CompletionEvent $a $agent $unrestricted

    Set-QueueGroups $a $queue @() @($g1.id) | Out-Null
    $stale = (Move-ToWrap (Start-DispositionWork $a $queue $agent stale) $agent).work
    Assert-AgentOptions $agent @('code-a','code-b')
    Set-QueueGroups $a $queue @($g1.id) @($g3.id) | Out-Null
    Assert-AgentOptions $agent @('code-c','code-d')
    Invoke-AgentAction complete @{id=$stale.id;revision=$stale.revision;requestId=[Guid]::NewGuid().ToString();dispositionId='code-a'} $agent @(409) 'Stale API selection rejected without transition' | Out-Null
    $stillWrapped = Expect-Http (Invoke-Http /api/agent -Cookie $agent.Cookie) @(200) 'Read work after rejected stale selection'
    if ($stillWrapped.work.revision -ne $stale.revision) { throw 'A stale choice changed the wrap-up revision.' }
    Invoke-AgentAction complete @{id=$stale.id;revision=$stale.revision;requestId=[Guid]::NewGuid().ToString()} $agent @(200) 'Explicit optional no-code completion still allowed with active group' | Out-Null
    Assert-CompletionEvent $a $agent $stale

    Set-QueueGroups $a $queue @($g3.id) @($g1.id) | Out-Null
    $racing = (Move-ToWrap (Start-DispositionWork $a $queue $agent race) $agent).work
    $raceBody = @{id=$racing.id;revision=$racing.revision;requestId=[Guid]::NewGuid().ToString();dispositionId='code-a'}
    $race = Invoke-Calls @(
        (New-Call $queuePath @{expectedGroupIds=@($g1.id);groupIds=@($g3.id)} $a.Cookie),
        (New-Call /api/agent/complete $raceBody $agent.Cookie)
    )
    Expect-Http $race[0] @(200) 'Policy update racing with completion' | Out-Null
    Expect-Http $race[1] @(200,409) 'Completion serializes with policy update' | Out-Null
    if ($race[1].status -eq 200) {
        Invoke-AgentAction complete $raceBody $agent @(200) 'Racing completion can replay after becoming ineligible' | Out-Null
    } else {
        Assert-AgentOptions $agent @('code-c','code-d')
        Invoke-AgentAction complete $raceBody $agent @(409) 'Rejected racing completion stayed rejected' | Out-Null
        $raceBody.dispositionId = 'code-c'
        Invoke-AgentAction complete $raceBody $agent @(200) 'Current valid option completes after a rejected race' | Out-Null
    }
    if ((Get-AdminInteraction $a $racing.id).disposition.id -cne $raceBody.dispositionId) { throw 'Concurrent policy and completion produced an inconsistent receipt.' }
    Assert-CompletionEvent $a $agent $racing
    Assert-AssignedIsolation $a $b $queue $g3 $foreignQueue $onlyB
    Write-Output 'Disposition group isolation, exact set CAS, permitted union, completion race and post-policy replay passed.'

    if ($Browser) {
        Set-QueueGroups $a $queue @($g3.id) @($g1.id) | Out-Null
        $ui = (Move-ToWrap (Start-DispositionWork $a $queue $agent browser) $agent).work
        Test-GroupBrowser $a $agent $ui $queue $g1 $g3
        Assert-CompletionEvent $a $agent $ui
        if ((Get-AdminInteraction $a $ui.id).disposition) { throw 'Browser optional completion unexpectedly recorded a code.' }
        Assert-GroupIDs (Get-QueueGroups $a $queue).groupIds @($g3.id) 'Browser stale-change queue policy'
    }

    $limitsQueue = New-DispositionQueue $a limits
    $catalog = Expect-Http (Invoke-Http $catalogPath -Cookie $a.Cookie) @(200) 'Read code catalog before limits'
    for ($i = $catalog.dispositions.Count; $i -lt 100; $i += 8) {
        $calls = @()
        for ($j = $i; $j -lt 100 -and $j -lt $i+8; $j++) {
            $calls += New-Call $catalogPath @{id="extra-code-$j";label="Extra code $j"} $a.Cookie
        }
        foreach ($reply in (Invoke-Calls $calls)) { Expect-Http $reply @(201) 'Prepare bounded group members' | Out-Null }
    }
    $fullCatalog = Expect-Http (Invoke-Http $catalogPath -Cookie $a.Cookie) @(200) 'Read exact 100-member catalog'
    if ($fullCatalog.dispositions.Count -ne 100) { throw 'Group member bound fixture did not reach 100 codes.' }
    $all = New-Group $a 'One hundred members' $fullCatalog.dispositions.id
    if ($all.memberIds.Count -ne 100) { throw 'Exact 100-member group did not persist its members.' }
    $currentGroups = Expect-Http (Invoke-Http $groupPath -Cookie $a.Cookie) @(200) 'Read groups before cap'
    for ($i = $currentGroups.groups.Count; $i -lt 99; $i += 8) {
        $calls = @()
        for ($j = $i; $j -lt 99 -and $j -lt $i+8; $j++) {
            $calls += New-Call $groupPath @{name="Capacity group $j";memberIds=@('code-a')} $a.Cookie
        }
        foreach ($reply in (Invoke-Calls $calls)) { Expect-Http $reply @(201) 'Prepare bounded tenant group fixtures' | Out-Null }
    }
    $capRace = Invoke-Calls @(
        (New-Call $groupPath @{name='First group cap';memberIds=@('code-a')} $a.Cookie),
        (New-Call $groupPath @{name='Second group cap';memberIds=@('code-a')} $a.Cookie)
    )
    if (($capRace.status | Sort-Object) -join ',' -cne '201,429') { throw 'Concurrent writes did not enforce the 100-group tenant cap.' }
    New-Group $a 'Group overflow' @('code-a') @(429) | Out-Null
    New-Group $b 'Other tenant retains capacity' @('foreign-code') | Out-Null
    $full = Expect-Http (Invoke-Http $groupPath -Cookie $a.Cookie) @(200) 'Read full group catalog'
    if ($full.groups.Count -ne 100) { throw 'Tenant group catalog did not remain at 100.' }
    $twenty = @($full.groups.id | Select-Object -First 20)
    $twentyOne = @($full.groups.id | Select-Object -First 21)
    Assert-GroupIDs (Set-QueueGroups $a $limitsQueue @() $twenty).groupIds $twenty 'Queue accepts exact 20 distinct group IDs'
    Set-QueueGroups $a $limitsQueue $twenty $twentyOne @(422) | Out-Null
    Set-QueueGroups $a $limitsQueue $twentyOne @() @(422) | Out-Null
    Assert-GroupIDs (Get-QueueGroups $a $limitsQueue).groupIds $twenty 'Oversize inputs did not change the assignment'
    Set-QueueGroups $a $limitsQueue $twenty @() | Out-Null
    Assert-GroupIDs (Get-QueueGroups $a $limitsQueue).groupIds @() 'Explicit clear persisted at the bound'

    if ($RestartTenant) {
        $currentPod = Get-V2TenantPod $ExpectedDigest
        if ($currentPod.metadata.uid -cne $originalPod.metadata.uid) { throw 'The expected original V2 tenant pod changed before the authorized restart.' }
        Write-Output "Restarting exact V2 Platform tenant deployment with original pod $($originalPod.metadata.uid)."
        Stop-Tunnel platform-tenant
        Invoke-Kube -n $namespace rollout restart deployment/platform-tenant | Out-Null
        Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=85s | Out-Null
        $replacement = Get-V2TenantPod $ExpectedDigest
        if ($replacement.metadata.uid -ceq $originalPod.metadata.uid -or
            $replacement.status.containerStatuses[0].imageID -cne $originalPod.status.containerStatuses[0].imageID) {
            throw 'The authorized tenant restart did not yield a new pod on the same image.'
        }
        Wait-Health platform-tenant 28443
        Assert-GroupIDs (Get-QueueGroups $a $queue).groupIds @($g3.id) 'Scoped queue assignments survived tenant recreation'
        Assert-AssignedIsolation $a $b $queue $g3 $foreignQueue $onlyB
        Invoke-AgentAction complete $chosen $agent @(200) 'Prior selection replay remains exact after recreation' | Out-Null
        Assert-CompletionEvent $a $agent $first
        Write-Output "Verified V2 tenant replacement $($replacement.metadata.uid) on the same digest."
    }
    if ((Get-ExternalInventory) -cne $externalBefore -or (Get-Dependencies) -cne $dependenciesBefore) {
        throw 'V1 metadata, default kubeconfig or protected V2 dependencies changed during disposition group verification.'
    }
    Write-Output "Disposition group QA passed. All bounds and protected inventories matched. Synthetic fixtures retained in $($a.Slug) and $($b.Slug)."
} finally {
    foreach ($service in @($tunnels.Keys)) { Stop-Tunnel $service }
    if (Test-Path -LiteralPath $scratch) {
        $directory = Get-Item -LiteralPath $scratch
        if ($directory.FullName -ne (Join-Path (Resolve-Path -LiteralPath $runtime).Path $run) -or
            ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Refusing to remove an unverified disposition group QA directory.'
        }
        Remove-Item -LiteralPath $scratch -Recurse -Force
    }
}
