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
  const ui={root,request,session:{role:"admin"},adminPage:"history", find:()=>root,
    document:{createElement(tag){return Object.assign(new Item(),{tag});}}};
  vm.runInNewContext(fs.readFileSync(__dirname+"/web/core-tools.js","utf8"),ui);
  return ui;
}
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
