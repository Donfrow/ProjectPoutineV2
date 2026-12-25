"use strict";
// Local V2 only. Run from the checkout root. No installed credentials in argv or output.
const fs=require("node:fs"), {spawnSync}=require("node:child_process");
const assert=require("node:assert/strict");
const {randomBytes,createHash}=require("node:crypto");
const dir="bin/projectpoutine-v2/acceptance-358";
const scope=["--kubeconfig","bin/projectpoutine-v2/kubeconfig.yaml","--context","k3d-projectpoutine-v2-dev","-n","projectpoutine-v2"];
const node="k3d-projectpoutine-v2-dev-server-0", secret="platform-directory-358";
const old={
 "platform-tenant":["53183434-8527-418d-b7d5-0410d96e5c8b",185,"065038a4f1e5b959146ab32153c5221fdef2930ada66ddd2044e5cb42ff8144e"],
 "platform-system":["08f60891-6424-46ef-ad8e-4c5bdfed6920",49,"a0b585ce0a29c2879fd6737b83af960b3006f4a84b194b8c37e173b69a97aaad"]
};
const repo="docker.io/projectpoutine-v2/platform@sha256:";
const candidate=repo+"5414fdbac33526ee3160ff6639afc79f9d60c918278e1ae53f92de02cb568dc8";
const retry=process.argv[2]==="roll-after-revert";
if(retry){
 old["platform-tenant"][1]=192;
 old["platform-system"][1]=53;
}
const sha=b=>createHash("sha256").update(b).digest("hex");
const sleep=ms=>Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,ms);
const save=(file,data)=>fs.writeFileSync(dir+"/"+file,data,{flag:"wx",flush:true});
const read=file=>fs.readFileSync(dir+"/"+file);
function run(cmd,args,input,hidden=false){
 const p=spawnSync(cmd,args,{windowsHide:true,timeout:140000,maxBuffer:128<<20,input});
 if(p.status!==0)throw Error(cmd+" failed "+(hidden?"(protected operation)":p.stderr?.toString().slice(-700)));
 return p.stdout;
}
const kube=(args,input,hidden)=>run("kubectl",[...scope,...args],input,hidden);
const docker=(args,input,hidden)=>run("docker",["--context","desktop-linux",...args],input,hidden);
const get=(...a)=>JSON.parse(kube(["get",...a,"-o","json"]));
const psql=["psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"];
const sql=(q,hidden)=>kube(["exec","-i","postgres-0","--",...psql],q,hidden).toString().trim();
const migration=()=>fs.readFileSync("deploy/local/AcceptanceMigration.sql","utf8");
const wrap=(action,extra="")=>"BEGIN;\n"+migration()+"\n"+extra+"\n"+action+";";
const fingerprint=`SELECT count(*),encode(sha256(convert_to(string_agg(to_jsonb(i)::text,',' ORDER BY tenant_id,id),'UTF8')),'hex') FROM v2_routing.interactions i WHERE state IN ('offered','active','wrap_up','connecting')`;
const idleSQL=fs.readFileSync(path.join(__dirname,"Require-IntakeDrained.sql"),"utf8")+`
 SELECT (SELECT count(*) FROM v2_identity.sessions WHERE expires_at>now()),
 (SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained),
 (SELECT count(*) FROM v2_voice.callback_local_deferral_due),
 (SELECT count(*) FROM v2_history.quarantine),
 (SELECT count(*) FROM v2_routing.outbox o WHERE NOT EXISTS(SELECT FROM v2_history.delivery d WHERE (d.tenant_id,d.event_id)=(o.tenant_id,o.id))),
 (SELECT count(*) FROM v2_sms.reply_intents WHERE status='queued'),
 (SELECT count(*) FROM v2_sms.receipts WHERE kind='message' AND interaction_id IS NULL AND isfinite(next_attempt_at))`;
