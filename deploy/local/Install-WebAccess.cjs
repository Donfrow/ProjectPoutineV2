const {execFileSync} = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const {setTimeout: sleep} = require('node:timers/promises')
const verify = require('./web/check.cjs')
const root = path.resolve(__dirname,'../..')
const runtime = path.join(root,'bin/projectpoutine-v2')
const build = path.join(runtime,'web-build')
const network = 'k3d-projectpoutine-v2-dev'
const ns = 'projectpoutine-v2'
const name = 'ppv2-admin-gateway'
const label = 'app.kubernetes.io/managed-by'
const run = (exe,args,options={})=>execFileSync(exe,args,{cwd:root,encoding:'utf8',stdio:['pipe','pipe','inherit'],...options})?.trim()
const docker = (...args)=>run('docker',['--context','desktop-linux',...args])
const kube = (args,input)=>run('kubectl',['--kubeconfig',path.join(runtime,'kubeconfig.yaml'),'--context',network,'-n',ns,...args],{input})
const tasks = action=>run('powershell.exe',['-NoProfile','-ExecutionPolicy','Bypass','-File',path.join(__dirname,'Migrate-WebTasks.ps1'),'-Action',action],{stdio:'inherit'})
const compose = (prefix,...args)=>run('docker',['--context','desktop-linux','compose','-f',path.join(__dirname,'web/compose.yaml'),...args],{stdio:'inherit',env:{...process.env,WEB_PREFIX:prefix}})
function manifests(ip) {
  const apps = ['platform-tenant','platform-system','tenant-admin-setup']
  const metadata = name=>({name,namespace:ns,labels:{[label]:'ppv2-web'}})
  const services = apps.map((app,i)=>({
    apiVersion:'v1',kind:'Service',metadata:metadata('web-'+app),
    spec:{type:'NodePort',externalTrafficPolicy:'Local',
      selector:{'app.kubernetes.io/name':app,'projectpoutine.version':'v2'},
      ports:[{name:'https',port:8443,targetPort:8443,nodePort:[31443,31444,31446][i]}]}
  }))
  const policy = {apiVersion:'networking.k8s.io/v1',kind:'NetworkPolicy',metadata:metadata('web-gateway'),
    spec:{podSelector:{matchLabels:{'projectpoutine.version':'v2'},matchExpressions:[
      {key:'app.kubernetes.io/name',operator:'In',values:apps}]},policyTypes:['Ingress'],
      ingress:[{from:[{ipBlock:{cidr:ip+'/32'}}],ports:[{protocol:'TCP',port:8443}]}]}}
  return JSON.stringify({apiVersion:'v1',kind:'List',items:[policy,...services]})
}
function images() {
  const arch = {x86_64:'amd64',aarch64:'arm64'}[docker('info','--format','{{.Architecture}}')]
  if (!arch) throw Error('Unsupported Docker architecture')
  fs.mkdirSync(build,{recursive:true})
  for(const [program,cmd] of [['gateway','admingateway'],['portal','tenantportal']]){
    run('go',['build','-trimpath','-buildvcs=false','-o',path.join(build,program),'./cmd/'+cmd],
      {env:{...process.env,GOARCH:arch,GOOS:'linux',CGO_ENABLED:'0'}})
  }
  docker('build','-q','-f',path.join(__dirname,'web/Dockerfile'),'-t',name+':local',build)
}
async function ready(prefix) {
  for(let i=0;;i++){
    try {await verify(prefix);return} catch(e){ if(i>=14) throw e; await sleep(1000) }
  }
}
async function main(action) {
  if(!['install','stage','remove','check-setup'].includes(action)) throw Error('Expected install, stage, check-setup or remove')
  const net = JSON.parse(docker('network','inspect',network))[0]
  const config = net.IPAM.Config.find(c=>c.Subnet.includes('.'))
  const [base,bits] = config.Subnet.split('/')
  if(+bits>29 || !Object.values(net.Containers).some(c=>c.Name===network+'-server-0')) throw Error('Expected running V2 k3d network')
  const last = base.split('.').reduce((v,n)=>v*256+Number(n),0)+2**(32-bits)-2
  const ip = [24,16,8,0].map(b=>last>>>b&255).join('.')
  if(!config.Gateway || ip===config.Gateway || Object.values(net.Containers).some(c=>c.IPv4Address.startsWith(ip+'/') && c.Name!==name)) throw Error('Gateway address unavailable')
  process.env.BRIDGE_HOST=config.Gateway
  process.env.WEB_IP=ip
  const resources=manifests(ip)
  const existing=JSON.parse(kube(['get','--ignore-not-found','-f','-','-o','json'],resources)||'{"items":[]}')
  for(const item of existing.items||[existing]) if(item.metadata?.labels?.[label]!=='ppv2-web') throw Error('Unexpected existing Kubernetes resource')
  const installed=docker('ps','-a','--filter','name=^/'+name+'$','--format','{{.Names}}')===name
  let live=false
  if(installed) {
    const gateway=JSON.parse(docker('inspect',name))[0]
    if(gateway.Config.Labels['com.docker.compose.project']!=='ppv2-web') throw Error('Gateway name collision')
    live=gateway.HostConfig.PortBindings['28443/tcp'][0].HostPort==='28443'
  }
  if(action==='remove'){
    compose('28','down')
    tasks('Restore')
    kube(['delete','--ignore-not-found','-f','-'],resources)
    return
  }
  if(live && action==='stage') throw Error('Already installed')
  for(const service of ['platform-tenant','platform-system']) kube(['get','service',service])
  tasks('Validate')
  require('./web/setup.cjs')({docker,kube,run,runtime,network,dryRun:action==='check-setup'})
  if(action==='check-setup') return
  const ca = path.join(runtime,'platform-ca.pem')
  if(!fs.existsSync(ca)){
    const cert=kube(['get','secret','platform-tls','-o','jsonpath={.data.tls\\.crt}'])
    if(!cert) throw Error('Platform CA unavailable')
    fs.writeFileSync(ca,Buffer.from(cert,'base64'),{flag:'wx'})
  }
  if(!['tls.crt','tls.key'].some(file=>fs.existsSync(path.join(runtime,'portal',file)))){
    run('go',['run','./cmd/tenantportal','--runtime',runtime,'--init'])
  }
  for(const file of ['platform-ca.pem','portal/tls.crt','portal/tls.key']) fs.accessSync(path.join(runtime,file))
  process.env.WEB_TLS_VOLUME=require('./web/certificates.cjs')(runtime,run)
  images()
  kube(['apply','--dry-run=server','-f','-'],resources)
  let migrating=false
  try {
    kube(['apply','-f','-'],resources)
    if(!live) {
      compose('29','up','-d')
      await ready('29')
      if(action==='stage') return
      compose('29','down')
      migrating=true
    }
    tasks('Stop')
    compose('28','up','-d')
    await ready('28')
  } catch(e) {
    if(!live) {
      compose('28','down')
      if(migrating) tasks('Restore')
      kube(['delete','--ignore-not-found','-f','-'],resources)
    }
    throw e
  }
}
main(process.argv[2]||'install').catch(e=>{console.error(e.message);process.exitCode=1})

