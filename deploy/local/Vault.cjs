"use strict";
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {spawnSync}=require("node:child_process"),{randomUUID,createHash}=require("node:crypto");
const sha=x=>createHash("sha256").update(x).digest("hex");
const files=["VaultRun.cjs","Custody.cjs","platform","schema.sql","statebackup-storage","statebackup","sms","mailbox","whatsapp"];
function inventory(dir){
  const hashes={launcher:sha(fs.readFileSync(__filename))};
  for(const file of files){
    const p=path.join(dir,file),s=fs.lstatSync(p);
    assert.ok(s.isFile() && s.nlink===1 && path.relative(p,fs.realpathSync.native(p))==="");
    hashes[file]=sha(fs.readFileSync(p));
  }
  return JSON.stringify(hashes);
}
function check(dir,id){
  assert.ok(/^[a-f0-9]{64}$/.test(id));
  assert.deepEqual(fs.readdirSync(dir).sort(),[...files].sort());
  assert.equal(sha(inventory(dir)),id);
}
function run(dir,id,existing){
  const set=existing??randomUUID().replaceAll("-","");
  assert.ok(/^[a-f0-9]{32}$/.test(set));
  const start=Date.now(),cleanup=[];
  function phase(action){
    check(dir,id);
    const p=spawnSync(process.execPath,["VaultRun.cjs",action,set],{cwd:dir,encoding:"utf8",timeout:300000,windowsHide:true,maxBuffer:8<<20});
    const lines=((p.stdout||"")+"\n"+(p.stderr||"")).split(/\r?\n/);
    if(p.status!==0)throw Error(action+" failed "+lines.flatMap(x=>x.match(/[a-z_]+\.go:\d+|FAIL: Test\w+|pg_restore: error|AssertionError/g)||[]).slice(0,8).join(" "));
    const removed=lines.filter(x=>/^Removed isolated V2 fixture [a-f0-9]{64}$/.test(x));
    assert.equal(removed.length,1);
    cleanup.push(removed[0].slice(-64));
    assert.ok(!lines.some(x=>x.includes("--- SKIP:")));
    check(dir,id);
    return lines;
  }
  let tests=[];
  if(!existing){
    const lines=phase("capture");
    tests=lines.filter(x=>x.startsWith("--- PASS: ")).map(x=>x.split(" ")[2]);
    assert.equal(new Set(tests).size,20);
    assert.equal(lines.filter(x=>x==="JOINT_OK").length,5);
    for(const tag of ["CONNECTORS_OK","PUBLISHED_OK"])assert.ok(lines.includes(tag));
  }
  const lines=phase("restore");
  assert.ok(lines.some(x=>x.startsWith("--- PASS: TestVaultRestore ")));
  const results=lines.filter(x=>x.startsWith("VAULT_OK ")).map(x=>JSON.parse(x.slice(9)));
  assert.deepEqual(results.map(x=>x.generation),[1,2]);
  assert.ok(results.every(x=>x.rows===10000 && x.media===2 && x.files>0 && x.sessionsRemoved>0));
  assert.equal(new Set(cleanup).size,cleanup.length);
  return {release:id,set,completed:new Date().toISOString(),elapsedMs:Date.now()-start,tests,
    connectors:existing?"not rerun":"passed",jointRestores:existing?0:5,results,removed:cleanup,hostedApproval:false};
}
function main(root,[action,set,...extra]){
  assert.ok(!extra.length && (action==="restore"?!!set:set===undefined));
  const id=fs.readFileSync(path.join(root,"current"),"ascii");
  const dir=path.join(root,id);
  check(dir,id);
  if(action==="status")return {release:id,hashes:JSON.parse(inventory(dir))};
  assert.ok(["run","restore"].includes(action));
  return run(dir,id,set);
}
module.exports={inventory,check,run,main,sha};
if(require.main===module){
  try{console.log(JSON.stringify(main(__dirname,process.argv.slice(2))))}
  catch(e){console.error(e.message);process.exitCode=1}
}
