"use strict";
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const kit=require("./JointRecovery.cjs"),builder=require("./Build-RecoveryKit.cjs");
const root=path.resolve(__dirname,"../../bin/projectpoutine-v2/joint-recovery");
const launcher=path.join(root,"JointRecovery.cjs");
assert.equal(process.argv.length,2);
fs.mkdirSync(root,{recursive:true});
kit.locked(root,()=>{
  const {current}=kit.pointer(root);
  if(current)kit.check(path.join(root,current),current);
  const source=path.join(__dirname,"JointRecovery.cjs");
  if(fs.existsSync(launcher))assert.equal(kit.sha(fs.readFileSync(kit.direct(launcher))),kit.sha(fs.readFileSync(source)));
  const stage=fs.mkdtempSync(path.join(root,".stage-"));
  try{
    for(const pkg of ["internal/sms","internal/mailbox","internal/whatsapp","internal/statebackup","cmd/statebackup","cmd/platform"]){
      const name=pkg==="internal/statebackup"?"statebackup-storage":path.basename(pkg);
      builder.compile(pkg,path.join(stage,name));
    }
    fs.writeFileSync(path.join(stage,"schema.sql"),builder.schema(true,false),{flag:"wx"});
    fs.copyFileSync(path.join(__dirname,"Test-CallbackNext.cjs"),path.join(stage,"JointRun.cjs"),fs.constants.COPYFILE_EXCL);
    const manifest=kit.inventory(stage),id=kit.sha(manifest),dest=path.join(root,id);
    fs.writeFileSync(path.join(stage,"manifest.json"),manifest,{flag:"wx",flush:true});
    const result=kit.drill(stage,id);
    if(!fs.existsSync(launcher))fs.copyFileSync(source,launcher,fs.constants.COPYFILE_EXCL);
    if(!fs.existsSync(dest))fs.renameSync(stage,dest);
    kit.check(dest,id);
    if(current!==id)kit.select(root,id,current);
    try{console.log(JSON.stringify({candidate:result,installed:kit.main(root,["run"])}))}
    catch(e){
      if(current && current!==id)kit.select(root,current,null);
      else if(!current)fs.renameSync(path.join(root,"current.json"),path.join(root,"failed-"+id+".json"));
      throw e;
    }
  }finally{fs.rmSync(stage,{recursive:true,force:true})}
});
