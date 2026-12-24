"use strict";
// Run with a dual-signed JSON envelope on stdin. Default is read-only.
// --commit executes ONE signed phase. Activation additionally requires an
// inherited fd 3 with the C16 JSON array of six SCRAM verifiers, never passwords.
// Trust roots are installed separately by the host administrator. The native
// operator attests signer provisioning, the controller attests immutable data
// hashes, certificate validation and fencing, both over the same phase payload.
// Trust JSON contains controller and native public PEM strings plus lowercase
// SHA-256 ca and ingress pins. The signed envelope contains payload plus native
// and controller base64 signatures over message(role,payload). Epoch times are
// milliseconds. Each generation carries the full public C16 receipt and its
// materialDigest, signer Secret name/UID and SHA-256 of the native signer key.
// Preserve both receipts independently. Stage and activation require new
// signatures, never reuse the prior phase as authorization to advance.
const assert=require("node:assert/strict"),crypto=require("node:crypto"),fs=require("node:fs");
const S=require("./Release-State.cjs"),C=require("./CallbackCredentials.cjs"),A=require("./Install-CallbackService.cjs");
const objects=["callback-service-db","callback-service-tls","callback-service-scope","callback-native",
 "callback-witness","callback-private-station","callback-private-adapter","callback-private-executor"];
const roles=["v2_callback_service_worker","v2_callback_service_receiver","v2_callback_native_witness",
 "v2_callback_browser_link_control","v2_callback_browser_link_runtime","v2_callback_station_service_executor"];
