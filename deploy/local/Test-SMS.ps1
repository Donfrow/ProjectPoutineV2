[CmdletBinding()]
param([switch] $Browser, [switch] $RestartTenant)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$node = (Get-Command node.exe -CommandType Application).Source
$run = 'sms-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,12)
$scratch = Join-Path $runtime $run
$driver = Join-Path $scratch 'sms.cjs'
$tunnels = @()

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=30s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes SMS QA failed for $($args[0])." }
}

function Start-Tunnel([string] $Service, [int] $Port) {
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $Port)
    try { $listener.Start() } catch { return } finally { $listener.Stop() }
    $command = @('--kubeconfig',('"{0}"' -f $kubeconfig),'--context',$context,'-n',$namespace,
        'port-forward','--address','127.0.0.1',"service/$Service","${Port}:8443")
    Start-Process -FilePath $kubectl -ArgumentList $command -WindowStyle Hidden -PassThru
}

function Invoke-Database([string] $Statement) {
    $shell = 'export PGPASSWORD=$POSTGRES_PASSWORD; exec psql -XAtq -v ON_ERROR_STOP=1 -h 127.0.0.1 -U $POSTGRES_USER -d $POSTGRES_DB'
    $result = $Statement | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace exec -i postgres-0 '--' sh -ec $shell
    if ($LASTEXITCODE -ne 0) { throw 'V2 synthetic SMS database verification failed.' }
    return $result
}

function Get-TenantPod {
    $pods = @((Invoke-Kube -n $namespace get pods -l 'app.kubernetes.io/name=platform-tenant' -o json |
        ConvertFrom-Json).items | Where-Object { !$_.metadata.deletionTimestamp })
    if ($pods.Count -ne 1 -or $pods[0].metadata.name -cnotmatch '^platform-tenant-[a-z0-9]+-[a-z0-9]+$' -or
        $pods[0].metadata.labels.'projectpoutine.version' -ne 'v2' -or !$pods[0].status.containerStatuses[0].ready) {
        throw 'Could not establish one Ready V2 tenant platform pod.'
    }
    return $pods[0]
}

function Get-ProtectedDependencies {
    $pods = (Invoke-Kube -n $namespace get pods -o json | ConvertFrom-Json).items
    $claims = (Invoke-Kube -n $namespace get pvc -o json | ConvertFrom-Json).items
    $identities = @(
        foreach ($pod in $pods) {
            if ($pod.metadata.labels.'app.kubernetes.io/name' -ne 'platform-tenant' -and
                $pod.status.phase -eq 'Running' -and !$pod.metadata.deletionTimestamp) {
                $containers = @($pod.status.containerStatuses | ForEach-Object { "$($_.name)=$($_.imageID):$($_.restartCount):$($_.ready)" })
                "$($pod.metadata.name)=$($pod.metadata.uid):$($containers -join ',')"
            }
        }
        foreach ($claim in $claims) {
            "PVC/$($claim.metadata.name)=$($claim.metadata.uid):$($claim.spec.volumeName):$($claim.status.phase)"
        }
    )
    if ($identities.Count -lt 4) { throw 'Could not fingerprint the protected V2 dependencies.' }
    return ($identities | Sort-Object) -join '|'
}

