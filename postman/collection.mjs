import { readFileSync, writeFileSync, readdirSync } from "node:fs";
import assert from "node:assert/strict";
import { buildDocument, operations, reference } from "./api/reference.mjs";

const document=buildDocument();
const routes=operations(document);
const event = (listen, source) => ({listen, script: {type: "text/javascript", exec: source.trim().split("\n")}});
const item = [], folders=[];
function folder(name) {
  folders.push({name,item:[]});
}
const collection = {
  info: {
    name: "Project Poutine V2 | Task distribution",
    description: "Run in order against a disposable tenant only. Creates a queue, membership and interaction. See postman/README.md.",
    schema: "https://schema.getpostman.com/json/collection/v2.1.0/collection.json"
  },
  event: [event("prerequest", String.raw`
const origin = pm.environment.get("baseUrl");
if (!/^https:\/\/[a-zA-Z0-9.-]+(:[0-9]+)?$/.test(origin) ||
    pm.environment.get("testTenant") !== pm.environment.get("tenant") ||
    !["tenant", "adminEmail", "adminPassword", "agentEmail", "agentPassword"].every(k => pm.environment.get(k))) {
  pm.execution.setNextRequest(null);
  console.error("Configure a disposable HTTPS environment per README.");
  pm.execution.skipRequest();
}
pm.variables.set("origin", origin);
`)],
  item:folders
};

function request(name, path, body, checks, status = 200, before = "") {
  const header = [{key: "Origin", value: "{{origin}}"}];
  const req = {method: body === null ? "GET" : "POST", url: "{{origin}}/api/" + path, header};
  if (body !== null) {
    header.push({key: "Content-Type", value: "application/json"});
    req.body = {mode: "raw", raw: typeof body === "string" ? body : JSON.stringify(body, null, 2), options: {raw: {language: "json"}}};
  }
  const events = before ? [event("prerequest", before)] : [];
  events.push(event("test", `
pm.test(pm.info.requestName, () => {
  try {
    ${Array.isArray(status) ? 'pm.expect(pm.response.code).to.be.oneOf(' + JSON.stringify(status) + ');' : 'pm.response.to.have.status(' + status + ');'}
    const data = pm.response.json();
    const vars = pm.variables;
    ${checks.trim().replaceAll("\n", "\n    ")}
  } catch (err) {
    pm.execution.setNextRequest(null);
    throw err;
  }
});`));
  const route=req.method+" /api/"+path.replace(/\{\{(?:queueId|taskId)\}\}/g,"{id}");
  const op=routes.get(route);
  assert.ok(op,"Document the runner request in OpenAPI first: "+route);
  for(const code of [status].flat()) assert.ok(op.responses[code],"Undocumented response "+code+" for "+route);
  req.description=op.summary+"\n\n"+op.description;
  const entry={name,request:req,event:events};
  item.push(entry);
  folders.at(-1).item.push(entry);
}

function login(role) {
  request("Sign in as " + role, "login", "{{loginJSON}}", `
pm.expect(data.role).to.equal("${role}");
pm.expect(data.tenantSlug).to.equal(pm.environment.get("tenant"));
${role === "agent" ? 'pm.expect(data.userId).to.equal(vars.get("agentId"));' : ''}`, 200, `
pm.variables.set("loginJSON", JSON.stringify({
  tenant: pm.environment.get("tenant"),
  email: pm.environment.get("${role}Email"),
  password: pm.environment.get("${role}Password")
}));`);
}
const logout = role => request("Sign out " + role, "logout", {}, 'pm.expect(data.status).to.equal("signed_out");');

folder("Queue setup and membership");
login("admin");
request("Find the active test agent", "admin", null, `
const agent = data.agents.find(a => a.email === pm.environment.get("agentEmail").toLowerCase());
pm.expect(agent.id).to.be.a("string");
vars.set("agentId", agent.id);
vars.set("runId", vars.replaceIn("{{$guid}}"));`);
request("Create isolated queue", "admin/queues", {name: "Routing {{runId}}"}, `
pm.expect(data.id).to.be.a("string");
vars.set("queueId", data.id);`, 201);
request("Assign agent", "admin/members", {queueId: "{{queueId}}", agentId: "{{agentId}}"}, 'pm.expect(data.status).to.equal("assigned");');
const capacity = 'if (pm.environment.get("verifyChannelLimits") !== "true") pm.execution.skipRequest();';
request("Read queue member capacity", "admin/priority/{{queueId}}", null, `
const member = data.members.find(m => m.agentId === vars.get("agentId"));
pm.expect(member.channelLimits).to.have.keys("chat", "sms", "email", "whatsapp", "customapi", "synthetic");
pm.expect(member.channelLimits.synthetic.ready).to.equal(true);
member.channelLimits.synthetic.max = 1;
vars.set("capacityJSON", JSON.stringify({revision:data.revision, requiredSkill:data.requiredSkill,
  overflowSeconds:data.overflowSeconds, member}));`, 200, capacity);
