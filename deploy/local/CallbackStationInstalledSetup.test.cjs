'use strict';

const assert = require('node:assert/strict');
const { resolve } = require('node:path');
const { test } = require('node:test');
const { browserReleaseFrame, exactBrowserTargetPath, qualifyBrowserReady, waitForInstalledBrowserListener,
    releasePreparedParkWitness, waitForPreparedParkWitness, waitForPreparedEligibility, releasePreparedEligibility, readInstalledStationSetupDiagnostic,
    startInstalledSetup, noAnswerBrowserCloseFrame } = require('./CallbackStationInstalledSetup.cjs');
const diagnosticImages = require('./CallbackStationDiagnosticImages.json');
const { readPreflight, sqlRegistration } = require('./Register-CallbackStationAttempt.cjs');

const nonce = 'abcdef12-3456-4789-abcd-123456789abc';
const other = 'abcdef12-3456-4789-abcd-123456789abd';

for (const trial of ['06','07']) test(`only the exact installed ${trial} registration scope accepts its canonical PostgreSQL plan digest`, () => {
    const key = trial === '06' ? 'installedNoAnswer333' : 'installedNoAnswer333Successor';
    const previous = diagnosticImages[key];
    const pins = { replacementScope: '333dec16'+trial, candidateScope: '333dec16'+trial, deliveryCredentialScope: 'def1234567',
        tenant: nonce, binding: other, queue: nonce, runtime: other,
        generation: nonce, podUID: other, acceptanceVoiceCore: nonce, postgresPod: other };
    diagnosticImages[key] = pins;
    const plan = { tenant: pins.tenant, binding: pins.binding, queue: pins.queue, runtime: pins.runtime,
        generation: pins.generation, voicePod: pins.podUID, switchCore: pins.acceptanceVoiceCore, adapterBoot: other };
    const leaves = ['checkpointLeaf', 'eligibilityLeaf', 'custodyWitnessLeaf', 'physicalTransferLeaf', 'parkLeaf', 'bridgeLeaf',
        'pickupNativeLeaf', 'pickupStationLeaf', 'pickupRecipientLeaf', 'pickupProjectLeaf', 'brokerLeaf', 'endLeaf',
        'terminalReportLeaf', 'terminalWrapLeaf'];
    const initial = { plan: JSON.stringify(plan), pins: Object.fromEntries(leaves.map((key, i) => [key, (i + 1).toString(16).repeat(64)])),
        nativePublicKey: 'a'.repeat(64), postgresUID: pins.postgresPod, system: '7714077369538420775', oid: '16384',
        kubectl: 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe',
        kubeconfig: resolve(__dirname, '../../bin/projectpoutine-v2/kubeconfig.yaml'), context: 'k3d-projectpoutine-v2-dev', namespace: 'projectpoutine-v2' };
    const line = fields => JSON.stringify(fields) + '\n';
    try {
        const planDigest = '1'.repeat(64);
        assert.equal(readPreflight(line({ ...initial, planDigest })).planDigest, planDigest);
        assert.throws(() => readPreflight(line(initial)), /commissioned scope/);
        assert.throws(() => readPreflight(line({ ...initial, planDigest, plan: JSON.stringify({ ...plan, switchCore: other }) })), /commissioned scope/);
        const legacy = { ...initial, plan: JSON.stringify({ ...plan, tenant: other }) };
        assert.deepEqual(readPreflight(line(legacy)).scope, { ...plan, tenant: other });
        assert.throws(() => readPreflight(line({ ...legacy, planDigest })), /commissioned scope/);
    } finally {
        diagnosticImages[key] = previous;
    }
});

test('the original no-answer Browser A receives one canonical bounded close frame', () => {
    const deadline = '2026-12-17T10:25:00.000001Z';
    const scope = { tenant: nonce, runtime: other, attempt: nonce, switchCore: other, adapterBoot: nonce, claimDeadline: deadline };
    const worker = { nonce: other, attempt: nonce, deadline };
    const hash = 'a'.repeat(64);
    assert.equal(noAnswerBrowserCloseFrame(scope, worker, hash), JSON.stringify({ tenant: nonce, runtime: other, attempt: nonce,
        switchCore: other, adapterBoot: nonce, browserNonce: other, recipientReceiptDigest: hash, closeUntil: deadline }) + '\n');
    assert.throws(() => noAnswerBrowserCloseFrame(scope, { ...worker, attempt: other }, hash), /original installed Station/);
    assert.throws(() => noAnswerBrowserCloseFrame(scope, worker, 'not-a-receipt'), /original installed Station/);
});

