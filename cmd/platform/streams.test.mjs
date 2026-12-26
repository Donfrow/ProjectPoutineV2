import {test} from "node:test";
import assert from "node:assert/strict";
import vm from "node:vm";
import {readFileSync} from "node:fs";

const source = readFileSync(new URL("./web/workspace-stream.js", import.meta.url), "utf8");
const app = readFileSync(new URL("./web/app.js", import.meta.url), "utf8");

function browser(role = "agent") {
  const sockets = [], requests = [], timers = new Map(), handlers = {};
  const status = {}, button = {addEventListener: (event, fn) => handlers[event] = fn};
  const listen = (event, fn) => handlers[event] = fn;
  const session = {role, tenantId:"tenant", userId:"user", workspaceStream:true, workspaceUpdates:true};
  const page = {
    session, sockets, requests, timers, handlers, status, button, refreshes:0,
    window:{addEventListener:listen},
    document:{addEventListener:listen, getElementById:id => id === "stream-status" ? status : button},
    location:{protocol:"https:", host:"portal.test"},
    setTimeout(fn, ms) { timers.set(fn, ms); return fn; },
    clearTimeout(fn) { timers.delete(fn); },
    welcome() { page.window.workspaceStream.stop(); page.session = null; },
    notice(message) { page.message = message; },
    pollAgent(force) { assert.equal(force, true); assert.equal(role, "agent"); page.refreshes++; },
    pollSupervisor() { assert.equal(role, "supervisor"); page.refreshes++; },
    async request(path, body) {
      requests.push(path);
      assert.equal(body.stream, true);
      return {...session, ticket:String(requests.length).repeat(95)};
    },
    WebSocket:class {
      constructor(url, protocols) {
        this.url = url;
        [this.protocol, this.proof] = protocols;
        sockets.push(this);
      }
      signal(revision, type = "refresh") { this.onmessage({data:JSON.stringify({revision, type})}); }
      close() { this.closed = true; }
    },
  };
  vm.runInNewContext(source, page);
  return Object.assign(page, page.window.workspaceStream);
}

test("GWY-2 scoped stream gap drops old events and reconnects with a fresh ticket", async () => {
  for (const role of ["agent", "supervisor"]) {
    const p = browser(role);
    await p.connect();
    const [socket] = p.sockets;
    assert.equal(p.requests[0], "/api/"+role+"/updates/ticket");
    assert.equal(socket.url, "wss://portal.test/api/"+role+"/updates/stream");
    assert.equal(socket.protocol, "ppv2.workspace.v1");
    assert.equal(socket.proof, "ticket."+"1".repeat(95));
    socket.signal(1);
    socket.signal(2, "heartbeat");
    assert.equal(p.refreshes, 1);
    socket.signal(4);
    assert.equal(p.refreshes, 2);
    assert.ok(socket.closed && !p.button.hidden);
    assert.match(p.status.textContent, /interrupted/);
    await p.handlers.click();
    assert.notEqual(p.sockets[1].proof, socket.proof);
    socket.signal(3);
    assert.equal(p.refreshes, 2);
    p.sockets[1].signal(1);
    assert.equal(p.refreshes, 3);
    p.document.hidden = true;
    p.handlers.visibilitychange();
    assert.ok(p.sockets[1].closed);
    assert.equal(p.timers.size, 0);
  }
});

test("GWY-2 handshake and heartbeat deadlines, access loss, account change and opt-out", async () => {
  for (const wait of [5000, 12000]) {
    const p = browser();
    await p.connect();
    if (wait === 12000) p.sockets[0].signal(1);
    const [[timeout, millis]] = p.timers;
    assert.equal(millis, wait);
    timeout();
    assert.ok(p.sockets[0].closed);
    assert.equal(p.timers.size, 1);
    p.stop();
    assert.equal(p.timers.size, 0);
  }
  for (const request of [async () => { throw {status:403}; }, async () => ({userId:"another"})]) {
    const p = browser();
    p.request = request;
    await p.connect();
    assert.equal(p.session, null);
    assert.match(p.message, /Sign in/);
    assert.equal(p.sockets.length, 0);
  }
  const p = browser();
  const first = p.connect();
  p.stop();
  await first;
  p.session.workspaceStream = false;
  await p.connect();
  assert.equal(p.requests.length, 1);
  assert.equal(p.sockets.length, 0);
});

