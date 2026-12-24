"use strict";
const fs=require("node:fs"),os=require("node:os"),path=require("node:path"),assert=require("node:assert/strict");
const {test}=require("node:test"),c=require("./Custody.cjs");
test("a protected receipt requires the latest matching ledger and exact generation pair",t=>{
  const dir=fs.mkdtempSync(path.join(os.tmpdir(),"ppv2-custody-"));
  t.after(()=>fs.rmSync(dir,{recursive:true,force:true}));
  const set="a".repeat(32),journal=set+"\n"+c.ledger;
  const receipt={version:1,set,journal:c.sha(journal)};
  for(const name of ["g1","g2"]){
    c.save(dir,name+".bin",name);
    receipt[name]={digest:c.sha(name),key:Buffer.alloc(32).toString("base64")};
  }
  c.save(dir,"receipt.dpapi",c.protect(Buffer.from(JSON.stringify(receipt))));
  const verify=()=>c.verify(dir,set);
  assert.throws(verify);
  for(const stale of ["broken",set+"\nvault-v1:revoke:sessions","b".repeat(32)+"\n"+c.ledger]){
    fs.writeFileSync(path.join(dir,"ledger"),stale);
    assert.throws(verify);
  }
  fs.writeFileSync(path.join(dir,"ledger"),journal);
  assert.equal(verify().length,2);
  assert.throws(()=>c.verify(dir,"b".repeat(32)));
  fs.writeFileSync(path.join(dir,"g1.bin"),"g2");
  assert.throws(verify);
  fs.writeFileSync(path.join(dir,"g1.bin"),"g1");
  fs.writeFileSync(path.join(dir,"receipt.dpapi"),"damaged");
  assert.throws(verify);
});
test("only isolated runs and exact set identifiers are accepted",()=>{
  for(const id of ["../","a".repeat(33),".".repeat(32),""]){
    assert.throws(()=>c.validate(["restore",id]));
  }
  const config={NetworkMode:"none",Tmpfs:{"/tmp/joint":"rw","/var/lib/postgresql/data":"rw"}};
  const inspect=()=>c.isolated(()=>JSON.stringify(config),"fixture");
  inspect();
  config.PortBindings={443:[{}]};
  assert.throws(inspect);
  config.PortBindings={};
  config.NetworkMode="bridge";
  assert.throws(inspect);
});
