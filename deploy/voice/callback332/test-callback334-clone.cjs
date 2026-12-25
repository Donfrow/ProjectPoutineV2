"use strict";
// From the repository root. Read-only V2 source, disposable in-memory PostgreSQL.
// No database port is published. Only the pinned HTTPS fixture reaches loopback.
const {execFileSync, spawn} = require("node:child_process");
const fs = require("node:fs");
const path = require("node:path");
const {randomUUID,randomBytes} = require("node:crypto");
const id = "ppv2-334-" + randomUUID();
const db = "ppv2_334_qa";
const dir = fs.mkdtempSync(path.join(require("node:os").tmpdir(), id));
const binary = path.join(dir,"platform.test");
const run = (cmd,args,input,env=process.env) => execFileSync(cmd,args,{input,env,maxBuffer:128<<20,stdio:["pipe","pipe","inherit"]});
const docker = (args,input) => run("docker",["--context","desktop-linux",...args],input);
const source = (...args) => run("kubectl",["--kubeconfig","bin/projectpoutine-v2/kubeconfig.yaml","--context","k3d-projectpoutine-v2-dev","-n","projectpoutine-v2","exec","postgres-0","--",...args]);
const sql = body => docker(["exec","-i",id,"psql","-XqAt","-U","postgres","-d",db,"-v","ON_ERROR_STOP=1","-v","VERBOSITY=terse"],body);
const read = file => fs.readFileSync("internal/history/callback_local_"+file+".sql","utf8");
async function main(){
  run("go",["test","-c","-tags","callbackstationqa","-o",binary,"./cmd/platform"],undefined,{...process.env,GOOS:"linux",GOARCH:"amd64",CGO_ENABLED:"0"});
  const roles = source("psql","-XqAt","-U","v2_bootstrap","-d","poutine_v2","-c",
    "SELECT oid,rolname FROM pg_roles WHERE rolname LIKE 'v2_%' ORDER BY oid").toString().trim().split(/\s+/);
  if (!roles.every(role=>/^\d+\|v2_[a-z0-9_]+$/.test(role))) throw Error("Unexpected role");
  const dump = source("pg_dump","--exclude-table-data=v2_exports.slots","--exclude-table-data=v2_exports.snapshots","-U","v2_bootstrap","--no-owner","--no-comments","--exclude-table-data=v2_identity.sessions","poutine_v2");
  docker(["run","--pull=never","--rm","-d","--name",id,"--memory=1g","--tmpfs","/var/lib/postgresql/data:rw,size=512m",
    "-e","POSTGRES_PASSWORD="+randomBytes(32).toString("hex"),"-e","POSTGRES_DB="+db,"-p","127.0.0.1:29343:29343","postgres:16","-c","listen_addresses="]);
  try {
    docker(["exec",id,"sh","-ec","for i in $(seq 1 60); do if test -f /var/lib/postgresql/data/postmaster.pid && test \"$(head -1 /var/lib/postgresql/data/postmaster.pid)\" = 1 && pg_isready -U postgres; then exit 0; fi; sleep 0.5; done; exit 1"]);
    // Native proofs bind PostgreSQL role OIDs. Allocate the same identifiers
    // in this fresh cluster without rewriting any historical row or constraint.
    let previous=0; sql(roles.map(pair=>{
      const [oid,role]=pair.split("|");
      if(role==="v2_callback_lifecycle_reader") return "CREATE ROLE v2_callback_lifecycle_reader LOGIN NOINHERIT;";
      if(role==="v2_callback_lifecycle_definer") return "CREATE ROLE v2_callback_lifecycle_definer NOLOGIN NOINHERIT;";
      const align=Number(oid)>previous+1 && role.startsWith("v2_callback_") ? `DO $$ BEGIN
        WHILE pg_nextoid('pg_authid','oid','pg_authid_oid_index') < ${oid}-1 LOOP END LOOP;
      END $$;` : "";
      previous=Number(oid); return align+"CREATE ROLE "+role+" NOLOGIN;";
    }).join("\n"));
    sql(dump);
    console.log("Restored private V2 clone");
    sql("BEGIN; SET LOCAL client_min_messages=warning;\n"+read("lifecycle")+"\n"+read("physical")+"\nCOMMIT;");
    docker(["cp",binary,id+":/tmp/qa"]);
    docker(["exec",id,"chmod","755","/tmp/qa"]);
    const child=spawn("docker",["--context","desktop-linux","exec","-u","postgres","-e","V2_CALLBACK334_CLONE=1",id,"/tmp/qa","-test.v","-test.run","^TestCallback334Clone$"],{stdio:["ignore","pipe","inherit"]});
    const exited = require("node:events").once(child,"close");
    let browser, passed=false;
    for await (const line of require("node:readline").createInterface({input:child.stdout})) {
      console.log(line);
      if(line.startsWith("CALLBACK_LIFECYCLE_CHROME_READY ")){
        const file=path.join(dir,"fixture.json");
        fs.writeFileSync(file,line.slice(line.indexOf(" ")+1));
        browser=run(process.execPath,["deploy/voice/callback332/callback-lifecycle-chrome-qa.cjs",file],undefined,{...process.env,V2_CALLBACK334_CLONE:"1"}).toString();
        console.log(browser);
      }
      if(line.startsWith("CALLBACK_LIFECYCLE_CHROME_VERIFIED ") && browser?.includes(line)) passed=true;
    }
    const [code] = await exited;
    if(!passed || code!==0) throw Error("Clone proof incomplete");
  } finally { docker(["rm","-f",id]); }
}
main().catch(e=>{console.error(e.message);process.exitCode=1}).finally(()=>fs.rmSync(dir,{recursive:true,force:true}));