test('only the verified f9 delivery transaction sets local join order', () => {
    const savedScope = diagnosticImages.thirteenthReplacement;
    const savedTenant = diagnosticImages.thirteenthTenant;
    diagnosticImages.thirteenthReplacement = '332dec13f9';
    diagnosticImages.thirteenthTenant = nonce;
    const target = { plan: '{}', scope: { tenant: nonce } };
    const delivery = { phase: 'delivery', delivery: {}, completion: {} };
    const recipient = { phase: 'recipient', recipient: {} };
    const setting = 'SET LOCAL join_collapse_limit = 1;\n';
    try {
        const exact = sqlRegistration('fixture', target, delivery);
        const prior = sqlRegistration('fixture', { ...target, scope: { tenant: other } }, { ...delivery, fastTransfer: true });
        assert.equal(exact.split(setting).length, 2);
        assert.equal(exact.replace(setting, ''), prior);
        assert.match(exact, /statement_timeout = '1000ms';\nSET LOCAL join_collapse_limit = 1;\nDO/);
        assert.match(exact, /COMMIT;\nSELECT 'fixture\|delivery\|'/);
        assert.doesNotMatch(sqlRegistration('fixture', target, recipient), /join_collapse_limit/);
        diagnosticImages.thirteenthReplacement = '332dec13f8';
        assert.equal(sqlRegistration('fixture', target, delivery), prior);
    } finally {
        if (savedScope === undefined) delete diagnosticImages.thirteenthReplacement;
        else diagnosticImages.thirteenthReplacement = savedScope;
        if (savedTenant === undefined) delete diagnosticImages.thirteenthTenant;
        else diagnosticImages.thirteenthTenant = savedTenant;
    }
});

test('the fourteenth scope preserves the delivery-only ordered join policy', () => {
    const savedScope = diagnosticImages.fourteenthReplacement;
    const savedTenant = diagnosticImages.fourteenthTenant;
    const target = { plan: '{}', scope: { tenant: nonce } };
    const delivery = { phase: 'delivery', delivery: {}, completion: {} };
    const recipient = { phase: 'recipient', recipient: {} };
    const setting = 'SET LOCAL join_collapse_limit = 1;\n';
    try {
        diagnosticImages.fourteenthReplacement = '332dec13fa';
        diagnosticImages.fourteenthTenant = nonce;
        const exact = sqlRegistration('fixture', target, delivery);
        assert.equal(exact.split(setting).length, 2);
        assert.doesNotMatch(sqlRegistration('fixture', target, recipient), /join_collapse_limit/);
        diagnosticImages.fourteenthReplacement = '332dec13fb';
        assert.equal(sqlRegistration('fixture', target, delivery), exact.replace(setting, ''));
    } finally {
        if (savedScope === undefined) delete diagnosticImages.fourteenthReplacement;
        else diagnosticImages.fourteenthReplacement = savedScope;
        if (savedTenant === undefined) delete diagnosticImages.fourteenthTenant;
        else diagnosticImages.fourteenthTenant = savedTenant;
    }
});

test('prepared eligibility releases only the exact validated Park digest within its one original Ready window', async () => {
    const frames = [];
    const digest = 'd'.repeat(64);
    const readyBy = Date.now() + 150;
    const actor = { lines: { next: async () => 'STATION_RECIPIENT_ELIGIBILITY_PREPARED ' + nonce }, running: () => true,
        input: { end: value => frames.push(value) } };
    assert.throws(() => releasePreparedEligibility(actor, nonce, digest, readyBy));
    await waitForPreparedEligibility(actor, nonce, readyBy);
    assert.throws(() => releasePreparedEligibility(actor, other, digest, readyBy));
    assert.throws(() => releasePreparedEligibility(actor, nonce, digest, readyBy + 1));
    assert.throws(() => releasePreparedEligibility(actor, nonce, digest + '\n', readyBy));
    assert.deepEqual(frames, []);
    releasePreparedEligibility(actor, nonce, digest, readyBy);
    assert.deepEqual(frames, [readyBy + ' ' + digest + '\n']);
    assert.throws(() => releasePreparedEligibility(actor, nonce, digest, readyBy));
});

