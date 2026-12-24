"use strict";
const {test}=require("node:test"),assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process");
const {neighbors}=require("./Check-StateRelease.cjs");
test("C15 observed Docker inventory, isolation and predecessor hashes",{skip:process.env.V2_CHECK_C15!=="1"},()=>{
 const expected=require("../../bin/projectpoutine-v2/release-state-391/prepared.json").inv.v1;
 const data={};
 neighbors(expected,(...args)=>data[args[0]]=execFileSync("docker",["--context","desktop-linux",...args],{encoding:"utf8",windowsHide:true}).trim());
 const check=(ps,inspect)=>neighbors(expected,command=>({ps,inspect})[command]);
 assert.equal(check(data.ps,data.inspect).historical,expected);
 for(const ps of [data.ps+"\nunexpected app running",data.ps.replace(/FastLaneFamily .*/,""),data.ps.replace(/FastLaneFamily \w+ running/,"FastLaneFamily replaced running")]){
   assert.throws(()=>check(ps,data.inspect));
 }
 for(const value of [" running "," net:fastlanefamily_game","8443/tcp","/app/data","sha256:"]){
   assert.ok(data.inspect.includes(value));
   assert.throws(()=>check(data.ps,data.inspect.replace(value,"drift")));
 }
});
