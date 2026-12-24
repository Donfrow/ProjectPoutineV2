'use strict';
const path=require('node:path');
const fs=require('node:fs');
const {createHash,createPrivateKey,X509Certificate}=require('node:crypto');
module.exports=function provision(runtime,run){
 const files=['platform-ca.pem','portal/tls.crt','portal/tls.key'];
 const data=files.map(file=>fs.readFileSync(path.join(runtime,file),'utf8'));
 if(!new X509Certificate(data[1]).checkPrivateKey(createPrivateKey(data[2]))) throw Error('Portal certificate mismatch');
 const volume='ppv2-web-tls-'+createHash('sha256').update(data[0]).update(data[1]).digest('hex').slice(0,24);
 const docker=(...args)=>run('docker',['--context','desktop-linux',...args]);
 docker('volume','create','--label','ppv2.owner=gateway',volume);
 if(docker('volume','inspect',volume,'--format','{{index .Labels "ppv2.owner"}}')!=='gateway') throw Error('Unexpected TLS volume owner');
 const script=`
 const fs=require('node:fs');
 const data=JSON.parse(fs.readFileSync(0,'utf8'));
 if(!fs.existsSync('/tls/portal')) fs.mkdirSync('/tls/portal');
 if(!fs.lstatSync('/tls/portal').isDirectory()) throw Error('Invalid portal directory');
 ${JSON.stringify(files)}.forEach((file,i)=>{
  const dest='/tls/'+file;
  if(!fs.existsSync(dest)) fs.writeFileSync(dest,data[i],{flag:'wx',mode:0o400});
  if(!fs.lstatSync(dest).isFile()||fs.readFileSync(dest,'utf8')!==data[i]) throw Error('Unexpected certificate volume contents');
  fs.chownSync(dest,65532,65532);
 });`;
 run('docker',['--context','desktop-linux','run','--rm','-i','--pull=never','--network','none','--read-only',
  '--cap-drop','ALL','--cap-add','CHOWN','--cap-add','DAC_OVERRIDE','--security-opt','no-new-privileges',
  '-v',volume+':/tls','node:24.24.0-alpine','node','-e',script],{input:JSON.stringify(data)});
 return volume;
};
