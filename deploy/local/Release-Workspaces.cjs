"use strict";
// O2 local C1 successor. Reuse the dedicated cluster guard and private,
// network-denied tenant canary. Only four image fields, the History ability
// annotation and the existing gateway service change in this installation.
const assert = require("node:assert/strict");
const fs = require("node:fs"), path = require("node:path");
const {execFileSync} = require("node:child_process");
const {randomUUID} = require("node:crypto");
const S = require("./Release-State.cjs");
const schema = require("./WorkspaceUpgrade.cjs");
const web = require("./web/check.cjs");
const host = "k3d-projectpoutine-v2-dev";
const gateway = "ppv2-admin-gateway";
const webTag = gateway+":local";
const oldWeb = "sha256:c585f6db8b41283fb844092117c6f7b7324641546c79976383b1157ef328302a";
const prefix = "docker.io/projectpoutine-v2/";
const oldHistory = prefix+"events@sha256:bef5600aefb533f01c2c62be4debec1ba74cb2f9f700e6484bf0241a82b1cde2";
const original = {
  "history-projector":oldHistory,
  "history-relay":oldHistory,
  "tenant-admin-setup":prefix+"tenantadmin@sha256:d939774a284def83d0c32923a326435c2a0c8f4a528d47510ce964e5009a9f11",
  "platform-tenant":prefix+"platform@sha256:b6797b7390f140f2d5cafc461515648475fabfa08b96245d9e60e02c57af0fa9"
};
const names = Object.keys(original);
const dir = path.join(S.cache,"workspace-releases");
const run = (exe,args,options={})=>execFileSync(exe,args,{windowsHide:true,encoding:"utf8",timeout:160000,
  maxBuffer:32<<20,stdio:["pipe","pipe","pipe"],...options})?.trim();