test('no-answer eligibility prepared before Ready releases once at the shorter forwarding cutoff', async () => {
    const frames = [];
    const digest = 'd'.repeat(64);
    const deadline = Date.now() + 10282;
    const forwardUntil = deadline - 7632;
    const actor = { lines: { next: async () => 'STATION_RECIPIENT_ELIGIBILITY_PREPARED ' + nonce }, running: () => true,
        input: { end: value => frames.push(value) } };
    await waitForPreparedEligibility(actor, nonce, deadline);
    for (const [release, original] of [[forwardUntil, undefined], [forwardUntil, deadline + 1],
        [deadline + 1, deadline], [Date.now() - 1, deadline], [forwardUntil + 0.5, deadline]]) {
        assert.throws(() => releasePreparedEligibility(actor, nonce, digest, release, original));
    }
    assert.throws(() => releasePreparedEligibility(actor, other, digest, forwardUntil, deadline));
    assert.deepEqual(frames, []);
    releasePreparedEligibility(actor, nonce, digest, forwardUntil, deadline);
    assert.deepEqual(frames, [forwardUntil + ' ' + digest + '\n']);
    assert.throws(() => releasePreparedEligibility(actor, nonce, digest, forwardUntil, deadline));
});

test('only the exact nonce satisfies the original listener gate', async () => {
    const lines = [`STATION_BROWSER_ADAPTER_LISTENING ${other}`, `STATION_BROWSER_ADAPTER_LISTENING ${nonce}`];
    const actor = { lines: { next(budget) { assert.ok(budget > 0 && budget <= 1000); return Promise.resolve(lines.shift()); } } };
    await waitForInstalledBrowserListener(actor, nonce, Date.now() + 1000);
    assert.equal(lines.length, 0);
});

test('a wrong or delayed listener cannot advance the original setup', async () => {
    const lines = [`STATION_BROWSER_ADAPTER_LISTENING ${other}`];
    const missing = { lines: { next() { if (lines.length) return Promise.resolve(lines.shift()); throw Error('original listener denied'); } } };
    await assert.rejects(waitForInstalledBrowserListener(missing, nonce, Date.now() + 1000), /original listener denied/);
    let release;
    const timeout = Date.now() + 20;
    const delayed = { lines: { next() { return new Promise(resolve => { release = resolve; }); } } };
    const result = assert.rejects(waitForInstalledBrowserListener(delayed, nonce, timeout));
    await new Promise(resolve => setTimeout(resolve, 30));
    release(`STATION_BROWSER_ADAPTER_LISTENING ${nonce}`);
    await result;
});

test('physical Ready requires an exact earlier microsecond and leaves the original cutoff intact', () => {
    const deadline = '2026-12-13T21:28:18.879904Z';
    const cutoff = Date.parse(deadline);
    const original = BigInt(cutoff) * 1000n + 904n;
    assert.deepEqual(qualifyBrowserReady(original, original - 1n, deadline, cutoff - 1),
        { readyUntil: '2026-12-13T21:28:18.879903Z', readyBy: cutoff });
    assert.throws(() => qualifyBrowserReady(original, original, deadline, cutoff - 1), /no time for the connected lease/);
    assert.throws(() => qualifyBrowserReady(original, original + 1n, deadline, cutoff - 1), /no time for the connected lease/);
    assert.throws(() => qualifyBrowserReady(original - 1n, original - 2n, deadline, cutoff - 1), /qualify before its cutoff/);
    assert.throws(() => qualifyBrowserReady(original, original - 1n, deadline, cutoff), /qualify before its cutoff/);
});

