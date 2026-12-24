"use strict";
// Temporary database schema only. The pinned test broker shares the clone's
// loopback interface and has no external route. No customer data is copied.
const fs=require("node:fs"),path=require("node:path"),A=require("node:assert/strict");
const {execFileSync}=require("node:child_process"),{randomUUID}=require("node:crypto");
process.chdir(path.resolve(__dirname,"../.."));
require("./Release-State.cjs").guard();
const docker=(args,input)=>execFileSync("docker",["--context","desktop-linux",...args],{input,encoding:"utf8",windowsHide:true,timeout:70000,maxBuffer:16<<20,stdio:["pipe","pipe","inherit"]}).trim();
const image="postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94";
const nats="nats@sha256:ad7a43eb7e3337c3c38ce5d784d1461791f95f730f252d2b25eee699752a0ca3";
fs.mkdirSync(".cache",{recursive:true});
const dir=fs.mkdtempSync(path.resolve(".cache/callback-history-")),files=["events","platform"];
let pg,broker;
try{
 for(const pkg of files)execFileSync("go",["test","-c","-o",path.join(dir,pkg),"./cmd/"+pkg],{
 windowsHide:true,stdio:"inherit",env:{...process.env,GOOS:"linux",GOARCH:"amd64",CGO_ENABLED:"0",GOCACHE:path.resolve("bin/projectpoutine-v2/go-cache"),
 GOMODCACHE:path.resolve("bin/projectpoutine-v2/go-module-cache"),GOPROXY:"off",GOWORK:"off"}});
 pg=docker(["run","-d","--rm","--pull=never","--network=none","--tmpfs","/var/lib/postgresql/data:rw,size=512m","-e","POSTGRES_DB=poutine_v2","-e","POSTGRES_USER=v2_bootstrap","-e","POSTGRES_PASSWORD="+randomUUID(),image,"-c","listen_addresses="]);
 A.match(pg,/^[a-f0-9]{64}$/);
 docker(["exec",pg,"sh","-ec",'until test -f /var/lib/postgresql/data/postmaster.pid && test "$(head -1 /var/lib/postgresql/data/postmaster.pid)" = 1 && pg_isready -q -U v2_bootstrap;do sleep .25;done']);
 const sql=q=>docker(["exec","-i",pg,"psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],"SET client_min_messages=warning;"+q);
 require("./CallbackC7Database.cjs").clone(sql);
 const [t,other,q,i,h,agent,nonce,f,b,o,call]=Array.from({length:11},()=>randomUUID());
 const roles=["v2_routing","v2_identity","v2_ops_supervisor","v2_event_relay","v2_event_projector"];
 const seed=(tenant,letter,user,role)=>{
 const key="sha256('"+tenant+"."+letter.repeat(43)+"'::bytea)";
 return `INSERT INTO v2_identity.users VALUES('${tenant}','${user}','${letter}','${letter}','${role}',${key},${key},true);
 INSERT INTO v2_identity.sessions VALUES('${tenant}',${key},'${user}',now()+interval '10 minutes');`;
 };
 sql(`CREATE TABLE public.history_clone AS SELECT '${nonce}'::text nonce;
 GRANT SELECT ON public.history_clone TO ${roles.join(",")};
 ${roles.map(r=>"ALTER ROLE "+r+" LOGIN;").join("\n")}
 INSERT INTO v2_identity.tenants VALUES('${t}','one','one',sha256('one'::bytea),true),('${other}','two','two',sha256('two'::bytea),true);
 ${seed(t,"a",agent,"agent")}${seed(t,"b",h,"supervisor")}${seed(other,"b",h,"supervisor")}${seed(t,"c",randomUUID(),"supervisor")}
 INSERT INTO v2_routing.queues VALUES('${t}','${q}','q'),('${other}','${q}','q');
 INSERT INTO v2_operations.supervisor_queues VALUES('${t}','${h}','${q}'),('${other}','${h}','${q}');
 BEGIN;
 INSERT INTO v2_voice.bindings(tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations)
 VALUES('${t}','${q}','${b}',true,true,true,true,true);
 INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at) VALUES('${t}','${b}','${q}','${o}',now());
 INSERT INTO v2_voice.calls(tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
 VALUES('${t}','${b}','${q}','${call}','${o}','parked',now()+interval '1 minute',gen_random_uuid(),gen_random_uuid());
 INSERT INTO v2_routing.interactions(tenant_id,id,queue_id,external_id,subject,state,enqueued_at,voice_deadline)
 VALUES('${t}','${f}','${q}','voice:${call}','Local voice call','callback_converted',now(),now()+interval '1 minute');
 INSERT INTO v2_routing.interactions(tenant_id,id,queue_id,external_id,subject,state,enqueued_at,revision,work_kind,callback_source_id)
 VALUES('${t}','${i}','${q}','callback:${randomUUID()}','Local queue callback','callback_waiting',now(),6,'callback','${f}');
 SET LOCAL app.current_tenant='${t}';
 SET LOCAL ROLE v2_callback_deferral_source_definer;
 INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,occurred_at,agent_id) VALUES
 ('${t}','${i}',3,'interaction.callback_deferred',now(),'${h}'),
 ('${t}','${i}',5,'interaction.callback_platform_fault_deferred',now(),'${h}'),
 ('${t}','${i}',6,'interaction.callback_cancelled',now(),'${h}');
 SET LOCAL ROLE v2_callback_deferral_mutate_definer;
 INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,occurred_at)
 VALUES('${t}','${i}',4,'interaction.callback_resumed',now());
 RESET ROLE;
 INSERT INTO v2_routing.callback_pauses(tenant_id,interaction_id,queue_id,revision,reason_kind,reason_label,note,deferred_at,due_at)
 VALUES('${t}','${i}','${q}',3,'free_text','sensitive label','sensitive note',now(),now()+interval '7 minutes');
 COMMIT;`);
 for(const pkg of files){
 docker(["cp",path.join(dir,pkg),pg+":/tmp/"+pkg]);docker(["exec",pg,"chmod","0555","/tmp/"+pkg]);
 }
 const eid=sql("SELECT id FROM v2_routing.outbox WHERE revision=3");
 const run=(pkg,allow=false)=>console.log(docker(["exec","-u","postgres","-e","CALLBACK_HISTORY_CLONE="+nonce,"-e","CALLBACK_HISTORY_TENANT="+t,
 "-e","CALLBACK_HISTORY_OTHER="+other,"-e","CALLBACK_HISTORY_ID="+eid,"-e","CALLBACK_HISTORY_ALLOWED="+Number(allow),pg,"/tmp/"+pkg,"-test.run=^TestCallbackHistory(Replay|HTTPS)$","-test.v","-test.timeout=55s"]));
 run("platform");
 broker=docker(["run","-d","--rm","--pull=never","--network=container:"+pg,"--user=65532:65532","--cap-drop=ALL","--read-only","--tmpfs","/tmp:rw,size=96m,mode=1777",nats,"-js","-sd","/tmp/history","-a","127.0.0.1"]);
 A.match(broker,/^[a-f0-9]{64}$/);
 run("events");
 A.equal(sql("SELECT (SELECT count(*) FROM v2_history.delivery),(SELECT count(*) FROM v2_history.events),(SELECT count(*) FROM v2_history.quarantine)"),"4|4|0");
 run("platform",true);
 sql("DELETE FROM v2_operations.supervisor_queues WHERE tenant_id='"+t+"'");
 run("platform");
 console.log("PASS JetStream lost publish acknowledgement, redelivery after commit, supervisor scope and revocation");
}finally{
 for(const id of [broker,pg])if(id&&/^[a-f0-9]{64}$/.test(id))docker(["rm","-f",id]);
 for(const file of files)fs.rmSync(path.join(dir,file),{force:true});
 fs.rmdirSync(dir);
}

