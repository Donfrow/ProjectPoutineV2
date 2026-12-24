const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { createHash, X509Certificate } = require("node:crypto");
const { mkdtempSync, readFileSync, realpathSync } = require("node:fs");
const { rm } = require("node:fs/promises");
const { tmpdir } = require("node:os");
const { dirname, isAbsolute, join } = require("node:path");
const { connect } = require("node:tls");
const { setTimeout: pause } = require("node:timers/promises");

const origin = "https://localhost:29343";
const chrome = "C:/Program Files/Google/Chrome/Application/chrome.exe";
const controlPath = "/qa/callback-lifecycle/control";
const testPassword = "Disposable callback lifecycle reporting login";
const uuid = /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;
const metricFields = ["waiting", "deferredNow", "deferred", "resumed", "verifiedPickups", "verifiedCompletions"];
const physical = process.env.V2_CALLBACK334_CLONE === "1";
if (physical) metricFields.push("distinctSources");
const keys = { Tab: 9, Space: 32, ArrowDown: 40, ArrowUp: 38 };

function requestOrigin(rawURL, origin) {
  let url;
  try { url = new URL(rawURL); }
  catch { return { scope: "denied", scheme: "invalid", origin: null }; }
  const scheme = url.protocol.slice(0, -1);
  const source = url.origin === "null" ? null : url.origin;
  const local = scheme === "data" || (scheme === "about" && ["blank", "srcdoc"].includes(url.pathname)) ||
    (scheme === "blob" && (source === null || source === origin));
  const scope = local ? "local" : scheme === "https" && source === origin ? "fixture" : "denied";
  return { scope, scheme, origin: source };
}

async function until(check, stage, timeout = 7500) {
  const cutoff = Date.now() + timeout;
  do {
    const result = await check();
    if (result) return result;
    await pause(40);
  } while (Date.now() < cutoff);
  throw new Error(`${stage} timed out`);
}

function readFixture(path) {
  assert.ok(path && isAbsolute(path), "Provide the absolute path to the disposable fixture JSON");
  const raw = readFileSync(path, "utf8");
  assert.ok(raw.length <= 2048, "Fixture JSON must be bounded");
  const fixture = JSON.parse(raw.replace(/^\uFEFF/, ""));
  assert.deepEqual(Object.keys(fixture).sort(), ["emptyQueue", "nonce", "originalQueue", "pin", "reportingEmail", "supervisorEmail", "tenant", "url"]);
  assert.equal(fixture.url, origin);
  assert.match(fixture.pin, /^[A-Za-z0-9+/]{43}=$/);
  assert.ok(fixture.tenant.startsWith("hqa-") && uuid.test(fixture.tenant.slice(4)));
  assert.equal(fixture.reportingEmail, "reporting@callback-lifecycle.invalid");
  assert.equal(fixture.supervisorEmail, "supervisor@callback-lifecycle.invalid");
  for (const key of ["originalQueue", "emptyQueue", "nonce"]) assert.match(fixture[key], uuid);
  assert.notEqual(fixture.originalQueue, fixture.emptyQueue);
  return fixture;
}

function verifyFixturePin(pin, port = 29343) {
  return new Promise((resolve, reject) => {
    const socket = connect({ host: "127.0.0.1", port, servername: "localhost", rejectUnauthorized: false });
    socket.setTimeout(3000, () => socket.destroy(new Error("Lifecycle fixture TLS pin check timed out")));
    socket.once("error", reject);
    socket.once("secureConnect", () => {
      try {
        const certificate = new X509Certificate(socket.getPeerCertificate().raw);
        const actual = createHash("sha256").update(certificate.publicKey.export({ type: "spki", format: "der" })).digest("base64");
        assert.equal(actual, pin, "Lifecycle fixture TLS public key did not match the out-of-band pin");
        resolve();
      } catch (error) {
        reject(error);
      } finally {
        socket.destroy();
      }
    });
  });
}

