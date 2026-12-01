[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$runtime = Join-Path $root 'bin/projectpoutine-v2'
$kubeconfig = Join-Path $runtime 'kubeconfig.yaml'
$context = 'k3d-projectpoutine-v2-dev'
$namespace = 'projectpoutine-v2'
$kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'
$node = (Get-Command node.exe -CommandType Application).Source
$run = 'counter-qa-' + [Guid]::NewGuid().ToString('N').Substring(0,10)
$scratch = Join-Path $runtime $run
$driver = Join-Path $scratch 'counters.cjs'
$tunnels = @()

function Invoke-Kube {
    & $kubectl --kubeconfig $kubeconfig --context $context --request-timeout=30s @args
    if ($LASTEXITCODE -ne 0) { throw "V2 Kubernetes counter QA failed for $($args[0])." }
}

function Start-Tunnel([string] $Service, [int] $Port) {
    $listener = [Net.Sockets.TcpListener]::new([Net.IPAddress]::Loopback, $Port)
    try { $listener.Start() } catch { return } finally { $listener.Stop() }
    $command = @('--kubeconfig',('"{0}"' -f $kubeconfig),'--context',$context,'-n',$namespace,
        'port-forward','--address','127.0.0.1',"service/$Service","${Port}:8443")
    Start-Process -FilePath $kubectl -ArgumentList $command -WindowStyle Hidden -PassThru
}

if ((Invoke-Kube config current-context) -ne $context -or
    (Invoke-Kube config view --minify -o 'jsonpath={.clusters[0].cluster.server}') -ne 'https://127.0.0.1:26472' -or
    (Invoke-Kube get namespace $namespace -o 'jsonpath={.metadata.labels.projectpoutine\.version}') -ne 'v2') {
    throw 'Refusing to run counter QA outside the dedicated V2 local cluster.'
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
const input = JSON.parse(readFileSync(0,'utf8'))
const tenant = 'https://localhost:28443'
const system = 'https://127.0.0.1:28444'
const collection = '/api/admin/workflows'
const ca = Buffer.from(input.ca,'base64')
const max = '9223372036854775807'
const min = '-9223372036854775808'
const beforeMax = '9223372036854775806'
const variables = '{"counter":'+max+'}'
const resultNode = result => result.trace.at(-1).nodeId

function http(route,{raw,cookie,operator=false}={}) {
  return new Promise(resolve=>{
    const url = new URL(route,operator?system:tenant)
    const headers = {Accept:'application/json'}
    if (cookie) headers.Cookie=cookie
    if (operator) headers.Authorization='Bearer '+input.operator
    if (raw) Object.assign(headers,{Origin:url.origin,'Content-Type':'application/json','Content-Length':Buffer.byteLength(raw)})
    const req=request(url,{ca,method:raw?'POST':'GET',headers},response=>{
      let text=''
      response.setEncoding('utf8')
      response.on('data',part=>{text+=part})
      response.on('end',()=>{
        let body
        try {body=JSON.parse(text)} catch {}
        resolve({status:response.statusCode,body,cookie:response.headers['set-cookie']?.[0]?.split(';')[0]})
      })
    })
    req.on('error',()=>resolve({status:0}))
    req.setTimeout(8000,()=>req.destroy())
    req.end(raw)
  })
}

function expected(response,code,label) {
  assert.equal(response.status,code,label)
  return response.body
}

async function waitFor(check,label) {
  for (let attempt=0;attempt<65;attempt++) {
    try {const value=await check();if(value)return value} catch {}
    await sleep(160)
  }
  throw new Error(label)
}

const finish=id=>({id,kind:'disconnect'})
const start=next=>({id:'begin',kind:'start',exits:{next},comment:'legacy precision'})
const condition=(id,expression,yes,no,error)=>({
  id,kind:'condition',config:{branches:[{exit:'branch:yes',expression}]},
  exits:{'branch:yes':yes,otherwise:no,...(error?{error}:{})}
})
const update=(id,operation,value,next,error)=>({
  id,kind:'setVariable',config:{variable:'counter',operation,value},exits:{next,...(error?{error}:{})}
})
const document=nodes=>({revision:'draft',channel:'digital',role:'standard',nodes})
const legacyMarker='EXACT_LEGACY_VALUE'
const roundTripGraph=JSON.stringify(document([
  start('legacy'),
  {id:'legacy',kind:'setVariable',config:{variable:'savedValue',value:legacyMarker},exits:{next:'check-legacy'}},
  condition('check-legacy','savedValue == '+max,'subtract','wrong-value'),
  update('subtract','decrement','1','check-subtracted','technical-error'),
  condition('check-subtracted','counter == '+beforeMax,'add-back','wrong-value'),
  update('add-back','increment','1','check-restored','technical-error'),
  condition('check-restored','counter >= '+max,'exact-max','wrong-value'),
  finish('wrong-value'),finish('technical-error'),finish('exact-max')
])).replace('"'+legacyMarker+'"',max)
const exactLegacy=/"value"\s*:\s*9223372036854775807\s*[,}]/

function runBody(requestId,revision,rawVariables) {
  return '{"requestId":'+JSON.stringify(requestId)+',"expectedActive":'+revision+',"variables":'+rawVariables+'}'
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
    const port=await waitFor(()=>Number(readFileSync(join(input.profile,'DevToolsActivePort'),'utf8').split('\n')[0]),'Chrome did not start.')
    const target=await waitFor(async()=>{
      const data=await (await fetch('http://127.0.0.1:'+port+'/json/list')).json()
      return data.find(item=>item.type==='page')
    },'Chrome test page did not start.')
    socket=new WebSocket(target.webSocketDebuggerUrl)
    await waitFor(()=>socket.readyState===WebSocket.OPEN,'Chrome session did not connect.')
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
    const [name,value]=state.cookie.split('=')
    await call('Network.setCookie',{name,value,url:tenant,path:'/',secure:true,httpOnly:true,sameSite:'Strict'})
    await call('Page.navigate',{url:tenant})
    await waitFor(()=>evaluate('!!document.querySelector("[data-section=workflows]") && !document.querySelector("[data-section=workflows]").hidden'),'No signed-in Workflows navigation.')
    await evaluate('document.querySelector("[data-section=workflows]").click()')
    const fixture=JSON.stringify(state.id)
    await waitFor(()=>evaluate('Array.from(document.querySelector("#open-workflow").elements.id.options).some(option=>option.value==='+fixture+')'),'Workflow fixture missing from browser library.')
    await evaluate('(()=>{const form=document.querySelector("#open-workflow");form.elements.id.value='+fixture+';form.requestSubmit()})()')
    const initial=await waitFor(()=>evaluate('document.querySelector("#workflow-graph").value'),'Stored graph did not load into editor.')
    assert.match(initial,exactLegacy,'Browser rounded the original numeric literal')
    await evaluate('(()=>{const field=document.querySelector("#workflow-graph");field.value=field.value.replace("legacy precision","browser edited");field.dispatchEvent(new Event("input"));document.querySelector("#workflow-variables").value='+JSON.stringify(variables)+';document.querySelector("#workflow-preview").click()})()')
    await waitFor(()=>evaluate('document.querySelector("#workflow-trace li:last-child")?.textContent.includes("exact-max")'),'Browser preview lost exact input or saved precision.')
    await evaluate('document.querySelector("#workflow-save").click()')
    await waitFor(()=>evaluate('document.querySelector("#workflow-revisions").textContent.includes("Draft 2")'),'Browser save did not append revision two.')
    assert.match(await evaluate('document.querySelector("#workflow-graph").value'),exactLegacy,'Browser rounded numeric literal on save')
    await evaluate('(()=>{const form=document.querySelector("#open-workflow-revision");form.elements.revision.value="1";form.requestSubmit()})()')
    const historical=await waitFor(()=>evaluate('document.querySelector("#workflow-revision-graph").textContent'),'Original revision display did not load.')
    assert.match(historical,exactLegacy,'Browser rounded the historical numeric literal')
    await evaluate('document.querySelector("#workflow-publish").click()')
    await waitFor(()=>evaluate('document.querySelector("#workflow-run-pin").textContent.includes("revision 2")'),'Browser did not publish exact revision two.')
    await evaluate('(()=>{const form=document.querySelector("#workflow-run-form");form.elements.variables.value='+JSON.stringify(variables)+';form.requestSubmit()})()')
    await waitFor(()=>evaluate('document.querySelector("#workflow-run-trace li:last-child")?.textContent.includes("exact-max")'),'Published browser run lost exact input or stored precision.')
    assert.ok(await evaluate('document.querySelector("#workflow-run-form").elements.variables.value==="{}"'),'Browser did not clear submitted run input')
    await call('Browser.close').catch(()=>{})
  } finally {
    if (socket?.readyState===WebSocket.OPEN) socket.close()
    if (chrome.exitCode===null) chrome.kill()
  }
}

