"use strict";
const {test}=require("node:test"),assert=require("node:assert/strict");
const {parse}=require("./ConnectorLab.cjs");
const {exercise}=require("./Install-ConnectorLab.cjs");

test("operator commands cannot override an endpoint, path or account",()=>{
  for(const args of [[],["run"],["fixture"],["serve"],["status","https://example.org"],["mail"],["submit","../lab"],["reconcile"," "],["mail","x".repeat(49)],["submit","a","b"]]){
    assert.throws(()=>parse(args));
  }
  for(const action of ["submit","reject","mail","reconcile"]){
    const args=[action,"id_1-2"];
    assert.deepEqual(parse(args),args);
  }
});
function sample(fault){
  let replaced=false,sent=false,finished=false;
  return exercise(action=>{
    switch(action){
      case "status":return {instance:"one",connectors:["ready","ready","ready"]};
      case "reject":return {rejected:true};
      case "submit":return {replay:replaced};
      case "accept":return {tasks:["a",replaced && fault==="changed"?"c":"b"]};
      case "mail":return {task:"m",messageHash:"msg",status:sent?"sent":"unknown"};
      case "inventory":return ["alpha","beta","mail"].map((tenant,i)=>({tenant,task:"abm"[i],state:finished && i<2?"completed":"active"}));
      case "replace":replaced=true;return {ready:true,previous:"one",instance:fault==="same"?"one":"two"};
      case "reconcile":sent=true;return {task:"m",messageHash:fault==="other"?"wrong":"msg",status:"sent"};
      case "effects":return {fetched:1,sent:fault==="duplicate"?2:1};
      case "finish":finished=true;return {finished:true,tasks:["a","b"]};
    }
  },"fixture");
}
test("release gate rejects stale processes, changed assignments, mismatched receipts and duplicate sends",()=>{
  assert.ok(sample().replayPreserved);
  for(const fault of ["same","changed","other","duplicate"])assert.throws(()=>sample(fault));
});
