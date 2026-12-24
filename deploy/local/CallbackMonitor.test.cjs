"use strict";
const {test}=require("node:test"),assert=require("node:assert/strict");
const {observe,exitCode,neighbors,counts}=require("./CallbackMonitor.cjs");
const {hash}=require("./Release-State.cjs");
const start=Date.UTC(2026,11,23),day=86400000;
function fixture(){
 return {guard:()=>{},snapshot:()=>({healthy:true,key:"one",voice:"voice"}),
 database:()=>({...Object.fromEntries(Object.keys(counts).map(k=>[k,0])),sealedRoles:10}),
 trust:()=>({dates:[new Date(start+10*day).toISOString()],expired:0}),
 neighbors:()=>"ok",channels:()=>0};
}
function verify(changes,status,code,clock=()=>start){
 const r=observe({...fixture(),...changes},clock);
 assert.equal(r.status,status);assert.equal(exitCode(status),code);
 assert.equal(r.activationApproved,false);
 return r;
}
test("complete sealed snapshot",()=>verify({},"ok",0));
test("dispatch custody and database transport",()=>{
 for(const key of ["dispatchPending","dispatchUnknown","commissioned"])
  verify({database:()=>({...fixture().database(),[key]:1})},"critical",2);
 verify({database:()=>({...fixture().database(),databaseTLSOff:1})},"warning",1);
});
test("deployment drift and unsealed access",()=>{
 verify({snapshot:()=>({key:"same",healthy:false})},"critical",2);
 verify({database:()=>({...fixture().database(),sealedRoles:4})},"critical",2);
 verify({database:()=>({...fixture().database(),qaAuthority:1})},"critical",2);
 verify({channels:()=>1},"critical",2);
});
test("expired and expiring certificates",()=>{
 for(const [offset,status,code] of [[-1,"critical",2],[5,"warning",1]])
  verify({trust:()=>({dates:[new Date(start+offset*day).toISOString()],expired:0})},status,code);
});
test("lag",()=>verify({database:()=>({...fixture().database(),lateWatches:1})},"warning",1));
test("partial, failed, inconsistent and stale reads",()=>{
 let n=0;
 verify({database:()=>({...fixture().database(),connections:n++})},"unknown",3);
 verify({database:()=>({})},"unknown",3);
 const r=verify({trust:()=>{throw Error("credential")}},"unknown",3);
 assert.ok(!JSON.stringify(r).includes("credential"));
 verify({snapshot:()=>({key:n++,healthy:true})},"unknown",3);
 verify({},"unknown",3,()=>start+130000*n++);
 verify({guard:()=>{throw Error()}},"unknown",3);
});
test("only a single unrelated running replacement may warn",()=>{
 const old="FastLaneFamily 765ba79518c2bed9c91ee6d63047818fc0aa31ff16114d95c727fc84340fca48 running";
 const row="FastLaneFamily "+"a".repeat(64)+" running",base=hash(old);
 assert.equal(neighbors([old],base),"ok");
 assert.equal(neighbors([row],base),"warning");
 for(const rows of [[row,row],[row,"unexpected"],[row.replace("running","dead")],[]])
  assert.equal(neighbors(rows,base),"critical");
});

