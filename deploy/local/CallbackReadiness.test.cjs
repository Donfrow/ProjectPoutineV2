"use strict";
const test=require("node:test"),assert=require("node:assert/strict");
const {evaluate}=require("./CallbackReadiness.cjs");
const now=Date.UTC(2026,11,23);
const future=new Date(now+8*86400000).toISOString();
function baseline(){
 return {voice:true,systemPinned:true,profile:true,trust:{ok:true,plans:0,liveArms:0,
 inactiveStationCertificates:{expired:0},serving:{server:future,browser:future,client:future},
 stations:Array.from({length:5},()=>({expires:future}))}};
}
test("release and profile failures accumulate",()=>{
 const data=baseline();
 assert.deepEqual(evaluate(data,now),{reasons:[],warnings:[]});
 data.profile=data.voice=data.systemPinned=false;
 assert.deepEqual(evaluate(data,now).reasons,["system-release-drift","station-profile-incomplete","voice-release-drift"]);
});
test("certificate boundaries and missing data fail closed",()=>{
 const data=baseline();
 data.trust.stations[1].expires=new Date(now+7*86400000).toISOString();
 assert.deepEqual(evaluate(data,now).warnings,["certificate-expires-within-seven-days"]);
 assert.deepEqual(evaluate(data,now+7*86400000).reasons,["certificate-expired"]);
 data.trust.serving.server="bad";
 assert.deepEqual(evaluate(data,now).reasons,["certificate-inventory-incomplete"]);
 data.trust.liveArms=1;
 assert.equal(evaluate(data,now).reasons.length,2);
});
