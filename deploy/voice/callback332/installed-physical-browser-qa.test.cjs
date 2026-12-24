'use strict';

const assert = require('node:assert/strict');
const { createHash } = require('node:crypto');
const { EventEmitter } = require('node:events');
const { readFileSync } = require('node:fs');
const { resolve } = require('node:path');
const { test } = require('node:test');
const vm = require('node:vm');
const { safeInstalledICEDiagnostic } = require('./installed-physical-browser-qa.cjs');

const app = readFileSync(resolve(__dirname, '../../../cmd/platform/web/app.js'), 'utf8');
const helper = readFileSync(resolve(__dirname, 'installed-physical-browser-qa.cjs'), 'utf8');
const installed = readFileSync(resolve(__dirname, 'installed-physical-acceptance.cjs'), 'utf8');
const tenant = 'f5bbc6f9-e004-477e-8953-0788632f00cc';
const tenantSlug = 'callback332-0123456789abcdefabcd';
const id = digit => '01234567-89ab-cdef-8123-' + String(digit).padStart(12, '0');
const reservationPath = '/api/agent/voice/callback/reservation';

test('Call Later retains the original keyboard request after a committed reply is discarded and the Wrap-up disappears', async () => {
  const held = { interactionId: id(1), attemptId: id(2) };
  const queueId = id(3);
  const payload = { ...held, wrapRevision: 5, requestId: id(4) };
  const dueAt = '2026-12-16T15:01:00.000Z';
  const stored = { code: 200, outcome: 'stored', payload, revision: 6, interactionId: held.interactionId,
    deferredAt: '2026-12-16T15:00:00.000Z', dueAt };
  const events = [];
  const callLaterPath = '/api/agent/voice/callback/call-later';
  const context = vm.createContext({
    assert, held, queueId, callLaterPath, config: {}, exactRevision: Number.isSafeInteger, exactId: value => value === payload.requestId,
    endReceipt: { requestId: id(5) }, phase: 'ended',
    begin(from, to) { assert.equal(from, 'ended'); assert.equal(to, 'deferring'); },
    async until(check, label) { const value = await check(); assert.ok(value, label); return value; },
    async actions() { return []; },
    async firstAction(path, position) {
      assert.equal(path, callLaterPath);
      if (position === 0) return stored;
      assert.equal(position, 1);
      assert.ok(events.includes('#work-call-later-retry:enabled'));
      return { ...stored, outcome: 'replayed' };
    },
    async scoped() { events.push('owner scope unchanged'); },
    owner: {
      async api(path) {
        assert.equal(path, '/api/agent');
        return { code: 200, body: { callbackReserved: true, callbackWrap: {
          ...held, queueId, state: 'callback_wrap_up', revision: 5, callLater: { delayMinutes: 1 },
        } } };
      },
      async evaluate(expression) {
        if (expression.includes('querySelector')) return 'Call later (1 minute)';
        if (expression === 'refreshAgent()' || expression.includes('dropCallLaterReply')) events.push(expression);
        return true;
      },
      async visible() { return true; },
      async press(selector) { events.push(selector); },
      async rejectWrongOrigin(path, actual) { assert.equal(path, callLaterPath); assert.deepEqual(actual, payload); return 403; },
    },
    sibling: { async api(path, actual) { assert.equal(path, callLaterPath); assert.deepEqual(actual, payload); return { code: 404 }; } },
  });
  const start = helper.indexOf('    async function callLater(');
  const end = helper.indexOf('    const completeAndNext', start);
  vm.runInContext(helper.slice(start, end), context);
  const result = await context.callLater({ onStored(receipt) {
    assert.equal(receipt.requestId, payload.requestId);
    assert.equal(receipt.dueAt, dueAt);
    events.push('independent durable confirmation');
  } });
  assert.deepEqual(events, ['refreshAgent()', 'callbackIntentProbe.dropCallLaterReply = true', '[data-action="call-later"]:enabled',
    'independent durable confirmation', 'refreshAgent()', '#work-call-later-retry:enabled', 'owner scope unchanged']);
  assert.equal(result.requestId, payload.requestId);
  assert.equal(result.replay, 'replayed');
});

