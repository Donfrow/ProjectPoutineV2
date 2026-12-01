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
$run = 'author-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $run
$transport = Join-Path $scratch 'https.js'
$ca = Join-Path $scratch 'ca.pem'
$tunnels = @{}
$tenantBase = 'https://localhost:28443'
$operatorBase = 'https://127.0.0.1:28444'
$collection = '/api/admin/workflows'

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
    if ($LASTEXITCODE -ne 0) { throw 'Workflow authoring HTTPS harness failed.' }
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
    $email = 'author-admin@example.invalid'
    $password = 'Author!' + [Guid]::NewGuid().ToString('N')
    $slug = "$run-$Suffix"
    $tenant = Expect-Http (Invoke-Http /api/tenants @{slug=$slug;name="Author QA $Suffix";email=$email;password=$password;displayName="Author QA $Suffix"} -Operator) @(201) 'Provision synthetic tenant'
    $login = Invoke-Http /api/login @{tenant=$slug;email=$email;password=$password}
    Expect-Http $login @(200) 'Sign in tenant administrator' | Out-Null
    if (!$tenant.id -or $login.cookie -notlike '__Host-poutinev2=*') { throw 'Synthetic tenant sign-in did not return a session.' }
    return @{Id=$tenant.id;Slug=$slug;Cookie=$login.cookie}
}

function Assert-UUID([string] $Value) {
    if ($Value -notmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$') { throw 'Expected an exact QA UUID.' }
}

function New-QAGraph([string] $Comment, [switch] $UnsafeAlternate, [switch] $UnsupportedConfig, [switch] $InvalidExit) {
    $branch = @{exit='branch:yes';variable='ready'}
    $conditionConfig = if ($UnsupportedConfig) { @{expression='5 == 5'} } else { @{branches=@($branch)} }
    $branchExits = @{ 'branch:yes'='accept'; otherwise='fallback' }
    if ($InvalidExit) { $branchExits['unknown-exit'] = 'fallback' }
    $fallback = if ($UnsafeAlternate) { @{id='fallback';kind='audio';exits=@{next='after-audio'}} } else { @{id='fallback';kind='disconnect'} }
    $nodes = @(
        @{id='begin';kind='start';exits=@{next='set-ready'};comment=$Comment}
        @{id='set-ready';kind='setVariable';exits=@{next='check'};config=@{variable='ready';value=$true}}
        @{id='check';kind='condition';exits=$branchExits;config=$conditionConfig}
        @{id='accept';kind='disconnect'}
        $fallback
    )
    if ($UnsafeAlternate) { $nodes += @{id='after-audio';kind='disconnect'} }
    return @{revision='client-value-must-be-replaced';channel='voice';role='standard';nodes=$nodes}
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
    if ($LASTEXITCODE -ne 0) { throw 'Workflow database verification failed.' }
    return $output
}

function Test-WorkflowDatabase($TenantA, $TenantB, [string] $WorkflowA, [string] $WorkflowB, [string] $ExpectedDigest) {
    foreach ($uuid in @($TenantA.Id,$TenantB.Id,$WorkflowA,$WorkflowB)) { Assert-UUID $uuid }
    if ($ExpectedDigest -cnotmatch '^[0-9a-f]{64}$') { throw 'Invalid workflow fixture digest.' }
    $encoded = Invoke-Kube -n $namespace get secret platform-workflow-db -o 'jsonpath={.data.dsn}'
    $dsn = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($encoded))
    if ($dsn -cnotmatch '^postgres://v2_workflow:([a-f0-9]{64})@postgres\.projectpoutine-v2\.svc\.cluster\.local:5432/poutine_v2\?sslmode=disable$') {
        throw 'Workflow QA found unexpected runtime DB credentials.'
    }
    $password = $Matches[1]
    $sql = @"
SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='v2_workflow' AND NOT rolsuper AND NOT rolbypassrls)
   AND NOT EXISTS (SELECT 1 FROM pg_tables WHERE schemaname='v2_workflow' AND tableowner='v2_workflow')
   AND (SELECT count(*)=3 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='v2_workflow' AND c.relname IN ('workflows','revisions','publications') AND c.relrowsecurity AND c.relforcerowsecurity)
   AND NOT has_table_privilege('v2_workflow','v2_workflow.revisions','UPDATE')
   AND NOT has_table_privilege('v2_workflow','v2_workflow.publications','DELETE')
   AND NOT has_column_privilege('v2_workflow','v2_identity.users','password_hash','SELECT')
   AND NOT has_table_privilege('v2_workflow','v2_routing.interactions','SELECT')
   AND NOT has_table_privilege('v2_routing','v2_workflow.revisions','SELECT');
