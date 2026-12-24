"use strict";
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const kit=require("./Vault.cjs"),builder=require("./Build-RecoveryKit.cjs"),{locked,direct}=require("./JointRecovery.cjs");
const root=path.resolve(__dirname,"../../bin/projectpoutine-v2/vault");
assert.equal(process.argv.length,2);
fs.mkdirSync(root,{recursive:true});
locked(root,()=>{
  fs.mkdirSync(path.join(root,"sets"),{recursive:true});
  direct(path.join(root,"sets"),true);
  const current=path.join(root,"current"),launcher=path.join(root,"Vault.cjs");
  const source=path.join(__dirname,"Vault.cjs");
  if(fs.existsSync(launcher))assert.ok(fs.readFileSync(direct(launcher)).equals(fs.readFileSync(source)));
  const prior=fs.existsSync(current)?kit.main(root,["status"]).release:null;
  const stage=fs.mkdtempSync(path.join(root,".stage-"));
  const select=id=>{
    const tmp=path.join(root,".select-"+require("node:crypto").randomUUID());
    fs.writeFileSync(tmp,id,{flag:"wx",flush:true});
    fs.renameSync(tmp,current);
  };
  try{
    for(const pkg of ["internal/sms","internal/mailbox","internal/whatsapp","internal/statebackup","cmd/statebackup","cmd/platform"])
      builder.compile(pkg,path.join(stage,pkg==="internal/statebackup"?"statebackup-storage":path.basename(pkg)));
    fs.writeFileSync(path.join(stage,"schema.sql"),builder.schema(true,false),{flag:"wx"});
    for(const name of ["Custody.cjs","VaultRun.cjs"])
      fs.copyFileSync(path.join(__dirname,name==="VaultRun.cjs"?"Test-CallbackNext.cjs":name),path.join(stage,name));
    const id=kit.sha(kit.inventory(stage)),dest=path.join(root,id);
    const candidate=kit.run(stage,id);
    if(!fs.existsSync(dest))fs.renameSync(stage,dest);
    kit.check(dest,id);
    if(!fs.existsSync(launcher))fs.copyFileSync(source,launcher,fs.constants.COPYFILE_EXCL);
    if(prior!==id)select(id);
    try{
      const installed=kit.main(root,["run"]);
      console.log(JSON.stringify({prior,candidate,installed}));
    }catch(e){
      if(prior)select(prior);
      else fs.renameSync(current,path.join(root,"failed-"+candidate.set));
      throw e;
    }
  }finally{fs.rmSync(stage,{recursive:true,force:true})}
});