for (const scenario of ['complete', 'call-later', 'call-later after terminal output loss']) test(`Native Wrap-up gates ${scenario}`, async () => {
  const lostOutput = scenario !== 'complete' && scenario !== 'call-later';
  const mode = lostOutput ? 'call-later' : scenario;
  const calls = [];
  const now = Date.now();
  const cutoff = now + 4000;
  const worker = { attempt: id(3), deadline: new Date(now + 8000).toISOString() };
  const target = { scope: { tenant: id(1), runtime: id(2) }, pins: { endLeaf: 'end', terminalReportLeaf: 'report', terminalWrapLeaf: 'wrap' } };
  const signerDigest = 'a'.repeat(64);
  const endRequest = id(4);
  const projected = '{"authorized":"pickup"}';
  let closeProject;
  const projectClosed = new Promise(resolve => { closeProject = resolve; });
  let enterAudit;
  const auditing = new Promise(resolve => { enterAudit = resolve; });
  const actors = new Map([
    ['pickupNative', { lines: { next: async () => 'native bundle' }, closed: Promise.resolve() }],
    ['pickupProject', { name: 'pickupProject', closed: projectClosed, input: { end(frame) {
      assert.equal(frame, String(cutoff) + '\n');
      assert.ok(calls.includes('station_media') && calls.includes('recipient_media'));
      calls.push('project release');
    } }, lines: { next: async () => calls.includes('project gate') ? 'stored' :
      (calls.push('project gate'), 'STATION_PICKUP_PROJECT_RELEASE_ACCEPTED') } }],
    ['browser', { name: 'station_media' }], ['recipientReader', { name: 'recipient_media' }],
    ['custodyWriter', { name: 'custody' }],
  ]);
  const markers = {
    pickupProject: ['STATION_PICKUP_PROJECT_WAITING'],
    station_media: ['STATION_PHYSICAL_PICKUP_MEDIA_ACK ' + worker.attempt + ' station_media ' + signerDigest],
    recipient_media: ['STATION_PHYSICAL_PICKUP_MEDIA_ACK ' + worker.attempt + ' recipient_media ' + signerDigest],
    connected: ['STATION_PHYSICAL_CONNECTED_WAITING', 'STATION_PHYSICAL_CONNECTED_CONFIRMED ' + worker.attempt + ' ' + id(6) + ' stored'],
    custody: ['STATION_PHYSICAL_TERMINAL_V6_ANCHORED ' + worker.attempt + ' ' + signerDigest],
    end: ['STATION_PHYSICAL_END_DISPATCH_FIRST_SCAN_COMPLETE ' + target.scope.tenant + ' ' + target.scope.runtime,
      'STATION_PHYSICAL_END_CLAIM_SPENT ' + worker.attempt + ' ' + endRequest],
    terminal: ['STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_ACK ' + worker.attempt + ' stored ' + signerDigest],
  };
  const ctx = vm.createContext({ check: value => assert.ok(value), Date,
    async marker(actor, pattern) {
      calls.push(actor.name);
      if (lostOutput && actor.name === 'terminal') throw new Error('Original worker output unavailable');
      return pattern.exec(markers[actor.name].shift()) ?? assert.fail('unexpected actor checkpoint');
    },
    async kubectl() { calls.push('grant read'); return 'grant'; },
    async sleep() {},
    sql() { assert.fail('Expected independent readback to own the database query'); },
    async readInstalledPhysicalWrapProof(read, input) {
      assert.ok(lostOutput && typeof read === 'function');
      assert.equal(input.endRequestId, endRequest);
      assert.equal(input.pickup, projected);
      assert.equal(input.terminalWrapLeaf, target.pins.terminalWrapLeaf);
      calls.push('independent terminal proof');
      return { kind: 'verified-installed-terminal', ready: true, digest: signerDigest };
    },
    async waitForInstalledCallLaterResume(read, scope, receipt) {
      assert.equal(typeof read, 'function');
      assert.equal(scope.attempt, worker.attempt);
      assert.equal(scope.tenant, target.scope.tenant);
      assert.equal(scope.runtime, target.scope.runtime);
      assert.equal(scope.terminalDigest, signerDigest);
      assert.equal(receipt.requestId, id(8));
      calls.push('worker resume confirmed');
    },
  });
  const implementation = installed.slice(installed.indexOf('async function finishNative('), installed.indexOf('async function runInstalled('));
  vm.runInContext('let stage;\n' + implementation, ctx);
  const complete = ctx.finishNative({ state: { actors, readyUntil: new Date(cutoff).toISOString(),
    start(name) { calls.push(name + ' launch'); return { name, closed: Promise.resolve(), lines: { next: async () => 'stored' } }; },
  }, current: { pod: { metadata: { name: 'voice pod' } } }, target, worker, custodyPlan: 'custody',
    pickupWriter: {
      async publishNative() { calls.push('native inputs'); return { cutoff, anchorRequest: 'anchor' }; },
      async publishConnected(value) { assert.equal(value.pickup, projected); calls.push('connected publication'); },
    },
    audit: { async read(anchor) { assert.equal(anchor, 'anchor'); calls.push('pickup audit'); enterAudit(); return projected; } },
    completeWriter: async () => calls.push('terminal authorization'),
    async wrapWriter({ terminalAck, terminalProof }) {
      if (lostOutput) assert.ok(!terminalAck && terminalProof.digest === signerDigest);
      else assert.match(terminalAck, new RegExp(signerDigest + '$'));
      return { deadline: Date.now() + 2000 };
    },
    browser: { verifyMedia: async () => 'media',
      async end() { calls.push('keyboard End'); return { requestId: endRequest }; },
      async completeAndNext(value) { assert.equal(value.expectedNextInteractionId, id(7)); calls.push('Complete and Next'); },
      async callLater({ onStored }) {
        calls.push('Call Later');
        await onStored({ requestId: id(8) });
        calls.push('Call Later replay');
        return { requestId: id(8) };
      },
    },
    ...(mode === 'complete' ? {
      async enqueue() { calls.push('ordinary enqueue'); return id(7); },
    } : {
      async onDeferred(receipt, digest) {
        assert.equal(receipt.requestId, id(8));
        assert.equal(digest, signerDigest);
        calls.push('deferred receipt captured');
      },
      resumeScope: { source: id(9) },
    }),
    terminal: mode,
    keepPickupLaneFree: true,
  });
  await auditing;
  assert.ok(calls.includes('connected launch') && calls.includes('grant read'));
  assert.ok(!calls.includes('connected publication') && !calls.includes('end launch') && !calls.includes('ordinary enqueue'));
  closeProject();
  await complete;
  assert.ok(calls.indexOf('connected launch') < calls.indexOf('native inputs'));
  assert.ok(calls.indexOf('pickup audit') < calls.indexOf('connected publication'));
  assert.ok(calls.lastIndexOf('connected') < calls.indexOf('end launch'));
  assert.ok(calls.indexOf('end') < calls.indexOf('keyboard End'));
  if (lostOutput) assert.ok(calls.indexOf('independent terminal proof') < calls.indexOf('wrap launch'));
  if (mode === 'complete') {
    assert.ok(calls.indexOf('keyboard End') < calls.indexOf('ordinary enqueue'));
    assert.ok(calls.indexOf('ordinary enqueue') < calls.indexOf('Complete and Next'));
    assert.ok(!calls.includes('Call Later'));
  } else {
    assert.ok(!calls.includes('ordinary enqueue') && !calls.includes('Complete and Next'));
    assert.ok(calls.indexOf('wrap launch') < calls.indexOf('Call Later'));
    assert.deepEqual(calls.slice(-4), ['Call Later', 'deferred receipt captured', 'Call Later replay', 'worker resume confirmed']);
  }
});

