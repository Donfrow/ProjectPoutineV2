"use strict";
const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

async function tenant(role, active, installed) {
  class Item {
    children = [];
    isConnected = true;
    append(...items) { this.children.push(...items); }
    replaceChildren(...items) { this.children = items; }
    addEventListener(key, handler) { this[key] = handler; }
    setAttribute() {}
    add() {}
    focus() {}
    find(text) {
      if (this.textContent === text) return this;
      for (const item of this.children) {
        const found = item.find?.(text);
        if (found) return found;
      }
    }
  }
  const root = new Item(), actions = [];
  const ui = {pin(){},run:fn=>fn(),can:()=>role==="owner",async api(path, body) {
    if (!body) return {operatorServices:installed, catalogue:[], channels:[], tenants:[{
      name:"Example",slug:"example",id:"tenant",active,archived:false
    }]};
    assert.equal(path,"/api/console/tenants/tenant/services");
    actions.push(JSON.parse(JSON.stringify(body)));
    if (body.action === "retry") throw Error("Outcome unknown");
    return {waiting:0,failed:1,jobs:[{id:"job",attempts:5,revision:11,reason:"unconfirmed"}],
      admins:[{id:"admin",allowed:false,active:true},{id:"inactive",allowed:true,active:false}]};
  }};
  const context={document:{createElement:()=>new Item()},Option:class{},URL};
  vm.runInNewContext(fs.readFileSync(__dirname+"/web/consoletenants.js","utf8"),context);
  await context.renderTenants(root,ui,"tenant");
  return {root,actions};
}

test("service actions require an active tenant, explicit installation and the owner role",async()=>{
  for (const args of [["auditor",true,true],["owner",false,true],["owner",true,false]]) {
    const {root}=await tenant(...args);
    assert.equal(root.find("Check services"),undefined);
  }
});

test("owner retries use the inspected revision and uncertain outcomes clear controls",async()=>{
  const {root,actions}=await tenant("owner",true,true);
  assert.equal(root.find("Retry job"),undefined);
  await root.find("Check services").click();
  await root.find("Grant access").click();
  await root.find("Revoke access").click();
  await assert.rejects(root.find("Retry job").click(), /Outcome unknown/);
  assert.equal(root.find("Retry job"),undefined);
  assert.equal(root.find("Check services").disabled,false);
  assert.deepEqual(actions,[{action:"inspect"},{action:"grant",target:"admin"},
    {action:"revoke",target:"inactive"},{action:"retry",target:"job",expected:11}]);
});
