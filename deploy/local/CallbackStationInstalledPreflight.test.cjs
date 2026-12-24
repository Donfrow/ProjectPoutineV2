'use strict';

const assert = require('node:assert/strict');
const { PassThrough } = require('node:stream');
const { test } = require('node:test');
const actorsModule = require('./CallbackStationInstalledActors.cjs');
const diagnosticImages = require('./CallbackStationDiagnosticImages.json');
const originalLaunch = actorsModule.launchInstalledActor;
let fixture;
actorsModule.launchInstalledActor = (...args) => fixture.launch(...args);
const { startInstalledBrowser, startInstalledPlatformPreflight, microsStamp } = require('./CallbackStationInstalledSetup.cjs');
actorsModule.launchInstalledActor = originalLaunch;

const id = suffix => `a0330000-0000-4000-8000-${String(suffix).padStart(12, '0')}`;

function createFixture({ late = false, browserExited = false } = {}) {
    const now = BigInt(Date.now()) * 1000n;
    const original = now + 11000000n;
    const ready = late ? original : now + 3000000n;
    const scope = { tenant: id(1), runtime: id(2), switchCore: id(3), adapterBoot: id(4), nativeRequest: id(5), voicePod: id(6),
        interaction: id(7), queue: id(8), binding: id(9), agent: id(10), offerRevision: 3 };
    const target = { scope, context: 'k3d-projectpoutine-v2-dev', namespace: 'projectpoutine-v2', platformPreflight: true };
    const pod = { metadata: { uid: scope.voicePod } };
    const worker = { attempt: id(11), nonce: id(12), deadline: microsStamp(original), epoch: 2, executorDigest: 'a'.repeat(64) };
    const proofScope = { ...scope, attempt: worker.attempt, requestId: scope.nativeRequest, originalDeadline: worker.deadline,
        browserEpoch: worker.epoch };
    const proof = { state: 'before_due', requestId: scope.nativeRequest, revision: 5, faultCount: 1, bodyDigest: 'b'.repeat(64),
        observedAt: microsStamp(now + 500n), occurredAt: microsStamp(now + 1500n), dueAt: microsStamp(now + 300000000n) };
    const phases = [];
    const commands = [];
    const stopOrder = [];
    return { target, pod, worker, proofScope, proof, phases, commands, stopOrder, ready, launch(actual, owner, phase, deadline, hash, prepare, lane) {
        assert.equal(actual, target);
        assert.equal(owner, pod);
        phases.push(phase);
        const input = new PassThrough();
        const output = new PassThrough();
        let running = true;
        let close;
        let reject;
        let command = '';
        const closed = new Promise((resolve, failure) => { close = resolve; reject = failure; });
        closed.catch(() => {});
        const stop = () => { stopOrder.push(phase); running = false; input.destroy(); output.end(); close(); };
        if (phase === 'browser') {
            input.destroy();
            running = !browserExited;
            queueMicrotask(() => output.write(`STATION_BROWSER_ADAPTER_LISTENING ${worker.nonce}\n` +
                `STATION_BROWSER_ADAPTER_READY ${worker.nonce} ${worker.attempt} ${scope.adapterBoot} ${original} ${ready}\n`));
        } else {
            assert.equal(phase, 'preflightExecutor');
            assert.equal(deadline, Date.parse(worker.deadline));
            assert.equal(prepare, false);
            assert.equal(hash, undefined);
            assert.deepEqual(lane, { tenant: scope.tenant, attempt: worker.attempt, nonce: worker.nonce,
                executorDigest: worker.executorDigest, original: deadline });
            queueMicrotask(() => output.write(`STATION_CLAIM_LANE_PREPARED ${phase} ${worker.attempt}\n`));
            input.on('data', chunk => { command += chunk; });
            input.on('end', () => {
                commands.push(command);
                running = false;
                reject(new Error('fault reporter intentionally exits without claiming'));
            });
        }
        return { input, output, closed, stop, alive: () => running, running: () => running && !input.destroyed };
    } };
}

