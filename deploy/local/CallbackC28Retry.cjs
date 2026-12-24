"use strict";
// Pin the invoker guard, attached trigger and every earlier receipt.
const fs=require("node:fs"),assert=require("node:assert/strict");
const S=require("./Release-State.cjs"),op=require("./Install-CallbackService.cjs");
const gate=require("./CallbackServiceSchema.cjs"),c26=require("./CallbackC26.cjs"),c28=require("./CallbackC28.cjs");
const expected="2b4843e6a6af08ad888b4c5b55477b2b09cb55bbd523240b2cb77d644fc8b393";
const marker="v2_voice.callback_retry_c28_release";
function source(){
 const ddl=fs.readFileSync("internal/voice/callback_retry_v2.sql","utf8").replaceAll("\r\n","\n");
 assert.ok(!/^\s*(?:\\|(?:COMMIT|ROLLBACK|BEGIN)\s*;)/im.test(ddl));
 return ddl;
}
const catalog=`(SELECT sha256(convert_to(pg_get_functiondef(p.oid)||p.proowner::text||coalesce(p.proacl::text,'')||
 pg_get_triggerdef(t.oid),'UTF8')) FROM pg_proc p JOIN pg_trigger t ON t.tgfoid=p.oid
 WHERE p.oid='v2_routing.guard_callback_offer_reservation_work()'::regprocedure AND NOT p.prosecdef
 AND NOT has_function_privilege('public',p.oid,'EXECUTE') AND t.tgenabled='O'
 AND t.tgrelid='v2_routing.interactions'::regclass AND t.tgname='guard_callback_offer_reservation_work')`;
const verify=`DO $$ BEGIN IF NOT EXISTS(SELECT FROM ${marker} WHERE version=1 AND sha256='${expected}' AND body=${catalog})
 THEN RAISE EXCEPTION 'C28 retry guard mismatch'; END IF; END $$;`;
function main(action){
 S.guard();
 assert.ok(["status","rehearse","install"].includes(action)&&process.argv.length<=3);
 const ddl=source();assert.equal(S.hash(ddl),expected);
 c28.main("status");
 const exists=()=>S.sql("SELECT to_regclass('"+marker+"') IS NOT NULL")==="t";
 const inspect=action==="status",rollback=action!=="install",installed=exists();
 if(inspect)assert.ok(installed);
 const before=inspect?null:gate.snapshot();
 const idle=inspect?"":gate.locked+c26.idle+`DO $$ BEGIN IF EXISTS(SELECT FROM v2_voice.callback_connected_authority_v2)
 THEN RAISE EXCEPTION 'active connected authority'; END IF; END $$;`;
 const install=ddl+`
 CREATE TABLE ${marker}(version integer PRIMARY KEY CHECK(version=1),sha256 text NOT NULL,body bytea NOT NULL);
 REVOKE ALL ON ${marker} FROM PUBLIC;
 INSERT INTO ${marker} VALUES(1,'${expected}',${catalog});`;
 const base=op.checkReceipt(gate.approved)+c26.successor()+require("./CallbackC27.cjs").verify+c28.verify;
 op.transaction(idle+base+(installed?"":install)+verify+base,rollback);
 assert.equal(exists(),installed||!rollback);
 if(before)assert.deepEqual(gate.snapshot(),before);
 return {action,at:new Date(),installed:exists(),sha256:expected,changed:!installed&&!rollback};
}
module.exports={source,main,verify};
if(require.main===module)try{console.log(JSON.stringify(main(process.argv[2]||"status")))}
catch(e){console.error("C28 retry refused",e.stack?.match(/\w+\.cjs:\d+/g),e.message?.startsWith("kubectl")?e.message.slice(0,170):"validation failed");process.exitCode=1}
