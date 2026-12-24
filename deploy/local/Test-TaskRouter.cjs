"use strict";
// Run with node deploy/local/Test-TaskRouter.cjs from a warmed Go checkout.
// Both servers share a loopback-only namespace. Nothing connects to the installed stack.
const {execFileSync} = require("node:child_process");
const {randomBytes, randomUUID} = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const {schema} = require("./Build-RecoveryKit.cjs");
const root = path.resolve(__dirname, "../..");
const withCallbacks = process.argv[2] === "--callback-service";
if (process.argv.length !== (withCallbacks ? 3 : 2)) throw Error("Expected no arguments or --callback-service");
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
try {
  for (const [name,flags,pkg] of [["taskrouter",["build"],"./cmd/taskrouter"],["qa",["test","-c"],"./internal/routing"],["api",["test","-c"],"./cmd/platform"]]) {
    execFileSync("go",[...flags,"-mod=readonly","-trimpath","-o",path.join(dir,name),pkg],
      {cwd:root,env,windowsHide:true,stdio:"inherit"});
  }
  start(pg,"--network","none","--tmpfs","/var/lib/postgresql/data:rw,size=512m",
    "-e","POSTGRES_DB="+db,"-e","POSTGRES_PASSWORD="+password,"postgres:16","-c","listen_addresses=127.0.0.1");
  docker(["exec",pg,"sh","-ec",'for i in $(seq 1 60); do if pg_isready -h 127.0.0.1 -U postgres; then exit 0; fi; sleep .5; done; exit 1']);
  start(redis,"--network","container:"+pg,"--tmpfs","/data","redis:7","redis-server",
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
  for (const name of ["taskrouter","qa","api"]) docker(["cp",path.join(dir,name),pg+":/tmp/"+name]);
  docker(["exec",pg,"chmod","755","/tmp/taskrouter","/tmp/qa","/tmp/api"]);
  for (const [binary,test] of [["qa","TestTaskRouterRecovery"],["qa","TestIntakeRecovery"],["api","TestRouterJSON"],["qa","TestCoreScale"]]) {
    const result = docker(["exec","-u","postgres","-e","V2_TASKROUTER_QA="+password,pg,
      "/tmp/"+binary,"-test.v","-test.timeout=80s","-test.run=^"+test+"$"]);
    console.log(result);
    if (!result.includes("--- PASS: "+test+" ")) throw Error("Missing successful "+test);
  }
} catch (error) {
  console.error(String(error.stdout || error.message).replaceAll(password,"[redacted]"));
  process.exitCode=1;
} finally {
  for (const id of containers) {
    try { docker(["rm","-fv",id]); } catch { console.error("Cleanup failed for",id); process.exitCode=1; }
  }
  fs.rmSync(dir,{recursive:true,force:true});
}
