"use strict";
// Uses installed schema only in a disposable PostgreSQL container.
// Native witnesses are synthetic here. No SIP command is issued.
const path=require("node:path");
process.chdir(path.resolve(__dirname,"../.."));
const {randomBytes,randomUUID}=require("crypto"),A=require("assert/strict"),fs=require("fs");
const docker=(args,input)=>{
 const p=require("node:child_process").spawnSync("docker",["--context","desktop-linux",...args],
   {input,encoding:"utf8",timeout:30000,windowsHide:true});
 if(p.status!==0)throw Error("C26 isolated PostgreSQL: "+(p.stderr||p.stdout||String(p.error)).split("ERROR:").pop().slice(0,800));
 return p.stdout.trim();
};
const image="postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94";
require("./Release-State.cjs").guard();
fs.mkdirSync(".cache",{recursive:true});
const dir=fs.mkdtempSync(path.resolve(".cache/private-pause-")),bin=path.join(dir,"pause.test");
try {
require("node:child_process").execFileSync("go",["test","-c","-o",bin,"./cmd/platform"],{stdio:"inherit",env:{
 ...process.env,GOOS:"linux",GOARCH:"amd64",CGO_ENABLED:"0",GOCACHE:path.resolve("bin/projectpoutine-v2/go-cache"),
 GOMODCACHE:path.resolve("bin/projectpoutine-v2/go-module-cache"),GOPROXY:"off",GOWORK:"off"}});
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

 docker(["cp",bin,id+":/tmp/pause.test"]);
 docker(["exec",id,"chmod","0555","/tmp/pause.test"]);
 const pause=["telecom","pause","workflow"].map(name=>read("voice/callback_private_"+name)).join("\n");
 if(sql("SELECT to_regclass('v2_voice.private_sip_results') IS NULL")==='t'){
 sql("BEGIN;"+pause+"\nROLLBACK;");
 sql("BEGIN;"+pause+"\nCOMMIT;");
 }
 const subject="'"+randomUUID()+"'";
 const [t,s,q,r,b,h,o,boot,core,wf]=Array.from({length:10},()=>"'"+randomUUID()+"'");
 const worker="v2_callback_service_worker",receiver="v2_callback_service_receiver";
 const nonce=randomUUID();
 sql(`ALTER ROLE v2_identity LOGIN; CREATE TABLE public.private_pause_clone AS SELECT '${nonce}'::text nonce;
 GRANT SELECT ON public.private_pause_clone TO v2_identity,v2_routing;`);
 const target="'sip:1234@10.10.0.10:5060'",dh="sha256('"+t.slice(1,-1)+"."+"a".repeat(43)+"'::bytea)";
 const test=(expr,u,want="t")=>{let result=sql("SELECT "+expr+";",u);console.log(expr.split("(")[0],result);A.equal(result,want)};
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
 const transitions=[];
 for(let cycle=1;cycle<=2;cycle++){
 if(cycle===2) sql(`INSERT INTO v2_routing.callback_policy(tenant_id,revision,actor_id,policy)
 VALUES(${t},2,${h},jsonb_build_object('revision',2,
 'queues',jsonb_build_array(jsonb_build_object('queueId',${q},'allowNote',true,'allowCustomTime',true)),
 'noteAgents',jsonb_build_array(${h}),'customTimeAgents',jsonb_build_array(${h})));`)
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
 sql(seed+"COMMIT;");
 test(`count(*) FROM v2_voice.callback_service_poll(${t},${s},${w})`,worker,"0");
 const cutoff="'"+sql(`SELECT deadline FROM v2_voice.callback_reservations WHERE attempt_id=${a}`)+"'";
 sql("ALTER ROLE v2_routing LOGIN; ALTER ROLE v2_callback_browser_link_control LOGIN; ALTER ROLE v2_callback_browser_link_runtime LOGIN; ALTER ROLE v2_callback_station_service_executor LOGIN; ALTER ROLE v2_callback_native_witness LOGIN;")
 const cr="v2_callback_browser_link_control", ar="v2_callback_browser_link_runtime", sip="v2_callback_station_service_executor"
 const browser="'"+randomUUID()+"'"
 console.log(sql("SET app.current_tenant="+t+"; select result from v2_voice.private_browser_intent('start-fresh',"+[t,h,a,dh,i,3,browser,dh].join(",")+")","v2_routing"))
 const epoch=cycle===3?2:1;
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
 witness("bridge",sl,"gen_random_uuid()",4,"f")
 witness("bridge",sl,leg,4)
 witness("bridge",sl,leg,4,"f")
 test("count(*) FROM v2_voice.private_station_connected("+media.concat(lease).join(",")+")",ar,"1")
 const live=cycle===1,rev=live?4:5;
 const runHTTP=stage=>{
 const env=[stage,t,r,a,i,req,rev,nonce].join(",").replaceAll("'","");
 const result=docker(["exec","-u","postgres","-e","PRIVATE_PAUSE_CLONE="+env,id,"/tmp/pause.test","-test.run=^TestPrivatePauseClone$","-test.v"]);
 A.match(result,/--- PASS: TestPrivatePauseClone/);
 console.log("PASS HTTPS Call Later",stage);
 }
 const scope=[t,r,h,a,i,rev,dh].join(",")
 const apply=(kind="'free_text'",hash=dh,delay='null')=>sql("BEGIN; SET LOCAL app.current_tenant="+t+";SELECT outcome||coalesce(revision::text,'') FROM v2_voice.apply_private_pause("+[scope,req,hash,kind,"null","'Try later'","'after lunch'",delay].join(",")+");COMMIT;","v2_routing");
 const options=()=>test("attempt_number FROM v2_voice.read_private_pause("+scope+")","v2_routing","1")
 if(live){
 options()
 A.equal(apply("null"),"conflict")
 A.throws(()=>apply("'free_text'",dh,7),/permission|privilege|42501/i)
 runHTTP("active")
 test("count(*) FROM v2_voice.claim_private_end("+[t,s,boot].join(",")+")",receiver,"1")
 }
 witness("recipient",leg,"null",5)
 test("state='callback_active' AND revision=4 FROM v2_routing.interactions WHERE id="+i)
 witness("station",sl,"null",6)
 if(!live){options();runHTTP("wrap")}
 test("v2_voice.callback_service_reconcile("+[t,s].join(",")+")",worker,"settled")
 // Revoking the custom delay and notes grant cannot erase a committed receipt.
 if(!live) sql(`INSERT INTO v2_routing.callback_policy(tenant_id,revision,actor_id,policy)
 VALUES(${t},3,${h},jsonb_build_object('revision',3));`)
 runHTTP("replay")
 A.equal(apply("null","sha256('changed'::bytea)"),"conflict")
 test("state='callback_deferred' AND revision=6 AND assigned_agent_id IS NULL FROM v2_routing.interactions WHERE id="+i)
 test("count(*) FROM v2_voice.callback_local_deferral_due WHERE interaction_id="+i,undefined,"1")
 test("count(*) FROM v2_routing.callback_pauses WHERE note='after lunch' AND interaction_id="+i,undefined,"1")
 A.equal(sql(`SET ROLE v2_routing; SET app.current_tenant=${t};
 SELECT count(*) FROM v2_routing.callback_deferred_events WHERE interaction_id=${i}
 AND source='manual' AND NOT platform_fault AND minutes=${live?1:7} AND note='after lunch';
 SET app.current_tenant=${s}; SELECT count(*) FROM v2_routing.callback_deferred_events;`),"1\n0")
 transitions.push({i,due:sql("SELECT due_at FROM v2_voice.callback_local_deferral_due WHERE interaction_id="+i)});
 }
 if(process.argv.includes("--due")){
   sql("ALTER ROLE v2_callback_deferral_mutate_runtime LOGIN; ALTER ROLE v2_callback_deferral_cancel_runtime LOGIN;");
   const [resume,cancel]=transitions;
   const mutate=({i,due},action)=>sql("SELECT outcome FROM v2_voice.installed_apply_callback_deferral("+t+","+i+",6,'"+due+"','"+action+"')",
     action==="resume"?"v2_callback_deferral_mutate_runtime":"v2_callback_deferral_cancel_runtime");
   A.equal(mutate(cancel,"cancel"),"stored");
   A.equal(mutate(cancel,"cancel"),"replayed");
   A.equal(mutate(cancel,"resume"),"conflict");
   A.equal(mutate(resume,"resume"),"");
   const ms=Date.parse(resume.due)-Date.now();
   A.ok(ms>0&&ms<65000);
   Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,ms+1000);
   A.equal(mutate(resume,"resume"),"stored");
   A.equal(mutate(resume,"resume"),"replayed");
   A.equal(mutate(resume,"cancel"),"conflict");
   test("count(*) FROM v2_voice.callback_local_deferral_due",undefined,"0");
   test("i.state='callback_waiting' AND i.enqueued_at=e.original_enqueued_at AND r.scheduled_seconds=60 FROM v2_routing.interactions i JOIN v2_voice.callback_local_deferral_episodes e ON i.id=e.interaction_id JOIN v2_voice.callback_local_deferral_transitions r ON (r.tenant_id,r.interaction_id,r.deferred_revision)=(e.tenant_id,e.interaction_id,e.deferred_revision) WHERE i.id="+resume.i);
   console.log("PASS real due time, FIFO age, scheduled duration, cancellation and conflicting replay");
 }
 console.log("PASS private pause")
}finally{docker(["rm","-f",id])}
}finally{fs.rmSync(bin,{force:true});fs.rmdirSync(dir)}