test('installed ICE diagnostics retain only the bounded peer, answer and transport facts', () => {
  assert.deepEqual(safeInstalledICEDiagnostic({ sameOwner: true, peerCount: 1, answerCount: 14, answerSeen: true,
    answerApplied: true, readySeen: false, expectedTCP: true, peer: 'connected', ice: 'completed',
    dtls: 'unexpected-value', poll: 200, rawSDP: 'must never be copied', token: 'must never be copied' }), {
    sameOwner: true, peerCount: 1, answerCount: null, answerSeen: true, answerApplied: true,
    answerVia: 'unavailable', closedBy: 'unavailable',
    readySeen: false, expectedTCP: true, peer: 'connected', ice: 'completed', dtls: 'unavailable', poll: 200,
  });
});

test('installed ICE diagnostics allow only bounded Poll failures and fixed sources', () => {
  for (const pollError of [0, 404, 503]) {
    const evidence = safeInstalledICEDiagnostic({ poll: 200, pollError, pollErrorSource: 'media', raw: 'private' });
    assert.equal(evidence.pollError, pollError);
    assert.equal(evidence.pollErrorSource, 'media');
    assert.equal(evidence.raw, undefined);
  }
  assert.equal(safeInstalledICEDiagnostic({ pollError: 503, pollErrorSource: 'cookie value' }).pollError, undefined);
  assert.equal(safeInstalledICEDiagnostic({ pollError: 200, pollErrorSource: 'media' }).pollError, undefined);
});
const token = tenant + '.' + 'A'.repeat(43);
const pin = 'A'.repeat(43) + '=';
const sdp = 'v=0\r\nm=audio 9 TCP/TLS/RTP/SAVPF 0\r\na=rtpmap:0 PCMU/8000\r\n';

