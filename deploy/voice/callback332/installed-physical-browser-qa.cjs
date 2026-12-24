const assert = require("node:assert/strict");
const { createHash } = require("node:crypto");
const { connect } = require("node:tls");
const { browser, publicKeyPin, sampleJoinedAudio, until } = require("./browser-station-qa.cjs");

const installedOrigin = "https://localhost:28443";
const disposableOrigin = "https://localhost:29343";
const originalTenantId = "f5bbc6f9-e004-477e-8953-0788632f00cc";
const originalQueueId = "8583d7d5-420e-4197-bc1e-b9dedc099f26";
const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const nextPath = "/api/agent/next";
const reservePath = "/api/agent/voice/callback/reserve";
const reservationPath = "/api/agent/voice/callback/reservation";
const startPath = "/api/agent/voice/callback/browser/start";
const pollPath = "/api/agent/voice/callback/browser/poll";
const endPath = "/api/agent/voice/callback/end";
const completePath = "/api/agent/complete";
const callLaterPath = "/api/agent/voice/callback/call-later";
const nextControl = '[data-action="next"]';
const reserveControl = "#agent-callback-reserve";
const connectControl = "#agent-callback-connect";
const endControl = "#agent-callback-end";
const completeControl = '[data-action="complete"]';

function exactId(value) {
  return typeof value === "string" && value.length === 36 && uuid.test(value);
}

function exactRevision(value) {
  return Number.isSafeInteger(value) && value > 0 && value < Number.MAX_SAFE_INTEGER;
}

function validDisposition(value) {
  return typeof value === "string" && value.trim() === value &&
    /^[A-Za-z0-9][A-Za-z0-9._:-]{0,99}$/.test(value) && !value.toLowerCase().startsWith("dgrp-");
}

function safeInstalledICEDiagnostic(value) {
  if (!value || typeof value !== "object") return;
  const state = (value, choices) => choices.includes(value) ? value : "unavailable";
  const count = value => Number.isSafeInteger(value) && value >= 0 && value <= 10 ? value : null;
  const errorSources = ["media", "snapshot", "other"];
  return {
    sameOwner: value.sameOwner === true,
    peerCount: count(value.peerCount),
    answerCount: count(value.answerCount),
    answerSeen: value.answerSeen === true,
    answerApplied: value.answerApplied === true,
    answerVia: state(value.answerVia, ["media", "snapshot", "both", "neither"]),
    closedBy: state(value.closedBy, ["media", "snapshot", "sign-out", "other", "none"]),
    readySeen: value.readySeen === true,
    expectedTCP: value.expectedTCP === true,
    peer: state(value.peer, ["new", "connecting", "connected", "disconnected", "failed", "closed"]),
    ice: state(value.ice, ["new", "checking", "connected", "completed", "disconnected", "failed", "closed"]),
    dtls: state(value.dtls, ["new", "connecting", "connected", "closed", "failed"]),
    poll: Number.isInteger(value.poll) && value.poll >= 200 && value.poll <= 599 ? value.poll : null,
    ...(Number.isInteger(value.pollError) && (value.pollError === 0 || value.pollError >= 400 && value.pollError <= 599) &&
      errorSources.includes(value.pollErrorSource) ? { pollError: value.pollError, pollErrorSource: value.pollErrorSource } : {}),
  };
}

function sha256(value) {
  return createHash("sha256").update(value).digest("hex");
}

function checkInstalledPin(pin, origin) {
  return new Promise((resolve, reject) => {
    const socket = connect({ host: "127.0.0.1", port: Number(new URL(origin).port), servername: "localhost", rejectUnauthorized: false });
    socket.setTimeout(2500, () => socket.destroy(new Error("Installed Tenant HTTPS preflight timed out")));
    socket.once("error", reject);
    socket.once("secureConnect", () => {
      try {
        assert.equal(publicKeyPin(socket), pin, "Installed Tenant HTTPS SPKI pin matched");
        resolve();
      } catch (error) {
        reject(error);
      } finally {
        socket.destroy();
      }
    });
  });
}

