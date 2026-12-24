import { readFileSync, writeFileSync } from "node:fs";
import assert from "node:assert/strict";

const file = new URL("./ProjectPoutineV2.postman_collection.json", import.meta.url);
const event = (listen, source) => ({listen, script: {type: "text/javascript", exec: source.trim().split("\n")}});
const item = [];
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
  item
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
    pm.response.to.have.status(${status});
    const data = pm.response.json();
    const vars = pm.variables;
    ${checks.trim().replaceAll("\n", "\n    ")}
  } catch (err) {
    pm.execution.setNextRequest(null);
    throw err;
  }
});`));
  item.push({name, request: req, event: events});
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
request("Enqueue synthetic task", "admin/interactions", {
  queueId: "{{queueId}}", externalId: "routing-{{runId}}", subject: "Synthetic routing check"
}, `
pm.expect(data.queueId).to.equal(vars.get("queueId"));
pm.expect(data.state).to.equal("pending");
pm.expect(data.id).to.be.a("string");
vars.set("taskId", data.id);`, 201);
logout("admin");
login("agent");
request("Block agent access to admin data", "admin", null, "", 403);
const available = name => request(name, "agent/availability", {available: true}, 'pm.expect(data.available).to.equal(true);');
const work = state => `
pm.expect(data.work.id).to.equal(vars.get("taskId"));
pm.expect(data.work.state).to.equal("${state}");
pm.expect(data.work.revision).to.be.above(0);
vars.set("revision", data.work.revision);`;
const transition = (action, checks) => request(action, "agent/" + action, '{"id":"{{taskId}}","revision":{{revision}}}', checks);

available("Become available");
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
available("Become available after decline");
request("Next returns the re-offered task", "agent/next", {}, `
pm.expect(data.work.revision).to.be.above(Number(vars.get("revision")));
${work("offered")}`);
transition("accept", work("active"));
transition("wrap", work("wrap_up"));
transition("complete", "pm.expect(data.work).to.equal(null);");
request("Become unavailable", "agent/availability", {available: false}, "pm.expect(data.available).to.equal(false);");
logout("agent");

const serialized = JSON.stringify(collection, null, 2) + "\n";
if (process.argv.includes("--write")) writeFileSync(file, serialized);
assert.equal(readFileSync(file, "utf8").replaceAll("\r\n", "\n"), serialized, "Regenerate with --write");
const routes = ["main.go", "dispositions.go"].map(name =>
  readFileSync(new URL("../cmd/platform/" + name, import.meta.url), "utf8")).join("\n");
for (const entry of [collection, ...item]) {
  for (const e of entry.event) new Function("pm", e.script.exec.join("\n"));
  if (!entry.request) continue;
  const {method, url, body} = entry.request;
  const route = method + " " + url.replace("{{origin}}", "");
  const action = route.replace("POST /api/agent/", "");
  const transitions = routes.match(/for _, action := range \[\]string\{([^}]+)\}\s*\{\s*mux.HandleFunc\("POST \/api\/agent\/"\+action/);
  assert.ok(routes.includes('"' + route + '"') || transitions?.[1].includes('"' + action + '"'), route);
  if (body) JSON.parse(body.raw.replace("{{revision}}", "1").replace("{{loginJSON}}", "{}"));
}
console.log("Validated", item.length, "requests and Postman script syntax.");
