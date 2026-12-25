"use strict";
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process");
const {guard,idle,deploy,ready,read,build,canary,pin,patch,spec,scope,cache,hash,k,sql,images,expected}=require("./Release-State.cjs");
const dir=path.join(cache,"release-callbacks");
const file=name=>path.join(dir,name);
const put=(name,data)=>fs.writeFileSync(file(name),data,{flag:"wx",flush:true});
const readJSON=name=>JSON.parse(fs.readFileSync(file(name)));
const run=(cmd,args,input)=>execFileSync(cmd,args,{input,windowsHide:true,maxBuffer:256<<20,timeout:120000,stdio:["pipe","pipe","pipe"]});
function protect(raw,op){
 const ps="Add-Type -AssemblyName System.Security; $b=New-Object System.IO.MemoryStream; [Console]::OpenStandardInput().CopyTo($b); $p=[Security.Cryptography.ProtectedData]::"+op+"($b.ToArray(),$null,'CurrentUser'); if(!$p){exit 1}; [Console]::OpenStandardOutput().Write($p,0,$p.Length)";
 return run("powershell.exe",["-NoProfile","-Command",ps],raw);
}
const probe=`SET LOCAL ROLE v2_routing;
 SELECT count(*) FROM v2_workflow.callback_due_tenants(NULL);
 SELECT count(*) FROM v2_workflow.alert_rules;
 SET LOCAL ROLE v2_callback_alert;
 SELECT count(*) FROM v2_workflow.alert_watches;
 SELECT count(*) FROM v2_workflow.callback_variables;
 SELECT count(*) FROM v2_voice.callback_requests;
 RESET ROLE;`;
function migrate(ddl,commit){
 const q="BEGIN; SET LOCAL lock_timeout='2s'; SET LOCAL statement_timeout='10s'; SET LOCAL client_min_messages=warning;\n"+ddl+"\n"+probe+(commit?"COMMIT;":"ROLLBACK;");
 const result=k(["exec","-i","postgres-0","--","psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],q);
 assert.equal(result.replaceAll("\r",""),"0\n0\n0\n0\n0");
}
const mode=process.argv[2];
guard();
fs.mkdirSync(dir,{recursive:true});
const current=deploy(),prior=read("prepared");
if(mode==="verify"){
 const release=readJSON("candidate.json");
 const target=readJSON("target.json");
 assert.deepEqual(spec(current),target);
 assert.deepEqual(idle(),readJSON("baseline.json").inv);
 console.log(JSON.stringify(ready(prior,release.image)));
 return;
}
expected(current,prior);
assert.equal(current.spec.strategy.type,"Recreate");
const inv=idle();
if(mode==="backup"){
 const before=ready(prior,pin);
 const raw=run("kubectl",[...scope,"exec","postgres-0","--","pg_dump","--exclude-table-data=v2_exports.slots","--exclude-table-data=v2_exports.snapshots","-Fc","-U","v2_bootstrap","poutine_v2"]);
 assert.equal(raw.subarray(0,5).toString(),"PGDMP");
 put("before.dump.dpapi",protect(raw,"Protect"));
 assert.equal(hash(protect(fs.readFileSync(file("before.dump.dpapi")),"Unprotect")),hash(raw));
 put("baseline.json",JSON.stringify({inv,before,backup:hash(raw),config:hash(JSON.stringify(spec(current)))}));
 console.log(before);
 return;
}
const baseline=readJSON("baseline.json");
assert.equal(hash(JSON.stringify(spec(current))),baseline.config);
assert.deepEqual(inv,baseline.inv);
const alerts=["internal/callbacknotification/schema.sql","deploy/local/CallbackAlerts.sql"];
const ddl=[...alerts,...(mode==="alerts-test"?[]:["deploy/local/CallbackPolicy.sql"])].map(f=>fs.readFileSync(f,"utf8").replace(/^BEGIN;\r?$/m,"").replace(/COMMIT;\s*$/,"")).join("\n");
assert.doesNotMatch(ddl,/^(?:COMMIT|ROLLBACK|BEGIN);/im);
if(mode==="rehearse"||mode==="alerts-test"){
 migrate(ddl+"\n"+ddl,false);
 console.log("Reapplication and rollback passed",hash(ddl));
 return;
}
assert.equal(mode,"deploy");
migrate(ddl+"\n"+ddl,false);
const candidate=build();
images(pin);
console.log("Canary",canary(candidate.image),"rollback",canary(pin));
const target=structuredClone(spec(current));
const app=target.template.spec.containers[0];
app.image=candidate.image;
assert.ok(!app.env.some(e=>e.name==="V2_CALLBACK_ALERTS"));
app.env.push({name:"V2_CALLBACK_ALERTS",value:"true"});
const d=deploy();
assert.deepEqual(spec(d),spec(current));
assert.deepEqual(spec(patch(d,target,true)),target);
assert.deepEqual(idle(),inv);
put("candidate.json",JSON.stringify({...candidate,ddl:hash(ddl)}));
put("target.json",JSON.stringify(target));
migrate(ddl,true);
try{
 patch(d,target);
 const result=ready(prior,candidate.image);
 assert.deepEqual(spec(deploy()),target);
 assert.deepEqual(idle(),inv);
 put("accepted.json",JSON.stringify(result));
 console.log(JSON.stringify(result));
}catch(e){
 const live=deploy();
 if(require("node:util").isDeepStrictEqual(spec(live),target)){
  patch(live,spec(current));console.log("Restored",ready(prior,pin));
 }
 throw e;
}
