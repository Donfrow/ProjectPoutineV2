"use strict";
const {test}=require("node:test");
const assert=require("node:assert/strict");
const fs=require("node:fs");
const vm=require("node:vm");

class Element {
  children=[];attributes={};disabled=false;
  append(item){this.children.push(item);return item}
  add(item){this.append(item)}
  replaceChildren(){this.children=[]}
  createTHead(){return this.append(new Element())}
  createTBody(){return this.append(new Element())}
  insertRow(){return this.append(new Element())}
  insertCell(){return this.append(new Element())}
  setAttribute(key,value){this.attributes[key]=value}
  focus(){}
  find(predicate){
    if(predicate(this))return this;
    for(const item of this.children){
      const found=item.find(predicate);
      if(found)return found;
    }
  }
}

async function editor(kind,flags){
  const root=new Element();
  const context={document:{createElement:()=>new Element()},Option:class extends Element{},window:{confirm:()=>true}};
  vm.runInNewContext(fs.readFileSync(__dirname+"/web/consoletelecom.js","utf8"),context);
  const tenant={id:"tenant",name:"Example",slug:"example",active:true};
  const item={id:"entry",name:"Desk",kind,settings:{},revision:"1",...flags};
  const actions=[];
  let pending;
  const ui={
    run:fn=>pending=fn(),notice(){},can:key=>key==="telephony",
    async api(path,body){
      if(path==="/api/console/tenants")return {tenants:[tenant]};
      if(!body)return {active:true,items:[{...item},{...item,id:"available",name:"Other",routeBlocked:false}]};
      actions.push([path,body.id]);
      if(item.routeBlocked&&body.id===item.id)throw Object.assign(Error("Route changed"),{status:409});
      return {};
    }
  };
  await context.renderTelecom(root,ui,kind==="smsnumber"?"messaging":"telephony",tenant.id,kind);
  return {root,item,actions,wait:()=>pending,
    edit:name=>root.find(node=>node.attributes["aria-label"]==="Edit "+name),
    remove:()=>root.find(node=>node.textContent==="Delete")};
}

test("a pinned inbound source or destination cannot open the editor, unrelated records remain removable",async()=>{
  for(const kind of ["did","smsnumber","extension"]){
    const v=await editor(kind,{routeBlocked:true});
    const button=v.edit("Desk");
    assert.equal(button.disabled,true);
    const note=v.root.find(node=>node.id===button.attributes["aria-describedby"]);
    assert.match(note.textContent,/reassign or remove its inbound route in Tenant Admin/);
    button.onclick();
    assert.equal(v.remove(),undefined);
    assert.equal(v.edit("Other").disabled,false);
    v.edit("Other").onclick();
    v.remove().onclick();
    await v.wait();
    assert.deepEqual(v.actions,[["/api/console/telecom/tenant/delete","available"]]);
  }
});

test("unverifiable routing explains how to recover",async()=>{
  const v=await editor("extension",{routeBlocked:true,routeUnverified:true});
  assert.equal(v.edit("Desk").disabled,true);
  assert.match(v.root.find(node=>node.id==="route-block-entry").textContent,/Cannot verify inbound routes/);
});

test("a newly assigned inbound route removes stale delete controls after a conflict",async()=>{
  const v=await editor("extension",{});
  v.edit("Desk").onclick();
  const remove=v.remove();
  v.item.routeBlocked=true;
  remove.onclick();
  await assert.rejects(v.wait(),/Route changed/);
  assert.equal(v.remove(),undefined);
  assert.equal(v.edit("Desk").disabled,true);
  remove.onclick();
  await v.wait();
  assert.equal(v.actions.length,1);
});
