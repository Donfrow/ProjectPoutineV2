"use strict";
// Requires an existing V2 platform-tenant loopback tunnel on port 28443.
// All passwords remain in memory. Only the two new synthetic users are removed.
const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const { X509Certificate, createHash, randomBytes } = require("node:crypto");
const { resolve } = require("node:path");
const { openChrome, verifyFixturePin, chooseQueue, panel, assertNarrow, metricsRequests, until } =
  require("./callback-lifecycle-chrome-qa.cjs");

const flags = ["--kubeconfig", resolve(__dirname, "../../../bin/projectpoutine-v2/kubeconfig.yaml"),
  "--context", "k3d-projectpoutine-v2-dev", "-n", "projectpoutine-v2"];
const kube = (args, input) => execFileSync("kubectl", [...flags, ...args], {
  input, stdio: "pipe", encoding: "utf8", windowsHide: true, timeout: 18000,
}).trim();
const sql = input => kube(["exec", "-i", "postgres-0", "--", "psql", "-XqAt", "-U", "v2_bootstrap",
  "-d", "poutine_v2", "-v", "ON_ERROR_STOP=1"], input);
const uuid = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;
let stage = "V2 identity checks";

function fixture() {
  const cert = new X509Certificate(Buffer.from(kube(["get", "secret", "platform-tenant-tls", "-o",
    "jsonpath={.data.tls\\.crt}"]), "base64"));
  const pin = createHash("sha256").update(cert.publicKey.export({type: "spki", format: "der"})).digest("base64");
  const scope = "332dec13ff";
  const secret = JSON.parse(kube(["get", "secret", "callback332-acceptance-login-" + scope, "-o", "json"]));
  const { labels, uid, namespace, deletionTimestamp } = secret.metadata;
  assert.ok(secret.immutable && secret.type === "Opaque" && uuid.test(uid) && !deletionTimestamp &&
    namespace === "projectpoutine-v2" && labels["projectpoutine.version"] === "v2" &&
    labels["projectpoutine.acceptance"] === "callback332" && labels["projectpoutine.callback-replacement"] === scope);
  const value = key => Buffer.from(secret.data[key], "base64").toString("ascii");
  const tenant = value("tenantSlug"), adminEmail = value("adminEmail"), adminPassword = value("adminPassword");
  assert.ok(/^callback332-332dec13ff[0-9a-f]{10}$/.test(tenant) && adminEmail === "admin-" + tenant + "@example.invalid" &&
    /^V2![0-9a-f]{64}$/.test(adminPassword));
  const ids = sql(`SELECT r.tenant_id,r.queue_id,(SELECT queue_id FROM v2_voice.callback_local_deferral_episodes
    WHERE tenant_id<>r.tenant_id ORDER BY occurred_at DESC LIMIT 1)
    FROM v2_voice.callback_requests r JOIN v2_identity.tenants t ON t.id=r.tenant_id
    WHERE r.callback_task='8ac4d576-63b8-421d-8e58-64f0e66bbfa4' AND t.slug='${tenant}' AND t.active;`).split("|");
  assert.ok(ids.length === 3 && ids.every(id => uuid.test(id)));
  const [tenantID, queue, foreign] = ids;
  return {url: "https://localhost:28443", pin, tenant, adminEmail, adminPassword, tenantID, queue, foreign};
}

async function checkView(browser, config) {
  const {role} = browser;
  stage = role + " keyboard dates and queue";
  await until(async () => (await panel(browser, role)).options.includes(config.queue), stage);
  await until(() => browser.evaluate("!busy"), stage);
  if (role === "supervisor") {
    await browser.tabTo("#supervisor-callback-through");
    await browser.evaluate(`(() => {
      const input = document.querySelector("#supervisor-callback-through");
      input.value = "2026-12-14";
      input.dispatchEvent(new Event("change"));
    })()`);
  } else {
    await browser.evaluate(`(() => {
      const form = document.querySelector("#report-form");
      form.elements.from.value = "2026-12-14";
      form.elements.to.value = "2026-12-15";
    })()`);
    await browser.tabTo('#report-form button[type="submit"]');
    await browser.key("Space");
    await until(() => browser.evaluate('!busy && !document.querySelector("#reporting-callback-queue").disabled'), stage);
  }
  await chooseQueue(browser, role, config.queue);
  stage = role + " projected physical completion";
  const view = await until(async () => {
    const v = await panel(browser, role);
    return v.visible && v.metricsVisible && v.queue === config.queue && v.values.verifiedPickups === "1" &&
      v.values.verifiedCompletions === "1" && v.values.distinctSources === "1" && v;
  }, stage).catch(async err => {
    const v = await panel(browser, role);
    console.error("Counters", v.values, "metrics status", metricsRequests(browser, role, config.queue).map(t=>[t.status,new URL(t.url).searchParams.get("from")]));
    throw err;
  });
  assertNarrow(view);
  assert.ok(view.text.includes("UTC") && !view.text.includes(config.queue) && !view.options.includes(config.foreign));
  if (role === "supervisor") assert.deepEqual(view.options, [config.queue]);
  const trace = metricsRequests(browser, role, config.queue).find(t => {
    const q = new URL(t.url).searchParams;
    return t.status === 200 && Date.parse(q.get("from")) === Date.parse("2026-12-14") &&
      Date.parse(q.get("to")) === Date.parse("2026-12-15");
  });
  assert.ok(trace);
  stage = role + " foreign denial";
  const target = new URL(trace.url);
  target.searchParams.set("queueId", config.foreign);
  assert.equal((await browser.api(target.pathname + target.search)).code, 404);
  console.log(role + " 390px keyboard, physical pickup, completion, one source and foreign denial passed");
  return new URL(trace.url);
}

