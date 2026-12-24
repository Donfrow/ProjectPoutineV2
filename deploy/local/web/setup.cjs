// Install only on a platform missing both the setup Deployment and Service.
// Existing installations keep the setup release selected by their operator.
const fs = require('node:fs')
const path = require('node:path')
const {randomUUID} = require('node:crypto')

module.exports = function bootstrap({docker,kube,run,runtime,network,dryRun=false}) {
  const service = kube(['get','service','platform-setup','--ignore-not-found','-o','name'])
  const deployment = kube(['get','deployment','tenant-admin-setup','--ignore-not-found','-o','name'])
  if(!dryRun && service && deployment) return
  if(!dryRun && (service || deployment)) throw Error('Incomplete tenant setup installation. Inspect the existing release.')
  const repository = 'docker.io/projectpoutine-v2/tenantadmin'
  const tag = repository+':local-'+randomUUID()
  const dir = fs.mkdtempSync(path.join(runtime,'web-setup-'))
  const archive = path.join(dir,'setup.tar')
  const ctr = ['exec','-i',network+'-server-0','/bin/ctr','--namespace','k8s.io','images']
  try {
    run('go',['build','-trimpath','-buildvcs=false','-o',path.join(dir,'setup'),'./cmd/tenantadmin'],
      {env:{...process.env,CGO_ENABLED:'0',GOOS:'linux',GOARCH:'amd64'}})
    docker('buildx','build','-q','--platform','linux/amd64','--network','none','--provenance=false',
      '--sbom=false','--output','type=docker,dest='+archive,'-t',tag,'-f',path.join(__dirname,'setup.Dockerfile'),dir)
    const template = fs.readFileSync(path.join(__dirname,'../tenant-admin.yaml'),'utf8')
    const imagePattern = /docker\.io\/projectpoutine-v2\/tenantadmin@sha256:[a-f0-9]{64}/g
    if(template.match(imagePattern)?.length!==1) throw Error('Expected one setup image')
    if(dryRun){
      kube(['apply','--dry-run=server','-f','-'],template)
      console.log('Setup image built and manifest accepted by server dry run.')
      return
    }
    const fd = fs.openSync(archive,'r')
    try {
      run('docker',['--context','desktop-linux',...ctr,'import','--platform','linux/amd64','-'],{stdio:[fd,'pipe','inherit']})
    } finally { fs.closeSync(fd) }
    const digest = docker(...ctr,'ls').split(/\r?\n/).map(line=>line.split(/\s+/)).find(parts=>parts[0]===tag)?.[2]
    if(!/^sha256:[0-9a-f]{64}$/.test(digest)) throw Error('Missing imported setup image digest')
    const image = repository+'@'+digest
    if(!docker(...ctr,'ls','-q').split(/\r?\n/).includes(image)) docker(...ctr,'tag',tag,image)
    const manifest = template.replace(imagePattern,image)
    kube(['apply','--dry-run=server','-f','-'],manifest)
    run('powershell.exe',['-NoProfile','-ExecutionPolicy','Bypass','-File',path.join(__dirname,'../Initialize-TenantAdmin.ps1')],{stdio:'inherit'})
    kube(['apply','-f','-'],manifest)
    kube(['rollout','status','deployment/tenant-admin-setup','--timeout=100s'])
  } finally {
    fs.rmSync(dir,{recursive:true,force:true})
  }
}