function idle(){
 assert.equal(sql(idleSQL),"0|0|0|4|0|0|0");
 const out=JSON.parse(run(process.execPath,["deploy/local/Check-RecoveryHost.cjs"]));
 const receipt="bin/projectpoutine-v2/fs-v1-stations.json";
 if(fs.existsSync(receipt))require("./FreeSwitchTopology.cjs").requireStations(out,JSON.parse(fs.readFileSync(receipt)));
 else assert.equal(out.readyPods,10);
 return out;
}
function deployment(name){
 const d=get("deployment",name);
 assert.equal(d.metadata.uid,old[name][0]);
 assert.equal(d.spec.template.spec.containers.length,1);
 assert.equal(d.spec.template.spec.containers[0].imagePullPolicy,"Never");
 assert.equal(d.spec.replicas,1);
 return d;
}
function original(){
 const templates={};
 for(const name of Object.keys(old)){
   const d=deployment(name);
   assert.equal(d.metadata.generation,old[name][1]);
   assert.equal(d.spec.template.spec.containers[0].image,repo+old[name][2]);
   assert.equal(d.status.readyReplicas,1);
   templates[name]={template:d.spec.template,strategy:d.spec.strategy};
 }
 return templates;
}
function protect(raw,op){
 const ps="Add-Type -AssemblyName System.Security; $b=New-Object System.IO.MemoryStream; [Console]::OpenStandardInput().CopyTo($b); $p=[Security.Cryptography.ProtectedData]::"+op+"($b.ToArray(),$null,'CurrentUser'); if(!$p){exit 1}; [Console]::OpenStandardOutput().Write($p,0,$p.Length)";
 return run("powershell.exe",["-NoProfile","-Command",ps],raw,true);
}
function backup(){
 const inventory=idle(),templates=original(),archive=sql(fingerprint);
 assert.match(archive,/^83\|[0-9a-f]{64}$/);
 const raw=kube(["exec","postgres-0","--","pg_dump","--exclude-table-data=v2_exports.slots","--exclude-table-data=v2_exports.snapshots","-Fc","-U","v2_bootstrap","poutine_v2"]);
 assert.equal(raw.subarray(0,5).toString(),"PGDMP");
 const encrypted=protect(raw,"Protect");
 fs.mkdirSync(dir,{recursive:true});
 save("before.dump.dpapi",encrypted);
 assert.equal(sha(protect(read("before.dump.dpapi"),"Unprotect")),sha(raw));
 save("baseline.json",JSON.stringify({inventory,templates,archive,backup:sha(raw)}));
 console.log("Encrypted snapshot read back",sha(raw),archive);
}
const baseline=()=>JSON.parse(read("baseline.json"));
const smoke=`SET LOCAL ROLE v2_identity;
SELECT has_function_privilege(current_user,'v2_identity.remove_workspace(uuid,bytea,uuid,text)','EXECUTE');
SET LOCAL ROLE v2_operator;
SELECT has_function_privilege(current_user,'v2_identity.lifecycle_step(uuid,bigint,text)','EXECUTE');
SET LOCAL ROLE v2_directory;
SELECT count(*) FROM v2_directory.books;
SET LOCAL ROLE v2_routing;
SELECT count(*) FROM v2_voice.callback_requests WHERE booked_for IS NULL;
SELECT count(*) FROM v2_routing.interactions;
SET LOCAL ROLE v2_sms;
SELECT count(*) FROM v2_sms.receipts WHERE kind='message';
SELECT count(*) FROM v2_sms.conflicting_stops;
RESET ROLE;`;
function rehearse(standalone=false){
 // A tenant image-only upgrade must read the already migrated catalog.
 // Keep the new snapshot in memory, never rerun the old migration.
 const b=standalone?{archive:sql(fingerprint)}:baseline();
 const raw=standalone?kube(["exec","postgres-0","--","pg_dump","--exclude-table-data=v2_exports.slots","--exclude-table-data=v2_exports.snapshots","-Fc","-U","v2_bootstrap","poutine_v2"],undefined,true):protect(read("before.dump.dpapi"),"Unprotect");
 if(!standalone)assert.equal(sha(raw),b.backup);
 else {
   assert.equal(sql(idleSQL),"0|0|0|4|0|0|0");
   assert.equal(b.archive,baseline().archive);
   assert.equal(raw.subarray(0,5).toString(),"PGDMP");
 }
 const roles=sql("SELECT rolname FROM pg_roles WHERE rolname LIKE 'v2_%' AND rolname<>'v2_bootstrap'").split("\n");
 assert.ok(roles.length>=50&&roles.every(r=>/^v2_[a-z0-9_]+$/.test(r)));
 const id=docker(["run","--rm","--pull=never","--network","none","--memory=1g","--tmpfs","/var/lib/postgresql/data:rw,size=640m","--name","ppv2-accept-"+randomBytes(6).toString("hex"),"-e","POSTGRES_USER=v2_bootstrap","-e","POSTGRES_DB=poutine_v2","-e","POSTGRES_PASSWORD="+randomBytes(28).toString("hex"),"-d","postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37","-c","listen_addresses="]).toString().trim();
 assert.match(id,/^[a-f0-9]{64}$/);
 try{
  const cmd=(args,input,hidden)=>docker(["exec","-i","-u","postgres",id,...args],input,hidden).toString().trim();
  const q=text=>cmd(psql,text);
  cmd(["sh","-ec",'for i in $(seq 1 90); do if test -f "$PGDATA/postmaster.pid" && test "$(head -1 "$PGDATA/postmaster.pid")" = 1 && pg_isready -U v2_bootstrap; then exit 0; fi; sleep .5; done; exit 1']);
  q(roles.map(r=>"CREATE ROLE "+r+" NOLOGIN;").join("\n"));
  // Role OIDs are cluster-local. Translate only typed oid fields in the
  // isolated COPY stream to the corresponding inert role on this server.
  const roleQuery="SELECT json_object_agg(rolname,oid::text) FROM pg_roles WHERE rolname LIKE 'v2_%'";
  const source=JSON.parse(sql(roleQuery)), target=JSON.parse(q(roleQuery));
  const mapping=new Map(roles.map(r=>[source[r],target[r]]));
  const columns=JSON.parse(sql("SELECT json_object_agg(rel,cols) FROM (SELECT table_schema||'.'||table_name rel,json_agg(column_name) cols FROM information_schema.columns WHERE table_schema LIKE 'v2_%' AND data_type='oid' GROUP BY 1) s"));
  const dump=cmd(["pg_restore","--exit-on-error","-f","-"],raw,true);
  let indexes=[], translated=0;
  const script=dump.split("\n").map(line=>{
    const copy=line.match(/^COPY (v2_\w+\.\w+) \(([^)]+)\) FROM stdin;$/);
    if(copy){indexes=(columns[copy[1]]||[]).map(c=>copy[2].split(", ").indexOf(c)).filter(i=>i>=0);return line}
    if(line==="\\.")indexes=[];
    if(!indexes.length)return line;
    const fields=line.split("\t");
    for(const i of indexes)if(mapping.has(fields[i])){fields[i]=mapping.get(fields[i]);translated++}
    return fields.join("\t");
  }).join("\n");
  const restore=spawnSync("docker",["--context","desktop-linux","exec","-i","-u","postgres",id,...psql],{windowsHide:true,timeout:120000,maxBuffer:128<<20,input:script});
  if(restore.status!==0)throw Error("Restore: "+restore.stderr?.toString().split("\n").filter(l=>l.includes("ERROR:")).map(l=>l.slice(0,140)).join(" "));
  console.log("Translated cluster-local role references",translated);
  assert.equal(q(fingerprint),b.archive);
  console.log("Backup restored, prior work intact");
  if(standalone){
    const verify=`BEGIN READ ONLY;
      SELECT relforcerowsecurity FROM pg_class WHERE oid='v2_voice.callback_local_deferral_due'::regclass;
      SELECT count(*) FROM v2_sms.receipts WHERE thread_root IS NOT NULL;
      SELECT count(*) FROM v2_sms.conflicting_stops;
      SELECT has_function_privilege('v2_identity','v2_identity.remove_workspace(uuid,bytea,uuid,text)','EXECUTE');
      SET LOCAL ROLE v2_directory;
      SELECT count(*) FROM v2_directory.books;
      SET LOCAL ROLE v2_routing;
      SELECT count(*) FROM v2_routing.interactions WHERE work_kind='standard' AND voice_deadline IS NULL;
      SET LOCAL ROLE v2_sms;
      SELECT count(*) FROM v2_sms.receipts WHERE thread_root IS NOT NULL;
      ROLLBACK;`;
    const expected=sql(verify);
    assert.match(expected,/^t\n[1-9]\d*\n\d+\nt\n0\n0\n0$/);
    assert.equal(q(verify),expected);
    assert.equal(q(idleSQL),"0|0|0|4|0|0|0");
    assert.equal(sql(fingerprint),b.archive);
    console.log(JSON.stringify({archive:b.archive,catalog:sha(expected),dump:sha(raw),translated}));
    return;
  }
  assert.equal(q(wrap("ROLLBACK",smoke)),"t\nt\n0\n0\n0\n0\n0");
  assert.equal(q("SELECT to_regclass('v2_directory.books') IS NULL AND to_regrole('v2_directory') IS NULL"),"t");
  assert.equal(q(fingerprint),b.archive);
  assert.equal(q(wrap("COMMIT",smoke)),"t\nt\n0\n0\n0\n0\n0");
  const [t,a,u]=Array.from({length:3},()=>require("node:crypto").randomUUID());
  assert.equal(q(`BEGIN;SET LOCAL app.current_tenant='${t}';
    INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES('${t}','rehearse358','Test','x');
    INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
    VALUES ('${t}','${a}','admin@test.invalid','Admin','admin','x','x'),('${t}','${u}','agent@test.invalid','Agent','agent','x','x');
    INSERT INTO v2_identity.sessions(tenant_id,token_hash,user_id,expires_at) VALUES('${t}','hash','${a}',now()+interval '1 hour');
    SET LOCAL ROLE v2_identity;
    SELECT v2_identity.remove_workspace('${t}','hash','${u}','agent');
    SET LOCAL ROLE v2_operator;
    SELECT * FROM v2_identity.lifecycle_step('${t}',1,'suspend');
    SELECT * FROM v2_identity.lifecycle_step('${t}',2,'purge_sessions');
    SELECT * FROM v2_identity.lifecycle_step('${t}',3,'reactivate');
    ROLLBACK;`),"t\n2|0\n3|1\n4|0");
  assert.equal(q(fingerprint),b.archive);
  assert.equal(q(idleSQL),"0|0|0|4|0|0|0");
  console.log("Rollback and reapply passed",sha(migration()));
 }finally{docker(["rm","-f",id])}
 fs.writeFileSync(dir+"/rehearsed.json",JSON.stringify({backup:b.backup,migration:sha(migration())}));
}
function guard(){
 assert.equal(kube(["config","view","--minify","-o","jsonpath={.clusters[0].cluster.server}"]).toString(),"https://127.0.0.1:26472");
 assert.equal(get("namespace","projectpoutine-v2").metadata.labels["projectpoutine.version"],"v2");
 assert.equal(sql("SELECT system_identifier FROM pg_control_system()"),"7714077369538420775");
 assert.equal(docker(["context","inspect","desktop-linux","--format","{{.Endpoints.docker.Host}}"]).toString().trim(),"npipe:////./pipe/dockerDesktopLinuxEngine");
}
guard();
if(process.argv[2]==="backup")backup();
if(process.argv[2]==="rehearse")rehearse();
if(process.argv[2]==="standalone-rehearsal")rehearse(true);