function appBlock(start, end) {
  const first = app.indexOf(start);
  const last = app.indexOf(end, first + start.length);
  assert.ok(first >= 0 && last > first);
  return app.slice(first, last);
}

test('the confirmed original callback peer survives one transient owner Poll before its answer', async () => {
  for (const status of [0, 503]) {
    const events = [];
    const timers = [];
    const attempt = { active: true, confirmed: true, attemptId: id(3), interactionId: id(1), requestId: id(4), revision: 3,
      peer: { async setRemoteDescription(answer) {
        assert.equal(answer.type, 'answer');
        assert.equal(answer.sdp, 'the exact native answer');
        events.push('answer applied');
      } } };
    class RequestError extends Error { constructor(status) { super('transient fetch'); this.status = status; } }
    let polls = 0;
    const context = vm.createContext({
      callbackBrowserAttempt: attempt, RequestError,
      ownsCallbackBrowser: current => current === attempt,
      callbackBrowserMediaRemaining: () => 1000,
      clearTimeout() {},
      setTimeout: (callback, delay) => timers.push({ callback, delay }),
      callbackBrowserReceipt: () => true,
      safeBrowserAnswer: () => true,
      applyCallbackBrowserMediaLease() {},
      async request(path, input) {
        assert.equal(path, '/api/agent/voice/callback/browser/poll');
        assert.equal(input.requestId, attempt.requestId);
        if (++polls === 1) throw new RequestError(status);
        return { answer: 'the exact native answer' };
      },
      closeCallbackBrowserMedia: () => events.push('peer closed'),
      pollAgent() {},
    });
    vm.runInContext(appBlock('async function pollCallbackBrowserMedia(', 'async function connectCallbackBrowser('), context);
    await context.pollCallbackBrowserMedia(attempt);
    assert.deepEqual(events, []);
    assert.equal(timers.shift().delay, 75);
    assert.equal(attempt.pollRetried, true);
    await context.pollCallbackBrowserMedia(attempt);
    assert.deepEqual(events, ['answer applied']);
    assert.equal(attempt.pollRetried, false);
    assert.equal(timers.shift().delay, 250);
  }
});

