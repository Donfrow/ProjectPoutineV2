"use strict";
const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

function tools(request) {
  class Item {
    children = [];
    attrs = {};
    setAttribute(k,v) { this.attrs[k]=v; }
    append(...items) { this.children.push(...items); }
    replaceChildren(...items) { this.children=items; }
    query(tag) { return this.children.flatMap(child => child.tag===tag ? [child,...child.query(tag)] : child.query(tag)); }
    addEventListener(type,fn) { this[type]=fn; }
  }
  const root=new Item();
  const timers=new Map();
  const ui={root,request,session:{role:"admin"},adminPage:"history", find:()=>root,
    timers,performance:{now:()=>0},setTimeout(fn,delay){timers.set(fn,delay);return fn;},
    clearTimeout(fn){timers.delete(fn);},
    document:{createElement(tag){return Object.assign(new Item(),{tag});}}};
  vm.runInNewContext(fs.readFileSync(__dirname+"/web/core-tools.js","utf8"),ui);
  return ui;
}
test("ACD-6 EVT-3 BWP-1 diagnostic snapshots expire independently and ignore untrusted fields",async()=>{
  const seen=[];
  const metadata={observedAt:"2026-12-25T18:00:00Z",truncated:false};
  let available=false;
  const ui=tools(async path=>{
    const name=path.split("/").at(-1);
    seen.push(name);
    if(name==="services")return {"queue-insights":true,"delivery-health":true,"worker-health":true};
    if(name==="queue-insights")return {...metadata,pending:1,callbacksWaiting:0,offered:0,connecting:0,active:2,wrapUp:0,
      oldestPendingSeconds:29,queuesWithWork:2,occupiedSlots:2,exclusiveAssignments:1,digitalCeiling:4,subject:"private"};
    if(name==="delivery-health"){
      if(!available)throw Error("private");
      return {...metadata,pendingIntake:1,oldestHandoffSeconds:10,eventsChecked:4,awaitingPublication:1,awaitingProjection:1};
    }
    return {...metadata,truncated:true,queued:1999,retry:0,dueNow:0,leased:0,expiredLeases:0,failed:1};
  });
  await ui.openCoreTools();
  const [queues,history,workers]=ui.root.query("section");
  const lines=(root,tag)=>root.query(tag).map(x=>x.textContent).join("\n");
  assert.match(lines(queues,"li"),/Oldest pending wait · 29 s/);
  assert.match(lines(queues,"li"),/Occupied slots · 2/);
  assert.doesNotMatch(lines(ui.root,"li")+lines(ui.root,"p"),/private/);
  assert.match(lines(history,"p"),/unavailable/);
  assert.equal(history.query("li").length,0);
  assert.match(lines(workers,"p"),/Partial counts/);
  assert.match(lines(workers,"li"),/Failed · 1/);
  assert.equal(ui.timers.size,2);
  const [expire,delay]=[...ui.timers][0];
  assert.equal(delay,30000);
  ui.timers.delete(expire);
  expire();
  assert.equal(queues.query("li").length,0);
  assert.match(lines(queues,"p"),/expired/);
  available=true;
  await history.query("button")[0].click();
  assert.match(lines(history,"li"),/Acknowledged but not projected · 1/);
  assert.deepEqual(seen,["services","queue-insights","delivery-health","worker-health","delivery-health"]);
  ui.clearCoreTools();
  assert.equal(ui.timers.size,0);
});
test("diagnostic reads ignore a delayed result after account change and refuse malformed snapshots",async()=>{
  let response={observedAt:"2026-12-25T18:00:00Z",truncated:false,queued:1,retry:0,dueNow:0,leased:0,expiredLeases:0,failed:-1};
  const ui=tools(async path=>path.endsWith("/services")?{"worker-health":true}:response);
  await ui.openCoreTools();
  assert.equal(ui.root.query("li").length,0);
  assert.ok(ui.root.query("p").some(x=>x.textContent.includes("unavailable")));
  let resolve;
  response=new Promise(done=>{resolve=done});
  const button=ui.root.query("button")[0];
  const loading=button.click();
  assert.equal(button.disabled,true);
  ui.session={role:"admin"};
  ui.clearCoreTools();
  resolve({observedAt:"2026-12-25T18:00:00Z",truncated:false,queued:1,retry:0,dueNow:0,leased:0,expiredLeases:0,failed:0});
  await loading;
  assert.equal(ui.root.children.length,0);
  assert.equal(ui.timers.size,0);
});
test("ILG-9 timeline clears on revoke and ignores a response after sign-out", async()=>{
  let result={entries:[{message:"Queued",level:"info",occurredAt:"2026-01-01T00:00:00Z"}]};
  const ui=tools(async path=> {
    if(path.endsWith("/services")) return {"interaction-log":true};
    if(result===null) throw {status:403};
    return result;
  });
  await ui.openCoreTools();
  const [id]=ui.root.query("input");
  const [form]=ui.root.query("form");
  id.value="11111111-2222-3333-4444-555555555555";
  id.input();
  const run=()=>form.submit({preventDefault(){}});
  await run();
  assert.equal(ui.root.query("li").length,1);
  result=null;
  await run();
  assert.equal(ui.root.query("li").length,0);
  let finish;
  result=new Promise(resolve=>{finish=resolve;});
  const pending=run();
  ui.session=null;
  ui.clearCoreTools();
  finish({entries:[{message:"late"}]});
  await pending;
  assert.equal(ui.root.children.length,0);
});
test("expired jobs clear the current workspace and late expiry cannot sign out a new session",async()=>{
  for (const change of [true,false]) {
    let reject;
    const jobs=new Promise((_,fail)=>{reject=fail;});
    const ui=tools(async path=>path.endsWith("/services")?{"worker-pool":true}:jobs);
    let expired=false;
    ui.welcome=()=>{expired=true; ui.session=null; ui.clearCoreTools();};
    ui.notice=()=>{};
    const loading=ui.openCoreTools();
    await new Promise(resolve=>setImmediate(resolve));
    assert.ok(ui.root.children.length);
    if(change){ui.session={role:"admin"};ui.clearCoreTools();}
    reject({status:401});
    await loading;
    assert.equal(expired,!change);
    assert.equal(ui.root.children.length,0);
  }
});
test("background jobs enable manual retry only on confirmed failed rows",async()=>{
  const seen=[];
  const ui=tools(async (path,body)=>{
    if(path.endsWith("/services"))return {"worker-pool":true};
    if(body)seen.push([path,body.revision]);
    return {jobs:["failed","done","processing"].map(state=>({state,id:state,revision:4,attempts:5}))};
  });
  await ui.openCoreTools();
  const buttons=ui.root.query("button").filter(b=>!b.disabled && b.textContent==="Retry");
  assert.equal(buttons.length,1);
  await buttons[0].click();
  assert.deepEqual(seen,[["/api/admin/jobs/failed/retry",4]]);
});