function Verify-DeliveryState($State) {
    foreach ($uuid in @($State.a.Id,$State.b.Id,$State.a.Queue,$State.b.Queue,$State.bindingA,$State.bindingB,
            $State.receiptA,$State.receiptB,$State.workA,$State.workB)) {
        if ($uuid -cnotmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$') { throw 'Invalid synthetic SMS UUID.' }
    }
    if ($State.a.Slug -cne "$run-a" -or $State.b.Slug -cne "$run-b" -or $State.subject -cne 'SMS') {
        throw 'Refusing SMS database assertions outside the exact synthetic tenants.'
    }
    $checks = @"
SELECT count(*)=2 AND bool_and(i.external_id='sms:'||r.id::text AND i.queue_id=r.queue_id AND i.subject='$($State.subject)')
FROM v2_sms.receipts AS r JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
WHERE (r.tenant_id,r.id,r.binding_id,i.id) IN (
 ('$($State.a.Id)'::uuid,'$($State.receiptA)'::uuid,'$($State.bindingA)'::uuid,'$($State.workA)'::uuid),
 ('$($State.b.Id)'::uuid,'$($State.receiptB)'::uuid,'$($State.bindingB)'::uuid,'$($State.workB)'::uuid));
SELECT count(*)=2 FROM v2_sms.receipts WHERE tenant_id IN ('$($State.a.Id)','$($State.b.Id)');
SELECT count(*)=1 AND bool_and(tenant_id='$($State.a.Id)' AND receipt_id='$($State.receiptA)')
  FROM v2_sms.receipt_conflicts WHERE tenant_id IN ('$($State.a.Id)','$($State.b.Id)');
SELECT count(*)=4 AND bool_and(c.relrowsecurity AND c.relforcerowsecurity)
FROM pg_class AS c JOIN pg_namespace AS n ON n.oid=c.relnamespace
WHERE n.nspname='v2_sms' AND c.relname IN ('bindings','binding_directory','receipts','receipt_conflicts');
SELECT NOT rolbypassrls AND NOT rolsuper FROM pg_roles WHERE rolname='v2_sms';
BEGIN;
SET LOCAL ROLE v2_sms;
SELECT count(*)=0 FROM v2_sms.receipts;
SET LOCAL app.current_tenant='$($State.a.Id)';
SELECT count(*)=1 FROM v2_sms.receipts;
SELECT count(*)=0 FROM v2_sms.receipts WHERE tenant_id='$($State.b.Id)';
COMMIT;
"@
    if ((@(Invoke-Database $checks) -join ',') -cne 't,t,t,t,t,t,t,t') {
        throw 'SMS one-receipt linkage, zero rejected side effects, or tenant DB role checks failed.'
    }
    $rewind = @"
BEGIN;
SELECT pg_advisory_xact_lock(hashtextextended('$($State.b.Id)'::uuid::text,963634));
UPDATE v2_sms.receipts AS r
SET interaction_id=NULL,attempts=0,next_attempt_at=clock_timestamp()
FROM v2_identity.tenants AS t,v2_routing.interactions AS i
WHERE t.id=r.tenant_id AND t.slug='$($State.b.Slug)' AND r.tenant_id='$($State.b.Id)'
  AND r.id='$($State.receiptB)' AND r.binding_id='$($State.bindingB)' AND r.queue_id='$($State.b.Queue)'
  AND r.interaction_id='$($State.workB)' AND i.id=r.interaction_id AND i.tenant_id=r.tenant_id
  AND i.external_id='sms:$($State.receiptB)' AND i.subject='$($State.subject)' AND i.state='pending'
RETURNING r.id;
COMMIT;
"@
    if (@(Invoke-Database $rewind | Where-Object { $_ -ceq $State.receiptB }).Count -ne 1) {
        throw 'The guarded synthetic work link was not rewound.'
    }
    $read = @"
SELECT CASE WHEN
   (SELECT interaction_id FROM v2_sms.receipts WHERE tenant_id='$($State.b.Id)' AND id='$($State.receiptB)')='$($State.workB)'::uuid
   AND (SELECT count(*) FROM v2_routing.interactions WHERE tenant_id='$($State.b.Id)' AND external_id='sms:$($State.receiptB)')=1
THEN 'ok' ELSE 'waiting' END;
"@
    for ($i=0; $i -lt 36; $i++) {
        if ((Invoke-Database $read) -ceq 'ok') {
            Write-Output 'SMS FORCE RLS and protected content verified. Rewound synthetic link repaired to its original Router interaction.'
            return
        }
        Start-Sleep -Milliseconds 350
    }
    throw 'The synthetic SMS receipt failed to recover its canonical Router link.'
}

if ((Invoke-Kube config current-context) -ne $context -or
    (Invoke-Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to run SMS QA outside the dedicated V2 local cluster.'
}
New-Item -ItemType Directory -Path $scratch | Out-Null
try {
    @'
const assert=require('node:assert/strict')
const {randomUUID,createHash,createHmac,X509Certificate}=require('node:crypto')
const {readFileSync}=require('node:fs')
const {request}=require('node:https')
const {spawn}=require('node:child_process')
const {join}=require('node:path')
const {setTimeout:sleep}=require('node:timers/promises')
const input=JSON.parse(readFileSync(0,'utf8'))
const tenant='https://localhost:28443'
const system='https://127.0.0.1:28444'
const bindings='/api/admin/sms/bindings'
const ca=Buffer.from(input.ca,'base64')
const address='lab-account'
const destination='lab-destination'
const sender='lab-sender'
const marker='sms-private-'+input.run
const text='Synthetic <em>'+marker+'</em>'

function http(route,{body,raw=body===undefined?undefined:JSON.stringify(body),headers={},cookie,operator=false}={}) {
  return new Promise(resolve=>{
    const url=new URL(route,operator?system:tenant)
    const fields={Accept:'application/json'}
    if(cookie) fields.Cookie=cookie
    if(operator) fields.Authorization='Bearer '+input.operator
    if(raw!==undefined) Object.assign(fields,{Origin:url.origin,'Content-Type':'application/json','Content-Length':Buffer.byteLength(raw)},headers)
    const req=request(url,{ca,method:raw===undefined?'GET':'POST',headers:fields},res=>{
      let text=''
      res.setEncoding('utf8')
      res.on('data',part=>{text+=part})
      res.on('end',()=>{
        let value
        try {value=JSON.parse(text)} catch {}
        resolve({status:res.statusCode,value,cookie:res.headers['set-cookie']?.[0]?.split(';')[0],cache:res.headers['cache-control']})
      })
    })
    req.on('error',()=>resolve({status:0}))
    req.setTimeout(8000,()=>req.destroy())
    req.end(raw)
  })
}

function expect(response,codes,scenario) {
  assert.ok(codes.includes(response.status),scenario+' got HTTP '+response.status+' expected '+codes.join('/'))
  return response.value
}

async function waitFor(check,label) {
  for(let i=0;i<55;i++) {
    const value=await check()
    if(value) return value
    await sleep(200)
  }
  throw new Error(label)
}

async function browserWait(check,label) {
  return waitFor(async()=>{try{return await check()}catch{return false}},label)
}

async function agent(slug,cookie,label,queue) {
  const email='agent-'+label+'@example.invalid', password='SMS!'+randomUUID()
  const created=expect(await http('/api/admin/agents',{cookie,body:{email,password,displayName:'SMS '+label}}),[201],'Create synthetic Agent')
  if(queue) expect(await http('/api/admin/members',{cookie,body:{agentId:created.id,queueId:queue}}),[200],'Assign synthetic Agent')
  const login=await http('/api/login',{body:{tenant:slug,email,password}})
  expect(login,[200],'Sign in synthetic Agent')
  return login.cookie
}

async function enroll(suffix) {
  const slug=input.run+'-'+suffix,email='admin@example.invalid',password='SMS!'+randomUUID()
  const created=expect(await http('/api/tenants',{operator:true,body:{slug,name:slug,email,password,displayName:slug}}),[201],'Provision tenant')
  const login=await http('/api/login',{body:{tenant:slug,email,password}})
  expect(login,[200],'Sign in synthetic Admin')
  assert.ok(login.cookie?.startsWith('__Host-poutinev2='))
  const queue=expect(await http('/api/admin/queues',{cookie:login.cookie,body:{name:'SMS queue '+suffix}}),[201],'Create SMS queue')
  return {Id:created.id,Slug:slug,Queue:queue.id,Admin:login.cookie,Agent:await agent(slug,login.cookie,'assigned',queue.id)}
}

async function bind(account) {
  const response=await http(bindings,{cookie:account.Admin,body:{queueId:account.Queue,account:address,destination}})
  const value=expect(response,[201],'Create synthetic SMS binding')
  assert.match(value.signingKey,/^[0-9a-f]{64}$/)
  assert.equal(value.binding.queueId,account.Queue)
  assert.equal(value.binding.account,address)
  assert.equal(value.binding.destination,destination)
  assert.equal(value.path,'/api/local/sms/'+value.binding.id)
  return value
}

function now() {return Math.floor(Date.now()/1000)}

function fixture(binding,data,{timestamp=now(),signedRaw,raw=JSON.stringify(data),path=binding.path,
    signedPath=path,signingKey=binding.signingKey,origin=tenant,overrideSignature}={}) {
  const signature=createHmac('sha256',Buffer.from(signingKey,'hex'))
    .update('sms-fixture/v1\nPOST\n'+signedPath+'\n'+timestamp+'\n').update(signedRaw??raw).digest('hex')
  return http(path,{raw,headers:{Origin:origin,'X-Poutine-Timestamp':String(timestamp),'X-Poutine-Signature':overrideSignature??signature}})
}

async function workFor(account) {
  return waitFor(async()=>{
    const admin=expect(await http('/api/admin',{cookie:account.Admin}),[200],'Read owned queue')
    const work=(admin.interactions??[]).filter(item=>item.queueId===account.Queue)
    assert.ok(work.length<=1,'SMS produced multiple canonical Router interactions')
    return work[0]
  },'Canonical Router intake did not appear for SMS.')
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
  chrome.on('error',()=>{})
  let socket
  try {
    const port=await browserWait(()=>Number(readFileSync(join(input.profile,'DevToolsActivePort'),'utf8').split('\n')[0]),'Chrome did not start.')
    const target=await browserWait(async()=>{
      const data=await (await fetch('http://127.0.0.1:'+port+'/json/list')).json()
      return data.find(item=>item.type==='page')
    },'Chrome test page did not start.')
    socket=new WebSocket(target.webSocketDebuggerUrl)
    await browserWait(()=>socket.readyState===WebSocket.OPEN,'Chrome session did not connect.')
    let id=0
    function call(method,params={}) {
      return new Promise((resolve,reject)=>{
        const next=++id
        const timer=setTimeout(()=>{socket.removeEventListener('message',receive);reject(new Error('Chrome command timed out.'))},3000)
        const receive=event=>{
          const reply=JSON.parse(event.data)
          if(reply.id!==next) return
          socket.removeEventListener('message',receive)
          clearTimeout(timer)
          if(reply.error) reject(new Error('Chrome command failed.'))
          else resolve(reply.result)
        }
        socket.addEventListener('message',receive)
        socket.send(JSON.stringify({id:next,method,params}))
      })
    }
    async function evaluate(expression) {
      const result=await call('Runtime.evaluate',{expression,returnByValue:true})
      if(result.exceptionDetails) throw new Error('Chrome evaluation failed.')
      return result.result.value
    }
    async function signIn(cookie) {
      const [name,value]=cookie.split('=')
      await call('Network.setCookie',{name,value,url:tenant,path:'/',secure:true,httpOnly:true,sameSite:'Strict'})
      await call('Page.navigate',{url:tenant})
    }
    await signIn(state.Admin)
    await browserWait(()=>evaluate('!!document.querySelector("[data-section=local-sms]")'),'Local SMS Admin navigation did not render.')
    await evaluate('document.querySelector("[data-section=local-sms]").click()')
    await browserWait(()=>evaluate('document.querySelector("#sms-binding-rows").innerText.includes("lab-account")'),'Local SMS directory did not render.')
    const queue=JSON.stringify(state.Queue)
    await evaluate('(()=>{const form=document.querySelector("#sms-binding-form");form.elements.queueId.value='+queue+';form.elements.account.value="lab-browser";form.elements.destination.value="lab-browser-destination";form.requestSubmit()})()')
    await browserWait(()=>evaluate('!document.querySelector("#sms-signing-details").hidden && document.querySelector("#sms-signing-key").value.length===64'),'Admin one-time signing key did not appear on creation.')
    await evaluate('document.querySelector("[data-section=agents]").click();document.querySelector("[data-section=local-sms]").click()')
    await browserWait(()=>evaluate('document.querySelector("#sms-binding-rows").innerText.includes("lab-browser")'),'Browser binding was not retained.')
    assert.ok(await evaluate('document.querySelector("#sms-signing-details").hidden && document.querySelector("#sms-signing-key").value===""'),
      'Signing key remained after navigation.')
    await signIn(state.Agent)
    await browserWait(()=>evaluate('!document.querySelector("#agent-sms").hidden && document.querySelector("#agent-sms-text").textContent==='+JSON.stringify(text)),'Assigned Agent SMS text did not render.')
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false})
    assert.ok(await evaluate('!document.querySelector("#agent-sms-text em") && document.documentElement.scrollWidth<=window.innerWidth+1'),
      'SMS content was interpreted as HTML or overflowed the narrow viewport.')
    await call('Browser.close').catch(()=>{})
  } finally {
    if(socket?.readyState===WebSocket.OPEN) socket.close()
    if(chrome.exitCode===null) chrome.kill()
  }
}

async function main() {
  await waitFor(async()=>(await http('/healthz')).status===204 && (await http('/healthz',{operator:true})).status===204,
    'V2 HTTPS endpoints did not become Ready.')
  const a=await enroll('a'),b=await enroll('b')
  const unassigned=await agent(a.Slug,a.Admin,'unassigned')
  expect(await http(bindings),[401],'Anonymous binding list')
  expect(await http(bindings,{cookie:a.Agent}),[403],'Wrong-role binding list')
  expect(await http(bindings,{cookie:a.Admin,body:{queueId:b.Queue,account:address,destination}}),[404],'Foreign queue binding')
  const bindingA=await bind(a),bindingB=await bind(b)
  assert.notEqual(bindingA.signingKey,bindingB.signingKey)
  for(const [owner,binding] of [[a,bindingA],[b,bindingB]]) {
    const directory=expect(await http(bindings,{cookie:owner.Admin}),[200],'List own binding')
    assert.deepEqual(directory.bindings.map(item=>item.id),[binding.binding.id])
    assert.ok(!JSON.stringify(directory).includes(binding.signingKey) && !('signingKey' in directory.bindings[0]))
  }
  const first={account:address,destination,deliveryId:'shared-'+input.run,sender,text}
  const rejected={...first,deliveryId:'rejected-'+input.run}
  expect(await fixture(bindingA,rejected,{timestamp:now()-600}),[401],'Stale signature')
  expect(await fixture(bindingA,rejected,{timestamp:now()+600}),[401],'Future signature')
  expect(await fixture(bindingA,rejected,{signingKey:bindingB.signingKey}),[401],'Other binding key')
  expect(await fixture(bindingA,rejected,{signedRaw:JSON.stringify(rejected)+' '}),[401],'Body bytes differ from signature')
  expect(await fixture(bindingA,rejected,{signedPath:bindingB.path}),[401],'Wrong signed path')
  expect(await fixture(bindingA,rejected,{origin:'https://invalid.example'}),[403],'Wrong Origin')
  expect(await fixture(bindingA,{...rejected,account:'lab-other-account'}),[404,422],'Signed wrong account')
  expect(await fixture(bindingA,{...rejected,destination:'lab-other-destination'}),[404,422],'Signed wrong destination')
  expect(await http('/api/admin/interactions',{cookie:a.Admin,body:{queueId:a.Queue,externalId:'SMS:'+randomUUID(),subject:'Reserved'}}),[400,422],'Reserved ordinary intake ID')
  const timestamp=now()-1
  const deliveries=await Promise.all(Array.from({length:4},()=>fixture(bindingA,first,{timestamp})))
  const receiptA=expect(deliveries[0],[202],'Canonical signed receipt').id
  assert.ok(receiptA)
  for(const delivery of deliveries) assert.equal(expect(delivery,[202],'Concurrent exact delivery').id,receiptA)
  const reordered=JSON.stringify({text,sender,deliveryId:first.deliveryId,destination,account:address})
  assert.equal(expect(await fixture(bindingA,first,{raw:reordered,timestamp:timestamp+1}),[202],'Re-signed semantic replay').id,receiptA)
  expect(await fixture(bindingA,{...first,text:'conflict-'+marker}),[409],'Conflicting delivery')
  const receiptB=expect(await fixture(bindingB,first),[202],'Same delivery ID in different tenant binding').id
  assert.ok(receiptB && receiptA!==receiptB)
  const workA=await workFor(a),workB=await workFor(b)
  assert.ok(workA.id && workB.id!==workA.id && workA.subject===workB.subject && !workA.subject.includes(marker))
  const agentPath='/api/agent/sms/'+workA.id
  expect(await http(agentPath,{cookie:a.Agent}),[404],'Agent cannot read pending SMS')
  expect(await http('/api/agent/availability',{cookie:a.Agent,body:{available:true}}),[200],'Agent ready')
  const offer=expect(await http('/api/agent/next',{cookie:a.Agent,body:{}}),[200],'Offer canonical SMS').work
  assert.equal(offer.id,workA.id)
  expect(await http(agentPath,{cookie:a.Agent}),[404],'Agent cannot read offered SMS')
  const active=expect(await http('/api/agent/accept',{cookie:a.Agent,body:{id:offer.id,revision:offer.revision}}),[200],'Accept local SMS').work
  const message=expect(await http(agentPath,{cookie:a.Agent}),[200],'Read assigned active SMS')
  assert.equal(message.sender,sender)
  assert.equal(message.text,text)
  expect(await http(agentPath,{cookie:a.Admin}),[403],'Admin cannot read Agent-only SMS')
  expect(await http(agentPath,{cookie:unassigned}),[404],'Unassigned Agent cannot read SMS')
  expect(await http(agentPath,{cookie:b.Agent}),[404],'Foreign Agent cannot read SMS')
  if(input.leaf) await browser(a)
  const wrapped=expect(await http('/api/agent/wrap',{cookie:a.Agent,body:{id:active.id,revision:active.revision}}),[200],'Wrap active SMS').work
  expect(await http(agentPath,{cookie:a.Agent}),[404],'Wrapped SMS access revoked')
  expect(await http('/api/agent/complete',{cookie:a.Agent,body:{id:wrapped.id,revision:wrapped.revision}}),[200],'Complete local SMS')
  await waitFor(async()=>{
    const history=expect(await http('/api/admin/history',{cookie:a.Admin}),[200],'Read Admin history')
    assert.ok(!JSON.stringify(history).includes(marker) && !JSON.stringify(history).includes(sender) &&
      !JSON.stringify(history).includes(bindingA.signingKey),'SMS content, sender or key leaked into history')
    return history.events.some(event=>event.interactionId===workA.id && event.kind==='interaction.completed')
  },'History did not project the completed canonical SMS interaction.')
  console.log(JSON.stringify({
    a:{Id:a.Id,Slug:a.Slug,Queue:a.Queue},b:{Id:b.Id,Slug:b.Slug,Queue:b.Queue},marker,subject:workA.subject,
    bindingA:bindingA.binding.id,bindingB:bindingB.binding.id,receiptA,receiptB,workA:workA.id,workB:workB.id,
    ...(input.restart?{restart:{cookie:b.Agent,admin:b.Admin,binding:{path:bindingB.path,signingKey:bindingB.signingKey},first}}:{})
  }))
}

async function verifyRestart(state) {
  const {cookie,admin,binding,first}=state.restart
  await waitFor(async()=>(await http('/healthz')).status===204,'V2 tenant HTTPS endpoint did not recover.')
  if(input.mode==='prepare') {
    expect(await http('/api/agent/availability',{cookie,body:{available:true}}),[200],'Prepare repaired fixture Agent')
    const offer=expect(await http('/api/agent/next',{cookie,body:{}}),[200],'Offer repaired SMS').work
    assert.equal(offer.id,state.workB)
    expect(await http('/api/agent/accept',{cookie,body:{id:offer.id,revision:offer.revision}}),[200],'Accept repaired SMS')
  } else {
    assert.equal(expect(await fixture(binding,first),[202],'Re-signed delivery after process restart').id,state.receiptB)
    const work=await workFor({Admin:admin,Queue:state.b.Queue})
    assert.equal(work.id,state.workB)
    assert.equal(work.state,'active')
  }
  const snapshot=expect(await http('/api/agent',{cookie}),[200],'Read repaired fixture active assignment')
  assert.equal(snapshot.work.id,state.workB)
  assert.equal(snapshot.work.state,'active')
  const message=expect(await http('/api/agent/sms/'+state.workB,{cookie}),[200],'Read repaired fixture active evidence')
  assert.equal(message.sender,first.sender)
  assert.equal(message.text,first.text)
}

const action=input.mode?verifyRestart(input.state):main()
action.catch(error=>{console.error(error.name==='AssertionError'?error.message.split('\n')[0]:error.message);process.exitCode=1})
'@ | Set-Content -LiteralPath $driver -Encoding ASCII
    $ca = Invoke-Kube -n $namespace get secret platform-tls -o 'jsonpath={.data.tls\.crt}'
    $secret = Invoke-Kube -n $namespace get secret platform-operator -o 'jsonpath={.data.token}'
    $operatorToken = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($secret))
    $arguments = @{run=$run;ca=$ca;operator=$operatorToken;profile=(Join-Path $scratch 'chrome');restart=[bool]$RestartTenant}
    if ($Browser) { $arguments.leaf = Invoke-Kube -n $namespace get secret platform-tenant-tls -o 'jsonpath={.data.tls\.crt}' }
    $tenantTunnel = Start-Tunnel platform-tenant 28443
    $tunnels += $tenantTunnel
    $tunnels += Start-Tunnel platform-system 28444
    $output = $arguments | ConvertTo-Json -Compress | & $node $driver
    if ($LASTEXITCODE -ne 0) { throw 'Independent V2 synthetic SMS HTTPS verification failed.' }
    $state = $output | ConvertFrom-Json
    Verify-DeliveryState $state
    if ($state.marker -cnotmatch '^sms-private-sms-qa-[a-f0-9]{12}$') { throw 'Unexpected synthetic log scan marker.' }
    if ((Invoke-Kube -n $namespace logs deployment/platform-tenant --since=10m | Out-String).Contains($state.marker)) {
        throw 'Synthetic SMS content leaked into V2 platform logs.'
    }
    Write-Output 'Signed delivery, stale/path/body and tenant refusals, concurrent exact replay, conflict, Agent lifecycle, and content-free history passed.'
    if ($Browser) { Write-Output 'Chrome verified one-time Admin key display and literal Agent SMS rendering at 390 CSS pixels.' }
    if ($RestartTenant) {
        if (!$tenantTunnel -or $tenantTunnel.HasExited) { throw 'Restart verification requires its own active V2 tenant port-forward.' }
        $restart = @{run=$run;ca=$ca;state=$state;mode='prepare'}
        $restart | ConvertTo-Json -Depth 20 -Compress | & $node $driver
        if ($LASTEXITCODE -ne 0) { throw 'Could not prepare the repaired V2 fixture for restart.' }
        $before = Get-TenantPod
        $dependencies = Get-ProtectedDependencies
        Stop-Process -Id $tenantTunnel.Id
        Invoke-Kube -n $namespace delete pod $before.metadata.name --timeout=60s | Out-Null
        Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=60s | Out-Null
        $after = Get-TenantPod
        if ($before.metadata.uid -eq $after.metadata.uid -or
            $before.status.containerStatuses[0].imageID -ne $after.status.containerStatuses[0].imageID) {
            throw 'Expected a recreated V2 tenant pod running the same image.'
        }
        $tenantTunnel = Start-Tunnel platform-tenant 28443
        if (!$tenantTunnel) { throw 'Could not reopen the V2 tenant port after verification restart.' }
        $tunnels += $tenantTunnel
        $restart.mode = 'verify'
        $restart | ConvertTo-Json -Depth 20 -Compress | & $node $driver
        if ($LASTEXITCODE -ne 0) { throw 'V2 SMS retrieval or signature replay failed after restart.' }
        if ((Get-ProtectedDependencies) -cne $dependencies) { throw 'Protected V2 dependencies changed during the tenant restart.' }
        Write-Output 'Tenant pod restart preserved signed replay identity, the same active Router interaction and Agent evidence. Other V2 pods and PVC identities matched.'
    }
} finally {
    foreach ($process in $tunnels) {
        if ($process -and !$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
    }
    if (Test-Path -LiteralPath $scratch) {
        $resolved = (Resolve-Path -LiteralPath $scratch).Path
        $expectedRoot = (Resolve-Path -LiteralPath $runtime).Path.TrimEnd('\') + '\'
        if (!$resolved.StartsWith($expectedRoot,[StringComparison]::OrdinalIgnoreCase)) {
            throw 'Refusing to remove SMS QA scratch outside the V2 runtime directory.'
        }
        Remove-Item -LiteralPath $resolved -Recurse -Force -ErrorAction SilentlyContinue
    }
}