async function scenario(options = {}) {
  let now = 1000000;
  const base = now;
  const deadline = new Date(base + 6000).toISOString();
  class StageClock extends Date { static now() { return now; } }
  const events = [];
  const offer = { id: id(1), channel: 'callback', state: 'callback_offered', revision: 2, offerExpiresAt: deadline };
  const reserve = { requestId: id(2), interactionId: offer.id, revision: offer.revision };
  const held = { attemptId: id(3), interactionId: offer.id, deadline, state: 'reserved' };
  const start = { ...reserve, attemptId: held.attemptId, requestId: id(4), revision: 3, sdp };
  const promoted = { ...held, browser: { revision: start.revision, active: true } };
  const opt = options;
  const view = Object.hasOwn(opt, 'promoted') ? opt.promoted(promoted) : promoted;
  let server = null;
  let rendered = null;
  let sessions = 0;
  let ownerToken = token;
  const pc = vm.createContext({
    Date: StageClock, document: { hidden: true, querySelector: () => ({ disabled: !!opt.disabled, getClientRects: () => [1] }) },
    session: { role: 'agent', userId: id(9) }, voiceTransferAttempt: null, voiceTransfer: null,
    window: { callbackIntentPeer: { connectionState: 'new' }, callbackIntentProbe: { peers: 1 } }, callbackBrowserAttempt: null,
    callbackReserveAttempt: null, callbackCancelAttempt: null,
    callbackBrowserReservation: () => rendered,
    agentSnapshotPath: () => '/api/agent',
    markAgentStale: () => events.push('stale'),
    renderAgent(data) {
      events.push('rendered');
      rendered = opt.rendered ? opt.rendered(data.callbackReservation) : data.callbackReservation;
    },
    async request(path) {
      events.push('refresh ' + path);
      if (path === '/api/agent') return { callbackReserved: true };
      assert.equal(path, reservationPath);
      if (opt.refreshError) throw Error('hold snapshot unavailable');
      if (opt.expireDuringRefresh) now = base + 6000;
      return { reservation: server };
    },
  });
  vm.runInContext([
    appBlock('function callbackResult(', 'function syncAgentCallback('),
    appBlock('async function loadAgentSnapshot()', 'function changeCallbackReservation('),
    appBlock('async function pollAgent(', '\nwelcome();'),
  ].join('\n'), pc);

  const exported = { exports: {} };
  const stub = {
    publicKeyPin: () => pin,
    async until(probe, stage, budget) {
      // The test runs the actual predicates without depending on wall-clock sleeps.
      assert.ok(budget === undefined || budget > 0);
      for (let i = 0; i < 3; i++) {
        const result = await probe();
        if (result) return result;
      }
      throw Error(stage + ' timed out');
    },
    async browser() {
      const sibling = sessions++ > 0;
      return {
        network: ['about:blank', 'https://localhost:28443/app.js'],
        async close() {},
        async foreground() { events.push(sibling ? 'foreground sibling' : 'foreground owner'); },
        async exactCookie() { return sibling ? tenant + '.' + 'B'.repeat(43) : ownerToken; },
        async visible() { return true; },
        async press(selector) {
          if (selector === '#agent-callback-connect') events.push('keyboard Connect');
        },
        async evaluate(expression) {
          if (expression.includes('availability-status')) return 'Available';
          if (opt.expireAtAcknowledgment && expression.includes('attempt.confirmed')) now = base + 6000;
          return vm.runInContext(expression, pc);
        },
        async api(path) {
          if (path === '/api/logout') return { code: 200 };
          if (path === '/api/session') return { code: 200, body: {
            tenantId: tenant, tenantSlug, email: 'agent@example.invalid', role: 'agent', userId: id(9),
          } };
          if (path === '/api/agent') return { code: 200, body: { callbackOffer: offer } };
          assert.equal(path, reservationPath);
          if (server?.browser) events.push('api reservation');
          return { code: 200, body: { reservation: sibling ? null : server } };
        },
        async pausePost(path, trigger) {
          await trigger();
          if (path.endsWith('/reserve')) return { payload: reserve, release: async () => { server = held; } };
          assert.ok(path.endsWith('/browser/start'));
          if (opt.expireWhilePaused) now = base + 6000;
          if (opt.changeSessionWhilePaused) ownerToken = tenant + '.' + 'C'.repeat(43);
          return {
            payload: opt.post ? opt.post(start) : start,
            async release() {
              events.push('released Connect');
              server = opt.bound ? opt.bound({ ...promoted, browser: { ...promoted.browser, requestId: start.requestId } }) :
                { ...promoted, browser: { ...promoted.browser, requestId: start.requestId } };
              const acknowledged = { ...start, session: pc.session, deadline, active: true, confirmed: true, peer: pc.window.callbackIntentPeer };
              pc.callbackBrowserAttempt = opt.acknowledged ? opt.acknowledged(acknowledged) : acknowledged;
              if (opt.expireBeforeBound) now = base + 6000;
            },
            async abort() { events.push('aborted Connect'); },
          };
        },
      };
    },
  };
  const fakeRequire = name => {
    if (name.endsWith('/browser-station-qa.cjs')) return stub;
    if (name === 'node:tls') return { connect() {
      const socket = new EventEmitter();
      socket.setTimeout = socket.destroy = () => {};
      queueMicrotask(() => socket.emit('secureConnect'));
      return socket;
    } };
    return require(name);
  };
  vm.runInNewContext(helper, { require: fakeRequire, module: exported, URL, Date: StageClock, performance: { now: () => now - base } });
  const browser = await exported.exports.openInstalledPhysicalBrowser({ certPin: pin, tenantSlug, interactionId: offer.id,
    email: 'agent@example.invalid', password: 'synthetic password', agentId: id(9), observeICE: opt.observeICE === true });
  await browser.pauseReserve();
  await browser.releaseReserve();
  server = view;
  return { browser, events, page: pc, deadline, start, ownerChanged: () => { ownerToken = tenant + '.' + 'D'.repeat(43); } };
}

