"use strict";
// Uses installed schema only in a disposable PostgreSQL container.
// Native witnesses are synthetic here. No SIP command is issued.
const path=require("node:path");
process.chdir(path.resolve(__dirname,"../.."));
const {randomBytes,randomUUID}=require("crypto"),A=require("assert/strict"),fs=require("fs");
const docker=(args,input)=>{
 const p=require("node:child_process").spawnSync("docker",["--context","desktop-linux",...args],
   {input,encoding:"utf8",timeout:30000,windowsHide:true});
 if(p.status!==0)throw Error("C14 isolated PostgreSQL: "+p.stderr.split("ERROR:").pop().slice(0,640));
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
 const migration=read("voice/callback_station_service_v2")+"\n"+read("voice/callback_private_lifecycle")+"\n"+read("voice/callback_private_deferral");
 if(sql("SELECT to_regrole('v2_callback_native_witness') IS NULL")==="t"){
   sql("BEGIN;"+migration+"\nROLLBACK;");
   sql("BEGIN;"+migration+"\nCOMMIT;");
 }

 const telecom=process.argv.includes("--telecom");
 if(sql("SELECT to_regclass('v2_voice.private_sip_results') IS NULL")==="t"){
   const patch=["telecom","pause","workflow"].map(name=>read("voice/callback_private_"+name)).join("\n");
   sql("BEGIN;"+patch+"\nROLLBACK;");
   sql("BEGIN;"+patch+"\nCOMMIT;");
 }
 const subject="'"+randomUUID()+"'";
 const [t,s,q,r,b,h,o,boot,core,wf]=Array.from({length:10},()=>"'"+randomUUID()+"'");
 const worker="v2_callback_service_worker",receiver="v2_callback_service_receiver";
 const target="'sip:1234@10.10.0.10:5060'",dh="sha256('h'::bytea)";
 const test=(expr,u,want="t")=>{let result=sql("SELECT "+expr+";",u);console.log(expr.split("(")[0],result);A.equal(result,want)};
 sql(`ALTER ROLE v2_callback_service_worker LOGIN;ALTER ROLE v2_callback_service_receiver LOGIN;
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
 const outcomes=["declined","busy","platform_fault","no_answer"];
 const cycles=telecom?outcomes.length:3;
 for(let cycle=1;cycle<=cycles;cycle++){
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
 if(cycle===1) A.equal(sql(seed.replace("'private_sip'","'local_fixture'")+"RESET ROLE; SELECT count(*) FROM v2_voice.callback_service_outbox; ROLLBACK;"),"0");
 if(cycle===1) console.log("legacy fixture reservation passed without dispatch");
 A.throws(()=>sql(seed.replace(subject,"gen_random_uuid()")+"COMMIT;"),/return identity unavailable/);
 if(telecom && cycle===1){
   const slot=n=>"INSERT INTO v2_voice.private_boot_budget VALUES("+core+","+n+");";
   A.throws(()=>sql(seed.replace("BEGIN;","BEGIN;"+slot(63))+"ROLLBACK;"),/requires switch boot rotation/);
   A.equal(sql(seed.replace("BEGIN;","BEGIN;"+slot(62))+"RESET ROLE; SELECT used FROM v2_voice.private_boot_budget; ROLLBACK;"),"63");
 }
 sql(seed+"COMMIT;");
 if(telecom)test("used FROM v2_voice.private_boot_budget WHERE switch_core="+core,undefined,String(cycle));
 test(`count(*) FROM v2_voice.callback_service_poll(${t},${s},${w})`,worker,"0");
 const cutoff="'"+sql(`SELECT deadline FROM v2_voice.callback_reservations WHERE attempt_id=${a}`)+"'";
 sql("ALTER ROLE v2_routing LOGIN; ALTER ROLE v2_callback_browser_link_control LOGIN; ALTER ROLE v2_callback_browser_link_runtime LOGIN; ALTER ROLE v2_callback_station_service_executor LOGIN; ALTER ROLE v2_callback_native_witness LOGIN;")
 const cr="v2_callback_browser_link_control", ar="v2_callback_browser_link_runtime", sip="v2_callback_station_service_executor"
 const browser="'"+randomUUID()+"'"
 console.log(sql("SET app.current_tenant="+t+"; select result from v2_voice.private_browser_intent('start-fresh',"+[t,h,a,dh,i,3,browser,dh].join(",")+")","v2_routing"))
 const epoch=Math.max(1,cycle-1);
 if(cycle!==2)test("v2_voice.private_station_epoch("+[t,r,a].join(",")+")",cr,String(epoch))
 const pin="sha256('adapter'::bytea)",exec="sha256('executor'::bytea)"
 test("count(*) FROM v2_voice.prepare_private_station("+[t,a,r,h,dh,browser,"sha256("+a+"::bytea)",pin,exec].join(",")+")",cr,"1")
 const bind=sql("SELECT native_request_id,adapter_grant_id FROM v2_voice.bind_callback_browser_station_link("+[t,h,a,i,browser,3,dh,epoch].join(",")+")",cr)
 A.ok(bind.includes("|"))
 const [nr,grant]=bind.split("|").map(x=>"'"+x+"'")
 const lease="sha256("+browser+"::bytea)"
 const media=[pin,t,a,r,browser,3,grant,boot,epoch]
 for(const action of ['checkout','answer','ready']){
 test("outcome FROM v2_voice.private_station_media("+media.concat("'"+action+"'",lease,action=='checkout'?'null':dh,'null','null','null').join(",")+")",ar,'stored')
 }
 test("outcome FROM v2_voice.claim_private_station_v2("+[exec,t,a,r,nr,epoch,dh].join(",")+")",sip,"stored")
 const wit="v2_callback_native_witness"
 test("v2_voice.observe_private_station("+[t,s,a,boot,core,"'park'",sl,"null",3,"clock_timestamp()","clock_timestamp()"].join(",")+")",wit)
 test("count(*) FROM v2_voice.callback_service_poll("+[t,s,w].join(",")+")",worker,"1")
 const leg="'"+sql("SELECT recipient_leg FROM v2_voice.callback_joined_attempts WHERE attempt_id="+a)+"'"
 const args=[t,s,w,a,1]
 test("v2_voice.callback_service_intent("+args.join(",")+")",worker)
 test("v2_voice.callback_service_consume("+args.concat(sl,leg,core,target,cutoff).join(",")+")",receiver)
 test("count(*) FROM v2_voice.private_station_guard("+[t,s,a,boot,core].join(",")+")",receiver,"1")
 const witness=(kind,local,peer,n,expected="t")=>test("v2_voice.observe_private_station("+[t,s,a,boot,core,"'"+kind+"'",local,peer,n,"clock_timestamp()","null"].join(",")+")",wit,expected)
 if(telecom){
   const outcome=outcomes[cycle-1];
   const report=(value,e=1,expected="f")=>test("v2_voice.report_sip_result("+[t,s,w,a,e,core,sl,leg,"'"+value+"'"].join(",")+")",receiver,expected);
   report(outcome,2);
   witness("unanswered",leg,"null",4,"f");
   witness("failed",leg,"null",4,"f");
   report(outcome,1,"t");
   report("no_answer");
   witness("bridge",sl,leg,4,"f");
   witness("unanswered",leg,"null",5,outcome==="no_answer"?"t":"f");
   witness("failed",leg,"null",6,outcome==="platform_fault"?"t":"f");
   if(["busy","declined"].includes(outcome))witness(outcome,leg,"null",7);
   const episodes=" FROM v2_voice.callback_local_deferral_episodes WHERE interaction_id="+i;
   test("count(*)"+episodes,undefined,"0");
   witness("station",sl,"null",8);
   if(["busy","declined"].includes(outcome)){
     test("count(*)"+episodes,undefined,"0");
     test("event_kind FROM v2_routing.outbox WHERE interaction_id="+i+" ORDER BY revision DESC LIMIT 1",undefined,"interaction.callback_cancelled");
     test("state='cancelled' FROM v2_voice.callback_reservations WHERE attempt_id="+a);
     test("state='callback_cancelled' AND assigned_agent_id IS NULL FROM v2_routing.interactions WHERE id="+i);
   }else{
     test("source_kind,attempt_count"+episodes,undefined,outcome+"|1");
     test("state='callback_deferred' AND assigned_agent_id IS NULL FROM v2_routing.interactions WHERE id="+i);
   }
   test("v2_voice.callback_service_reconcile("+t+","+s+")",worker,"settled");
   continue;
 }
 witness("bridge",sl,"gen_random_uuid()",4,"f")
 witness("bridge",sl,leg,4)
 witness("bridge",sl,leg,4,"f")
 test("count(*) FROM v2_voice.private_station_connected("+media.concat(lease).join(",")+")",ar,"1")
 const end=[t,h,a,i,4,"'"+randomUUID()+"'",dh].join(",")
 test("outcome FROM v2_voice.request_private_end("+end+")","v2_routing","stored")
 test("outcome FROM v2_voice.request_private_end("+end+")","v2_routing","replayed")
 test("count(*) FROM v2_voice.claim_private_end("+[t,s,boot].join(",")+")",receiver,"1")
 test("count(*) FROM v2_voice.claim_private_end("+[t,s,boot].join(",")+")",receiver,"0")
 witness("recipient",leg,"null",5)
 test("state='callback_active' AND revision=4 FROM v2_routing.interactions WHERE id="+i)
 witness("station",sl,"null",6)
 test("v2_voice.callback_service_reconcile("+[t,s].join(",")+")",worker,"settled")
 const wrap=(d)=>test(`count(*) FROM v2_voice.read_private_callback(${t},${h},${d})`,"v2_routing",d===dh?"1":"0");
 wrap("sha256('bad'::bytea)");wrap(dh);
 const finish=(rev,choice)=>sql(`BEGIN;SET LOCAL app.current_tenant=${t}; SELECT outcome FROM v2_voice.complete_private_callback(${t},${h},${a},${i},${rev},${dh},${req},${choice});COMMIT;`,"v2_routing");
 A.equal(finish(4,"NULL"),"conflict");
 A.equal(finish(5,"'missing'"),"conflict");
 A.equal(finish(5,"NULL"),"stored");
 A.equal(finish(5,"NULL"),"replayed");
 A.equal(finish(5,"'missing'"),"conflict");
 test("state='callback_completed' AND revision=6 FROM v2_routing.interactions WHERE id="+i);
 test("count(*) FROM v2_routing.outbox WHERE interaction_id="+i,undefined,"3");
 console.log("completed",cycle);
 }
 test("count(*) FROM v2_voice.callback_service_outbox WHERE state='settled'",undefined,String(cycles));
 console.log(telecom?"PASS private SIP evidence and boot capacity":"PASS private callback lifecycle");
}finally{docker(["rm","-f",id])}