const ids=x=>typeof x==="string"&&/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(x)&&!/^0{8}(-0{4}){3}-0{12}$/.test(x);
const hash=x=>typeof x==="string"&&/^[0-9a-f]{64}$/.test(x)&&!/^0+$/.test(x);
const keys=(o,names)=>assert.deepEqual(Object.keys(o).sort(),names.split(" ").sort());
function canonical(v){
 if(Array.isArray(v))return "["+v.map(canonical).join(",")+"]";
 if(v&&typeof v==="object")return "{"+Object.keys(v).sort().map(k=>JSON.stringify(k)+":"+canonical(v[k])).join(",")+"}";
 return JSON.stringify(v);
}
const message=(role,p)=>Buffer.from("projectpoutine-v2/callback-rotation/1/"+role+"\n"+canonical(p));
function unique(a,n,valid){
 assert.ok(Array.isArray(a)&&a.length===n&&a.every(valid)&&new Set(a).size===n);
}
function generation(g,p,trust){
 keys(g,"runtime core boot signer signerUID signerPin receipt material");
 assert.ok(typeof g.signer==="string"&&/^callback-station-native-[0-9a-f]{12}$/.test(g.signer)&&hash(g.signerPin));
 const r=g.receipt;
 keys(r,"id scope expires ca client server adapter executor ingress seals data uids");
 unique([p.tenant,p.station,g.runtime,g.core,g.boot,g.signerUID,r.id],7,ids);
 unique(r.uids,8,ids);unique(r.data,8,hash);unique(r.seals,6,hash);
 unique([r.client,r.server,r.adapter,r.executor,g.signerPin,r.ca,r.ingress],7,hash);
 assert.ok(hash(g.material)&&r.ca===trust.ca&&r.ingress===trust.ingress);
 const scope={tenant:p.tenant,station:p.station,target:p.target,runtime:g.runtime,adapterBoot:g.boot};
 // Uses C16's exact private SIP scope, UID and receipt digest rules.
 C.rotationSQL(r,null,scope,g.material);
 return scope;
}
function verify(e,trust,now){
 keys(e,"payload controller native");keys(trust,"controller native ca ingress");
 const p=e.payload;
 keys(p,"phase issued expires tenant station target prior next");
 assert.ok(["drain","stage","activate","render"].includes(p.phase));
 const roots=new Set();
 for(const role of ["controller","native"]){
  const key=crypto.createPublicKey(trust[role]);
  assert.equal(key.asymmetricKeyType,"ed25519");
  roots.add(key.export({format:"der",type:"spki"}).toString("base64"));
  const sig=Buffer.from(e[role],"base64");
  assert.ok(sig.length===64&&sig.toString("base64")===e[role]&&crypto.verify(null,message(role,p),key,sig));
 }
 assert.equal(roots.size,2);
 assert.ok(Number.isSafeInteger(p.issued)&&Number.isSafeInteger(p.expires)&&p.issued<=now&&now<p.expires&&p.expires-p.issued<=120000);
 generation(p.prior,p,trust);
 if(p.phase==="drain")assert.equal(p.next,null);
 else{
  generation(p.next,p,trust);
  const a=p.prior,b=p.next;
  unique([a,b].flatMap(x=>[x.runtime,x.core,x.boot,x.signerUID,x.receipt.id,...x.receipt.uids]),26,ids);
  unique([a,b].flatMap(x=>[x.signerPin,x.receipt.client,x.receipt.server,x.receipt.adapter,x.receipt.executor,...x.receipt.seals]),22,hash);
  assert.ok(a.signer!==b.signer&&Date.parse(b.receipt.expires)>p.expires);
 }
 return p;
}
function state(p,row){
 const a=p.prior,b=p.next;
 assert.ok(row.idle===true&&row.used>=60&&row.unexpired===true);
 assert.deepEqual(row.targets.slice().sort(),p.target.split("\n").sort());
 assert.ok(row.prior===a.runtime&&row.retiredCore===a.core&&row.retiredBoot===a.boot);
 if(row.stopped===null){
  assert.ok(row.active===a.runtime&&row.state==="active"&&row.open===true);
  return "drain";
 }
 if(row.resumed!==null){
  assert.ok(b&&row.active===b.runtime&&row.state==="active"&&row.open===true&&row.issuance===b.receipt.id&&row.material===b.material);
 }else{
  assert.ok(row.active===a.runtime&&row.state==="draining");
  if(row.next===null)return row.sealed===true?"stage":"seal";
  assert.equal(row.sealed,true);
 }
 assert.ok(b&&row.next===b.runtime&&row.core===b.core&&row.boot===b.boot);
 return row.resumed===null?"activate":"complete";
}
function observation(p){
 const a=p.prior,r=(p.next||a).receipt;
 const owned=receipt=>roles.map((role,i)=>"(rolname='"+role+"' AND rolcanlogin AND encode(sha256(convert_to(rolpassword,'UTF8')),'hex')='"+receipt.seals[i]+"')").join(" OR ");
 return `SELECT json_build_object('active',n.runtime_id,'state',n.state,'prior',v.runtime_id,
 'retiredCore',v.switch_core,'retiredBoot',v.adapter_boot,'used',b.used,'unexpired',n.expires_at>clock_timestamp(),
 'targets',ARRAY(SELECT DISTINCT d.target FROM v2_voice.callback_return_routes d
 WHERE (d.tenant_id,d.binding,d.queue_id)=(n.tenant_id,n.binding,n.queue_id) AND d.revoked_at IS NULL),
 'stopped',m.stopped_at,'resumed',m.resumed_at,'next',m.next_runtime,'core',m.next_core,'boot',m.next_boot,
 'issuance',m.issuance_id,'material',encode(m.material_sha256,'hex'),
 'idle',NOT q.occupied AND NOT q.unknown AND NOT EXISTS(SELECT FROM pg_stat_activity WHERE usename IN ('${roles.join("','")}')),
 'sealed',(SELECT count(*)=6 FROM pg_authid WHERE rolname IN ('${roles.join("','")}') AND NOT rolcanlogin AND rolpassword IS NULL),
 'open',(SELECT count(*)=6 FROM pg_authid WHERE CASE WHEN m.resumed_at IS NULL THEN ${owned(a.receipt)} ELSE ${owned(r)} END))
 FROM v2_voice.callback_service_stations n JOIN v2_voice.callback_station_runtimes v
 ON (n.tenant_id,v.tenant_id,v.runtime_id)=('${p.tenant}',n.tenant_id,'${a.runtime}')
 JOIN v2_voice.private_boot_budget b USING(switch_core)
 LEFT JOIN v2_voice.callback_boot_rotations m ON (m.tenant_id,m.station_id,m.prior_runtime)=(n.tenant_id,n.station_id,v.runtime_id)
 CROSS JOIN LATERAL (SELECT (j->>'occupied')::boolean occupied,(j->>'unknown')::boolean unknown
 FROM (${require("./CallbackCapacity.cjs").query}) cap(j)) q WHERE n.station_id='${p.station}'`;
}
function transition(p,step,trust,verifiers){
 const a=p.prior,b=p.next,g=step==="activate"?b:a;
 const scope=generation(g,p,trust);
 const rotate=`v2_voice.rotate_callback_boot('${p.tenant}','${p.station}','${a.runtime}','${a.core}',
 ${step==="stage"?"'"+b.runtime+"','"+b.core+"','"+b.boot+"'":"NULL,NULL,NULL"})`;
 const gate=`LOCK TABLE v2_voice.callback_return_routes,v2_voice.callback_boot_rotations IN SHARE ROW EXCLUSIVE MODE;
 DO $guard$ BEGIN
 IF NOT EXISTS(SELECT FROM v2_voice.callback_service_stations n
 JOIN v2_voice.callback_station_runtimes v ON (n.tenant_id,v.runtime_id,v.switch_core,v.adapter_boot)=(v.tenant_id,'${a.runtime}','${a.core}','${a.boot}')
 WHERE (n.tenant_id,n.station_id,n.runtime_id)=('${p.tenant}','${p.station}','${a.runtime}')
 AND n.expires_at>clock_timestamp() AND ARRAY(SELECT DISTINCT d.target FROM v2_voice.callback_return_routes d
 WHERE (d.tenant_id,d.binding,d.queue_id)=(n.tenant_id,n.binding,n.queue_id) AND d.revoked_at IS NULL ORDER BY d.target)
 =ARRAY(SELECT unnest(ARRAY['${p.target.split("\n").join("','")}']) ORDER BY 1))
 THEN RAISE EXCEPTION 'rotation scope changed'; END IF;
 ${step==="activate"?`IF NOT EXISTS(SELECT FROM v2_voice.callback_boot_rotations WHERE tenant_id='${p.tenant}' AND prior_runtime='${a.runtime}' AND next_core='${b.core}' AND resumed_at IS NULL) THEN RAISE EXCEPTION 'core changed'; END IF;`:
 `IF ${rotate} IS DISTINCT FROM '${step==="stage"?"staged":step==="seal"?"replayed":"drained"}' THEN RAISE EXCEPTION 'rotation denied'; END IF;`}
 END $guard$;`;
 if(step==="activate")assert.ok(Array.isArray(verifiers));
 const sql=step==="stage"?"":C.rotationSQL(g.receipt,step==="activate"?verifiers:null,scope,g.material);
 return gate+sql+`DO $fresh$ BEGIN IF clock_timestamp()>=to_timestamp(${p.expires}/1000.0)
 THEN RAISE EXCEPTION 'expired approval'; END IF; END $fresh$;`;
}
// Only public metadata and certs are selected. The signed material digest
// commits the controller to the full C16 data hashes at these immutable UIDs.
function signerMetadata(g,raw){
 const [uid,immutable,deleted,owned,runtime,...files]=raw.split("|");
 assert.ok(uid===g.signerUID&&immutable==="true"&&!deleted&&!owned);
 const actual=Buffer.from(runtime,"base64").toString("utf8");
 assert.ok(actual===g.runtime||actual===g.runtime+"\n");
 assert.deepEqual(files.sort(),["station-bridge-key","station-connected-media-key","station-physical-end-key",
  "station-qa-key","station-qa-runtime","station-recipient-admission-key","station-recipient-receipt-signing-seed"]);
 return uid;
}
function signerObject(g){
 const format='{{.metadata.uid}}|{{.immutable}}|{{if .metadata.deletionTimestamp}}deleted{{end}}|{{if .metadata.ownerReferences}}owned{{end}}|'+
  '{{index .data "station-qa-runtime"}}{{range $key,$value := .data}}{{if $value}}|{{$key}}{{end}}{{end}}';
 return signerMetadata(g,S.k(["get","secret",g.signer,"-o","go-template="+format]));
}
function inspect(g){
 const pods=JSON.parse(S.k(["get","pods","-o","json"])).items;
 for(const pod of pods){
  const spec=JSON.stringify(pod.spec);
  assert.ok(objects.every(n=>!spec.includes(JSON.stringify(n))));
 }
 const pins={1:"client",3:"server",6:"adapter",7:"executor"};
 const dns={1:"callback-service.projectpoutine-v2.internal",3:"callback-native.projectpoutine-v2.svc.cluster.local",
  6:"callback-browser-adapter.projectpoutine-v2.internal",7:"callback-station-executor.projectpoutine-v2.internal"};
 return [...objects,g.signer].map((name,i)=>{
  if(i===8)return signerObject(g);
  const template='{{.metadata.uid}}|{{.immutable}}|{{if .metadata.deletionTimestamp}}deleted{{end}}|{{if .metadata.ownerReferences}}owned{{end}}|'+
   '{{index .metadata.labels "projectpoutine.credentials"}}'+
   (pins[i]?'|{{index .data "tls.crt"}}':'');
  const [uid,immutable,deleted,owned,label,cert]=S.k(["get",i===2?"configmap":"secret",name,"-o","go-template="+template]).split("|");
  assert.ok(immutable==="true"&&!deleted&&!owned&&label===g.receipt.id);
  if(cert!==undefined||pins[i]){
   const leaf=new crypto.X509Certificate(Buffer.from(cert,"base64"));
   assert.ok(!leaf.ca&&S.hash(leaf.raw)===g.receipt[pins[i]]);
   assert.equal(leaf.subjectAltName,"DNS:"+dns[i]);
   assert.equal(Date.parse(leaf.validTo),Date.parse(g.receipt.expires));
   assert.ok(Date.parse(leaf.validFrom)<=Date.now());
   assert.deepEqual(leaf.keyUsage,["1.3.6.1.5.5.7.3."+(i===3?"1":"2")]);
  }
  return uid;
 });
}
function plan(e,trust,row,seen,now){
 const p=verify(e,trust,now);
 assert.notEqual(p.phase,"render");
 const step=state(p,row),g=p.next||p.prior;
 assert.deepEqual(seen,[...g.receipt.uids,g.signerUID]);
 const replay=step===({drain:"stage",stage:"activate",activate:"complete"})[p.phase];
 assert.ok(replay||step===p.phase||(p.phase==="drain"&&step==="seal"));
 return {step,replay};
}
function input(fd,max){
 const buf=Buffer.alloc(max+1);
 let n=0;
 while(n<=max){
  const count=fs.readSync(fd,buf,n,buf.length-n,null);
  if(!count)break;
  n+=count;
 }
 assert.ok(n>0&&n<=max);
 return JSON.parse(buf.toString("utf8",0,n));
}
function hostTrust(){
 const file=process.platform==="win32"?String.raw`C:\ProgramData\ProjectPoutineV2\callback-rotation-trust.json`:"/etc/projectpoutine-v2/callback-rotation-trust.json";
 const st=fs.lstatSync(file);
 assert.ok(st.isFile()&&st.size<=8192&&(process.platform==="win32"||(st.uid===0&&(st.mode&0o022)===0)));
 return JSON.parse(fs.readFileSync(file,"utf8"));
}
function rendering(e,trust,profile,row,seen,now){
 const p=verify(e,trust,now),g=p.next;
 assert.equal(p.phase,"render");
 assert.deepEqual(profile,generation(g,p,trust));
 assert.equal(state(p,row),"complete");
 assert.deepEqual(seen,[...g.receipt.uids,g.signerUID]);
 return g;
}
function activeSigner(e,profile,binding){
 const trust=hostTrust(),p=verify(e,trust,Date.now()),g=p.next;
 assert.ok(p.phase==="render"&&ids(binding));
 const seen=inspect(g);
 const row=JSON.parse(S.sql(observation(p)));
 assert.equal(S.sql(`SELECT EXISTS(SELECT FROM v2_voice.callback_connected_authority_v2 a
 JOIN v2_voice.callback_service_stations n USING(tenant_id,station_id,runtime_id)
 JOIN v2_voice.callback_station_runtimes v USING(tenant_id,runtime_id,adapter_boot,switch_core,binding,queue_id)
 JOIN v2_voice.callback_boot_rotations m ON (m.tenant_id,m.station_id,m.next_runtime,m.next_core,m.next_boot)=
 (a.tenant_id,a.station_id,a.runtime_id,a.switch_core,a.adapter_boot)
 WHERE (a.tenant_id,a.station_id,a.runtime_id,a.switch_core,a.adapter_boot,n.binding)=
 ('${p.tenant}','${p.station}','${g.runtime}','${g.core}','${g.boot}','${binding}')
 AND m.resumed_at<=a.enabled_at AND m.issuance_id='${g.receipt.id}' AND m.material_sha256=decode('${g.material}','hex')
 AND n.state='active' AND n.expires_at>clock_timestamp() AND v.drained_at IS NULL AND v.retired_at IS NULL)`),"t");
 return rendering(e,trust,profile,row,seen,Date.now());
}
function run(commit){
 const trust=hostTrust();
 const envelope=input(0,65536),p=verify(envelope,trust,Date.now());
 assert.notEqual(p.phase,"render");
 S.guard();
 const release=A.checkReceipt(require("./CallbackServiceSchema.cjs").approved)+require("./CallbackC26.cjs").successor()+
  require("./CallbackC27.cjs").verify+require("./CallbackC28.cjs").verify+require("./CallbackC28Retry.cjs").verify;
 A.transaction(release,true);
 C.privileges();
 const check=()=>{
  const seen=inspect(p.next||p.prior);
  const row=JSON.parse(S.sql(observation(p)));
  return plan(envelope,trust,row,seen,Date.now());
 };
 const before=check();
 if(!commit||before.replay)return {...before,changed:false};
 const verifiers=before.step==="activate"?input(3,4096):null;
 const body=release+transition(p,before.step,trust,verifiers);
 A.transaction(body,true);
 assert.deepEqual(check(),before);
 A.transaction(body);
 const after=check();
 assert.ok(after.replay);
 return {...after,changed:true};
}
if(require.main===module)try{
 assert.ok(process.argv.length===2||process.argv.length===3&&["--dry-run","--commit"].includes(process.argv[2]));
 console.log(JSON.stringify(run(process.argv[2]==="--commit")));
}catch{
 console.error("Callback rotation refused or interrupted. Recheck signed phase in dry-run before retry.");
 process.exitCode=1;
}
module.exports={message,verify,state,plan,transition,observation,activeSigner,rendering,signerMetadata,signerObject};
