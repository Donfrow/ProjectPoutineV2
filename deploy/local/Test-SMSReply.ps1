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
$run = 'smsreply-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,10)
$scratch = Join-Path $runtime $run
$driver = Join-Path $scratch 'sms-reply.cjs'
$tunnels = @()
$paused = $false

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=45s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes SMS reply QA failed for $($args[0])." }
}

function Start-Tunnel([string] $Service, [int] $Port) {
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $Port)
    try { $listener.Start() } catch { return } finally { $listener.Stop() }
    $command = @('--kubeconfig',('"{0}"' -f $kubeconfig),'--context',$context,'-n',$namespace,'port-forward',
        '--address','127.0.0.1',"service/$Service","${Port}:8443")
    Start-Process -FilePath $kubectl -ArgumentList $command -WindowStyle Hidden -PassThru
}

function Invoke-Database([string] $Statement) {
    $shell = 'export PGPASSWORD=$POSTGRES_PASSWORD; exec psql -XAtq -v ON_ERROR_STOP=1 -h 127.0.0.1 -U $POSTGRES_USER -d $POSTGRES_DB'
    $result = $Statement | & $kubectl --kubeconfig $kubeconfig --context $context -n $namespace exec -i postgres-0 '--' sh -ec $shell
    if ($LASTEXITCODE -ne 0) { throw 'V2 synthetic SMS reply database verification failed.' }
    return $result
}

function Get-TenantPods {
    return @((Invoke-Kube -n $namespace get pods -l 'app.kubernetes.io/name=platform-tenant' -o json |
        ConvertFrom-Json).items)
}