async function openChrome(fixture, role) {
  const origin = fixture.url;
  assert.ok(["https://localhost:29343", "https://localhost:28443"].includes(origin));
  const parent = realpathSync(tmpdir());
  const prefix = join(parent, "poutine-v2-callback-lifecycle-");
  const directory = mkdtempSync(prefix);
  const child = spawn(chrome, [
    "--headless=new", "--no-first-run", "--disable-background-networking", "--disable-component-update",
    "--disable-default-apps", "--disable-sync", "--no-proxy-server", "--disable-features=MediaRouter",
    "--host-resolver-rules=MAP localhost 127.0.0.1, MAP * ~NOTFOUND, EXCLUDE 127.0.0.1",
    "--remote-debugging-port=0", "--remote-debugging-address=127.0.0.1",
    `--ignore-certificate-errors-spki-list=${fixture.pin}`, `--user-data-dir=${directory}`, "about:blank"
  ], { stdio: "ignore", windowsHide: true });
  let socket;
  let startupError;
  let evaluate;
  let next = 0;
  child.once("error", error => { startupError = error; });
  const pending = new Map();
  const network = new Map();
  const observedOrigins = new Map();
  const recordOrigin = url => {
    const observed = requestOrigin(url, origin);
    observedOrigins.set(JSON.stringify(observed), observed);
  };
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    const id = ++next;
    const timer = setTimeout(() => {
      pending.delete(id);
      reject(new Error(`Chrome ${method} timed out`));
    }, 6500);
    pending.set(id, { resolve, reject, timer, method });
    socket.send(JSON.stringify({ id, method, params }));
  });
  const close = async () => {
    if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ id: ++next, method: "Browser.close" }));
    // Chrome must finish flushing its profile before Windows releases file locks.
    const running = () => child.pid && child.exitCode === null && child.signalCode === null;
    for (let i = 0; running() && i < 60; i++) await pause(50);
    socket?.close();
    for (const { reject, timer } of pending.values()) {
      clearTimeout(timer);
      reject(new Error("Lifecycle Chrome closed"));
    }
    pending.clear();
    if (running()) child.kill();
    for (let i = 0; running() && i < 40; i++) await pause(50);
    assert.ok(!running(), "Lifecycle Chrome still owns its profile");
    const resolved = realpathSync(directory);
    assert.ok(dirname(resolved) === parent && resolved.startsWith(prefix) && resolved.length > prefix.length);
    await rm(resolved, { recursive: true, force: true, maxRetries: 8, retryDelay: 200 });
  };
  try {
    const port = await until(() => {
      if (startupError) throw startupError;
      if (child.exitCode !== null || child.signalCode !== null) throw new Error("Dedicated lifecycle Chrome exited prematurely");
      try { return Number(readFileSync(join(directory, "DevToolsActivePort"), "utf8").split("\n")[0]); }
      catch { return null; }
    }, `${role} browser startup`);
    const discovery = await fetch(`http://127.0.0.1:${port}/json/list`, { signal: AbortSignal.timeout(3000) });
    const targets = await discovery.json();
    const target = new URL(targets.find(page => page.type === "page").webSocketDebuggerUrl);
    assert.equal(target.protocol, "ws:");
    assert.equal(target.host, `127.0.0.1:${port}`);
    socket = new WebSocket(target);
    await until(() => socket.readyState === WebSocket.OPEN, `${role} browser debug connection`);
    socket.addEventListener("message", ({ data }) => {
      const message = JSON.parse(data);
      const event = message.params;
      if (message.method === "Network.requestWillBeSent") {
        recordOrigin(event.request.url);
        if (event.redirectResponse) recordOrigin(event.redirectResponse.url);
        network.set(event.requestId, { url: event.request.url, method: event.request.method });
      }
      if (message.method === "Network.webSocketCreated") recordOrigin(event.url);
      const trace = network.get(event?.requestId);
      if (trace && message.method === "Network.responseReceived") trace.status = event.response.status;
      if (trace && message.method === "Network.loadingFinished") trace.finished = true;
      if (trace && message.method === "Network.loadingFailed") trace.failed = true;
      const request = pending.get(message.id);
      if (!request) return;
      pending.delete(message.id);
      clearTimeout(request.timer);
      if (message.error) request.reject(new Error(`Chrome ${request.method} failed`));
      else request.resolve(message.result);
    });
    evaluate = async expression => {
      const response = await send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
      if (response.exceptionDetails) throw new Error(`${role} browser evaluation failed`);
      return response.result.value;
    };
    const visible = selector => evaluate(`Boolean(document.querySelector(${JSON.stringify(selector)})?.getClientRects().length)`);
    const key = async name => {
      const fields = { key: name === "Space" ? " " : name, code: name, windowsVirtualKeyCode: keys[name] };
      await send("Input.dispatchKeyEvent", { ...fields, type: "rawKeyDown" });
      await send("Input.dispatchKeyEvent", { ...fields, type: "keyUp" });
    };
    const tabTo = async selector => {
      await send("Page.bringToFront");
      for (let index = 0; index < 28; index++) {
        if (await evaluate(`document.activeElement?.matches(${JSON.stringify(selector)})`)) return;
        await key("Tab");
      }
      throw new Error(`${role} could not reach ${selector} using Tab`);
    };
    const api = (path, body) => evaluate(`(async () => {
      const payload = ${JSON.stringify(body ?? null)};
      const init = payload === null ? {} : { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload) };
      const response = await fetch(${JSON.stringify(path)}, { ...init, credentials: "same-origin", cache: "no-store" });
      return { code: response.status, data: await response.json().catch(() => null) };
    })()`);
    const sameCookie = async () => {
      const { cookies } = await send("Network.getCookies", { urls: [origin] });
      return cookies.find(cookie => cookie.name === "__Host-poutinev2" && cookie.secure && cookie.httpOnly)?.value;
    };
    await send("Page.enable");
    await send("Network.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: false });
    const navigation = await send("Page.navigate", { url: origin });
    assert.ok(!navigation.errorText, `${role} browser reached the pinned fixture`);
    await until(() => evaluate(`Boolean(typeof busy === "boolean" && !busy && document.querySelector("#tenant-login")?.getClientRects().length)`),
      `${role} initialized tenant sign-in form`);
    const credentials = { tenant: fixture.tenant, email: fixture[`${role}Email`], password: fixture[`${role}Password`] ?? testPassword };
    assert.ok(await evaluate(`(() => {
      const form = document.getElementById("tenant-login");
      for (const [field, value] of Object.entries(${JSON.stringify(credentials)})) form.elements.namedItem(field).value = value;
      if (!form.checkValidity()) return false;
      form.requestSubmit();
      return true;
    })()`), `${role} submitted the normal sign-in form`);
    const login = await until(() => [...network.values()].find(trace => trace.method === "POST" &&
      trace.url === `${origin}/api/login` && (trace.finished || trace.failed)), `${role} normal sign-in response`);
    assert.equal(login.status, 200, `${role} normal sign-in HTTP status ${login.status ?? "unavailable"}`);
    await until(() => visible(`#${role}`), `${role} workspace sign-in`);
    const signedIn = await api("/api/session");
    assert.equal(signedIn.code, 200);
    assert.equal(signedIn.data?.role, role);
    assert.equal(signedIn.data?.tenantSlug, fixture.tenant);
    assert.equal(signedIn.data?.email, fixture[`${role}Email`]);
    return { close, evaluate, key, tabTo, api, sameCookie, network, observedOrigins, role, origin };
  } catch (error) {
    const paths = new Set(["/", "/assets/app.js", "/api/login", "/api/session", "/api/reporting", "/api/supervisor"]);
    const stages = [...network.values()].flatMap(trace => {
      const url = new URL(trace.url);
      return url.origin === origin && paths.has(url.pathname)
        ? [`${trace.method} ${url.pathname} ${trace.status ?? (trace.failed ? "failed" : "pending")}`] : [];
    });
    const selectors = await evaluate?.(`(() => {
      const present = id => Boolean(document.getElementById(id));
      const visible = id => Boolean(document.getElementById(id)?.getClientRects().length);
      const page = ${JSON.stringify(role)};
      return { appReady: typeof busy === "boolean", busy: typeof busy === "boolean" && busy,
        hasTenantForm: present("tenant-login"), tenantFormVisible: visible("tenant-login"),
        hasWorkspace: present(page), workspaceVisible: visible(page) };
    })()`).catch(() => undefined);
    console.error(`${role} startup ${JSON.stringify({ requests: stages, selectors })}`);
    if (origin === "https://localhost:28443" && evaluate) {
      await evaluate('fetch("/api/logout",{method:"POST",headers:{"Content-Type":"application/json"},body:"{}"}).then(r=>r.status)')
        .catch(() => console.error(role + " could not sign out after startup failure"));
    }
    await close();
    throw error;
  }
}

