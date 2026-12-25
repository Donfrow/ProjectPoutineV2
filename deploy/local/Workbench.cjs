"use strict";
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {createHash}=require("node:crypto");
const hash=file=>createHash("sha256").update(fs.readFileSync(path.join(__dirname,file))).digest("hex");
function run(root,args){
  const r=JSON.parse(fs.readFileSync(path.join(root,"selected.json")));
  assert.equal(r.entry,hash("Workbench.cjs"));
  assert.equal(r.launcher,hash("ConnectorLab.cjs"));
  const base=require("./ConnectorLab.cjs");
  const lock=path.join(root,"busy"),fd=fs.openSync(lock,"wx");
  try{
    if(!["agent","admin","quality","peer","reporting","foreign","mailadmin","station"].includes(args[0]))return base.main(r,args);
    if(args.length<3 || args.length>9 || !args.every(x=>/^[a-zA-Z0-9_-]{1,64}$/.test(x)))throw Error("Invalid role command");
    base.guard(r);
    assert.equal(base.exec(r,"sha256sum","/usr/local/bin/connectorlab").split(" ")[0],r.release);
    const result=JSON.parse(base.exec(r,"/usr/local/bin/connectorlab","work",...args));
    if(result?.refused)throw Error("Service refused "+result.refused);
    return result;
  }finally{fs.closeSync(fd);fs.unlinkSync(lock)}
}
module.exports={run};
if(require.main===module){
  try{console.log(JSON.stringify(run(__dirname,process.argv.slice(2))))}
  catch(e){console.error("Workbench command refused.",e.message);process.exitCode=1}
}
