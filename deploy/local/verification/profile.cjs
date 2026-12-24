'use strict';
const fs=require('node:fs');
const path=require('node:path');
const {execFileSync}=require('node:child_process');
const {randomBytes,randomUUID}=require('node:crypto');
const assert=require('node:assert/strict');
const resources=require('./resources.cjs');
const root=path.resolve(__dirname,'../../..');
const runtime=path.join(root,'bin/projectpoutine-v2');
const cluster='k3d-projectpoutine-v2-dev';
const run=(exe,args,options={})=>execFileSync(exe,args,{cwd:root,encoding:'utf8',stdio:['pipe','pipe','inherit'],...options}).trim();
const docker=(...args)=>run('docker',['--context','desktop-linux',...args]);
const kube=(args,input)=>run('kubectl',['--kubeconfig',path.join(runtime,'kubeconfig.yaml'),'--context',cluster,'-n','projectpoutine-v2',...args],{input});
const db=sql=>kube(['exec','-i','postgres-0','--','psql','-XqAt','-U','v2_bootstrap','-d','poutine_v2','-v','ON_ERROR_STOP=1'],sql);
const file=path.join(__dirname,'Dockerfile');
const repo='docker.io/projectpoutine-v2/switch-verifier';
function build(target){
 const tag=repo+':'+target+'-'+randomUUID();
 docker('build','--network','none','--pull=false','--provenance=false','--sbom=false','-q','-f',file,'--target',target,'-t',tag,'.');
 return tag;
}
function validate(){
 const base='projectpoutine-v2/voice:ppv2-333-reviewed-base';
 assert.equal(docker('image','inspect',base,'--format','{{.Id}}'),'sha256:8490181d871cf1f9dd0e6b6b1820b1736c21736764efebf9d8a9bf151bfc4cff');
 const xml=fs.readFileSync(path.join(root,'deploy/voice/voice.yaml'),'utf8').split('</section>')[0];
 assert.doesNotMatch(xml,/signalwire|<gateway\b/i);
 assert.match(xml,/name="disable-register" value="true"/);
 for(const key of ['listen-ip','sip-ip','rtp-ip','ext-sip-ip','ext-rtp-ip']){
  const addresses=[...xml.matchAll(new RegExp('name="'+key+'" value="([^"]+)"','g'))];
  assert.deepEqual(addresses.map(match=>match[1]),['127.0.0.1']);
 }
 const tag=build('validation');
 try{
  console.log(docker('run','--rm','--network','none','--read-only','--cap-drop','ALL','--security-opt','no-new-privileges','--tmpfs','/tmp:rw,nosuid,nodev,noexec,size=64m,mode=1777','--memory','384m','--pids-limit','128',tag));
 }finally{docker('image','rm',tag)}
}
function importImage(role){
 const tag=build(role);
 const archive=path.join(runtime,'verify-'+randomUUID()+'.tar');
 const ctr=['exec','-i',cluster+'-server-0','/bin/ctr','--namespace','k8s.io','images'];
 try{
  docker('save','-o',archive,tag);
  const fd=fs.openSync(archive,'r');
  try{run('docker',['--context','desktop-linux',...ctr,'import','--platform','linux/amd64','-'],{stdio:[fd,'pipe','inherit']})}
  finally{fs.closeSync(fd)}
  const digest=docker(...ctr,'ls').split(/\r?\n/).map(line=>line.split(/\s+/)).find(parts=>parts[0]===tag)?.[2];
  assert.match(digest||'',/^sha256:[0-9a-f]{64}$/);
  const image=repo+'@'+digest;
  if(!docker(...ctr,'ls','-q').split(/\r?\n/).includes(image)) docker(...ctr,'tag',tag,image);
  docker(...ctr,'rm',tag);
  return image;
 }finally{fs.rmSync(archive,{force:true});docker('image','rm',tag)}
}
function install(){
 const manifest=resources({engine:importImage('engine'),worker:importImage('worker')});
 const list=JSON.stringify(manifest);
 kube(['apply','--dry-run=server','-f','-'],list);
 const existing=kube(['get','secret','switch-verifier','--ignore-not-found','-o','json']);
 if(existing) assert.equal(JSON.parse(existing).metadata.labels?.['app.kubernetes.io/managed-by'],'switch-verifier');
 const password=existing?Buffer.from(JSON.parse(existing).data.password,'base64').toString():randomBytes(32).toString('hex');
 assert.match(password,/^[a-f0-9]{64}$/);
 const initialized=db("SELECT to_regclass('v2_identity.console_verifier') IS NOT NULL;");
 if(!existing){
  assert.equal(initialized,'f','Recover the existing verifier Secret before reinstalling');
  const secret={apiVersion:'v1',kind:'Secret',metadata:manifest.items[0].metadata,data:{password:Buffer.from(password).toString('base64')}};
  kube(['create','-f','-'],JSON.stringify(secret));
 }
 if(initialized==='f'){
  db("BEGIN; CREATE ROLE v2_verifier LOGIN PASSWORD '"+password+"'; "+
   "CREATE TABLE v2_identity.console_verifier (singleton boolean PRIMARY KEY CHECK(singleton), seen timestamptz); "+
   "INSERT INTO v2_identity.console_verifier VALUES(true,NULL); "+
   "GRANT USAGE ON SCHEMA v2_identity TO v2_verifier; "+
   "GRANT SELECT ON v2_identity.console_switch_config TO v2_verifier; "+
   "GRANT SELECT,UPDATE ON v2_identity.console_switch TO v2_verifier; "+
   "GRANT INSERT(actor,action,tenant_id,target) ON v2_identity.console_audit TO v2_verifier; "+
   "GRANT SELECT ON v2_identity.console_verifier TO v2_operator; "+
   "GRANT UPDATE ON v2_identity.console_verifier TO v2_verifier; COMMIT;");
 }
 kube(['apply','-f','-'],list);
 for(const role of ['engine','worker']) console.log(kube(['rollout','status','deployment/switch-verifier-'+role,'--timeout=100s']));
 assert.equal(db("SELECT seen > now()-interval '90 seconds' FROM v2_identity.console_verifier;"),'t');
}
function main(mode='production'){
 if(mode==='production'){console.log('Production default. No optional resources installed.');return}
 if(mode==='validation'){validate();return}
 assert.ok(['development','remove'].includes(mode),'Unknown profile');
 const existing=JSON.parse(kube(['get','--ignore-not-found','-f','-','-o','json'],JSON.stringify(resources()))||'{"items":[]}');
 for(const item of existing.items||[existing]) assert.equal(item.metadata.labels?.['app.kubernetes.io/managed-by'],'switch-verifier');
 if(mode==='development'){validate();install();return}
 if(existing.items?.length===0)return;
 assert.equal(db("SELECT count(*) FROM v2_identity.console_switch WHERE status IN ('queued','testing');"),'0','Drain verification first');
 const items=resources().items.reverse();
 for(const item of items) kube(['delete','--ignore-not-found','--timeout=100s','-f','-'],JSON.stringify(item));
 db("UPDATE v2_identity.console_verifier SET seen=NULL;");
 console.log('Verifier removed. Retained database grants and Secret for reinstallation.');
}
if(require.main===module) main(process.argv[2]);
