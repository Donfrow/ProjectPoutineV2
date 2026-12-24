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
 const subject="'"+randomUUID()+"'";
 const [t,s,q,r,b,h,o,boot,core,wf]=Array.from({length:10},()=>"'"+randomUUID()+"'");
 const worker="v2_callback_service_worker",receiver="v2_callback_service_receiver";
 const target="'sip:1234@10.10.0.10:5060'",dh="sha256('"+t.slice(1,-1)+"."+"a".repeat(43)+"'::bytea)";
 let batch=null;const check=[];
 const test=(expr,u,want="t")=>{if(batch!==null){batch+="SET SESSION AUTHORIZATION "+u+";SELECT "+expr+";\n";check.push(want);return}let result=sql("SELECT "+expr+";",u);console.log(expr.split("(")[0],result);A.equal(result,want)};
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
 const authority=fs.readFileSync("deploy/local/CallbackConnectedAuthority.sql","utf8")
  .replace(/:'(tenant|station|binding|runtime|boot|core)'/g,(_,k)=>({tenant:t,station:s,binding:b,runtime:r,boot,core})[k]);
 A.throws(()=>sql(authority.replace(core,"'"+randomUUID()+"'")));
 sql(authority);
 sql(authority);
 const generation=require("./CallbackPackage.cjs").generation;
 const profile={tenant:t.slice(1,-1),station:s.slice(1,-1),runtime:r.slice(1,-1),adapterBoot:boot.slice(1,-1)};
 A.equal(sql(generation(profile,b.slice(1,-1))),"t");
 A.equal(sql(generation({...profile,adapterBoot:randomUUID()},b.slice(1,-1))),"f");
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
 A.equal(sql(seed.replace("'private_sip'","'local_fixture'")+"RESET ROLE; SELECT count(*) FROM v2_voice.callback_service_outbox; ROLLBACK;"),"0");
 console.log("legacy fixture reservation passed without dispatch");
 A.throws(()=>sql(seed.replace(subject,"gen_random_uuid()")+"COMMIT;"),/return identity unavailable/);
 sql(seed+"COMMIT;");
 test(`count(*) FROM v2_voice.callback_service_poll(${t},${s},${w})`,worker,"0");
 const cutoff="'"+sql(`SELECT deadline FROM v2_voice.callback_reservations WHERE attempt_id=${a}`)+"'";
 sql("ALTER ROLE v2_routing LOGIN; ALTER ROLE v2_callback_browser_link_control LOGIN; ALTER ROLE v2_callback_browser_link_runtime LOGIN; ALTER ROLE v2_callback_station_service_executor LOGIN; ALTER ROLE v2_callback_native_witness LOGIN;")
 const cr="v2_callback_browser_link_control", ar="v2_callback_browser_link_runtime", sip="v2_callback_station_service_executor"
 const browser="'"+randomUUID()+"'"
 console.log(sql("SET app.current_tenant="+t+"; select result from v2_voice.private_browser_intent('start-fresh',"+[t,h,a,dh,i,3,browser,dh].join(",")+")","v2_routing"))
 const epoch=1;
 test("v2_voice.private_station_epoch("+[t,r,a].join(",")+")",cr,String(epoch))
 const pin="sha256('adapter'::bytea)",exec="sha256('executor'::bytea)"
 test("count(*) FROM v2_voice.prepare_private_station("+[t,a,r,h,dh,browser,"sha256("+a+"::bytea)",pin,exec].join(",")+")",cr,"1")
 const bind=sql("SELECT native_request_id,adapter_grant_id FROM v2_voice.bind_callback_browser_station_link("+[t,h,a,i,browser,3,dh,epoch].join(",")+")",cr)
 A.ok(bind.includes("|"))
 const [nr,grant]=bind.split("|").map(x=>"'"+x+"'")
 const lease="sha256("+browser+"::bytea)"
 const media=[pin,t,a,r,browser,3,grant,boot,epoch]
 batch='';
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
 witness("bridge",sl,"gen_random_uuid()",4,"f")
 const auth=(epoch=1)=>"SELECT count(*) FROM v2_voice.connected_custody_v2("+[t,s,w,a,epoch,core,boot,sl,leg]+")";
 test(auth().slice(7),receiver,"0")
 witness("bridge",sl,leg,4)
 witness("bridge",sl,leg,4,"f")
 batch+="RESET SESSION AUTHORIZATION; SELECT :'leg';";
 const observed=sql(batch).split(/\r?\n/);batch=null;leg="'"+observed.pop()+"'";A.deepEqual(observed,check);
 const rev=4;
 A.equal(sql(auth(),receiver),"1")
 A.equal(sql(auth(2),receiver),"0")
 const mediaView="SELECT connected_until>"+cutoff+"::timestamptz FROM v2_voice.station_connected_v2("+media.concat(lease)+")";
 A.equal(sql(mediaView,ar),"t");
 if(!process.argv.includes("--quick"))Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,31000);
 A.equal(sql(auth(),receiver),"1"); A.equal(sql(mediaView,ar),"t");
 const reconcile="SELECT v2_voice.connected_reconcile_v2("+[t,s]+");";
 A.equal(sql(reconcile,worker),"pending");
 if(!process.argv.includes("--quick")){
   A.equal(sql("BEGIN;DELETE FROM v2_identity.sessions;SET SESSION AUTHORIZATION "+worker+";"+reconcile+"ROLLBACK;"),"unknown");
   test("count(*) FROM v2_voice.private_station_connected("+media.concat(lease).join(",")+")",ar,"0");
 }
 for(const mutate of ["DELETE FROM v2_identity.sessions","DELETE FROM v2_voice.callback_connected_authority_v2","UPDATE v2_voice.callback_browser_link_epochs SET epoch=epoch+1"]){A.equal(sql("BEGIN;"+mutate+";SET SESSION AUTHORIZATION "+receiver+";"+auth()+";ROLLBACK;"),"0")}
 const scope=[t,r,h,a,i,rev,dh].join(",")
 const apply=(kind="'free_text'",hash=dh,delay='null')=>sql("BEGIN; SET LOCAL app.current_tenant="+t+";SELECT outcome||coalesce(revision::text,'') FROM v2_voice.apply_connected_pause_v2("+[scope,req,hash,kind,"null","'Try later'","'after lunch'",delay].join(",")+");COMMIT;","v2_routing");
 const options=()=>test("attempt_number FROM v2_voice.read_connected_pause_v2("+scope+")","v2_routing","1")
 options(); A.equal(apply(),"pending"); A.equal(apply(),"pending");
 test("count(*) FROM v2_voice.claim_private_end("+[t,s,boot]+")",receiver,"1");
 test("count(*) FROM v2_voice.claim_private_end("+[t,s,boot]+")",receiver,"0");
 witness("recipient",leg,"null",5); A.equal(sql(auth(),receiver),"0"); witness("station",sl,"null",6);
 A.equal(sql(reconcile,worker),"settled"); A.equal(sql(reconcile,worker),"idle");
 A.equal(apply(),"replayed6"); A.equal(apply("null","sha256('changed'::bytea)"),"conflict");
 test("state='callback_deferred' AND revision=6 FROM v2_routing.interactions WHERE id="+i);
 console.log("PASS connected custody, session/epoch denial, terminal pair and exactly one End");
}finally{docker(["rm","-f",id])}



