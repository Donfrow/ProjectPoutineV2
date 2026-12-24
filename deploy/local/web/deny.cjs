// Run inside an unrelated container on the k3d bridge. DNS and routing errors
// are inconclusive. A completed TLS exchange means the isolation check failed.
const tls = require('node:tls')
const node = 'k3d-projectpoutine-v2-dev-server-0'
function probe(host,port,control=false){
  return new Promise((resolve,reject)=>{
    const socket=tls.connect({host,port,rejectUnauthorized:false,servername:'localhost',timeout:4000})
    socket.on('secureConnect',()=>{
      socket.destroy()
      if(control) resolve()
      else reject(Error('Unexpected TLS access to '+host+':'+port))
    })
    socket.on('timeout',()=>{
      socket.destroy()
      if(control) reject(Error('Cannot reach k3d control'))
      else resolve()
    })
    socket.on('error',err=>{
      if(!control && ['ECONNRESET','ECONNREFUSED'].includes(err.code)) resolve()
      else reject(err)
    })
  })
}
Promise.all([probe(node,6443,true),...[31443,31444,31446].map(p=>probe(node,p)),
  ...[28443,28444,18445,28446].map(p=>probe('ppv2-admin-gateway',p))])
  .then(()=>console.log('Sibling reached k3d but could not open TLS to any web route.'))
  .catch(e=>{console.error(e.message);process.exitCode=1})
