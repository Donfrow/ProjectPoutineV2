"use strict";
// Resolve only locally built immutable image identities. Never export cluster
// manifests to console or activate a route as part of package verification.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process");
const S=require("./Release-State.cjs"),{render}=require("./CallbackWorkloads.cjs");
const dir=path.join(S.cache,"callback-service");
function images(){
 const build=JSON.parse(fs.readFileSync(path.join(dir,"build.json")));
 assert.equal(build.platform,"linux/amd64");
 const out={};
 for(const [key,repo,field] of [["events","events","eventsImage"],["tenant","platform","tenantImage"],["receiver","callback-native","nativeImage"],
  ["worker","callback-service","workerImage"],["media","callback-media","mediaImage"]]){
  const item=build[key],name="projectpoutine-v2/"+repo;
  assert.ok(item.tag.startsWith("docker.io/"+name+":private-"));
  assert.match(item.id,/^sha256:[0-9a-f]{64}$/);
  const [meta]=JSON.parse(execFileSync("docker",["--context","desktop-linux","image","inspect",item.tag],{windowsHide:true,encoding:"utf8"}));
  assert.equal(meta.Os+"/"+meta.Architecture,build.platform);
  assert.equal(item.id,meta.Id);
  const refs=meta.RepoDigests.map(x=>x.replace(/^docker\.io\//,"")).filter(x=>x.startsWith(name+"@sha256:"));
  assert.equal(refs.length,1);
  out[field]="docker.io/"+refs[0];
 }
 return out;
}
function generation(profile,binding){
 const {tenant,station,runtime,adapterBoot}=profile;
 for(const id of [tenant,station,runtime,adapterBoot,binding])assert.match(id,/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/);
 return `SELECT EXISTS(SELECT FROM v2_voice.callback_connected_authority_v2
 JOIN v2_voice.callback_service_stations USING(tenant_id,station_id,runtime_id)
 JOIN v2_voice.callback_station_runtimes USING(tenant_id,binding,queue_id,runtime_id,adapter_boot,switch_core)
 WHERE (tenant_id,station_id,runtime_id,adapter_boot,binding)=('${tenant}','${station}','${runtime}','${adapterBoot}','${binding}')
 AND state='active' AND expires_at>clock_timestamp() AND drained_at IS NULL AND retired_at IS NULL)`;
}
function assemble(input,sample=false){
 if(Object.hasOwn(input,"rotation"))assert.ok(input.connectedV2===true&&input.rotation?.payload?.phase==="render");
 if(Object.hasOwn(input,"connectedV2"))assert.equal(typeof input.connectedV2,"boolean");
 assert.deepEqual(Object.keys(input).filter(k=>k!=="connectedV2"&&k!=="rotation").sort(),["binding","profile","rtpMax","rtpMin"]);
 if(input.connectedV2){
  require("./CallbackC28Retry.cjs").main("status");
  if(!sample)assert.equal(S.sql(generation(input.profile,input.binding)),"t");
 }
 S.guard();
 const get=n=>JSON.parse(S.k(["get","deployment",n,"-o","json"]));
 const refs=images();
 const candidate=render({...input,...refs,tenant:get("platform-tenant"),voice:get("voice-switch")});
 const {policies,service,worker,tenant,voice}=candidate;
 const history=[
  ["history-projector","53a892ec-0e8a-43c3-b968-bf398451713e","8b1590c294a02ecb49d6dbf621bc9497bd91e8424cff91ed4273c114034cc722"],
  ["history-relay","88d674bc-7761-4af1-9d44-8d41b870e524","2493ed4db03b96450beaca012fe016e47c6f788216c13b91f976a8690135b4b1"]
 ].map(([name,uid,pin])=>{
  const d=get(name);
  assert.equal(d.metadata.uid,uid);
  assert.equal(S.hash(JSON.stringify(d.spec.template)),pin);
  const c=d.spec.template.spec.containers;
  assert.equal(c.length,1);
  assert.equal(c[0].name,"events");
  assert.equal(c[0].imagePullPolicy,"Never");
  c[0].image=refs.eventsImage;
  return d;
 });
 const items=[...policies,service,worker,...history,voice,tenant];
 for(const o of items){
  delete o.status;
  delete o.metadata.managedFields;
  if(o.metadata.annotations)delete o.metadata.annotations["kubectl.kubernetes.io/last-applied-configuration"];
  const parsed=JSON.parse(S.k(["create","--dry-run=client","--validate=false","-f","-","-o","json"],JSON.stringify(o)));
  assert.equal(parsed.metadata.name,o.metadata.name);
 }
 return {refs,items};
}
if(require.main===module)try{
 assert.ok(process.argv.length===2||process.argv.length===3);
 if(process.argv.length===2)console.log(JSON.stringify(images()));
 else {
  const file=process.argv[2],stat=fs.lstatSync(file);
  assert.ok(stat.isFile()&&stat.size<=32768);
  const {refs,items}=assemble(JSON.parse(fs.readFileSync(file,"utf8")));
  const data=JSON.stringify({apiVersion:"v1",kind:"List",items});
  const hash=S.hash(data),dest=path.join(dir,hash+".json");
  if(!fs.existsSync(dest))fs.writeFileSync(dest,data,{mode:0o600,flag:"wx",flush:true});
  assert.equal(S.hash(fs.readFileSync(dest)),hash);
  console.log(JSON.stringify({hash,refs,resources:items.length,applied:false}));
 }
}catch(e){console.error("Callback package verification refused",e.stack?.match(/Callback\w+\.cjs:\d+/g));process.exitCode=1}
module.exports={assemble,images,generation};
