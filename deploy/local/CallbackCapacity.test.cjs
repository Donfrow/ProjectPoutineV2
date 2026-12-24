"use strict";
const {test}=require("node:test"),A=require("node:assert/strict");
const {capacity}=require("./CallbackCapacity.cjs");
const base={configured:true,state:"active",valid:true,rotationInstalled:true,occupied:false,unknown:false};
const read=(used,extra={})=>capacity({...base,used,...extra});
test("Switch boot capacity reports early drain and hard stop",()=>{
 A.equal(read(59).status,"available");
 A.equal(read(60).checkDrain,true);
 A.equal(read(62).remaining,1);
 A.equal(read(63).status,"full");
 A.equal(read(64).remaining,0);
 A.equal(read(60,{rotationInstalled:false}).checkDrain,false);
});
test("Any unknown or occupied custody blocks rotation",()=>{
 A.equal(read(63,{unknown:true}).status,"quarantine");
 for(const extra of [{occupied:true},{unknown:true},{state:"draining"},{valid:false}])
  A.equal(read(63,extra).checkDrain,false);
 A.equal(read(0,{configured:false,state:null,valid:null}).status,"uncommissioned");
 for(const used of [-1,"60",null,2.2])A.throws(()=>read(used));
});
