"use strict";
// Isolated local V2 only. No schema installation and no provider credentials.
const fs=require("node:fs"), path=require("node:path"), assert=require("node:assert/strict");
const {spawnSync}=require("node:child_process"), {randomBytes,createHash,randomUUID}=require("node:crypto");
process.chdir(path.resolve(__dirname,"../.."));
const ns="projectpoutine-v2", context="k3d-projectpoutine-v2-dev", node=context+"-server-0";
const cache=path.resolve("bin/projectpoutine-v2"), dir=path.join(cache,"release-state-391");
const name="platform-tenant", uid="53183434-8527-418d-b7d5-0410d96e5c8b";
const repo="docker.io/projectpoutine-v2/platform";
const old=repo+"@sha256:5414fdbac33526ee3160ff6639afc79f9d60c918278e1ae53f92de02cb568dc8";
const hash=b=>createHash("sha256").update(b).digest("hex");
const save=(file,obj)=>fs.writeFileSync(path.join(dir,file+".json"),JSON.stringify(obj),{flag:"wx",flush:true});
const read=file=>JSON.parse(fs.readFileSync(path.join(dir,file+".json")));
const wait=ms=>Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,ms);
const run=(cmd,args,input,env=process.env)=>{
  const p=spawnSync(cmd,args,{input,env,windowsHide:true,maxBuffer:16<<20,timeout:150000,encoding:"utf8"});
  if(p.status!==0) throw Error(cmd+" "+args[0]+" failed "+(cmd==="kubectl"?p.stderr?.split("\n")[0].slice(0,130):p.stderr?.slice(-420)));
  return p.stdout.trim();
};
const scope=["--kubeconfig",cache+"/kubeconfig.yaml","--context",context,"-n",ns];
const k=(args,input)=>run("kubectl",[...scope,...args],input);
const docker=(...a)=>run("docker",["--context","desktop-linux",...a]);
const ctr=(...a)=>docker("exec",node,"/bin/ctr","--namespace","k8s.io",...a);
const get=(...a)=>JSON.parse(k(["get",...a,"-o","json"]));
const sql=q=>k(["exec","-i","postgres-0","--","psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],"BEGIN READ ONLY; SET LOCAL statement_timeout='5s'; "+q+";ROLLBACK;");
const deploy=()=>{
  const d=get("deployment",name);
  assert.equal(d.metadata.uid,uid);
  assert.equal(d.spec.replicas,1);
  assert.equal(d.spec.template.spec.containers.length,1);
  assert.equal(d.spec.template.spec.containers[0].imagePullPolicy,"Never");
  return d;
};
function guard(){
  assert.equal(k(["config","view","--minify","-o","jsonpath={.clusters[0].cluster.server}"]),"https://127.0.0.1:26472");
  assert.equal(get("namespace",ns).metadata.labels["projectpoutine.version"],"v2");
  assert.equal(docker("context","inspect","desktop-linux","--format","{{.Endpoints.docker.Host}}"),"npipe:////./pipe/dockerDesktopLinuxEngine");
  assert.equal(sql("SELECT system_identifier FROM pg_control_system()"),"7714077369538420775");
}
function idle(tenant){
  const filter=tenant?" AND tenant_id <> '"+tenant+"'":"";
  const drained=fs.readFileSync(path.join(__dirname,"Require-IntakeDrained.sql"),"utf8");
  assert.equal(sql(drained+"\nSELECT (SELECT count(*) FROM v2_identity.sessions WHERE expires_at>now()"+filter+"),"+
    "(SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained),"+
    "(SELECT count(*) FROM v2_voice.callback_local_deferral_due),(SELECT count(*) FROM v2_history.quarantine),"+
    "(SELECT count(*) FROM v2_sms.reply_intents WHERE status='queued'),"+
    "(SELECT count(*) FROM v2_routing.outbox o WHERE NOT EXISTS(SELECT FROM v2_history.delivery d WHERE (d.tenant_id,d.event_id)=(o.tenant_id,o.id))),"+
    "(SELECT count(*) FROM v2_sms.receipts WHERE kind='message' AND interaction_id IS NULL AND isfinite(next_attempt_at))"),"0|0|0|4|0|0|0");
  assert.equal(sql("SELECT has_function_privilege('v2_identity','v2_identity.remove_workspace(uuid,bytea,uuid,text)','EXECUTE'),"+
    "(SELECT count(*) FROM pg_class c JOIN pg_namespace n ON c.relnamespace=n.oid WHERE n.nspname='v2_directory' AND c.relname IN ('access','books','contacts','data_rows') AND c.relrowsecurity AND c.relforcerowsecurity AND has_table_privilege('v2_directory',c.oid,'SELECT'))"),"t|4");
  const inv=JSON.parse(run(process.execPath,["deploy/local/Check-RecoveryHost.cjs"]));
  return {voice:inv.voice,sts:inv.statefulSets,v1:hash(docker("ps","-a","--no-trunc","--format","{{.Names}} {{.ID}} {{.State}}").split(/\r?\n/).filter(x=>!x.startsWith(context)&&!x.startsWith("ppv2-")).sort().join("\n"))};
}
function live(){
  const report=JSON.parse(run(process.execPath,["deploy/local/Check-InstalledFeatures.cjs"]));
  return report.deployments[name].health;
}
function images(ref){
  const row=ctr("images","ls").split(/\r?\n/).find(x=>x.split(/\s+/)[0]===ref);
  assert.ok(row,"missing image "+ref);
  const digest=row.split(/\s+/)[2];
  assert.match(digest,/^sha256:[0-9a-f]{64}$/);
  if(ref.includes("@"))assert.equal(ref.split("@")[1],digest);
  return digest;
}
function build(){
  const id=randomUUID(), tag=repo+":state-"+id, folder=path.join(dir,id);
  fs.mkdirSync(folder);
  const env={...process.env,GOOS:"linux",GOARCH:"amd64",CGO_ENABLED:"0",GOFLAGS:"",GOWORK:"off",GOENV:"off",GOTOOLCHAIN:"local",GOPROXY:"off",GOSUMDB:"off",GOCACHE:path.join(cache,"go-cache"),GOMODCACHE:path.join(cache,"go-module-cache")};
  const hashes={};
  for(const pkg of ["platform","statebackup"]){
    const binary=path.join(folder,pkg);
    run("go",["build","-mod=readonly","-trimpath","-buildvcs=false","-o",binary,"./cmd/"+pkg],undefined,env);
    hashes[pkg]=hash(fs.readFileSync(binary));
  }
  fs.writeFileSync(path.join(folder,"Dockerfile"),'FROM scratch\nLABEL projectpoutine.version="v2"\nCOPY --chmod=0555 platform statebackup /\nUSER 65532:65532\nENTRYPOINT ["/platform"]\n');
  docker("buildx","build","--builder","desktop-linux","--platform","linux/amd64","--pull=false","--network","none","--provenance=false","--sbom=false","--load","--tag",tag,folder);
  const archive=folder+".tar", remote="/tmp/state-"+id+".tar";
  docker("save","--output",archive,tag);
  docker("cp",archive,node+":"+remote);
  try{ctr("images","import","--platform","linux/amd64",remote)}
  finally{docker("exec",node,"rm","-f",remote);fs.unlinkSync(archive)}
  const image=repo+"@"+images(tag);
  if(!ctr("images","ls","--quiet").split(/\r?\n/).includes(image))ctr("images","tag",tag,image);
  images(image);
  return {image,hashes};
}
const create=(obj,dry=false)=>JSON.parse(k(["create","-f","-","-o","json","--validate=strict",...(dry?["--dry-run=server"]:[])],JSON.stringify(obj)));
const root="/state/data";
function busy(pod,container){
  const p=spawnSync("kubectl",[...scope,"exec","-i",pod,"-c",container,"--","/statebackup","backup",root,"/state/probe-"+randomUUID(),randomBytes(32).toString("hex")],{input:randomBytes(32),windowsHide:true,timeout:16000});
  assert.equal(p.status,1);
  assert.match(p.stderr.toString(),/backup failed/);
  return true;
}

// Replace only the tenant image in this bare, service-less Pod. Its PostgreSQL
// sidecar, TLS, and emptyDir survive the replacement. No real tenant is mounted.
function rehearseSwitch(id,owner,first){
  const query=q=>k(["exec",id,"-c","db","--","psql","-XqAtw","-h","/tmp","-d","postgres","-U","postgres","-v","ON_ERROR_STOP=1","-c",q]);
  const token=randomUUID();
  query("CREATE TABLE rehearsal(witness uuid); INSERT INTO rehearsal VALUES('"+token+"')");
  const before=first.status.containerStatuses.find(c=>c.name==="db").containerID;
  let previous=first.status.containerStatuses.find(c=>c.name==="tenant");
  const phases=[previous.imageID];
  for(const next of [old,pin]){
    const pod=get("pod",id);
    assert.equal(pod.metadata.uid,owner);
    assert.equal(pod.spec.containers[1].name,"tenant");
    const patch=[
      {op:"test",path:"/metadata/uid",value:owner},
      {op:"test",path:"/metadata/resourceVersion",value:pod.metadata.resourceVersion},
      {op:"test",path:"/spec/containers/1/image",value:previous.imageID},
      {op:"replace",path:"/spec/containers/1/image",value:next}
    ];
    k(["patch","pod",id,"--type=json","-p",JSON.stringify(patch)]);
    let switched=false;
    for(let n=0;n<55;n++){
      wait(800);
      const current=get("pod",id);
      assert.equal(current.metadata.uid,owner);
      const db=current.status.containerStatuses.find(c=>c.name==="db");
      assert.ok(db.ready&&db.containerID===before&&db.restartCount===0);
      const app=current.status.containerStatuses.find(c=>c.name==="tenant");
      if(app?.ready&&app.imageID===next&&app.containerID!==previous.containerID){
        assert.equal(app.restartCount,previous.restartCount+1);
        assert.equal(query("SELECT witness FROM rehearsal"),token);
        if(next===pin)busy(id,"tenant");
        phases.push(app.imageID);
        previous=app;
        switched=true;
        break;
      }
    }
    assert.ok(switched,"image replacement failed readiness");
  }
  return {owner,phases,retainedSQL:true,restarts:previous.restartCount};
}
function requireIsolatedCanary(labels,services,policies){
  const selects=s=>Object.entries(s||{}).every(([k,v])=>labels[k]===v);
  for(const service of services)assert.ok(!selects(service.spec.selector));
  let deny=false;
  for(const p of policies){
    // Labels and expressions are conjunctive. A required label that is
    // absent already excludes the canary (including the web gateway rule).
    if(selects(p.spec.podSelector.matchLabels)){
      assert.ok(!p.spec.podSelector.matchExpressions?.length);
      assert.equal(p.metadata.name,"default-deny");
      assert.ok(p.spec.policyTypes.includes("Ingress") && p.spec.policyTypes.includes("Egress"));
      assert.ok(!p.spec.ingress?.length&&!p.spec.egress?.length);
      deny=true;
    }
  }
  assert.ok(deny,"Missing default-deny coverage for canary");
}
function canary(image,switchImages=false){
  const id="ppv2-state-"+randomBytes(6).toString("hex");
  const labels={"app.kubernetes.io/name":id};
  requireIsolatedCanary(labels,get("services").items,get("networkpolicies").items);
  const pg=get("pod","postgres-0").spec.containers[0].image;
  assert.ok(pg.endsWith("@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37"));
  const safe={imagePullPolicy:"Never",securityContext:{allowPrivilegeEscalation:false,readOnlyRootFilesystem:true,capabilities:{drop:["ALL"]}},resources:{requests:{memory:"64Mi",cpu:"50m"},limits:{memory:"384Mi",cpu:"1"}}};
  const volumes=["tls","state","tmp"].map(name=>({name,emptyDir:{sizeLimit:"160Mi"}}));
  const mounts=volumes.map(({name})=>({name,mountPath:"/"+name}));
  const env={PLATFORM_MODE:"tenant",MATCH_REDIS_ADDR:"127.0.0.1:6379"};
  for(const key of ["IDENTITY","ROUTING","WORKFLOW","CHAT","OPS_SCOPE","OPS_SUPERVISOR","OPS_REPORTING","QUALITY","SMS"])env[key+"_DB"]="host=127.0.0.1 dbname=postgres user=postgres sslmode=disable";
  for(const key of ["WORKFLOW_RUN_KEY","MATCH_REDIS_PASSWORD","SMS_FIXTURE_KEY"])env[key]=randomBytes(32).toString("hex");
  if(image!==old)Object.assign(env,{V2_CONNECTOR_STATE:root,V2_CONNECTOR_CONFIG:"/tls/config.json"});
  const setup='openssl req -nodes -x509 -newkey rsa:2048 -subj /CN=localhost -days 1 -out /tls/tls.crt -keyout /tls/tls.key; chmod 644 /tls/tls.key; echo \'{"version":1,"bindings":[],"agentToolsTenants":["'+randomUUID()+'"]}\' >/tls/config.json';
  const pod={apiVersion:"v1",kind:"Pod",metadata:{name:id,namespace:ns,labels},spec:{
    automountServiceAccountToken:false,enableServiceLinks:false,restartPolicy:switchImages?"Always":"Never",activeDeadlineSeconds:switchImages?240:120,terminationGracePeriodSeconds:2,
    securityContext:{runAsNonRoot:true,runAsUser:999,runAsGroup:999,fsGroup:65532,seccompProfile:{type:"RuntimeDefault"}},
    volumes,initContainers:[{...safe,name:"setup",image:pg,volumeMounts:mounts,command:["sh","-ec",setup]}],
    containers:[{...safe,name:"db",image:pg,volumeMounts:[mounts[2]],command:["sh","-ec","initdb -D /tmp/data -A trust -U postgres >/dev/null; exec postgres -D /tmp/data -k /tmp -c listen_addresses=127.0.0.1"]},
    {...safe,name:"tenant",image,securityContext:{...safe.securityContext,runAsUser:65532,runAsGroup:65532},
      volumeMounts:[{...mounts[0],readOnly:true},mounts[1]],env:Object.entries(env).map(([name,value])=>({name,value})),
      readinessProbe:{httpGet:{path:"/healthz",scheme:"HTTPS",port:8443},periodSeconds:2}}]}};
  create(pod,true);
  const owner=create(pod).metadata.uid;
  try{
    for(let i=0;i<45;i++){
      const p=get("pod",id);
      assert.equal(p.metadata.uid,owner);
      if(p.status.phase==="Failed")throw Error("canary failed "+JSON.stringify(p.status.containerStatuses?.map(c=>[c.name,c.state.terminated?.exitCode])));
      const s=p.status.containerStatuses?.find(c=>c.name==="tenant");
      if(s?.ready){
        assert.equal(s.imageID,image);
        if(image!==old)busy(id,"tenant");
        if(switchImages)return rehearseSwitch(id,owner,p);
        return owner;
      }
      wait(1000);
    }
    throw Error("canary timeout");
  }catch(e){
    for(const c of ["setup","tenant","db"])try{console.error(k(["logs",id,"-c",c,"--tail=3"]).slice(-350))}catch{}
    throw e;
  }finally{
    k(["delete","--raw","/api/v1/namespaces/"+ns+"/pods/"+id,"-f","-"],JSON.stringify({apiVersion:"v1",kind:"DeleteOptions",preconditions:{uid:owner}}));
    k(["wait","--for=delete","pod/"+id,"--timeout=30s"]);
  }
}
function prepare(){
  const d=deploy();
  assert.equal(d.metadata.generation,194);
  assert.equal(d.spec.template.spec.containers[0].image,old);
  assert.ok(!d.spec.template.spec.containers[0].env.some(e=>e.name.startsWith("V2_CONNECTOR_")));
  const inv=idle();
  live();images(old);
  fs.mkdirSync(dir,{recursive:true});
  assert.ok(!fs.existsSync(path.join(dir,"prepared.json")));
  const release=fs.existsSync(path.join(dir,"build.json"))?read("build"):build();
  if(!fs.existsSync(path.join(dir,"build.json")))save("build",release);
  console.log(JSON.stringify(release));
  const candidate=canary(release.image),rollback=canary(old);
  const original={template:d.spec.template,strategy:d.spec.strategy};
  assert.deepEqual(idle(),inv);
  save("prepared",{...release,original,inv,candidate,rollback});
  console.log(JSON.stringify({candidate,rollback}));
}
if(require.main===module){
  guard();
  if(process.argv[2]==="prepare")prepare();
}
const pin="docker.io/projectpoutine-v2/platform@sha256:050221177eaaaaf2903e4f2e4a26d5e69a7c4f0bb437c6c63a7d5180e2d2726b";
const stateName="platform-state-391";
function target(r){
  const t=structuredClone(r.original.template),s=t.spec,c=s.containers[0];
  c.image=pin;
  c.env.push({name:"V2_CONNECTOR_CONFIG",value:"/config/connectors.json"},{name:"V2_CONNECTOR_STATE",value:root});
  c.volumeMounts.push({name:"state",mountPath:"/state"},{name:"config",mountPath:"/config",readOnly:true});
  s.volumes.push({name:"state",persistentVolumeClaim:{claimName:stateName}},{name:"config",secret:{secretName:stateName,defaultMode:288}});
  return {template:t,strategy:{type:"Recreate"}};
}
function patch(d,next,dry=false){
  const ops=["uid","resourceVersion"].map(x=>({op:"test",path:"/metadata/"+x,value:d.metadata[x]}));
  for(const [field,value] of Object.entries(next))ops.push({op:"replace",path:"/spec/"+field,value});
  return JSON.parse(k(["patch","deployment",name,"--type=json","-p",JSON.stringify(ops),"-o","json",...(dry?["--dry-run=server"]:[])]));
}
const spec=d=>({template:d.spec.template,strategy:d.spec.strategy});
function expected(d,r){
  const actual=spec(d);
  if(actual.template.metadata.annotations?.["projectpoutine.local/state-restart"]){
    const t=structuredClone(actual.template);
    delete t.metadata.annotations["projectpoutine.local/state-restart"];
    if(!Object.keys(t.metadata.annotations).length)delete t.metadata.annotations;
    actual.template=t;
  }
  assert.ok(require("node:util").isDeepStrictEqual(actual,target(r)),"unexpected tenant template");
}
function validate(r){
  assert.equal(r.image,pin);
  assert.equal(hash(JSON.stringify(r.original)),"2413bb9c46afd67bcd3df853231de217af7ada7a999002c2d7633cd123db6f75");
  images(old);images(pin);
}
function ready(r,image){
  k(["rollout","status","deployment/"+name,"--timeout=110s"]);
  const d=deploy();
  if(image===pin)expected(d,r);
  const pods=get("pods","-l","app.kubernetes.io/name="+name).items.filter(p=>!p.metadata.deletionTimestamp);
  assert.equal(pods.length,1);
  const p=pods[0],c=p.status.containerStatuses[0];
  assert.equal(c.imageID,image);
  assert.equal(p.spec.nodeName,node);
  assert.ok(c.ready&&!c.restartCount);
  const health=live();
  const result={image,pod:p.metadata.uid,health};
  if(image===pin){
    const info=read("storage"),claim=get("pvc",stateName),secret=get("secret",stateName);
    assert.equal(claim.metadata.uid,info.claim);
    assert.equal(claim.status.phase,"Bound");
    assert.equal(secret.metadata.uid,info.secret);
    assert.ok(secret.immutable);
    assert.equal(hash(Buffer.from(secret.data["connectors.json"],"base64")),info.config);
    result.claim=info.claim;
    result.busy=busy(p.metadata.name,c.name);
  }
  return result;
}
function resources(tenant){
  const journal=JSON.parse(fs.readFileSync("bin/acceptance-tenant.json"));
  assert.equal(journal.id,tenant);
  assert.equal(journal.state,"created");
  assert.match(journal.slug,/^qa-[0-9a-f]{20}$/);
  assert.equal(sql("SELECT slug FROM v2_identity.tenants WHERE active AND id='"+tenant+"'"),journal.slug);
  const config=JSON.stringify({version:1,bindings:[],agentToolsTenants:[tenant]});
  const metadata={name:stateName,namespace:ns,labels:{"projectpoutine.version":"v2"}};
  const pvc={apiVersion:"v1",kind:"PersistentVolumeClaim",metadata,spec:{accessModes:["ReadWriteOnce"],resources:{requests:{storage:"1Gi"}}}};
  const secret={apiVersion:"v1",kind:"Secret",metadata,immutable:true,stringData:{"connectors.json":config}};
  create(pvc,true);create(secret,true);
  const result={tenant,claim:create(pvc).metadata.uid,secret:create(secret).metadata.uid,config:hash(config)};
  save("storage",result);
}
function rollback(r,d){
  expected(d,r);
  patch(d,{template:r.original.template,strategy:{type:"Recreate"}});
  const result=ready(r,old);
  const current=deploy();
  assert.deepEqual(current.spec.template,r.original.template);
  patch(current,{strategy:r.original.strategy});
  return result;
}
function main(mode,tenant){
  const r=read("prepared");
  validate(r);
  const d=deploy(),next=target(r);
  if(mode==="status"){
    const image=d.spec.template.spec.containers[0].image;
    assert.ok([pin,old].includes(image));
    return ready(r,image);
  }
  if(mode==="deploy"||mode==="dry"){
    assert.equal(d.metadata.generation,194);
    assert.deepEqual(spec(d),r.original);
    assert.deepEqual(spec(patch(d,next,true)),next);
    if(mode==="dry")return {dryRun:true,image:pin};
    assert.match(tenant,/^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/);
    assert.deepEqual(idle(),r.inv);
    live();
    resources(tenant);
  }else{
    expected(d,r);
    const info=read("storage");
    assert.match(info.tenant,/^[a-f0-9-]{36}$/);
    if(mode==="rollback")return rollback(r,d);
    assert.equal(mode,"restart");
    assert.deepEqual(idle(info.tenant),r.inv);
    next.template.metadata.annotations={...next.template.metadata.annotations,"projectpoutine.local/state-restart":randomUUID()};
    patch(d,next,true);
  }
  try{
    patch(d,next);
    return ready(r,pin);
  }catch(e){
    const current=deploy();
    if(require("node:util").isDeepStrictEqual(spec(current),next)){
      console.error("Rolling back failed tenant release");
      console.error(JSON.stringify(rollback(r,current)));
    }
    throw e;
  }
}
if(require.main!==module){
  module.exports={guard,idle,deploy,ready,read,build,canary,requireIsolatedCanary,pin,patch,spec,scope,cache,hash,k,sql,images,expected};
}else if(process.argv[2]==="rehearse-switch"){
  validate(read("prepared"));
  console.log(JSON.stringify(canary(pin,true)));
}else if(process.argv[2]!=="prepare")console.log(JSON.stringify(main(...process.argv.slice(2))));
