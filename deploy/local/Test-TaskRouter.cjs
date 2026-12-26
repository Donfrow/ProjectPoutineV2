"use strict";
// Run with node deploy/local/Test-TaskRouter.cjs from a warmed Go checkout.
// All servers share a loopback-only namespace. Nothing connects to the installed stack.
const {execFileSync} = require("node:child_process");
const {createHash, randomBytes, randomUUID} = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const {schema} = require("./Build-RecoveryKit.cjs");
const root = path.resolve(__dirname, "../..");
const withCallbacks = process.argv[2] === "--callback-service";
const withHistory = process.argv[2] === "--history";
const withCore = process.argv[2] === "--core-services";
if (process.argv.length !== (withCallbacks || withHistory || withCore ? 3 : 2)) {
  throw Error("Expected no arguments, --history, --core-services or --callback-service");
}
const cache = path.join(root, "bin/projectpoutine-v2");
fs.mkdirSync(cache, {recursive:true});
const dir = fs.mkdtempSync(path.join(cache, "router-qa-"));
const env = {...process.env, GOOS:"linux", GOARCH:"amd64", CGO_ENABLED:"0",
  GOMODCACHE:path.join(cache,"go-module-cache"), GOCACHE:path.join(cache,"go-cache"),
  GOPROXY:"off", GOSUMDB:"off", GOTOOLCHAIN:"local", GOENV:"off", GOWORK:"off", GOFLAGS:""};
const docker = (args,input) => execFileSync("docker", ["--context","desktop-linux", ...args], {
  cwd:root, windowsHide:true, timeout:100000, input, encoding:"utf8", stdio:["pipe","pipe","inherit"]
}).trim();
const pg = "router-qa-"+randomUUID();
const redis = pg+"-redis";
const db = "ppv2_taskrouter_qa";
const password = randomBytes(32).toString("hex");
const containers = [];
function start(name, ...args) {
  const id = docker(["run","--pull=never","-d","--name",name,...args]);
  if (!/^[a-f0-9]{64}$/.test(id)) throw Error("Missing disposable container ID");
  containers.unshift(id);
}

