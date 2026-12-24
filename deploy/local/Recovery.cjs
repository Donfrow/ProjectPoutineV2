"use strict";
// Installed operator entry. Only Node builtins are loaded before validation.
const fs = require("node:fs");
const path = require("node:path");
const {createHash,randomUUID} = require("node:crypto");
const {execFileSync} = require("node:child_process");
const assert = require("node:assert/strict");
const files = ["platform","schema.sql","Run.cjs","RecoveryDrill.cjs","RecoveryEvidence.cjs","RecoveryEvidence.test.cjs"];
const sha = bytes => createHash("sha256").update(bytes).digest("hex");
const idPattern = /^[a-f0-9]{64}$/;
function direct(name, directory=false) {
  const stat=fs.lstatSync(name);
  if (stat.isSymbolicLink() || !(directory ? stat.isDirectory() : stat.isFile() && stat.nlink===1) ||
      path.relative(path.resolve(name),fs.realpathSync.native(name))!=="") {
    throw Error("Unexpected link or file type: "+path.basename(name));
  }
  return name;
}
function read(parent,name) {
  return fs.readFileSync(direct(path.join(parent,name)));
}
function inventory(dir) {
  direct(dir,true);
  const hashes={};
  for(const file of files) hashes[file]=sha(read(dir,file));
  return JSON.stringify({format:1,launcher:sha(fs.readFileSync(__filename)),hashes});
}
function open(root,id) {
  if(!idPattern.test(id)||typeof id!=="string")throw Error("Invalid release ID");
  direct(root,true);
  direct(path.join(root,"releases"),true);
  const dir=direct(path.join(root,"releases",id),true);
  assert.deepEqual(fs.readdirSync(dir).sort(),[...files,"manifest.json"].sort());
  const manifest=read(dir,"manifest.json");
  if(sha(manifest)!==id || manifest.toString()!==inventory(dir))throw Error("Release checksum mismatch");
  return {dir,id,hashes:JSON.parse(manifest).hashes};
}
function selection(root) {
  direct(root,true);
  if(!fs.readdirSync(root).includes("current.json"))return {current:null,previous:null};
  const raw=read(root,"current.json").toString();
  const {current,previous}=JSON.parse(raw);
  if(raw!==JSON.stringify({current,previous})) throw Error("Invalid current pointer");
  for(const id of [current,previous]) if(id!==null && (typeof id!=="string"||!idPattern.test(id)))throw Error("Invalid selection");
  return {current,previous};
}
function writeSelection(root,value) {
  const next=path.join(root,"."+randomUUID()+".tmp");
  fs.writeFileSync(next,JSON.stringify(value),{flag:"wx",flush:true});
  fs.renameSync(next,path.join(root,"current.json"));
}
function locked(root,fn) {
  direct(root,true);
  const file=path.join(root,"promotion.lock");
  const handle=fs.openSync(file,"wx");
  try{return fn()}finally{fs.closeSync(handle);fs.unlinkSync(file)}
}
function rollback(root,expected) {
  const old=selection(root);
  if(!old.current||old.current!==expected)throw Error("Stale release selection");
  if(old.previous)open(root,old.previous);
  writeSelection(root,{current:old.previous,previous:null});
  return selection(root);
}
function active(root) {
  const {current}=selection(root);
  if(!current)throw Error("No active recovery release");
  return open(root,current);
}
function execute(release,action) {
  const {dir,id,hashes}=release;
  const options={cwd:dir,windowsHide:true,encoding:"utf8"};
  if(action==="status")return console.log(JSON.stringify({release:id,hashes}));
  if(action==="check"){
    execFileSync(process.execPath,["RecoveryEvidence.cjs","--json"],{...options,stdio:"inherit"});
    return;
  }
  if(action==="test"){
    execFileSync(process.execPath,["--test","RecoveryEvidence.test.cjs"],{...options,stdio:"inherit"});
    return;
  }
  if(action!=="run")throw Error("Expected status, test, check, run or rollback RELEASE");
  const log=execFileSync(process.execPath,["Run.cjs"],{...options,stdio:["ignore","pipe","inherit"]});
  const lines=log.split(/\r?\n/).filter(s=>s.startsWith("EVIDENCE "));
  if(lines.length!==1)throw Error("Missing or ambiguous run evidence");
  const input=lines[0].slice(9);
  const verified=JSON.parse(execFileSync(process.execPath,["RecoveryEvidence.cjs","--json"],{...options,input}));
  const {report}=JSON.parse(input);
  if(verified.hostedApproval!==false || report.digest!==hashes.platform || report.schema!==hashes["schema.sql"])
    throw Error("Evidence does not match the selected package");
  console.log("RELEASE "+id);
  process.stdout.write(log);
}
module.exports={open,active,selection,writeSelection,rollback,locked,inventory,direct,execute,sha};
if(require.main===module) {
  try{
    const [action,expected,...extra]=process.argv.slice(2);
    if(extra.length || (expected!==undefined && action!=="rollback"))throw Error("Unexpected argument");
    if(action==="rollback")console.log(locked(__dirname,()=>rollback(__dirname,expected)));
    else execute(active(__dirname),action);
  }catch(err){
    console.error("Recovery command failed:",err.status ? "command exit "+err.status : err.message);
    process.exitCode=1;
  }
}
