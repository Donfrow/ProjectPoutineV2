"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const {readFileSync} = require("node:fs");
const vm = require("node:vm");

const campaign={id:"first",name:"Help",tag:"support",queueId:"main",revision:4};
const snapshot={owner:true,tags:[],canCreate:true,limit:100,queues:[{id:"main",name:"Primary"}],campaigns:[campaign]};
async function fixture(info, handle, active=()=>true) {
  const add=(el,tag,text="")=>{
    const node={tag,textContent:text,children:[],value:"",
      replaceChildren(){this.children=[];},
      setAttribute(){},
      addEventListener(type,fn){this[type]=fn;},
      all(){return [this,...this.children.flatMap(c=>c.all())];}};
    el.children.push(node);
    return node;
  };
  const root=add({children:[]},"section");
  const api={toolElement:add};
  vm.runInNewContext(readFileSync(__dirname+"/web/campaigns.js","utf8"),api);
  await api.mountCampaigns(root,async (path,data)=>path==="/api/admin/campaigns"?info:handle(path,data),active);
  const fields=tag=>root.all().filter(n=>n.tag===tag);
  const button=text=>fields("button").find(n=>n.textContent===text);
  return {root,fields,button};
}

test("INT-2 campaign controls require queue and active access",async()=>{
  const unavailable=await fixture({...snapshot,queues:[],canCreate:false,campaigns:[]},assert.fail);
  assert.ok(unavailable.button("Save campaign").disabled);
  assert.ok(unavailable.button("Send test interaction").disabled);
  assert.match(unavailable.fields("p").map(n=>n.textContent).join(" "),/queue/i);
  const stale=await fixture(snapshot,assert.fail,()=>false);
  assert.equal(stale.fields("button").length,0);
});

test("INT-2 saving or removing a campaign refreshes the active controls",async()=>{
  const state={...snapshot,campaigns:[]};
  const ui=await fixture(state,async(path,data)=>{
    if(path.endsWith("/save")){
      state.campaigns=[campaign];
      return campaign;
    }
    assert.equal(path,"/api/admin/campaigns/remove");
    assert.equal(data.revision,4);
    state.campaigns=[];
    return campaign;
  });
  const [name,tag]=ui.fields("input");
  const queue=ui.fields("select")[1];
  name.value="Help";tag.value="support";queue.value="main";queue.input();
  await ui.button("Save campaign").click();
  assert.equal(ui.fields("select")[0].value,"first");
  assert.equal(ui.button("Remove campaign").disabled,false);
  await ui.button("Remove campaign").click();
  assert.equal(ui.fields("select")[0].value,"");
  assert.equal(ui.fields("input")[0].disabled,false);
  assert.equal(ui.button("Remove campaign").disabled,true);
});

test("INT-4 uncertain replies retain the pinned campaign and exact external ID",async()=>{
  const calls=[];
  const ui=await fixture(snapshot,async(path,data)=>{
    calls.push([path,JSON.stringify(data)]);
    if(calls.length===1) throw {status:503};
    return {id:"receipt",campaignRevision:4,state:"pending"};
  });
  const pick=ui.fields("select")[0];
  pick.value="first";pick.change();
  const [id,subject]=ui.fields("input").slice(-2);
  id.value="unique";id.input();
  subject.value="Test";subject.input();
  const send=ui.button("Send test interaction");
  assert.equal(send.disabled,false);
  await send.click();
  assert.match(ui.fields("p").map(n=>n.textContent).join(" "),/same external ID/);
  assert.equal(pick.disabled,true);
  await send.click();
  assert.deepEqual(calls[0],calls[1]);
  assert.equal(calls[1][0],"/api/admin/campaigns/intake");
  assert.equal(JSON.parse(calls[0][1]).revision,4);
  assert.match(ui.fields("p").map(n=>n.textContent).join(" "),/receipt/);
});