function assignmentView() {
  const elements = {};
  const find = id => elements[id] ??= {children:[], options:[], replaceChildren(...children) { this.options = children; }};
  const noop = () => {};
  const env = { find, document:{createElement:tag=>({tag})}, Option:class {constructor(text,value){ Object.assign(this, {text,value}); }},
    appText: source => source,
    session:{role:"agent"}, agentFresh:true, busy:false, agentChat:null, agentSMS:null,
    completionAttempt:null, callLaterAttempt:null, updateCompletionControls:noop, updateCallLaterControls:noop,
    renderAgentCallback:noop };
  vm.runInNewContext(readFileSync(new URL("./web/priority.js", import.meta.url), "utf8")+
    app.slice(app.indexOf("function selectedAssignment"), app.indexOf("function renderAgent(data)"))+
    app.slice(app.indexOf("function updateAgentControls()"), app.indexOf("const dispositionChoicePlaceholder")), env);
  return env;
}

test("an Agent switches only among current assignments and can finish work after a reduction", () => {
  const env = assignmentView(), {find} = env;
  const assignments = [{work:{id:"a", subject:"Chat", state:"offered"}}, {work:{id:"b", subject:"Mail", state:"wrap_up"}, dispositions:["Done"]}];
  const snapshot = {assignmentTools:true, available:true, digitalMax:1, assignments};
  env.agentSnapshot = env.selectedAssignment(snapshot, "b");
  env.showAssignments(env.agentSnapshot);
  env.updateAgentControls();
  assert.equal(find("assignment-picker").value, "b");
  assert.equal(find("assignment-picker").disabled, false);
  assert.equal(find("assignment-next").disabled, true);
  assert.match(find("assignment-count").textContent, /1 awaiting.*Finish/);
  assert.equal(env.agentSnapshot.dispositions[0], "Done");
  assert.equal(env.agentSnapshot.tools, true);
  env.agentSnapshot.digitalMax = 3;
  env.updateAgentControls();
  assert.equal(find("assignment-next").disabled, false);
  env.agentChat = {attempt:{}};
  env.updateAgentControls();
  assert.ok(find("assignment-picker").disabled && find("assignment-next").disabled);
  assignments.pop();
  const next = env.selectedAssignment(snapshot, "b");
  env.showAssignments(next);
  assert.equal(find("assignment-picker").value, "a");
  assert.equal(next.dispositions.length, 0);
  assert.equal(next.tools, false);
});

test("CAP-1/2 shows current channel occupancy and preserves exclusive work and existing assignments", () => {
  const env = assignmentView(), {find} = env;
  const keys = ["chat","sms","email","whatsapp","customapi","synthetic"];
  const channelLimits = Object.fromEntries(keys.map(k => [k,{ready:false,max:2}]));
  const channelOccupied = Object.fromEntries(keys.map(k => [k, k === "sms" ? 2 : 0]));
  const assignments = [{work:{id:"a", subject:"SMS", state:"offered"}}, {work:{id:"b", subject:"SMS", state:"wrap_up"}}];
  const snapshot = {assignmentTools:true, available:true, digitalMax:4, channelLimits, channelOccupied, assignments};
  const next = find("assignment-next");
  const display = () => {
    env.agentSnapshot = env.selectedAssignment(snapshot, "b");
    env.showAssignments(env.agentSnapshot);
    env.updateAgentControls();
  };
  display();
  assert.equal(find("agent-capacity").hidden, false);
  assert.match(find("capacity-total").textContent, /2 of 4/);
  const labels = () => find("capacity-counts").options.map(n => n.textContent).join(" ");
  assert.match(labels(), /SMS.*2 of 2.*Paused/i);
  assert.match(find("capacity-note").textContent, /paused/i);
  assert.ok(next.disabled && !find("assignment-picker").disabled);
  channelLimits.sms = {ready:true,max:1};
  display();
  assert.match(labels(), /SMS.*2 of 1/);
  assert.ok(next.disabled && env.agentSnapshot.tools);
  channelLimits.email.ready = true;
  display();
  assert.equal(next.disabled, false);
  channelOccupied.email = "0";
  display();
  assert.ok(next.disabled);
  assert.match(find("capacity-note").textContent, /refresh/i);
  assert.equal(labels(), "");
  channelOccupied.email = 0;
  channelLimits.email.ready = false;
  channelLimits.sms.ready = false;
  snapshot.assignments = [];
  snapshot.work = assignments[0].work;
  snapshot.digitalMax = 1;
  channelOccupied.sms = 1;
  display();
  assert.equal(find("assignment-list").hidden, true);
  assert.match(find("capacity-total").textContent, /1 of 1/);
  snapshot.work = null;
  channelOccupied.sms = 0;
  const request = {dataset:{action:"next"}};
  find("work-actions").children = [request];
  display();
  assert.equal(request.disabled, false, "empty workspaces can still take voice");
  snapshot.work = {channel:"voice", state:"active"};
  display();
  assert.match(find("capacity-note").textContent, /finish/i);
  delete snapshot.channelLimits;
  delete snapshot.channelOccupied;
  display();
  assert.equal(find("agent-capacity").hidden, true);
  assert.equal(labels(), "");
});
