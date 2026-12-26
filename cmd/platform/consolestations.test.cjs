"use strict";
const {test}=require("node:test");
const assert=require("node:assert/strict");
const vm=require("node:vm");
const fs=require("node:fs");

const source=fs.readFileSync(__dirname+"/web/consolestations.js","utf8");
const tenant={id:"account-1",slug:"acme",name:"Acme"};
const path="/api/console/tenants/account-1/stations";
const at=ms=>new Date(Date.UTC(2030,1,1)+ms).toISOString();
const item={
 displayName:"Alex <operator>",email:"alex@example.invalid",stationId:"alice-station",
 extension:"102",realm:"acme.example.invalid",registration:"registered",
 observedAt:at(-1000),registrationExpiresAt:at(14000),canRelease:true,
 leaseGeneration:"first",leaseExpiresAt:at(30000)
};
const page=(items=[item],next="")=>({items,asOf:at(0),next});

class Node {
 constructor(tag){this.tag=tag}
 children=[];dataset={};attrs={};isConnected=true;value="";
 append(...children){this.children.push(...children)}
 replaceChildren(...children){this.children=children}
 setAttribute(k,v){this.attrs[k]=v}
 find(text){return this.match(node=>node.textContent===text)}
 match(predicate){
  if(predicate(this))return this;
  for(const child of this.children){
   const hit=child.match(predicate);
   if(hit)return hit;
  }
 }
}
function consoleView(api=async()=>page(),role="telephony"){
 let now=0,dispose,tick;
 const root=new Node("main");
 const requests=[],notices=[],confirmations=[];
 const context={document:{createElement:t=>new Node(t)},window:{confirm:text=>{confirmations.push(text);return true}},
  setInterval:fn=>(tick=fn),clearInterval:()=>{tick=null},URLSearchParams,
  Date:class extends Date{static now(){return now}}};
 vm.runInNewContext(source,context);
 const ui={run:fn=>fn(),can:key=>role==="owner"||role===key,notice:(...args)=>notices.push(args),
  monitorHealth:fn=>{dispose=fn},api:(url,body)=>{
   requests.push(body?[url,JSON.parse(JSON.stringify(body))]:[url]);
   return api(url,body);
  }};
 return {requests,notices,confirmations,root,window:context.window,
  load:(t=tenant)=>context.renderStations(root,ui,t),dispose:()=>dispose(),
  advance:ms=>{now+=ms;tick?.()},timer:()=>!!tick};
}

test("stations require telephony access and a pinned tenant",async ()=>{
 for(const role of ["auditor","tenants"]){
  const v=consoleView(undefined,role);
  await v.load();
  assert.equal(v.requests.length,0);
  assert.equal(v.root.find("Release lease"),undefined);
 }
 const v=consoleView();
 await v.load(null);
 assert.ok(v.root.find("Choose tenant"));
 assert.equal(v.requests.length,0);
});

test("SIP evidence goes stale independently of browser control and assignment",async ()=>{
 const v=consoleView(async()=>page([item,
  {extension:"108",registration:"unregistered",observedAt:at(-2500),registrationExpiresAt:at(12500)},
  {stationId:"desk",displayName:"No device",registration:"unknown"}]));
 await v.load();
 const {root}=v;
 const table=root.match(node=>node.tag==="table");
 for(const text of ["Registered","Unregistered","Unknown","No verified assignment","No logical station",
     item.displayName,item.email,item.stationId,item.extension,item.realm,"No linked extension"]){
  assert.ok(table.find(text),text);
 }
 assert.equal(root.find("Release lease").disabled,true);
 chooseReason(root);
 v.advance(15000);
 assert.equal(table.find("Registered"),undefined);
 assert.equal(table.find("Unregistered"),undefined);
 assert.ok(root.find("Unknown · evidence expired"));
 assert.ok(root.find(item.email));
 assert.equal(root.find("Release lease").disabled,false);
 v.dispose();
 assert.equal(v.timer(),false);
 assert.equal(root.children.length,0);
});

function chooseReason(root,reason="stuck"){
 const select=root.match(node=>node.tag==="select"&&node.attrs["aria-label"]?.startsWith("Reason for releasing"));
 select.value=reason;select.onchange();
 return select;
}

test("release needs a current, safe lease, a fixed reason and confirmation",async ()=>{
 for(const canRelease of [true,false]){
  const v=consoleView(async()=>page([{...item,canRelease}]));
  await v.load();
  const release=v.root.find("Release lease");
  chooseReason(v.root,"other");
  assert.equal(release.disabled,true);
  await release.onclick();
  const select=chooseReason(v.root);
  assert.equal(release.disabled,!canRelease);
  v.advance(30000);
  assert.equal(release.disabled,true);
  assert.equal(select.disabled,true);
  await release.onclick();
  assert.equal(v.requests.length,1);
  assert.equal(v.confirmations.length,0);
 }
 const v=consoleView(async()=>page(),"owner");
 await v.load();
 const b=v.root.find("Release lease");
 chooseReason(v.root,"security");
 const confirm=v.window.confirm;
 v.window.confirm=()=>false;
 await b.onclick();
 assert.equal(v.requests.length,1);
 v.window.confirm=confirm;
 await b.onclick();
 assert.match(v.confirmations[0],/Acme \(acme\)/);
 assert.match(v.confirmations[0],/alice-station/);
 assert.deepEqual(v.requests,[[path],[path+"/alice-station/release",{generation:"first",reason:"security"}],[path]]);
 assert.deepEqual(v.notices,[["Browser lease released.",false]]);
 await b.onclick();
 assert.equal(v.requests.length,3);
});

test("release conflicts refresh the current generation without retrying",async ()=>{
 let changed=false;
 const v=consoleView(async(url,body)=>{
  if(body){changed=true;throw Object.assign(Error("Lease changed"),{status:409})}
  return page(changed?[{...item,canRelease:false,leaseGeneration:"next"}]:[item]);
 });
 await v.load();
 chooseReason(v.root);
 await v.root.find("Release lease").onclick();
 assert.deepEqual(v.notices,[["Lease changed",true]]);
 assert.equal(v.requests.length,3);
 assert.equal(chooseReason(v.root).disabled,true);
});

test("paging preserves the applied query and a fresh search resets it",async ()=>{
 const v=consoleView(async url=>page([item],url.includes("after=")?"":"cursor"));
 await v.load();
 const search=v.root.find("Find a station").children[0];
 const state=v.root.find("SIP registration").children[0];
 const form=v.root.match(node=>node.tag==="form");
 search.value="  22+00 ";
 state.value="registered";
 await form.onsubmit({preventDefault(){}});
 const url=path+"?q=22%2B00&registration=registered";
 assert.deepEqual(v.requests.at(-1),[url]);
 search.value="new";
 await v.root.find("Next").onclick();
 assert.deepEqual(v.requests.at(-1),[url+"&after=cursor"]);
 assert.equal(v.root.find("Next").disabled,true);
 await v.root.find("Previous").onclick();
 assert.deepEqual(v.requests.at(-1),[url]);
 await form.onsubmit({preventDefault(){}});
 assert.deepEqual(v.requests.at(-1),[path+"?q=new&registration=registered"]);
 assert.equal(v.root.find("Previous").disabled,true);
});

test("a late previous tenant response cannot repopulate the roster or start a timer",async ()=>{
 let resolve;
 const v=consoleView(()=>new Promise(r=>{resolve=r}));
 const first=v.load();
 v.dispose();
 resolve(page());
 await first;
 assert.equal(v.root.children.length,0);
 assert.equal(v.timer(),false);
});
