"use strict";
// One-time 3.33 -> 3.34 local V2 transition. Run from the repository root.
const fs = require("node:fs");
const {spawnSync} = require("node:child_process");
const {randomBytes, createHash} = require("node:crypto");
const assert = require("node:assert/strict");
const dir = "bin/projectpoutine-v2/installed-334";
const secret = "callback-lifecycle-334";
const node = "k3d-projectpoutine-v2-dev-server-0";
const scope = ["--kubeconfig","bin/projectpoutine-v2/kubeconfig.yaml","--context","k3d-projectpoutine-v2-dev","-n","projectpoutine-v2"];
const oldHistory = "docker.io/projectpoutine-v2/events@sha256:ead12eb3f29a53cdb7a8f431978d2fe7b60af39898cf4d6306e12c3cebe097f8";
const oldPlatform = "docker.io/projectpoutine-v2/platform@sha256:27331b14f66a6c6e6defda2678ea718f3e0a54b7647ea59f07eea4c09400940a";
const identities = {
  "history-projector":["53a892ec-0e8a-43c3-b968-bf398451713e",10,oldHistory],
  "history-relay":["88d674bc-7761-4af1-9d44-8d41b870e524",8,oldHistory],
  "platform-tenant":["53183434-8527-418d-b7d5-0410d96e5c8b",182,oldPlatform]
};
const run = (cmd,args,input,privateInput=false) => {
  const result=spawnSync(cmd,args,{input,windowsHide:true,maxBuffer:128<<20,timeout:120000});
  if(result.status!==0) throw Error(cmd+" "+args.slice(0,1)+" failed "+(privateInput?"(protected input)":result.stderr?.toString().slice(0,500)));
  return result.stdout;
};
const kube = (args,input,sensitive)=>run("kubectl",[...scope,...args],input,sensitive);
const db = (body,sensitive=false)=>kube(["exec","-i","postgres-0","--","psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],body,sensitive).toString().trim();
const json = (...args)=>JSON.parse(kube(["get",...args,"-o","json"]));
const digest = b=>createHash("sha256").update(b).digest("hex");
const save = (file,data)=>fs.writeFileSync(dir+"/"+file,data,{flag:"wx"});
const read = file=>fs.readFileSync(dir+"/"+file);
const pause = ()=>Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,1000);
const pendingSQL = "SELECT o.id FROM v2_routing.outbox o LEFT JOIN v2_history.delivery d ON (d.tenant_id,d.event_id)=(o.tenant_id,o.id) WHERE d.event_id IS NULL ORDER BY o.id";
function idle(){
  assert.equal(db("SELECT (SELECT count(*) FROM v2_voice.bindings WHERE enabled),(SELECT count(*) FROM v2_identity.sessions WHERE expires_at>now()),(SELECT count(*) FROM v2_voice.callback_local_deferral_due),(SELECT count(*) FROM v2_history.quarantine)"),"0|0|0|4");
  kube(["exec","deployment/voice-switch","-c","voice-observer","--","/opt/freeswitch/bin/voicewatch","health"]);
}
function checked(name,initial=true) {
  const d=json("deployment",name);
  const [uid,gen,image]=identities[name];
  assert.equal(d.metadata.uid,uid);
  assert.equal(d.spec.replicas,1);
  assert.equal(d.spec.template.spec.containers.length,1);
  const c=d.spec.template.spec.containers[0];
  assert.equal(c.imagePullPolicy,"Never");
  if(initial){
    assert.equal(d.metadata.generation,gen);
    assert.equal(c.image,image);
    assert.equal(d.status.readyReplicas,1);
    assert.ok(!c.env.some(e=>e.name==="CALLBACK_LIFECYCLE_DB"));
  }
  return d;
}
function backup(){
  idle();
  fs.mkdirSync(dir,{recursive:true});
  const templates=Object.fromEntries(Object.keys(identities).map(n=>[n,checked(n).spec.template]));
  const pending=db(pendingSQL).split("\n");
  assert.equal(pending.length,16);
  assert.ok(pending.every(id=>/^[0-9a-f-]{36}$/.test(id)));
  const raw=kube(["exec","postgres-0","--","pg_dump","--exclude-table-data=v2_exports.slots","--exclude-table-data=v2_exports.snapshots","-Fc","-U","v2_bootstrap","poutine_v2"]);
  assert.equal(raw.subarray(0,5).toString(),"PGDMP");
  kube(["exec","-i","postgres-0","--","pg_restore","-f","/dev/null"],raw,true);
  const protect="Add-Type -AssemblyName System.Security; $b=New-Object System.IO.MemoryStream; [Console]::OpenStandardInput().CopyTo($b); $p=[Security.Cryptography.ProtectedData]::Protect($b.ToArray(),$null,'CurrentUser'); if(!$p){exit 1}; [Console]::OpenStandardOutput().Write($p,0,$p.Length)";
  const encrypted=run("powershell.exe",["-NoProfile","-Command",protect],raw,true);
  assert.ok(encrypted.length>raw.length);
  save("before.dump.dpapi",encrypted);
  const unprotect=protect.replace("::Protect","::Unprotect");
  assert.equal(digest(run("powershell.exe",["-NoProfile","-Command",unprotect],read("before.dump.dpapi"),true)),digest(raw));
  save("baseline.json",JSON.stringify({pending,templates,backupSHA256:digest(raw)}));
  console.log("Backup verified",digest(raw),"Pending",pending.length);
}
if(process.argv[2]==="backup") backup();
function baseline(){
  const saved=JSON.parse(read("baseline.json"));
  assert.ok(saved.pending.length===16 && saved.pending.every(id=>/^[0-9a-f-]{36}$/.test(id)));
  return saved;
}
function imageRef(component,sha){
  assert.match(sha,/^[a-f0-9]{64}$/);
  const image="docker.io/projectpoutine-v2/"+component+"@sha256:"+sha;
  const images=run("docker",["--context","desktop-linux","exec",node,"/bin/ctr","--namespace","k8s.io","images","ls"]).toString();
  assert.ok(images.split("\n").some(line=>line.split(/\s+/)[0]===image && line.split(/\s+/)[2]==="sha256:"+sha),"Missing local image");
  return image;
}
function patch(d,template){
  const ops=[
    {op:"test",path:"/metadata/uid",value:d.metadata.uid},
    {op:"test",path:"/metadata/resourceVersion",value:d.metadata.resourceVersion},
    {op:"replace",path:"/spec/template",value:template}
  ];
  kube(["patch","deployment",d.metadata.name,"--type=json","-p",JSON.stringify(ops)]);
}
function ready(name,image){
  kube(["rollout","status","deployment/"+name,"--timeout=85s"]);
  for(let i=0;i<25;i++){
    const pods=json("pods","-l","app.kubernetes.io/name="+name).items;
    if(pods.length===1 && !pods[0].metadata.deletionTimestamp){
      const pod=pods[0];
      const state=pod.status.containerStatuses?.[0];
      if(state?.ready && state.imageID===image && state.restartCount===0 && pod.spec.nodeName===node){
        const rs=json("replicaset",pod.metadata.ownerReferences[0].name);
        assert.equal(rs.metadata.uid,pod.metadata.ownerReferences[0].uid);
        assert.ok(rs.metadata.ownerReferences.some(o=>o.controller && o.uid===identities[name][0]));
        console.log(name,"ready",pod.metadata.uid,image);
        return;
      }
    }
    pause();
  }
  throw Error(name+" failed readiness");
}
function replace(name,image){
  const d=checked(name);
  const before=baseline().templates[name];
  assert.equal(digest(JSON.stringify(d.spec.template)),digest(JSON.stringify(before)));
  const next=structuredClone(before);
  const c=next.spec.containers[0];
  c.image=image;
  if(name==="platform-tenant") c.env.push({name:"CALLBACK_LIFECYCLE_DB",valueFrom:{secretKeyRef:{name:secret,key:"dsn"}}});
  try {
    patch(d,next);
    ready(name,image);
  } catch(error){
    const current=checked(name,false);
    if(current.metadata.generation===d.metadata.generation+1 && current.spec.template.spec.containers[0].image===image){
      patch(current,before);
      ready(name,before.spec.containers[0].image);
    }
    throw error;
  }
}
function reconcile(){
  const ids=baseline().pending.map(id=>"'"+id+"'").join(",");
  const check=`WITH candidate AS (
    SELECT o.*,to_char(o.occurred_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS') ||
       coalesce('.'||nullif(rtrim(to_char(o.occurred_at AT TIME ZONE 'UTC','US'),'0'),''),'')||'Z' AS stamp
    FROM v2_routing.outbox o WHERE o.id IN (${ids})
  )
  SELECT count(*),count(distinct o.id),count(*) filter(where o.event_kind like 'interaction.callback%'),
         (SELECT count(*) FROM v2_history.quarantine)
  FROM candidate o
  JOIN v2_history.delivery d ON (d.tenant_id,d.event_id)=(o.tenant_id,o.id)
  JOIN v2_history.events h ON (h.tenant_id,h.event_id,h.interaction_id,h.revision,h.kind,h.occurred_at,h.stream_sequence)
    =(o.tenant_id,o.id,o.interaction_id,o.revision,o.event_kind,o.occurred_at,d.stream_sequence)
  WHERE h.digest=sha256(convert_to(regexp_replace(json_build_object(
     'version',1,'eventId',o.id,'tenantId',o.tenant_id,'interactionId',o.interaction_id,
     'revision',o.revision,'kind',o.event_kind,'occurredAt',o.stamp)::text,'[[:space:]]','','g'),'UTF8'))`;
  for(let i=0;i<12;i++){
    const counts=db(check);
    assert.equal(counts.split("|")[3],"4","Quarantine changed");
    if(counts==="16|16|14|4"){
      assert.equal(db(pendingSQL),"");
      console.log("Verified 16 unique events with exact digests and stream sequences, 14 callbacks, backlog zero, unchanged quarantine");
      return;
    }
    console.log("Projecting",counts);
    pause();
  }
  throw Error("Incomplete projection");
}
function history(sha){
  const image=imageRef("events",sha);
  idle();
  assert.deepEqual(db(pendingSQL).split("\n"),baseline().pending);
  checked("platform-tenant");
  checked("history-relay");
  replace("history-projector",image);
  replace("history-relay",image);
  reconcile();
}
if(process.argv[2]==="history") history(process.argv[3]);
if(process.argv[2]==="verify") reconcile();

const testReader = ()=>console.log(db(fs.readFileSync("deploy/local/Test-Callback334Installed.sql","utf8")));
function install(){
  idle();
  reconcile();
  checked("platform-tenant");
  assert.equal(db("SELECT count(*) FROM pg_roles WHERE rolname IN ('v2_callback_lifecycle_reader','v2_callback_lifecycle_definer')"),"0");
  const files=["lifecycle","physical"].map(s=>fs.readFileSync("internal/history/callback_local_"+s+".sql","utf8"));
  db("BEGIN; SET LOCAL lock_timeout='2s'; SET LOCAL statement_timeout='10s';\n"+files.join("\n")+"\nCOMMIT;");
  console.log("Installed reader functions with no login password");
  testReader();
}
function platform(sha,retry=false){
  const image=imageRef("platform",sha);
  idle();
  reconcile();
  if(retry) identities["platform-tenant"][1]=184;
  checked("platform-tenant");
  assert.equal(db("SELECT count(*) FROM pg_authid WHERE rolname='v2_callback_lifecycle_reader' AND rolpassword IS NULL"),"1");
  let password;
  if(retry){
    const result=json("secret",secret);
    assert.equal(result.metadata.uid,read("secret-uid").toString());
    assert.equal(result.immutable,true);
    password=new URL(Buffer.from(result.data.dsn,"base64").toString()).password;
    assert.ok(/^[a-f0-9]{64}$/.test(password));
  }else{
    password=randomBytes(32).toString("hex");
    const dsn="postgres://v2_callback_lifecycle_reader:"+password+"@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable";
    const result=JSON.parse(kube(["create","-f","-","-o","json"],JSON.stringify({
      apiVersion:"v1",kind:"Secret",type:"Opaque",immutable:true,
      metadata:{namespace:"projectpoutine-v2",name:secret,labels:{"projectpoutine.version":"v2"}},
      data:{dsn:Buffer.from(dsn).toString("base64")}
    }),true));
    save("secret-uid",result.metadata.uid);
  }
  try {
    assert.equal(db("SHOW password_encryption"),"scram-sha-256");
    kube(["exec","-i","postgres-0","--","psql","-Xqw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1",
      "-c","\\password v2_callback_lifecycle_reader"],password+"\n"+password+"\n",true);
    if(retry) db("ALTER ROLE v2_callback_lifecycle_reader LOGIN");
    testReader();
    replace("platform-tenant",image);
  } catch(error){
    db("ALTER ROLE v2_callback_lifecycle_reader NOLOGIN PASSWORD NULL");
    throw error;
  }
}
if(process.argv[2]==="install") install();
if(process.argv[2]==="test") testReader();
if(process.argv[2]==="platform") platform(process.argv[3]);
if(process.argv[2]==="retry") platform(process.argv[3],true);
