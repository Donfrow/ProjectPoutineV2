"use strict";
// Uses installed schema only in a disposable PostgreSQL container.
// Native witnesses are synthetic here. No SIP command is issued.
const path=require("node:path");
process.chdir(path.resolve(__dirname,"../.."));
const {randomBytes,randomUUID}=require("crypto"),A=require("assert/strict"),fs=require("fs");
const docker=(args,input)=>{
 const p=require("node:child_process").spawnSync("docker",["--context","desktop-linux",...args],
   {input,encoding:"utf8",timeout:30000,windowsHide:true});
 if(p.status!==0)throw Error("C28 isolated PostgreSQL: "+(p.stderr||p.stdout||String(p.error)).split("ERROR:").pop().slice(0,800));
 return p.stdout.trim();
};
const image="postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94";
require("./Release-State.cjs").guard();
const id=docker(["run","--pull=never","--network=none","--rm","-d","--tmpfs","/var/lib/postgresql/data:rw,size=512m","-e","POSTGRES_DB=poutine_v2","-e","POSTGRES_USER=v2_bootstrap","-e","POSTGRES_PASSWORD="+randomBytes(32).toString("hex"),image]);
A.match(id,/^[a-f0-9]{64}$/);
try{
 docker(["exec",id,"sh","-ec",'for i in $(seq 1 45);do pg_isready -U v2_bootstrap -d poutine_v2 -h 127.0.0.1 >/dev/null && exit 0;sleep 0.5;done;exit 1']);
 const sql=(q,u="v2_bootstrap")=>docker(["exec","-i",id,"psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],"SET client_min_messages=warning; SET SESSION AUTHORIZATION "+u+";"+q);
 const read=f=>fs.readFileSync("internal/"+f+".sql","utf8");
 require("./CallbackC7Database.cjs").clone(sql);
 const ddl=read("voice/callback_connected_v2"); if(sql("SELECT to_regclass('v2_voice.callback_connected_authority_v2') IS NULL")==="t"){sql("BEGIN;"+ddl+"ROLLBACK;");sql("BEGIN;"+ddl+"COMMIT;")}
 const retry=read("voice/callback_retry_v2");
 sql("BEGIN;"+retry+"ROLLBACK;");
 sql("BEGIN;"+retry+retry+"COMMIT;");
 const subject="'"+randomUUID()+"'";
 const [t,s,q,r,b,h,o,boot,core,wf]=Array.from({length:10},()=>"'"+randomUUID()+"'");
 const worker="v2_callback_service_worker",receiver="v2_callback_service_receiver";
 const target="'sip:1234@10.10.0.10:5060'",dh="sha256('"+t.slice(1,-1)+"."+"a".repeat(43)+"'::bytea)";
 let batch=null;const check=[];
 const test=(expr,u,want="t")=>{if(batch!==null){batch+="SET SESSION AUTHORIZATION "+u+";SELECT "+expr+";\n";check.push(want);return}let result=sql("SELECT "+expr+";",u);console.log(expr.split(" FROM ")[0].split("(")[0],result);A.equal(result,want)};
 sql(`ALTER ROLE v2_callback_service_worker LOGIN;ALTER ROLE v2_callback_service_receiver LOGIN;
 INSERT INTO v2_identity.tenants VALUES(${t},'tenant','tenant',${dh},true);
 INSERT INTO v2_identity.users VALUES(${t},${h},'x','x','agent',${dh},${dh},true);
 INSERT INTO v2_identity.sessions VALUES(${t},${dh},${h},now()+interval '10 minutes');
 INSERT INTO v2_routing.queues VALUES(${t},${q},'q');
 INSERT INTO v2_routing.callback_policy(tenant_id,revision,actor_id,policy)
 VALUES(${t},1,${h},jsonb_build_object('revision',1,'queues',jsonb_build_array(jsonb_build_object('queueId',${q},'allowNote',true)),'noteAgents',jsonb_build_array(${h})));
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
 const tasks=["platform_fault","no_answer"].map(outcome=>({outcome,i:"'"+randomUUID()+"'"}));
 sql("ALTER ROLE v2_callback_deferral_mutate_runtime LOGIN;");
 let generation=0;
 for(const second of [false,true]) for(const task of tasks){
 const {outcome,i}=task;
 const rev=second?7:3;
 const [a,f,req,w,sl,call]=Array.from({length:6},()=>"'"+randomUUID()+"'");
 if(second){
 const ms=Date.parse(task.due)-Date.now()+1000;
 if(ms>0)Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,ms);
 // Run separate autocommit connections concurrently on one isolated server.
 const resume="SELECT outcome FROM v2_voice.installed_apply_callback_deferral("+t+","+i+",4,'"+task.due+"','resume')";
 const race=docker(["exec",id,"sh","-ec",'run(){ psql -XqAtw -U v2_callback_deferral_mutate_runtime -d poutine_v2 -v ON_ERROR_STOP=1 -c "$1"; }; run "$1" & first=$!; run "$1"; wait "$first"',"sh",resume]);
 A.deepEqual(race.split(/\r?\n/).sort(),["replayed","stored"]);
 test("i.enqueued_at=e.original_enqueued_at AND i.state='callback_waiting' AND i.revision=5 FROM v2_routing.interactions i JOIN v2_voice.callback_local_deferral_episodes e ON i.id=e.interaction_id WHERE i.id="+i);
 test("count(*) FROM v2_routing.outbox WHERE interaction_id="+i+" AND event_kind='interaction.callback_resumed'",undefined,"1");
 console.log("PASS",outcome,"concurrent resume preserved rank")
 }else{
 const seed=`BEGIN; SET LOCAL app.current_tenant=${t};
 INSERT INTO v2_voice.calls (tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg,callback_identity)
 VALUES(${t},${b},${q},${call},${o},'parked',now()+interval '1 minute',${core},gen_random_uuid(),${subject});
 INSERT INTO v2_routing.interactions(tenant_id,id,queue_id,external_id,subject,state,enqueued_at,voice_deadline)
 VALUES(${t},${f},${q},'voice:'||${call},'Local voice call','callback_converted',now(),now()+interval '1 minute');
 INSERT INTO v2_routing.interactions(tenant_id,id,queue_id,external_id,subject,state,enqueued_at,revision,work_kind,callback_source_id)
 VALUES(${t},${i},${q},'callback:'||${req},'Local queue callback','callback_waiting',now(),1,'callback',${f});
 INSERT INTO v2_voice.callback_requests(tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at)
 VALUES(${t},${req},${call},${b},${q},${f},${i},'private_sip',clock_timestamp(),clock_timestamp());
 UPDATE v2_voice.calls SET state='closed',closed_at=clock_timestamp(),outcome='caller_hangup',
   switched_end_at=clock_timestamp(),switched_end_reason='caller_hangup' WHERE id=${call};
 COMMIT;`;
 sql(seed);
 }
 // Check the router's actual eligibility predicate before both offers.
 const live=fs.readFileSync("internal/routing/callback.go","utf8").split("const callbackOfferLive = `")[1].split("`")[0];
 const eligible=`SET ROLE v2_routing; SET app.current_tenant=${t};
 SELECT ${live} FROM v2_routing.interactions i WHERE i.id=${i};`;
 A.equal(sql("BEGIN;"+eligible+"ROLLBACK;"),"t");
 A.equal(sql("BEGIN;UPDATE v2_voice.callback_service_stations SET state='draining';"+eligible+"ROLLBACK;"),"f");
 // Exercise both initial admission and re-offer through the routing role.
 sql(`SET SESSION AUTHORIZATION v2_routing; SET app.current_tenant=${t};
 UPDATE v2_routing.interactions SET state='callback_offered',assigned_agent_id=${h},revision=revision+1,offer_expires_at=clock_timestamp()+interval '29 seconds'
 WHERE id=${i} AND state='callback_waiting' AND revision=${rev-2};
 WITH offer AS (SELECT id,offer_expires_at FROM v2_routing.interactions WHERE id=${i} AND state='callback_offered' AND revision=${rev-1}),
 reserved AS (UPDATE v2_routing.interactions x SET state='callback_reserved',revision=revision+1,offer_expires_at=NULL
 FROM offer o WHERE x.id=o.id AND o.offer_expires_at>clock_timestamp() RETURNING x.id,o.offer_expires_at)
 INSERT INTO v2_voice.callback_reservations(tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,request_id,session_hash,deadline)
 SELECT ${t},${a},id,${b},${q},${h},${rev-1},gen_random_uuid(),${dh},offer_expires_at FROM reserved;`);
 test(`count(*) FROM v2_voice.callback_service_poll(${t},${s},${w})`,worker,"0");
 const cutoff="'"+sql(`SELECT deadline FROM v2_voice.callback_reservations WHERE attempt_id=${a}`)+"'";
 sql("ALTER ROLE v2_routing LOGIN; ALTER ROLE v2_callback_browser_link_control LOGIN; ALTER ROLE v2_callback_browser_link_runtime LOGIN; ALTER ROLE v2_callback_station_service_executor LOGIN; ALTER ROLE v2_callback_native_witness LOGIN;")
 const cr="v2_callback_browser_link_control", ar="v2_callback_browser_link_runtime", sip="v2_callback_station_service_executor"
 const browser="'"+randomUUID()+"'"
 console.log(sql("SET app.current_tenant="+t+"; select result from v2_voice.private_browser_intent('start-fresh',"+[t,h,a,dh,i,rev,browser,dh].join(",")+")","v2_routing"))
 const epoch=++generation;
 test("v2_voice.private_station_epoch("+[t,r,a].join(",")+")",cr,String(epoch))
 const pin="sha256('adapter'::bytea)",exec="sha256('executor'::bytea)"
 test("count(*) FROM v2_voice.prepare_private_station("+[t,a,r,h,dh,browser,"sha256("+a+"::bytea)",pin,exec].join(",")+")",cr,"1")
 const bind=sql("SELECT native_request_id,adapter_grant_id FROM v2_voice.bind_callback_browser_station_link("+[t,h,a,i,browser,rev,dh,epoch].join(",")+")",cr)
 A.ok(bind.includes("|"))
 const [nr,grant]=bind.split("|").map(x=>"'"+x+"'")
 const lease="sha256("+browser+"::bytea)"
 const media=[pin,t,a,r,browser,rev,grant,boot,epoch]
 check.length=0;batch='';
 for(const action of ['checkout','answer','ready']){
 test("outcome FROM v2_voice.private_station_media("+media.concat("'"+action+"'",lease,action=='checkout'?'null':dh,'null','null','null').join(",")+")",ar,'stored')
 }
 test("outcome FROM v2_voice.claim_private_station_v2("+[exec,t,a,r,nr,epoch,dh].join(",")+")",sip,"stored")
 const wit="v2_callback_native_witness"
 test("v2_voice.observe_private_station("+[t,s,a,boot,core,"'park'",sl,"null",3,"clock_timestamp()","clock_timestamp()"].join(",")+")",wit)
 test("count(*) FROM v2_voice.callback_service_poll("+[t,s,w].join(",")+")",worker,"1")
 batch+="RESET SESSION AUTHORIZATION; SELECT recipient_leg AS leg FROM v2_voice.callback_joined_attempts WHERE attempt_id="+a+" \\gset\n";
 let leg=":'leg'";
 const args=[t,s,w,a,1]
 test("v2_voice.callback_service_intent("+args.join(",")+")",worker)
 test("v2_voice.callback_service_consume("+args.concat(sl,leg,core,target,cutoff).join(",")+")",receiver)
 test("count(*) FROM v2_voice.private_station_guard("+[t,s,a,boot,core].join(",")+")",receiver,"1")
 const witness=(kind,local,peer,n,expected="t")=>test("v2_voice.observe_private_station("+[t,s,a,boot,core,"'"+kind+"'",local,peer,n,"clock_timestamp()","null"].join(",")+")",wit,expected)
 const report="v2_voice.report_sip_result("+[t,s,w,a,1,core,sl,leg,"'"+outcome+"'"]+")";
 test(report,receiver);
 test(report,receiver,"f");
 witness("bridge",sl,leg,4,"f");
 witness(outcome==="no_answer"?"unanswered":"failed",leg,"null",5);
 witness("station",sl,"null",6);
 witness("station",sl,"null",6,"f");
 const observed=sql(batch).split(/\r?\n/);batch=null;A.deepEqual(observed,check);
 test("v2_voice.connected_reconcile_v2("+[t,s]+")",worker,"settled");
 const state=second?(outcome==="no_answer"?"callback_exhausted":"callback_platform_exhausted"):"callback_deferred";
 test("state,revision,assigned_agent_id IS NULL FROM v2_routing.interactions WHERE id="+i,undefined,state+"|"+(rev+1)+"|t");
 test("source_kind,attempt_count FROM v2_voice.callback_local_deferral_episodes WHERE interaction_id="+i,undefined,outcome+"|1");
 if(!second){
 task.due=sql("SELECT due_at FROM v2_voice.callback_local_deferral_due WHERE interaction_id="+i);
 A.ok(Number.isFinite(Date.parse(task.due)));
 }else{
 test("count(*) FROM v2_voice.callback_local_deferral_due WHERE interaction_id="+i,undefined,"0");
 test("count(*) FROM v2_routing.outbox WHERE interaction_id="+i+" AND event_kind='interaction."+state+"'",undefined,"1");
 test("count(*) FROM v2_voice.callback_service_poll("+[t,s,w]+")",worker,"0");
 console.log("PASS",state,"no further work");
 }
 }
 test("count(*) FROM v2_voice.callback_service_outbox WHERE state='settled'",undefined,"4");
 console.log("PASS retry exhaustion and two-worker replay");
}finally{docker(["rm","-f",id])}
