"use strict";
// Uses only checked-in base schemas in a disposable PostgreSQL container.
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
const id=docker(["run","--pull=never","--network=none","--rm","-d","--tmpfs","/var/lib/postgresql/data:rw,size=512m","-e","POSTGRES_DB=poutine_v2","-e","POSTGRES_USER=v2_bootstrap","-e","POSTGRES_PASSWORD="+randomBytes(32).toString("hex"),image]);
A.match(id,/^[a-f0-9]{64}$/);
try{
 docker(["exec",id,"sh","-ec",'for i in $(seq 1 45);do pg_isready -U v2_bootstrap -d poutine_v2 -h 127.0.0.1 >/dev/null && exit 0;sleep 0.5;done;exit 1']);
 const sql=(q,u="v2_bootstrap")=>docker(["exec","-i",id,"psql","-XqAtw","-U",u,"-d","poutine_v2","-v","ON_ERROR_STOP=1"],"SET client_min_messages=warning;"+q);
 const read=f=>fs.readFileSync("internal/"+f+".sql","utf8");
 sql(["schema_owner","operator","identity","routing","workflow","chat"].map(n=>"CREATE ROLE v2_"+n+" NOLOGIN;").join("\n")+["identity","routing","workflowauthor","voice"].map(n=>read(n+"/schema")).join("\n"));
 console.log(sql("SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid='v2_voice.callback_requests'::regclass AND conname='callback_requests_recipient_kind_check'"));
 const migration=read("voice/callback_service");
 sql("BEGIN;"+migration+"\nROLLBACK;");
 A.equal(sql("SELECT to_regclass('v2_voice.callback_service_outbox') IS NULL AND NOT EXISTS(SELECT FROM pg_roles WHERE rolname LIKE 'v2_callback_service_%') AND EXISTS(SELECT FROM pg_constraint WHERE conrelid='v2_voice.callback_requests'::regclass AND conname='callback_requests_recipient_kind_check' AND pg_get_constraintdef(oid)=$prior$CHECK ((recipient_kind = 'local_fixture'::text))$prior$)"),"t");
 sql("BEGIN;"+migration+"\nCOMMIT;");
 console.log("migration passed");
 const returns=read("voice/callback_return");
 sql("BEGIN;"+returns+"\nROLLBACK;");
 sql("BEGIN;"+returns+"\nCOMMIT;");
 const subject="'"+randomUUID()+"'";
 const [t,s,q,r,b,h,a,i,f,req,w,o,boot,core,sl,rl,wf,call]=Array.from({length:18},()=>"'"+randomUUID()+"'");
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
 INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at) VALUES(${t},${b},${q},${o},clock_timestamp());
 INSERT INTO v2_voice.callback_station_runtimes(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id) VALUES(${t},${r},${b},${q},${boot},${core},${o});`);
 test(`v2_voice.callback_service_enroll(${t},${s},${b},${q},${r},'sip:9876@10.10.0.10:5060',now()+interval '15 minutes')`);
 sql(`INSERT INTO v2_voice.callback_return_routes(tenant_id,binding,queue_id,identity_id,target)
 VALUES(${t},${b},${q},${subject},${target});`);
 test(`v2_voice.callback_service_recipient(${t},${b},${q})`,undefined,"f");
 const seed=`BEGIN; INSERT INTO v2_workflow.workflows (tenant_id,id,name,channel,role,head,active)
 VALUES (${t},${wf},'Callback Service','voice','standard',1,1);
 INSERT INTO v2_workflow.revisions(tenant_id,workflow_id,number,digest,snapshot,author_id)
 VALUES(${t},${wf},1,repeat('a',64),${dh},${h});
 INSERT INTO v2_workflow.publications (tenant_id,workflow_id,number,previous,author_id) VALUES (${t},${wf},1,0,${h});
 INSERT INTO v2_voice.workflow_bindings(tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled)
 VALUES(${t},${b},${q},${wf},1,repeat('a',64),${dh},true,true);
 SET LOCAL app.current_tenant=${t};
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
 const cutoff="'"+sql(`SELECT deadline FROM v2_voice.callback_reservations`)+"'";
 sql(`INSERT INTO v2_voice.callback_station_claims(tenant_id,attempt_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,token_digest,deadline,issued_at)
 VALUES(${t},${a},${r},${b},${q},${boot},${core},${o},${dh},${cutoff},clock_timestamp());
 INSERT INTO v2_voice.callback_joined_attempts(tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at)
 VALUES(${t},${a},${sl},${rl},1,clock_timestamp(),clock_timestamp());`);
 test(`count(*) FROM v2_voice.callback_service_poll(${t},${s},${w}) WHERE target=${target}`,worker,"1");
 const args=`${t},${s},${w},${a},1`;
 test(`v2_voice.callback_service_intent(${args})`,worker);
 test(`v2_voice.callback_service_intent(${args})`,worker,"f");
 test(`v2_voice.callback_service_consume(${args},${sl},${rl},${core},${target},now())`,receiver,"f");
 test(`v2_voice.callback_service_consume(${args},${sl},${rl},${core},${target},${cutoff})`,receiver);
 test(`v2_voice.callback_service_consume(${args},${sl},${rl},${core},${target},${cutoff})`,receiver,"f");
 test(`v2_voice.callback_service_authorized(${args})`,receiver);
 sql("UPDATE v2_routing.agent_state SET available=false");
 test(`v2_voice.callback_service_authorized(${args})`,receiver,"f");
 test(`v2_voice.callback_service_unknown(${args})`,worker);
 test(`v2_voice.callback_service_reconcile(${t},${s})`,worker,"unknown");
 test(`v2_voice.callback_service_state(${t},${s},'drain')`);
 test(`v2_voice.callback_service_state(${t},${s},'revoke')`,undefined,"f");
 test(`count(*) FROM v2_voice.callback_service_poll(${t},${s},${w})`,worker,"0");
 sql(`BEGIN; UPDATE v2_voice.callback_joined_attempts SET station_terminal_seq=2,station_terminal_at=now(),recipient_terminal_seq=3,recipient_terminal_at=now(),final_outcome='no-bridge',finalized_at=now();
 UPDATE v2_voice.callback_station_claims SET settled_at=now(),settlement_kind='station-terminal',station_leg=${sl},evidence_at=now();COMMIT;`);
 test(`v2_voice.callback_service_reconcile(${t},${s})`,worker,"settled");
 test(`v2_voice.callback_service_state(${t},${s},'revoke')`);
 console.log("PASS C14");
}finally{docker(["rm","-f",id])}