// CAP-1/2, D-19. Use an isolated tenant and the runtime routing role for
// policy writes. Run after the other suites so no live worker can intervene.
function checkChannelCapacity(sql) {
  const tenant = randomUUID(), agent = randomUUID(), queue = randomUUID();
  const seed = `
    SET app.current_tenant='${tenant}';
    INSERT INTO v2_identity.tenants(id,slug,name,provision_digest)
      VALUES ('${tenant}','capacity-upgrade','Capacity QA',decode('00','hex'));
    INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
      VALUES ('${tenant}','${agent}','capacity@example.invalid','QA','agent',decode('00','hex'),decode('00','hex'));
    SET ROLE v2_routing;
    INSERT INTO v2_routing.agent_state(tenant_id,agent_id,available,digital_max,capacity_revision)
      VALUES ('${tenant}','${agent}',true,3,7);
  `;
  const change = `
    UPDATE v2_routing.agent_state SET channel_limits=jsonb_set(channel_limits,'{chat}','{"ready":false,"max":1}'),
      capacity_revision=capacity_revision+1 WHERE tenant_id='${tenant}' AND agent_id='${agent}';
  `;
  if (withCore) {
    // Start listening only after the seed commits. A channel-only edit must
    // wake both consumers, exposing only the recipient hash to the workspace.
    const recipient = createHash("sha256").update(tenant+":"+agent).digest("hex");
    const hints = sql(db, seed+`
      \\set QUIET off
      LISTEN v2_router_wake;
      LISTEN v2_workspace_changes;
      ${change}
      SELECT 1;
    `);
    if (!hints.includes('"v2_router_wake" received') ||
        !hints.includes('"v2_workspace_changes" with payload "'+recipient+'"') ||
        hints.includes(tenant) || hints.includes(agent)) {
      throw Error("Missing or unsafe channel capacity notification");
    }
    console.log("CAP-1 channel edit woke Router and the scoped workspace");
    return;
  }
  const migration = fs.readFileSync(path.join(root,"internal/routing/schema.sql"),"utf8");
  const defaults = Object.fromEntries(["chat","sms","email","whatsapp","customapi","synthetic"]
    .map(channel=>[channel,{ready:true,max:4}]));
  const retained = {...defaults,chat:{ready:false,max:1}};
  const check = (revision,limits)=>`
    SET ROLE v2_routing;
    DO $$ BEGIN
      IF NOT EXISTS (SELECT FROM v2_routing.agent_state a JOIN v2_routing.interactions i
          ON i.tenant_id=a.tenant_id AND i.assigned_agent_id=a.agent_id
          WHERE a.tenant_id='${tenant}' AND a.agent_id='${agent}' AND a.digital_max=3 AND a.available
          AND a.capacity_revision=${revision} AND a.channel_limits='${JSON.stringify(limits)}'::jsonb
          AND i.external_id='chat:upgrade' AND i.state='active' AND i.slot_number=1)
      THEN RAISE EXCEPTION 'Channel capacity upgrade lost settings or active work'; END IF;
      BEGIN
        UPDATE v2_routing.agent_state SET channel_limits=channel_limits-'chat' WHERE agent_id='${agent}';
        RAISE EXCEPTION 'Incomplete channel policy accepted';
      EXCEPTION WHEN check_violation THEN NULL;
      END;
    END $$;
  `;
  sql(db,`
    SET client_min_messages=warning;
    BEGIN;
    SET ROLE v2_schema_owner;
    DROP TRIGGER task_router_available ON v2_routing.agent_state;
    DROP TRIGGER validate_channel_limits ON v2_routing.agent_state;
    DROP TRIGGER allocate_slot ON v2_routing.interactions;
    ALTER TABLE v2_routing.agent_state DROP COLUMN channel_limits;
    RESET ROLE;
    ${seed}
    INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES ('${tenant}','${queue}','QA');
    INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,state,assigned_agent_id)
      VALUES ('${tenant}','${queue}','chat:upgrade','QA','active','${agent}');
    SET ROLE v2_schema_owner;
    ${migration}
    ${check(7,defaults)}
    ${change}
    SET ROLE v2_schema_owner;
    ${migration}
    ${check(8,retained)}
    -- Callback owners with only a column grant must still be able to
    -- release work without reading or editing the agent's channel policy.
    RESET ROLE;
    CREATE ROLE capacity_idle_writer NOLOGIN;
    GRANT USAGE ON SCHEMA v2_routing TO capacity_idle_writer;
    GRANT SELECT(tenant_id,agent_id),UPDATE(idle_since) ON v2_routing.agent_state TO capacity_idle_writer;
    SET ROLE capacity_idle_writer;
    DO $$ BEGIN
      UPDATE v2_routing.agent_state SET idle_since=clock_timestamp()
        WHERE tenant_id='${tenant}' AND agent_id='${agent}';
      IF NOT FOUND THEN RAISE EXCEPTION 'Restricted idle update missed the agent'; END IF;
    END $$;
    ROLLBACK;
  `);
  console.log("CAP-1/2 upgrade and replay retained active work, revisions and channel limits");
}