\setenv PGPASSWORD $password
\connect postgresql://v2_workflow@127.0.0.1:5432/poutine_v2?sslmode=disable
\setenv PGPASSWORD
SELECT current_user='v2_workflow' AND session_user='v2_workflow';
SELECT NOT EXISTS (SELECT 1 FROM v2_workflow.workflows) AND NOT EXISTS (SELECT 1 FROM v2_workflow.revisions) AND NOT EXISTS (SELECT 1 FROM v2_workflow.publications);
BEGIN READ ONLY;
SELECT set_config('app.current_tenant','$($TenantA.Id)',true)='$($TenantA.Id)';
SELECT (SELECT count(*)=1 FROM v2_workflow.workflows WHERE id='$WorkflowA' AND head=4 AND active=2)
   AND (SELECT count(*)=4 FROM v2_workflow.revisions WHERE workflow_id='$WorkflowA')
   AND (SELECT count(*)=2 FROM v2_workflow.publications WHERE workflow_id='$WorkflowA')
   AND (SELECT count(*)=1 FROM v2_workflow.revisions WHERE workflow_id='$WorkflowA' AND number=1
         AND digest='$ExpectedDigest' AND encode(sha256(snapshot),'hex')='$ExpectedDigest')
   AND NOT EXISTS (SELECT 1 FROM v2_workflow.workflows WHERE id='$WorkflowB');
COMMIT;
BEGIN READ ONLY;
SELECT NOT EXISTS (SELECT 1 FROM v2_workflow.workflows);
SELECT set_config('app.current_tenant','$($TenantB.Id)',true)='$($TenantB.Id)';
SELECT (SELECT count(*)=1 FROM v2_workflow.workflows WHERE id='$WorkflowB')
   AND NOT EXISTS (SELECT 1 FROM v2_workflow.workflows WHERE id='$WorkflowA')
   AND NOT EXISTS (SELECT 1 FROM v2_workflow.revisions WHERE workflow_id='$WorkflowA')
   AND NOT EXISTS (SELECT 1 FROM v2_workflow.publications WHERE workflow_id='$WorkflowA');
ROLLBACK;
SELECT NOT EXISTS (SELECT 1 FROM v2_workflow.workflows);
"@
    $results = @(Invoke-Database $sql)
    if ($results.Count -ne 9 -or @($results | Where-Object { $_ -ne 't' }).Count) {
        throw 'Workflow runtime role, scope, exact bytes, immutable records or pooled RLS reset failed.'
    }
    Write-Output 'Actual workflow DB runtime login verified FORCE RLS, immutable grants, exact snapshot hash and transactional tenant reset.'
}

