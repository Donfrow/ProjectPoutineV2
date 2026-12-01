[CmdletBinding()]
param([switch] $RestartTenant, [switch] $Browser)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$node = (Get-Command node.exe -CommandType Application).Source
$run = 'runs-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $run
$driver = Join-Path $scratch 'runs.cjs'
$tunnels = @{}

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=80s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes run QA failed for $($args[0])." }
}

function Start-Tunnel([string] $Service, [int] $Port) {
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $Port)
    try { $listener.Start() } catch { return } finally { $listener.Stop() }
    $command = @('--kubeconfig',('"{0}"' -f $kubeconfig),'--context',$context,'-n',$namespace,
        'port-forward','--address','127.0.0.1',"service/$Service","${Port}:8443")
    $tunnels[$Service] = Start-Process -FilePath $kubectl -ArgumentList $command -WindowStyle Hidden -PassThru
}

function Stop-Tunnel([string] $Service) {
    $process = $tunnels[$Service]
    if ($process -and !$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
}

function Get-TenantPod {
    $pods = @( (Invoke-Kube -n $namespace get pods -l 'app.kubernetes.io/name=platform-tenant' -o json |
        ConvertFrom-Json).items | Where-Object { !$_.metadata.deletionTimestamp })
    if ($pods.Count -ne 1 -or $pods[0].metadata.labels.'projectpoutine.version' -ne 'v2' -or
        $pods[0].metadata.name -notmatch '^platform-tenant-[a-z0-9]+-[a-z0-9]+$' -or !$pods[0].status.containerStatuses[0].ready) {
        throw 'Could not establish one Ready V2 tenant pod.'
    }
    return $pods[0]
}

function Test-RunDatabase($State) {
    foreach ($value in @($State.a.Id,$State.b.Id,$State.a.Workflow,$State.b.Workflow,$State.first.requestId)) {
        if ($value -cnotmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$') { throw 'Invalid synthetic fixture UUID.' }
    }
    if ($State.marker -cnotmatch '^private-[0-9a-f]{32}$' -or $State.first.digest -cnotmatch '^[0-9a-f]{64}$') {
        throw 'Invalid synthetic fixture marker or digest.'
    }
    $sql = @"
SELECT count(*)=1 AND bool_and(revision=1 AND digest='$($State.first.digest)' AND length(fingerprint)=32)
  FROM v2_workflow.runs
 WHERE tenant_id='$($State.a.Id)' AND workflow_id='$($State.a.Workflow)' AND request_id='$($State.first.requestId)';
SELECT NOT EXISTS (
 SELECT FROM v2_workflow.runs WHERE tenant_id IN ('$($State.a.Id)','$($State.b.Id)')
    AND (strpos(to_jsonb(runs)::text,'$($State.marker)')>0 OR EXISTS (
        SELECT FROM jsonb_array_elements(trace) item WHERE
          NOT (item ? 'nodeId' AND item ? 'kind') OR
          (item - ARRAY['nodeId','kind','exit']) <> '{}'::jsonb OR
          COALESCE(item->>'nodeId','') !~ '^[a-zA-Z0-9_-]+$')));
SELECT relrowsecurity AND relforcerowsecurity
    AND NOT has_table_privilege('v2_workflow','v2_workflow.runs','UPDATE')
    AND NOT has_table_privilege('v2_workflow','v2_workflow.runs','DELETE')
    AND NOT has_table_privilege('v2_workflow','v2_workflow.runs','TRUNCATE')
  FROM pg_class WHERE oid='v2_workflow.runs'::regclass;
BEGIN;
SET LOCAL ROLE v2_workflow;
SELECT count(*)=0 FROM v2_workflow.runs;
SET LOCAL app.current_tenant='$($State.a.Id)';
SELECT count(*)=1 FROM v2_workflow.runs WHERE request_id='$($State.first.requestId)';
SELECT count(*)=0 FROM v2_workflow.runs WHERE tenant_id='$($State.b.Id)';
COMMIT;
"@
    $shell = 'export PGPASSWORD=$POSTGRES_PASSWORD; exec psql -XAtq -v ON_ERROR_STOP=1 -h 127.0.0.1 -U $POSTGRES_USER -d $POSTGRES_DB'
    $output = @($sql | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace exec -i postgres-0 '--' sh -ec $shell)
    if ($LASTEXITCODE -ne 0 -or ($output -join ',') -cne 't,t,t,t,t,t') {
        throw 'Workflow run storage, privacy, privilege or tenant-scope checks failed.'
    }
}

function Invoke-Driver([string] $Mode, $State) {
    $arguments = @{mode=$Mode;run=$run;ca=$ca;operator=$operatorToken;state=$State;profile=(Join-Path $scratch 'chrome')}
    if ($Browser) { $arguments.leaf = $tenantLeaf }
    $output = $arguments | ConvertTo-Json -Compress -Depth 30 | & $node $driver
    if ($LASTEXITCODE -ne 0) { throw "V2 workflow run $Mode QA failed." }
    if ($output) { return $output | ConvertFrom-Json }
}

if ((Invoke-Kube config current-context) -ne $context -or
    (Invoke-Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to run workflow QA outside the dedicated V2 local cluster.'
}
New-Item -ItemType Directory -Path $scratch | Out-Null
try {
    @'
const assert = require('node:assert/strict')
const { randomUUID, createHash, X509Certificate } = require('node:crypto')
const { readFileSync } = require('node:fs')
const { request } = require('node:https')
const { spawn } = require('node:child_process')
const { join } = require('node:path')
const { setTimeout: sleep } = require('node:timers/promises')
const input = JSON.parse(readFileSync(0, 'utf8'))
const tenant = 'https://localhost:28443'
const operator = 'https://127.0.0.1:28444'
const collection = '/api/admin/workflows'
const path = workflow => collection + '/' + workflow
const ca = Buffer.from(input.ca, 'base64')

function http(route, { body, cookie, system = false } = {}) {
  return new Promise(resolve => {
    const url = new URL(route, system ? operator : tenant)
    const headers = { Accept: 'application/json' }
    if (cookie) headers.Cookie = cookie
    if (system) headers.Authorization = 'Bearer ' + input.operator
    const raw = body === undefined ? '' : JSON.stringify(body)
    if (raw) Object.assign(headers, { Origin: url.origin, 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(raw) })
    const req = request(url, { ca, method: raw ? 'POST' : 'GET', headers }, response => {
      let text = ''
      response.setEncoding('utf8')
      response.on('data', part => { text += part })
      response.on('end', () => {
        let value
        try { value = JSON.parse(text) } catch {}
        resolve({ status: response.statusCode, value, text, cookie: response.headers['set-cookie']?.[0]?.split(';')[0] })
      })
    })
    req.on('error', () => resolve({status:0}))
    req.setTimeout(8000, () => req.destroy())
    req.end(raw)
  })
}

function expected(response, codes, scenario) {
  assert.ok(codes.includes(response.status), scenario + ' got HTTP ' + response.status)
  return response.value
}

async function ready() {
  for (let i=0; i<35; i++) {
    const results = await Promise.all([http('/healthz'),http('/healthz',{system:true})])
    if (results.every(result => result.status===204)) return
    await sleep(400)
  }
  throw new Error('The V2 tenant and operator TLS health endpoints did not become Ready.')
}

function graph(comment) {
  return { revision:'client-r', channel:'digital', role:'standard', nodes:[
    {id:'begin',kind:'start',comment,exits:{next:'decide'}},
    {id:'decide',kind:'condition',config:{branches:[{exit:'branch:yes',variable:'qaFlag'}]},exits:{'branch:yes':'yes',otherwise:'no'}},
    {id:'yes',kind:'disconnect'},
    {id:'no',kind:'disconnect'}
  ] }
}

async function enroll(suffix) {
  const slug = input.run + '-' + suffix
  const email = 'runs-admin@example.invalid'
  const password = 'Runs!' + randomUUID()
  const created = expected(await http('/api/tenants',{system:true,body:{slug,name:slug,email,password,displayName:slug}}),[201],'Provision tenant')
  const login = await http('/api/login',{body:{tenant:slug,email,password}})
  expected(login,[200],'Sign in admin')
  assert.ok(login.cookie?.startsWith('__Host-poutinev2='),'Missing scoped tenant cookie')
  const draft = expected(await http(collection,{cookie:login.cookie,body:{name:'Workflow run fixture',graph:graph('revision one')}}),[201],'Create draft')
  return {Id:created.id,Slug:slug,Cookie:login.cookie,Workflow:draft.id,Digest:draft.revision.digest}
}

async function post(account, body) {
  return http(path(account.Workflow)+'/runs',{cookie:account.Cookie,body})
}

async function list(account) {
  return expected(await http(path(account.Workflow)+'/runs',{cookie:account.Cookie}),[200],'Read run history').runs
}

function verify(record, body, digest, marker, expectedStatus, lastNode) {
  assert.ok(record.requestId===body.requestId && record.revision===body.expectedActive && record.digest===digest &&
    record.status===expectedStatus && record.trace.at(-1).nodeId===lastNode && !!record.createdAt,'Unexpected pinned run')
  assert.ok(!JSON.stringify(record).includes(marker) && !('fingerprint' in record) && !('variables' in record),'Run leaks synthetic input or fingerprint')
  for (const item of record.trace) assert.ok(Object.keys(item).every(key => ['nodeId','kind','exit'].includes(key)),'Trace has a disallowed field')
}

async function exercise() {
  const a=await enroll('a'), b=await enroll('b')
  const marker='private-'+randomUUID().replaceAll('-','')
  const body={requestId:randomUUID(),expectedActive:1,variables:{qaFlag:true,qaText:marker,qaNumber:31}}
  assert.deepEqual(await list(a), [])
  expected(await post(a,body),[409],'Unpublished revision')
  for (const account of [a,b]) expected(await http(path(account.Workflow)+'/publish',{cookie:account.Cookie,body:{expectedHead:1,expectedActive:0}}),[200],'Publish revision one')

  expected(await http(path(a.Workflow)+'/runs'),[401],'Anonymous history')
  expected(await http(path(a.Workflow)+'/runs',{cookie:b.Cookie}),[404],'Foreign history')
  expected(await http(path(a.Workflow)+'/runs',{cookie:b.Cookie,body}),[404],'Foreign run')
  const agentEmail='runs-agent@example.invalid', agentPassword='Runs!' + randomUUID()
  expected(await http('/api/admin/agents',{cookie:a.Cookie,body:{email:agentEmail,password:agentPassword,displayName:'Runs QA Agent'}}),[201],'Create agent')
  const agent=await http('/api/login',{body:{tenant:a.Slug,email:agentEmail,password:agentPassword}})
  expected(agent,[200],'Sign in agent')
  expected(await http(path(a.Workflow)+'/runs',{cookie:agent.cookie}),[403],'Wrong-role history')
  expected(await http(path(a.Workflow)+'/runs',{cookie:agent.cookie,body}),[403],'Wrong-role run')

  const responses=await Promise.all([post(a,body),post(a,body)])
  const first=expected(responses[0],[201],'Create run')
  assert.deepEqual(expected(responses[1],[201],'Concurrent exact replay'),first)
  verify(first,body,a.Digest,marker,'completed','yes')
  assert.equal((await list(a)).length,1)
  const bFirst=expected(await post(b,body),[201],'Equal request UUID in other tenant')
  verify(bFirst,body,b.Digest,marker,'completed','yes')
  assert.equal((await list(b)).length,1)
  expected(await post(a,{...body,variables:{...body.variables,qaFlag:false}}),[409],'Same request with changed input')
  const alternate=expected(await http(collection,{cookie:a.Cookie,body:{name:'Different fixture workflow',graph:graph('alternate')}}),[201],'Create alternate workflow')
  expected(await post({...a,Workflow:alternate.id},body),[409],'Same request with changed workflow')
  expected(await post(a,{...body,requestId:randomUUID(),variables:{'system.private':marker}}),[422],'Reserved variable')
  assert.equal((await list(a)).length,1)
  const errorBody={requestId:randomUUID(),expectedActive:1,variables:{qaText:marker}}
  const evaluationError=expected(await post(a,errorBody),[201],'Durable safe evaluation failure')
  verify(evaluationError,errorBody,a.Digest,marker,'evaluation_error','decide')

  const next=expected(await http(path(a.Workflow)+'/save',{cookie:a.Cookie,body:{expectedHead:1,graph:graph('revision two')}}),[200,201],'Save revision two')
  const racedBody={requestId:randomUUID(),expectedActive:1,variables:{qaFlag:false,qaText:marker}}
  const [publish,race]=await Promise.all([
    http(path(a.Workflow)+'/publish',{cookie:a.Cookie,body:{expectedHead:2,expectedActive:1}}),
    post(a,racedBody)
  ])
  assert.equal(expected(publish,[200],'Competing publish').active,2)
  if (race.status===201) verify(race.value,racedBody,a.Digest,marker,'completed','no')
  else expected(race,[409],'Run competing with publish')
  const reordered={...body,variables:{qaNumber:31,qaText:marker,qaFlag:true}}
  assert.deepEqual(expected(await post(a,reordered),[201],'Exact replay after publish'),first)
  expected(await post(a,{...body,requestId:randomUUID()}),[409],'Fresh stale run after publish')
  expected(await post(a,{...body,expectedActive:2}),[409],'Old request cannot retarget')

  const latestBody={requestId:randomUUID(),expectedActive:2,variables:{qaFlag:false,qaText:marker}}
  const latest=expected(await post(a,latestBody),[201],'Execute new active revision')
  verify(latest,latestBody,next.revision.digest,marker,'completed','no')
  const records=await list(a)
  assert.equal(records.length,race.status===201?4:3)
  assert.deepEqual(records.find(record=>record.requestId===first.requestId),first)
  assert.deepEqual(records[0],latest)
  return {a,b,marker,body,first,latest,records}
}

async function browser(state) {
  const leaf=new X509Certificate(Buffer.from(input.leaf,'base64'))
  const pin=createHash('sha256').update(leaf.publicKey.export({format:'der',type:'spki'})).digest('base64')
  const chrome=spawn('C:/Program Files/Google/Chrome/Application/chrome.exe',[
    '--headless=new','--no-first-run','--disable-background-networking','--disable-component-update',
    '--disable-default-apps','--disable-sync','--no-proxy-server',
    '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1',
    '--remote-debugging-port=0','--remote-debugging-address=127.0.0.1',
    '--ignore-certificate-errors-spki-list='+pin,'--user-data-dir='+input.profile,'about:blank'
  ],{stdio:'ignore',windowsHide:true})
  let socket
  async function until(check, label) {
    for (let attempt=0;attempt<60;attempt++) {
      try { const value=await check(); if (value) return value } catch {}
      await sleep(140)
    }
    throw new Error(label)
  }
  try {
    const port=await until(()=>Number(readFileSync(join(input.profile,'DevToolsActivePort'),'utf8').split('\n')[0]),'Chrome did not start.')
    const target=await until(async()=>{
      const data=await (await fetch('http://127.0.0.1:'+port+'/json/list')).json()
      return data.find(item=>item.type==='page')
    },'Chrome test page did not start.')
    socket=new WebSocket(target.webSocketDebuggerUrl)
    await until(()=>socket.readyState===WebSocket.OPEN,'Chrome session did not connect.')
    let id=0
    function call(method,params={}) {
      return new Promise((resolve,reject)=>{
        const next=++id
        const timer=setTimeout(()=>{socket.removeEventListener('message',receive);reject(new Error('Chrome command timed out.'))},3000)
        const receive=event=>{
          const reply=JSON.parse(event.data)
          if (reply.id!==next) return
          socket.removeEventListener('message',receive)
          clearTimeout(timer)
          if (reply.error) reject(new Error('Chrome command failed.'))
          else resolve(reply.result)
        }
        socket.addEventListener('message',receive)
        socket.send(JSON.stringify({id:next,method,params}))
      })
    }
    async function evaluate(expression) {
      const result=await call('Runtime.evaluate',{expression,returnByValue:true})
      if (result.exceptionDetails) throw new Error('Chrome evaluation failed.')
      return result.result.value
    }
    const [name,value]=state.a.Cookie.split('=')
    await call('Network.setCookie',{name,value,url:tenant,path:'/',secure:true,httpOnly:true,sameSite:'Strict'})
    await call('Page.navigate',{url:tenant})
    await until(()=>evaluate('!!document.querySelector("[data-section=workflows]") && !document.querySelector("[data-section=workflows]").hidden'),'No signed-in Workflows navigation.')
    await evaluate('document.querySelector("[data-section=workflows]").click()')
    const workflow=JSON.stringify(state.a.Workflow)
    await until(()=>evaluate('Array.from(document.querySelector("#open-workflow").elements.id.options).some(option=>option.value==='+workflow+')'),'Workflow fixture missing from browser library.')
    await evaluate('(()=>{const form=document.querySelector("#open-workflow");form.elements.id.value='+workflow+';form.requestSubmit()})()')
    await until(()=>evaluate('document.querySelector("#workflow-run-pin").textContent.includes("revision 2") && !document.querySelector("#workflow-run-history").hidden'),'Run history or current pin did not render.')
    const encoded=JSON.stringify(JSON.stringify({qaFlag:true,qaText:state.marker}))
    await evaluate('(()=>{const form=document.querySelector("#workflow-run-form");form.elements.variables.value='+encoded+';form.requestSubmit()})()')
    await until(()=>evaluate('document.querySelector("#workflow-run-result-digest").textContent.includes('+JSON.stringify(state.latest.digest)+') && document.querySelector("#workflow-run-trace li:last-child").textContent.includes("yes")'),'Safe trace did not render for a submitted browser run.')
    assert.ok(await evaluate('document.querySelector("#workflow-run-form").elements.variables.value==="{}" && !document.body.innerText.includes('+JSON.stringify(state.marker)+')'),'Submitted values did not clear or leaked into browser result.')
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false})
    assert.ok(await evaluate('document.documentElement.scrollWidth<=window.innerWidth+1'),'Workflow run UI overflows at 390 CSS pixels.')
    await call('Browser.close').catch(()=>{})
  } finally {
    if (socket?.readyState===WebSocket.OPEN) socket.close()
    if (chrome.exitCode===null) chrome.kill()
  }
}

async function main() {
  await ready()
  if (input.mode==='exercise') console.log(JSON.stringify(await exercise()))
  else if (input.mode==='restart') {
    const state=input.state
    assert.deepEqual(await list(state.a),state.records)
    assert.deepEqual(expected(await post(state.a,state.body),[201],'Exact historical replay after restart'),state.first)
  } else if (input.mode==='browser') await browser(input.state)
}
main().catch(error=>{ console.error(error.name==='AssertionError' ? error.message.split('\n')[0] : error.message); process.exitCode=1 })
'@ | Set-Content -LiteralPath $driver -Encoding ASCII
    $ca = Invoke-Kube -n $namespace get secret platform-tls -o 'jsonpath={.data.tls\.crt}'
    $secret = Invoke-Kube -n $namespace get secret platform-operator -o 'jsonpath={.data.token}'
    $operatorToken = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($secret))
    if ($Browser) { $tenantLeaf = Invoke-Kube -n $namespace get secret platform-tenant-tls -o 'jsonpath={.data.tls\.crt}' }
    Start-Tunnel platform-tenant 28443
    Start-Tunnel platform-system 28444
    $state = Invoke-Driver exercise
    Test-RunDatabase $state
    Write-Output 'Published run fences, simultaneous exact replay, competing publish, role and two-tenant isolation, and database privacy passed.'
    if ($RestartTenant) {
        $before = Get-TenantPod
        Stop-Tunnel platform-tenant
        Invoke-Kube -n $namespace delete pod $before.metadata.name --timeout=65s | Out-Null
        Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=70s | Out-Null
        $after = Get-TenantPod
        if ($after.metadata.uid -eq $before.metadata.uid -or $after.status.containerStatuses[0].imageID -ne $before.status.containerStatuses[0].imageID) {
            throw 'Expected a recreated tenant pod running the same image.'
        }
        Start-Tunnel platform-tenant 28443
        Invoke-Driver restart $state
        Write-Output 'Run history and exact replay stayed pinned after tenant pod restart.'
    }
    if ($Browser) {
        Invoke-Driver browser $state
        Write-Output 'Signed-in Chrome run, safe trace, and 390px layout passed.'
    }
} finally {
    foreach ($service in @('platform-tenant','platform-system')) { Stop-Tunnel $service }
    if (Test-Path -LiteralPath $scratch) {
        $resolved = (Resolve-Path -LiteralPath $scratch).Path
        $expectedRoot = (Resolve-Path -LiteralPath $runtime).Path.TrimEnd('\') + '\'
        if (!$resolved.StartsWith($expectedRoot,[StringComparison]::OrdinalIgnoreCase)) {
            throw 'Refusing to remove workflow QA scratch outside the V2 runtime directory.'
        }
        Remove-Item -LiteralPath $resolved -Recurse -Force -ErrorAction SilentlyContinue
    }
}
