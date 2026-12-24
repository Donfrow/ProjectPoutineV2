"use strict";
// Rehearse an unbound bootstrap against a catalog clone. No live apply mode.
const assert=require("node:assert/strict"),fs=require("node:fs"),path=require("node:path");
const {randomBytes,randomUUID,X509Certificate}=require("node:crypto");
const {spawnSync}=require("node:child_process");
const S=require("./Release-State.cjs"),C=require("./Release-CallbackC1.cjs");
const P=require("./CallbackC7Profile.cjs");
const root=path.resolve(__dirname,"../..");
const image="postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94";
const host="postgres.projectpoutine-v2.svc.cluster.local";
const env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!/^(DOCKER_|NODE_|LD_|DYLD_|PG)/i.test(k)));
const build={CGO_ENABLED:"0",GOCACHE:path.join(S.cache,"go-cache"),GOMODCACHE:path.join(S.cache,"go-module-cache"),GOPROXY:"off",GOSUMDB:"off",GOWORK:"off",GOTOOLCHAIN:"local",GOENV:"off",GOFLAGS:""};
let phase="arguments";
function run(cmd,args,input,extra={}){
 const p=spawnSync(cmd,args,{input,env:{...env,...extra},encoding:"utf8",timeout:150000,windowsHide:true,cwd:root,maxBuffer:32<<20});
 if(p.status!==0){
  const detail=(p.stdout+"\n"+p.stderr).split(/\r?\n/).filter(l=>/callback_(due_scan|booking_wake|alert_batch)_failed|callbackc7.*\.go:\d+:|^ERROR:|^--- FAIL:/.test(l)&&!/:\/\/|PASSWORD|PRIVATE KEY/i.test(l)).map(l=>l.replace(/[a-f0-9]{24,}/ig,"[redacted]").slice(0,140)).slice(-6);
  throw Error("C7 subprocess refused "+JSON.stringify(detail));
 }
 return p.stdout.trim();
}
const docker=(args,input)=>run("docker",["--context","desktop-linux",...args],input);
const digest=x=>S.hash(JSON.stringify(x));
function baseline(){
 S.guard();
 const {next,t,v}=C.templates(),a=C.current();
 for(const [d,target,uid,hash] of [[t,next.tt,a.pod,a.templateHash],[v,next.vt,a.voice.pod,a.voice.templateHash]]){
  assert.equal(digest(d.spec.template),hash);
  assert.equal(digest(target),hash);
  assert.equal(d.status.readyReplicas,1);
  assert.equal(d.status.observedGeneration,d.metadata.generation);
  const pods=JSON.parse(S.k(["get","pods","-l","app.kubernetes.io/name="+d.metadata.name,"-o","json"])).items;
  assert.equal(pods.length,1);assert.equal(pods[0].metadata.uid,uid);
  assert.ok(pods[0].status.containerStatuses.every(c=>c.ready));
 }
 const top=require("./FreeSwitchTopology.cjs"),get=(...args)=>JSON.parse(S.k(["get",...args,"-o","json"]));
 top.requireSystem(get("deployment","platform-system"),get("pods","-l","app.kubernetes.io/name=platform-system").items,get("rs",top.currentSystem.rs));
 P.neutral(t.spec.template);
 const roleNames=Object.values(P.roles).map(r=>"'"+r+"'").join(",");
 assert.equal(S.sql(`SELECT (SELECT count(*) FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL),
   (SELECT count(*) FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected')),
   (SELECT count(*) FROM v2_voice.calls WHERE state<>'closed'),
   (SELECT count(*) FROM pg_authid WHERE rolname IN (${roleNames}) AND rolpassword IS NULL AND
     NOT (rolsuper OR rolcanlogin OR rolinherit OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls))`),"0|0|0|5");
 assert.equal(S.sql("SELECT (SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained),(SELECT count(*) FROM v2_voice.callback_enrollment_qa_authority WHERE enabled),(SELECT count(*) FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>now())"),"0|0|0");
 return t;
}
function issue(){
 const [ca,leaf]=S.k(["get","secret","voice-ingress-server","-o","jsonpath={.data.ca\\.crt}|{.data.tls\\.crt}"]).split("|");
 const pin=S.hash(new X509Certificate(Buffer.from(leaf,"base64")).raw);
 const generate=(...args)=>JSON.parse(run("go",["run","-mod=readonly","-buildvcs=false","./cmd/callbackstationpki",...args],JSON.stringify({ca,leaf}),build));
 return {launcher:generate(),workers:generate("workers"),pin};
}
function test(id,bin,d,keys){
 const sql=q=>docker(["exec","-i",id,"psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],q);
 phase="schema clone";
 const release=require("./CallbackC7Database.cjs").clone(sql);
 phase="profile rendering";
 const p=P.profile(d.spec.template,keys.launcher,keys.workers,release,keys.pin);
 const secret={};
 const opened=[];
 for(const [key,role] of Object.entries({...P.roles,C7_ROUTING_DB:"v2_routing"})){
   const password=randomBytes(32).toString("hex");
   secret[key]="postgres://"+role+":"+password+"@"+host+":5432/poutine_v2?sslmode=disable";
   if(["C7_ROUTING_DB","V2_CALLBACK_ENROLLMENT_DB","V2_CALLBACK_BROWSER_BINDING_DB"].includes(key)){
     opened.push(role);
     sql("SET password_encryption='scram-sha-256';ALTER ROLE "+role+" LOGIN PASSWORD '"+password+"';");
   }
 }
 phase="server dry run";
 const candidate=S.patch(d,{template:p.template},true);
 assert.deepEqual(candidate.spec.template,p.template);
 const container=candidate.spec.template.spec.containers[0];
 const settings={C7_ROUTING_DB:secret.C7_ROUTING_DB};
 for(const e of container.env.filter(e=>/^(V2_CALLBACK_|VOICE_CALLBACK_)/.test(e.name))){
   assert.ok(!Object.hasOwn(settings,e.name));
   if(Object.hasOwn(P.roles,e.name)){
     assert.deepEqual(e.valueFrom,{secretKeyRef:{name:p.name,key:e.name}});
     settings[e.name]=secret[e.name];
   }else settings[e.name]=e.value;
 }
 assert.equal(settings.V2_CALLBACK_ALERTS,"true");
 const mount=container.volumeMounts.find(m=>m.name===p.name);
 assert.ok(mount.readOnly&&Object.keys(p.files).every(file=>path.posix.dirname(file)===mount.mountPath));
 assert.equal(candidate.spec.template.spec.volumes.find(v=>v.name===p.name).configMap.name,p.name);
 phase="isolated platform startup";
 docker(["cp",bin,id+":/opt/c7"]);
 docker(["exec",id,"chmod","0555","/opt/c7"]);
 const log=docker(["exec","-i","-e","C7_TEST=1",id,"/opt/c7","-test.v","-test.timeout=90s","-test.run=^TestCallbackC7Bootstrap$"],JSON.stringify({env:settings,files:p.files}));
 assert.match(log,/^--- PASS: TestCallbackC7Bootstrap /m);
 assert.doesNotMatch(log,/--- SKIP:|--- FAIL:/);
 assert.match(log,/completed one position alert and preserved its receipt on replay/);
 phase="revoke disposable roles";
 sql(opened.map(r=>"ALTER ROLE "+r+" NOLOGIN PASSWORD NULL;").join("\n"));
 assert.equal(sql("SELECT count(*) FROM pg_roles WHERE rolcanlogin AND rolname IN ("+[...Object.values(P.roles),"v2_routing"].map(n=>"'"+n+"'").join(",")+")"),"0");
 return {overlay:digest(candidate.spec.template),checks:[...log.matchAll(/--- PASS: (TestCallbackC7Bootstrap[^\s]*) /g)].map(m=>m[1]),sealed:true};
}
function main(){
 assert.equal(process.argv.length,2);
 phase="C1 and System preflight";
 const d=baseline();
 const name="ppv2-c7-"+randomUUID(),bin=path.join(root,".cache",name+".test");
 let result,binary;
 try{
  phase="build";run("go",["test","-c","-trimpath","-mod=readonly","-buildvcs=false","-tags=callbackstationqa","-o",bin,"./cmd/platform"],undefined,{...build,GOOS:"linux",GOARCH:"amd64"});
  binary=S.hash(fs.readFileSync(bin));
  phase="fresh station PKI";
  const keys=issue();
  phase="isolated PostgreSQL";
  const id=docker(["run","--pull=never","--rm","-d","--name",name,"--network=none","--add-host",host+":127.0.0.1","--memory=1g","--tmpfs","/var/lib/postgresql/data:rw,size=512m","--tmpfs","/callback-station-profile-tls:rw,noexec,size=1m,mode=0700","-e","POSTGRES_DB=poutine_v2","-e","POSTGRES_USER=v2_bootstrap","-e","POSTGRES_PASSWORD="+randomBytes(32).toString("hex"),image,"-c","listen_addresses=127.0.0.1"]);
  assert.match(id,/^[a-f0-9]{64}$/);
  try{
   const info=JSON.parse(docker(["inspect",id]))[0];
   assert.equal(info.HostConfig.NetworkMode,"none");
   assert.ok(!info.HostConfig.Binds?.length&&!Object.keys(info.HostConfig.PortBindings||{}).length&&info.Mounts.every(m=>m.Type==="tmpfs"));
   docker(["exec",id,"sh","-ec",'for i in $(seq 1 60);do if pg_isready -q -h 127.0.0.1 -U v2_bootstrap -d poutine_v2;then exit 0;fi;sleep 0.5;done;exit 1']);
   result=test(id,bin,d,keys);
  }finally{docker(["rm","-f",id])}
  assert.equal(docker(["ps","-a","--filter","id="+id,"-q"]),"");
 }finally{if(fs.existsSync(bin))fs.unlinkSync(bin)}
 phase="postflight";
 const after=baseline();
 assert.equal(after.metadata.generation,d.metadata.generation);
 assert.equal(digest(after.spec.template),digest(d.spec.template));
 const report={at:new Date(),scope:"Unbound server dry run and isolated local-profile startup",image,binary,template:digest(d.spec.template),...result,cleaned:true,installedChange:false};
 fs.writeFileSync(path.join(S.cache,"callback-c1","c7-"+name+".json"),JSON.stringify(report,null,2)+"\n",{flag:"wx"});
 console.log(JSON.stringify(report));
}
module.exports={baseline,issue};
if(require.main===module)try{main()}catch(e){
 console.error("C7 failed during",phase,e.message.startsWith("C7 subprocess refused")?e.message:"",e.stack?.match(/CallbackC7\w*\.cjs:\d+/g));process.exitCode=1;
}

