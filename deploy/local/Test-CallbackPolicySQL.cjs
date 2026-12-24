"use strict";
// Schema only. Use synthetic wrap evidence and a network-disabled temporary PG.
const {k,sql}=require("./Release-State.cjs");
const fs=require("node:fs"),assert=require("node:assert/strict");
const {spawnSync}=require("node:child_process");
const raw=f=>fs.readFileSync(f,"utf8");
const schema=k(["exec","postgres-0","--","pg_dump","--schema-only","-U","v2_bootstrap","poutine_v2"]);
const roles=sql("SELECT 'CREATE ROLE '||quote_ident(rolname)||' NOLOGIN NOINHERIT;' FROM pg_roles WHERE rolname ~ '^v2_[a-z0-9_]+$' AND rolname<>'v2_bootstrap'");
const docker=(args,input)=>{
 const p=spawnSync("docker",["--context","desktop-linux",...args],{input,encoding:"utf8",windowsHide:true,timeout:60000,maxBuffer:16<<20});
 if(p.status!==0)throw Error(p.stderr.slice(-750));return p.stdout.trim();
};
const image="postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94";
const id=docker(["run","--pull=never","--network=none","--tmpfs","/var/lib/postgresql/data","-e","POSTGRES_USER=v2_bootstrap","-e","POSTGRES_DB=poutine_v2","-e","POSTGRES_HOST_AUTH_METHOD=trust","-d",image]);
assert.match(id,/^[a-f0-9]{64}$/);
try{
 docker(["exec",id,"sh","-ec","until pg_isready -q -h 127.0.0.1 -U v2_bootstrap; do sleep .2; done"]);
 const test=(input,...args)=>docker(["exec","-i",id,"psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1",...args],input);
 test(roles+"\n"+schema);
 const clone=test("SELECT system_identifier FROM pg_control_system()");
 const migrate=raw("deploy/local/CallbackPolicy.sql");
 // Rehearse the historical migration only on its original predecessor.
 // Roll back the whole rehearsal so subsequent assertions use the current schema.
 if(test("SELECT to_regclass('v2_voice.callback_private_release') IS NOT NULL")==="t"){
   const embedded=sql=>sql.replace(/^BEGIN;/m,"").replace(/^COMMIT;/m,"RESET ROLE;");
   test(`BEGIN; DO $$ BEGIN
    EXECUTE replace(pg_get_functiondef('v2_voice.append_installed_callback_deferral(uuid,uuid,uuid,bigint,text,uuid,timestamptz)'::regprocedure),
    $q$(q.recipient_kind='local_fixture' OR (q.recipient_kind='private_sip' AND session_user='v2_callback_native_witness'
 AND p_source_kind IN ('no_answer','platform_fault') AND p_source_key=p_attempt))$q$,$q$q.recipient_kind='local_fixture'$q$);
   END $$;
   ${embedded(migrate)}
   ${embedded(raw("deploy/local/Rollback-CallbackDelay.sql"))}
   ${embedded(migrate)}
   ROLLBACK;`);
 }else{
   test(migrate);test(raw("deploy/local/Rollback-CallbackDelay.sql"));test(migrate);
 }
 test(raw("deploy/voice/callback332/Seed-DisposableCallLaterChrome.sql"),"-v","clone_system_id="+clone,"-v","qa_salt="+"55".repeat(16),"-v","qa_password_hash="+"33".repeat(32),"-v","qa_session_hash="+"11".repeat(32));
 const t=n=>"333a0000-0000-0000-0000-0000000000"+String(n).padStart(2,"0");
 const policy=JSON.stringify({revision:1,queues:[{queueId:t(4),allowCustomTime:true}],customTimeAgents:[t(3)]});
 test(`INSERT INTO v2_operations.supervisor_queues VALUES('${t(1)}','${t(3)}','${t(4)}');
 SET SESSION AUTHORIZATION v2_routing; SET app.current_tenant='${t(1)}';
 INSERT INTO v2_routing.callback_policy(tenant_id,revision,actor_id,policy) VALUES('${t(1)}',1,'${t(3)}','${policy}');`);
 const apply=`SET SESSION AUTHORIZATION v2_routing; SET app.current_tenant='${t(1)}';
 BEGIN; SET LOCAL app.callback_delay_minutes='13';
 SELECT outcome,extract(epoch FROM due_at-deferred_at)::int FROM v2_voice.installed_apply_callback_call_later(
 '${t(1)}','${t(31)}','${t(3)}','${t(25)}','${t(15)}',5,decode(repeat('11',32),'hex'),'${t(35)}'); COMMIT;`;
 assert.equal(test(apply),"stored|780");
 assert.equal(test(apply),"replayed|780");
 test(`INSERT INTO v2_routing.callback_pauses(tenant_id,interaction_id,queue_id,revision,reason_kind,reason_label,note,deferred_at,due_at)
 SELECT tenant_id,interaction_id,queue_id,deferred_revision,'legacy','customer_requested','private',occurred_at,due_at FROM v2_voice.callback_local_deferral_episodes;`);
 const query=raw("internal/operations/callback_pauses.go").split("tx.QueryContext(ctx, \`")[1].split("\` + filter")[0].split("\`+filter")[0].replace("$1","'"+t(1)+"'")+"i.state='callback_deferred'";
 const read=id=>test(`SET ROLE v2_ops_supervisor; SET app.current_tenant='${t(1)}'; SET app.current_supervisor='${id}'; ${query};`);
 assert.match(read(t(3)),/customer_requested\|private/);assert.equal(read(t(9)),"");
 console.log("PASS migration rollback, custom delay, exact replay and supervisor scope");
}finally{docker(["rm","-fv",id])}