test('exact Ready from a live Browser with closed stdin releases only the preflight executor', async () => {
    fixture = createFixture();
    const earlyBrowser = startInstalledBrowser(fixture);
    let readCount = 0;
    const result = await startInstalledPlatformPreflight({ ...fixture, earlyBrowser, readCommitted: async (scope, signal) => {
        readCount++;
        assert.equal(signal.aborted, false);
        assert.equal(scope.readyUntil, microsStamp(fixture.ready));
        assert.deepEqual(fixture.commands, [`${fixture.ready / 1000n} ${fixture.worker.executorDigest}\n`]);
        return fixture.proof;
    } });
    assert.deepEqual(result, { proof: fixture.proof, readyUntil: microsStamp(fixture.ready) });
    assert.deepEqual(fixture.phases, ['browser', 'preflightExecutor']);
    assert.deepEqual(fixture.stopOrder, ['browser', 'preflightExecutor']);
    await assert.rejects(startInstalledPlatformPreflight({ ...fixture, earlyBrowser, readCommitted: async () => fixture.proof }));
    assert.equal(readCount, 1);
});

test('a queued Ready from an exited Browser cannot release the executor', async () => {
    fixture = createFixture({ browserExited: true });
    await assert.rejects(startInstalledPlatformPreflight({ ...fixture, earlyBrowser: startInstalledBrowser(fixture),
        readCommitted: async () => assert.fail('exited Browser reached durable readback') }), /Browser Ready/);
    assert.deepEqual(fixture.commands, []);
});

test('expired Browser Ready and mismatched durable proof fail closed', async () => {
    fixture = createFixture({ late: true });
    let called = false;
    await assert.rejects(startInstalledPlatformPreflight({ ...fixture, earlyBrowser: startInstalledBrowser(fixture),
        readCommitted: async () => { called = true; } }), /Browser Ready/);
    assert.deepEqual(fixture.commands, []);
    assert.equal(called, false);

    fixture = createFixture();
    await assert.rejects(startInstalledPlatformPreflight({ ...fixture, earlyBrowser: startInstalledBrowser(fixture),
        readCommitted: async () => ({ ...fixture.proof, requestId: id(99) }) }), /durable readback/);
    assert.equal(fixture.commands.length, 1);
});

test('executor actor command requires its own commissioned image and fixed fault-only lane', () => {
    const voice = 'docker.io/projectpoutine-v2/voice@sha256:' + 'd'.repeat(64);
    const old = diagnosticImages.platformPreflight333;
    diagnosticImages.platformPreflight333 = { tenant: id(1), rollout: '1234567890', voice,
        voicewatchSHA256: 'a'.repeat(64), browserSHA256: 'b'.repeat(64) };
    try {
        const pod = { metadata: { uid: id(6), name: 'voice-switch-abcdef-12345', labels: { 'projectpoutine.version': 'v2' },
            annotations: { 'projectpoutine.station-physical-rollout': '1234567890' } },
        spec: { nodeName: 'k3d-projectpoutine-v2-dev-server-0', automountServiceAccountToken: false,
            containers: [{ name: 'voice-switch', image: voice, imagePullPolicy: 'Never', securityContext: { runAsUser: 65532, runAsGroup: 65532 } }] },
        status: { containerStatuses: [{ name: 'voice-switch', ready: true, imageID: voice }] } };
        const deadline = Date.now() + 5000;
        const lane = { tenant: id(1), attempt: id(11), nonce: id(12), original: deadline, executorDigest: 'c'.repeat(64) };
        const command = phase => actorsModule.exactActorCommand(pod, id(6), phase, deadline, undefined, false,
            undefined, lane, false, false, true);
        const script = Buffer.from(command('preflightExecutor').at(-1).match(/printf %s ([A-Za-z0-9+/=]+) \|/)[1], 'base64').toString();
        assert.match(script, /V2_CALLBACK_STATION_PREFLIGHT_FAULT=only \/opt\/freeswitch\/bin\/voicewatch station-execute$/);
        assert.match(script, /STATION_CLAIM_LANE_PREPARED preflightExecutor/);
        assert.throws(() => command('executor'), /commissioned image and release scope/);
        assert.throws(() => actorsModule.exactActorCommand(pod, id(6), 'preflightExecutor', deadline), /commissioned image and release scope/);
    } finally {
        if (old === undefined) delete diagnosticImages.platformPreflight333;
        else diagnosticImages.platformPreflight333 = old;
    }
});
