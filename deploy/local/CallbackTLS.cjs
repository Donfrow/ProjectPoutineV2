"use strict";
// C15 local PostgreSQL only. No deployment patch or login provisioning.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process"),{randomUUID}=require("node:crypto");
const S=require("./Release-State.cjs");
const script=fs.readFileSync(path.join(__dirname,"CallbackTLS.sh"),"utf8").replaceAll("\r\n","\n");
const version=S.hash(script+"\n"+fs.readFileSync(__filename,"utf8").replaceAll("\r\n","\n"));
const image="postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94";
const home=path.join(S.cache,"callback-tls");
const file=name=>path.join(home,name);
const save=(name,value)=>fs.writeFileSync(file(name),value,{flag:"wx",flush:true});
const docker=(args,input)=>execFileSync("docker",["--context","desktop-linux",...args],{input,encoding:"utf8",timeout:90000,windowsHide:true,stdio:["pipe","pipe","pipe"]}).trim();
function proof(text){
 const parts=/^verified ([a-f0-9]{64}) ([a-f0-9]{64}) ([a-f0-9]{64})(?:\ncontinuity)?$/.exec(text);
 assert.ok(parts);
 return {ca:parts[1],leaf:parts[2],manifest:parts[3]};
}
function rehearse(witness){
 const id=docker(["run","--pull=never","--rm","-d","--name","ppv2-c15-"+randomUUID(),"--network=none","--memory=1g",
  "--tmpfs","/var/lib/postgresql/data:rw,size=512m,uid=999,gid=999,mode=0700","-e","PGDATA=/var/lib/postgresql/data/pgdata","--user","999:999",
  "--entrypoint","sleep",image,"infinity"]);
 assert.match(id,/^[a-f0-9]{64}$/);
 try{
  const info=JSON.parse(docker(["inspect",id]))[0];
  assert.ok(info.HostConfig.NetworkMode==="none"&&!info.HostConfig.Binds?.length&&info.Mounts.every(m=>m.Type==="tmpfs"));
  const sh=(body,...args)=>docker(["exec","-i",id,"sh","-es","--",...args],body);
  const sys=sh(`
initdb -U v2_bootstrap -D "$PGDATA" --auth=trust >/dev/null
pg_ctl -s -l /tmp/pg.log start
createdb -U v2_bootstrap poutine_v2
psql -U v2_bootstrap -d poutine_v2 -XqAtw -v ON_ERROR_STOP=1 -c "CREATE ROLE v2_callback_service_worker NOLOGIN NOINHERIT; CREATE ROLE v2_callback_service_receiver NOLOGIN NOINHERIT; SELECT system_identifier FROM pg_control_system()"`);
  assert.match(sys,/^\d{15,20}$/);
  const call=mode=>sh(script,mode,"rehearsal",sys);
  const result=call("install");
  assert.ok(result.endsWith("\ncontinuity"));
  const receipt=proof(result);
  const restart=()=>sh("pg_ctl -s -l /tmp/pg.log restart");
  restart();
  assert.deepEqual(proof(call("verify")),receipt);
  if(witness)witness({sh,sys,restart,call,receipt});
  sh(`
set -eu
for role in v2_callback_service_worker v2_callback_service_receiver; do
 export PGPASSWORD=$(openssl rand -hex 32)
 psql -XqAtw -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 -c "ALTER ROLE $role LOGIN PASSWORD '$PGPASSWORD'"
 export PGHOSTADDR=127.0.0.1 PGHOST=postgres.projectpoutine-v2.svc.cluster.local PGSSLMODE=verify-full PGSSLROOTCERT="$PGDATA/callback-tls-v1/ca.crt"
 [ "$(psql -XqAtw -U "$role" -d poutine_v2 -c 'SELECT ssl FROM pg_stat_ssl WHERE pid=pg_backend_pid()')" = t ]
 if PGSSLMODE=disable psql -XqAtw -U "$role" -d poutine_v2 -c 'SELECT 1' 2>/dev/null; then exit 1; fi
 if PGSSLROOTCERT=/etc/ssl/certs/ca-certificates.crt psql -XqAtw -U "$role" -d poutine_v2 -c 'SELECT 1' 2>/dev/null; then exit 1; fi
 unset PGHOSTADDR PGHOST PGSSLMODE PGSSLROOTCERT PGPASSWORD
 psql -XqAtw -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 -c "ALTER ROLE $role NOLOGIN PASSWORD NULL"
done`);
  assert.equal(call("rollback"),"restored");
  restart();
  assert.equal(sh("psql -XqAtw -U v2_bootstrap -d poutine_v2 -c 'SHOW ssl'"),"off");
 }finally{docker(["rm","-f",id])}
 const report={at:new Date(),version,image,reload:true,continuity:true,restart:true,roleLogin:true,plaintextDenied:true,wrongHostDenied:true,wrongCADenied:true,rollback:true,rollbackRestart:true};
 fs.writeFileSync(file("rehearsal-"+version+".json"),JSON.stringify(report)+"\n",{flush:true});
 return report;
}
const live=mode=>S.k(["exec","-i","postgres-0","--","gosu","postgres","sh","-es","--",mode,"installed","7714077369538420775"],script);
function gate(){
 const before=require("./CallbackServiceSchema.cjs").snapshot();
 const claim=JSON.parse(S.k(["get","pvc","data-postgres-0","-o","json"]));
 assert.equal(claim.metadata.uid,"46a0a430-00dc-4d2f-bc42-0e1280217cad");
 assert.equal(claim.status.phase,"Bound");
 assert.equal(S.sql("SELECT oid FROM pg_database WHERE datname=current_database()"),"16384");
 const health=require("./Release-CallbackC1.cjs").run("Check-InstalledFeatures").deployments;
 for(const k of ["platform-tenant","platform-system"])assert.equal(health[k].health,204);
 return before;
}
function main(mode){
 assert.equal(process.argv.length,3);
 fs.mkdirSync(home,{recursive:true});
 if(mode==="rehearse")return rehearse();
 assert.ok(["preflight","install","verify","rollback"].includes(mode));
 S.guard();
 if(mode==="verify"){
  const expected=JSON.parse(fs.readFileSync(file("installed.json")));
  const witness=fs.existsSync(file("witness.json"));
  assert.deepEqual(proof(live(witness?"verify-witness":"verify")),expected.proof);
  assert.equal(S.hash(fs.readFileSync(file("db-ca.crt"))),expected.proof.ca);
  return expected;
 }
 const before=gate();
 const rehearsal=JSON.parse(fs.readFileSync(file("rehearsal-"+version+".json")));
 assert.ok(rehearsal.version===version&&rehearsal.rollbackRestart&&rehearsal.roleLogin&&Date.now()-Date.parse(rehearsal.at)<86400000);
 if(mode==="preflight")return {before,rehearsal};
 if(mode==="rollback"){
  assert.equal(live("rollback"),"restored");
  assert.deepEqual(gate(),before);
  return {rollback:true};
 }
 assert.ok(!fs.existsSync(file("installed.json"))&&!fs.existsSync(file("db-ca.crt")));
 const out=live("install");
 try{
  assert.ok(out.endsWith("\ncontinuity"));
  const verified=proof(out);
  assert.deepEqual(proof(live("verify")),verified);
  assert.deepEqual(gate(),before);
  const root=live("ca")+"\n";
  assert.match(root,/^-----BEGIN CERTIFICATE-----\n[A-Za-z0-9+/=\n]+-----END CERTIFICATE-----\n$/);
  assert.equal(S.hash(root),verified.ca);
  const report={at:new Date(),version,before,proof:verified,continuity:true};
  save("db-ca.crt",root);
  save("installed.json",JSON.stringify(report)+"\n");
  return report;
 }catch(e){
  assert.equal(live("rollback"),"restored");
  throw e;
 }
}
module.exports={rehearse,version,file,proof,live,gate,home};
if(require.main===module)try{console.log(JSON.stringify(main(process.argv[2])))}catch(e){
 console.error("C15 failed",e.stack?.match(/CallbackTLS.cjs:\d+/g));
 if(process.argv[2]==="rehearse")console.error(e.stderr?.slice(-500));
 process.exitCode=1;
}
