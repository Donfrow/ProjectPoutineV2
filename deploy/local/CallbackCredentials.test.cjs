"use strict";
const {test}=require("node:test"),assert=require("node:assert/strict"),crypto=require("node:crypto");
const {checkScope,checkObject,prepare,sql}=require("./CallbackCredentials.cjs");
const uuid=crypto.randomUUID;
const voice={ca:"test-voice-root",pin:"a".repeat(64),address:"10.0.0.1:9443"};
const profile={tenant:uuid(),station:uuid(),adapterBoot:uuid(),runtime:uuid(),target:"sip:1234@10.0.0.1:5060\nsip:32@192.168.0.1:5060"};
test("reject unexpected fields, identifiers and out-of-scope targets",()=>{
 for(const change of [{other:true},{station:profile.tenant},{tenant:"'--"},...[
  "sip:1234@8.8.8.8:5060","sip:1234@172.32.0.1:5060","sip:1234@127.0.0.1:5060",
  profile.target+"\n",profile.target+"\n"+profile.target,profile.target.replace("\n","\r\n"),
  Array.from({length:513},(_,i)=>"sip:"+(100+i)+"@10.1.2.3:5060").join("\n")
 ].map(target=>({target}))])assert.throws(()=>checkScope({...profile,...change}));
});
const value=(o,k)=>Buffer.from(o.data[k],"base64").toString();
test("offline issuance, reciprocal leaf pins, expiry, rotation, immutable identity, redacted receipt",()=>{
 const {objects,receipt:r,verifiers}=prepare(profile,"test-root",voice);
 const [db,w,cm,n,witness,station,adapter,executor]=objects;
 assert.equal(cm.data.target,profile.target);
 assert.equal(value(n,"target"),profile.target);
 for(const [o,i,peer,ca,usage] of [[w,1,n,"client-ca.crt","2"],[n,3,w,"ca.crt","1"]]){
  const cert=new crypto.X509Certificate(value(o,"tls.crt"));
  assert.equal(cert.verify(new crypto.X509Certificate(value(peer,ca)).publicKey),true);
  assert.equal(cert.checkPrivateKey(crypto.createPrivateKey(value(o,"tls.key"))),true);
  assert.equal(cert.fingerprint256.replaceAll(":","").toLowerCase(),value(peer,i===1?"client.sha256":"server.sha256"));
  assert.deepEqual(cert.keyUsage,["1.3.6.1.5.5.7.3."+usage]);
  assert.equal(Date.parse(r.expires),Date.parse(cert.validTo));
 }
 const passwords=[new URL(value(db,"database-url")).password,value(n,"db.password"),value(witness,"db.password"),...["control","adapter","executor"].map(n=>value(station,n+".password"))];
 for(const [actor,k,dns] of [[adapter,"adapter","callback-browser-adapter"],[executor,"executor","callback-station-executor"]]){
  const cert=new crypto.X509Certificate(value(actor,"tls.crt"));
  assert.equal(cert.subjectAltName,"DNS:"+dns+".projectpoutine-v2.internal");
  assert.equal(cert.verify(new crypto.X509Certificate(value(station,k+"-ca.crt")).publicKey),true);
  assert.equal(cert.checkPrivateKey(crypto.createPrivateKey(value(actor,"tls.key"))),true);
  assert.equal(cert.fingerprint256.replaceAll(":","").toLowerCase(),value(station,k+".sha256"));
  assert.equal(value(actor,"runtime"),profile.runtime);
  assert.equal(value(actor,"server.sha256"),voice.pin);
  assert.deepEqual(cert.keyUsage,["1.3.6.1.5.5.7.3.2"]);
 }
 assert.notEqual(value(station,"adapter-ca.crt"),value(station,"executor-ca.crt"));
 const statement=sql(r,verifiers);
 assert.equal(new Set(passwords).size,6);assert.ok(!witness.data["switch-core"]);
 for(const secret of [...passwords,...verifiers,profile.target,profile.tenant])assert.ok(!JSON.stringify(r).includes(secret));
 for(const password of passwords)assert.ok(!statement.includes(password));
 assert.equal((statement.match(/ LOGIN PASSWORD 'SCRAM-SHA-256/g)||[]).length,6);
 assert.equal((sql(r).match(/ NOLOGIN PASSWORD NULL/g)||[]).length,6);
 assert.throws(()=>sql(r,verifiers.slice().reverse()));
 for(const [i,o] of objects.entries()){
  o.metadata.uid=uuid();r.uids.push(checkObject(o,r,i));
  assert.throws(()=>checkObject({...o,immutable:false},r,i));
  assert.throws(()=>checkObject({...o,data:{}},r,i));
  assert.throws(()=>checkObject({...o,metadata:{...o.metadata,uid:uuid()}},r,i));
 }
 const rotated=prepare(profile,"test-root",voice).receipt;
 for(const key of ["client","server","id","seals"])assert.notDeepEqual(rotated[key],r[key]);
});