async function main() {
  await waitFor(async()=>(await http('/healthz')).status===204 && (await http('/healthz',{operator:true})).status===204,
    'The local tenant and operator endpoints did not become Ready.')
  const slug=input.run
  const email='counter-admin@example.invalid'
  const password='Counter!' + randomUUID()
  expected(await http('/api/tenants',{operator:true,raw:JSON.stringify({slug,name:slug,email,password,displayName:slug})}),201,'Provision tenant')
  const login=await http('/api/login',{raw:JSON.stringify({tenant:slug,email,password})})
  expected(login,200,'Sign in Admin')
  const cookie=login.cookie
  assert.match(cookie,/^__Host-poutinev2=/)
  const draft=expected(await http(collection,{cookie,raw:'{"name":"Exact whole-number QA","graph":'+roundTripGraph+'}'}),201,'Save exact legacy and counter draft')
  assert.match(draft.revision.graphText,exactLegacy)
  const path=collection+'/'+draft.id
  const preview=async(graph,rawVariables)=>expected(await http(collection+'/preview',{
    cookie,raw:'{"graph":'+graph+',"variables":'+rawVariables+'}'
  }),200,'Whole-number preview')

  const api=await preview(draft.revision.graphText,variables)
  assert.equal(api.status,'completed')
  assert.equal(api.digest,draft.revision.digest)
  assert.equal(resultNode(api),'exact-max')
  const overflow=JSON.stringify(document([
    start('add'),update('add','increment','1','wrong','after-error'),
    condition('after-error','counter == '+max,'unchanged','wrong'),
    finish('unchanged'),finish('wrong')
  ]))
  const overflowResult=await preview(overflow,variables)
  assert.equal(resultNode(overflowResult),'unchanged')
  assert.equal(overflowResult.trace.find(visit=>visit.nodeId==='add').exit,'error')
  const lowerLimit=JSON.stringify(document([
    start('take'),update('take','decrement','1','wrong','after-error'),
    condition('after-error','counter == '+min,'unchanged','wrong'),
    finish('unchanged'),finish('wrong')
  ]))
  const underflowResult=await preview(lowerLimit,'{"counter":'+min+'}')
  assert.equal(resultNode(underflowResult),'unchanged')
  assert.equal(underflowResult.trace.find(visit=>visit.nodeId==='take').exit,'error')
  const operators=[
    ['<', '0', '-1', '0'], ['<=', min, min, '-1'], ['>', '0', '1', '0'],
    ['>=', max, max, beforeMax], ['==', min, min, '-1'], ['!=', '0', '-1', '0']
  ]
  for (const [operator,threshold,matched,unmatched] of operators) {
    const compare=JSON.stringify(document([
      start('compare'),condition('compare','counter '+operator+' '+threshold,'matched','unmatched','technical-error'),
      finish('matched'),finish('unmatched'),finish('technical-error')
    ]))
    assert.equal(resultNode(await preview(compare,'{"counter":'+matched+'}')),'matched')
    assert.equal(resultNode(await preview(compare,'{"counter":'+unmatched+'}')),'unmatched')
    assert.equal(resultNode(await preview(compare,'{"counter":true}')),'technical-error')
  }
  const ordered=JSON.stringify(document([
    start('zero'),update('zero','decrement','0','compare'),
    {id:'compare',kind:'condition',config:{branches:[
      {exit:'branch:first',expression:'counter == 0'},
      {exit:'branch:second',expression:'counter >= 0'}
    ]},exits:{'branch:first':'first','branch:second':'second',otherwise:'unmatched'}},
    finish('first'),finish('second'),finish('unmatched')
  ]))
  assert.equal(resultNode(await preview(ordered,'{}')),'first')
  console.log('API preview verified both int64 bounds without mutation on overflow, all six comparisons, technical type errors, and first-true ordering with an unset zero counter.')

  await browser({id:draft.id,cookie})
  const revision1=expected(await http(path+'/revisions/1',{cookie}),200,'Read original stored revision')
  const revision2=expected(await http(path+'/revisions/2',{cookie}),200,'Read browser-saved revision')
  assert.equal(revision1.digest,draft.revision.digest)
  assert.equal(revision1.graphText,draft.revision.graphText)
  assert.match(revision2.graphText,exactLegacy)
  assert.ok(revision2.graphText.includes('browser edited') && revision2.digest!==revision1.digest)
  const runs=expected(await http(path+'/runs',{cookie}),200,'Read saved browser run').runs
  assert.equal(runs.length,1)
  const browserRecord=runs[0]
  assert.equal(browserRecord.revision,2)
  assert.equal(browserRecord.digest,revision2.digest)
  assert.equal(resultNode(browserRecord),'exact-max')
  assert.ok(!JSON.stringify(browserRecord).includes(max),'Workflow history exposed the exact input value.')
  assert.ok(browserRecord.trace.every(item=>Object.keys(item).every(key=>['nodeId','kind','exit'].includes(key))))
  const requestId=randomUUID()
  const direct=expected(await http(path+'/runs',{cookie,raw:runBody(requestId,2,variables)}),201,'Execute exact published run')
  assert.equal(direct.status,'completed')
  assert.equal(direct.digest,revision2.digest)
  assert.equal(resultNode(direct),'exact-max')
  console.log('Signed-in Chrome preserved exact legacy and raw input integers through edit, save, preview, publication, and run. API verified unchanged revision one, revision two digest, and content-free pinned traces.')
}
main().catch(error=>{console.error(error.name==='AssertionError'?error.message.split('\n')[0]:error.message);process.exitCode=1})
'@ | Set-Content -LiteralPath $driver -Encoding ASCII
    $ca = Invoke-Kube -n $namespace get secret platform-tls -o 'jsonpath={.data.tls\.crt}'
    $leaf = Invoke-Kube -n $namespace get secret platform-tenant-tls -o 'jsonpath={.data.tls\.crt}'
    $secret = Invoke-Kube -n $namespace get secret platform-operator -o 'jsonpath={.data.token}'
    $operatorToken = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($secret))
    $tunnels += Start-Tunnel platform-tenant 28443
    $tunnels += Start-Tunnel platform-system 28444
    @{run=$run;ca=$ca;leaf=$leaf;operator=$operatorToken;profile=(Join-Path $scratch 'chrome')} |
        ConvertTo-Json -Compress | & $node $driver
    if ($LASTEXITCODE -ne 0) { throw 'Independent V2 workflow counter QA failed.' }
} finally {
    foreach ($process in $tunnels) {
        if ($process -and !$process.HasExited) { Stop-Process -Id $process.Id -ErrorAction SilentlyContinue }
    }
    if (Test-Path -LiteralPath $scratch) {
        $resolved = (Resolve-Path -LiteralPath $scratch).Path
        $expectedRoot = (Resolve-Path -LiteralPath $runtime).Path.TrimEnd('\') + '\'
        if (!$resolved.StartsWith($expectedRoot,[StringComparison]::OrdinalIgnoreCase)) {
            throw 'Refusing to remove counter QA scratch outside the V2 runtime directory.'
        }
        Remove-Item -LiteralPath $resolved -Recurse -Force -ErrorAction SilentlyContinue
    }
}
