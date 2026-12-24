"use strict";
// Uses installed schema only in a disposable PostgreSQL container.
// Native witnesses are synthetic here. No SIP command is issued.
const path=require("node:path");
process.chdir(path.resolve(__dirname,"../.."));
const {randomBytes,randomUUID}=require("crypto"),A=require("assert/strict"),fs=require("fs");
const docker=(args,input)=>{
 const p=require("node:child_process").spawnSync("docker",["--context","desktop-linux",...args],
   {input,encoding:"utf8",timeout:30000,windowsHide:true});
 if(p.status!==0)throw Error("C27 isolated PostgreSQL: "+p.stderr.split("ERROR:").pop().slice(0,640));
 return p.stdout.trim();
};
const image="postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94";
require("./Release-State.cjs").guard();
const id=docker(["run","--pull=never","--network=none","--rm","-d","--tmpfs","/var/lib/postgresql/data:rw,size=512m","-e","POSTGRES_DB=poutine_v2","-e","POSTGRES_USER=v2_bootstrap","-e","POSTGRES_PASSWORD="+randomBytes(32).toString("hex"),image]);
A.match(id,/^[a-f0-9]{64}$/);
try{
 docker(["exec",id,"sh","-ec",'for i in $(seq 1 45);do pg_isready -U v2_bootstrap -d poutine_v2 -h 127.0.0.1 >/dev/null && exit 0;sleep 0.5;done;exit 1']);
 const sql=(q,u="v2_bootstrap")=>docker(["exec","-i",id,"psql","-XqAtw","-U",u,"-d","poutine_v2","-v","ON_ERROR_STOP=1"],"SET client_min_messages=warning;"+q);
 const read=f=>fs.readFileSync("internal/"+f+".sql","utf8");
 require("./CallbackC7Database.cjs").clone(sql);
 const subject="'"+randomUUID()+"'";
 const [t,s,q,r,b,h,o,boot,core,wf]=Array.from({length:10},()=>"'"+randomUUID()+"'");
 const worker="v2_callback_service_worker",receiver="v2_callback_service_receiver";
 const target="'sip:1234@10.10.0.10:5060'",dh="sha256('h'::bytea)";
 const test=(expr,u,want="t")=>{let result=sql("SELECT "+expr+";",u);console.log(expr.split("(")[0],result);A.equal(result,want)};
 sql(`
 INSERT INTO v2_identity.tenants VALUES(${t},'tenant','tenant',${dh},true);
 INSERT INTO v2_identity.users VALUES(${t},${h},'x','x','agent',${dh},${dh},true);
 INSERT INTO v2_identity.sessions VALUES(${t},${dh},${h},now()+interval '10 minutes');
 INSERT INTO v2_routing.queues VALUES(${t},${q},'q');
 INSERT INTO v2_routing.queue_members VALUES(${t},${q},${h});
 INSERT INTO v2_routing.agent_state(tenant_id,agent_id,available) VALUES(${t},${h},true);
 INSERT INTO v2_voice.bindings(tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations) VALUES(${t},${q},${b},true,true,true,true,true);
 INSERT INTO v2_voice.callback_local_deferral_policy(tenant_id,queue_id,binding,customer_minutes,max_customer_attempts,platform_minutes,max_platform_faults) VALUES(${t},${q},${b},1,2,1,2);
 INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at) VALUES(${t},${b},${q},${o},clock_timestamp());
 INSERT INTO v2_voice.callback_station_runtimes(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id) VALUES(${t},${r},${b},${q},${boot},${core},${o});`);
 const [r2,o2,c2,b2]=Array.from({length:4},()=>"'"+randomUUID()+"'");
 const C=require("./CallbackCredentials.cjs"),unquote=x=>x.slice(1,-1);
 const profile={tenant:unquote(t),station:unquote(s),target:unquote(target),runtime:unquote(r2),adapterBoot:unquote(b2)};
 const make=p=>{
   const x=C.prepare(p,"test-root",{ca:"test-voice-root",pin:"a".repeat(64),address:"10.0.0.1:9443"});
   x.receipt.uids=x.objects.map(()=>randomUUID());
   return x;
 };

 const old={...profile,runtime:unquote(r),adapterBoot:unquote(boot)};
 const prior=make(old);
 sql("BEGIN;"+C.sql(prior.receipt,prior.verifiers)+"COMMIT;");
 test(`v2_voice.callback_service_enroll(${t},${s},${b},${q},${r},'sip:9876@10.10.0.10:5060',now()+interval '15 minutes')`);
 sql(`INSERT INTO v2_voice.callback_return_routes(tenant_id,binding,queue_id,identity_id,target)
 VALUES(${t},${b},${q},${subject},${target});`);
 test(`v2_voice.callback_service_recipient(${t},${b},${q})`,undefined,"f");
 sql(`BEGIN; INSERT INTO v2_workflow.workflows (tenant_id,id,name,channel,role,head,active)
 VALUES (${t},${wf},'Callback Service','voice','standard',1,1);
 INSERT INTO v2_workflow.revisions(tenant_id,workflow_id,number,digest,snapshot,author_id)
 VALUES(${t},${wf},1,repeat('a',64),${dh},${h});
 INSERT INTO v2_workflow.publications (tenant_id,workflow_id,number,previous,author_id) VALUES (${t},${wf},1,0,${h});
 INSERT INTO v2_voice.workflow_bindings(tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled)
 VALUES(${t},${b},${q},${wf},1,repeat('a',64),${dh},true,true);
 COMMIT;`);
 const [a,i,f,req,w,sl,call]=Array.from({length:7},()=>"'"+randomUUID()+"'");
 const seed=`BEGIN; SET LOCAL app.current_tenant=${t};
 INSERT INTO v2_voice.calls (tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg,callback_identity)
 VALUES(${t},${b},${q},${call},${o},'parked',now()+interval '1 minute',${core},gen_random_uuid(),${subject});
 INSERT INTO v2_routing.interactions(tenant_id,id,queue_id,external_id,subject,state,enqueued_at,voice_deadline)
 VALUES(${t},${f},${q},'voice:'||${call},'Local voice call','callback_converted',now(),now()+interval '1 minute');
 INSERT INTO v2_routing.interactions(tenant_id,id,queue_id,external_id,subject,state,enqueued_at,revision,assigned_agent_id,work_kind,callback_source_id)
 VALUES(${t},${i},${q},'callback:'||${req},'Local queue callback','callback_reserved',now(),3,${h},'callback',${f});
 INSERT INTO v2_voice.callback_requests(tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at)
 VALUES(${t},${req},${call},${b},${q},${f},${i},'private_sip',clock_timestamp(),clock_timestamp());
 UPDATE v2_voice.calls SET state='closed',closed_at=clock_timestamp(),outcome='caller_hangup',
   switched_end_at=clock_timestamp(),switched_end_reason='caller_hangup' WHERE id=${call};
 SET app.current_tenant=${t};
 SET ROLE v2_routing;
 DO $$ BEGIN IF NOT v2_voice.callback_service_recipient(${t},${b},${q}) THEN RAISE EXCEPTION 'missing eligibility'; END IF; END $$;
 INSERT INTO v2_voice.callback_reservations(tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,request_id,session_hash,deadline)
 VALUES(${t},${a},${i},${b},${q},${h},2,gen_random_uuid(),${dh},clock_timestamp()+interval '29 seconds');`;
 const migration=read("voice/callback_private_capacity");
 if(sql("SELECT to_regclass('v2_voice.callback_boot_rotations') IS NULL")==='t'){
   sql("BEGIN;"+migration+"\nROLLBACK;");
   sql("BEGIN;"+migration+"\nCOMMIT;");
 }

 const rotate=(nr="null",nc="null",nb="null",tenant=t)=>"SELECT v2_voice.rotate_callback_boot("+[tenant,s,r,core,nr,nc,nb].join(",")+");";
 const drain=rotate(),resume=rotate(r2,c2,b2);
 sql("INSERT INTO v2_voice.private_boot_budget VALUES("+core+",60);");
 const {capacity,query}=require("./CallbackCapacity.cjs");
 const readiness=()=>capacity(JSON.parse(sql(query)));
 // Exercise the operator's SQL against the same disposable catalog. Fixtures
 // never touch an installed trust store, object, credential or live listener.
 const R=require("./CallbackRotation.cjs"),crypto=require("node:crypto");
 const keys={native:crypto.generateKeyPairSync("ed25519"),controller:crypto.generateKeyPairSync("ed25519")};
 const trust={ingress:prior.receipt.ingress,ca:prior.receipt.ca};
 for(const role of Object.keys(keys))trust[role]=keys[role].publicKey.export({type:"spki",format:"pem"});
 const generation=(scope,core,receipt)=>({
   runtime:scope.runtime,boot:scope.adapterBoot,core:unquote(core),receipt,material:C.materialDigest(receipt),
   signer:"callback-station-native-"+randomBytes(6).toString("hex"),signerUID:randomUUID(),signerPin:randomBytes(32).toString("hex")
 });
 const original=generation(old,core,prior.receipt);
 function envelope(phase,next=null){
   const payload={phase,next,prior:original,issued:Date.now(),expires:Date.now()+90000,
     tenant:profile.tenant,station:profile.station,target:profile.target};
   const out={payload};
   for(const role of Object.keys(keys))out[role]=crypto.sign(null,R.message(role,payload),keys[role].privateKey).toString("base64");
   return out;
 }
 function check(e){
   const p=R.verify(e,trust,Date.now()),g=p.next||p.prior;
   return R.plan(e,trust,JSON.parse(sql(R.observation(p))),[...g.receipt.uids,g.signerUID],Date.now());
 }
 const stop=envelope("drain");
 const atomic=R.transition(stop.payload,"drain",trust);
 A.equal(readiness().status,"rotate");
 A.deepEqual(check(stop),{step:"drain",replay:false});
 A.throws(()=>sql(drain,worker),/permission denied/);
 // Hold a real pre-seal session open. Removing LOGIN alone cannot retire it.
 docker(["exec","-d",id,"psql","-XqAtw","-U",worker,"-d","poutine_v2","-c","SELECT pg_sleep(30)"]);
 const session="SELECT pid FROM pg_stat_activity WHERE usename='"+worker+"'";
 for(let n=0;n<10&&!sql(session);n++)Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,100);
 A.match(sql(session),/^\d+$/);
 A.throws(()=>check(stop));
 sql("ALTER ROLE v2_callback_service_worker NOLOGIN;ALTER ROLE v2_callback_service_receiver NOLOGIN;");
 A.equal(sql(drain),"unsealed");
 A.equal(sql("SELECT pg_terminate_backend(pid,2000) FROM ("+session+") x"),"t");
 A.equal(sql(seed+"RESET ROLE;"+drain+"ROLLBACK;"),"occupied");
 A.equal(sql(seed+"RESET ROLE; UPDATE v2_voice.callback_service_outbox SET state='unknown',intent_at=now();"+drain+"ROLLBACK;"),"occupied");
 A.equal(sql(rotate("null","null","null",s)),"denied");
 A.equal(sql(resume),"unsealed");
 sql("ALTER ROLE v2_callback_service_worker LOGIN; ALTER ROLE v2_callback_service_receiver LOGIN;");
 A.throws(()=>sql("BEGIN;"+R.transition({...stop.payload,expires:1},"drain",trust)+"COMMIT;"),/expired approval/);
 A.equal(check(stop).step,"drain");
 sql("BEGIN;"+atomic+"ROLLBACK;");
 A.equal(check(stop).step,"drain");
 A.equal(sql(drain),"drained");
 A.equal(check(stop).step,"seal");
 sql("BEGIN;"+R.transition(stop.payload,"seal",trust)+"COMMIT;");
 A.ok(check(stop).replay);
 A.equal(sql("SELECT count(*) FROM pg_authid WHERE rolname='v2_callback_service_worker' AND NOT rolcanlogin AND rolpassword IS NULL"),"1");
 A.equal(readiness().status,"draining");
 A.equal(sql(drain),"replayed");
 A.throws(()=>sql(seed+"ROLLBACK;"),/missing eligibility|unavailable/);
 A.equal(sql(resume),"denied");
 sql(`UPDATE v2_voice.observations SET retired_at=clock_timestamp() WHERE id=${o};
 INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at) VALUES(${t},${b},${q},${o2},clock_timestamp());
 INSERT INTO v2_voice.callback_station_runtimes(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id) VALUES(${t},${r2},${b},${q},${b2},${c2},${o2});`);
 A.equal(sql(rotate(r2,core,b2)),"denied");
 A.equal(sql(rotate(r2,c2,boot)),"denied");
 const issued=make(profile);
 const next=generation(profile,c2,issued.receipt),stage=envelope("stage",next),start=envelope("activate",next);
 A.equal(check(stage).step,"stage");
 A.throws(()=>check(start));
 sql("BEGIN;"+R.transition(stage.payload,"stage",trust)+"COMMIT;");
 A.ok(check(stage).replay);
 A.equal(sql(resume),"staged");
 A.equal(readiness().status,"draining");
 const pin=C.materialDigest(issued.receipt);
 A.throws(()=>C.rotationSQL(issued.receipt,issued.verifiers,profile,"0".repeat(64)));
 A.throws(()=>sql("BEGIN;"+C.sql(issued.receipt,issued.verifiers)+"ROLLBACK;"),/C16 not drained/);
 for(const p of [{...profile,target:"sip:1111@10.10.0.10:5060"},{...profile,runtime:randomUUID()}]){
   const v=make(p);
   A.throws(()=>sql("BEGIN;"+C.rotationSQL(v.receipt,v.verifiers,p,C.materialDigest(v.receipt))+"ROLLBACK;"),/C27 scope unavailable/);
 }
 A.equal(check(start).step,"activate");
 A.throws(()=>check(envelope("activate",{...next,core:randomUUID()})));
 const activate=R.transition(start.payload,"activate",trust,issued.verifiers);
 A.throws(()=>sql("BEGIN;"+R.transition({...start.payload,expires:1},"activate",trust,issued.verifiers)+"COMMIT;"),/expired approval/);
 A.equal(check(start).step,"activate");
 A.throws(()=>sql("BEGIN;INSERT INTO v2_voice.callback_return_routes(tenant_id,binding,queue_id,identity_id,target) VALUES("+
   [t,b,q,"gen_random_uuid()","'sip:5678@10.10.0.11:5060'"].join(",")+");"+activate+"COMMIT;"),/rotation scope changed/);
 A.equal(check(start).step,"activate");
 sql("BEGIN;"+activate+"COMMIT;");
 A.ok(check(start).replay);
 A.throws(()=>sql("BEGIN;"+activate+"ROLLBACK;"),/rotation scope changed/);
 A.throws(()=>sql("BEGIN;"+C.rotationSQL(issued.receipt,issued.verifiers,profile,pin)+"ROLLBACK;"),/C27 scope unavailable/);
 A.equal(sql(resume),"replayed");
 A.equal(sql(drain),"denied");
 A.equal(sql(rotate(r2,c2,boot)),"denied");
 A.equal(sql(seed.replaceAll(core,c2).replaceAll(o,o2)+"RESET ROLE; COMMIT;SELECT used FROM v2_voice.private_boot_budget ORDER BY used;"),"1\n60");
 A.equal(readiness().remaining,62);
 console.log("PASS isolated signed rotation, late approval rollback, route drift, partial seal recovery, blocked unknown, new core, replay, preserved budget and reservation");
}finally{docker(["rm","-f",id])}
