import assert from "node:assert/strict";
import fs from "node:fs";
import test from "node:test";
import vm from "node:vm";

const app = fs.readFileSync(new URL("./web/app.js", import.meta.url), "utf8");
const controls = fs.readFileSync(new URL("./web/recording.js", import.meta.url), "utf8");
const grants = app.slice(app.indexOf("function setPlaybackGrants("), app.indexOf("function duration("));

class Element {
  children = [];
  append(...nodes) { this.children.push(...nodes); }
  replaceChildren(...nodes) { this.children = nodes; }
  after(panel) { this.panel = panel; }
  setAttribute() {}
  querySelector() { return this.submit; }
}

function workspace(role = "admin") {
  const nodes = new Map();
  function find(id) {
    if (!nodes.has(id)) nodes.set(id, new Element());
    return nodes.get(id);
  }
  const form = find("admin-voicemail-grants");
  form.elements = { reviewerId: {value:""}, queueId: {value:"queue"} };
  form.submit = {};
  const ctx = vm.createContext({
    appText: source => source,
    window: {addEventListener() {}}, document: {createElement: () => new Element()},
    busy: false, operatorMode: false, find, session: {role}, agentSnapshot: null,
    voicemailGrants: null, recordingGrants: null, playbackRead: 0, RequestError: Error,
    operations: {people: [{id:"active", role:"quality", displayName:"Reviewer"}]},
    setTimeout() {}, clearTimeout() {},
    fillSelect(select, choices) {
      select.choices = choices;
      if (!choices.some(c => c.id === select.value)) select.value = "";
    },
    notice(message) { ctx.message = message; },
    async operation(action) { await action(); ctx.updateVoicemailGrantControls(); }
  });
  vm.runInContext(grants + "\n" + controls, ctx);
  const recording = form.panel.children[2].children[0];
  const select = (reviewer, snapshot) => {
    ctx.setPlaybackGrants(snapshot);
    form.elements.reviewerId.value = reviewer;
    ctx.updateVoicemailGrantControls();
  };
  return {ctx, form, recording, select, agent:find("work-actions").panel};
}

const pair = reviewerId => ({ reviewerId, queueId:"queue" });

test("Playback controls keep the two permissions independent and confirm the saved state", async () => {
  const {ctx, form, recording, select} = workspace();
  assert.equal(recording.disabled, true);
  select("active", {grants:[pair("active")]});
  assert.equal(form.submit.textContent, "Revoke access");
  assert.equal(recording.disabled, true);
  select("active", {grants:[pair("active")], recordingGrants:[]});
  assert.equal(recording.disabled, false);
  assert.equal(recording.textContent, "Grant call playback");
  const calls = [];
  ctx.request = async (path, body) => {
    calls.push([path,body]);
    if (!body) return {grants:[pair("active")], recordingGrants:[pair("active")]};
  };
  await recording.onclick();
  assert.equal(calls[0][0], "/api/admin/recording-grants");
  assert.deepEqual({...calls[0][1]}, {Reviewer:"active",Queue:"queue",Allow:true});
  assert.equal(calls[1][0], "/api/admin/voicemail/quality-queues");
  assert.equal(recording.textContent, "Revoke call playback");
  assert.match(ctx.message, /granted/);
  assert.equal(form.submit.textContent, "Revoke access");
});

test("Unavailable reviewers can lose existing grants and cannot gain new ones", async () => {
  const {ctx, form, recording, select} = workspace();
  select("inactive", {grants:[], recordingGrants:[pair("inactive")]});
  assert.match(form.elements.reviewerId.choices.at(-1).label, /Unavailable reviewer/);
  assert.equal(form.submit.disabled, true);
  assert.equal(recording.disabled, false);
  assert.equal(recording.textContent, "Revoke call playback");
  let sent = 0;
  ctx.request = async () => { sent++; };
  await ctx.changePlaybackAccess(false, true);
  assert.equal(sent, 0);
  select("inactive", {grants:[pair("inactive")], recordingGrants:[]});
  assert.equal(recording.disabled, true);
  assert.equal(form.submit.disabled, false);
  assert.equal(form.submit.textContent, "Revoke access");
  ctx.session = {role:"agent"};
  ctx.updateVoicemailGrantControls();
  assert.equal(form.submit.disabled, true);
  assert.equal(recording.disabled, true);
});

test("Admin follows grant pages through a split pair and ignores stale or repeated continuations", async () => {
  const {ctx, form, recording} = workspace();
  const id = n => "00000000-0000-0000-0000-" + String(n).padStart(12,"0");
  const queueId = id(1), reviewerId = id(2000);
  const grants = Array.from({length:2000}, (_, i) => ({reviewerId:id(i+1), queueId}));
  const first = {grants, recordingGrants:[], nextCursor:[reviewerId,queueId,0].join(".")};
  const last = {grants:[], recordingGrants:[{reviewerId,queueId}]};
  const calls = [];
  ctx.request = async url => { calls.push(url); return calls.length === 1 ? first : last; };
  const loaded = await ctx.loadPlaybackGrants(ctx.session, 0);
  assert.equal(calls[1], "/api/admin/voicemail/quality-queues?cursor=" + first.nextCursor);
  assert.equal(loaded.grants.length, 2000);
  assert.equal(loaded.recordingGrants.length, 1);
  ctx.setPlaybackGrants(loaded);
  form.elements.reviewerId.value = reviewerId;
  form.elements.queueId.value = queueId;
  ctx.updateVoicemailGrantControls();
  assert.equal(recording.disabled, false);
  assert.equal(recording.textContent, "Revoke call playback");
  ctx.request = async () => first;
  await assert.rejects(ctx.loadPlaybackGrants(ctx.session, 0));
  ctx.request = async () => ({...first,nextCursor:"bad"});
  await assert.rejects(ctx.loadPlaybackGrants(ctx.session, 0));
  ctx.request = async url => {
    if (!url.includes("?cursor=")) return first;
    ctx.playbackRead++;
    return last;
  };
  assert.equal(await ctx.loadPlaybackGrants(ctx.session, 0), null);
});

test("Recording controls distinguish a pending pause, a confirmed pause and a final segment", async () => {
  const {ctx, agent} = workspace("agent");
  const work = {channel:"voice", state:"active", id:"call"};
  const show = async (State, Transferring = false) => {
    ctx.request = async () => ({ Mode:"paused", Revision:2, State, Transferring });
    ctx.window.renderRecordingControls(work);
    await new Promise(resolve => setImmediate(resolve));
    return agent.children[2].children.map(b => b.textContent);
  };
  assert.deepEqual(await show("recording"), ["Withdraw consent"]);
  assert.match(agent.children[1].textContent, /Waiting for switch confirmation/);
  assert.deepEqual(await show("paused"), ["Resume recording", "Withdraw consent"]);
  assert.match(agent.children[1].textContent, /Pause confirmed/);
  assert.deepEqual(await show("paused", true), ["Withdraw consent"]);
  assert.match(agent.children[1].textContent, /Transfer pending/);
  assert.deepEqual(await show("final"), ["Withdraw consent"]);
  assert.match(agent.children[1].textContent, /segment was saved/);
  ctx.window.renderRecordingControls(null);
  assert.equal(agent.hidden, true);
});
