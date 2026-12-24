"use strict";
const {test}=require("node:test"),assert=require("node:assert/strict");
const fs=require("node:fs"),path=require("node:path");
const {resetProof,checkReset}=require("./Check-StateRelease.cjs");
const fixture=["0|","0|0|0|0|4|0|0|0","7714077369538420775|16384|1|52635290-5fac-403d-a9ec-3d0fba9ad897|t|1|d1de461a5a6e9093803fdbb0e987149f8fa3019fde928836e168bf95b32aec9b"];
test("reset proof rejects any alternate data or missing proof",()=>{
 const read=file=>fs.readFileSync(path.join(__dirname,"../../bin/projectpoutine-v2",file));
 const files=[];
 const snapshot=fixture.join("\n");
 const verified=resetProof(snapshot,file=>{files.push(file);return read(file)});
 assert.equal(files.length,6);
 assert.equal(verified.reset.priorArchive,"83|1ec9c8ddc2bda81406d046bd8bbff6034ae2759164f68a02a53fbc0480c58d0d");
 for(const changed of files){
  assert.throws(()=>resetProof(snapshot,file=>file===changed?Buffer.from("different"):read(file)));
 }
 for(let row=0;row<fixture.length;row++){
  const columns=fixture[row].split("|");
  for(let i=0;i<columns.length;i++){
   const alternate=fixture.slice();
   alternate[row]=columns.map((value,j)=>j===i?value+"1":value).join("|");
   assert.throws(()=>resetProof(alternate.join("\n")));
  }
 }
 assert.throws(()=>resetProof(snapshot+"\nunexpected"));
 assert.throws(()=>resetProof(""));
});
test("installed tenant and archive in one read-only repeatable snapshot",{skip:process.env.V2_RESET_VERIFY!=="1"},()=>{
 const S=require("./Release-State.cjs");
 S.guard();
 const result=checkReset(S.sql);
 assert.equal(result.archive,"0|");
 assert.equal(result.counts,fixture[1]);
});
