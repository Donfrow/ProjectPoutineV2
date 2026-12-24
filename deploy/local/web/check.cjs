const https = require('node:https')
const {readFileSync} = require('node:fs')
const assert = require('node:assert/strict')
const runtime = __dirname + '/../../../bin/projectpoutine-v2/'
async function verify(prefix='28') {
  const ca = readFileSync(runtime+'platform-ca.pem')
  const portal = readFileSync(runtime+'portal/tls.crt')
  async function check(port,path,status,pattern,wrong=false) {
    const name = port===28445?'sample.admin.localhost':port===28444?'127.0.0.1':'localhost'
    const host = wrong?'other.localhost':name
    const res = await new Promise((resolve,reject)=>{
      const req=https.get({host:'127.0.0.1',port:Number(prefix)*1000+port%1000,path,
        servername:port===28444?'':name,ca:port===28445?portal:ca,
        headers:{Host:host+':'+port},agent:false,timeout:5000},resolve)
      req.on('timeout',()=>req.destroy(Error('timeout'))).on('error',reject)
    })
    let body=''
    for await(const chunk of res) body+=chunk
    assert.equal(res.statusCode,status,host+':'+port+path+' returned '+res.statusCode)
    if(pattern) assert.match(body,pattern)
  }
  await Promise.all([
    check(28443,'/',200,/name="tenant"/),check(28444,'/',200,/System Admin/),
    check(28445,'/',200,/assets\/admin\/shell.js/),check(28446,'/api/admin/setup',401,/Sign in again/),
    ...[28443,28444,28445,28446].map(p=>check(p,p===28446?'/api/admin/setup':'/',403,null,true))
  ])
  console.log('Verified TLS, tenant and system pages, tenant admin shell, setup authentication and wrong-host rejection.')
}
module.exports=verify
if(require.main===module) verify(process.argv[2]).catch(e=>{console.error(e.message);process.exitCode=1})
