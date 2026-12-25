import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {runInNewContext} from "node:vm";
import test from "node:test";

const source = readFileSync(new URL("web/schedules.js", import.meta.url), "utf8");

class Element {
  constructor(tag, text = "") {
    this.tag = tag;
    this.textContent = text;
    this.children = [];
    this.events = {};
  }
  append(child) { this.children.push(child); }
  replaceChildren() { this.children = []; }
  setAttribute(key, value) { this[key] = value; }
  addEventListener(name, fn) { this.events[name] = fn; }
  trigger(name) { return this.events[name](); }
  get descendants() { return this.children.flatMap(child => [child,...child.descendants]); }
  node(tag) { return this.descendants.find(el => el.tag === tag); }
  named(text) {
    const node = this.descendants.find(el => el.textContent === text);
    assert.ok(node, "missing " + text);
    return node;
  }
}

function scheduleUI() {
  const ui = {
    Intl: {supportedValuesOf: () => ["America/Toronto"]},
    toolElement: (root, tag, text) => {
      const child = new Element(tag,text);
      root.append(child);
      return child;
    }
  };
  runInNewContext(source, ui);
  return ui;
}

const existing = {id:"hours",version:1,name:"Sales",zone:"UTC",weekly:[],exceptions:[],uses:["workflow"]};

test("SCH-17 requires a name, complete times and a valid override before submit", async () => {
  const root = new Element("section");
  await scheduleUI().mountSchedules(root,async () => ({schedules:[],limit:64}),()=>true);
  const check = () => root.node("fieldset").trigger("input");
  const save = root.named("Save schedule");
  assert.equal(save.disabled,true);
  root.named("Name").node("input").value = "Hours";
  check();
  assert.equal(save.disabled,false);
  root.named("Add weekly window").trigger("click");
  root.named("Open").node("input").value = "";
  check();
  assert.equal(save.disabled,true);
  root.named("Open").node("input").value = "10:00";
  root.named("Expiring override").node("select").value = "open";
  check();
  assert.equal(save.disabled,true);
  root.named("Start with UTC offset").node("input").value = "2027-01-01T10:00:00Z";
  root.named("Expiry with UTC offset").node("input").value = "2027-01-01T10:00:00Z";
  root.named("Override reason").node("input").value = "Extra coverage";
  check();
  assert.equal(save.disabled,true);
  root.named("Expiry with UTC offset").node("input").value = "2027-01-01T10:30:00Z";
  check();
  assert.equal(save.disabled,false);
});

test("REF-5 keeps referenced schedules editable, blocks delete and fences uncertain changes",async () => {
  const root = new Element("section");
  const calls = [];
  await scheduleUI().mountSchedules(root,async (path, body) => {
    if (!body) return {schedules:[existing],limit:64};
    calls.push({path,body});
    throw {status:409,message:"The schedule changed."};
  },()=>true);
  const choice = root.named("Schedule").node("select");
  choice.value = existing.id;
  choice.trigger("change");
  assert.equal(root.named("Delete schedule").disabled,true);
  await root.named("Delete schedule").trigger("click");
  assert.equal(calls.length,0);
  const save = root.named("Save schedule");
  assert.equal(save.disabled,false);
  await save.trigger("click");
  assert.equal(calls[0].path,"/api/admin/schedules");
  assert.equal(calls[0].body.version,1);
  assert.equal(calls[0].body.id,"hours");
  assert.equal(root.node("fieldset").disabled,true);
  assert.match(root.node("p").textContent,/Reload schedules/);
  await save.trigger("click");
  assert.equal(calls.length,1);
});

test("SCH-15 discards late preview replies after a workspace switch",async () => {
  const root = new Element("section");
  let current = true, reply;
  await scheduleUI().mountSchedules(root,async (_,body) => {
    if (!body) return {schedules:[],limit:64};
    return new Promise(resolve => { reply=resolve; });
  },()=>current);
  root.named("Name").node("input").value = "Coverage";
  root.node("fieldset").trigger("input");
  const preview = root.named("Preview").trigger("click");
  current = false;
  reply({open:true,reason:"weekly",local:"old tenant"});
  await preview;
  assert.doesNotMatch(root.node("p").textContent,/old tenant/);
});