test('hidden-page polling is inert, explicit real app Refresh reads and renders before original keyboard Connect', async () => {
  const { browser, events, page, deadline, start } = await scenario();
  try {
    await vm.runInContext('pollAgent(true)', page);
    assert.deepEqual(events, []);
    const scope = await browser.connectAfterPromotion();
    assert.equal(scope.attemptId, start.attemptId);
    assert.equal(scope.interactionId, start.interactionId);
    assert.equal(scope.requestId, start.requestId);
    assert.equal(scope.revision, 3);
    assert.equal(scope.deadline, deadline);
    assert.equal(scope.offerSha256, createHash('sha256').update(sdp).digest('hex'));
    assert.deepEqual(events, ['api reservation', 'refresh /api/agent', 'refresh ' + reservationPath, 'rendered',
      'keyboard Connect', 'released Connect', 'api reservation']);
    await assert.rejects(browser.connectAfterPromotion(), /requires reserved/);
  } finally { await browser.close(); }
});

test('ICE preparation foregrounds the same signed-in tab without another Connect or another peer', async () => {
  const { browser, events, page } = await scenario({ observeICE: true });
  try {
    await browser.connectAfterPromotion();
    const peer = page.callbackBrowserAttempt.peer;
    const before = events.length;
    await browser.prepareIceOwner();
    assert.deepEqual(events.slice(before), ['foreground owner']);
    assert.equal(page.callbackBrowserAttempt.peer, peer);
    page.window.callbackIntentPeer = { connectionState: 'new' };
    await assert.rejects(browser.prepareIceOwner(), /original confirmed Chrome peer/);
  } finally { await browser.close(); }
});

