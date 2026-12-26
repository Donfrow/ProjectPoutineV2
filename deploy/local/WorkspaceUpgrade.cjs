"use strict";
// INT-5 / CAP-1 / HRP-3. Installed local C1 has additional reservation and
// deferral constraints. Never apply the fresh-install interaction definition
// or replace its authority triggers. Use only the reviewed upgrade blocks.
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const read = file => fs.readFileSync(path.resolve(__dirname, file + ".sql"),"utf8").replaceAll("\r\n","\n");
const source = file => read("../../internal/" + file);
function portion(text, first, next) {
  const start = text.indexOf(first), end = next ? text.indexOf(next,start+1) : text.length;
  assert.ok(start>=0 && end>start && start===text.lastIndexOf(first),"Check migration boundary "+first);
  return text.slice(start,end);
}

function changes() {
  const route = source("routing/schema");
  const selected = [
    portion(route,"-- ACD-1/3/6.","CREATE TABLE IF NOT EXISTS v2_routing.agent_state"),
    portion(route,"-- CAP-1/2.","DROP INDEX IF EXISTS v2_routing.agent_one_open_with_callback_reservation"),
    portion(route,"-- INT-5: only the intake receipt","CREATE TABLE IF NOT EXISTS v2_routing.dispositions"),
    portion(route,"GRANT UPDATE(policy_revision","GRANT SELECT, INSERT ON v2_routing.dispositions"),
    portion(route,"-- PostgreSQL coalesces")
  ].join("\n");
  assert.doesNotMatch(selected,/DROP CONSTRAINT|guard_callback|DROP TABLE|DELETE FROM/i);
  const voice = source("voice/schema");
  const owner = [
    portion(source("identity/schema"),"-- Router recovery discovers"),source("identity/consoletenants"),selected,source("identity/lifecycle"),
    source("operations/schema"),source("history/schema"),source("operations/history_grants"),source("quality/schema"),
    portion(voice,"-- WF-4, CB-1. A mixed route","ALTER TABLE v2_voice.bindings DROP CONSTRAINT IF EXISTS binding_transfer_grant"),
    portion(voice,"ALTER TABLE v2_voice.workflow_bindings ADD COLUMN IF NOT EXISTS local_mixed_ivr","CREATE TABLE IF NOT EXISTS v2_voice.workflow_runs"),
    source("identity/phone"),source("identity/console_stations")
  ];
  for(const name of ["tenant-admin","tenant-dial-cleanup","tenant-profile","tenant-variables","station-observation"]) {
    const sql=read(name);
    assert.match(sql,/^BEGIN;$/m);
    assert.match(sql,/COMMIT;\s*$/);
    owner.push(sql.replace(/^BEGIN;$/m,"").replace(/COMMIT;\s*$/,""));
  }
  const ddl=owner.join("\n");
  assert.doesNotMatch(ddl,/^(?:COMMIT|ROLLBACK|BEGIN);/im);
  return "SET LOCAL ROLE v2_schema_owner;\n"+ddl+"\nRESET ROLE;\n";
}

// The appliance permits additional callback tables, indexes and policies.
// Compare existing authoritative constraints, triggers, grants and functions
// inside the migration transaction, before committing any schema change.
const protectedCatalog = `
 SELECT 'constraint',conname,pg_get_constraintdef(oid)
 FROM pg_constraint WHERE conrelid IN ('v2_routing.interactions'::regclass,'v2_routing.outbox'::regclass)
 UNION ALL SELECT tgrelid::regclass::text,tgname,pg_get_triggerdef(oid)||tgenabled::text||pg_get_functiondef(tgfoid)
 FROM pg_trigger WHERE NOT tgisinternal AND tgname LIKE '%callback%'
   AND tgrelid IN ('v2_routing.interactions'::regclass,'v2_routing.outbox'::regclass,'v2_routing.completion_receipts'::regclass)
 UNION ALL SELECT 'relation',c.relname,coalesce(c.relacl::text,'')||c.relrowsecurity::text||c.relforcerowsecurity::text
 FROM pg_class c WHERE relnamespace='v2_voice'::regnamespace AND relname LIKE 'callback%' AND relkind='r'`;