function validateConfig(config) {
  assert.ok(config && typeof config.certPin === "string" && config.certPin.length === 44 && /^[A-Za-z0-9+/]{43}=$/.test(config.certPin),
    "The installed Tenant workspace requires its exact public SPKI pin");
  assert.ok(typeof config.tenantSlug === "string" && config.tenantSlug.length === 32 && /^callback332-[a-f0-9]{20}$/.test(config.tenantSlug) &&
    typeof config.email === "string" && config.email.trim() === config.email && /^[a-z0-9._%+-]+@example\.invalid$/.test(config.email) &&
    typeof config.password === "string" && config.password.length >= 12 && config.password.length <= 256 &&
    exactId(config.agentId) && exactId(config.interactionId), "Expected the exact synthetic tenant, Agent and callback interaction");
  assert.ok(config.chromePath === undefined ||
    (typeof config.chromePath === "string" && config.chromePath.trim() === config.chromePath && /^[a-z]:[\\/].*[\\/]chrome\.exe$/i.test(config.chromePath)),
    "Expected an absolute local Chrome executable path");
  assert.ok(config.withSibling === undefined || typeof config.withSibling === "boolean");
  const { replacementScope, tenantId = originalTenantId, queueId = originalQueueId } = config;
  if (config.disposable === true) {
    assert.ok(replacementScope === undefined && exactId(tenantId) && tenantId !== originalTenantId &&
      exactId(queueId) && queueId !== originalQueueId, "Disposable Call Later requires an independent synthetic tenant and queue");
  } else if (replacementScope === undefined) {
    assert.ok(tenantId === originalTenantId && queueId === originalQueueId, "Expected the original installed acceptance scope");
  } else {
    assert.ok(typeof replacementScope === "string" && replacementScope.length === 10 &&
      /^[a-f0-9]{10}$/.test(replacementScope) && config.tenantSlug.startsWith("callback332-" + replacementScope) &&
      exactId(tenantId) && tenantId !== originalTenantId && exactId(queueId) && queueId !== originalQueueId,
    "Expected an explicitly bound replacement tenant and queue");
  }
  return { tenantId, queueId };
}