test('prepared Browser release carries one original live digest, nonce, attempt, request, revision and cutoff', () => {
    const worker = { nonce, attempt: other, browserRequest: 'abcdef12-3456-4789-abcd-123456789abe',
        runtime: 'abcdef12-3456-4789-abcd-123456789abf',
        browserRevision: 3, deadline: '2026-12-13T22:20:11.515817Z', browserDigest: 'a'.repeat(64) };
    const ending = Date.parse(worker.deadline);
    assert.equal(browserReleaseFrame(worker, ending + 30000, ending - 1000),
        `release ${nonce} ${other} ${worker.browserRequest} ${worker.runtime} 3 ${worker.deadline} ${worker.browserDigest}\n`);
    for (const changed of [{ attempt: other + '\n' }, { browserRequest: 'another' }, { runtime: undefined }, { browserRevision: -3 },
        { deadline: worker.deadline.replace('515817','515810') }, { browserDigest: worker.browserDigest + '\0' },
        { browserDigest: undefined }]) {
        assert.throws(() => browserReleaseFrame({ ...worker, ...changed }, ending + 30000, ending - 1000));
    }
    assert.throws(() => browserReleaseFrame(worker, ending + 20000, ending - 1000));
    assert.throws(() => browserReleaseFrame(worker, ending + 30000, ending));
});

test('prepared Browser paths canonicalize exact absolute Windows paths without matching foreign paths', () => {
    assert.equal(exactBrowserTargetPath('C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'),
        exactBrowserTargetPath('c:\\PROGRAM FILES\\Docker\\Docker\\resources\\bin\\kubectl.exe'));
    assert.notEqual(exactBrowserTargetPath('C:/Program Files/Docker/Docker/resources/bin/kubectl.exe'),
        exactBrowserTargetPath('C:/Program Files/Docker/Docker/resources/bin/k3d.exe'));
    assert.throws(() => exactBrowserTargetPath('C:relative/kubectl.exe'));
    assert.throws(() => exactBrowserTargetPath('\\\\other-host\\share\\kubectl.exe'));
});

test('Park witness waits for the exact attempt availability and releases once inside the original cutoff', async () => {
    const frames = [];
    const input = { writableEnded: false, end(value) { this.writableEnded = true; frames.push(value); } };
    const witness = { lines: { next: async () => `STATION_PARK_WITNESS_PREPARED ${nonce}` }, running: () => true, input };
    const cutoff = Date.now() + 1000;
    await waitForPreparedParkWitness(witness, nonce, cutoff);
    let deliver;
    let seen = false;
    const relay = { lines: { next() {
        if (!seen) { seen = true; return Promise.resolve(`STATION_RELAY_PARK_AVAILABLE ${other}`); }
        return new Promise(resolve => { deliver = resolve; });
    } } };
    const pending = releasePreparedParkWitness(witness, relay, nonce, cutoff);
    await Promise.resolve();
    assert.deepEqual(frames, []);
    deliver(`STATION_RELAY_PARK_AVAILABLE ${nonce}`);
    await pending;
    assert.deepEqual(frames, [`STATION_RELEASE_PARK_WITNESS ${nonce}\n`]);
    await assert.rejects(releasePreparedParkWitness(witness, relay, nonce, cutoff));
    assert.equal(frames.length, 1);
});

test('foreign prepared attempts and Park availability after the original cutoff cannot release a witness', async () => {
    const attempts = [];
    const witness = { lines: { next: async () => `STATION_PARK_WITNESS_PREPARED ${other}` }, running: () => true,
        input: { end: frame => attempts.push(frame) } };
    await assert.rejects(waitForPreparedParkWitness(witness, nonce, Date.now() + 1000));
    let deliver;
    const relay = { lines: { next: () => new Promise(resolve => { deliver = resolve; }) } };
    const cutoff = Date.now() + 15;
    const pending = assert.rejects(releasePreparedParkWitness(witness, relay, nonce, cutoff));
    await new Promise(resolve => setTimeout(resolve, 25));
    deliver(`STATION_RELAY_PARK_AVAILABLE ${nonce}`);
    await pending;
    assert.deepEqual(attempts, []);
    assert.equal(readInstalledStationSetupDiagnostic(Object.assign(new Error('raw process output'), {
        diagnostic: { checkpoint: 'untrusted', elapsedMs: 0, actorCode: 'raw output' },
    })), undefined);
});

