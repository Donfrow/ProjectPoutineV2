"use strict";
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {spawnSync}=require("node:child_process"),{createHash}=require("node:crypto");
const sha=x=>createHash("sha256").update(x).digest("hex");
const ledger="vault-v1:purge:recording-2:revoke:sessions";
const generations=["g1","g2"],max=16<<20;
function validate(args){
  assert.ok(args.length===2 && ["capture","restore"].includes(args[0]) && /^[a-f0-9]{32}$/.test(args[1]));
}
function isolated(docker,id){
  const h=JSON.parse(docker(["inspect","--format","{{json .HostConfig}}",id]));
  assert.ok(h.NetworkMode==="none" && !h.PublishAllPorts && !Object.keys(h.PortBindings||{}).length &&
    !h.Binds?.length && h.Tmpfs["/tmp/joint"] && h.Tmpfs["/var/lib/postgresql/data"]);
}
function pipe(exe,args,input){
  const env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!/^(DOCKER_|NODE_|LD_|DYLD_)/i.test(k)));
  const result=spawnSync(exe,args,{input,env,timeout:30000,maxBuffer:max+1024,windowsHide:true});
  if(result.status!==0)throw Error("Private pipe failed");
  return result.stdout;
}
function protect(bytes,open=false){
  const ps=path.join(process.env.SystemRoot,"System32/WindowsPowerShell/v1.0/powershell.exe");
  const script="$ErrorActionPreference='Stop'; Add-Type -AssemblyName System.Security; "+
    "$b=[Convert]::FromBase64String([Console]::In.ReadToEnd()); "+
    "$r=[Security.Cryptography.ProtectedData]::"+(open?"Unprotect":"Protect")+
    "($b,[Text.Encoding]::ASCII.GetBytes('ProjectPoutineV2-Vault-1'),'CurrentUser'); "+
    "[Console]::Out.Write([Convert]::ToBase64String($r))";
  return Buffer.from(pipe(ps,["-NonInteractive","-NoProfile","-Command",script],bytes.toString("base64")).toString(),"base64");
}
function direct(file,dir=false,limit=max){
  const s=fs.lstatSync(file);
  assert.ok(!s.isSymbolicLink() && (dir?s.isDirectory():s.isFile() && s.nlink===1 && s.size>0 && s.size<=limit));
  assert.equal(path.relative(file,fs.realpathSync.native(file)),"");
  return file;
}
function read(dir,name,limit){return fs.readFileSync(direct(path.join(dir,name),false,limit))}
function save(dir,name,bytes){fs.writeFileSync(path.join(dir,name),bytes,{flag:"wx",flush:true})}
function verify(dir,set){
  direct(dir,true);
  const receipt=JSON.parse(protect(read(dir,"receipt.dpapi",8192),true));
  assert.ok(receipt.set===set && receipt.version===1);
  const journal=read(dir,"ledger",512);
  assert.ok(sha(journal)===receipt.journal && journal.toString()===set+"\n"+ledger);
  return generations.map(name=>{
    const data=read(dir,name+".bin"),key=Buffer.from(receipt[name].key,"base64");
    assert.ok(sha(data)===receipt[name].digest && key.length===32);
    return {name,data,key};
  });
}
const home=set=>path.join(__dirname,"..","sets",set);
function capture(id,set){
  const dest=home(set),parent=direct(path.dirname(dest),true);
  const dir=fs.mkdtempSync(path.join(parent,".pending-"));
  const get=name=>pipe("docker",["--context","desktop-linux","exec","-u","postgres",id,"cat","/tmp/joint/"+name]);
  const journal=Buffer.from(set+"\n"+ledger);
  const receipt={version:1,set,journal:sha(journal)};
  for(const name of generations){
    const data=get(name+".bin"),key=get(name+".key");
    assert.ok(key.length===32 && data.length>32 && data.length<=max);
    save(dir,name+".bin",data);
    receipt[name]={digest:sha(data),key:key.toString("base64")};
  }
  assert.ok(receipt.g1.digest!==receipt.g2.digest);
  save(dir,"receipt.dpapi",protect(Buffer.from(JSON.stringify(receipt))));
  assert.throws(()=>verify(dir,set));
  assert.ok(!fs.existsSync(dest));
  save(dir,"ledger",journal);
  verify(dir,set);
  fs.renameSync(dir,dest);
  console.log("PUBLISHED_OK");
}
function restore(docker,id,db,set){
  const files=verify(home(set),set);
  const put=(name,bytes)=>pipe("docker",["--context","desktop-linux","exec","-i","-u","postgres",id,"sh","-ec",
    'umask 077; set -C; cat > "$1"',"vault","/tmp/joint/"+name],bytes);
  for(const {name,data,key} of files){put(name+".bin",data);put(name+".key",key)}
  put("ledger",Buffer.from(ledger));
  docker(["cp",path.join(__dirname,"platform"),id+":/tmp/platform"]);
  docker(["exec",id,"chmod","755","/tmp/platform"]);
  const args=["exec","-u","postgres","-e","V2_VAULT=1","-e","V2_CALLBACK_OFFER_TEST_DSN=host=/var/run/postgresql dbname="+db+" user=postgres sslmode=disable",id,"/tmp/platform","-test.run=^TestVaultRestore$","-test.v","-test.timeout=120s"];
  try{console.log(docker(args))}catch(e){console.error(e.stdout);throw e}
}
module.exports={validate,isolated,capture,restore,verify,protect,sha,direct,read,save,ledger};
