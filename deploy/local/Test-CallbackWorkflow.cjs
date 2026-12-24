"use strict";
// Uses installed schema only in a disposable PostgreSQL container.
// Synthetic callbacks only. No endpoint enrollment, provider or outbound effects.
const path=require("node:path");
process.chdir(path.resolve(__dirname,"../.."));
const {randomBytes,randomUUID}=require("crypto"),A=require("assert/strict"),fs=require("fs");
const docker=(args,input)=>{
 const p=require("node:child_process").spawnSync("docker",["--context","desktop-linux",...args],
   {input,encoding:"utf8",timeout:30000,windowsHide:true});
 if(p.status!==0)throw Error("C26 isolated PostgreSQL: "+p.stderr.split("ERROR:").pop().slice(0,640));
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
 if(sql("SELECT to_regrole('v2_callback_variable_lifecycle') IS NULL")==="t"){
   const migration=read("voice/callback_private_workflow");
   sql("BEGIN;"+migration+"\nROLLBACK;");
   sql("BEGIN;"+migration+"\nCOMMIT;");
 }
 if(sql("SELECT to_regprocedure('v2_workflow.validate_alert_weekly(jsonb)') IS NULL")==="t"){
   const hours=read("voice/callback_private_hours");
   sql("BEGIN;"+hours+"\nROLLBACK;");
   sql("BEGIN;"+hours+"\nCOMMIT;");
 }
 const weekly=(start,end)=>"'"+JSON.stringify({zone:"America/New_York",intervals:[{day:7,start,end}]})+"'::jsonb";
 const windowAt=(start,end,at)=>"v2_workflow.callback_alert_window("+weekly(start,end)+",'"+at+"','2026-01-01Z','2027-01-01Z')";
 A.equal(sql(`SELECT v2_workflow.validate_alert_weekly(${weekly("01:00","24:00")}),
 v2_workflow.validate_alert_weekly(${weekly("10:00","09:00")}),
 ${windowAt("02:00","04:00","2026-03-08 07:15Z")} IS NULL,
 ${windowAt("01:00","03:00","2026-11-01 05:30Z")} IS NULL,
 ${windowAt("01:00","03:00","2026-11-01 06:30Z")} IS NOT NULL,
 ${windowAt("01:00","03:00","2026-11-01 08:00Z")} IS NULL;`),"t|f|t|t|t|t");
 const night={zone:"UTC",intervals:[{day:7,start:"22:00",end:"02:00",overnight:true}]};
 const invalid={...night,intervals:[...night.intervals,{day:1,start:"01:59",end:"03:00"}]};
 const holiday={...night,holidays:["2026-12-28"]};
 const nightEnd=(w,at)=>"SELECT (v2_workflow.callback_alert_window('"+JSON.stringify(w)+"','"+at+"','2026-01-01Z','2027-01-01Z'))[2]";
 A.equal(sql(`SET TIME ZONE 'UTC';SELECT v2_workflow.validate_alert_weekly('${JSON.stringify(night)}'),
 v2_workflow.validate_alert_weekly('${JSON.stringify(invalid)}'),
 v2_workflow.validate_alert_weekly('${JSON.stringify({...night,holidays:["2026-02-30"]})}'),
 (${nightEnd(night,"2026-12-27 23:45Z")})-interval '15 min'='2026-12-28 01:45Z',
 (${nightEnd(night,"2026-12-28 00:15Z")})='2026-12-28 02:00Z',
 (${nightEnd(holiday,"2026-12-27 23:45Z")})='2026-12-28 00:00Z',
 (${nightEnd(holiday,"2026-12-28 00:15Z")}) IS NULL;`),"t|f|f|t|t|t|t");
 const dh="sha256('h'::bytea)";
 const subject="'"+randomUUID()+"'";
 const [t,q,b,h,o,core,wf]=Array.from({length:7},()=>"'"+randomUUID()+"'");
 sql(`INSERT INTO v2_identity.tenants VALUES(${t},'tenant','tenant',sha256('h'::bytea),true);
 INSERT INTO v2_identity.users VALUES(${t},${h},'x','x','agent',${dh},${dh},true);
 INSERT INTO v2_identity.sessions VALUES(${t},${dh},${h},now()+interval '10 minutes');
 INSERT INTO v2_routing.queues VALUES(${t},${q},'q');
 INSERT INTO v2_routing.queue_members VALUES(${t},${q},${h});
 INSERT INTO v2_routing.agent_state(tenant_id,agent_id,available) VALUES(${t},${h},true);
 INSERT INTO v2_voice.bindings(tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations) VALUES(${t},${q},${b},true,true,true,true,true);
 INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at) VALUES(${t},${b},${q},${o},clock_timestamp());
`);
 sql(`BEGIN; INSERT INTO v2_workflow.workflows (tenant_id,id,name,channel,role,head,active)
 VALUES (${t},${wf},'Callback Service','voice','standard',1,1);
 INSERT INTO v2_workflow.revisions(tenant_id,workflow_id,number,digest,snapshot,author_id)
 VALUES(${t},${wf},1,repeat('a',64),${dh},${h});
 INSERT INTO v2_workflow.publications (tenant_id,workflow_id,number,previous,author_id) VALUES (${t},${wf},1,0,${h});
 INSERT INTO v2_voice.workflow_bindings(tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled)
 VALUES(${t},${b},${q},${wf},1,repeat('a',64),${dh},true,true);
 COMMIT;`);
 const [i,f,req,call]=Array.from({length:4},()=>"'"+randomUUID()+"'");
 const seed=`BEGIN; SET LOCAL app.current_tenant=${t};
 INSERT INTO v2_voice.calls (tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg,callback_identity)
 VALUES(${t},${b},${q},${call},${o},'parked',now()+interval '1 minute',${core},gen_random_uuid(),${subject});
 INSERT INTO v2_routing.interactions(tenant_id,id,queue_id,external_id,subject,state,enqueued_at,voice_deadline)
 VALUES(${t},${f},${q},'voice:'||${call},'Local voice call','callback_converted',now(),now()+interval '1 minute');
 INSERT INTO v2_routing.interactions(tenant_id,id,queue_id,external_id,subject,state,enqueued_at,revision,assigned_agent_id,work_kind,callback_source_id)
 VALUES(${t},${i},${q},'callback:'||${req},'Local queue callback','callback_reserved',now(),3,${h},'callback',${f});
 INSERT INTO v2_voice.callback_requests(tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at)
 VALUES(${t},${req},${call},${b},${q},${f},${i},'local_fixture',clock_timestamp(),clock_timestamp());
 INSERT INTO v2_workflow.alert_watches(tenant_id,task_id) VALUES(${t},${i});
 INSERT INTO v2_workflow.callback_variable_policy VALUES(${t},2,7,19);
 SET LOCAL ROLE v2_routing;
 INSERT INTO v2_workflow.callback_variables(tenant_id,task_id,variables)
 VALUES(${t},${i},'{"pin":{"secure":true,"kind":"digits","ciphertext":"secret"},"step":1}');
 RESET ROLE; COMMIT;`;
 sql(seed);
 const vars="v2_workflow.callback_variables", watches="v2_workflow.alert_watches";
 A.equal(sql(`BEGIN;SET LOCAL app.current_tenant=${t};
 INSERT INTO v2_routing.callback_pauses(tenant_id,interaction_id,queue_id,revision,reason_kind,reason_id,reason_label,note,deferred_at,due_at)
 VALUES(${t},${i},${q},4,'free_text',NULL,'private reason','private note',now(),now()+interval '1 minute'),
       (${t},${i},${q},5,'registry',gen_random_uuid(),'Approved','private note',now(),now()+interval '1 minute');
 SET LOCAL ROLE v2_callback_alert;
 SELECT has_any_column_privilege(current_user,'v2_routing.callback_pauses','SELECT'),
        has_function_privilege(current_user,'v2_workflow.purge_callback_variables(uuid)','EXECUTE'),
        has_function_privilege(current_user,'v2_workflow.expire_callback_variables()','EXECUTE');
 SELECT reason_kind,reason_label FROM v2_workflow.callback_alert_reasons ORDER BY revision;
 SET LOCAL app.current_tenant='${randomUUID()}';
 SELECT count(*) FROM v2_workflow.callback_alert_reasons;
 SET LOCAL ROLE v2_routing;
 SELECT has_function_privilege(current_user,'v2_workflow.purge_callback_variables(uuid)','EXECUTE');
 RESET ROLE; SET LOCAL app.current_tenant=${t};
 DELETE FROM ${watches};SET LOCAL ROLE v2_callback_alert;
 SELECT count(*) FROM v2_workflow.callback_alert_reasons;
 ROLLBACK;`),"f|f|f\nfree_text|\nregistry|Approved\n0\nf\n0");
 A.equal(sql(`SELECT variables='{"pin":{"secure":true,"kind":"digits"},"step":1}'::jsonb FROM ${vars}`),"t");
 A.equal(sql(`BEGIN;SET LOCAL ROLE v2_callback_alert;SET LOCAL app.current_tenant='${randomUUID()}'; SELECT count(task_id) FROM ${vars};ROLLBACK;`),"0");
 A.equal(sql(`BEGIN;SET LOCAL ROLE v2_callback_alert;SET LOCAL app.current_tenant=${t};
 UPDATE ${vars} SET variables='{"pin":"secret","step":2}';
 SELECT variables='{"pin":{"secure":true,"kind":"digits"},"step":2}'::jsonb FROM ${vars}; COMMIT;`),"t");
 sql("UPDATE v2_workflow.callback_variable_policy SET position_threshold=9, wait_minutes=27;");
 A.equal(sql(`SELECT remembered_position,remembered_wait,defaults_source FROM ${vars}`),"7|19|tenant");
 A.equal(sql(`BEGIN;SELECT v2_workflow.purge_callback_variables(gen_random_uuid());
 SELECT v2_workflow.purge_callback_variables(${t});
 SELECT count(*) FROM ${watches};ROLLBACK;`),"0\n1\n0");
 const [alert,rule,schedule]=Array.from({length:3},()=>"'"+randomUUID()+"'");
 const lock=`v2_workflow.lock_alert_reference(${t},${i},${rule},${alert},1,${schedule},1,repeat('d',64),${b})`;
 A.equal(sql(`BEGIN; SET LOCAL app.current_tenant=${t};
 INSERT INTO v2_workflow.workflows(tenant_id,id,name,channel,role,head,active)
 VALUES (${t},${alert},'Test digital alert','digital','callbackAlert',1,1);
 INSERT INTO v2_workflow.revisions(tenant_id,workflow_id,number,digest,snapshot,author_id)
 VALUES(${t},${alert},1,repeat('d',64),${dh},${h});
 INSERT INTO v2_workflow.publications(tenant_id,workflow_id,number,previous,author_id)
 VALUES(${t},${alert},1,0,${h});
 UPDATE ${vars} SET variables=variables||jsonb_build_object('flow',${alert}::text);
 SET LOCAL ROLE v2_routing;
 INSERT INTO v2_workflow.alert_hours VALUES(${t},${schedule},1,now()-interval '1 hour',now()+interval '1 hour',true);
 INSERT INTO v2_workflow.alert_rules(tenant_id,binding,id,trigger_kind,threshold,workflow_id,revision,schedule_id,schedule_revision,enabled)
 VALUES(${t},${b},${rule},'position',3,${alert},1,${schedule},1,true);
 UPDATE v2_workflow.alert_rules SET use_defaults=true,workflow_threshold=5,campaign_threshold=6,workflow_variable='flow';
 SET LOCAL ROLE v2_callback_alert;
 SELECT ${lock};
 INSERT INTO v2_workflow.alert_fires (tenant_id,task_id,rule_id,episode,threshold,intent,waiting_revision)
 VALUES(${t},${i},${rule},0,3,repeat('a',64),1);
 RESET ROLE;
 UPDATE v2_workflow.alert_hours SET weekly=jsonb_build_object('zone','UTC','intervals',
 jsonb_build_array(jsonb_build_object('day',extract(isodow FROM (now() AT TIME ZONE 'UTC')::date+3),'start','00:00','end','24:00')));
 SET LOCAL ROLE v2_callback_alert;
 INSERT INTO v2_workflow.alert_fires (tenant_id,task_id,rule_id,episode,threshold,intent,waiting_revision)
 VALUES(${t},${i},${rule},0,2,repeat('b',64),1);
 SELECT count(*) FROM v2_workflow.alert_fires;
 RESET ROLE;
 UPDATE v2_workflow.alert_hours SET weekly=NULL;
 UPDATE v2_workflow.alert_rules SET minutes_before_close=90;
 SET LOCAL ROLE v2_callback_alert;
 INSERT INTO v2_workflow.alert_fires (tenant_id,task_id,rule_id,episode,threshold,intent,waiting_revision)
 VALUES(${t},${i},${rule},0,2,repeat('c',64),1);
 SELECT count(*) FROM v2_workflow.alert_fires;
 SELECT coalesce(r.workflow_threshold,r.campaign_threshold,cv.remembered_position)
 FROM v2_workflow.alert_rules r JOIN ${vars} cv ON r.tenant_id=cv.tenant_id
 JOIN v2_workflow.workflows w ON w.tenant_id=r.tenant_id AND CASE WHEN cv.variables ? r.workflow_variable
 THEN w.id::text=cv.variables->>r.workflow_variable ELSE (w.id,w.active)=(r.workflow_id,r.revision) END;
 SET LOCAL app.current_tenant='${randomUUID()}';SELECT ${lock} IS NULL;
 ROLLBACK;`),"t\n1\n1\n5\nt");
 for(const [policy,age,want] of [[true,1,0],[true,3,1],[false,13,0],[false,15,1]]){
   A.equal(sql(`BEGIN; ${policy?"":"DELETE FROM v2_workflow.callback_variable_policy;"}
     UPDATE ${vars} SET created_at=now()-interval '${age} days';
     SET LOCAL ROLE v2_routing;SELECT v2_workflow.expire_callback_variables();
     RESET ROLE; SELECT (SELECT count(*) FROM ${vars}),(SELECT count(*) FROM ${watches});ROLLBACK;`),
     want+"\n"+(1-want)+"|"+(1-want));
 }
 A.equal(sql(`BEGIN;UPDATE v2_routing.interactions SET state='callback_completed',revision=revision+1 WHERE id=${i};
 SELECT (SELECT count(*) FROM ${vars}),(SELECT count(*) FROM ${watches});ROLLBACK;`),"0|0");
 A.equal(sql(`UPDATE v2_voice.callback_requests SET variables_saved=false;
 SELECT (SELECT count(*) FROM ${vars}),(SELECT count(*) FROM ${watches});`),"0|0");
 console.log("PASS recurring hours, overnight margin, holidays, DST, firing margin, callback variable security, tenant isolation, reference fence, overrides, defaults, TTL, purge and failed-store cleanup");
}finally{docker(["rm","-f",id])}


