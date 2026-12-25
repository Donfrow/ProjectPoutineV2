"use strict";
// Deploy the read-only status command beside the V2 kubeconfig. Keep the
// relative path to the V2 root identical in the source and installed trees.
const path=require("node:path"),fs=require("node:fs"),assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process");
const {randomUUID,createHash}=require("node:crypto");
const dir=path.resolve(__dirname,"../../bin/projectpoutine-v2");
const files=["Check-RecoveryHost.cjs","Check-InstalledFeatures.cjs","Check-StateRelease.cjs","FreeSwitchTopology.cjs","StationGeneration.cjs"];
const digest=file=>createHash("sha256").update(fs.readFileSync(file)).digest("hex");
const verify=base=>JSON.parse(execFileSync(process.execPath,[path.join(base,files[2])],
  {windowsHide:true,encoding:"utf8",timeout:240000,stdio:["ignore","pipe","inherit"]}));
assert.equal(process.argv.length,2);
assert.equal(path.relative(dir,fs.realpathSync.native(dir)),"");
const before=verify(__dirname);
const hashes={};
const pinned={
 "Check-RecoveryHost.cjs":"27937547f93e08b813cabada568097cd28a80d5aea0438d9f56326cb357902df",
 "Check-StateRelease.cjs":"bbdf4d2769daca5ae8e118faa968ad30b083518a4b17a42b4c71ae5a0623514c",
 "Check-InstalledFeatures.cjs":"a3b36e366ac376bb510ae6e3e62d8e31dc2b0ab258120688d6879643cfc6da2b",
 "FreeSwitchTopology.cjs":"f0ed69c8af937b888335c148bc321b255a87af23d383e0ea134e7c7003f96445"
};
const updated=[];
try {
for(const file of files){
 const target=path.join(dir,file);
 if(!fs.existsSync(target))continue;
 assert.ok(fs.lstatSync(target).isFile());
 const actual=digest(target);
 if(actual!==digest(path.join(__dirname,file)))assert.equal(actual,pinned[file],"Unrecognized installed tool");
}
for(const name of [files[4],files[3],files[1],files[0],files[2]]){
  const source=path.join(__dirname,name),dest=path.join(dir,name);
  hashes[name]=digest(source);
  if(fs.existsSync(dest)){
    assert.ok(fs.lstatSync(dest).isFile());
    if(hashes[name]===digest(dest))continue;
    assert.equal(pinned[name],digest(dest));
    const backup=dest+".before-c15";
    if(!fs.existsSync(backup))fs.copyFileSync(dest,backup,fs.constants.COPYFILE_EXCL);
    assert.equal(digest(backup),pinned[name]);
  }
  const tmp=path.join(dir,".status-"+randomUUID());
  fs.copyFileSync(source,tmp,fs.constants.COPYFILE_EXCL);
  assert.equal(digest(tmp),hashes[name]);
  if(fs.existsSync(dest))assert.equal(digest(dest),pinned[name]);
  fs.renameSync(tmp,dest);
  if(pinned[name])updated.push(name);
}
const after=verify(dir);
const {at:ignored,...a}=before,{at:completed,...b}=after;
assert.deepEqual(a,b);
console.log(JSON.stringify({hashes,installed:after}));

} catch(e) {
  for(const name of updated.reverse()){
    const dest=path.join(dir,name),backup=dest+".before-c15";
    if(fs.existsSync(backup)&&digest(backup)===pinned[name]&&digest(dest)===hashes[name])fs.copyFileSync(backup,dest);
  }
  throw e;
}
