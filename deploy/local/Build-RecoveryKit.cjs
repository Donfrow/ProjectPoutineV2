"use strict";
// Shared checkout build for the local qualification suites and the portable recovery kit.
const {execFileSync} = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");
const root = path.resolve(__dirname, "../..");
const cache = path.join(root, "bin/projectpoutine-v2");
const env = {...process.env, GOOS:"linux", GOARCH:"amd64", CGO_ENABLED:"0",
  GOMODCACHE:path.join(cache,"go-module-cache"), GOCACHE:path.join(cache,"go-cache"),
  GOPROXY:"off", GOSUMDB:"off", GOTOOLCHAIN:"local", GOENV:"off", GOWORK:"off", GOFLAGS:""};

function compile(pkg,binary,tags="") {
  execFileSync("go",["test","-mod=readonly","-trimpath",...(tags?["-tags="+tags]:[]),"-c","-o",binary,"./"+pkg],
    {cwd:root, env, windowsHide:true, stdio:"inherit"});
}

function schema(digital,extended) {
  const files = ["identity/schema.sql","routing/schema.sql","workflowauthor/schema.sql","voice/schema.sql",
    "voice/callback_local_deferral.sql","voice/callback_position.sql","voice/callback_position_due.sql","callbacknotification/schema.sql"];
  if (digital || extended) files.push("sms/schema.sql","history/schema.sql","operations/history_grants.sql");
  if (extended) files.push("identity/consoletenants.sql","chat/schema.sql","quality/schema.sql","operations/schema.sql","voice/monitor.sql","identity/lifecycle.sql","directory/schema.sql");
  return files.map(file => {
    const full = path.join(root,"internal",file);
    if (file==="voice/callback_local_deferral.sql") {
      // Only the actual 3.33 data contract, without its installed role or station ceremony.
      const sql=fs.readFileSync(full,"utf8");
      const start=sql.indexOf("ALTER TABLE v2_routing.interactions");
      const end=sql.indexOf("CREATE TABLE IF NOT EXISTS v2_voice.callback_local_deferral_install");
      if (start<0 || end<=start) throw Error("Missing local deferral data contract");
      return sql.slice(start,end)+["episodes","transitions","due"].map(suffix=>
        "ALTER TABLE v2_voice.callback_local_deferral_"+suffix+" ENABLE ROW LEVEL SECURITY;").join("\n");
    }
    return fs.readFileSync(full,"utf8");
  }).join("\n");
}

// Build only in an empty staging directory owned by the caller. The launcher
// verifies all six files and owns promotion, rollback and staging cleanup.
function build(dir) {
  const target=path.resolve(dir);
  if (!fs.existsSync(target)) fs.mkdirSync(target,{mode:0o700});
  const stat=fs.lstatSync(target);
  if (!stat.isDirectory() || stat.isSymbolicLink() || fs.readdirSync(target).length) {
    throw Error("An empty recovery kit staging directory is required");
  }
  const ddl=schema(false,true);
  fs.writeFileSync(path.join(target,"schema.sql"),ddl,{flag:"wx",mode:0o600});
  for (const file of ["Test-CallbackNext.cjs","RecoveryDrill.cjs","RecoveryEvidence.cjs","RecoveryEvidence.test.cjs"]) {
    const name=file==="Test-CallbackNext.cjs" ? "Run.cjs" : file;
    fs.copyFileSync(path.join(__dirname,file),path.join(target,name),fs.constants.COPYFILE_EXCL);
  }
  compile("cmd/platform",path.join(target,"platform"));
}
function compileSuite(packages,dir) {
  execFileSync("go",["test","-mod=readonly","-trimpath","-c","-o",dir,...packages.map(pkg=>"./"+pkg)],
    {cwd:root, env, windowsHide:true, stdio:"inherit"});
}
module.exports={build,compile,schema,compileSuite};
