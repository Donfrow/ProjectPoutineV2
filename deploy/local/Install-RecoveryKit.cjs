"use strict";
const fs=require("node:fs");
const path=require("node:path");
const os=require("node:os");
const assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process");
const {build}=require("./Build-RecoveryKit.cjs");
const kit=require("./Recovery.cjs");
const home=path.resolve(__dirname,"../../bin/projectpoutine-v2");
const root=path.join(home,"recovery");
const releases=path.join(root,"releases");
const launcher=path.join(root,"Recovery.cjs");

function promote(base,id,verify){
  const old=kit.selection(base);
  if(old.current)kit.open(base,old.current);
  kit.open(base,id);
  const next=old.current===id ? old : {current:id,previous:old.current};
  kit.writeSelection(base,next);
  try{
    assert.equal(kit.active(base).id,id);
    verify();
    assert.equal(kit.active(base).id,id);
  }catch(error){
    kit.writeSelection(base,old);
    throw error;
  }
}

function install(){
  if(process.argv.length!==2)throw Error("This installer only targets the local V2 runtime");
  kit.direct(home,true);
  for(const folder of [root,releases]){
    if(!fs.existsSync(folder))fs.mkdirSync(folder,{mode:0o700});
    kit.direct(folder,true);
  }
  kit.locked(root,()=>{
    const source=path.join(__dirname,"Recovery.cjs");
    if(!fs.existsSync(launcher))fs.copyFileSync(source,launcher,fs.constants.COPYFILE_EXCL);
    assert.ok(fs.readFileSync(kit.direct(launcher)).equals(fs.readFileSync(source)),"Installed launcher differs");
    const stage=fs.mkdtempSync(path.join(releases,".stage-"));
    let staged=true;
    try{
      build(stage);
      const manifest=kit.inventory(stage);
      const id=kit.sha(manifest);
      const hashes=JSON.parse(manifest).hashes;
      // Fail closed on an unreviewed change to the previously exercised inputs.
      const baseline=JSON.parse(fs.readFileSync(path.resolve(__dirname,
        "../../build_docs_v2/evidence/recovery-3.59-3.68/qualification.json"),"utf8")).report;
      assert.equal(hashes.platform,baseline.digest,"Requalify the Linux harness first");
      assert.equal(hashes["schema.sql"],baseline.schema,"Requalify the schema first");
      fs.writeFileSync(path.join(stage,"manifest.json"),manifest,{flag:"wx"});
      const dest=path.join(releases,id);
      if(!fs.existsSync(dest)){fs.renameSync(stage,dest);staged=false}
      const candidate=kit.open(root,id);
      console.log("Candidate",id);
      kit.execute(candidate,"test");
      kit.execute(candidate,"run");
      promote(root,id,()=>{
        const invoke=action=>execFileSync(process.execPath,[launcher,action],{
          cwd:os.tmpdir(),windowsHide:true,encoding:"utf8",stdio:["ignore","pipe","inherit"]
        });
        assert.equal(JSON.parse(invoke("status")).release,id);
        const output=invoke("run");
        if(!output.startsWith("RELEASE "+id))throw Error("Wrong active release");
        const line=output.split(/\r?\n/).find(s=>s.startsWith("EVIDENCE ")).slice(9);
        const parsed=JSON.parse(line);
        const receipt=path.join(root,"receipt-"+parsed.report.run+".json");
        fs.writeFileSync(receipt,line+"\n",{flag:"wx",flush:true});
        console.log("Post-deployment receipt",receipt);
        process.stdout.write(output);
      });
      console.log("Installed",launcher,id);
    }finally{
      if(staged)fs.rmSync(kit.direct(stage,true),{recursive:true,force:true});
    }
  });
}
module.exports={promote};
if(require.main===module)install();
