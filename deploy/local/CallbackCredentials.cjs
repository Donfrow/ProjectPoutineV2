"use strict";
// Drained, single-operator maintenance only. No live workloads are patched.
const fs=require("node:fs"),path=require("node:path"),crypto=require("node:crypto");
const {execFileSync}=require("node:child_process"),assert=require("node:assert/strict");
const S=require("./Release-State.cjs"),C=require("./Release-CallbackC1.cjs"),A=require("./Install-CallbackService.cjs");
const ns="projectpoutine-v2",dir=path.join(S.cache,"callback-credentials");
const roles=["v2_callback_service_worker","v2_callback_service_receiver","v2_callback_native_witness",
 "v2_callback_browser_link_control","v2_callback_browser_link_runtime","v2_callback_station_service_executor"];
const names=["callback-service-db","callback-service-tls","callback-service-scope","callback-native","callback-witness",
 "callback-private-station","callback-private-adapter","callback-private-executor"];
// Include existing station overloads. Issuance adds no grants.
const functions=[
 ["callback_service_intent","callback_service_poll","callback_service_reconcile","callback_service_unknown"],
 ["callback_service_authorized","callback_service_consume","claim_private_end","private_station_guard","report_sip_result"],
 ["observe_private_station","private_station_guard"],
 ["bind_callback_browser_station_link","claim_callback_browser_binding_epoch","prepare_private_station","private_station_epoch"],
 ["pilot_activate_callback_browser_station_link","pilot_read_callback_physical_connected","private_station_connected","private_station_media"],
 ["claim_callback_station_service","claim_callback_station_service","claim_callback_station_service_v2","claim_callback_station_service_v2",
  "claim_private_station_v2","installed_record_apply_callback_preflight_fault"]
];
function privileges(){
 const grants=functions.map(list=>[...list]);
 if(S.sql("SELECT to_regclass('v2_voice.callback_c28_release') IS NOT NULL")==="t"){
  grants[0].push("connected_reconcile_v2");
  grants[1].push("connected_custody_v2");
  grants[4].push("station_connected_v2");
 }
 const rows=S.sql(`SELECT rolname,string_agg(p.proname,',' ORDER BY p.proname::text COLLATE "C")
 FROM pg_roles r JOIN pg_proc p ON p.pronamespace='v2_voice'::regnamespace AND p.prorettype<>'trigger'::regtype
 AND has_function_privilege(r.oid,p.oid,'EXECUTE')
 WHERE rolname IN ('${roles.join("','")}') AND NOT has_schema_privilege(r.oid,'v2_voice','CREATE')
 AND NOT EXISTS (SELECT FROM pg_class c WHERE c.relnamespace='v2_voice'::regnamespace AND c.relkind IN ('r','p','v','m','f')
 AND (has_any_column_privilege(r.oid,c.oid,'SELECT,INSERT,UPDATE,REFERENCES')
 OR has_table_privilege(r.oid,c.oid,'DELETE,TRUNCATE,TRIGGER'))) GROUP BY r.rolname`);
 assert.deepEqual(rows.split(/\r?\n/).sort(),roles.map((role,i)=>role+"|"+grants[i].sort().join(",")).sort());
}
const sha=S.hash,hex=()=>crypto.randomBytes(32).toString("hex");
const uid=x=>typeof x==="string"&&/^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(x)&&!/^0{8}(-0{4}){3}-0{12}$/.test(x);
const digest=data=>sha(JSON.stringify(Object.entries(data).sort(([a],[b])=>a<b?-1:a>b?1:0)));
function scram(password){
 assert.match(password,/^[a-f0-9]{64}$/);
 const salt=crypto.randomBytes(16),key=crypto.pbkdf2Sync(password,salt,32768,32,"sha256");
 const mac=s=>crypto.createHmac("sha256",key).update(s).digest();
 const stored=crypto.createHash("sha256").update(mac("Client Key")).digest("base64");
 const server=mac("Server Key").toString("base64");key.fill(0);
 return "SCRAM-SHA-256$32768:"+salt.toString("base64")+"$"+stored+":"+server;
}
function checkScope(s){
 assert.deepEqual(Object.keys(s).sort(),["adapterBoot","runtime","station","target","tenant"]);
 const ids=[s.tenant,s.station,s.adapterBoot,s.runtime];
 assert.ok(ids.every(uid)&&new Set(ids).size===4);
 assert.ok(typeof s.target==="string"&&Buffer.byteLength(s.target)<=16384);
 const list=s.target.split("\n");
 assert.ok(list.length<=512&&new Set(list).size===list.length);
 for(const target of list){
  const ip=/^sip:[0-9]{2,12}@([0-9.]+):5060$/.exec(target)?.[1];
  assert.ok(ip&&require("node:net").isIPv4(ip)&&/^(10\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.)/.test(ip));
 }
}
const run=(cmd,args,input,env=process.env)=>execFileSync(cmd,args,{input,env,encoding:"utf8",timeout:120000,windowsHide:true,stdio:["pipe","pipe","pipe"]});
function ingress(){
 const svc=JSON.parse(S.k(["get","service","voice-ingress","-o","json"]));
 const spec=svc.spec;
 assert.equal(svc.metadata.namespace,ns);
 assert.equal(svc.metadata.labels["projectpoutine.version"],"v2");
 assert.deepEqual(spec.selector,{"app.kubernetes.io/name":"platform-tenant","projectpoutine.version":"v2"});
 assert.ok(spec.type==="ClusterIP"&&spec.ports.length===1&&spec.ports[0].port===9443&&spec.ports[0].protocol==="TCP");
 assert.ok(require("node:net").isIPv4(spec.clusterIP)&&/^(10\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.)/.test(spec.clusterIP));
 const [crt,root]=S.k(["get","secret","voice-ingress-server","-o","jsonpath={.data.tls\\.crt}|{.data.ca\\.crt}"]).split("|");
 const leaf=new crypto.X509Certificate(Buffer.from(crt,"base64"));
 const ca=Buffer.from(root,"base64").toString(),issuer=new crypto.X509Certificate(ca);
 const pin=sha(leaf.raw);
 assert.equal(leaf.subjectAltName,"DNS:voice-ingress.projectpoutine-v2.svc.cluster.local");
 assert.ok(issuer.ca&&leaf.verify(issuer.publicKey));
 const stations=JSON.parse(fs.readFileSync(path.join(S.cache,"fs-v1-stations.json"),"utf8").replace(/^\uFEFF/,"")).stations;
 assert.ok(stations.length===5&&stations.every(item=>item.serverLeaf===pin));
 return {ca,pin,address:spec.clusterIP+":9443"};
}
function prepare(s,dbca,voice){
 checkScope(s);
 const pair=JSON.parse(run("go",["run","-mod=readonly","-buildvcs=false","./cmd/callbackcredentials","issue-pipe"],JSON.stringify(s),
 {...process.env,GOPROXY:"off",GOTOOLCHAIN:"local",GOWORK:"off",GOFLAGS:"",GOENV:"off",GOTELEMETRY:"off"}));
 const worker=pair.Worker,native=pair.Receiver,passwords=roles.map(hex);
 const verifiers=passwords.map(scram);
 const scope={tenant:s.tenant,station:s.station,target:s.target};
 const station={tenant:s.tenant,runtime:s.runtime};
 const actor=cert=>({...station,"tls.crt":cert.Cert,"tls.key":cert.Key,"ca.crt":voice.ca,
  "server.sha256":voice.pin,ingress:voice.address});
 const data=[
 {"database-url":"postgres://"+roles[0]+":"+passwords[0]+"@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=verify-full","db-ca.crt":dbca},
 {"tls.crt":worker.Cert,"tls.key":worker.Key,"ca.crt":native.CA,"server.sha256":native.Pin},
 scope,
 {...scope,"tls.crt":native.Cert,"tls.key":native.Key,"client-ca.crt":worker.CA,"client.sha256":worker.Pin,
 "db-ca.crt":dbca,"db.password":passwords[1],"adapter-boot":s.adapterBoot},
 {tenant:s.tenant,station:s.station,"adapter-boot":s.adapterBoot,"db-ca.crt":dbca,"db.password":passwords[2]},
 {...station,"adapter.sha256":pair.Adapter.Pin,"executor.sha256":pair.Executor.Pin,
  "adapter-ca.crt":pair.Adapter.CA,"executor-ca.crt":pair.Executor.CA,"db-ca.crt":dbca,
  "control.password":passwords[3],"adapter.password":passwords[4],"executor.password":passwords[5]},
 actor(pair.Adapter),actor(pair.Executor)
 ];
 const id=crypto.randomUUID();
 const objects=names.map((name,i)=>({
 apiVersion:"v1",kind:i===2?"ConfigMap":"Secret",immutable:true,
 metadata:{name,namespace:ns,labels:{"projectpoutine.version":"v2","projectpoutine.credentials":id}},
 ...(i===2?{data:scope}:{type:"Opaque",data:Object.fromEntries(Object.entries(data[i]).map(([key,v])=>[key,Buffer.from(v).toString("base64")]))})
 }));
 return {objects,verifiers,receipt:{id,scope:digest(s),expires:pair.Expires,ca:sha(dbca),client:worker.Pin,server:native.Pin,
 adapter:pair.Adapter.Pin,executor:pair.Executor.Pin,ingress:voice.pin,seals:verifiers.map(sha),data:objects.map(o=>digest(o.data)),uids:[]}};
}
function sql(r,open){
 return credentialsSQL(r,open,null);
}
// Only the successor release controller can supply a verified material pin
// after checking immutable Secret identities. Legacy issuance stays closed.
function rotationSQL(r,open,s,approvedMaterial){
 checkScope(s);
 assert.equal(r.scope,digest(s));
 assert.ok(r.uids.length===names.length&&r.uids.every(uid)&&new Set(r.uids).size===names.length);
 assert.ok(r.data.length===names.length&&r.data.every(h=>/^[0-9a-f]{64}$/.test(h)));
 assert.equal(digest(r),approvedMaterial);
 return credentialsSQL(r,open,{s,approvedMaterial});
}
function credentialsSQL(r,open,rotation){
 assert.ok(uid(r.id)&&r.seals.length===roles.length&&r.seals.every(x=>/^[0-9a-f]{64}$/.test(x)));
 assert.equal(new Date(r.expires).toISOString().replace(".000Z","Z"),r.expires);
 if(open)assert.ok(open.length===roles.length&&open.every((v,i)=>sha(v)===r.seals[i]&&/^SCRAM-SHA-256\$32768:[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+$/.test(v)));
 const scope=roles.map(x=>"'"+x+"'").join(",");
 const expected=roles.map((name,i)=>"(rolname='"+name+"' AND rolcanlogin AND encode(sha256(convert_to(rolpassword,'UTF8')),'hex')='"+r.seals[i]+"')").join(" OR ");
 const changes=roles.map((name,i)=>"ALTER ROLE "+name+(open?" LOGIN PASSWORD '"+open[i]+"' VALID UNTIL '"+r.expires+"'":" NOLOGIN PASSWORD NULL")+";").join("\n");
 let before="",after="";
 if(rotation){
   const {s,approvedMaterial}=rotation;
   const targets=s.target.split("\n").map(v=>"'"+v+"'").join(",");
   const match=open?
     `(a.next_runtime,a.next_boot)=('${s.runtime}','${s.adapterBoot}') AND
      v2_voice.rotate_callback_boot(a.tenant_id,a.station_id,a.prior_runtime,a.retired_core,
       a.next_runtime,a.next_core,a.next_boot)='staged'`:
     `a.prior_runtime='${s.runtime}' AND a.retired_boot='${s.adapterBoot}' AND a.next_runtime IS NULL`;
   before=`LOCK TABLE v2_voice.callback_boot_rotations,v2_voice.callback_return_routes IN SHARE ROW EXCLUSIVE MODE;
   DO $maintenance$ BEGIN
   IF NOT EXISTS(SELECT FROM v2_voice.callback_boot_rotations a JOIN v2_voice.callback_service_stations n
   ON (a.tenant_id,a.station_id,a.prior_runtime)=(n.tenant_id,n.station_id,n.runtime_id)
   WHERE a.tenant_id='${s.tenant}' AND a.station_id='${s.station}' AND a.resumed_at IS NULL AND n.state='draining'
   AND ${match} ${open?`AND ARRAY(SELECT DISTINCT d.target FROM v2_voice.callback_return_routes d
    WHERE (d.tenant_id,d.binding,d.queue_id)=(n.tenant_id,n.binding,n.queue_id) AND d.revoked_at IS NULL ORDER BY d.target)
    =ARRAY(SELECT unnest(ARRAY[${targets}]) ORDER BY 1)`:""})
   THEN RAISE EXCEPTION 'C27 scope unavailable'; END IF; END $maintenance$;\n`;
   if(open)after=`DO $activate$ BEGIN
    UPDATE v2_voice.callback_boot_rotations SET issuance_id='${r.id}',material_sha256=decode('${approvedMaterial}','hex'),
      resumed_at=clock_timestamp() WHERE tenant_id='${s.tenant}' AND station_id='${s.station}'
      AND next_runtime='${s.runtime}' AND resumed_at IS NULL;
    IF NOT FOUND THEN RAISE EXCEPTION 'C27 receipt changed'; END IF;
    UPDATE v2_voice.callback_service_stations SET runtime_id='${s.runtime}',state='active'
      WHERE tenant_id='${s.tenant}' AND station_id='${s.station}' AND state='draining' AND expires_at>clock_timestamp();
    IF NOT FOUND THEN RAISE EXCEPTION 'C27 station changed'; END IF;
    END $activate$;`;
 }
 return before+"LOCK TABLE v2_voice.callback_service_outbox,v2_voice.callback_service_stations IN SHARE MODE;\n"+
 "DO $c16$ DECLARE sealed boolean; owned boolean; BEGIN\n"+
 "IF EXISTS(SELECT FROM v2_voice.callback_service_outbox WHERE state NOT IN ('cancelled','settled'))"+
 (rotation?" OR EXISTS(SELECT FROM v2_voice.callback_service_stations WHERE state='active')":" OR EXISTS(SELECT FROM v2_voice.callback_service_stations WHERE state<>'revoked')")+
 (open?" OR EXISTS(SELECT FROM pg_stat_activity WHERE usename IN ("+scope+"))":"")+
 " OR (SELECT count(*) FROM pg_authid a WHERE rolname IN ("+scope+",'v2_callback_service_definer')"+
 " AND NOT(rolinherit OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)"+
 " AND NOT EXISTS(SELECT FROM pg_auth_members m WHERE a.oid IN(m.member,m.roleid))"+
 " AND (rolname<>'v2_callback_service_definer' OR (NOT rolcanlogin AND rolpassword IS NULL)))<>"+(roles.length+1)+
 " THEN RAISE EXCEPTION 'C16 not drained or role drift'; END IF;\n"+
 "SELECT bool_and(NOT rolcanlogin AND rolpassword IS NULL),bool_and(coalesce("+expected+",false)) INTO sealed,owned FROM pg_authid WHERE rolname IN ("+scope+");\n"+
 (open?"IF NOT sealed THEN RAISE EXCEPTION 'C16 unsealed'; END IF;":"IF sealed THEN RETURN; END IF; IF NOT owned THEN RAISE EXCEPTION 'C16 ownership'; END IF;")+
 changes+"\nEND $c16$;"+after;
}
// Run only after NOLOGIN commits. Only client backends of the six sealed
// roles are eligible. Other databases or backends require investigation.
function terminate(){
 const scope="'"+roles.join("','")+"'";
 return "DO $stop$ DECLARE p integer; BEGIN "+
 "IF (SELECT count(*) FROM pg_authid WHERE rolname IN ("+scope+") AND NOT rolcanlogin AND rolpassword IS NULL)<>"+roles.length+
 " THEN RAISE EXCEPTION 'C16 roles not sealed'; END IF;"+
 " FOR p IN SELECT pid FROM pg_stat_activity WHERE usename IN ("+scope+") AND datname=current_database() AND backend_type='client backend' LOOP"+
 " PERFORM pg_terminate_backend(p,2000); END LOOP; END $stop$;";
}

const active=path.join(dir,"active.json"),approved=require("./CallbackServiceSchema.cjs").approved;
function checkObject(o,r,i){
 const m=o.metadata;
 assert.ok(o.apiVersion==="v1"&&o.kind===(i===2?"ConfigMap":"Secret")&&o.immutable===true);
 assert.ok(i===2||o.type==="Opaque");
 assert.ok(m.name===names[i]&&m.namespace===ns&&uid(m.uid)&&!m.deletionTimestamp&&!m.ownerReferences?.length);
 assert.ok(m.labels?.["projectpoutine.credentials"]===r.id&&m.labels["projectpoutine.version"]==="v2");
 assert.ok(!r.uids[i]||m.uid===r.uids[i]);
 assert.equal(digest(o.data),r.data[i]);
 return m.uid;
}
function inspect(i,r){
 const kind=i===2?"configmap":"secret";
 const out=S.k(["get",kind,names[i],"-o","json","--ignore-not-found"]);
 if(!out)return null;
 assert.ok(r);
 return checkObject(JSON.parse(out),r,i);
}
function stopped(){
 // Includes projected volumes and environment references in all pod containers.
 for(const p of JSON.parse(S.k(["get","pods","-o","json"])).items){
  const spec=JSON.stringify(p.spec);
  assert.ok(names.every(n=>!spec.includes(JSON.stringify(n))));
 }
}
function gate(){
 S.guard(); C.checkPrereqs(); S.idle(); stopped();
 const status=JSON.parse(run(process.execPath,["deploy/local/Install-CallbackService.cjs","status"]));
 assert.ok(status.installed&&status.sha===approved&&status.active===0&&status.unknown===0);
 return status.loginRoles;
}
function save(r,first){
 const tmp=first?active:path.join(dir,crypto.randomUUID()+".tmp");
 fs.writeFileSync(tmp,JSON.stringify(r)+"\n",{flag:"wx",flush:true,mode:0o600});
 if(!first)fs.renameSync(tmp,active);
}
function issue(file){
 assert.ok(!fs.existsSync(active));
 const stat=fs.lstatSync(file);
 assert.ok(stat.isFile()&&stat.size<=32768);
 const s=JSON.parse(fs.readFileSync(file,"utf8"));
 checkScope(s);
 assert.equal(s.runtime,"a16590e0-d0a2-412b-bdd0-5fddfa3dda13");
 assert.equal(s.tenant,"52635290-5fac-403d-a9ec-3d0fba9ad897");
 assert.equal(gate(),0);
 const overlay=JSON.parse(fs.readFileSync(path.join(S.cache,"callback-tls","witness.json")));
 assert.match(overlay.hash,/^[a-f0-9]{64}$/);
 const report=JSON.parse(run(process.execPath,["deploy/local/CallbackTLS.cjs","verify"]));
 assert.equal(overlay.manifest,report.proof.manifest);
 privileges();
 assert.equal(S.sql("SELECT encode(sha256(pg_read_binary_file(current_setting('hba_file'))),'hex')"),overlay.hash);
 assert.equal(S.sql(`SELECT count(*) FROM pg_roles r WHERE rolname='v2_callback_native_witness'
 AND has_function_privilege(r.oid,'v2_voice.private_station_guard(uuid,uuid,uuid,uuid,uuid)','EXECUTE')
 AND has_function_privilege(r.oid,'v2_voice.observe_private_station(uuid,uuid,uuid,uuid,uuid,text,uuid,uuid,bigint,timestamptz,timestamptz)','EXECUTE')
 AND (SELECT count(*) FROM pg_proc p WHERE pronamespace='v2_voice'::regnamespace AND p.prorettype<>'trigger'::regtype AND has_function_privilege(r.oid,p.oid,'EXECUTE'))=2
 AND NOT EXISTS (SELECT FROM pg_class c WHERE c.relnamespace='v2_voice'::regnamespace AND c.relkind IN ('r','p','v','m')
 AND (has_any_column_privilege(r.oid,c.oid,'SELECT,INSERT,UPDATE,REFERENCES')
 OR has_table_privilege(r.oid,c.oid,'DELETE,TRUNCATE,TRIGGER')))`),"1");
 const dbca=fs.readFileSync(path.join(S.cache,"callback-tls","db-ca.crt"),"utf8");
 assert.equal(sha(dbca),report.proof.ca);
 const tenant="DO $$ BEGIN IF NOT EXISTS(SELECT FROM v2_identity.tenants WHERE id='"+s.tenant+"' AND active FOR SHARE) THEN RAISE EXCEPTION 'C16 tenant'; END IF; END $$;";
 for(let i=0;i<names.length;i++)assert.equal(inspect(i),null);
 const voice=ingress();
 const {receipt:r,objects,verifiers}=prepare(s,dbca,voice);
 const body=A.checkReceipt(approved)+"\n"+tenant+"\n"+sql(r,verifiers);
 A.transaction(body,true);
 fs.mkdirSync(dir,{recursive:true});
 save(r,true);
 for(const [i,o] of objects.entries()){
  const created=JSON.parse(S.k(["create","-f","-","-o","json"],JSON.stringify(o)));
  r.uids.push(checkObject(created,r,i));save(r,false);
 }
 assert.equal(gate(),0);
 assert.deepEqual(ingress(),voice);
 privileges();
 assert.equal(S.sql("SELECT encode(sha256(pg_read_binary_file(current_setting('hba_file'))),'hex')"),overlay.hash);
 for(const [i,id] of r.uids.entries())assert.equal(inspect(i,r),id);
 A.transaction(body);
 assert.equal(gate(),2);
 assert.equal(S.sql("SELECT count(*) FROM pg_roles WHERE rolname IN ('"+roles.join("','")+"') AND rolcanlogin"),"6");
 return {issued:true,id:r.id,expires:r.expires};
}
function revoke(){
 const r=JSON.parse(fs.readFileSync(active,"utf8"));
 assert.ok(uid(r.id)&&Array.isArray(r.uids)&&r.uids.length<=names.length&&r.uids.every(uid));
 gate();
 const ids=names.map((_,i)=>inspect(i,r));
 A.transaction(A.checkReceipt(approved)+"\n"+sql(r));
 A.transaction(A.checkReceipt(approved)+"\n"+terminate());
 assert.equal(gate(),0);
 assert.equal(S.sql("SELECT count(*) FROM pg_stat_activity WHERE usename IN ('"+roles.join("','")+"')"),"0");
 for(const [i,id] of ids.entries()){
  if(!id)continue;
  const url="/api/v1/namespaces/"+ns+"/"+(i===2?"configmaps":"secrets")+"/"+names[i];
  stopped();
  assert.equal(inspect(i,r),id);
  S.k(["delete","--raw",url,"-f","-"],JSON.stringify({apiVersion:"v1",kind:"DeleteOptions",preconditions:{uid:id}}));
  assert.equal(inspect(i,r),null);
 }
 fs.renameSync(active,path.join(dir,r.id+".revoked.json"));
 return {revoked:true,id:r.id};
}
if(require.main===module)try{
 const [op,file]=process.argv.slice(2);
 assert.ok((op==="issue"&&process.argv.length===4)||(op==="revoke"&&process.argv.length===3));
 console.log(JSON.stringify(op==="issue"?issue(file):revoke()));
}catch(e){
 console.error("C16 stopped at "+(e.stack?.match(/CallbackCredentials\.cjs:\d+/)?.[0]||"gate")+"; inspect active receipt before retry");
 process.exitCode=1;
}
module.exports={checkObject,checkScope,prepare,sql,scram,terminate,ingress,privileges,rotationSQL,materialDigest:digest};


