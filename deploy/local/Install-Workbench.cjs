"use strict";
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const base=require("./ConnectorLab.cjs"),{build,create}=require("./Install-ConnectorLab.cjs");
const {locked}=require("./JointRecovery.cjs"),{schema}=require("./Build-RecoveryKit.cjs"),{verify}=require("./Test-Workbench.cjs");
const root=path.resolve(__dirname,"../../bin/projectpoutine-v2/workbench");
const callbacks=process.argv[2]==="--callbacks";
const current=path.join(root,callbacks?"callbacks":"current");
function prepare(stage,record){
  for(const name of ["Workbench.cjs","ConnectorLab.cjs"])fs.copyFileSync(path.join(__dirname,name),path.join(stage,name),fs.constants.COPYFILE_EXCL);
  record.entry=base.sha(fs.readFileSync(path.join(stage,"Workbench.cjs")));
  fs.writeFileSync(path.join(stage,"selected.json"),JSON.stringify(record),{flag:"wx",flush:true});
}
const test=process.argv[2]==="--test";
assert.ok(process.argv.length===2||test||(callbacks&&process.argv.length===3));
fs.mkdirSync(root,{recursive:true});
locked(root,()=>{
  if(!test)assert.ok(!fs.existsSync(current),"Existing workbench preserved");
  const dir=fs.mkdtempSync(path.join(root,".build-"));
  try{
    const file=path.join(dir,"workbench"),ddl=schema(true,false);
    build(file,true);
    const candidate=create(file,ddl,true);
    let checked;
    try{
      prepare(dir,candidate);
      checked=verify(dir,"trial",callbacks?["callback"]:test&&process.argv.length>3?process.argv.slice(3):undefined);
    }catch(e){
      const log=base.exec(candidate,"tail","-n","8","/lab/serve.log");
      console.error(log.split("\n").filter(x=>/^database [A-Z0-9]{5} [a-z_0-9]*$/.test(x)));
      throw e;
    }finally{
      base.guard(candidate);
      base.docker(["rm","-fv",candidate.id]);
    }
    if(test){console.log(JSON.stringify(checked));return}
    const stage=fs.mkdtempSync(path.join(root,".pending-"));
    const live=create(file,ddl,false);
    try{
      assert.equal(live.release,candidate.release);
      prepare(stage,live);
      const installed=verify(stage,"installed",callbacks?["callback"]:undefined);
      fs.renameSync(stage,current);
      console.log(JSON.stringify({live,candidate:checked,installed}));
    }catch(e){
      base.guard(live);
      base.docker(["stop",live.id]);
      throw e;
    }
  }finally{fs.rmSync(dir,{force:true,recursive:true})}
});
