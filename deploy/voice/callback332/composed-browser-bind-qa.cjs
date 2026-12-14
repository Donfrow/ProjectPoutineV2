const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const { createInterface } = require("node:readline");
const { browser, until } = require("./browser-station-qa.cjs");

const origin = "https://localhost:28443";
const uuid = /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const reservationPath = "/api/agent/voice/callback/reservation";
const reservePath = "/api/agent/voice/callback/reserve";
const startPath = "/api/agent/voice/callback/browser/start";
const pollPath = "/api/agent/voice/callback/browser/poll";
const reserveButton = "#agent-callback-reserve";
const connectButton = "#agent-callback-connect";

function validID(value) {
  return typeof value === "string" && uuid.test(value) && value !== "00000000-0000-0000-0000-000000000000";
}

function emit(event, data = {}) {
  process.stdout.write(JSON.stringify({ event, ...data }) + "\n");
}

async function receive(input, expected, timeout = 10000) {
  let timer;
  try {
    const line = await Promise.race([
      input.next(),
      new Promise((_, reject) => {
        timer = setTimeout(() => reject(new Error(`Chrome coordinator ${expected} timed out`)), timeout);
      }),
    ]);
    assert.ok(!line.done && Buffer.byteLength(line.value) <= 8192, "Expected a bounded Chrome coordination message");
    let message;
    try { message = JSON.parse(line.value); }
    catch { throw new Error("Invalid Chrome coordination message"); }
    assert.ok(message && message.event === expected, `Expected Chrome coordinator event ${expected}`);
    return message;
  } finally {
    clearTimeout(timer);
  }
}

function validateConfig(init) {
  assert.ok(init.origin === origin && typeof init.certPin === "string" && /^[A-Za-z0-9+/]{43}=$/.test(init.certPin),
    "Expected the fixed local origin and exact SHA256 SPKI pin");
  assert.ok(typeof init.tenantSlug === "string" && /^hqa-[a-f0-9-]{36}$/.test(init.tenantSlug) &&
    typeof init.email === "string" && /^[a-z0-9._%+-]+@example\.invalid$/.test(init.email) &&
    typeof init.password === "string" && init.password.length >= 12 && init.password.length <= 120,
  "Expected credentials for the synthetic Chrome tenant");
  assert.ok(validID(init.interaction), "Expected the exact synthetic interaction");
  if (init.chromePath !== undefined) {
    assert.ok(typeof init.chromePath === "string" && /^[a-z]:[\\/].*[\\/]chrome\.exe$/i.test(init.chromePath),
      "Expected an absolute local Chrome executable path");
  }
}

async function makeAvailable(owner) {
  const button = "#toggle-availability";
  await until(() => owner.visible(`${button}:enabled`), "Agent availability control");
  const status = () => owner.evaluate('document.querySelector("#availability-status").textContent');
  if (await status() === "Unavailable") await owner.press(button);
  await until(async () => await status() === "Available", "Agent Available");
}

async function readReservation(owner) {
  const response = await owner.api(reservationPath);
  return response.code === 200 ? response.body?.reservation : null;
}