async function openInstalledPhysicalBrowser(config) {
  const { tenantId, queueId } = validateConfig(config);
  const origin = config.disposable === true ? disposableOrigin : installedOrigin;
  await checkInstalledPin(config.certPin, origin);
  const sessions = [];
  let closed;
  const close = () => {
    closed ??= Promise.allSettled(sessions.map(async session => {
      try {
        const response = await session.api('/api/logout', {});
        assert.ok(response.code === 200 || response.code === 401, 'The exact synthetic Chrome session signed out');
      } finally {
        await session.close();
      }
    })).then(results => {
      assert.ok(results.every(result => result.status === "fulfilled"), "Installed Chrome session cleanup completed");
    });
    return closed;
  };
  const signIn = async () => {
    const session = await browser(config.certPin, config.tenantSlug, "installed-physical", {
      origin, chromePath: config.chromePath, email: config.email, password: config.password, observeICE: config.observeICE === true,
    });
    sessions.push(session);
    const read = await session.api("/api/session");
    assert.ok(read.code === 200 && read.body?.tenantId === tenantId && read.body.tenantSlug === config.tenantSlug &&
      read.body.userId === config.agentId && read.body.email === config.email && read.body.role === "agent",
    "Chrome signed in as the exact installed synthetic Agent");
    const token = await session.exactCookie();
    assert.ok(typeof token === "string" && token.length === tenantId.length + 44 && token.startsWith(tenantId + ".") &&
      /^[A-Za-z0-9_-]{43}$/.test(token.slice(tenantId.length + 1)), "Chrome has the exact secure HttpOnly Tenant session");
    return { session, fingerprint: sha256(token) };
  };

  try {
    const { session: owner, fingerprint } = await signIn();
    const other = config.withSibling === false ? null : await signIn();
    const sibling = other?.session;
    if (other) assert.ok(other.fingerprint !== fingerprint, "Independent Chrome windows use distinct sessions for the same Agent");

    let phase = "signed-in";
    let offer;
    let paused;
    let originalReserve;
    let cutoff;
    let held;
    let browserScope;
    let connected;
    let endReceipt;

    const begin = (expected, pending) => {
      assert.ok(!closed && phase === expected, `Browser action requires ${expected}`);
      phase = pending;
    };
    const scoped = async () => {
      const token = await owner.exactCookie();
      assert.ok(typeof token === "string" && sha256(token) === fingerprint, "Browser retained the original signed-in owner session");
      for (const session of sessions) {
        assert.ok(session.network.every(value => value === "about:blank" || new URL(value).origin === origin),
          "Chrome requests remained inside the installed Tenant workspace origin");
      }
    };
    const remaining = (limit, deadline = offer?.offerExpiresAt) => {
      const budget = Math.floor(Math.min(limit, Date.parse(deadline) - Date.now(), cutoff - performance.now()));
      assert.ok(budget > 0, "The original callback deadline is still open");
      return budget;
    };
    const readReservation = async () => {
      const response = await owner.api(reservationPath);
      assert.equal(response.code, 200, "Installed reservation read used the signed-in owner");
      return response.body?.reservation;
    };
    const actions = path => owner.evaluate(`(callbackIntentProbe.actions ?? []).filter(action => action.path === ${JSON.stringify(path)})`);
    const firstAction = (path, index, label, budget) => until(async () => {
      const observed = await actions(path);
      assert.ok(observed.length <= index + 1, `One original keyboard request for ${label}`);
      return Number.isInteger(observed[index]?.code) && observed[index];
    }, label, budget);

    async function pauseReserve() {
      begin("signed-in", "offering");
      await scoped();
      const toggle = "#toggle-availability";
      await until(() => owner.visible(`${toggle}:enabled`), "Agent availability control");
      const availability = () => owner.evaluate('document.querySelector("#availability-status")?.textContent');
      if (await availability() === "Unavailable") await owner.press(toggle);
      await until(async () => await availability() === "Available", "Installed synthetic Agent is available");
      assert.ok(!(await readReservation()), "The owner starts without a held callback");
      await until(() => owner.visible(`${nextControl}:enabled`), "Keyboard Next is available");
      await owner.press(nextControl);
      await until(() => owner.visible(`${reserveControl}:enabled`), "Keyboard Reserve is available");
      const view = await owner.api("/api/agent");
      offer = view.body?.callbackOffer;
      assert.ok(view.code === 200 && offer?.id === config.interactionId && offer.channel === "callback" &&
        offer.state === "callback_offered" && exactRevision(offer.revision) &&
        Date.parse(offer.offerExpiresAt) > Date.now(), "The installed Agent received the exact callback offer");
      cutoff = performance.now() + Date.parse(offer.offerExpiresAt) - Date.now();
      paused = await owner.pausePost(reservePath, () => owner.press(reserveControl));
      const { requestId, interactionId, revision } = paused.payload;
      assert.ok(exactId(requestId) && interactionId === offer.id && revision === offer.revision,
        "Keyboard Reserve captured the original callback scope and request ID");
      remaining(1);
      originalReserve = { requestId, interactionId, revision, offerDeadline: offer.offerExpiresAt, sessionFingerprint: fingerprint };
      phase = "reserve-paused";
      return { ...originalReserve };
    }

    async function releaseReserve() {
      begin("reserve-paused", "reserving");
      remaining(1);
      await paused.release();
      held = await until(async () => {
        const value = await readReservation();
        return value?.state === "reserved" && value;
      }, "The original keyboard reservation committed", remaining(4500));
      assert.ok(exactId(held.attemptId) && held.interactionId === originalReserve.interactionId &&
        held.deadline === originalReserve.offerDeadline, "Reservation retained the original offer interaction and cutoff");
      if (sibling) {
        const foreign = await sibling.api(reservationPath);
        assert.ok(foreign.code === 200 && foreign.body?.reservation === null, "A second signed-in session does not own this callback");
      }
      phase = "reserved";
      return { attemptId: held.attemptId, interactionId: held.interactionId, revision: originalReserve.revision + 1, deadline: held.deadline };
    }

    async function connectAfterPromotion() {
      begin("reserved", "connecting");
      await scoped();
      const matches = reserved => reserved?.attemptId === held.attemptId && reserved.interactionId === held.interactionId &&
        reserved.deadline === held.deadline && reserved.browser?.revision === originalReserve.revision + 1;
      await until(async () => {
        const promoted = await readReservation();
        return matches(promoted) && promoted.state === "reserved" && promoted.browser.active === true &&
          !promoted.browser.requestId;
      }, "The installed API exposes the original promoted live Browser reservation", remaining(4500, held.deadline));
      remaining(1, held.deadline);
      await owner.evaluate("refreshAgent()");
      const original = { attemptId: held.attemptId, interactionId: held.interactionId,
        deadline: held.deadline, revision: originalReserve.revision + 1 };
      await until(() => owner.evaluate(`(() => {
        const expected = ${JSON.stringify(original)};
        const rendered = callbackBrowserReservation();
        const control = document.querySelector(${JSON.stringify(connectControl)});
        return !!(rendered?.attemptId === expected.attemptId && rendered.interactionId === expected.interactionId &&
          rendered.deadline === expected.deadline && rendered.browser.revision === expected.revision &&
          rendered.browser.active === true && !rendered.browser.requestId &&
          control?.getClientRects().length && !control.disabled);
      })()`),
        "The original Agent snapshot renders keyboard Connect", remaining(2200, held.deadline));
      remaining(1, held.deadline);
      const start = await owner.pausePost(startPath, () => owner.press(connectControl));
      let attemptId, interactionId, requestId, revision, sdp;
      try {
        assert.ok(start.payload && Object.keys(start.payload).sort().join("|") === "attemptId|interactionId|requestId|revision|sdp",
          "Original keyboard Connect produced the expected request fields");
        ({ attemptId, interactionId, requestId, revision, sdp } = start.payload);
        assert.ok(attemptId === held.attemptId && interactionId === held.interactionId && exactId(requestId) &&
          requestId !== originalReserve.requestId && revision === originalReserve.revision + 1 &&
          typeof sdp === "string" && /(?:^|\r?\n)a=rtpmap:0 PCMU\/8000(?:\r?\n|$)/i.test(sdp) &&
          !/(?:^|\r?\n)a=candidate:/.test(sdp), "Original keyboard Connect produced one scoped, candidate-free PCMU offer");
        await scoped();
        remaining(1, held.deadline);
        await start.release();
      } catch (error) {
        await start.abort().catch(() => {});
        throw error;
      }
      const bound = await until(async () => {
        const value = await readReservation();
        return matches(value) && value.browser.active === true && value.browser.requestId === requestId && value;
      }, "Installed API confirmed the exact original Browser binding", remaining(4200, held.deadline));
      remaining(1, held.deadline);
      assert.ok(bound.state === "reserved", "Browser binding left the original live reservation held for workers");
      browserScope = { attemptId, interactionId, requestId, revision };
      const acknowledged = { ...browserScope, deadline: held.deadline };
      await until(() => owner.evaluate(`(() => {
        const expected = ${JSON.stringify(acknowledged)};
        const attempt = callbackBrowserAttempt;
        const peer = window.callbackIntentPeer;
        return !!(attempt?.session === session && attempt.attemptId === expected.attemptId &&
          attempt.interactionId === expected.interactionId && attempt.requestId === expected.requestId &&
          attempt.revision === expected.revision && attempt.deadline === expected.deadline &&
          attempt.active && attempt.confirmed && peer && attempt.peer === peer &&
          (peer.connectionState === "new" || peer.connectionState === "connecting") &&
          window.callbackIntentProbe?.peers === 1);
      })()`), "The original Chrome peer acknowledged its live Platform offer", remaining(2200, held.deadline));
      await scoped();
      remaining(1, held.deadline);
      phase = "bound";
      return { ...browserScope, deadline: held.deadline, offerSha256: sha256(sdp) };
    }

    const originalIceOwner = `(attempt, peer) => {
      const expected = ${JSON.stringify({ agent: config.agentId })};
      const scope = window.callbackIntentProbe;
      return !!(attempt && peer && attempt.peer === peer && attempt.session === session &&
        attempt.confirmed && attempt.active && scope?.peers === 1 && session?.userId === expected.agent);
    }`;

    async function prepareIceOwner() {
      assert.ok(config.observeICE === true && phase === "bound");
      remaining(1, held.deadline);
      await owner.foreground();
      await scoped();
      assert.ok(await owner.evaluate(`(() => {
        const a = callbackBrowserAttempt;
        const expected = ${JSON.stringify(browserScope)};
        return (${originalIceOwner})(a, window.callbackIntentPeer) && a.attemptId === expected.attemptId &&
          a.requestId === expected.requestId && a.revision === expected.revision;
      })()`), "The foreground page retained the original confirmed Chrome peer");
      remaining(1, held.deadline);
    }

    async function readIceDiagnostic() {
      if (config.observeICE !== true || !browserScope) return;
      const result = await owner.evaluate(`(async () => {
        const probe = window.callbackIntentProbe;
        const peer = window.callbackIntentPeer;
        const a = callbackBrowserAttempt;
        const expected = ${JSON.stringify(browserScope)};
        const history = (window.callbackPickupDiagnostics ?? []).slice(-30);
        const polls = history.filter(item => Number.isInteger(item.poll));
        const includePollError = ${['332dec13fd', '332dec13fe', '332dec13ff'].includes(config.replacementScope)};
        const pollError = includePollError ? history.find(item => {
          const status = item.poll ?? (item.path === "poll" ? item.status : undefined);
          return (Number.isInteger(status) && status >= 400 && status <= 599) ||
            (item.path === "poll" && ["AbortError", "TypeError"].includes(item.error));
        }) : undefined;
        const mediaAnswer = polls.some(item => item.answer && item.source === "media");
        const snapshotAnswer = polls.some(item => item.answer && item.source === "snapshot");
        const close = history.find(item => Array.isArray(item.route))?.route?.join(" ");
        const closedBy = close?.includes("pollCallbackBrowserMedia") ? "media" : close?.includes("syncAgentCallback") ? "snapshot" :
          close?.includes("welcome") ? "sign-out" : close ? "other" : "none";
        const stats = await peer?.getStats().catch(() => null);
        const transport = stats && [...stats.values()].find(report => report.type === "transport");
        const pair = stats?.get(transport?.selectedCandidatePairId);
        const remote = stats?.get(pair?.remoteCandidateId);
        return { sameOwner: (${originalIceOwner})(a, peer) && a.attemptId === expected.attemptId && a.requestId === expected.requestId,
          peerCount: probe?.peers, answerCount: probe?.answers, answerSeen: polls.some(item => item.answer),
          answerVia: mediaAnswer ? (snapshotAnswer ? "both" : "media") : (snapshotAnswer ? "snapshot" : "neither"), closedBy,
          answerApplied: peer?.remoteDescription?.type === "answer", readySeen: polls.some(item => item.ready),
          expectedTCP: pair?.state === "succeeded" && stats?.get(pair.localCandidateId)?.protocol === "tcp" &&
            remote?.protocol === "tcp" && remote.address === "127.0.0.1" && remote.port === 28572,
          peer: peer?.connectionState, ice: peer?.iceConnectionState, dtls: transport?.dtlsState, poll: polls.at(-1)?.poll,
          pollError: pollError ? (pollError.poll ?? pollError.status ?? 0) : undefined,
          pollErrorSource: pollError ? (["media", "snapshot"].includes(pollError.source) ? pollError.source : "other") : undefined };
      })()`);
      return safeInstalledICEDiagnostic(result);
    }

    async function verifyMedia() {
      begin("bound", "verifying-media");
      const observed = () => owner.evaluate(`(async () => {
        const attempt = callbackBrowserAttempt;
        const peer = window.callbackIntentPeer;
        const probe = window.callbackIntentProbe;
        if (!attempt || !peer || attempt.peer !== peer || window.stationQA.peer !== peer ||
            peer.connectionState !== "connected" || probe.peers !== 1 || probe.offers !== 1 || probe.media !== 1 ||
            probe.localDescriptions !== 1 || probe.answers !== 1 || probe.starts.length !== 1) return null;
        const stats = await peer.getStats();
        const transport = [...stats.values()].find(report => report.type === "transport" && report.selectedCandidatePairId);
        const pair = stats.get(transport?.selectedCandidatePairId);
        const local = stats.get(pair?.localCandidateId);
        const remote = stats.get(pair?.remoteCandidateId);
        const outbound = [...stats.values()].find(report => report.type === "outbound-rtp" &&
          (report.kind ?? report.mediaType) === "audio");
        if (transport?.dtlsState !== "connected" || pair?.state !== "succeeded" || local?.protocol !== "tcp" ||
            remote?.protocol !== "tcp" || remote.address !== "127.0.0.1" || remote.port !== 28572 ||
            stats.get(outbound?.codecId)?.mimeType?.toLowerCase() !== "audio/pcmu") return null;
        return { attemptId: attempt.attemptId, requestId: attempt.requestId, sent: outbound.packetsSent,
          pair: pair.id, transport: transport.id, readyUntil: attempt.readyUntil,
          connectedUntil: attempt.connectedUntil, leaseId: attempt.connectedLeaseId };
      })()`);
      const first = await until(async () => {
        const state = await observed();
        return state?.attemptId === held.attemptId && state.requestId === browserScope.requestId &&
          Number.isSafeInteger(state.sent) && exactId(state.leaseId) && state;
      }, "One original PCMU peer with an installed connected lease", remaining(10000, held.deadline));
      assert.ok(Date.parse(first.readyUntil) < Date.parse(first.connectedUntil) &&
        Date.parse(first.connectedUntil) <= Date.parse(held.deadline), "Connected lease extends the original readiness within the held deadline");
      const heard = await until(async () => {
        const sample = await sampleJoinedAudio(owner);
        return sample?.matched && sample.delta >= 12 && sample.codec?.toLowerCase() === "audio/pcmu" && sample;
      }, "Original Chrome decoded the reciprocal recipient tone over PCMU", remaining(4400, first.connectedUntil));
      const last = await observed();
      assert.ok(last?.pair === first.pair && last.transport === first.transport && last.leaseId === first.leaseId &&
        last.readyUntil === first.readyUntil && last.connectedUntil === first.connectedUntil && last.sent >= first.sent + 12,
      "The same DTLS/ICE peer advanced outgoing PCMU while receiving reciprocal PCMU");
      const live = await readReservation();
      assert.ok(live?.attemptId === held.attemptId && live.interactionId === held.interactionId && live.state === "connected" &&
        live.browser?.active === true && live.browser.revision === browserScope.revision && live.browser.endSupported === true,
      "The original Agent owns the authoritative connected callback and End action");
      if (sibling) assert.equal((await sibling.api(pollPath, browserScope)).code, 404, "The concurrent Agent session cannot read this Browser lease");
      connected = first;
      phase = "connected";
      return { attemptId: held.attemptId, requestId: browserScope.requestId, connectedLeaseId: first.leaseId,
        readyUntil: first.readyUntil, connectedUntil: first.connectedUntil, outboundPackets: last.sent - first.sent, inboundPackets: heard.delta,
        recipientToneRatioDB: heard.ratioDB };
    }

    async function end() {
      begin("connected", "ending");
      const nonce = (await actions(endPath)).length;
      assert.equal(nonce, 0, "No End has been submitted from this Browser");
      await until(() => owner.visible(`${endControl}:enabled`), "Keyboard End is available", remaining(1800, connected.connectedUntil));
      await owner.press(endControl);
      const actual = await firstAction(endPath, 0, "Original keyboard End committed", remaining(3900, connected.connectedUntil));
      const input = actual.payload;
      assert.ok(input.attemptId === held.attemptId && input.interactionId === held.interactionId &&
        input.pickupRevision === browserScope.revision + 1 && exactId(input.requestId) &&
        input.requestId !== originalReserve.requestId && input.requestId !== browserScope.requestId &&
        actual.code === 200 && actual.outcome === "stored" && actual.state === "end_requested" && actual.revision === input.pickupRevision,
      "The original keyboard End committed the exact pickup request once");
      const replay = await owner.api(endPath, input);
      assert.deepEqual(replay, { code: 200, body: { outcome: "replayed" } }, "The exact End request replays its redacted outcome");
      endReceipt = { ...input, outcome: "stored", replay: "replayed" };
      phase = "ended";
      return { ...endReceipt };
    }

    async function complete({ dispositionId, onStored } = {}) {
      begin("ended", "completing");
      const wrap = await until(async () => {
        const snapshot = await owner.api("/api/agent");
        const value = snapshot.body?.callbackWrap;
        return snapshot.code === 200 && snapshot.body.callbackReserved === true && !snapshot.body.work &&
          value?.attemptId === held.attemptId && value.interactionId === held.interactionId &&
          value.queueId === queueId && value.state === "callback_wrap_up" && exactRevision(value.revision) && value;
      }, "Original callback entered installed Wrap-up", 12000);
      await owner.evaluate("refreshAgent()");
      await until(() => owner.evaluate(`(() => {
        const work = agentSnapshot?.work;
        return !!(work?.id === ${JSON.stringify(held.interactionId)} && work.callbackAttemptId === ${JSON.stringify(held.attemptId)} &&
          work.queueId === ${JSON.stringify(queueId)} && work.state === "wrap_up" && work.revision === ${wrap.revision});
      })()`), "The original Agent snapshot renders the exact Wrap-up", 3500);
      await until(() => owner.evaluate('callbackIntentPeer.connectionState === "closed" && callbackIntentProbe.peers === 1'),
        "The original Chrome peer closed before ordinary Complete", 3500);
      assert.ok(Array.isArray(wrap.dispositions), "Wrap-up dispositions came from the installed Agent view");
      if (dispositionId === undefined && wrap.dispositions.length === 1) dispositionId = wrap.dispositions[0].id;
      assert.ok(validDisposition(dispositionId) && wrap.dispositions.some(value => value.id === dispositionId),
        "Select one actual configured disposition for the original callback");
      assert.equal((await actions(completePath)).length, 0, "No Complete has been submitted from this Browser");
      await until(() => owner.visible(`${completeControl}:enabled`), "Ordinary Complete is available");
      await owner.chooseOption("#work-disposition", dispositionId);
      await owner.press(completeControl);
      const actual = await firstAction(completePath, 0, "Original ordinary Complete committed", 4300);
      const input = actual.payload;
      assert.ok(input.id === held.interactionId && input.attemptId === held.attemptId && input.revision === wrap.revision &&
        input.dispositionId === dispositionId && exactId(input.requestId) && input.requestId !== endReceipt.requestId &&
        input.requestId !== originalReserve.requestId && input.requestId !== browserScope.requestId &&
        actual.code === 200 && actual.outcome === "stored" && actual.revision === input.revision + 1 && !actual.callbackReserved,
      "Ordinary keyboard Complete committed the real Wrap-up disposition once");
      onStored?.({ requestId: input.requestId, completedRevision: actual.revision });
      const replay = await owner.api(completePath, input);
      assert.ok(replay.code === 200 && replay.body?.callbackCompletion?.outcome === "replayed" &&
        replay.body.callbackCompletion.interactionId === held.interactionId && replay.body.callbackCompletion.revision === actual.revision &&
        replay.body.callbackCompletion.disposition?.id === dispositionId && replay.body.callbackReserved !== true,
      "The exact Complete replays its committed disposition and released capacity");
      phase = "completed";
      return { ...input, completedRevision: actual.revision, outcome: "stored", replay: "replayed" };
    }

    async function next({ expectedNextInteractionId } = {}) {
      begin("completed", "requesting-next");
      if (expectedNextInteractionId !== undefined) assert.ok(exactId(expectedNextInteractionId) &&
        expectedNextInteractionId !== held.interactionId, "Expected ordinary follow-on is distinct from the completed callback");
      const before = (await actions(nextPath)).length;
      await until(() => owner.visible(`${nextControl}:enabled`), "Ordinary Next is available after completion");
      await owner.press(nextControl);
      const after = await firstAction(nextPath, before, "The post-Complete keyboard Next returned", 4500);
      assert.ok(after.code === 200 && !after.callbackReserved && !after.callbackOffered,
        "Post-Complete Next releases the old reservation without selecting another callback");
      if (after.work) {
        assert.ok(exactId(after.work.id) && after.work.id !== held.interactionId && after.work.state === "offered" &&
          after.work.channel !== "callback" && (!expectedNextInteractionId || after.work.id === expectedNextInteractionId),
        "Post-Complete Next offered the expected ordinary interaction");
      } else {
        assert.ok(!expectedNextInteractionId, "The expected ordinary interaction must be offered");
      }
      await scoped();
      phase = "finished";
      return { state: after.work ? "offered" : "idle", interactionId: after.work?.id ?? null };
    }

    async function callLater({ onStored } = {}) {
      begin("ended", "deferring");
      assert.ok(sibling, "Call Later qualification needs two independent signed-in Agent sessions");
      const wrap = await until(async () => {
        const snapshot = await owner.api("/api/agent");
        const value = snapshot.body?.callbackWrap;
        return snapshot.code === 200 && snapshot.body.callbackReserved === true && !snapshot.body.work &&
          value?.attemptId === held.attemptId && value.interactionId === held.interactionId && value.queueId === queueId &&
          value.state === "callback_wrap_up" && exactRevision(value.revision) && value.callLater && value;
      }, "Exact physical Wrap-up offers Call Later", 12000);
      const delay = wrap.callLater.delayMinutes;
      assert.ok(Number.isSafeInteger(delay) && delay >= 1 && delay <= 10080, "Call Later supplied the configured delay");
      await owner.evaluate("refreshAgent()");
      if (!config.disposable) {
        await until(() => owner.evaluate('callbackIntentPeer.connectionState === "closed" && callbackIntentProbe.peers === 1'),
          "Original Chrome peer is closed before Call Later", 3500);
      }
      const control = '[data-action="call-later"]:enabled';
      const retry = '#work-call-later-retry:enabled';
      await until(() => owner.visible(control), "Keyboard Call Later is available", 3500);
      assert.equal(await owner.evaluate(`document.querySelector(${JSON.stringify(control)})?.textContent`),
        `Call later (${delay} ${delay === 1 ? "minute" : "minutes"})`);
      assert.equal((await actions(callLaterPath)).length, 0, "No earlier Call Later entered this Chrome session");
      await owner.evaluate("callbackIntentProbe.dropCallLaterReply = true");
      await owner.press(control);
      const stored = await firstAction(callLaterPath, 0, "Original keyboard Call Later committed", 4500);
      const input = stored.payload;
      assert.ok(input.interactionId === held.interactionId && input.attemptId === held.attemptId &&
        input.wrapRevision === wrap.revision && exactId(input.requestId) && input.requestId !== endReceipt?.requestId &&
        stored.code === 200 && stored.outcome === "stored" && stored.revision === wrap.revision + 1 &&
        stored.interactionId === input.interactionId && Date.parse(stored.dueAt) - Date.parse(stored.deferredAt) === delay * 60000,
      "Original Call Later returned the exact attempt, a new revision and the full policy delay");
      await onStored?.({ requestId: input.requestId, revision: stored.revision, dueAt: stored.dueAt });
      assert.equal((await sibling.api(callLaterPath, input)).code, 404, "A sibling session cannot replay the original action");
      assert.equal(await owner.rejectWrongOrigin(callLaterPath, input), 403, "Wrong Origin cannot replay the original action");
      await owner.evaluate("refreshAgent()");
      await until(() => owner.evaluate('!agentSnapshot?.callbackReserved && !agentSnapshot?.work?.callbackAttemptId'),
        "Refresh reads released callback capacity", 3500);
      await until(() => owner.visible(retry), "Original lost acknowledgment remains retryable after refresh", 3500);
      await owner.press(retry);
      const replay = await firstAction(callLaterPath, 1, "Original keyboard Call Later replay returned", 4500);
      assert.deepEqual(replay.payload, input, "Keyboard retry reused the entire original Call Later request");
      assert.ok(replay.code === 200 && replay.outcome === "replayed" && replay.interactionId === stored.interactionId &&
        replay.revision === stored.revision && replay.dueAt === stored.dueAt && replay.deferredAt === stored.deferredAt,
      "Keyboard retry returned the original revision and timestamps");
      await scoped();
      phase = "deferred";
      return { requestId: input.requestId, revision: stored.revision, dueAt: stored.dueAt, replay: "replayed" };
    }

    async function callLaterFromDisposableWrap({ attemptId, onStored }) {
      assert.ok(config.disposable === true && phase === "signed-in" && exactId(attemptId),
        "Fixture Wrap-up can only be attached on the disposable HTTPS origin");
      held = { attemptId, interactionId: config.interactionId };
      phase = "ended";
      return callLater({ onStored });
    }

    async function unavailableAfterNoAnswer() {
      assert.ok(config.replacementScope === '333dec1611' && phase === 'bound');
      await scoped();
      await owner.evaluate('refreshAgent()');
      await until(() => owner.evaluate('!agentSnapshot?.callbackReserved && !agentSnapshot?.work?.callbackAttemptId'),
        'The original no-answer reservation released Agent capacity', 4000);
      const toggle = '#toggle-availability';
      const availability = () => owner.evaluate('document.querySelector("#availability-status")?.textContent');
      if (await availability() === 'Available') {
        await until(() => owner.visible(`${toggle}:enabled`), 'The exact Agent availability control is enabled', 3000);
        await owner.press(toggle);
      }
      await until(async () => await availability() === 'Unavailable', 'The original Agent is unavailable before the callback is due', 3000);
      phase = 'no-answer-closed';
    }

    const completeAndNext = async (options = {}) => {
      const completion = await complete(options);
      const expectedNextInteractionId = await options.expectedNextInteractionId;
      return { ...completion, next: await next({ expectedNextInteractionId }) };
    };
    return { pauseReserve, releaseReserve, connectAfterPromotion, prepareIceOwner, readIceDiagnostic,
      verifyMedia, end, complete, next, completeAndNext, callLater, callLaterFromDisposableWrap, unavailableAfterNoAnswer, close };
  } catch (error) {
    await close();
    throw error;
  }
}

module.exports = { openInstalledPhysicalBrowser, safeInstalledICEDiagnostic };