for (const [description, options, error] of [
  ['durable database-only bound intent', { acknowledged: state => ({ ...state, confirmed: false }) }, /peer acknowledged/],
  ['foreign acknowledged request', { acknowledged: state => ({ ...state, requestId: id(9) }) }, /peer acknowledged/],
  ['stale acknowledged revision', { acknowledged: state => ({ ...state, revision: 2 }) }, /peer acknowledged/],
  ['acknowledgment from another peer', { acknowledged: state => ({ ...state, peer: { connectionState: 'new' } }) }, /peer acknowledged/],
  ['lost in-memory attempt', { acknowledged: () => null }, /peer acknowledged/],
  ['exact acknowledgment after cutoff', { expireAtAcknowledgment: true }, /original callback deadline/],
]) {
  test(description + ' cannot authorize native Arm', async () => {
    const { browser, events } = await scenario(options);
    try {
      await assert.rejects(browser.connectAfterPromotion(), error);
      assert.ok(events.includes('released Connect'));
    } finally { await browser.close(); }
  });
}

for (const [description, options, error, reached] of [
  ['unpromoted API result', { promoted: held => ({ ...held, browser: undefined }) }, /installed API exposes/, 'nothing'],
  ['other interaction from API', { promoted: held => ({ ...held, interactionId: id(8) }) }, /installed API exposes/, 'nothing'],
  ['wrong reserved revision from API', { promoted: held => ({ ...held, browser: { ...held.browser, revision: 2 } }) },
    /installed API exposes/, 'nothing'],
  ['changed API deadline', { promoted: held => ({ ...held, deadline: new Date(1007000).toISOString() }) },
    /installed API exposes/, 'nothing'],
  ['foreign rendered callback', { rendered: held => ({ ...held, attemptId: id(8) }) }, /original Agent snapshot/, 'refresh'],
  ['stale rendered Browser revision', { rendered: held => ({ ...held, browser: { ...held.browser, revision: 2 } }) },
    /original Agent snapshot/, 'refresh'],
  ['removed keyboard control', { disabled: true }, /original Agent snapshot/, 'refresh'],
  ['refresh rejected the snapshot', { refreshError: true }, /hold snapshot unavailable/, 'refresh'],
  ['original cutoff passed inside Refresh', { expireDuringRefresh: true }, /original callback deadline/, 'refresh'],
  ['wrong keyboard request interaction', { post: start => ({ ...start, interactionId: id(8) }) }, /one scoped/, 'abort'],
  ['unexpected keyboard request field', { post: start => ({ ...start, auth: true }) }, /expected request fields/, 'abort'],
  ['old Reserve request used for Connect', { post: start => ({ ...start, requestId: id(2) }) }, /one scoped/, 'abort'],
  ['original cutoff passed while the POST was paused', { expireWhilePaused: true }, /original callback deadline/, 'abort'],
  ['changed owner session while the POST was paused', { changeSessionWhilePaused: true }, /original signed-in owner session/, 'abort'],
  ['foreign API binding after release', { bound: held => ({ ...held, browser: { ...held.browser, requestId: id(8) } }) },
    /API confirmed the exact original Browser binding/, 'release'],
  ['API binding arrives after the original cutoff', { expireBeforeBound: true }, /original callback deadline/, 'release'],
]) {
  test(description, async () => {
    const { browser, events } = await scenario(options);
    try {
      await assert.rejects(browser.connectAfterPromotion(), error);
      assert.equal(events.includes('refresh /api/agent'), reached !== 'nothing');
      assert.equal(events.includes('keyboard Connect'), reached === 'abort' || reached === 'release');
      assert.equal(events.includes('aborted Connect'), reached === 'abort');
      assert.equal(events.includes('released Connect'), reached === 'release');
    } finally { await browser.close(); }
  });
}

test('a changed owner session is refused before touching promotion', async () => {
  const { browser, events, ownerChanged } = await scenario();
  try {
    ownerChanged();
    await assert.rejects(browser.connectAfterPromotion(), /original signed-in owner session/);
    assert.deepEqual(events, []);
  } finally { await browser.close(); }
});

