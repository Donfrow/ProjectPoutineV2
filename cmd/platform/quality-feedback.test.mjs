import { test } from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import vm from "node:vm";

const script = fs.readFileSync(new URL("./web/quality-feedback.js", import.meta.url), "utf8");
const app = fs.readFileSync(new URL("./web/app.js", import.meta.url), "utf8");
class Node {
  value = "";
  children = [];
  events = {};
  constructor(tag) { this.tag = tag; }
  append(...items) { this.children.push(...items); }
  replaceChildren(...items) { this.children = items; }
  addEventListener(event, action) { this.events[event] = action; }
  setAttribute(key, value) { this[key] = value; }
  checkValidity() { return true; }
  querySelectorAll(tags) {
    return this.children.flatMap(child => [
      ...(tags.split(",").includes(child.tag) ? [child] : []), ...child.querySelectorAll(tags)
    ]);
  }
}

const view = {
  revision: 3, interactionId: "item", actions: ["dispute"], noteLimit: 80,
  form: { number: 2, questions: [{id:"tone", text:"Polite?"}] },
  history: [{ action: "share", at: "2026-01-01" }],
  evaluation: { score: 100, earned: 5, possible: 5, answers: { tone: true } }
};
const fixture = role => {
  const root = new Node("section");
  const window = new Node("window");
  const document = new Node("document");
  document.createElement = tag => new Node(tag);
  const calls = [];
  const ctx = {
    window, document, find: () => root, historyTime: { format: () => "Date" },
    session: { role }, quality: { evidence: { interactionId: "item" } },
    clearTimeout() {}, setTimeout(fn) { ctx.monitor = fn; },
    clearQualityEvidence() { ctx.revoked = true; window.qualityFeedback.clear(); },
    gradeQuestion: q => new Node(q.id),
    request: async (url, body) => {
      calls.push({ url, body });
      if (url === "/api/agent/quality") return { items: [{ interactionId: "item", status: "share" }] };
      return view;
    }
  };
  vm.runInNewContext(script, ctx);
  const button = text => root.querySelectorAll("button").find(el => el.textContent === text);
  return { root, calls, ctx, panel: window.qualityFeedback, button };
};

test("My Quality uses the own review path, bounds the note and rejects stale controls", async () => {
  const { panel, root, calls, button } = fixture("agent");
  await panel.agent();
  await button("Date · Shared with agent · item").events.click();
  assert.equal(calls[1].url, "/api/agent/quality/item");
  const [form] = root.querySelectorAll("form");
  const [text] = root.querySelectorAll("textarea");
  assert.equal(text.maxLength, 80);
  const send = button("Dispute evaluation");
  assert.equal(send.disabled, true);
  text.value = "   ";
  form.events.input();
  assert.equal(send.disabled, true);
  text.value = " Why? ";
  form.events.input();
  assert.equal(send.disabled, false);
  await form.events.submit({ preventDefault() {} });
  assert.equal(calls[2].url, calls[1].url);
  assert.deepEqual({...calls[2].body}, { action:"dispute", expectedRevision:3, note:"Why?" });
  panel.clear();
  await form.events.submit({ preventDefault() {} });
  assert.equal(calls.length, 3);
  assert.equal(root.hidden, true);
  assert.equal(root.children.length, 0);
});

test("a late transcript or rubric never restores evidence after hiding the tab or replacing the session", async () => {
  const code = app.slice(app.indexOf("function clearQualityEvidence()"), app.indexOf("function showQualityPage(")) +
    app.slice(app.indexOf("async function openQualityEvidence("), app.indexOf("function selectQualityRubric()"));
  for (const step of ["hide", "reshow", "session", "rubric"]) {
    const fields = {"quality-evidence-form": { elements: { interactionId: {value:"id"} } }};
    const find = key => fields[key] ??= new Node("div");
    const data = {interactionId:"id", messages:[{text:"private"}], evaluation:{scorecardId:"card",version:1}};
    let resolve, calls = 0;
    const page = {
      appText: source => source,
      session:{role:"quality"}, quality:{page:"reviews"}, window:{}, document:{hidden:false},
      find, evidencePath:()=>"/chat", scorecardVersionPath:()=>"/rubric",
      request(path) {
        calls++;
        if (step === "rubric" && path === "/chat") return data;
        return new Promise(done => { resolve = done; });
      },
    };
    vm.runInNewContext(code, page);
    const opening = page.openQualityEvidence("id");
    await new Promise(done => setImmediate(done));
    if (step === "session") page.session = {role:"quality"};
    else if (step === "hide") page.document.hidden = true;
    else page.clearQualityEvidence();
    resolve(step === "rubric" ? {} : data);
    await opening;
    assert.equal(calls, step === "rubric" ? 2 : 1);
    assert.equal(page.quality.evidence, null);
    assert.equal(find("quality-evidence").hidden, true);
    assert.equal(find("quality-messages").children.length, 0);
  }
});

test("Quality uses only permitted actions, drops revoked data and ignores late responses", async () => {
  const { panel, root, ctx, button } = fixture("quality");
  ctx.request = async url => {
    assert.equal(url, "/api/quality/evidence/item/feedback");
    return { ...view, actions: ["calibrate"], revision:1, evaluation:null, history:[] };
  };
  await panel.review("item");
  assert.ok(button("Submit independent score"));
  assert.equal(button("Share with agent"), undefined);
  assert.equal(root.querySelectorAll("strong").length, 0);
  ctx.request = async () => { throw { status:404 }; };
  await ctx.monitor();
  assert.equal(ctx.revoked, true);
  assert.equal(root.hidden, true);
  let resolve;
  ctx.request = () => new Promise(done => { resolve = done; });
  const pending = panel.review("item");
  panel.clear();
  resolve(view);
  await pending;
  assert.equal(root.children.length, 0);
});