function Get-ProtectedDependencies {
    $pods = (Invoke-Kube -n $namespace get pods -o json | ConvertFrom-Json).items
    $claims = (Invoke-Kube -n $namespace get pvc -o json | ConvertFrom-Json).items
    $identities = @(
        foreach ($pod in $pods) {
            if ($pod.metadata.labels.'app.kubernetes.io/name' -ne 'platform-tenant' -and $pod.status.phase -eq 'Running') {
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

function Assert-Fixture($State) {
    foreach ($uuid in @($State.a.id,$State.a2.id,$State.b.id,$State.a.queue,$State.a2.queue,$State.id,
            $State.primary.receipt,$State.primary.work,$State.primary.binding,$State.stopReceipt,$State.request.requestId,
            $State.race.requestId,$State.race.work)) {
        if ($uuid -cnotmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$') { throw 'Invalid SMS reply fixture UUID.' }
    }
    if ($State.a.slug -cne "$run-a" -or $State.b.slug -cne "$run-b" -or $State.a2.id -cne $State.a.id -or
        $State.marker -cne "private-$run" -or $State.request.revision -notmatch '^[1-9][0-9]{0,5}$') {
        throw 'Refusing to inspect or change a non-QA SMS reply fixture.'
    }
}

function Get-MailboxId($State) {
    $result = @(Invoke-Database @"
SELECT m.id
  FROM v2_sms.reply_mailbox AS m JOIN v2_sms.reply_intents AS i ON (i.tenant_id,i.id)=(m.tenant_id,m.intent_id)
 WHERE m.tenant_id='$($State.a.id)' AND m.intent_id='$($State.id)'
   AND i.interaction_id='$($State.primary.work)' AND i.request_id='$($State.request.requestId)'
   AND i.status='received' AND m.sender='lab-destination' AND m.recipient='lab-sender';
"@)
    if ($result.Count -ne 1 -or $result[0] -cnotmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' -or $result[0] -ceq $State.id) {
        throw 'Expected one distinct local mailbox effect using exactly the verified reversed fixture addresses.'
    }
    return $result[0]
}

function Verify-StoredEffects($State) {
    $raceRows = if ($State.race.accepted) { 1 } else { 0 }
    $checks = @"
SELECT count(*)=1 AND bool_and(m.id='$($State.mailbox)' AND r.status='received')
  FROM v2_sms.reply_intents AS r LEFT JOIN v2_sms.reply_mailbox AS m ON (m.tenant_id,m.intent_id)=(r.tenant_id,r.id)
 WHERE r.tenant_id='$($State.a.id)' AND r.id='$($State.id)' AND r.request_id='$($State.request.requestId)'
   AND r.receipt_id='$($State.primary.receipt)' AND r.interaction_id='$($State.primary.work)';
SELECT count(*)=1 FROM v2_sms.receipts WHERE tenant_id='$($State.a.id)' AND id='$($State.stopReceipt)'
  AND kind='stop' AND interaction_id IS NULL;
SELECT count(*)=1 FROM v2_sms.reply_suppressions WHERE tenant_id='$($State.a.id)'
  AND binding_id='$($State.primary.binding)' AND sender='lab-sender' AND receipt_id='$($State.stopReceipt)';
SELECT count(*)=$raceRows AND COALESCE(bool_and((m.id IS NOT NULL AND r.status='received') OR
  (m.id IS NULL AND r.status='blocked' AND r.reason='assignment')),true)
  FROM v2_sms.reply_intents AS r LEFT JOIN v2_sms.reply_mailbox AS m ON (m.tenant_id,m.intent_id)=(r.tenant_id,r.id)
 WHERE r.tenant_id='$($State.a.id)' AND r.interaction_id='$($State.race.work)' AND r.request_id='$($State.race.requestId)';
SELECT count(*)=4 AND bool_and(c.relrowsecurity AND c.relforcerowsecurity)
  FROM pg_class AS c JOIN pg_namespace AS n ON c.relnamespace=n.oid
 WHERE n.nspname='v2_sms' AND c.relname IN ('reply_intents','reply_suppressions','reply_safety','reply_mailbox');
BEGIN;
SET LOCAL ROLE v2_sms;
SELECT count(*)=0 FROM v2_sms.reply_mailbox;
SET LOCAL app.current_tenant='$($State.b.id)';
SELECT count(*)=0 FROM v2_sms.reply_mailbox WHERE id='$($State.mailbox)';
COMMIT;
"@
    for ($attempt=0;$attempt -lt 24;$attempt++) {
        if ((@(Invoke-Database $checks) -join ',') -ceq 't,t,t,t,t,t,t') { return }
        Start-Sleep -Milliseconds 250
    }
    throw 'V2 reply effect, STOP isolation, race outcome, or RLS assertions failed.'
}

function Rewind-Finalization($State) {
    $sql = @"
BEGIN;
SELECT pg_advisory_xact_lock(hashtextextended('$($State.a.id)'::uuid::text,963634));
UPDATE v2_sms.reply_intents AS r SET status='queued'
 FROM v2_sms.reply_mailbox AS m, v2_sms.receipts AS receipt, v2_sms.reply_suppressions AS s,
      v2_routing.interactions AS i, v2_identity.tenants AS t
 WHERE t.id=r.tenant_id AND t.slug='$($State.a.slug)' AND r.tenant_id='$($State.a.id)'
   AND (m.tenant_id,m.intent_id)=(r.tenant_id,r.id) AND m.id='$($State.mailbox)'
   AND (receipt.tenant_id,receipt.id)=(r.tenant_id,r.receipt_id) AND receipt.id='$($State.primary.receipt)'
   AND (s.tenant_id,s.binding_id,s.sender)=(receipt.tenant_id,receipt.binding_id,receipt.sender)
   AND s.receipt_id='$($State.stopReceipt)' AND receipt.binding_id='$($State.primary.binding)'
   AND i.tenant_id=r.tenant_id AND i.id=r.interaction_id AND i.id='$($State.primary.work)'
   AND i.external_id='sms:$($State.primary.receipt)' AND i.state='active' AND i.revision='$($State.request.revision)'
   AND i.assigned_agent_id=r.agent_id AND r.id='$($State.id)' AND r.request_id='$($State.request.requestId)'
   AND r.status='received' AND r.reason IS NULL
 RETURNING r.id;
COMMIT;
"@
    if (@(Invoke-Database $sql | Where-Object { $_ -ceq $State.id }).Count -ne 1) {
        throw 'Did not reproduce the exact synthetic mailbox-to-finalizer gap.'
    }
}

function Seed-QueuedAfterStop($State) {
    if ($State.beforeEffectRequest -cnotmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$') {
        throw 'Invalid synthetic STOP-before-effect request UUID.'
    }
    $sql = @"
BEGIN;
SELECT pg_advisory_xact_lock(hashtextextended('$($State.a.id)'::uuid::text,963634));
SET LOCAL app.current_tenant='$($State.a.id)';
SET LOCAL ROLE v2_sms;
INSERT INTO v2_sms.reply_intents (tenant_id,receipt_id,interaction_id,agent_id,request_id,route_revision,body)
SELECT r.tenant_id,r.id,i.id,i.assigned_agent_id,'$($State.beforeEffectRequest)',i.revision,'Synthetic queued reply awaiting consent check'
  FROM v2_sms.receipts AS r JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
  JOIN v2_sms.reply_suppressions AS s ON (s.tenant_id,s.binding_id,s.sender)=(r.tenant_id,r.binding_id,r.sender)
 WHERE r.tenant_id='$($State.a.id)' AND r.id='$($State.primary.receipt)' AND r.binding_id='$($State.primary.binding)'
   AND s.sender='lab-sender' AND r.kind='message' AND i.id='$($State.primary.work)'
   AND i.external_id='sms:$($State.primary.receipt)' AND i.state='active' AND i.revision='$($State.request.revision)'
RETURNING request_id;
COMMIT;
"@
    if (@(Invoke-Database $sql | Where-Object { $_ -ceq $State.beforeEffectRequest }).Count -ne 1) {
        throw 'Did not stage exactly one queued synthetic intent behind an existing signed STOP.'
    }
}

function Verify-SafetyEvidence($State) {
    foreach ($uuid in @($State.overflow.tenant,$State.overflow.sourceBinding,$State.overflow.activeWork)) {
        if ($uuid -cnotmatch '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$') { throw 'Invalid SMS overflow fixture UUID.' }
    }
    if ($State.overflow.slug -cne "$run-cap" -or $State.overflow.tenant -in @($State.a.id,$State.b.id)) {
        throw 'SMS overflow checks must be exclusive to the fresh cap tenant.'
    }
    $sql = @"
SELECT count(*)=250 AND bool_and(kind='stop' AND interaction_id IS NULL AND sender ~ '^lab-cap-[0-9]+$')
  FROM v2_sms.receipts WHERE tenant_id='$($State.overflow.tenant)' AND binding_id='$($State.overflow.sourceBinding)';
SELECT count(*)=1 AND bool_and(tenant_id='$($State.overflow.tenant)' AND stopped_at IS NOT NULL)
  FROM v2_sms.reply_safety WHERE tenant_id IN ('$($State.a.id)','$($State.b.id)','$($State.overflow.tenant)');
SELECT count(*)=0 FROM v2_sms.reply_intents WHERE tenant_id='$($State.overflow.tenant)'
  AND interaction_id='$($State.overflow.activeWork)';
SELECT count(*)=1 AND bool_and(i.status='blocked' AND i.reason='policy' AND m.id IS NULL)
  FROM v2_sms.reply_intents AS i LEFT JOIN v2_sms.reply_mailbox AS m ON (m.tenant_id,m.intent_id)=(i.tenant_id,i.id)
 WHERE i.tenant_id='$($State.a.id)' AND i.request_id='$($State.beforeEffectRequest)' AND i.interaction_id='$($State.primary.work)';
"@
    if ((@(Invoke-Database $sql) -join ',') -cne 't,t,t,t') {
        throw 'Consent-before-effect or fail-closed cap evidence did not match the exact synthetic fixtures.'
    }
}

if ((Invoke-Kube config current-context) -ne $context -or
    (Invoke-Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to verify SMS replies outside the dedicated V2 local cluster.'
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
const tenant='https://localhost:28443',system='https://127.0.0.1:28444'
const bindings='/api/admin/sms/bindings',sender='lab-sender',marker='private-'+input.run
const ca=Buffer.from(input.ca,'base64')

function http(route,{body,raw=body===undefined?undefined:JSON.stringify(body),headers={},cookie,operator=false}={}) {
  return new Promise(resolve=>{
    const url=new URL(route,operator?system:tenant),fields={Accept:'application/json'}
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
        resolve({status:res.statusCode,value,cookie:res.headers['set-cookie']?.[0]?.split(';')[0]})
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

async function waitFor(check,label,browser=false) {
  for(let attempt=0;attempt<60;attempt++) {
    try {const value=await check();if(value)return value} catch(error){if(!browser)throw error}
    await sleep(180)
  }
  throw new Error(label)
}

async function ready(tenantOnly=false) {
  await waitFor(async()=>(await http('/healthz')).status===204 && (tenantOnly || (await http('/healthz',{operator:true})).status===204),'V2 HTTPS endpoints did not become Ready.')
}

async function enroll(suffix) {
  const slug=input.run+'-'+suffix,email='admin@example.invalid',password='SMSReply!'+randomUUID()
  const created=expect(await http('/api/tenants',{operator:true,body:{slug,name:slug,email,password,displayName:slug}}),[201],'Provision tenant')
  const login=await http('/api/login',{body:{tenant:slug,email,password}})
  expect(login,[200],'Sign in synthetic Admin')
  return {id:created.id,slug,admin:login.cookie}
}

async function configure(account,label,enable) {
  const queue=expect(await http('/api/admin/queues',{cookie:account.admin,body:{name:'SMS reply queue '+label}}),[201],'Create synthetic queue').id
  const email='agent-'+label+'@example.invalid',password='SMSReply!'+randomUUID()
  const agent=expect(await http('/api/admin/agents',{cookie:account.admin,body:{email,password,displayName:'SMS '+label}}),[201],'Create synthetic Agent')
  expect(await http('/api/admin/members',{cookie:account.admin,body:{agentId:agent.id,queueId:queue}}),[200],'Assign Agent')
  const login=await http('/api/login',{body:{tenant:account.slug,email,password}})
  expect(login,[200],'Sign in synthetic Agent')
  const body={queueId:queue,account:'lab-account-'+label,destination:'lab-destination'}
  if(enable) body.allowReplies=true
  const credential=expect(await http(bindings,{cookie:account.admin,body}),[201],'Create reply configuration')
  assert.equal(credential.binding.allowReplies,enable)
  return {...account,queue,agent:login.cookie,credential}
}

function signed(account,body) {
  const {path,signingKey,binding}=account.credential
  const raw=JSON.stringify({account:binding.account,destination:binding.destination,sender,...body})
  const timestamp=String(Math.floor(Date.now()/1000))
  const signature=createHmac('sha256',Buffer.from(signingKey,'hex'))
    .update('sms-fixture/v1\nPOST\n'+path+'\n'+timestamp+'\n').update(raw).digest('hex')
  return http(path,{raw,headers:{'X-Poutine-Timestamp':timestamp,'X-Poutine-Signature':signature}})
}

async function overflowFixture() {
  const account=await enroll('cap')
  const source=await configure(account,'cap-source',true)
  const unrelated=await configure(account,'cap-unrelated',true)
  const active=await activate(unrelated,'Unrelated binding consent limit fixture')
  assert.equal(active.canReply,true)
  const item=index=>({deliveryId:'cap-'+index,control:'STOP',text:'STOP',sender:'lab-cap-'+index})
  let lastReceipt
  for(let offset=0;offset<250;offset+=10) {
    const completed=await Promise.all(Array.from({length:10},(_,i)=>signed(source,item(offset+i))))
    for(const response of completed)lastReceipt=expect(response,[202],'Seed signed STOP within tenant budget').id
  }
  const before=expect(await evidence(unrelated,active.work),[200],'Unrelated binding before overflow')
  assert.equal(before.canReply,true,'An unrelated binding was stopped before the control limit overflowed.')
  expect(await signed(source,item(250)),[429],'Novel signed STOP overflow')
  assert.equal(expect(await signed(source,item(249)),[202],'Prior STOP replay at overflow').id,lastReceipt)
  const captured={tenant:account.id,slug:account.slug,sourceBinding:source.credential.binding.id,activeWork:active.work,
    agent:unrelated.agent,revision:active.revision}
  await verifyOverflow(captured)
  return captured
}

async function verifyOverflow(state) {
  const account={agent:state.agent}
  const evidenceAfter=expect(await evidence(account,state.activeWork),[200],'Agent on unrelated binding after overflow')
  assert.equal(evidenceAfter.canReply,false)
  assert.deepEqual(evidenceAfter.replies,[])
  expect(await reply(account,state.activeWork,{requestId:randomUUID(),revision:state.revision,text:'Blocked via tenant safety'}),
    [409],'Overflow stopped a reply from an unrelated binding in that tenant')
}

const act=(account,operation,body)=>http('/api/agent/'+operation,{cookie:account.agent,body})
const evidence=(account,id)=>http('/api/agent/sms/'+id,{cookie:account.agent})
const reply=(account,id,body)=>http('/api/agent/sms/'+id+'/replies',{cookie:account.agent,body})

async function activate(account,text) {
  const receipt=expect(await signed(account,{deliveryId:'in-'+randomUUID(),text}),[202],'Accept signed message').id
  await waitFor(async()=>{
    const data=expect(await http('/api/admin',{cookie:account.admin}),[200],'Read owned Router queue')
    return data.interactions.find(item=>item.queueId===account.queue)
  },'Signed message did not reach Router.')
  expect(await act(account,'availability',{available:true}),[200],'Mark Agent available')
  const offer=expect(await act(account,'next',{}),[200],'Offer SMS').work
  assert.equal(offer.queueId,account.queue)
  const active=expect(await act(account,'accept',{id:offer.id,revision:offer.revision}),[200],'Accept SMS').work
  const payload=await waitFor(async()=>{
    const result=await evidence(account,active.id)
    if(result.status===404)return false
    return expect(result,[200],'Read original inbound evidence')
  },'SMS evidence did not link to its Router item.')
  assert.equal(payload.text,text)
  return {receipt,work:active.id,revision:active.revision,binding:account.credential.binding.id,canReply:payload.canReply}
}

async function received(account,work,requestId) {
  return waitFor(async()=>{
    const source=expect(await evidence(account,work),[200],'Read reply status')
    return source.replies.find(item=>item.requestId===requestId && item.status==='received')
  },'Reply was not received by the local fixture mailbox.')
}

async function browser(account) {
  const leaf=new X509Certificate(Buffer.from(input.leaf,'base64'))
  const pin=createHash('sha256').update(leaf.publicKey.export({format:'der',type:'spki'})).digest('base64')
  const chrome=spawn('C:/Program Files/Google/Chrome/Application/chrome.exe',[
    '--headless=new','--no-first-run','--disable-background-networking','--disable-component-update','--disable-default-apps',
    '--disable-sync','--no-proxy-server','--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1',
    '--remote-debugging-port=0','--remote-debugging-address=127.0.0.1','--ignore-certificate-errors-spki-list='+pin,
    '--user-data-dir='+input.profile,'about:blank'
  ],{stdio:'ignore',windowsHide:true})
  chrome.on('error',()=>{})
  let socket
  try {
    const port=await waitFor(()=>Number(readFileSync(join(input.profile,'DevToolsActivePort'),'utf8').split('\n')[0]),'Chrome did not start.',true)
    const target=await waitFor(async()=> (await (await fetch('http://127.0.0.1:'+port+'/json/list')).json()).find(item=>item.type==='page'),'Chrome page did not start.',true)
    socket=new WebSocket(target.webSocketDebuggerUrl)
    await waitFor(()=>socket.readyState===WebSocket.OPEN,'Chrome session did not connect.')
    let id=0
    const call=(method,params={})=>new Promise((resolve,reject)=>{
      const next=++id
      const timer=setTimeout(()=>{socket.removeEventListener('message',receive);reject(new Error('Chrome command timed out.'))},3000)
      const receive=event=>{
        const answer=JSON.parse(event.data)
        if(answer.id!==next)return
        socket.removeEventListener('message',receive)
        clearTimeout(timer)
        if(answer.error)reject(new Error('Chrome command failed.'))
        else resolve(answer.result)
      }
      socket.addEventListener('message',receive)
      socket.send(JSON.stringify({id:next,method,params}))
    })
    const evaluate=async expression=>{
      const result=await call('Runtime.evaluate',{expression,returnByValue:true})
      if(result.exceptionDetails)throw new Error('Chrome evaluation failed.')
      return result.result.value
    }
    const [name,value]=account.agent.split('=')
    await call('Network.setCookie',{name,value,url:tenant,path:'/',secure:true,httpOnly:true,sameSite:'Strict'})
    await call('Page.navigate',{url:tenant})
    await waitFor(()=>evaluate('document.querySelector("#agent-sms-reply-form") && !document.querySelector("#agent-sms-reply-form").hidden'),'Local Agent reply form unavailable.',true)
    const body='Browser local <em>'+marker+'</em>'
    await evaluate('(()=>{const form=document.querySelector("#agent-sms-reply-form");form.elements.text.value='+JSON.stringify(body)+';form.requestSubmit()})()')
    await waitFor(()=>evaluate('Array.from(document.querySelectorAll("#agent-sms-replies li")).some(row=>row.innerText.includes('+JSON.stringify(body)+') && row.innerText.includes("Received by local fixture"))'),
      'Browser did not report receipt by the local fixture.',true)
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false})
    assert.ok(await evaluate('!document.querySelector("#agent-sms-replies em") && document.documentElement.scrollWidth<=window.innerWidth+1'),
      'Reply rendered executable markup or overflowed narrow viewport.')
    await call('Browser.close').catch(()=>{})
  } finally {
    if(socket?.readyState===WebSocket.OPEN)socket.close()
    if(chrome.exitCode===null)chrome.kill()
  }
}

async function main() {
  await ready()
  const tenantA=await enroll('a'),tenantB=await enroll('b')
  const a=await configure(tenantA,'primary',true),a2=await configure(tenantA,'distinct',true)
  const b=await configure(tenantB,'primary',true),disabled=await configure(tenantB,'default',false)
  const primary=await activate(a,'STOP')
  const disabledWork=await activate(disabled,'Default policy fixture')
  assert.equal(primary.canReply,true,'Legacy plain STOP unexpectedly suppressed replies.')
  assert.equal(disabledWork.canReply,false,'A default binding enabled replies.')
  expect(await reply(disabled,disabledWork.work,{requestId:randomUUID(),revision:disabledWork.revision,text:'Disabled'}),[409,403],'Default-disabled send')

  const request={requestId:randomUUID(),revision:primary.revision,text:'Synthetic reply '+marker}
  expect(await reply(a,primary.work,{...request,revision:primary.revision-1}),[409,404],'Stale routing revision')
  expect(await reply(a2,primary.work,request),[404],'Different Agent cannot reply')
  expect(await reply(b,primary.work,request),[404],'Foreign tenant cannot reply')
  expect(await http('/api/agent/sms/'+primary.work+'/replies',{cookie:a.admin,body:request}),[403],'Admin cannot reply')
  expect(await http('/api/agent/sms/'+primary.work,{cookie:a.admin}),[403],'Admin cannot read reply contents')
  const duplicates=await Promise.all(Array.from({length:4},()=>reply(a,primary.work,request)))
  const first=expect(duplicates[0],[202],'Create local reply intent')
  for(const response of duplicates)assert.equal(expect(response,[202],'Exact concurrent reply replay').id,first.id)
  expect(await reply(a,primary.work,{...request,text:'Conflicting value'}),[409],'Changed reply on same key')
  const committed=await received(a,primary.work,request.requestId)
  assert.equal(committed.id,first.id)
  assert.equal(committed.text,request.text)
  const control={deliveryId:'stop-'+randomUUID(),control:'STOP',text:'STOP'}
  expect(await signed(a,{...control,text:'stop'}),[422],'STOP requires exact uppercase body')
  const stopReceipt=expect(await signed(a,control),[202],'Signed explicit STOP').id
  assert.equal(expect(await signed(a,control),[202],'Exact STOP replay').id,stopReceipt)
  expect(await signed(a,{deliveryId:control.deliveryId,text:'STOP'}),[409],'STOP type cannot be changed by replay')
  const stopped=expect(await evidence(a,primary.work),[200],'Evidence after signed STOP')
  assert.equal(stopped.canReply,false)
  assert.deepEqual(stopped.replies.map(item=>[item.id,item.status]),[[committed.id,'received']])
  expect(await reply(a,primary.work,{...request,requestId:randomUUID()}),[409,403],'STOP prevents new reply')
  const replay=expect(await reply(a,primary.work,request),[202],'Exact original reply replay after STOP')
  assert.equal(replay.id,committed.id)
  assert.equal(replay.status,'received')

  const separate=await activate(a2,'Distinct binding fixture')
  const foreign=await activate(b,'Separate tenant fixture')
  for(const [account,work] of [[a2,separate],[b,foreign]]) {
    assert.equal(work.canReply,true,'STOP crossed a binding or tenant.')
    const next={requestId:randomUUID(),revision:work.revision,text:'Independent reply'}
    expect(await reply(account,work.work,next),[202],'Independent fixture reply')
    await received(account,work.work,next.requestId)
  }
  if(input.leaf)await browser(a2)
  const raceRequest={requestId:randomUUID(),revision:separate.revision,text:'Synthetic race fixture'}
  const [raced,wrapped]=await Promise.all([
    reply(a2,separate.work,raceRequest),act(a2,'wrap',{id:separate.work,revision:separate.revision})
  ])
  expect(wrapped,[200],'Wrap races a local reply')
  expect(raced,[202,404,409],'Reply competing with wrap')
  expect(await reply(a2,separate.work,{...raceRequest,requestId:randomUUID()}),[404,409],'Wrapped interaction cannot reply')
  expect(await evidence(a2,separate.work),[404],'Wrapped interaction no longer exposes reply history')
  const history=expect(await http('/api/admin/history',{cookie:a.admin}),[200],'Read Admin routing history')
  assert.ok(!JSON.stringify(history).includes(marker),'Reply text leaked into Admin routing history.')
  let recovery={}
  if(input.restart) {
    const overflow=await overflowFixture()
    const separateTenantEvidence=expect(await evidence(b,foreign.work),[200],'Other tenant after cap overflow')
    assert.equal(separateTenantEvidence.canReply,true)
    recovery={activeCookie:a.agent,bCookie:b.agent,bWork:foreign.work,bRevision:foreign.revision,beforeEffectRequest:randomUUID(),overflow}
  }
  console.log(JSON.stringify({
    a:{id:a.id,slug:a.slug,queue:a.queue},a2:{id:a2.id,queue:a2.queue},b:{id:b.id,slug:b.slug},
    marker,id:committed.id,primary,stopReceipt,request,
    race:{accepted:raced.status===202,requestId:raceRequest.requestId,work:separate.work},
    ...recovery
  }))
}

async function restart(state) {
  await ready(true)
  const a={agent:state.activeCookie}
  const persisted=await received(a,state.primary.work,state.request.requestId)
  assert.equal(persisted.id,state.id)
  assert.equal(persisted.text,state.request.text)
  const source=expect(await evidence(a,state.primary.work),[200],'Read recovered reply history')
  assert.equal(source.canReply,false)
  const blocked=await waitFor(async()=>{
    const data=expect(await evidence(a,state.primary.work),[200],'Read pending reply after STOP recovery')
    return data.replies.find(item=>item.requestId===state.beforeEffectRequest && item.status==='blocked')
  },'The worker did not block the staged queued intent behind a signed STOP.')
  assert.equal(blocked.reason,'policy')
  assert.equal((expect(await evidence(a,state.primary.work),[200],'Read final STOP history')).replies.length,2)
  const replay=expect(await reply(a,state.primary.work,state.request),[202],'Replay prior receipt after restart')
  assert.equal(replay.id,state.id)
  assert.equal(replay.status,'received')
  await verifyOverflow(state.overflow)
  const other={agent:state.bCookie}
  const foreign=expect(await evidence(other,state.bWork),[200],'Verify other tenant remained eligible after restart')
  assert.equal(foreign.canReply,true)
  const continued={requestId:randomUUID(),revision:state.bRevision,text:'Another tenant remains available'}
  expect(await reply(other,state.bWork,continued),[202],'Another tenant can send after overflow')
  await received(other,state.bWork,continued.requestId)
}

const action=input.state?restart(input.state):main()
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
    if ($LASTEXITCODE -ne 0) { throw 'Independent V2 synthetic SMS reply HTTPS verification failed.' }
    $state = $output | ConvertFrom-Json
    Assert-Fixture $state
    $state | Add-Member -NotePropertyName mailbox -NotePropertyValue (Get-MailboxId $state)
    Verify-StoredEffects $state
    if ((Invoke-Kube -n $namespace logs deployment/platform-tenant --since=10m | Out-String).Contains($state.marker)) {
        throw 'Synthetic SMS reply transcribed into V2 platform logs.'
    }
    Write-Output 'Local reply opt-in, exact replay, signed STOP, role and assignment fences, mailbox effects, and tenant isolation passed.'
    if ($Browser) { Write-Output 'Signed-in Chrome submitted a local-only reply and rendered the receipt and literal text at 390 CSS pixels.' }
    if ($RestartTenant) {
        if (!$tenantTunnel -or $tenantTunnel.HasExited) { throw 'Recovery requires the QA-owned V2 tenant port-forward.' }
        $deployment = Invoke-Kube -n $namespace get deployment platform-tenant -o json | ConvertFrom-Json
        $before = @(Get-TenantPods)
        if ($deployment.metadata.labels.'projectpoutine.version' -ne 'v2' -or $deployment.spec.replicas -ne 1 -or
            $before.Count -ne 1 -or !$before[0].status.containerStatuses[0].ready) {
            throw 'Recovery requires one verified V2 tenant replica.'
        }
        $dependencies = Get-ProtectedDependencies
        Stop-Process -Id $tenantTunnel.Id
        $paused = $true
        Invoke-Kube -n $namespace scale deployment/platform-tenant --replicas=0 | Out-Null
        for ($attempt=0;$attempt -lt 30 -and @(Get-TenantPods).Count;$attempt++) { Start-Sleep -Milliseconds 350 }
        if (@(Get-TenantPods).Count) { throw 'Tenant pod did not quiesce before rewinding the fixture.' }
        Rewind-Finalization $state
        Seed-QueuedAfterStop $state
        Invoke-Kube -n $namespace scale deployment/platform-tenant --replicas=1 | Out-Null
        Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=45s | Out-Null
        $paused = $false
        $after = @(Get-TenantPods)
        if ($after.Count -ne 1 -or !$after[0].status.containerStatuses[0].ready -or
            $after[0].metadata.uid -eq $before[0].metadata.uid -or
            $after[0].status.containerStatuses[0].imageID -ne $before[0].status.containerStatuses[0].imageID) {
            throw 'Expected a recreated ready V2 tenant pod running the same image.'
        }
        $tenantTunnel = Start-Tunnel platform-tenant 28443
        if (!$tenantTunnel) { throw 'Could not reopen the recovered V2 tenant port.' }
        $tunnels += $tenantTunnel
        @{run=$run;ca=$ca;state=$state} | ConvertTo-Json -Depth 20 -Compress | & $node $driver
        if ($LASTEXITCODE -ne 0) { throw 'V2 reply recovery or exact replay after restart failed.' }
        Verify-StoredEffects $state
        Verify-SafetyEvidence $state
        if ((Get-ProtectedDependencies) -cne $dependencies) { throw 'Protected V2 dependencies changed during recovery.' }
        Write-Output 'The original mailbox effect reconciled despite signed STOP after V2 tenant restart. Other V2 pods and claims matched.'
        Write-Output 'Signed STOP blocked a queued effect before mailbox commit. 250 signed controls and one overflow latched only the exact synthetic tenant across restart.'
    }
} finally {
    try {
        if ($paused) {
            Invoke-Kube -n $namespace scale deployment/platform-tenant --replicas=1 | Out-Null
            Invoke-Kube -n $namespace rollout status deployment/platform-tenant --timeout=45s | Out-Null
        }
    } finally {
        foreach ($process in $tunnels) {
            if ($process -and !$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
        }
        if (Test-Path -LiteralPath $scratch) {
            $resolved = (Resolve-Path -LiteralPath $scratch).Path
            $expectedRoot = (Resolve-Path -LiteralPath $runtime).Path.TrimEnd('\') + '\'
            if (!$resolved.StartsWith($expectedRoot,[StringComparison]::OrdinalIgnoreCase)) {
                throw 'Refusing to remove SMS reply QA scratch outside the V2 runtime directory.'
            }
            Remove-Item -LiteralPath $resolved -Recurse -Force -ErrorAction SilentlyContinue
        }
    }
}