try {
  const builds = [["api",["test","-c"],"./cmd/platform"]];
  if (withCore) builds.push(["platform",["build"],"./cmd/platform"]);
  else builds.push(["taskrouter",["build"],"./cmd/taskrouter"],["qa",["test","-c"],"./internal/routing"]);
  if (withHistory) builds.push(["events",["build"],"./cmd/events"],["history",["test","-c"],"./internal/history"]);
  for (const [name,flags,pkg] of builds) {
    execFileSync("go",[...flags,"-mod=readonly","-trimpath","-o",path.join(dir,name),pkg],
      {cwd:root,env,windowsHide:true,stdio:"inherit"});
  }
  start(pg,"--network","none","--tmpfs","/var/lib/postgresql/data:rw,size=512m",
    "-e","POSTGRES_DB="+db,"-e","POSTGRES_PASSWORD="+password,"postgres:16","-c","listen_addresses=127.0.0.1");
  docker(["exec",pg,"sh","-ec",'for i in $(seq 1 60); do if pg_isready -h 127.0.0.1 -U postgres; then exit 0; fi; sleep .5; done; exit 1']);
  if (!withCore) start(redis,"--network","container:"+pg,"--tmpfs","/data","redis:7","redis-server",
    "--bind","127.0.0.1","--save","","--user","default","on",">"+password,"+@all","~*",
    "--user","v2_matcher","on",">"+password,"~poutine:v2:match:*","+ping","+eval","+set");
  const sql = (database,input) => docker(["exec","-i",pg,"psql","-XqAt","-U","postgres","-d",database,"-v","ON_ERROR_STOP=1"],input);
  sql(db,
    "SET client_min_messages=warning; CREATE ROLE v2_schema_owner NOLOGIN; CREATE ROLE v2_operator NOLOGIN; "+
    "CREATE ROLE v2_ops_scope NOLOGIN; CREATE ROLE v2_ops_supervisor NOLOGIN; "+
    "CREATE ROLE v2_identity NOLOGIN; CREATE ROLE v2_workflow NOLOGIN; CREATE ROLE v2_routing LOGIN PASSWORD '"+password+"';\n"+
    "CREATE ROLE v2_callback_alert NOLOGIN NOINHERIT; GRANT CREATE ON DATABASE "+db+" TO v2_schema_owner; SET ROLE v2_schema_owner;\n"+
    schema(false,false)+"\n"+["identity/lifecycle","identity/consoletenants","operations/schema"].map(
      name=>fs.readFileSync(path.join(root,"internal",name+".sql"),"utf8")).join("\n"));
  if (withCallbacks) {
    // The optional callback migration requires the bootstrap identity and
    // production database name. Restore the QA-only name before tests start.
    sql("postgres","CREATE ROLE v2_bootstrap SUPERUSER NOLOGIN; ALTER DATABASE "+db+" RENAME TO poutine_v2;");
    sql("poutine_v2","SET SESSION AUTHORIZATION v2_bootstrap; BEGIN;\n"+
      fs.readFileSync(path.join(root,"internal/voice/callback_service.sql"),"utf8")+"\nCOMMIT;");
    sql("postgres","ALTER DATABASE poutine_v2 RENAME TO "+db+";");
  }
  if(!withCore && !withHistory)
    sql(db,"SET client_min_messages=warning; "+fs.readFileSync(path.join(__dirname,"Campaigns.sql"),"utf8"));
  const binaries = builds.map(([name])=>name);
  if (withCore) {
    // Exercise the real tenant setup table without the unrelated switch views.
    const setup=fs.readFileSync(path.join(__dirname,"tenant-admin.sql"),"utf8").split("DO $$")[0];
    if(!setup.includes("ALTER TABLE v2_tenantadmin.setup FORCE ROW LEVEL SECURITY")) throw Error("Check tenant admin fixture");
    sql(db,setup+"\nCOMMIT;");
    const grants = ["CoreServices","InteractionLog","Schedules","WorkerPool","MediaLibrary","Updates","Campaigns","OperatorServices","WorkflowResources","WorkspaceStreams"]
      .map(name=>fs.readFileSync(path.join(__dirname,name+".sql"),"utf8")).join("\n");
    sql(db,"SET client_min_messages=warning; CREATE ROLE v2_ops_reporting LOGIN NOINHERIT; "+
      "ALTER ROLE v2_ops_supervisor LOGIN NOINHERIT; ALTER ROLE v2_routing NOINHERIT; "+
      "CREATE ROLE v2_event_relay NOLOGIN; CREATE ROLE v2_event_projector NOLOGIN; SET ROLE v2_schema_owner;\n"+
      ["history/schema","operations/history_grants","identity/system_accounts","identity/console"].map(name=>fs.readFileSync(path.join(root,"internal",name+".sql"),"utf8")).join("\n")+
      "\nRESET ROLE;\n"+grants+"\n"+grants);
    const directory=fs.readFileSync(path.join(root,"internal/directory/schema.sql"),"utf8");
    const insights=fs.readFileSync(path.join(__dirname,"Insights.sql"),"utf8");
    sql(db,"SET client_min_messages=warning; CREATE ROLE v2_directory LOGIN NOINHERIT; SET ROLE v2_schema_owner;\n"+
      directory+"\nRESET ROLE;\n"+insights+"\n"+insights);
    const health=fs.readFileSync(path.join(__dirname,"ServiceHealth.sql"),"utf8");
    // A durable C8 receipt and the old unversioned controller must survive
    // and retire respectively. Keep this fixture independent of Git history.
    const prior = `
      SET client_min_messages=warning;
      CREATE SCHEMA v2_health AUTHORIZATION v2_schema_owner;
      SET ROLE v2_schema_owner;
      CREATE TABLE v2_health.requests(
        request_id uuid PRIMARY KEY,tenant_id uuid NOT NULL,actor text NOT NULL,
        account_revision bigint NOT NULL,config_revision bigint NOT NULL,lifecycle_revision bigint NOT NULL,
        reason_code text NOT NULL CHECK(reason_code IN ('maintenance','diagnostics','recovery')),
        service text NOT NULL CHECK(service='report-exports'),pod_uid uuid NOT NULL,boot_id uuid NOT NULL,
        gateways jsonb NOT NULL,state text NOT NULL CHECK(state IN ('requested','draining','restarting','recovered','cancelled','unconfirmed')),
        requested_at timestamptz NOT NULL,changed_at timestamptz NOT NULL,deadline timestamptz NOT NULL);
      CREATE UNIQUE INDEX one_shared_restart ON v2_health.requests(service) WHERE state IN ('requested','draining','restarting');
      INSERT INTO v2_health.requests VALUES(gen_random_uuid(),gen_random_uuid(),'legacy',1,0,0,'maintenance','report-exports',
        gen_random_uuid(),gen_random_uuid(),'[]','recovered',now()-interval '1 day',now()-interval '1 day',now()-interval '1 day');
      CREATE FUNCTION v2_health.console(uuid,text,bigint,text,text,uuid,uuid,uuid,text,text)
        RETURNS jsonb LANGUAGE sql AS $legacy$ SELECT '{}'::jsonb $legacy$;
      RESET ROLE;
    `;
    sql(db,prior+"\n"+health+"\n"+health+"\n"+`
      DO $check$ BEGIN
        IF to_regprocedure('v2_health.console(uuid,text,bigint,text,text,uuid,uuid,uuid,text,text)') IS NOT NULL OR
          to_regclass('v2_health.one_shared_restart') IS NOT NULL OR
          (SELECT count(*) FROM v2_health.requests WHERE actor='legacy' AND state='recovered' AND operation='restart')<>1
        THEN RAISE EXCEPTION 'Check the service health upgrade'; END IF;
      END $check$;
    `+
      "ALTER ROLE v2_health_platform_tenant LOGIN; ALTER ROLE v2_health_report_exports LOGIN; ALTER ROLE v2_health_reporting LOGIN; ALTER ROLE v2_health_workflow_preview LOGIN;");
    // Race two first installs. Both must commit a complete, reusable schema.
    docker(["exec","-i",pg,"sh","-ec",`
      cat >/tmp/exports.sql
      migrate() { PGOPTIONS="-c client_min_messages=warning" psql -XqAt -U postgres -d "$POSTGRES_DB" -v ON_ERROR_STOP=1 -f /tmp/exports.sql; }
      migrate & first=$!
      migrate
      wait "$first"
    `],fs.readFileSync(path.join(__dirname,"ReportExports.sql"),"utf8"));
    // Reapplying common history grants must leave the export login usable.
    sql(db,"SET client_min_messages=warning; SET ROLE v2_schema_owner;\n"+
      fs.readFileSync(path.join(root,"internal/operations/history_grants.sql"),"utf8"));
    // INV-3, REP-2. Replaying the migration must not extend CSV access or
    // expose the underlying address, assignment and receipt tables.
    sql(db,`
      DO $access$ DECLARE
        projection regprocedure := 'v2_routing.report_task_v1(uuid,bigint,text)'::regprocedure;
      BEGIN
        IF NOT has_function_privilege('v2_ops_reporting',projection,'EXECUTE')
           OR has_function_privilege('v2_report_export',projection,'EXECUTE')
           OR has_function_privilege('v2_ops_supervisor',projection,'EXECUTE')
           OR has_any_column_privilege('v2_ops_reporting','v2_routing.outbox','SELECT')
           OR has_any_column_privilege('v2_ops_reporting','v2_routing.completion_receipts','SELECT')
           OR has_column_privilege('v2_ops_reporting','v2_routing.interactions','external_id','SELECT')
           OR NOT EXISTS (SELECT FROM pg_proc p JOIN pg_roles r ON r.oid=p.proowner
             WHERE p.oid=projection AND p.prosecdef AND r.rolname='v2_schema_owner'
               AND NOT (r.rolsuper OR r.rolbypassrls) AND 'search_path=pg_catalog'=ANY(p.proconfig)
               AND NOT EXISTS (SELECT FROM aclexplode(p.proacl) acl WHERE acl.grantee=0))
        THEN RAISE EXCEPTION 'Check Reporting projection privileges'; END IF;
      END $access$;`);
    docker(["exec",pg,"pg_dump","-U","postgres","-Fc","--exclude-table-data=v2_exports.slots",
      "--exclude-table-data=v2_exports.snapshots","-f","/tmp/exports.dump",db]);
    const archive=docker(["exec",pg,"pg_restore","--list","/tmp/exports.dump"]);
    if (/TABLE DATA v2_exports (slots|snapshots) /.test(archive) || !archive.includes("TABLE DATA v2_exports audit ")) {
      throw Error("Check report data exclusions and audit retention");
    }
  }
  if (withHistory) {
    const guard = path.join(__dirname,"Require-IntakeDrained.sql");
    docker(["cp",guard,pg+":/tmp/Require-IntakeDrained.sql"]);
    sql("postgres","BEGIN READ ONLY;\n"+fs.readFileSync(guard,"utf8")+"\nROLLBACK;");
    // Rehearse an upgrade over the old positive-only check and table-wide INSERT.
    const read = name=>fs.readFileSync(path.join(root,"internal",name+".sql"),"utf8");
    sql(db,"SET client_min_messages=warning; CREATE ROLE v2_ops_reporting NOLOGIN; "+
      "CREATE ROLE v2_event_relay LOGIN NOINHERIT; CREATE ROLE v2_event_projector LOGIN NOINHERIT; SET ROLE v2_schema_owner;\n"+
      read("history/schema")+"\nGRANT INSERT ON v2_routing.intake_outbox, v2_routing.outbox TO v2_routing;\n"+
      "ALTER TABLE v2_history.events DROP CONSTRAINT IF EXISTS events_kind_revision_check, DROP CONSTRAINT IF EXISTS events_revision_check, ADD CONSTRAINT events_revision_check CHECK (revision > 0);\n"+
      // Upgrade the previous single-assignment index under its original name.
      "DROP TRIGGER allocate_slot ON v2_routing.interactions; DROP INDEX v2_routing.agent_one_open_with_callback_delivery; "+
      "ALTER TABLE v2_routing.interactions DROP COLUMN slot_number; "+
      "CREATE UNIQUE INDEX agent_one_open_with_callback_delivery ON v2_routing.interactions (tenant_id, assigned_agent_id) "+
      "WHERE state IN ('offered','connecting','active','wrap_up','callback_offered','callback_reserved','callback_active','callback_wrap_up');\n"+
      "BEGIN;\n"+read("routing/schema")+"\n"+read("routing/schema")+"\n"+read("history/schema")+"\n"+read("operations/history_grants")+"\nCOMMIT;"+
      "DO $$ BEGIN IF pg_get_indexdef('v2_routing.agent_one_open_with_callback_delivery'::regclass,3,false) IS DISTINCT FROM 'slot_number' "+
      "OR NOT EXISTS (SELECT FROM pg_trigger WHERE tgrelid='v2_routing.interactions'::regclass AND tgname='allocate_slot' AND tgenabled='O') "+
      "THEN RAISE EXCEPTION 'Routing capacity upgrade failed'; END IF; END $$;");
    // Run the pinned broker as a child of the test so a real disconnect and
    // restart reuse its file store without exposing a Docker socket or port.
    const source = docker(["create","--pull=never","--network","none",
      "nats@sha256:ad7a43eb7e3337c3c38ce5d784d1461791f95f730f252d2b25eee699752a0ca3"]);
    if (!/^[a-f0-9]{64}$/.test(source)) throw Error("Missing broker image container");
    containers.unshift(source);
    docker(["cp",source+":/usr/local/bin/nats-server",path.join(dir,"nats-server")]);
    binaries.push("nats-server");
    const installer = fs.readFileSync(path.join(__dirname,"Start-History.ps1"),"utf8").replaceAll("\r\n","\n");
    const probe = installer.match(/\$intakeReady = [^\n]+-c @'\n([\s\S]*?)\n'@/);
    if (!probe || sql(db,probe[1]) !== "t" ||
        sql(db,"BEGIN; GRANT INSERT(id) ON v2_routing.outbox TO v2_routing;\n"+probe[1]+"\nROLLBACK;") !== "f") {
      throw Error("History installer failed to check receipt prerequisites");
    }
    const auth = installer.match(/\$replacement = @'\n(authorization \{[\s\S]*?\n\})\n'@/);
    if (!auth || !["FOUNDATION","RELAY","PROJECTOR"].every(k=>auth[1].includes(k+"_SECRET"))) throw Error("Missing history ACLs");
    docker(["exec","-i","-u","postgres",pg,"sh","-ec","umask 077; cat >/tmp/nats.conf"],
      auth[1].replace(/(FOUNDATION|RELAY|PROJECTOR)_SECRET/g,(_,user)=>user+password)+"\n");
  }
  for (const name of binaries) docker(["cp",path.join(dir,name),pg+":/tmp/"+name]);
  docker(["exec",pg,"chmod","755",...binaries.map(name=>"/tmp/"+name)]);
  console.log("Deployed Linux binaries (SHA-256)\n"+docker(["exec",pg,"sha256sum",...binaries.map(name=>"/tmp/"+name)]));
  const tests = withCore ? [["api","TestCoreServices"]]
    : withHistory ? [["api","TestRouterJSON"],["qa","TestIntakeHistoryGrants"],["history","TestIntakeHistoryRelay"]]
    : [["qa","TestTaskRouterRecovery"],["qa","TestIntakeRecovery"],["api","TestRouterJSON"],["qa","TestCoreScale"]];
  for (const [binary,test] of tests) {
    const result = docker(["exec","-u","postgres","-e","V2_TASKROUTER_QA="+password,"-e","V2_HISTORY_QA="+withHistory,"-e","V2_CORE_QA="+withCore,pg,
      "/tmp/"+binary,"-test.v","-test.timeout=80s","-test.run=^"+test+"$"]);
    console.log(result);
    if (!result.includes("--- PASS: "+test+" ")) throw Error("Missing successful "+test);
  }
  if (withHistory || withCore) checkChannelCapacity(sql);
} catch (error) {
  console.error(String(error.stdout || error.message).replaceAll(password,"[redacted]"));
  process.exitCode=1;
} finally {
  for (const id of containers) {
    try { docker(["rm","-fv",id]); } catch { console.error("Cleanup failed for",id); process.exitCode=1; }
  }
  fs.rmSync(dir,{recursive:true,force:true});
}
