"use strict";
// Portable, local-only launcher. Verify inventory before executing any packaged code.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {createHash,randomUUID}=require("node:crypto");
const {spawnSync}=require("node:child_process");
const files=["JointRun.cjs","schema.sql","sms","mailbox","whatsapp","statebackup-storage","statebackup","platform"];
const sha=b=>createHash("sha256").update(b).digest("hex");
const valid=id=>typeof id==="string"&&/^[0-9a-f]{64}$/.test(id);
function direct(p,dir=false){
  const s=fs.lstatSync(p);
  assert.ok(!s.isSymbolicLink() && (dir?s.isDirectory():s.isFile()&&s.nlink===1));
  assert.equal(path.relative(p,fs.realpathSync.native(p)),"");
  return p;
}
function read(dir,file){return fs.readFileSync(direct(path.join(dir,file)))}
function inventory(dir){
  const hashes=Object.fromEntries(files.map(file=>[file,sha(read(dir,file))]));
  return JSON.stringify({version:1,launcher:sha(fs.readFileSync(__filename)),hashes});
}
function check(dir,id){
  direct(dir,true);
  assert.ok(valid(id));
  assert.deepEqual(fs.readdirSync(dir).sort(),[...files,"manifest.json"].sort());
  const bytes=read(dir,"manifest.json");
  assert.equal(sha(bytes),id);
  assert.equal(bytes.toString(),inventory(dir));
  return JSON.parse(bytes).hashes;
}
function pointer(root){
  direct(root,true);
  if(!fs.readdirSync(root).includes("current.json"))return {current:null,previous:null};
  const raw=read(root,"current.json").toString();
  const {current,previous}=JSON.parse(raw);
  assert.ok(valid(current) && (previous===null || valid(previous)));
  assert.equal(raw,JSON.stringify({current,previous}));
  return {current,previous};
}
function select(root,current,previous){
  check(path.join(root,current),current);
  const temp=path.join(root,"."+randomUUID());
  fs.writeFileSync(temp,JSON.stringify({current,previous}),{flag:"wx",flush:true});
  fs.renameSync(temp,path.join(root,"current.json"));
}
function locked(root,fn){
  direct(root,true);
  const file=path.join(root,"release.lock");
  const fd=fs.openSync(file,"wx");
  try{return fn()}finally{fs.closeSync(fd);fs.unlinkSync(file)}
}
function drill(dir,id){
  const hashes=check(dir,id);
  const start=Date.now();
  const p=spawnSync(process.execPath,["JointRun.cjs"],{cwd:dir,windowsHide:true,encoding:"utf8",timeout:300000,maxBuffer:8<<20});
  if(p.status!==0){
    // Only synthetic fixture failures, never include database values or credentials.
    const causes=(p.stdout+"\n"+p.stderr).split(/\r?\n/).filter(x=>/FAIL:|\.go:\d+:|^Error:|^panic:|^Error response/.test(x));
    throw Error("Drill failed "+causes.slice(0,8).map(line=>line.slice(0,200)).join(" "));
  }
  const lines=p.stdout.split(/\r?\n/);
  const tests=lines.filter(s=>s.startsWith("--- PASS: ")).map(s=>s.split(" ")[2]);
  assert.equal(new Set(tests).size,20);
  assert.equal(lines.filter(s=>s==="JOINT_OK").length,5);
  assert.equal(lines.filter(s=>/^Removed isolated V2 fixture [0-9a-f]{64}$/.test(s)).length,1);
  check(dir,id);
  return {release:id,platform:hashes.platform,schema:hashes["schema.sql"],completed:new Date().toISOString(),
    elapsedMs:Date.now()-start,restores:5,tests,cleaned:true,hostedApproval:false};
}
function main(root,args){
  const [action,expected,...more]=args;
  assert.ok(!more.length);
  const {current,previous}=pointer(root);
  assert.ok(current,"No release selected");
  const dir=path.join(root,current);
  if(action==="rollback"){
    assert.ok(previous&&expected===current);
    select(root,previous,null);
    return pointer(root);
  }
  assert.equal(expected,undefined);
  if(action==="status")return {current,previous,hashes:check(dir,current)};
  if(action==="run")return drill(dir,current);
  throw Error("Expected status, run or rollback RELEASE");
}
module.exports={inventory,sha,check,direct,select,pointer,locked,drill,main};
if(require.main===module){
  try{console.log(JSON.stringify(locked(__dirname,()=>main(__dirname,process.argv.slice(2)))))}
  catch(err){console.error("Joint recovery failed",err.message);process.exitCode=1}
}
