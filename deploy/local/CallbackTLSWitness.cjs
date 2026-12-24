"use strict";
// Verify the exact predecessor and all six sealed logins before changing HBA.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const S=require("./Release-State.cjs"),base=require("./CallbackTLS.cjs");
const script=fs.readFileSync(path.join(__dirname,"CallbackTLSWitness.sh"),"utf8").replaceAll("\r\n","\n");
const version=S.hash(base.version+"\n"+script+"\n"+fs.readFileSync(__filename,"utf8").replaceAll("\r\n","\n"));
const cache=base.file("witness-rehearsal-"+version+".json");
const receipt=base.file("witness.json");
const extendedRoles=["v2_callback_native_witness","v2_callback_browser_link_control","v2_callback_browser_link_runtime","v2_callback_station_service_executor"];
function exercise({sh,sys,restart,call,receipt}){
 const change=action=>sh(script,action,"rehearsal",sys,receipt.manifest);
 sh("psql -XqAtw -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 -c '"+extendedRoles.map(role=>"CREATE ROLE "+role+" NOLOGIN NOINHERIT;").join(" ")+"'");
 const hash=change("install");
 assert.match(hash,/^[a-f0-9]{64}$/);
 assert.equal(change("install"),hash);
 assert.deepEqual(base.proof(call("verify-witness")),receipt);
 restart();
 assert.deepEqual(base.proof(call("verify-witness")),receipt);
 sh(`
 for role in ${extendedRoles.join(" ")}; do
 export PGPASSWORD=$(openssl rand -hex 32)
 psql -XqAtw -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 -c "ALTER ROLE $role LOGIN PASSWORD '$PGPASSWORD'"
 export PGHOSTADDR=127.0.0.1 PGHOST=postgres.projectpoutine-v2.svc.cluster.local PGSSLMODE=verify-full PGSSLROOTCERT="$PGDATA/callback-tls-v1/ca.crt"
 [ "$(psql -XqAtw -U "$role" -d poutine_v2 -c 'SELECT ssl FROM pg_stat_ssl WHERE pid=pg_backend_pid()')" = t ]
 if PGSSLMODE=disable psql -XqAtw -U "$role" -d poutine_v2 -c 'SELECT 1' 2>/dev/null; then exit 1; fi
 unset PGHOSTADDR PGHOST PGSSLMODE PGSSLROOTCERT PGPASSWORD
 psql -XqAtw -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 -c "ALTER ROLE $role NOLOGIN PASSWORD NULL"
 done`);
 assert.notEqual(change("rollback"),hash);
 restart();
 assert.deepEqual(base.proof(call("verify")),receipt);
}
function main(mode){
 assert.equal(process.argv.length,3);
 if(mode==="rehearse"){
  fs.mkdirSync(base.home,{recursive:true});
  const report={...base.rehearse(exercise),overlay:version,witnessLogin:true,privateStationLogins:true,overlayRollback:true};
  fs.writeFileSync(cache,JSON.stringify(report)+"\n",{flush:true});
  return report;
 }
 assert.ok(["install","rollback","preflight"].includes(mode));
 const rehearsal=JSON.parse(fs.readFileSync(cache));
 assert.ok(rehearsal.overlay===version&&rehearsal.witnessLogin&&rehearsal.overlayRollback&&Date.now()-Date.parse(rehearsal.at)<86400000);
 const before=base.gate();
 const c15=JSON.parse(fs.readFileSync(base.file("installed.json")));
 const verify=extended=>assert.deepEqual(base.proof(base.live(extended?"verify-witness":"verify")),c15.proof);
 const change=action=>S.k(["exec","-i","postgres-0","--","gosu","postgres","sh","-es","--",action,"installed","7714077369538420775",c15.proof.manifest],script);
 if(mode==="rollback"){
  change("rollback");
  verify(false);
  if(fs.existsSync(receipt))fs.renameSync(receipt,receipt+".restored-"+Date.now());
  return {restored:true};
 }
 verify(false);
 assert.ok(!fs.existsSync(receipt));
 assert.equal(S.sql(`SELECT count(*) FROM pg_authid r WHERE rolname IN ('v2_callback_service_worker','v2_callback_service_receiver','${extendedRoles.join("','")}')
 AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
 AND rolpassword IS NULL AND NOT EXISTS(SELECT FROM pg_auth_members WHERE r.oid IN (member,roleid))
 AND NOT EXISTS(SELECT FROM pg_stat_activity WHERE usename=r.rolname)`),"6");
 assert.equal(S.sql(`SELECT count(*) FROM pg_roles r WHERE rolname='v2_callback_native_witness' AND NOT rolcanlogin
 AND has_function_privilege(r.oid,'v2_voice.private_station_guard(uuid,uuid,uuid,uuid,uuid)','EXECUTE')
 AND has_function_privilege(r.oid,'v2_voice.observe_private_station(uuid,uuid,uuid,uuid,uuid,text,uuid,uuid,bigint,timestamptz,timestamptz)','EXECUTE')
 AND NOT has_function_privilege(r.oid,'v2_voice.callback_service_intent(uuid,uuid,uuid,uuid,bigint)','EXECUTE')`),"1");
 if(mode==="preflight")return {before,ready:true};
 try{
  const hash=change("install");
  assert.match(hash,/^[a-f0-9]{64}$/);
  verify(true);
  assert.deepEqual(base.gate(),before);
  const result={at:new Date(),version,hash,manifest:c15.proof.manifest};
  fs.writeFileSync(receipt,JSON.stringify(result)+"\n",{flag:"wx",flush:true});
  return result;
 }catch(e){
  change("rollback");
  verify(false);
  throw e;
 }
}
try{console.log(JSON.stringify(main(process.argv[2])))}catch(e){
 console.error("C15a failed",e.stack?.match(/CallbackTLS\w*.cjs:\d+/g));
 if(process.argv[2]==="rehearse")console.error(e.stderr?.slice(-400));
 process.exitCode=1;
}