function validate(){
 const b=baseline(),proof=JSON.parse(read("rehearsed.json"));
 assert.equal(proof.migration,sha(migration()));
 assert.equal(proof.backup,b.backup);
 assert.equal(sha(protect(read("before.dump.dpapi"),"Unprotect")),b.backup);
 assert.equal(sql(fingerprint),b.archive);
 assert.deepEqual(original(),b.templates);
 const before=structuredClone(b.inventory);
 if(retry){
   // Previous image verified after the failed startup and rollback.
   before.deployments.sha256="9e19a38a106b726af135939265bd6774b750de044ad2efc2b65832c5e1c712da";
   before.containers.sha256="e60b91276ed4c2a5393434869190cc9bacd22fb37cc6bfe0a1e7e2ea691c0c60";
   before.restarts=1;
 }
 assert.deepEqual(idle(),before);
 const images=docker(["exec",node,"/bin/ctr","--namespace","k8s.io","images","ls","--quiet"]).toString().split(/\r?\n/);
 for(const ref of [candidate,...Object.values(old).map(x=>repo+x[2])])assert.ok(images.includes(ref),"Missing local image "+ref);
}
function migrate(){
 validate();
 const expected=baseline().archive;
 const extra=`DO $verify$ BEGIN IF (SELECT count(*)::text||'|'||encode(sha256(convert_to(string_agg(to_jsonb(i)::text,',' ORDER BY tenant_id,id),'UTF8')),'hex') FROM v2_routing.interactions i WHERE state IN ('offered','active','wrap_up','connecting')) IS DISTINCT FROM '${expected}' THEN RAISE EXCEPTION 'prior work changed'; END IF; END $verify$;`;
 assert.equal(sql(wrap("COMMIT",extra+smoke)),"t\nt\n0\n0\n0\n0\n0");
 console.log("Applied rehearsed schema",sha(migration()));
 save("applied.json",JSON.stringify({migration:sha(migration()),at:new Date().toISOString()}));
}
function provision(){
 const b=baseline();
 assert.equal(JSON.parse(read("applied.json")).migration,sha(migration()));
 assert.equal(sql(fingerprint),b.archive);
 assert.deepEqual(original(),b.templates);
 assert.deepEqual(idle(),b.inventory);
 assert.equal(sql("SELECT rolcanlogin,rolsuper,rolbypassrls,rolinherit FROM pg_roles WHERE rolname='v2_directory'"),"f|f|f|f");
 const password=randomBytes(32).toString("hex");
 const dsn="postgres://v2_directory:"+password+"@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable";
 const s={apiVersion:"v1",kind:"Secret",metadata:{name:secret,namespace:"projectpoutine-v2",labels:{"projectpoutine.version":"v2"}},immutable:true,type:"Opaque",stringData:{dsn}};
 kube(["create","-f","-"],JSON.stringify(s),true);
 const created=get("secret",secret);
 assert.ok(Buffer.from(created.data.dsn,"base64").toString()===dsn);
 assert.equal(sql("SHOW password_encryption"),"scram-sha-256");
 sql("ALTER ROLE v2_directory LOGIN CONNECTION LIMIT 6 PASSWORD '"+password+"'",true);
 save("role.json",JSON.stringify({uid:created.metadata.uid}));
 console.log("Directory credential provisioned for tenant only");
}
function patch(d,values){
 const ops=["uid","resourceVersion"].map(key=>({op:"test",path:"/metadata/"+key,value:d.metadata[key]}));
 for(const [key,value] of Object.entries(values))ops.push({op:"replace",path:"/spec/"+key,value});
 kube(["patch","deployment",d.metadata.name,"--type=json","-p",JSON.stringify(ops)]);
}
function ready(name,image){
 kube(["rollout","status","deployment/"+name,"--timeout=95s"]);
 for(let i=0;i<35;i++){
   const pods=get("pods","-l","app.kubernetes.io/name="+name).items;
   if(pods.length===1){
     const pod=pods[0],state=pod.status.containerStatuses?.[0];
     if(!pod.metadata.deletionTimestamp&&state?.ready&&state.imageID===image&&state.restartCount===0&&pod.spec.nodeName===node){
       const rs=get("rs",pod.metadata.ownerReferences[0].name);
       assert.equal(rs.metadata.uid,pod.metadata.ownerReferences[0].uid);
       assert.ok(rs.metadata.ownerReferences.some(r=>r.uid===old[name][0]&&r.controller));
       console.log("Ready",name,pod.metadata.uid,image);
       return;
     }
   }
   sleep(800);
 }
 throw Error("Platform failed readiness "+name);
}
function live(){
 for(let attempt=0;attempt<3;attempt++){
  const p=spawnSync(process.execPath,["deploy/local/Check-InstalledFeatures.cjs"],{encoding:"utf8",windowsHide:true,timeout:80000});
  if(p.status===0){
   assert.equal(sql(fingerprint),baseline().archive);
   return JSON.parse(p.stdout);
  }
  console.error("Read-only HTTPS check failed",p.stdout?.slice(0,140),p.status);
  sleep(2500);
 }
 throw Error("No successful live probe");
}
function target(name){
 const next=structuredClone(baseline().templates[name].template),c=next.spec.containers[0];
 c.image=candidate;
 c.env.push({name:"V2_LIFECYCLE_ENABLED",value:"true"});
 if(name==="platform-tenant")c.env.push({name:"DIRECTORY_DB",valueFrom:{secretKeyRef:{name:secret,key:"dsn"}}});
 return next;
}
function revert(name){
 const d=deployment(name),prior=baseline().templates[name];
 assert.deepEqual(d.spec.template,target(name));
 assert.equal(sql("SELECT (SELECT count(*) FROM v2_voice.callback_requests WHERE booked_for IS NOT NULL),(SELECT count(*) FROM v2_sms.conflicting_stops),(SELECT count(*) FROM v2_sms.receipts WHERE thread_root IS NOT NULL)"),"0|0|0");
 assert.equal(sql(idleSQL),"0|0|0|4|0|0|0");
 patch(d,{strategy:{type:"Recreate"},template:prior.template});
 ready(name,repo+old[name][2]);
 patch(deployment(name),{strategy:prior.strategy});
}
function roll(){
 const b=baseline();
 assert.equal(JSON.parse(read("role.json")).uid,get("secret",secret).metadata.uid);
 validate();
 const pre=live();
 save(retry?"rollback-probes-2.json":"legacy-probes.json",JSON.stringify(pre));
 const changed=[];
 try{
  for(const name of ["platform-tenant","platform-system"]){
   const d=deployment(name);
   assert.equal(d.metadata.generation,old[name][1]);
   assert.deepEqual(d.spec.template,b.templates[name].template);
   assert.equal(sql(idleSQL),"0|0|0|4|0|0|0");
   patch(d,{strategy:{type:"Recreate"},template:target(name)});
   changed.push(name);
   ready(name,candidate);
   const current=deployment(name);
   assert.deepEqual(current.spec.template,target(name));
   patch(current,{strategy:b.templates[name].strategy});
   const check=live();
   assert.ok(check.deployments[name].runningImages.includes(candidate));
   const paths=name==="platform-system"?["POST /api/system/tenants/probe/lifecycle"]:["POST /api/admin/workspaces/probe/remove","POST /api/directory/rows","POST /api/directory/contacts","POST /api/agent/position","POST /api/reporting/exports"];
   for(const path of paths)assert.equal(check.deployments[name].anonymous[path],401,path);
   save(name+"-release.json",JSON.stringify(check));
  }
  const after=idle();
  for(const key of ["statefulSets","readyPods","claims","voice","otherContainers"])assert.deepEqual(after[key],b.inventory[key]);
  save("rolled.json",JSON.stringify(after));
 }catch(e){
  for(const name of changed.reverse())revert(name);
  throw e;
 }
}
if(process.argv[2]==="validate")validate();
if(process.argv[2]==="verify"){
 const host=idle();
 assert.deepEqual(host,JSON.parse(read("rolled.json")));
 for(const name of Object.keys(old)){
  ready(name,candidate);
  const d=deployment(name);
  assert.deepEqual(d.spec.template,target(name));
  assert.deepEqual(d.spec.strategy,baseline().templates[name].strategy);
 }
 const endpoints=live();
 const journals=fs.readdirSync("bin").filter(n=>/^acceptance-tenant(-\d+)?\.json$/.test(n));
 assert.ok(journals.includes("acceptance-tenant.json"));
 const ids=new Set();
 for(const file of journals){
  const {state,id,slug}=JSON.parse(fs.readFileSync("bin/"+file));
  assert.equal(state,"disabled");
  assert.match(id,/^[a-f0-9-]{36}$/);
  assert.match(slug,/^qa-[a-f0-9]{20}$/);
  assert.equal(sql(`SELECT count(*) FROM v2_identity.tenants t WHERE id='${id}' AND slug='${slug}' AND NOT active AND NOT EXISTS (SELECT FROM v2_identity.sessions WHERE tenant_id=t.id)`),"1");
  ids.add(id);
 }
 const counts=sql(idleSQL);
 assert.equal(counts,"0|0|0|4|0|0|0");
 const result={at:new Date(),host,endpoints,counts,disabledTenantsWithoutSessions:ids.size,archive:baseline().archive};
 fs.writeFileSync(dir+"/verified.json",JSON.stringify(result,null,2)+"\n");
 console.log("Verified",ids.size,"suspended fixtures, unchanged host and archive",counts);
}
if(process.argv[2]==="migrate")migrate();
if(process.argv[2]==="provision")provision();
if(process.argv[2]==="roll"||retry)roll();
if(process.argv[2]==="rollback"){
 for(const name of ["platform-system","platform-tenant"])if(deployment(name).spec.template.spec.containers[0].image===candidate)revert(name);
}