const quiet = `
DO $idle$
BEGIN
 IF to_regclass('v2_voice.callback_local_deferral_due') IS NULL OR
    EXISTS(SELECT FROM v2_voice.callback_local_deferral_due) OR
    EXISTS(SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained) OR
    EXISTS(SELECT FROM v2_identity.sessions WHERE expires_at>now()) OR
    EXISTS(SELECT FROM v2_routing.interactions WHERE state NOT IN
      ('completed','callback_completed','abandoned','voice_timed_out','callback_converted','interrupted','transferred')) OR
    EXISTS(SELECT FROM v2_routing.outbox o WHERE NOT EXISTS(SELECT FROM v2_history.delivery d
      WHERE (d.tenant_id,d.event_id)=(o.tenant_id,o.id))) OR
    EXISTS(SELECT FROM v2_sms.reply_intents WHERE status='queued') OR
    EXISTS(SELECT FROM v2_sms.receipts WHERE kind='message' AND interaction_id IS NULL AND isfinite(next_attempt_at)) OR
    NOT EXISTS(SELECT FROM pg_trigger WHERE tgname='guard_installed_callback_deferral_interaction' AND tgenabled='O') OR
    NOT EXISTS(SELECT FROM pg_trigger WHERE tgname='check_callback_reserved_work' AND tgenabled='O')
 THEN RAISE EXCEPTION 'Expected idle, guarded C1 installation'; END IF;
END $idle$;
`+read("Require-IntakeDrained");

function migration(commit=false){
  const ddl=changes();
  return `BEGIN;
  SET LOCAL client_min_messages=warning;
  SET LOCAL lock_timeout='3s';
  SET LOCAL statement_timeout='25s';
  SELECT pg_advisory_xact_lock(38210,7149);
  LOCK TABLE v2_identity.sessions,v2_voice.bindings,v2_routing.interactions IN SHARE ROW EXCLUSIVE MODE;
  ${quiet}
  CREATE TEMP TABLE prior_contract ON COMMIT DROP AS ${protectedCatalog};
  ${ddl}
  ${commit?"":ddl}
  DO $verify$
  BEGIN
   IF EXISTS(TABLE prior_contract EXCEPT (${protectedCatalog})) OR
      has_column_privilege('v2_routing','v2_routing.outbox','id','INSERT') OR
      has_column_privilege('v2_routing','v2_routing.intake_outbox','history_sequence','INSERT,UPDATE') OR
      has_column_privilege('v2_routing','v2_routing.intake_outbox','event_id','INSERT') OR
      has_table_privilege('v2_ops_reporting','v2_identity.login_aliases','SELECT') OR
      NOT has_function_privilege('v2_ops_reporting','v2_routing.report_people_v1(text,uuid)','EXECUTE')
   THEN RAISE EXCEPTION 'Check installed authorization and callback contracts'; END IF;
  END $verify$;
  SET LOCAL ROLE v2_workflow;
  SELECT count(*) FROM v2_workflow.variable_kinds_v1();
  SET LOCAL ROLE v2_tenant_admin;
  SELECT count(*) FROM v2_workflow.variable_graphs_v1(NULL);
  SET LOCAL ROLE v2_ops_reporting;
  SELECT count(*) FROM v2_routing.report_people_v1('probe',NULL);
  RESET ROLE;
  SELECT 'verified';
  ${commit?"COMMIT":"ROLLBACK"};`;
}
function runMigration(s,commit=false){
  // Buffer the SQL first so kubectl finishes transmitting even if psql
  // rejects an early prerequisite. The input contains only schema DDL.
  const sql=migration(commit);
  const command='ddl=$(cat); printf "%s\\n" "$ddl" | psql -XqAtw -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1';
  const result=s.k(["exec","-i","postgres-0","--","sh","-ec",command],sql);
  assert.ok(result.endsWith("verified"));
  return s.hash(sql);
}
module.exports={migration,quiet,runMigration};
if(require.main===module){
  const s=require("./Release-State.cjs");
  s.guard();
  runMigration(s);
  console.log("Guarded workspace schema rehearsed twice and rolled back.");
}