async function chooseQueue(browser, role, queue) {
  const selector = `#${role}-callback-queue`;
  await browser.tabTo(selector);
  const indexes = await browser.evaluate(`(() => {
    const select = document.querySelector(${JSON.stringify(selector)});
    const eligible = [...select.options].map((option, index) => ({value: option.value, index, disabled: option.disabled})).filter(option => !option.disabled);
    return {current: select.selectedIndex, target: eligible.find(option => option.value === ${JSON.stringify(queue)})?.index,
      count: eligible.length};
  })()`);
  assert.ok(indexes.target, "The required queue appears among the authorized options");
  assert.ok(indexes.count <= 2, "Only the prepared callback lifecycle queues are selectable");
  if (indexes.current !== indexes.target) {
    for (let remaining = Math.abs(indexes.target - indexes.current); remaining > 0; remaining--) {
      await browser.key(indexes.current < indexes.target ? "ArrowDown" : "ArrowUp");
    }
  }
  await until(() => browser.evaluate(`document.querySelector(${JSON.stringify(selector)}).value === ${JSON.stringify(queue)}`),
    `${role} keyboard queue selection`);
}

function panel(browser, role) {
  return browser.evaluate(`(() => {
    const section = document.getElementById(${JSON.stringify(`${role}-callback-lifecycle`)});
    return {
      visible: section.getClientRects().length > 0,
      metricsVisible: section.querySelector("[data-callback-metrics]").getClientRects().length > 0,
      values: Object.fromEntries([...section.querySelectorAll("[data-callback-value]")].map(element => [element.dataset.callbackValue, element.textContent])),
      width: innerWidth,
      scrollWidth: document.documentElement.scrollWidth,
      queue: section.querySelector('select[id$="-callback-queue"]').value,
      options: [...section.querySelectorAll('select[id$="-callback-queue"] option')].filter(option => option.value).map(option => option.value),
      text: section.innerText,
    };
  })()`);
}