async function main() {
  const config = fixture();
  await verifyFixturePin(config.pin, 28443);
  const run = randomBytes(12).toString("hex");
  const browsers = [], temporary = [];
  const login = async role => {
    stage = role + " normal sign-in";
    const browser = await openChrome(config, role);
    browsers.push(browser);
    assert.equal((await browser.api("/api/session")).data.tenantId, config.tenantID);
    return browser;
  };
  let admin, supervisorId, revoked = false;
  const scope = async queueIds => {
    const result = await admin.api("/api/admin/operations/scopes", {supervisorId, queueIds});
    assert.equal(result.code, 200);
    revoked = queueIds.length === 0;
  };
  try {
    admin = await login("admin");
    for (const role of ["supervisor", "reporting"]) {
      stage = "temporary " + role + " creation";
      const email = config[role + "Email"] = "qa334-" + role + "-" + run + "@example.invalid";
      const password = config[role + "Password"] = "V2!" + randomBytes(32).toString("hex");
      const user = await admin.api("/api/admin/operations/users", {role, email, password, displayName: "3.34 QA " + role});
      assert.ok(user.code === 201 && uuid.test(user.data.id));
      temporary.push({role, email, id: user.data.id});
      if (role === "supervisor") supervisorId = user.data.id;
    }
    stage = "queue grant";
    await scope([config.queue]);
    await checkView(await login("reporting"), config);
    const supervisor = await login("supervisor");
    const cookie = await supervisor.sameCookie();
    const read = await checkView(supervisor, config);
    stage = "same-session Supervisor revocation";
    await supervisor.tabTo("#supervisor-refresh");
    await scope([]);
    await supervisor.key("Space");
    const cleared = await until(async () => {
      const view = await panel(supervisor, "supervisor");
      return !view.metricsVisible && !view.options.length && Object.values(view.values).every(v => !v) && view;
    }, stage);
    assertNarrow(cleared);
    assert.equal((await supervisor.api(read.pathname + read.search)).code, 404);
    assert.ok(cookie && await supervisor.sameCookie() === cookie);
    console.log("Same-session revocation cleared the panel and denied the prior queue");
  } finally {
    const failed = [];
    if (supervisorId && !revoked) await scope([]).catch(() => failed.push("scope"));
    for (const browser of browsers.reverse()) {
      try {
        assert.equal((await browser.api("/api/logout", {})).code, 200);
        assert.ok(!await browser.sameCookie());
        assert.ok([...browser.observedOrigins.values()].every(o => o.scope !== "denied"));
      } catch { failed.push(browser.role); }
      await browser.close().catch(() => failed.push("profile"));
    }
    if (temporary.length) {
      const prior = stage;
      stage = "exact temporary identity cleanup after " + prior;
      const tuples = temporary.map(u => `('${u.id}'::uuid,'${u.role}','${u.email}')`).join(",");
      const removed = sql(`BEGIN;
        SET LOCAL lock_timeout='2s';
        WITH removed AS (
          DELETE FROM v2_identity.users AS u USING (VALUES ${tuples}) AS a(id,role,email)
          WHERE u.tenant_id='${config.tenantID}' AND (u.id,u.role,u.email)=(a.id,a.role,a.email)
            AND NOT EXISTS (SELECT FROM v2_identity.sessions WHERE tenant_id=u.tenant_id AND user_id=u.id)
            AND NOT EXISTS (SELECT FROM v2_operations.supervisor_queues WHERE tenant_id=u.tenant_id AND supervisor_id=u.id)
          RETURNING u.id
        ) SELECT count(*) FROM removed;
        COMMIT;`);
      assert.equal(Number(removed), temporary.length);
      console.log("Temporary QA identities removed with zero remaining sessions and grants");
      stage = prior;
    }
    if (failed.length) stage = "session, profile or origin check " + failed.join(",");
    assert.equal(failed.length, 0);
  }
}

main().catch(error => {
  const location = error.stack?.match(/test-callback334-installed\.cjs:(\d+):/);
  console.error("Installed lifecycle verification failed at " + stage + (location ? " line " + location[1] : ""));
  process.exitCode = 1;
});