function Test-WorkflowBrowser($Tenant, [string] $WorkflowID, [string] $Digest) {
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
    await waitFor(()=>evaluate('document.querySelector("#workflow-revisions").innerText.includes("Draft 4") && document.querySelector("#workflow-revisions").innerText.includes("Published revision 2")'),'Workflow workspace did not show distinct draft and published revisions.')
    await evaluate('(() => {const form=document.querySelector("#open-workflow-revision");form.elements.revision.value="1";form.requestSubmit()})()')
    await waitFor(()=>evaluate('document.querySelector("#workflow-revision-meta").innerText.includes('+JSON.stringify(input.digest)+')'),'Exact saved revision and digest were not visible.')
    await evaluate('(() => {const editor=document.querySelector("#workflow-graph");editor.value=document.querySelector("#workflow-revision-graph").textContent;editor.dispatchEvent(new Event("input"));document.querySelector("#workflow-preview").click()})()')
    await waitFor(()=>evaluate('document.querySelectorAll("#workflow-trace li").length===4'),'The expected synthetic path did not render in the Workflows preview.')
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false})
    if (!await evaluate('document.documentElement.scrollWidth<=window.innerWidth+1')) throw new Error('Workflow authoring overflowed at 390 CSS pixels.')
    console.log('Signed-in Chrome workflow library, immutable revision, synthetic preview and narrow layout passed.')
    await call('Browser.close').catch(()=>{})
}
run().catch(error=>{console.error(error.message);process.exitCode=1}).finally(()=>{
    if (socket?.readyState===WebSocket.OPEN) socket.close()
    if (chrome.exitCode===null) chrome.kill()
})
'@ | Set-Content -LiteralPath $driver -Encoding ASCII
    $config | ConvertTo-Json -Compress | & $node $driver
    if ($LASTEXITCODE -ne 0) { throw 'Optional workflow authoring browser check failed.' }
}

