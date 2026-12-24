"use strict";
const {test}=require("node:test");
const assert=require("node:assert/strict");
const path=require("node:path");
const os=require("node:os");
const fs=require("node:fs");
const kit=require("./Recovery.cjs");
const {promote}=require("./Install-RecoveryKit.cjs");

function temp(t) {
  const root=fs.mkdtempSync(path.join(os.tmpdir(),"v2-recovery-test-"));
  fs.mkdirSync(path.join(root,"releases"));
  t.after(()=>fs.rmSync(root,{recursive:true,force:true}));
  return root;
}
function fixture(root,label) {
  const dir=fs.mkdtempSync(path.join(root,"releases","stage-"));
  for(const file of ["platform","schema.sql","Run.cjs","RecoveryDrill.cjs","RecoveryEvidence.cjs","RecoveryEvidence.test.cjs"])
    fs.writeFileSync(path.join(dir,file),label);
  const manifest=kit.inventory(dir);
  const id=kit.sha(manifest);
  fs.writeFileSync(path.join(dir,"manifest.json"),manifest);
  fs.renameSync(dir,path.join(root,"releases",id));
  return id;
}

test("failed first launch deactivates, failed replacement retains the working selection",t=>{
  const root=temp(t), a=fixture(root,"a"), b=fixture(root,"b");
  const fail=()=>{throw Error("failed verification")};
  assert.throws(()=>promote(root,a,fail),/failed verification/);
  assert.throws(()=>kit.active(root),/No active/);
  promote(root,a,()=>{});
  assert.throws(()=>promote(root,b,fail),/failed verification/);
  assert.equal(kit.active(root).id,a);
  promote(root,b,()=>{});
  assert.throws(()=>kit.rollback(root,a),/Stale/);
  assert.equal(kit.rollback(root,b).current,a);
  assert.equal(kit.rollback(root,a).current,null);
});
test("tamper, substituted manifest and redirected pointer fail before execution",t=>{
  const root=temp(t), a=fixture(root,"a");
  promote(root,a,()=>{});
  const dir=kit.active(root).dir;
  fs.appendFileSync(path.join(dir,"schema.sql"),"--changed");
  assert.throws(()=>kit.active(root),/checksum/);
  fs.writeFileSync(path.join(dir,"manifest.json"),kit.inventory(dir));
  assert.throws(()=>kit.active(root),/checksum/);
  kit.writeSelection(root,{current:"../elsewhere",previous:null});
  assert.throws(()=>kit.active(root),/Invalid selection/);
});
test("a linked release and concurrent promotion are rejected",t=>{
  const root=temp(t), a=fixture(root,"a");
  const dir=kit.open(root,a).dir;
  const target=path.join(root,"releases","0".repeat(64));
  fs.symlinkSync(dir,target,"junction");
  assert.throws(()=>kit.open(root,"0".repeat(64)),/link/);
  kit.locked(root,()=>assert.throws(()=>kit.locked(root,()=>{}),{code:"EEXIST"}));
  kit.locked(root,()=>{});
});
