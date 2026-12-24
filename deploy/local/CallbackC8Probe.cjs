"use strict";
const assert=require("node:assert/strict"),https=require("node:https");
const {spawn}=require("node:child_process");
const {scope,hash}=require("./Release-State.cjs");
const {randomUUID}=require("node:crypto");
const host="voice-ingress.projectpoutine-v2.svc.cluster.local";
const route="/internal/voice/v1/callback-station/enrollment/lookup";
function request(port,keys,body){
 const bytes=body?JSON.stringify(body):"";
 const material=name=>Buffer.from(keys.launcher.tls[name],"base64");
 return new Promise((resolve,reject)=>{
  const req=https.request({host:"127.0.0.1",port,servername:host,agent:false,method:body?"POST":"GET",path:route,
    ca:material("ca.crt"),cert:material("tls.crt"),key:material("tls.key"),minVersion:"TLSv1.3",rejectUnauthorized:true,
    headers:{Host:host,"Content-Type":"application/json","Content-Length":Buffer.byteLength(bytes)}},res=>{
      const peer=res.socket.getPeerCertificate();
      if(!peer.raw||hash(peer.raw)!==keys.pin||!res.socket.authorized){res.destroy();return reject(Error("ingress pin"))}
      const result=res.statusCode;
      res.on("error",reject).on("end",()=>resolve(result)).resume();
    });
  req.setTimeout(6500,()=>req.destroy(Error("lookup deadline")));
  req.on("error",reject);req.end(bytes);
 });
}
async function probe(pod,keys,fields){
 const child=spawn("kubectl",[...scope,"port-forward","--address","127.0.0.1","pod/"+pod,":9443"],{windowsHide:true,stdio:["ignore","pipe","ignore"]});
 try{
  const port=await new Promise((resolve,reject)=>{
   const timer=setTimeout(()=>reject(Error("private tunnel timeout")),15000);
   let line="";
   child.once("error",fail).once("close",fail);
   function fail(){clearTimeout(timer);reject(Error("private tunnel stopped"))}
   child.stdout.on("data",b=>{
    line+=b;const m=/Forwarding from 127\.0\.0\.1:(\d+) -> 9443/.exec(line);
    if(m){clearTimeout(timer);resolve(Number(m[1]))}
   });
  });
  // A valid identity must reach the enrollment handler, with no eligible plan.
  const input={tenant:fields.V2_CALLBACK_ENROLLMENT_TENANT,generation:fields.V2_CALLBACK_ENROLLMENT_GENERATION,pod:randomUUID(),core:randomUUID(),adapterBoot:randomUUID()};
  assert.equal(await request(port,keys,null),405);
  assert.equal(await request(port,keys,input),404);
  assert.equal(await request(port,keys,{...input,tenant:randomUUID()}),404);
  const wrong=await request(port,{...keys,launcher:keys.workers.browserAdapter},input);
  assert.ok([403,404].includes(wrong));
  return {mutualTLS:true,unbound:404,foreignTenant:404,wrongPurpose:wrong};
 }finally{if(child.exitCode===null&&!child.killed)child.kill()}
}
module.exports={probe};
