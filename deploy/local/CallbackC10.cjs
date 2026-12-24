"use strict";
// New network-disabled PostgreSQL, schema only and public release markers.
// Each test process exits before the next phase reads the same committed data.
const assert=require("node:assert/strict"),path=require("node:path"),fs=require("node:fs");
const {spawnSync}=require("node:child_process"),{randomUUID,randomBytes}=require("node:crypto");
const S=require("./Release-State.cjs");
const image="postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94";
const name="ppv2-c10-"+randomUUID(),bin=path.resolve(".cache",name+".test");
const env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!/^(DOCKER_|NODE_|LD_|DYLD_|PG)/i.test(k)));
function run(cmd,args,input,settings={}){
 const r=spawnSync(cmd,args,{encoding:"utf8",input,env:{...env,...settings},windowsHide:true,timeout:150000,maxBuffer:32<<20});
 if(r.status!==0){
 const lines=(r.stdout+"\n"+r.stderr).split(/\r?\n/).filter(l=>/\.go:\d+:|^ERROR:|^--- FAIL:/.test(l)&&!/:\/\/|PASSWORD/i.test(l));
 console.error(lines.slice(-4).map(l=>l.replace(/[a-f0-9]{24,}/gi,"[redacted]").slice(0,360)));
 throw Error("C10 subprocess failed");
 }
 return r.stdout.trim();
}
const docker=(args,input)=>run("docker",["--context","desktop-linux",...args],input);
function test(id){
 const sql=q=>docker(["exec","-i",id,"psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-p","29348","-v","ON_ERROR_STOP=1"],q);
 const clone=sql("SELECT system_identifier FROM pg_control_system()");
 assert.match(clone,/^\d+$/);assert.notEqual(clone,"7714077369538420775");
 // Preserve catalog ownership, with no source logins, role memberships or customer rows.
 const names=S.sql("SELECT rolname FROM pg_roles WHERE rolname ~ '^v2_[a-z0-9_]+$' AND rolname<>'v2_bootstrap' ORDER BY rolname").split(/\r?\n/);
 sql(names.map(n=>{assert.match(n,/^v2_[a-z0-9_]{1,60}$/);return "CREATE ROLE "+n+" NOLOGIN NOINHERIT;"}).join("\n"));
 const dump=S.k(["exec","postgres-0","--","pg_dump","--schema-only","--no-comments","--no-subscriptions","--no-publications",
   "--no-password","--lock-wait-timeout=2s","-U","v2_bootstrap","-d","poutine_v2"]);
 assert.ok(dump.includes("CREATE SCHEMA v2_voice;")&&!/^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE |CREATE USER MAPPING |\\(?!restrict |unrestrict ))/m.test(dump));
 sql(dump);
 for(const [table,columns] of [["v2_voice.callback_sealed_physical_install","wrapper_sha256,inputs_sha256,catalog_sha256"],
   ["v2_routing.callback_delivery_compatibility_install","wrapper_sha256,checks_sha256,guard_sha256"]]){
   const hashes=S.sql("SELECT "+columns+" FROM "+table+" WHERE version=1").split("|");
   assert.equal(hashes.length,3);assert.ok(hashes.every(x=>/^[a-f0-9]{64}$/.test(x)));
   sql("INSERT INTO "+table+"(version,"+columns+") VALUES (1,'"+hashes.join("','")+"');");
 }
 const read=file=>fs.readFileSync("internal/"+file+".sql","utf8");
 for(const module of ["deferral","physical_no_answer_receipts","physical_no_answer_apply","no_answer_custody"]){
  sql("BEGIN;\n"+read("voice/callback_local_"+module)+"\nCOMMIT;");
 }
 sql("ALTER ROLE v2_callback_lifecycle_reader LOGIN; BEGIN;\n"+read("history/callback_local_lifecycle")+"\n"+read("history/callback_local_physical")+"\nCOMMIT;");
 const settings={V2_NO_ANSWER_MTLS_SEED:"/tmp/seed.sql",V2_NO_ANSWER_MTLS_CLONE_ID:clone};
 for(const [key,role] of Object.entries({
   V2_NO_ANSWER_MTLS_STATION_PASSWORD:"v2_callback_no_answer_station_report",
   V2_NO_ANSWER_MTLS_RECIPIENT_PASSWORD:"v2_callback_no_answer_recipient_report",
   V2_NO_ANSWER_MTLS_APPLY_PASSWORD:"v2_callback_no_answer_apply",
   V2_CALL_LATER_CHROME_ROUTING_PASSWORD:"v2_routing"})){
   const password=randomBytes(32).toString("hex");
   sql("ALTER ROLE "+role+" LOGIN PASSWORD '"+password+"';");settings[key]=password;
 }
 for(const role of ["v2_event_relay","v2_event_projector","v2_callback_deferral_scan_runtime","v2_callback_deferral_mutate_runtime"])sql("ALTER ROLE "+role+" LOGIN;");
 docker(["cp",bin,id+":/tmp/c10"]);
 docker(["cp","deploy/voice/callback332/Seed-DisposableNoAnswerMTLS.sql",id+":/tmp/seed.sql"]);
 docker(["exec",id,"chmod","755","/tmp/c10"]);
 const phase=(test,p,ack="")=>{
  console.log("C10",p);
  const vars=Object.entries({...settings,C10_PHASE:p,C10_ACK:ack}).flatMap(([k,v])=>["-e",k+"="+v]);
  const log=docker(["exec","-u","postgres",...vars,id,"sh","-ec",'export V2_CALL_LATER_CHROME_BOOTSTRAP_DSN="postgres://v2_bootstrap:$POSTGRES_PASSWORD@127.0.0.1:29348/poutine_v2?sslmode=disable";exec /tmp/c10 -test.v -test.timeout=105s -test.run="^$1$"',"c10",test]);
  assert.match(log,/^PASS$/m);assert.ok(log.includes("--- PASS: "+test+" (")&&!log.includes("SKIP"));
  return log;
 };
 phase("TestInstalledNoAnswerDisposableMTLS","no-answer");
 sql("UPDATE v2_identity.tenants SET slug='hqa-'||id::text WHERE slug='physical-no-answer-d';");
 const recovery="TestCallbackC10HistoryRecovery";
 const ack=phase(recovery,"loss").match(/C10_ACK ([a-f0-9]{64})/)[1];
 const lineage=phase(recovery,"recover",ack).match(/C10_LINEAGE ([a-f0-9]{64})/)[1];
 return {lineage,event:ack,syntheticPrebridge:true,witnessReceipts:2,customerAttempt:1,historyAckLost:true,replayedAfterProcessExit:true,originalRank:true,capacityReleased:true,supervisorRevoked:true,roles:["reporting","supervisor"],counts:{distinctSources:1,deferred:1,resumed:1,waiting:1,verifiedPickups:0,verifiedCompletions:0}};
}
function main(){
 assert.equal(process.argv.length,2);
 S.guard();
 let result,binary;
 try{
  run("go",["test","-c","-trimpath","-mod=readonly","-buildvcs=false","-tags=callbackstationqa","-o",bin,"./cmd/platform"],undefined,{GOOS:"linux",GOARCH:"amd64",CGO_ENABLED:"0",GOCACHE:path.join(S.cache,"go-cache"),GOMODCACHE:path.join(S.cache,"go-module-cache"),GOPROXY:"off",GOSUMDB:"off",GOWORK:"off",GOTOOLCHAIN:"local",GOENV:"off",GOFLAGS:""});
  binary=S.hash(fs.readFileSync(bin));
  const id=docker(["run","--pull=never","--rm","-d","--name",name,"--network=none","--memory=1g","--tmpfs","/var/lib/postgresql/data:rw,size=512m","-e","POSTGRES_DB=poutine_v2","-e","POSTGRES_USER=v2_bootstrap","-e","POSTGRES_PASSWORD="+randomBytes(32).toString("hex"),image,"-c","listen_addresses=127.0.0.1","-c","port=29348"]);
  assert.match(id,/^[a-f0-9]{64}$/);
  try{
   const info=JSON.parse(docker(["inspect",id]))[0];
   assert.equal(info.HostConfig.NetworkMode,"none");
   assert.ok(!info.HostConfig.Binds?.length&&!Object.keys(info.HostConfig.PortBindings||{}).length&&info.Mounts.every(m=>m.Type==="tmpfs"));
   docker(["exec",id,"sh","-ec",'for i in $(seq 1 60);do if pg_isready -q -h 127.0.0.1 -p 29348 -U v2_bootstrap -d poutine_v2;then exit 0;fi;sleep 0.5;done;exit 1']);
   result=test(id);
  }finally{docker(["rm","-f",id])}
 }finally{if(fs.existsSync(bin))fs.unlinkSync(bin)}
 const report={at:new Date(),image,binary,...result,cleaned:true};
 const out=path.join(S.cache,"callback-c1","c10-"+name+".json");
 fs.writeFileSync(out,JSON.stringify(report,null,2)+"\n",{flag:"wx"});
 console.log(path.basename(out));
}
try{main()}catch(e){console.error("C10 stopped",e.stack?.match(/CallbackC10.*?cjs:\d+/g));process.exitCode=1}
