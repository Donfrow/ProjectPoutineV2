"use strict";
// Only the dormant tenant API. The commissioned switch is a separate rollout.
const fs=require("node:fs"), path=require("node:path"), assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process");
const {guard,idle,deploy,ready,read,build,canary,patch,spec,scope,cache,hash,k,images}=require("./Release-State.cjs");
const dir=path.join(cache,"release-voice-controls");
const file=name=>path.join(dir,name);
const put=(name,data)=>fs.writeFileSync(file(name),data,{flag:"wx",flush:true});
const get=name=>JSON.parse(fs.readFileSync(file(name)));
const run=(cmd,args,input)=>execFileSync(cmd,args,{input,windowsHide:true,maxBuffer:256<<20,timeout:150000,stdio:["pipe","pipe","pipe"]});
const old=get("../release-callbacks/target.json");
const pin=old.template.spec.containers[0].image;
assert.equal(pin,"docker.io/projectpoutine-v2/platform@sha256:34bc5a6c21346abcf227e5adfbf1736c846b3070d7d09503d094664edfa0a73d");
const sql=fs.readFileSync("internal/voice/schema.sql","utf8");
const survey=sql.match(/-- BEGIN resolution survey v1[\s\S]*?-- END resolution survey v1/)[0];
const extra=sql.slice(sql.indexOf("-- Connected-call media."));
assert.match(extra,/CREATE TABLE IF NOT EXISTS v2_voice.voicemail_returns/);
const ddl=[survey,extra,fs.readFileSync("internal/voice/monitor.sql","utf8")].join("\n");
assert.doesNotMatch(ddl,/^(?:COMMIT|ROLLBACK|BEGIN);/im);
function migrate(commit){
 const probe="SET LOCAL ROLE v2_routing; SELECT count(*) FROM v2_voice.monitor_audit; SELECT count(*) FROM v2_voice.recording_grants; SELECT count(*) FROM v2_voice.voicemail_returns; RESET ROLE;";
 const q="BEGIN; SET LOCAL lock_timeout='2s'; SET LOCAL statement_timeout='10s'; SET LOCAL client_min_messages=warning;\n"+ddl+"\n"+(commit?"":ddl)+"\n"+probe+(commit?"COMMIT;":"ROLLBACK;");
 const output=k(["exec","-i","postgres-0","--","psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],q);
 assert.equal(output.replaceAll("\r",""),"0\n0\n0");
}
function inventory(){
 const rows=[];
 for(const p of JSON.parse(k(["get","pods","-o","json"])).items){
   if(p.metadata.labels["app.kubernetes.io/name"]==="platform-tenant")continue;
   for(const c of [...p.status.initContainerStatuses||[],...p.status.containerStatuses]){
     rows.push(JSON.stringify([p.metadata.uid,c.name,c.imageID,c.restartCount]));
   }
 }
 assert.equal(rows.length,56);
 return hash(rows.sort().join("\n"));
}
function backup(){
 const raw=run("kubectl",[...scope,"exec","postgres-0","--","pg_dump","--exclude-table-data=v2_exports.slots","--exclude-table-data=v2_exports.snapshots","-Fc","-U","v2_bootstrap","poutine_v2"]);
 assert.equal(raw.subarray(0,5).toString(),"PGDMP");
 const protect=(input,op)=>run("powershell.exe",["-NoProfile","-Command","Add-Type -AssemblyName System.Security; $b=New-Object System.IO.MemoryStream; [Console]::OpenStandardInput().CopyTo($b); $p=[Security.Cryptography.ProtectedData]::"+op+"($b.ToArray(),$null,'CurrentUser'); if(!$p){exit 1}; [Console]::OpenStandardOutput().Write($p,0,$p.Length)"],input);
 const encrypted=protect(raw,"Protect");
 assert.equal(hash(protect(encrypted,"Unprotect")),hash(raw));
 put("before-"+hash(raw)+".dump.dpapi",encrypted);
 return hash(raw);
}
const mode=process.argv[2];
guard();
fs.mkdirSync(dir,{recursive:true});
const d=deploy(), prior=read("prepared");
const inv=idle(), others=inventory();
const target=image=>{const v=structuredClone(old);v.template.spec.containers[0].image=image;return v};
// Preserve the first signed-in release when installing the corrected wire protocol.
const first="docker.io/projectpoutine-v2/platform@sha256:43443a2615ea95305193d624071ab1b7d5e0b7ba3980b6c2e6c2e839ab71273e";
const previous=fs.existsSync(file("accepted.json"))?get("accepted.json"):null;
const base=previous?target(previous.image):old;
function publish(result){
 if(previous){
   assert.deepEqual(get("accepted.json"),previous);
   const archive="accepted-"+previous.pod+".json";
   if(!fs.existsSync(file(archive)))put(archive,JSON.stringify(previous));
   assert.deepEqual(get(archive),previous);
 }
 const name="install-"+result.pod+".json";
 put(name,JSON.stringify(result));
 fs.renameSync(file(name),file("accepted.json"));
}
if(mode==="stage"){
 if(previous)assert.equal(previous.image,first);
 assert.deepEqual(spec(d),base);
 images(pin);
 migrate(false);
 const candidate=build();
 const qa=canary(candidate.image);
 assert.deepEqual(spec(patch(deploy(),target(candidate.image),true)),target(candidate.image));
 assert.deepEqual(idle(),inv);
 assert.equal(others,inventory());
 const record={...candidate,qa,others,inv,ddl:hash(ddl),prior:pin,from:base.template.spec.containers[0].image,js:hash(fs.readFileSync("cmd/platform/web/app.js"))};
 const recordPath="staged-"+candidate.hashes.platform+".json";
 if(fs.existsSync(file(recordPath))){
   const previous=get(recordPath);
   assert.equal(previous.image,record.image);
   assert.equal(previous.ddl,record.ddl);
   assert.equal(previous.others,record.others);
 }else put(recordPath,JSON.stringify(record));
 console.log(JSON.stringify(record));
}else{
 assert.ok(["deploy","verify","rollback"].includes(mode));
 const id=process.argv[3];
 assert.match(id,/^[0-9a-f]{64}$/);
 const release=get("staged-"+id+".json");
 assert.equal(release.hashes.platform,id);
 assert.equal(release.ddl,hash(ddl));
 assert.equal(release.others,others);
 assert.deepEqual(release.inv,inv);
 images(release.image);images(pin);
 const next=target(release.image);
 const check=image=>{
  const result=ready(prior,image);
  assert.deepEqual(spec(deploy()),target(image));
  assert.deepEqual(idle(),inv);
  assert.equal(others,inventory());
  const host=JSON.parse(run(process.execPath,["deploy/local/Check-RecoveryHost.cjs"]));
  return {...result,others,stationBase:host.stationBase,at:new Date().toISOString()};
 };
 if(mode==="verify")console.log(JSON.stringify(check(release.image)));
 if(mode==="rollback"){
  assert.deepEqual(spec(d),next);
  assert.equal(previous?.id,id);
  assert.equal(release.from,first,"Use the original deployment recovery procedure for the pre-controls template");
  const original=get("accepted-6fb443c6-a7a0-4005-a0b5-f3f9113634e7.json");
  assert.equal(original.image,first);
  images(first);
  patch(d,target(first));
  const restored=check(first);
  publish({...original,...restored});
  put("rollback-"+restored.pod+".json",JSON.stringify(restored));
  console.log(JSON.stringify(restored));
 }
 if(mode==="deploy"){
  if(previous)assert.equal(previous.image,first);
  assert.equal(release.from||pin,base.template.spec.containers[0].image);
  assert.deepEqual(spec(d),base);
  assert.equal(release.js,hash(fs.readFileSync("cmd/platform/web/app.js")));
  migrate(false);
  const dump=backup();
  assert.deepEqual(idle(),inv);
  migrate(true);
  try{
   patch(d,next);
   const result={...check(release.image),dump,id};
   publish(result);
   console.log(JSON.stringify(result));
  }catch(e){
   const live=deploy();
   if(require("node:util").isDeepStrictEqual(spec(live),next)){
    patch(live,base);
    const restored=check(base.template.spec.containers[0].image);
    if(previous)publish({...previous,...restored});
    console.log("Rollback",restored);
   }
   throw e;
  }
 }
}
