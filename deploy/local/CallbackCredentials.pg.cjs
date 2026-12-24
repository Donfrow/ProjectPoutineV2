"use strict";
// Standalone integration test, no network, no mounts, no installed release.
const crypto=require("node:crypto"),assert=require("node:assert/strict"),fs=require("node:fs");
const {prepare,sql,terminate}=require("./CallbackCredentials.cjs");
const docker=(args,input)=>{
 const result=require("node:child_process").spawnSync("docker",["--context","desktop-linux",...args],
  {input,encoding:"utf8",timeout:40000,windowsHide:true});
 if(result.status!==0)throw Error("isolated PostgreSQL failed "+result.stderr?.match(/ERROR:[^\n]*/)?.[0]?.replace(/'.*'/g,"[redacted]"));
 return result.stdout.trim();
};
const image="postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94";
const id=docker(["run","--name","ppv2-c16-"+crypto.randomUUID(),"--pull=never","--network=none","--rm","-d","--tmpfs","/var/lib/postgresql/data:rw,size=512m","-e","POSTGRES_INITDB_ARGS=--auth-host=scram-sha-256","-e","POSTGRES_USER=v2_bootstrap","-e","POSTGRES_DB=poutine_v2","-e","POSTGRES_PASSWORD="+crypto.randomBytes(32).toString("hex"),image]);
assert.match(id,/^[a-f0-9]{64}$/);
try{
 docker(["exec",id,"sh","-ec",'for i in $(seq 1 45);do pg_isready -U v2_bootstrap -d poutine_v2 -h 127.0.0.1 >/dev/null && exit 0;sleep 0.5;done;exit 1']);
 const db=body=>docker(["exec","-i",id,"psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],"BEGIN;\n"+body+"\nCOMMIT;");
 const read=f=>fs.readFileSync("internal/"+f+".sql","utf8");
 db(["schema_owner","operator","identity","routing","workflow","chat"].map(n=>"CREATE ROLE v2_"+n+" NOLOGIN;").join("\n")+["identity/schema","routing/schema","workflowauthor/schema","voice/schema","voice/callback_service","voice/callback_return"].map(read).join("\n"));
 const roles=["v2_callback_service_worker","v2_callback_service_receiver","v2_callback_native_witness",
 "v2_callback_browser_link_control","v2_callback_browser_link_runtime","v2_callback_station_service_executor"];
 db(roles.slice(2).map(name=>"CREATE ROLE "+name+" NOLOGIN NOINHERIT;").join(" "));
 const voice={ca:"test-voice-root",pin:"a".repeat(64),address:"10.0.0.1:9443"};
 const uuid=crypto.randomUUID;
 const s={tenant:uuid(),station:uuid(),adapterBoot:uuid(),runtime:uuid(),target:"sip:21@10.23.34.45:5060"};
 const first=prepare(s,"test-root",voice),second=prepare(s,"test-root",voice);
 const login=(creds,i)=>{
  const password=Buffer.from(creds.objects[[0,3,4,5,5,5][i]].data[["database-url","db.password","db.password","control.password","adapter.password","executor.password"][i]],"base64").toString();
  const role=roles[i];
  assert.equal(docker(["exec","-i",id,"sh","-ec",'read -r PGPASSWORD; export PGPASSWORD; exec psql -XqAtw -h 127.0.0.1 -U '+role+' -d poutine_v2 -c "SELECT current_user"'],(i===0?new URL(password).password:password)+"\n"),role);
 };
 for(const creds of [first,second]){
  db(sql(creds.receipt,creds.verifiers));
  assert.throws(()=>db(sql(creds.receipt,creds.verifiers)),/unsealed/);
  assert.throws(()=>db(sql(creds===first?second.receipt:first.receipt)),/ownership/);
  for(const i of roles.keys()){
   login(creds,i);
   if(creds===second)assert.throws(()=>login(first,i));
  }
  assert.throws(()=>db(terminate()),/not sealed/);
  docker(["exec","-d",id,"psql","-U","v2_callback_native_witness","-d","poutine_v2","-c","SELECT pg_sleep(60)"]);
  const remaining="SELECT count(*) FROM pg_stat_activity WHERE usename='v2_callback_native_witness';";
  for(let i=0;i<15&&db(remaining)!=="1";i++)Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,100);
  assert.equal(db(remaining),"1");
  db(sql(creds.receipt));db(sql(creds.receipt));
  db(terminate());assert.equal(db(remaining),"0");
  for(const i of roles.keys())assert.throws(()=>login(creds,i));
 }
 console.log("C16 disposable PostgreSQL SCRAM login, ownership, seal, rotation passed");
}finally{docker(["rm","-f",id]);}