async function run(input, sessions) {
  const init = await receive(input, "init");
  validateConfig(init);
  const options = { origin, chromePath: init.chromePath, email: init.email, password: init.password };
  const signIn = async role => {
    try {
      const session = await browser(init.certPin, init.tenantSlug, "composed-bind", options);
      sessions.push(session);
      return session;
    } catch (error) {
      throw new Error(`${role} Chrome startup or sign-in failed. ${error.message}`);
    }
  };
  const owner = await signIn("Owner");
  const sibling = await signIn("Sibling");
  const ownerCookie = await owner.exactCookie();
  assert.ok(ownerCookie && await sibling.exactCookie() && ownerCookie !== await sibling.exactCookie(),
    "Expected two independently signed-in Chrome sessions");

  await makeAvailable(owner);
  const next = '[data-action="next"]';
  await until(() => owner.visible(`${next}:enabled`), "Agent Next");
  await owner.press(next);
  await until(() => owner.visible(`${reserveButton}:enabled`), "Agent Reserve");
  const offered = await owner.api("/api/agent");
  const offer = offered.body?.callbackOffer;
  assert.ok(offered.code === 200 && offer?.id === init.interaction && Date.parse(offer.offerExpiresAt) > Date.now(),
    "Expected the preconfigured synthetic callback offer");

  const original = await owner.pausePost(reservePath, () => owner.press(reserveButton));
  const { requestId, interactionId, revision } = original.payload;
  assert.ok(validID(requestId) && interactionId === init.interaction && revision === offer.revision,
    "Chrome Reserve did not match the offered callback");
  emit("reservePaused", { requestId, interactionId, revision });
  await receive(input, "releaseReserve", 6500);
  await original.release();

  const held = await until(() => readReservation(owner), "Committed Chrome reservation", 4500);
  assert.ok(held.state === "reserved" && held.interactionId === interactionId && validID(held.attemptId) &&
    held.deadline === offer.offerExpiresAt && Date.parse(held.deadline) > Date.now(),
    "Chrome Reserve did not preserve the exact attempt and offer cutoff");
  const reservedRevision = revision + 1;
  emit("reserved", { attemptId: held.attemptId, deadline: held.deadline, interactionId, revision: reservedRevision });
  assert.deepEqual(await sibling.api(reservationPath), { code: 200, body: { reservation: null } });
  await receive(input, "promotionCommitted", Math.min(15000, Math.max(1, Date.parse(held.deadline) - Date.now())));

  await until(() => owner.visible(`${connectButton}:enabled`), "Promoted Browser Connect", 5000);
  const beforeConnect = await readReservation(owner);
  assert.ok(beforeConnect?.attemptId === held.attemptId && beforeConnect.deadline === held.deadline &&
    beforeConnect.browser?.revision === reservedRevision && beforeConnect.browser.active !== true,
    "Connect is scoped to the reserved attempt in bind-only mode");
  const start = await owner.pausePost(startPath, () => owner.press(connectButton));
  const { attemptId, interactionId: startInteraction, requestId: browserRequest, revision: browserRevision, sdp } = start.payload;
  assert.ok(attemptId === held.attemptId && startInteraction === interactionId && validID(browserRequest) &&
    browserRequest !== requestId && browserRevision === reservedRevision && typeof sdp === "string" && /^m=audio /m.test(sdp),
    "Chrome Connect did not submit the exact reserved scope and browser offer");
  await start.release();

  const bound = await until(async () => {
    const reserved = await readReservation(owner);
    return reserved?.browser?.requestId === browserRequest ? reserved : null;
  }, "Confirmed Browser binding", 5000);
  assert.equal(bound.attemptId, held.attemptId);
  assert.equal(bound.deadline, held.deadline);
  const scope = { attemptId, interactionId, requestId: browserRequest, revision: browserRevision };
  const pending = { code: 200, body: { ...scope, state: "pending", deadline: held.deadline } };
  assert.deepEqual(await owner.api(startPath, start.payload), pending);
  assert.deepEqual(await owner.api(pollPath, scope), pending);
  assert.equal((await sibling.api(startPath, start.payload)).code, 404);
  assert.equal((await sibling.api(pollPath, scope)).code, 404);
  assert.ok(await owner.exactCookie() === ownerCookie, "Connect stayed in the session that reserved the callback");
  for (const session of sessions) {
    assert.ok(session.network.every(value => value === "about:blank" || new URL(value).origin === origin),
      "Chrome stayed on the synthetic fixture origin");
  }
  emit("bound", { ...scope, deadline: held.deadline, offerSha256: createHash("sha256").update(sdp).digest("hex") });
  const cutoff = Date.parse(held.deadline);
  const revocationBudget = Math.min(10000, cutoff - Date.now() - 1000);
  assert.ok(revocationBudget > 0, "Original cutoff left insufficient time to verify revocation");
  await receive(input, "revocationCommitted", revocationBudget);
  assert.ok(Date.now() < cutoff, "Revocation acknowledgment missed the original cutoff");
  const [ownerStart, ownerPoll, siblingStart, siblingPoll] = await Promise.all([
    owner.api(startPath, start.payload), owner.api(pollPath, scope),
    sibling.api(startPath, start.payload), sibling.api(pollPath, scope),
  ]);
  assert.ok(Date.now() < cutoff, "Revocation checks missed the original cutoff");
  for (const response of [ownerStart, ownerPoll, siblingStart, siblingPoll]) assert.equal(response.code, 404);
  emit("revoked", { attemptId, requestId: browserRequest, deadline: held.deadline });
}

async function main() {
  const lines = createInterface({ input: process.stdin, crlfDelay: Infinity });
  const sessions = [];
  try {
    await run(lines[Symbol.asyncIterator](), sessions);
  } finally {
    lines.close();
    process.stdin.pause();
    const closed = await Promise.allSettled(sessions.map(session => session.close()));
    if (closed.some(result => result.status === "rejected")) throw new Error("Chrome fixture cleanup failed");
  }
}

main().catch(error => {
  // Coordination carries credentials and Chrome payloads. Report only the
  // failure's first line and never serialize failed assertion objects.
  console.error(error.message.split(/\r?\n/, 1)[0]);
  process.exitCode = 1;
});