test('the gated tenth coordinator cannot fall back to launching a Browser without its prepared handle', async () => {
    const earlierTenant = diagnosticImages.tenthTenant;
    const earlierReplacement = diagnosticImages.tenthReplacement;
    diagnosticImages.tenthTenant = 'abcdef12-3456-4789-abcd-123456789abf';
    diagnosticImages.tenthReplacement = '332dec13f6';
    let actorsRegistered = false;
    try {
        await assert.rejects(startInstalledSetup({ parkGate: true,
            target: { scope: { voicePod: other, tenant: diagnosticImages.tenthTenant } },
            pod: { metadata: { uid: other } },
            worker: { attempt: other, nonce, deadline: new Date(Date.now() + 10000).toISOString() },
            onActors() { actorsRegistered = true; },
        }), /original installed Station setup did not qualify/);
        assert.equal(actorsRegistered, false);
    } finally {
        if (earlierTenant === undefined) delete diagnosticImages.tenthTenant;
        else diagnosticImages.tenthTenant = earlierTenant;
        if (earlierReplacement === undefined) delete diagnosticImages.tenthReplacement;
        else diagnosticImages.tenthReplacement = earlierReplacement;
    }
});

test('the thirteenth tenant cannot fall back to the previous eligibility and custody setup', async () => {
    const savedTenant = diagnosticImages.thirteenthTenant;
    const savedScope = diagnosticImages.thirteenthReplacement;
    diagnosticImages.thirteenthTenant = 'abcdef12-3456-4789-abcd-123456789abf';
    diagnosticImages.thirteenthReplacement = '332dec13f9';
    let actorsStarted = false;
    const local = { pod: { metadata: { uid: other } },
        worker: { attempt: other, nonce, deadline: new Date(Date.now() + 10000).toISOString() },
        parkGate: true, earlyBrowser: {}, onActors() { actorsStarted = true; } };
    try {
        await assert.rejects(startInstalledSetup({ ...local, target: { scope: { voicePod: other,
            tenant: diagnosticImages.thirteenthTenant } } }), /original installed Station setup did not qualify/);
        await assert.rejects(startInstalledSetup({ ...local, fastTransfer: true,
            middle: { prepareCustody() {} }, target: { scope: { voicePod: other, tenant: nonce } } }),
        /original installed Station setup did not qualify/);
        assert.equal(actorsStarted, false);
    } finally {
        if (savedTenant === undefined) delete diagnosticImages.thirteenthTenant;
        else diagnosticImages.thirteenthTenant = savedTenant;
        if (savedScope === undefined) delete diagnosticImages.thirteenthReplacement;
        else diagnosticImages.thirteenthReplacement = savedScope;
    }
});

test('deferred Pickup preparation requires the exact tenant, live cutoff and verified Browser handle', async () => {
    const savedScope = diagnosticImages.seventeenthReplacement;
    const savedTenant = diagnosticImages.seventeenthTenant;
    diagnosticImages.seventeenthReplacement = '332dec13fd';
    diagnosticImages.seventeenthTenant = nonce;
    let calls = 0;
    const onVerifiedReady = () => { calls++; };
    const options = { target: { scope: { voicePod: other, tenant: nonce } }, pod: { metadata: { uid: other } },
        worker: { attempt: other, nonce, deadline: new Date(Date.now() + 10000).toISOString() },
        middle: { prepareClaim() {}, prepareCustody() {} }, registration: { stop() {} },
        parkGate: true, fastClaim: true, fastTransfer: true, earlyBrowser: {} };
    try {
        await assert.rejects(startInstalledSetup(options));
        await assert.rejects(startInstalledSetup({ ...options, onVerifiedReady, target: { scope: { voicePod: other, tenant: other } } }));
        await assert.rejects(startInstalledSetup({ ...options, onVerifiedReady,
            worker: { ...options.worker, deadline: new Date(Date.now() - 10).toISOString() } }));
        await assert.rejects(startInstalledSetup({ ...options, onVerifiedReady }));
        assert.equal(calls, 0);
    } finally {
        if (savedScope === undefined) delete diagnosticImages.seventeenthReplacement;
        else diagnosticImages.seventeenthReplacement = savedScope;
        if (savedTenant === undefined) delete diagnosticImages.seventeenthTenant;
        else diagnosticImages.seventeenthTenant = savedTenant;
    }
});