$configuration = Invoke-Kube config view --minify -o json | ConvertFrom-Json
if ((Invoke-Kube config current-context) -ne $context -or
    $configuration.clusters[0].cluster.server -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to run workflow QA outside the V2 local cluster.'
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

    Write-Output "Provisioning synthetic workflow tenants $run-a and $run-b."
    $a = New-Tenant a
    $b = New-Tenant b
    $catalog = Expect-Http (Invoke-Http "$collection/catalog" -Cookie $a.Cookie) @(200) 'Read authenticated workflow catalog'
    if ($catalog.nodes.Count -ne 24 -or $catalog.basicTreatment.Count -ne 5) { throw 'Tenant catalog changed shape.' }
    Expect-Http (Invoke-Http $collection) @(401) 'Anonymous workflow list' | Out-Null
    $agentEmail = 'author-agent@example.invalid'
    $agentPassword = 'Author!' + [Guid]::NewGuid().ToString('N')
    Expect-Http (Invoke-Http /api/admin/agents @{email=$agentEmail;displayName='Author QA Agent';password=$agentPassword} $a.Cookie) @(201) 'Create QA agent' | Out-Null
    $agent = Invoke-Http /api/login @{tenant=$a.Slug;email=$agentEmail;password=$agentPassword}
    Expect-Http $agent @(200) 'Sign in QA agent' | Out-Null
    Expect-Http (Invoke-Http "$collection/catalog" -Cookie $agent.cookie) @(403) 'Agent denied authoring catalog' | Out-Null

    $graph1 = New-QAGraph 'Immutable first revision'
    $new = Expect-Http (Invoke-Http $collection @{name="Workflow $run";graph=$graph1} $a.Cookie) @(200,201) 'Create first draft'
    Assert-UUID $new.id
    if ($new.head -ne 1 -or $new.active -notin @(0,$null) -or $new.revision.number -ne 1 -or
        $new.revision.graph.revision -ne 'r1' -or $new.revision.digest -notmatch '^[0-9a-f]{64}$') {
        throw 'First draft does not have server-owned revision metadata.'
    }
    $path = "$collection/$($new.id)"
    Expect-Http (Invoke-Http $path -Cookie $agent.cookie) @(403) 'Agent denied direct authoring read' | Out-Null
    $foreignList = Expect-Http (Invoke-Http $collection -Cookie $b.Cookie) @(200) 'Tenant B list'
    if ($foreignList.workflows.Count) { throw 'Tenant B list exposed Tenant A workflow.' }
    $tenantBWorkflow = Expect-Http (Invoke-Http $collection @{name="Workflow $run";graph=$graph1} $b.Cookie) @(201) 'Tenant B uses the same name independently'
    Assert-UUID $tenantBWorkflow.id
    if ($tenantBWorkflow.id -eq $new.id) { throw 'Workflow name collision crossed tenant scope.' }
    foreach ($foreignPath in @($path,"$path/revisions/1")) {
        Expect-Http (Invoke-Http $foreignPath -Cookie $b.Cookie) @(404) 'Tenant B denied direct foreign workflow/revision' | Out-Null
    }
    Expect-Http (Invoke-Http "$path/save" @{expectedHead=1;graph=$graph1} $b.Cookie) @(404) 'Tenant B denied foreign save' | Out-Null
    Expect-Http (Invoke-Http "$path/publish" @{expectedHead=1;expectedActive=0} $b.Cookie) @(404) 'Tenant B denied foreign publish' | Out-Null
    $r1 = Expect-Http (Invoke-Http "$path/revisions/1" -Cookie $a.Cookie) @(200) 'Read exact first revision'
    $r1Bytes = $r1.graph | ConvertTo-Json -Compress -Depth 25
    if ($r1.number -ne 1 -or $r1.digest -ne $new.revision.digest) { throw 'First revision read disagrees with save.' }

    $preview = Expect-Http (Invoke-Http "$collection/preview" @{graph=$r1.graph;expectedDigest=$r1.digest} $a.Cookie) @(200) 'Preview exact stored graph'
    if ($preview.status -ne 'completed' -or $preview.nodeId -ne 'accept' -or $preview.digest -ne $r1.digest) {
        throw 'Preview trace disagrees with the persisted graph or digest.'
    }
    Expect-Http (Invoke-Http "$collection/preview" @{graph=$r1.graph;expectedDigest=('0'*64)} $a.Cookie) @(409) 'Stale preview digest denied' | Out-Null
    Expect-Http (Invoke-Http "$path/save" @{expectedHead=1;graph=(New-QAGraph 'Bad named exit' -InvalidExit)} $a.Cookie) @(422) 'Unknown named exit rejected' | Out-Null

    $firstPublish = Expect-Http (Invoke-Http "$path/publish" @{expectedHead=1;expectedActive=0} $a.Cookie) @(200,201) 'Publish revision one'
    if ($firstPublish.active -ne 1 -or $firstPublish.publication.number -ne 1 -or !$firstPublish.publication.createdAt) { throw 'First immutable publication not returned.' }

    $saveRace = @(Invoke-Calls @(
        (New-Call "$path/save" @{expectedHead=1;graph=(New-QAGraph 'Concurrent edit A')} $a.Cookie)
        (New-Call "$path/save" @{expectedHead=1;graph=(New-QAGraph 'Concurrent edit B')} $a.Cookie)
    ))
    $winners = @($saveRace | Where-Object status -in @(200,201))
    if ($winners.Count -ne 1 -or @($saveRace | Where-Object status -eq 409).Count -ne 1 -or $winners[0].value.head -ne 2) {
        throw 'Two saves at one head must resolve as one immutable revision and one conflict.'
    }
    Expect-Http (Invoke-Http "$path/publish" @{expectedHead=2;expectedActive=0} $a.Cookie) @(409) 'Stale publication active fence' | Out-Null
    $publishRace = @(Invoke-Calls @(
        (New-Call "$path/publish" @{expectedHead=2;expectedActive=1} $a.Cookie)
        (New-Call "$path/publish" @{expectedHead=2;expectedActive=1} $a.Cookie)
    ))
    $publish = Expect-Http $publishRace[0] @(200) 'Publish new revision'
    $parallelPublish = Expect-Http $publishRace[1] @(200) 'Concurrent identical publish'
    if ($publish.active -ne 2 -or $publish.publication.number -ne 2 -or $publish.publication.previous -ne 1) {
        throw 'Second immutable publication or its expected previous revision is incorrect.'
    }
    if ($parallelPublish.publication.createdAt -ne $publish.publication.createdAt) { throw 'Identical concurrent publish created another record.' }
    $retry = Expect-Http (Invoke-Http "$path/publish" @{expectedHead=1;expectedActive=0} $a.Cookie) @(200,201) 'Idempotent old publication retry'
    if ($retry.active -ne 2 -or $retry.publication.number -ne 1 -or
        $retry.publication.createdAt -ne $firstPublish.publication.createdAt) {
        throw 'An old publish retry changed the active revision or its immutable record.'
    }
    $detail2 = Expect-Http (Invoke-Http $path -Cookie $a.Cookie) @(200) 'Read concurrent and published state'
    if ($detail2.head -ne 2 -or $detail2.active -ne 2) { throw 'The active workflow did not remain on the newer revision.' }

    $unsafe = Expect-Http (Invoke-Http "$path/save" @{expectedHead=2;graph=(New-QAGraph 'Effect only on untaken branch' -UnsafeAlternate)} $a.Cookie) @(200,201) 'Save structurally valid effect draft'
    $unsafeTest = Expect-Http (Invoke-Http "$collection/preview" @{graph=$unsafe.revision.graph;expectedDigest=$unsafe.revision.digest} $a.Cookie) @(200) 'Preview supported path of effect draft'
    if ($unsafeTest.status -ne 'completed' -or $unsafeTest.nodeId -ne 'accept') { throw 'The fixture must complete on the branch that avoids the external effect.' }
    Expect-Http (Invoke-Http "$path/publish" @{expectedHead=3;expectedActive=2} $a.Cookie) @(422) 'Refuse publication with unsafe untaken branch' | Out-Null
    $unsupported = Expect-Http (Invoke-Http "$path/save" @{expectedHead=3;graph=(New-QAGraph 'Unsupported condition config' -UnsupportedConfig)} $a.Cookie) @(200,201) 'Save unsupported preview config as draft'
    if ($unsupported.head -ne 4 -or $unsupported.active -ne 2) { throw 'Unsafe drafts changed the published revision.' }
    Expect-Http (Invoke-Http "$path/publish" @{expectedHead=4;expectedActive=2} $a.Cookie) @(422) 'Refuse unsupported condition configuration' | Out-Null
    Test-WorkflowDatabase $a $b $new.id $tenantBWorkflow.id $r1.digest

    Write-Output 'Workflow catalog, structural validation, isolated draft reads, parallel saves, stale and idempotent publication, and all-branch publish check passed.'

    # Only the tenant UI/API pod is recreated. Both stateful dependencies and workers are compared below.
    $oldPod = Get-PlatformTenantPod
    Stop-Tunnel platform-tenant
    Invoke-Kube -n $namespace delete pod $oldPod.metadata.name --timeout=65s
    Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=70s
    $newPod = Get-PlatformTenantPod
    if ($newPod.metadata.uid -eq $oldPod.metadata.uid -or
        $newPod.status.containerStatuses[0].imageID -ne $oldPod.status.containerStatuses[0].imageID) {
        throw 'Tenant pod recreation or digest identity not proved.'
    }
    Wait-Health platform-tenant 28443
    $persisted = Expect-Http (Invoke-Http "$path/revisions/1" -Cookie $a.Cookie) @(200) 'Read old immutable revision after recreation'
    $same = Expect-Http (Invoke-Http $path -Cookie $a.Cookie) @(200) 'Read current workflow after recreation'
    if ($persisted.digest -ne $r1.digest -or ($persisted.graph | ConvertTo-Json -Compress -Depth 25) -cne $r1Bytes -or
        $same.head -ne 4 -or $same.active -ne 2) {
        throw 'Stored workflow graph, revision or digest changed on restart.'
    }
    if ((Get-ExternalInventory) -ne $externalBefore -or (Get-Dependencies) -ne $dependenciesBefore) {
        throw 'V1 metadata, default kubeconfig or protected V2 dependencies changed during verification.'
    }
    Write-Output "Workflow revision, active pointer and TLS session survived pod recreation. V1 and V2 dependencies matched. Synthetic fixtures retained for $run."
    if ($Browser) { Test-WorkflowBrowser $a $new.id $r1.digest }
} finally {
    foreach ($service in @($tunnels.Keys)) { Stop-Tunnel $service }
    if (Test-Path -LiteralPath $scratch) {
        $directory = Get-Item -LiteralPath $scratch
        if ($directory.FullName -ne (Join-Path (Resolve-Path -LiteralPath $runtime).Path $run) -or
            ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Refusing to remove an unverified authoring QA directory.'
        }
        Remove-Item -LiteralPath $scratch -Recurse -Force
    }
}