request("Limit synthetic tasks to one", "admin/priority/{{queueId}}", "{{capacityJSON}}", `
const member = data.members.find(m => m.agentId === vars.get("agentId"));
pm.expect(member.channelLimits.synthetic).to.deep.equal({ready:true, max:1});`, 200, capacity);
folder("Interaction intake and history");
request("Enqueue synthetic task", "admin/interactions", {
  queueId: "{{queueId}}", externalId: "routing-{{runId}}", subject: "Synthetic routing check"
}, `
pm.expect(data.queueId).to.equal(vars.get("queueId"));
pm.expect(data.state).to.equal(pm.response.code === 202 ? "received" : "pending");
pm.expect(data.id).to.be.a("string");
pm.expect(data.eventId).to.be.a("string");
pm.expect(Date.parse(data.receivedAt)).to.be.above(0);
vars.set("receivedAt", data.receivedAt);
vars.set("eventId", data.eventId);
vars.set("taskId", data.id);`, [201,202]);
request("Confirm durable intake and queue handoff", "admin/intake/{{taskId}}", null, `
pm.expect(data.id).to.equal(vars.get("taskId"));
pm.expect(data.eventId).to.equal(vars.get("eventId"));
if (data.state === "received") {
  const count = Number(vars.get("receiptPolls") || 0) + 1;
  pm.expect(count, "Receipt has not reached the queue").to.be.below(90);
  vars.set("receiptPolls", count);
  pm.execution.setNextRequest(pm.info.requestName);
  return;
}
pm.expect(data.state).to.equal("pending");`);
request("Verify receipt and admission in History", "admin/history", null, `
const events = data.events.filter(e => e.interactionId === vars.get("taskId"));
if (events.length < 2) {
  const count = Number(vars.get("historyPolls") || 0) + 1;
  pm.expect(count, "Receipt or admission has not reached History").to.be.below(30);
  vars.set("historyPolls", count);
  pm.execution.setNextRequest(pm.info.requestName);
  return;
}
pm.expect(events).to.have.lengthOf(2);
for (const e of events) {
  pm.expect(e).to.have.keys("eventId", "interactionId", "revision", "kind", "occurredAt");
}
const receipt = events.find(e => e.kind === "task.received");
const admission = events.find(e => e.kind === "interaction.enqueued");
pm.expect(receipt.revision).to.equal(0);
pm.expect(receipt.eventId).to.equal(vars.get("eventId"));
pm.expect(Date.parse(receipt.occurredAt)).to.equal(Date.parse(vars.get("receivedAt")));
pm.expect(admission.revision).to.equal(1);
pm.expect(admission.eventId).not.to.equal(receipt.eventId);`, 200,
  'if (pm.environment.get("verifyHistory") !== "true") pm.execution.skipRequest();');
logout("admin");
folder("Agent access checks");
login("agent");
request("Block agent access to admin data", "admin", null, "", 403);
request("Block agent access to History", "admin/history", null, "", 403);
const available = name => request(name, "agent/availability", {available: true}, `
pm.expect(data.available).to.equal(true);
pm.expect(data.presence.generation).to.be.a("string");
vars.set("generation",data.presence.generation);`);
const work = state => `
pm.expect(data.work.id).to.equal(vars.get("taskId"));
pm.expect(data.work.state).to.equal("${state}");
pm.expect(data.channelOccupied.synthetic).to.equal(1);
if (pm.environment.get("verifyChannelLimits") === "true") pm.expect(data.channelLimits.synthetic.max).to.equal(1);
pm.expect(data.work.revision).to.be.above(0);
vars.set("revision", data.work.revision);`;
const transition = (action, checks) => request(action, "agent/" + action, '{"id":"{{taskId}}","revision":{{revision}}}', checks);

folder("Availability and offer recovery");
available("Become available");
request("Renew agent presence", "agent/presence", {generation:"{{generation}}"}, `
pm.expect(data.generation).to.equal(vars.get("generation"));
pm.expect(Date.parse(data.expiresAt)).to.be.a("number").above(0);`);
request("Observe automatic offer before Next", "agent", null, `
if (!data.work) {
  const count = Number(vars.get("pollCount") || 0) + 1;
  pm.expect(count, "No automatic offer after 20 polls").to.be.below(20);
  vars.set("pollCount", count);
  pm.execution.setNextRequest(pm.info.requestName);
  return;
}
${work("offered")}`);
transition("decline", "pm.expect(data.work).to.equal(null);\npm.expect(data.available).to.equal(false);");
request("Reject stale heartbeat", "agent/presence", {generation:"{{generation}}"}, "", 409);
available("Become available after decline");
request("Next returns the re-offered task", "agent/next", {}, `
pm.expect(data.work.revision).to.be.above(Number(vars.get("revision")));
${work("offered")}`);
folder("Acceptance and completion");
transition("accept", work("active"));
transition("wrap", work("wrap_up"));
transition("complete", "pm.expect(data.work).to.equal(null);\npm.expect(data.channelOccupied.synthetic).to.equal(0);");
request("Become unavailable", "agent/availability", {available: false}, "pm.expect(data.available).to.equal(false);");
logout("agent");

for (const entry of [collection, ...item]) {
  for (const e of entry.event) new Function("pm", e.script.exec.join("\n"));
  if (!entry.request) continue;
  const {body} = entry.request;
  if (body) JSON.parse(body.raw.replace("{{revision}}", "1").replace("{{loginJSON}}", "{}").replace("{{capacityJSON}}", "{}"));
}

// API-1. Generation is explicit. Validation never rewrites stale files.
const artifacts = new Map([
  ["openapi.json",document],
  ["ProjectPoutineV2.API.postman_collection.json",reference(document)],
  ["ProjectPoutineV2.postman_collection.json",collection]
]);
for(const name of readdirSync(new URL("./",import.meta.url))) {
  if(name.endsWith(".postman_collection.json")) assert.ok(artifacts.has(name),"Register the collection in the API checks: "+name);
}
for(const [name,value] of artifacts) {
  const file=new URL(name,import.meta.url);
  const source=JSON.stringify(value,null,2)+"\n";
  if(process.argv.includes("--write")) writeFileSync(file,source);
  assert.ok(readFileSync(file,"utf8").replaceAll("\r\n","\n")===source,name+" is stale. Run node postman/collection.mjs --write");
}
console.log("Validated",routes.size,"OpenAPI and Postman operations in",document.tags.length,"groups and",item.length,"chained requests.");