const docker = (...args)=>run("docker",["--context","desktop-linux",...args]);
const get = (...args)=>JSON.parse(S.k(["get",...args,"-o","json"]));
const wait = ms=>new Promise(done=>setTimeout(done,ms));
const hash = obj=>S.hash(JSON.stringify(obj));
const save = (name,data)=>fs.writeFileSync(path.join(dir,name),data,{flag:"wx",flush:true});
const image = d=>d.spec.template.spec.containers[0].image;
const history = name=>name.startsWith("history-");
const manifest = d=>hash(d.spec.template);
function inspectWeb(){
  const [g]=JSON.parse(docker("inspect",gateway));
  assert.equal(g.Config.Labels["com.docker.compose.project"],"ppv2-web");
  assert.equal(g.Mounts.length,1);
  assert.equal(g.Mounts[0].Destination,"/runtime");
  assert.equal(g.Mounts[0].RW,false);
  assert.match(g.Mounts[0].Name,/^ppv2-web-tls-[0-9a-f]+$/);
  const network=g.NetworkSettings.Networks[host];
  assert.ok(network && Object.keys(g.NetworkSettings.Networks).length===1);
  for(const bindings of Object.values(g.HostConfig.PortBindings)) {
    assert.equal(bindings.length,1); assert.equal(bindings[0].HostIp,"127.0.0.1");
  }
  return {id:g.Image,config:{WEB_IP:network.IPAddress,BRIDGE_HOST:network.Gateway,WEB_PREFIX:"28",WEB_TLS_VOLUME:g.Mounts[0].Name}};
}
function localGuard(){
  S.guard();
  S.deploy();
  const deny=get("networkpolicy","default-deny").spec;
  assert.ok(deny.policyTypes.includes("Egress") && deny.policyTypes.includes("Ingress"));
  assert.deepEqual(deny.podSelector,{});
  assert.ok(!deny.ingress?.length && !deny.egress?.length);
  for(const name of names){
    const d=get("deployment",name);
    assert.equal(d.metadata.labels["projectpoutine.version"],"v2");
    assert.equal(d.spec.strategy.type,"Recreate");
    assert.equal(d.spec.replicas,1);
    const containers=d.spec.template.spec.containers;
    assert.equal(containers.length,1);
    assert.equal(containers[0].imagePullPolicy,"Never");
    assert.ok(!JSON.stringify(d.spec.template).match(/signalwire|subscriber.token/i));
    assert.ok(!containers[0].env.some(e=>e.name==="V2_PRIVATE_CALLBACK_BINDING" && e.value));
  }
}
function stable(){
  const data=get("pods").items.filter(p=>!names.includes(p.metadata.labels?.["app.kubernetes.io/name"]));
  const ids=data.map(p=>[p.metadata.uid,p.status.containerStatuses?.map(c=>[c.name,c.imageID,c.restartCount])]).sort();
  const claims=get("pvc").items.map(v=>[v.metadata.uid,v.spec.volumeName]).sort();
  const unrelated=docker("ps","-a","--no-trunc","--format","{{.Names}} {{.ID}}").split(/\r?\n/).filter(x=>!x.startsWith(gateway+" ")).sort();
  return hash([ids,claims,unrelated]);
}
function ready(name,target){
  S.k(["rollout","status","deployment/"+name,"--timeout=100s"]);
  const d=get("deployment",name);
  assert.equal(image(d),target);
  const pods=get("pods","-l","app.kubernetes.io/name="+name).items.filter(p=>!p.metadata.deletionTimestamp);
  assert.equal(pods.length,1);
  const status=pods[0].status.containerStatuses[0];
  assert.ok(status.ready);
  assert.equal(status.imageID,target);
  if(target!==original[name]) {
    assert.equal(status.restartCount,0);
    if(history(name))assert.equal(pods[0].metadata.annotations["projectpoutine.intake-history"],"v1");
  }
  return d;
}
function build(name,commands,recipe){
  const folder=fs.mkdtempSync(path.join(dir,"build-"));
  const tag=prefix+name+":o2-"+randomUUID();
  const env={...process.env,GOOS:"linux",GOARCH:"amd64",CGO_ENABLED:"0",GOWORK:"off",GOENV:"off",GOFLAGS:"",
    GOPROXY:"off",GOTOOLCHAIN:"local",GOCACHE:path.join(S.cache,"go-cache"),GOMODCACHE:path.join(S.cache,"go-module-cache")};
  const hashes={};
  try {
    for(const [bin,pkg] of Object.entries(commands)){
      const file=path.join(folder,bin);
      run("go",["build","-mod=readonly","-trimpath","-buildvcs=false","-o",file,"./cmd/"+pkg],{env});
      hashes[bin]=S.hash(fs.readFileSync(file));
    }
    const file=path.join(folder,"Dockerfile");
    fs.writeFileSync(file,recipe);
    const args=["buildx","build","-q","--platform","linux/amd64","--pull=false","--network","none","--provenance=false","--sbom=false","-f",file,"-t",tag];
    if(name==="gateway"){
      docker(...args,"--load",folder);
      return {hashes,ref:docker("image","inspect","--format","{{.Id}}",tag)};
    }
    const archive=folder+".tar";
    try {
      docker(...args,"--output","type=docker,dest="+archive,folder);
      const ctr=["exec","-i",host+"-server-0","/bin/ctr","--namespace","k8s.io","images"];
      const fd=fs.openSync(archive,"r");
      try{
        run("docker",["--context","desktop-linux",...ctr,"import","--platform","linux/amd64","-"],{stdio:[fd,"pipe","pipe"]});
      }finally{fs.closeSync(fd)}
      const ref=prefix+name+"@"+S.images(tag);
      if(!docker(...ctr,"ls","-q").split(/\r?\n/).includes(ref))docker(...ctr,"tag",tag,ref);
      S.images(ref);
      return {hashes,ref};
    }finally{if(fs.existsSync(archive))fs.unlinkSync(archive)}
  } finally {
    assert.equal(path.dirname(folder),dir);
    fs.rmSync(folder,{recursive:true,force:true,maxRetries:3});
  }
}
function change(d,target,dry=false){
  const name=d.metadata.name;
  const ops=["uid","resourceVersion"].map(key=>({op:"test",path:"/metadata/"+key,value:d.metadata[key]}));
  ops.push({op:"replace",path:"/spec/template/spec/containers/0/image",value:target});
  if(history(name)){
    const key="/spec/template/metadata/annotations/projectpoutine.intake-history";
    ops.push(target===original[name]?{op:"remove",path:key}:{op:"add",path:key,value:"v1"});
  }
  const after=JSON.parse(S.k(["patch","deployment",name,"--type=json","-p",JSON.stringify(ops),"-o","json",...(dry?["--dry-run=server"]:[])]));
  assert.equal(image(after),target);
  return manifest(after);
}
function backup(){
  const binary=(exe,args,input)=>execFileSync(exe,args,{input,windowsHide:true,maxBuffer:256<<20,timeout:150000,stdio:["pipe","pipe","pipe"]});
  const raw=binary("kubectl",[...S.scope,"exec","postgres-0","--","pg_dump","--exclude-table-data=v2_exports.slots","--exclude-table-data=v2_exports.snapshots","-Fc","-U","v2_bootstrap","poutine_v2"]);
  assert.equal(raw.subarray(0,5).toString(),"PGDMP");
  const protect=(data,op)=>binary("powershell.exe",["-NoProfile","-Command","Add-Type -AssemblyName System.Security; $b=New-Object System.IO.MemoryStream; [Console]::OpenStandardInput().CopyTo($b); $p=[Security.Cryptography.ProtectedData]::"+op+"($b.ToArray(),$null,'CurrentUser'); if(!$p){exit 1}; [Console]::OpenStandardOutput().Write($p,0,$p.Length)"],data);
  const encrypted=protect(raw,"Protect");
  assert.equal(S.hash(protect(encrypted,"Unprotect")),S.hash(raw));
  save("before-"+randomUUID()+".dump.dpapi",encrypted);
}
async function stage(){
  await web();
  S.sql(schema.quiet+"\nSELECT 1");
  assert.equal(inspectWeb().id,oldWeb);
  const previous={},next={},refs={};
  for(const name of names){
    const d=ready(name,original[name]);
    S.images(image(d));
    previous[name]=manifest(d);
    if(history(name))assert.ok(!d.spec.template.metadata.annotations?.["projectpoutine.intake-history"]);
  }
  console.log("Verified installed workload pins and protected local web access.");
  schema.runMigration(S);
  const scratch=(bin,extra="")=>'FROM scratch\nLABEL projectpoutine.version="v2"\nCOPY --chmod=0555 '+bin+extra+' /\nUSER 65532:65532\nENTRYPOINT ["/'+bin+'"]\n';
  const app=build("platform",{platform:"platform",statebackup:"statebackup"},scratch("platform"," statebackup"));
  const admin=build("tenantadmin",{setup:"tenantadmin"},fs.readFileSync(path.join(__dirname,"web/setup.Dockerfile")));
  const events=build("events",{history:"events"},scratch("history"));
  const portal=build("gateway",{gateway:"admingateway",portal:"tenantportal"},fs.readFileSync(path.join(__dirname,"web/Dockerfile")));
  for(const name of names){
    refs[name]=(history(name)?events:name==="platform-tenant"?app:admin).ref;
    const d=get("deployment",name);
    assert.equal(manifest(d),previous[name]);
    next[name]=change(d,refs[name],true);
  }
  const proof={previous,next,refs,web:portal.ref,hashes:{...app.hashes,...events.hashes,...admin.hashes,...portal.hashes},ddl:S.hash(schema.migration(true))};
  const id=hash(proof);
  save(id+".json",JSON.stringify(proof));
  console.log("Staged candidate",id,JSON.stringify(proof.refs),portal.ref);
  canary(proof,id);
}
function canary(proof,id){
  S.images(proof.refs["platform-tenant"]);
  S.canary(proof.refs["platform-tenant"]);
  if(!fs.existsSync(path.join(dir,id+".tested")))save(id+".tested",id);
  console.log("Private tenant canary and server dry runs passed.");
}
async function switchWeb(id,config){
  docker("tag",id,webTag);
  run("docker",["--context","desktop-linux","compose","-f","deploy/local/web/compose.yaml","up","-d","--pull","never","--no-deps","gateway"],{env:{...process.env,...config}});
  for(let i=0;;i++){
    try{assert.equal(inspectWeb().id,id);await web();return}catch(e){if(i>=16)throw e;await wait(750)}
  }
}
async function release(action,id){
  assert.match(id,/^[a-f0-9]{64}$/);
  const proof=JSON.parse(fs.readFileSync(path.join(dir,id+".json")));
  assert.equal(hash(proof),id);
  if(action==="canary")return canary(proof,id);
  const before=inspectWeb();
  const check=()=>{
    for(const name of names)assert.equal(manifest(ready(name,proof.refs[name])),proof.next[name]);
    assert.equal(inspectWeb().id,proof.web);
  };
  if(action==="verify"){check();await web();return}
  assert.ok(["deploy","rollback"].includes(action));
  assert.equal(fs.readFileSync(path.join(dir,id+".tested"),"utf8"),id);
  S.sql(schema.quiet+"\nSELECT 1");
  for(const name of names){
    const d=get("deployment",name);
    assert.equal(manifest(d),action==="deploy"?proof.previous[name]:proof.next[name]);
    S.images(original[name]);S.images(proof.refs[name]);
  }
  assert.equal(before.id,action==="deploy"?oldWeb:proof.web);
  docker("image","inspect","--format","{{.Id}}",oldWeb);
  docker("image","inspect","--format","{{.Id}}",proof.web);
  const other=stable();
  async function rollback(){
    S.sql(schema.quiet+"\nSELECT 1");
    if(inspectWeb().id!==oldWeb || docker("image","inspect","--format","{{.Id}}",webTag)!==oldWeb)await switchWeb(oldWeb,before.config);
    for(const name of [...names].reverse()){
      const d=get("deployment",name);
      if(manifest(d)===proof.previous[name])continue;
      assert.equal(manifest(d),proof.next[name]);
      if(history(name)&&S.sql("SELECT count(*) FROM v2_routing.intake_outbox")!=="0")continue;
      change(d,original[name]);
      assert.equal(manifest(ready(name,original[name])),proof.previous[name]);
    }
    console.log("Restored the predecessor applications. Compatible schema retained.");
  }
  if(action==="rollback")return rollback();
  assert.equal(proof.ddl,S.hash(schema.migration(true)));
  docker("tag",oldWeb,gateway+":prior-"+id.slice(0,12));
  backup();
  console.log("Encrypted database backup verified. Applying guarded schema.");
  assert.equal(schema.runMigration(S,true),proof.ddl);
  try {
    for(const name of names){
      const d=get("deployment",name);
      assert.equal(manifest(d),proof.previous[name]);
      assert.equal(change(d,proof.refs[name]),proof.next[name]);
      assert.equal(manifest(ready(name,proof.refs[name])),proof.next[name]);
      console.log("Ready",name,proof.refs[name]);
    }
    await switchWeb(proof.web,before.config);
    check();
    assert.equal(stable(),other,"Unrelated workload, volume or container inventory changed");
    console.log("Verified installed images, readiness, gateway and retained inventory.");
  }catch(e){
    console.error("Deployment interrupted, checking for safe rollback.",e.message.slice(0,130));
    await rollback();
    throw e;
  }
}
async function main(){
  const [action,id]=process.argv.slice(2);
  localGuard();
  fs.mkdirSync(dir,{recursive:true});
  if(action==="stage")return stage();
  return release(action,id);
}
if(require.main===module)main().catch(e=>{console.error(e.message.split("\n").slice(0,3).join(" ").slice(0,350),e.stack.split("\n").find(line=>line.includes("at ")&&line.includes(".cjs:")));process.exitCode=1});
