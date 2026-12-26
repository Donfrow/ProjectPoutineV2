"use strict";
const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

function screen(PoutineUI) {
  class Element {
    children = [];
    value = "";
    attrs = {};
    setAttribute(k,v) { this.attrs[k]=v; }
    append(node) { this.children.push(node); }
    replaceChildren() { this.children=[]; }
    query(tag) { return this.children.flatMap(child => child.tag===tag ? [child,...child.query(tag)] : child.query(tag)); }
    addEventListener(k,fn) { this[k]=fn; }
  }
  const ui={PoutineUI,root:new Element(), document:{createElement(tag){return Object.assign(new Element(),{tag});}}};
  for(const file of ["core-tools","media-library"]) vm.runInNewContext(fs.readFileSync(__dirname+"/web/"+file+".js","utf8"),ui);
  return ui;
}

test("GUI-3 translates prompt controls and keeps tenant names and slot identifiers intact",async()=>{
  const tools=require("./web/i18n/tools.json");
  const ui=screen({locale:"fr-CA",translator(scope){
    assert.equal(scope,"tools");
    return key=>{assert.ok(Object.hasOwn(tools,key),key);return tools[key];};
  }});
  const listing={assets:[{id:"one",version:3,name:"Upload",uses:[]}],slots:["callback.confirmed"],limit:3};
  const writes=[];
  await ui.mountMediaLibrary(ui.root,async(path,body)=>{
    if(body) writes.push([path,body.slot]);
    return listing;
  },()=>true);
  assert.equal(ui.root.query("h3")[0].textContent,"Upload");
  assert.ok(ui.root.query("button").some(b=>b.textContent==="Téléverser"));
  assert.equal(ui.root.query("option")[0].textContent,"Rappel confirmé");
  await ui.root.query("button").find(b=>b.textContent==="Affecter").click();
  assert.deepEqual(writes,[["/api/admin/media-library/assign","callback.confirmed"]]);
});

test("media retirement and upload controls enforce prerequisites",async()=>{
  const ui=screen();
  const listing={assets:[{id:"1",version:3,name:"A",uses:["callback.confirmed"]},
                         {id:"2",version:4,name:"B",uses:[]}],slots:["callback.confirmed"],limit:3};
  const requests=[];
  const request=async(path,body)=>{if(body) requests.push([path,JSON.stringify(body)]); return listing;};
  await ui.mountMediaLibrary(ui.root,request,()=>true);
  const buttons=label=>ui.root.query("button").filter(b=>b.textContent===label);
  assert.equal(buttons("Upload")[0].disabled,true);
  assert.deepEqual(buttons("Remove").map(b=>b.disabled),[true,false]);
  assert.equal(buttons("Assign")[0].disabled,true);
  await buttons("Remove")[1].click();
  assert.deepEqual(requests,[["/api/admin/media-library/remove",'{"id":"2","version":4}']]);
});
test("late media replies are discarded",async()=>{
  const ui=screen();
  let current=true;
  await ui.mountMediaLibrary(ui.root,async()=>{current=false; return {assets:[]};},()=>current);
  assert.equal(ui.root.query("form").length,0);
});
test("invalid sample count, codec and chunk boundaries cannot enable upload",()=>{
  const {isPromptWave}=screen();
  const audio=Buffer.alloc(60);
  audio.write("RIFF");
  audio.writeUInt32LE(52,4);
  audio.write("WAVEfmt ",8);
  audio.writeUInt32LE(18,16);
  audio.writeUInt16LE(7,20);
  audio.writeUInt16LE(1,22);
  audio.writeUInt32LE(8000,24);
  audio.writeUInt32LE(8000,28);
  audio[32]=1;
  audio[34]=8;
  audio.write("fact",38);
  audio.writeUInt32LE(4,42);
  audio.writeUInt32LE(2,46);
  audio.write("data",50);
  audio.writeUInt32LE(2,54);
  assert.equal(isPromptWave(audio),true);
  for(let offset=0;offset<58;offset++){
    audio[offset]^=0x80;
    assert.equal(isPromptWave(audio),false);
    audio[offset]^=0x80;
  }
});