for (const failure of ['none', 'replay', 'enqueue', 'next']) {
const name = failure === 'none' ? 'authoritative Wrap and confirmed Complete receive one ordinary Next' :
  `the original confirmed Complete receipt remains available after ${failure} fails`;
test(name, async () => {
  const events = [];
  const held = { interactionId: id(1), attemptId: id(3) };
  const queue = id(8);
  const dispositionId = 'callback332-complete';
  const payload = { id: held.interactionId, attemptId: held.attemptId, revision: 5, dispositionId, requestId: id(9) };
  const start = helper.indexOf('    async function complete(');
  const end = helper.indexOf('    async function next(', start);
  const context = vm.createContext({
    held, queueId: queue, exactRevision: Number.isSafeInteger, exactId: value => value === payload.requestId,
    validDisposition: value => value === dispositionId, endReceipt: { requestId: id(6) },
    originalReserve: { requestId: id(2) }, browserScope: { requestId: id(4) },
    completeControl: '[data-action="complete"]', completePath: '/api/agent/complete',
    next: async ({ expectedNextInteractionId }) => {
      assert.equal(expectedNextInteractionId, id(10));
      events.push('keyboard Next');
      if (failure === 'next') throw new Error('next failed');
      return { interactionId: id(10) };
    },
    begin: (from, to) => { assert.equal(from, 'ended'); assert.equal(to, 'completing'); },
    actions: async () => [],
    firstAction: async () => ({ code: 200, payload, outcome: 'stored', revision: 6, callbackReserved: false }),
    phase: 'ended',
    assert,
    async until(check, message) { const result = await check(); assert.ok(result, message); return result; },
    owner: {
      async api(path, replay) {
        if (path === '/api/agent') return { code: 200, body: { callbackReserved: true, callbackWrap: {
          ...held, queueId: queue, state: 'callback_wrap_up', revision: 5, dispositions: [{ id: dispositionId }],
        } } };
        assert.equal(path, '/api/agent/complete');
        assert.deepEqual(replay, payload);
        events.push('complete replay');
        if (failure === 'replay') throw new Error('replay failed');
        return { code: 200, body: { callbackCompletion: { interactionId: held.interactionId, outcome: 'replayed',
          revision: 6, disposition: { id: dispositionId } } } };
      },
      async evaluate(expression) {
        if (expression === 'refreshAgent()') { events.push('refresh'); return; }
        assert.equal(events[0], 'refresh');
        if (expression.includes('agentSnapshot')) {
          assert.ok(expression.includes(held.interactionId) && expression.includes(held.attemptId) && expression.includes(queue));
          events.push('rendered exact wrap');
        } else {
          assert.ok(expression.includes('connectionState === "closed"'));
          events.push('closed original peer');
        }
        return true;
      },
      async visible() { return true; },
      async chooseOption(_picker, choice) { assert.equal(choice, dispositionId); },
      async press() { events.push('keyboard Complete'); },
    },
  });
  vm.runInContext(helper.slice(start, end), context);
  const combined = helper.indexOf('    const completeAndNext =', end);
  const combinedEnd = helper.indexOf('    return { pauseReserve', combined);
  const completeAndNext = vm.runInContext(helper.slice(combined, combinedEnd) + '\ncompleteAndNext', context);
  const completion = completeAndNext({
    expectedNextInteractionId: { then(resolve, reject) {
      events.push('enqueue result');
      if (failure === 'enqueue') reject(new Error('enqueue failed'));
      else resolve(id(10));
    } },
    onStored({ requestId, completedRevision }) {
      assert.equal(requestId, payload.requestId);
      assert.equal(completedRevision, 6);
      events.push('confirmed Complete');
    },
  });
  const expected = ['refresh', 'rendered exact wrap', 'closed original peer', 'keyboard Complete', 'confirmed Complete', 'complete replay'];
  if (failure !== 'replay') expected.push('enqueue result');
  if (failure === 'none' || failure === 'next') expected.push('keyboard Next');
  if (failure === 'none') {
    const result = await completion;
    assert.equal(result.requestId, payload.requestId);
    assert.equal(result.completedRevision, 6);
    assert.equal(result.next.interactionId, id(10));
  } else {
    await assert.rejects(completion, new RegExp(`${failure} failed`));
  }
  assert.deepEqual(events, expected);
});
}
