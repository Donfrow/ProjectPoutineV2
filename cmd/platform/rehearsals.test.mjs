import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {runInNewContext} from "node:vm";
import {createHash,webcrypto} from "node:crypto";
import test from "node:test";

const source = readFileSync(new URL("web/rehearsals.js", import.meta.url),"utf8");
class Element {
  constructor(tag, text="") { this.tag=tag; this.textContent=text; this.children=[]; this.handlers={}; }
  setAttribute(key,val) { this[key]=val; }
  replaceChildren() { this.children=[]; }
  addEventListener(type,cb) { this.handlers[type]=cb; }
  trigger(type="click") { return this.handlers[type](); }
  get all() { return this.children.flatMap(c => [c,...c.all]); }
  named(text) {
    const node=this.all.find(n => n.textContent===text);
    assert.ok(node,"Missing "+text);
    return node;
  }
  select(label,v) {
    const input=this.named(label).children[0];
    input.value=v;
    input.trigger("change");
  }
}

const flow={name:"Call",workflowId:"flow",revision:1};
const cue=Buffer.from("synthetic fixture");
const hash=createHash("sha256").update(cue).digest("hex");
const preview={workflowId:"flow",expectedActive:1,scheduleVersion:3,promptVersion:7,
  requestId:"request",decision:{local:"01:15",open:true,reason:"weekly"},trace:[],
  status:"prompt_review",nodeId:"audio",sequence:1,promptDigest:hash,promptId:"cue"};

async function setup(call,info={workflows:[flow],saved:[]},current=()=>true) {
  const root=new Element("section"),downloads=[];
  const scope={URL,Blob,crypto:webcrypto,atob,setTimeout:fn=>fn(),
    document:{createElement:()=>({click() {downloads.push(this.download);}})},
    toolElement:(parent,tag,text)=>{const node=new Element(tag,text);parent.children.push(node);return node;}};
  runInNewContext(source,scope);
  await scope.mountRehearsals(root,async (path,body)=>{
    if(path==="/api/admin/rehearsals") return info;
    if(path==="/api/admin/schedules") return {schedules:[{id:"calendar",name:"Hours",version:3}]};
    if(path==="/api/admin/media-library") return {assets:[{id:"cue",name:"Cue",version:7}]};
    return call(path,body);
  },current);
  return {root,downloads};
}

test("missing eligible workflow prevents launch, while existing rehearsals remain available",async()=>{
  const {root}=await setup(async()=>preview,{workflows:[],saved:[{...flow,requestId:"request"}]});
  assert.equal(root.all.some(node=>node.textContent==="Start rehearsal"),false);
  await root.named("Open Call · revision 1 · request").trigger();
  assert.equal(root.named("Mark cue reviewed").disabled,true);
});

test("retries preserve the original request and selected versions, cue review checks saved bytes",async()=>{
  const calls=[];
  const {root,downloads}=await setup(async(path,body)=>{
    calls.push({path,body});
    if(calls.length===1) throw {status:503};
    if(path.endsWith("/prompt"))return {audio:cue.toString("base64"),sha256:hash};
    if(path.endsWith("/advance"))return {...preview,status:"menu_choice",choices:["chosen","invalid","no_input"]};
    return preview;
  });
  const start=root.named("Start rehearsal");
  assert.equal(start.disabled,true);
  root.select("Published voice workflow","flow");
  root.select("Rehearsal schedule","calendar");
  root.select("Rehearsal prompt","cue");
  const at=root.named("Test instant with UTC offset").children[0];
  at.value="2026-11-01T05:15:00";
  at.trigger("input");
  assert.equal(start.disabled,true);
  at.value+="Z";
  at.trigger("input");
  assert.equal(start.disabled,false);
  await start.trigger();
  await root.named("Retry").trigger();
  assert.deepEqual(calls[0],calls[1]);
  assert.equal(calls[0].body.scheduleVersion,3);
  assert.equal(calls[0].body.promptVersion,7);
  assert.equal(calls[0].body.expectedActive,1);
  const review=root.named("Mark cue reviewed");
  assert.equal(review.disabled,true);
  await review.trigger();
  assert.equal(calls.length,2);
  await root.named("Download saved WAV").trigger();
  assert.deepEqual(downloads,["cue.wav"]);
  assert.equal(review.disabled,false);
  await review.trigger();
  assert.deepEqual({...calls.at(-1).body},{nodeId:"audio",sequence:1,outcome:"reviewed",promptDigest:hash});
  root.named("Digit 1");
  assert.equal(root.all.some(node=>node.textContent==="Digit 2"),false);
});

test("mismatched saved prompt and stale session replies never trigger a download",async()=>{
  for(const stale of [false,true]){
    let active=true;
    const {root,downloads}=await setup(async(path)=>{
      if(path.endsWith("/prompt")){
        if(stale)active=false;
        return {audio:cue.toString("base64"),sha256:stale?hash:"mismatch"};
      }
      return preview;
    },{workflows:[],saved:[{...flow,requestId:"request"}]},()=>active);
    await root.named("Open Call · revision 1 · request").trigger();
    await root.named("Download saved WAV").trigger();
    assert.deepEqual(downloads,[]);
  }
});
