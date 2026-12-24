"use strict";
// Entire C2 database, private key material and TLS endpoints are disposable.
// No installed identity, kubeconfig, bind mount or published port is used.
const assert=require("node:assert/strict"),fs=require("node:fs"),path=require("node:path");
const {randomBytes,randomUUID,createHash}=require("node:crypto");
const {execFileSync}=require("node:child_process");
const root=path.resolve(__dirname,"../.."),cache=path.join(root,"bin/projectpoutine-v2");
const image="postgres@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94";
const sha=b=>createHash("sha256").update(b).digest("hex");
const db="ppv2_offer_qa_c2_"+randomBytes(6).toString("hex");
const enrollmentDB="ppv2_enrollment_qa_"+randomBytes(6).toString("hex");
const name="ppv2-c2-"+randomUUID();
const env=Object.fromEntries(Object.entries(process.env).filter(([k])=>!/^(DOCKER_|NODE_|LD_|DYLD_)/i.test(k)));
const run=(cmd,args,input,extra={})=>execFileSync(cmd,args,{env:{...env,...extra},input,encoding:"utf8",windowsHide:true,timeout:180000,cwd:root,stdio:["pipe","pipe","pipe"]}).trim();
const docker=(args,input)=>run("docker",["--context","desktop-linux",...args],input);
const read=file=>fs.readFileSync(path.join(root,"internal",file+".sql"),"utf8");
const roles=["schema_owner","operator","identity","routing","workflow","chat"].map(n=>"CREATE ROLE v2_"+n+" NOLOGIN;").join("\n");
const ddl=[roles,...["identity","routing","workflowauthor","voice"].map(n=>read(n+"/schema")),...["voice/callback_station_service","voice/callback_browser_station_link_pilot"].flatMap(n=>Array(2).fill("BEGIN;\n"+read(n)+"\nCOMMIT;"))].join("\n");
const cases=["TestCallbackStationEnrollmentTLSHandshake","TestCallbackStationEnrollmentTransportScope","TestCallbackStationClientDedicatedTrustConfiguration","TestCallbackStationClientDedicatedTLSAndRoutes","TestCallbackReservationHTTPPostgres","TestCallbackStationServiceHTTPPostgres","TestCallbackBrowserLinkPrivateHTTPPostgres"];
const out=path.join(root,"build_docs_v2/evidence/callback-c2");
const prepare=read("voice/callback_station_enrollment_preparation")+"\n"+read("voice/callback_station_enrollment_promotion");
const enrollmentTest="TestCallbackC2EnrollmentHTTPPostgres";
cases.push(enrollmentTest);
function main(){
 assert.equal(process.argv.length,2);
 const bin=path.join(root,".cache",name+".test");
 const report={at:new Date(),image,network:"none",schema:sha(ddl),enrollmentSchema:sha(prepare),cases:[]};
 try{
  run("go",["test","-c","-trimpath","-mod=readonly","-buildvcs=false","-tags=callbackstationqa","-o",bin,"./cmd/platform"],undefined,
    {GOOS:"linux",GOARCH:"amd64",CGO_ENABLED:"0",GOCACHE:path.join(cache,"go-cache"),GOMODCACHE:path.join(cache,"go-module-cache"),GOPROXY:"off",GOSUMDB:"off",GOWORK:"off",GOTOOLCHAIN:"local",GOENV:"off",GOFLAGS:""});
  report.binary=sha(fs.readFileSync(bin));
  const id=docker(["run","--pull=never","--rm","-d","--name",name,"--network=none","--memory=1g","--tmpfs","/var/lib/postgresql/data:rw,size=512m","--tmpfs","/voice-runtime:rw,noexec,size=4m,mode=1777","-e","POSTGRES_DB="+db,"-e","POSTGRES_USER=station_qa","-e","POSTGRES_PASSWORD="+randomBytes(32).toString("hex"),image,"-c","listen_addresses=127.0.0.1","-c","port=5439"]);
  assert.match(id,/^[a-f0-9]{64}$/);
  try{
   const info=JSON.parse(docker(["inspect",id]))[0];
   assert.equal(info.HostConfig.NetworkMode,"none");
   assert.ok(!info.HostConfig.Binds?.length&&!Object.keys(info.HostConfig.PortBindings||{}).length);
   assert.ok(info.Mounts.every(m=>m.Type==="tmpfs"));
   docker(["exec",id,"sh","-ec",'for i in $(seq 1 60);do if pg_isready -h 127.0.0.1 -p 5439 -U station_qa -d "$POSTGRES_DB" >/dev/null;then exit 0;fi;sleep 0.5;done;exit 1']);
   docker(["exec","-i",id,"psql","-XqAt","-U","station_qa","-p","5439","-d",db,"-v","ON_ERROR_STOP=1"],"SET client_min_messages=warning;\n"+ddl);
   const sql=(role,database,input)=>docker(["exec","-i",id,"psql","-XqAt","-U",role,"-p","5439","-d",database,"-v","ON_ERROR_STOP=1"],input);
   sql("station_qa","postgres","CREATE ROLE v2_bootstrap LOGIN SUPERUSER;\nCREATE DATABASE "+enrollmentDB+" TEMPLATE "+db+";");
   docker(["cp",bin,id+":/tmp/c2"]);
   docker(["exec",id,"chmod","755","/tmp/c2"]);
   for(const test of cases){
    if(test===enrollmentTest){
     // No further native tests in this cluster. Promotion requires sealed Station roles.
     sql("v2_bootstrap",enrollmentDB,`BEGIN;
       ALTER ROLE v2_callback_station_service_executor NOLOGIN PASSWORD NULL;
       ALTER ROLE v2_callback_station_witness NOLOGIN PASSWORD NULL;
       REVOKE EXECUTE ON FUNCTION v2_voice.callback_browser_intent(text,uuid,uuid,uuid,bytea,uuid,bigint,uuid,bytea) FROM v2_routing;
       ${prepare}
       ALTER ROLE v2_callback_enrollment_executor_qa LOGIN;
       COMMIT;`);
    }
    const log=docker(["exec","-u","postgres","-e","C2_DB="+enrollmentDB,"-e","V2_CALLBACK_STATION_SERVICE_TEST=1","-e","V2_CALLBACK_BROWSER_LINK_TEST=1",id,"sh","-ec",'export V2_CALLBACK_OFFER_TEST_DSN="postgres://station_qa:$POSTGRES_PASSWORD@127.0.0.1:5439/$POSTGRES_DB?sslmode=disable";exec /tmp/c2 -test.v -test.timeout=85s -test.run="^$1$"',"c2",test]);
    assert.match(log,/^PASS$/m);assert.doesNotMatch(log,/--- SKIP:/);
    assert.ok(log.includes("--- PASS: "+test+" ("));
    report.cases.push({name:test,passed:true,logHash:sha(log)});
    console.log("PASS",test);
   }
  }finally{docker(["rm","-f",id]);report.cleaned=true}
 }finally{if(fs.existsSync(bin))fs.unlinkSync(bin)}
 fs.mkdirSync(out,{recursive:true});
 fs.writeFileSync(path.join(out,"c2.json"),JSON.stringify(report,null,2)+"\n");
}
try{main()}catch(err){
 const msg=[err.stdout,err.stderr].filter(Boolean).join("\n")||"C2 check failed at "+err.stack?.match(/CallbackC2.*?cjs:\d+/)?.[0];
 console.error(msg.replace(/postgres:\/\/[^\s]+/g,"[dsn]").replace(/[a-f0-9]{32,}/gi,"[redacted]").slice(-1800));process.exitCode=1;
}