function assertNarrow(view) {
  assert.equal(view.width, 390, "Chrome used the required 390px viewport");
  assert.ok(view.scrollWidth <= 390, "Callback lifecycle workspace has no horizontal viewport overflow");
}

function metricsRequests(browser, role, queue) {
  return [...browser.network.values()].filter(trace => {
    const url = new URL(trace.url);
    return trace.method === "GET" && url.origin === browser.origin && url.pathname === `/api/${role}/callbacks` && url.searchParams.get("queueId") === queue;
  });
}

async function waitForPanel(browser, role, queue, zero) {
  return until(async () => {
    const view = await panel(browser, role);
    if (!view.visible || !view.metricsVisible || view.queue !== queue || !metricFields.every(field => /^\d+$/.test(view.values[field]))) return null;
    const ones = physical ? ["verifiedPickups", "verifiedCompletions", "distinctSources"] : ["waiting"];
    return metricFields.every(field => view.values[field] === (!zero && ones.includes(field) ? "1" : "0")) && view;
  }, `${role} ${zero ? "empty" : "original"} queue metrics`);
}

async function main() {
  assert.equal(process.argv.length, 3, "Pass only the fixture JSON file");
  const fixture = readFixture(process.argv[2]);
  await verifyFixturePin(fixture.pin);
  const browsers = [];
  try {
    const reporting = await openChrome(fixture, "reporting");
    browsers.push(reporting);
    const supervisor = await openChrome(fixture, "supervisor");
    browsers.push(supervisor);
    const reportingCookie = await reporting.sameCookie();
    const supervisorCookie = await supervisor.sameCookie();
    assert.ok(reportingCookie && supervisorCookie && reportingCookie !== supervisorCookie, "Both normal signed-in cookies are distinct");
    await until(async () => (await panel(reporting, "reporting")).options.includes(fixture.originalQueue), "Reporting queue choices");
    if (physical) {
      await supervisor.tabTo("#supervisor-callback-period");
      await supervisor.key("ArrowDown");
      await supervisor.key("ArrowDown");
      await supervisor.evaluate(`(() => {
        const through = document.querySelector("#supervisor-callback-through");
        through.value = "2026-12-14";
        through.dispatchEvent(new Event("change"));
      })()`);
      await reporting.evaluate(`(() => {
        const form = document.querySelector("#report-form");
        form.elements.from.value = "2026-12-14";
        form.elements.to.value = "2026-12-15";
      })()`);
      await reporting.tabTo('#report-form button[type="submit"]');
      await reporting.key("Space");
      await until(() => reporting.evaluate('!busy && !document.querySelector("#reporting-callback-queue").disabled && document.querySelector("#reporting-callback-queue").getClientRects().length'), "Extended range");
    }
    await chooseQueue(reporting, "reporting", fixture.originalQueue);
    const original = await waitForPanel(reporting, "reporting", fixture.originalQueue, false);
    const permitted = await waitForPanel(supervisor, "supervisor", fixture.originalQueue, false);
    assertNarrow(original);
    assertNarrow(permitted);
    assert.match(original.text, /Selected date range/);
    assert.match(permitted.text, physical ? /Selected date range/ : /Last 24 hours/);
    for (const view of [original, permitted]) {
      assert.match(view.text, /Current queue/);
      assert.match(view.text, /UTC/);
      assert.ok(!view.text.includes(fixture.originalQueue), "Internal queue IDs are not visible");
    }
    assert.ok(original.options.includes(fixture.emptyQueue), "Reporting sees the authorized empty queue");
    assert.deepEqual(permitted.options, [fixture.originalQueue], "Supervisor sees just the assigned queue");
    const control = async action => {
      const reply = await reporting.api(controlPath, { nonce: fixture.nonce, action });
      assert.equal(reply.code, 200, `Scoped Reporting control ${action} completed`);
      return reply.data?.phase;
    };
    assert.equal(await control("status"), "initial");
    await control("arm");
    const before = new Set(metricsRequests(reporting, "reporting", fixture.originalQueue));
    await reporting.tabTo('#report-form button[type="submit"]');
    await reporting.key("Space");
    await until(async () => await control("status") === "held", "Original queued response held after the real database result");
    const delayed = await until(() => metricsRequests(reporting, "reporting", fixture.originalQueue).find(trace => !before.has(trace)),
      "Exact held Reporting browser request");
    assert.ok(!delayed.finished && !delayed.failed, "The original Reporting request was still held");
    await chooseQueue(reporting, "reporting", fixture.emptyQueue);
    assertNarrow(await waitForPanel(reporting, "reporting", fixture.emptyQueue, true));
    await control("release");
    await until(() => delayed.finished, "The older original-queue HTTP response reached Chrome");
    assert.equal(delayed.status, 200);
    await until(async () => await control("status") === "released", "The server confirmed the held response was released");
    await reporting.evaluate("new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))");
    const after = await panel(reporting, "reporting");
    assert.equal(after.queue, fixture.emptyQueue);
    assert.ok(after.metricsVisible && metricFields.every(field => after.values[field] === "0"), "The delayed original response could not repaint the newly selected empty queue");

    const originalSupervisorRead = metricsRequests(supervisor, "supervisor", fixture.originalQueue).find(trace => trace.status === 200);
    assert.ok(originalSupervisorRead, "The original Supervisor used the normal queue metrics route");
    await supervisor.tabTo("#supervisor-refresh");
    await control("revoke");
    const earlierReads = new Set(supervisor.network.values());
    await supervisor.key("Space");
    await until(() => [...supervisor.network.values()].some(trace => !earlierReads.has(trace) &&
      trace.method === "GET" && trace.url === `${origin}/api/supervisor` && trace.finished && trace.status === 200),
      "The Supervisor keyboard refresh fetched the revoked scope");
    const revoked = await until(async () => {
      const view = await panel(supervisor, "supervisor");
      return !view.metricsVisible && metricFields.every(field => view.values[field] === "") && !view.options.includes(fixture.originalQueue) && view;
    }, "Supervisor grant revocation cleared the original queue and all metrics");
    assertNarrow(revoked);
    const oldRoute = new URL(originalSupervisorRead.url);
    assert.equal((await supervisor.api(oldRoute.pathname + oldRoute.search)).code, 404, "Revoked queue is denied to the same signed-in Supervisor");
    assert.ok(await supervisor.sameCookie() === supervisorCookie && await reporting.sameCookie() === reportingCookie,
      "The queue scope checks preserved both original browser sessions");
    assert.equal(await control("status"), "revoked");
    for (const { role, observedOrigins } of browsers) {
      console.log(`CALLBACK_LIFECYCLE_CHROME_ORIGINS ${role} ${JSON.stringify([...observedOrigins.values()])}`);
    }
    for (const { role, observedOrigins } of browsers) {
      const observations = [...observedOrigins.values()];
      assert.ok(observations.some(observation => observation.scope === "fixture") &&
        observations.every(observation => observation.scope !== "denied"),
        `${role} workspace made requests only to the pinned fixture origin or browser-local resources`);
    }
    await control("finish");
  } finally {
    const cleaned = await Promise.allSettled(browsers.reverse().map(browser => browser.close()));
    const failed = cleaned.find(result => result.status === "rejected");
    if (failed) throw failed.reason;
  }
  console.log(`CALLBACK_LIFECYCLE_CHROME_VERIFIED ${fixture.nonce}`);
}

module.exports = { openChrome, verifyFixturePin, chooseQueue, panel, assertNarrow, metricsRequests, until };
if (require.main === module) main().catch(error => {
  console.error(error.message);
  process.exitCode = 1;
});
