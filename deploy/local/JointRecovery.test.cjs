"use strict";
const {test}=require("node:test"),assert=require("node:assert/strict");
const fs=require("node:fs"),os=require("node:os"),path=require("node:path");
const kit=require("./JointRecovery.cjs");
function fixture(t){
  const root=fs.mkdtempSync(path.join(os.tmpdir(),"ppv2-pair-test-"));
  t.after(()=>fs.rmSync(root,{recursive:true,force:true}));
  function release(label){
    const dir=path.join(root,label);
    fs.mkdirSync(dir);
    for(const name of ["JointRun.cjs","schema.sql","sms","mailbox","whatsapp","statebackup-storage","statebackup","platform"])
      fs.writeFileSync(path.join(dir,name),name+label);
    const manifest=kit.inventory(dir);
    fs.writeFileSync(path.join(dir,"manifest.json"),manifest);
    const id=kit.sha(manifest);
    fs.renameSync(dir,path.join(root,id));
    return id;
  }
  const previous=release("old"),current=release("new");
  kit.select(root,current,previous);
  return {root,current,previous};
}
test("rollback requires current version and verified previous package",t=>{
  const {root,current,previous}=fixture(t);
  assert.throws(()=>kit.main(root,["rollback",previous]));
  assert.equal(kit.main(root,["status"]).current,current);
  kit.locked(root,()=>assert.throws(()=>kit.locked(root,()=>{})));
  assert.equal(kit.main(root,["rollback",current]).current,previous);
  assert.throws(()=>kit.main(root,["rollback",previous]));
});
test("changed binaries and unexpected files fail before execution",t=>{
  const {root,current,previous}=fixture(t);
  fs.appendFileSync(path.join(root,previous,"platform"),"x");
  assert.throws(()=>kit.main(root,["rollback",current]));
  fs.writeFileSync(path.join(root,current,"unexpected"),"");
  assert.throws(()=>kit.main(root,["run"]));
  assert.equal(kit.pointer(root).current,current);
});
test("selection cannot escape the installation",t=>{
  const {root}=fixture(t);
  fs.writeFileSync(path.join(root,"current.json"),JSON.stringify({current:"../outside",previous:null}));
  assert.throws(()=>kit.main(root,["run"]));
});
