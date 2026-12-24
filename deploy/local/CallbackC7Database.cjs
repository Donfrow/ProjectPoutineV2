"use strict";
// No installed row data except these public release digests. PostgreSQL
// recreates marker timestamps in the disposable database.
const assert=require("node:assert/strict");
const {k,sql:read}=require("./Release-State.cjs");
const markers=[
 ["v2_voice.callback_sealed_enrollment_promotion_install","wrapper_sha256,preparation_sha256,promotion_sha256"],
 ["v2_voice.callback_sealed_browser_station_install","wrapper_sha256,intent_sha256,link_sha256"],
 ["v2_voice.callback_sealed_browser_binding_install","wrapper_sha256,epoch_sha256,catalog_sha256"],
 ["v2_voice.callback_sealed_station_activation_install","wrapper_sha256,inputs_sha256,catalog_sha256"],
 ["v2_voice.callback_sealed_station_install","wrapper_sha256,module_sha256"],
 ["v2_voice.callback_sealed_receiver_readiness_install","wrapper_sha256,defs_sha256"],
 ["v2_voice.callback_sealed_physical_install","wrapper_sha256,inputs_sha256,catalog_sha256"],
 ["v2_routing.callback_delivery_compatibility_install","wrapper_sha256,checks_sha256,guard_sha256"]
];
function clone(sql){
 const identity="SELECT system_identifier FROM pg_control_system()";
 const installed=read(identity);
 assert.match(installed,/^[0-9]{15,20}$/);
 const target=String(sql(identity+" WHERE current_user='v2_bootstrap' AND current_database()='poutine_v2' AND to_regnamespace('v2_voice') IS NULL;")).trim();
 assert.match(target,/^[0-9]{15,20}$/);
 assert.notEqual(target,installed);
 const roles=read(`SELECT rolname FROM pg_roles WHERE rolname ~ '^v2_[a-z0-9_]+$' AND rolname<>'v2_bootstrap'
 ORDER BY rolname`).split(/\r?\n/);
 assert.ok(roles.includes("v2_callback_alert")&&roles.includes("v2_routing"));
 const create=roles.map(name=>{
   assert.match(name,/^v2_[a-z0-9_]{1,60}$/);
   return "CREATE ROLE "+name+" NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;";
 });
 const rows=read(markers.map(([table,cols])=>"SELECT "+cols+" FROM "+table+" WHERE version=1").join(";")).split(/\r?\n/);
 assert.equal(rows.length,markers.length);
 const inserts=markers.map(([table,cols],index)=>{
   const values=rows[index].split("|");
   assert.equal(values.length,cols.split(",").length);
   assert.ok(values.every(v=>/^[0-9a-f]{64}$/.test(v)));
   return "INSERT INTO "+table+" (version,"+cols+") VALUES (1,'"+values.join("','")+"');";
 });
 const ddl=k(["exec","postgres-0","--","pg_dump","--schema-only","--no-comments","--no-subscriptions","--no-publications",
    "--no-password","--lock-wait-timeout=2s","-U","v2_bootstrap","-d","poutine_v2"]);
 if(!ddl.includes("CREATE SCHEMA v2_voice;")||/^(COPY |INSERT INTO |CREATE DATABASE |DROP DATABASE |CREATE USER MAPPING |\\(?!restrict |unrestrict ))/m.test(ddl))
   throw Error("Unexpected C7 schema dump");
 sql([`BEGIN;
 DO $$ BEGIN
 IF current_user<>'v2_bootstrap' OR current_database()<>'poutine_v2' OR
 (SELECT system_identifier::text FROM pg_control_system())<>'${target}' OR to_regnamespace('v2_voice') IS NOT NULL
 THEN RAISE EXCEPTION 'Not the empty C7 clone'; END IF; END $$;`,
   ...create,"GRANT v2_callback_alert TO v2_routing WITH INHERIT FALSE, SET TRUE;",ddl,...inserts,"COMMIT;"].join("\n"));
 const [wrapper,preparation,promotion]=rows[0].split("|");
 return {wrapper,preparation,promotion};
}
module.exports={clone};
