'use strict';

const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { createHash } = require('node:crypto');
const { mkdtempSync, rmSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join } = require('node:path');
const { test } = require('node:test');
const { runNoAnswerActors, runNoAnswerCandidate, exactNoAnswerActorCommand, exactInstalledNoAnswerActorCommand, setCandidateCallLater,
    prepareNoAnswerRecipientTransport, preparedStationCommand, readiness, acknowledgment } = require('./Callback333NoAnswerActors.cjs');

const id = n => `33000000-0000-4000-8000-${String(n).padStart(12, '0')}`;
const tuple = lane => `${lane.attempt} ${lane.runtime} ${lane.nonce} ${lane.role}`;

function fixture() {
    const now = 1800000000000;
    const scope = { tenant: id(1), attempt: id(2), runtime: id(3), nonce: id(4), forwardUntil: now + 3000,
        readyUntil: now + 4000, originalDeadline: now + 6500, captureUntil: now + 7000, applyUntil: now + 12000 };
    let current = now;
    const clock = {
        started: now,
        async by(deadline, work) {
            if (current >= deadline) throw new Error('fixture cutoff');
            return work(new AbortController().signal);
        },
        async after(original) { current = original; },
    };
    const trace = [];
    const event = name => async () => { trace.push(name); return true; };
    const operations = {
        prepareOnce: event('prepare once'),
        async readOwnership(exact) { trace.push('read ownership'); return exact; },
        async startWitness(lane) {
            trace.push(`launch ${lane.role}`);
            return {
                async ready() { trace.push(`ready ${lane.role}`); return `${readiness} ${tuple(lane)}`; },
                async committed() {
                    trace.push(`ack ${lane.role}`);
                    return `${acknowledgment} ${tuple(lane)} stored ${(lane.role === 'station' ? 'a' : 'b').repeat(64)}`;
                },
                stop: event(`stop ${lane.role}`),
            };
        },
        async consumeReady(lane) { trace.push(`consume ${lane.role}`); return true; },
        armStation: event('arm'),
        prepareRecipient: event('prepare recipient'),
        forwardRecipient: event('forward'),
        async readCommitted(lane, digest) { trace.push(`read ${lane.role}`); return { ...lane, digest }; },
        async closeStationAfterRecipient(lane, digest, signal) {
            trace.push('close station');
            assert.equal(lane.role, 'station');
            assert.equal(lane.attempt, scope.attempt);
            assert.match(lane.acquisitionToken, /^[a-f0-9-]{36}$/);
            assert.equal(digest, 'b'.repeat(64));
            assert.equal(signal.aborted, false);
            return true;
        },
        async applyOnce(exact, plan) {
            trace.push('apply');
            assert.equal(current, scope.originalDeadline);
            assert.equal(plan.notBefore, '2027-01-15T08:00:06.5Z');
            assert.deepEqual(plan.input, { tenant: exact.tenant, attempt: exact.attempt, runtime: exact.runtime,
                stationDigest: 'a'.repeat(64), recipientDigest: 'b'.repeat(64) });
            return { outcome: 'stored' };
        },
        verifyApplied: event('verify'),
        reseal: event('reseal'),
    };
    return { args: { enabled: true, scope, operations }, operations, scope, clock, trace, advanceTo: value => { current = value; } };
}

test('two exact one-use readiness observations gate their own forward paths and one post-cutoff application', async () => {
    const check = fixture();
    assert.deepEqual(await runNoAnswerActors(check.args, check.clock), { outcome: 'stored' });
    assert.deepEqual(check.trace, ['prepare once', 'launch station', 'ready station', 'consume station', 'arm', 'prepare recipient',
        'launch recipient', 'ready recipient', 'consume recipient', 'forward', 'ack recipient', 'read recipient',
        'read ownership', 'close station', 'ack station', 'read station', 'apply', 'verify', 'stop recipient', 'stop station', 'reseal']);
});

function latchedFixture() {
    const check = fixture();
    const { args, scope, operations, trace, clock } = check;
    args.claimLatched = true;
    Object.assign(scope, { executorNonce: id(81), switchCore: id(82), adapterBoot: id(83), tokenDigest: 'e'.repeat(64),
        claimDeadline: '2027-01-15T08:00:06.500001Z', forwardUntil: scope.readyUntil - 2350 });
    const wire = JSON.stringify({ tenant: scope.tenant, attempt: scope.attempt, runtime: scope.runtime, core: scope.switchCore,
        generation: scope.adapterBoot, digest: scope.tokenDigest, statusMac: 'f'.repeat(64),
        issuedAt: new Date(clock.started + 100).toISOString().replace('.100Z', '.1Z'), deadline: scope.claimDeadline });
    const relayDigest = createHash('sha256').update(wire).digest('hex');
    const frame = { marker: `STATION_EXECUTOR_RELAY_SCOPE ${scope.executorNonce} ${relayDigest}`, wire };
    operations.readClaimLatch = async () => { trace.push('read protected claim'); return frame; };
    operations.startRecipientCustody = async () => { trace.push('start custody'); return true; };
    operations.armStation = async (lane, _signal, digest) => {
        trace.push('release original latch');
        assert.equal(lane.role, 'station');
        assert.equal(digest, relayDigest);
        return true;
    };
    const start = operations.startWitness;
    operations.startWitness = async (lane, signal, claim) => {
        assert.equal(claim, lane.role === 'station' ? wire : undefined);
        const actor = await start(lane, signal);
        if (lane.role === 'recipient') {
            const ready = actor.ready;
            let warmed = false;
            actor.ready = async () => {
                if (warmed) return ready();
                warmed = true;
                trace.push('prewarmed recipient');
                return `PHYSICAL_NO_ANSWER_WITNESS_PREWARMED ${tuple(lane)}`;
            };
        }
        return actor;
    };
    return { ...check, frame };
}

test('claim latch releases only after Station readiness and recipient prewarms before custody', async () => {
    const { args, clock, trace } = latchedFixture();
    assert.deepEqual(await runNoAnswerActors(args, clock), { outcome: 'stored' });
    assert.deepEqual(trace.slice(0, 13), ['prepare once', 'prepare recipient', 'launch recipient', 'prewarmed recipient',
        'read protected claim', 'launch station', 'ready station', 'consume station', 'release original latch', 'start custody',
        'ready recipient', 'consume recipient', 'forward']);
});

test('claim-latched setup rejects a changed protected claim or a closed ringing budget', async () => {
    const bad = latchedFixture();
    bad.frame.wire = bad.frame.wire.replace(bad.scope.switchCore, id(100));
    bad.frame.marker = `STATION_EXECUTOR_RELAY_SCOPE ${bad.scope.executorNonce} ${createHash('sha256').update(bad.frame.wire).digest('hex')}`;
    await assert.rejects(runNoAnswerActors(bad.args, bad.clock), /protected claim-latch/);
    assert.equal(bad.trace.includes('release original latch'), false);
    assert.ok(bad.trace.includes('reseal'));
    const late = latchedFixture();
    late.scope.forwardUntil += 1;
    await assert.rejects(runNoAnswerActors(late.args, late.clock), /native ringing window/);
    assert.deepEqual(late.trace, []);
});

async function prewarmBeforeReady(check) {
    const { scope, operations, trace, clock } = check;
    Object.assign(scope, { recipient: id(85), recipientReadinessNonce: id(86) });
    const { forwardUntil, readyUntil, ...withoutBrowserReady } = scope;
    return prepareNoAnswerRecipientTransport({ enabled: true, scope: withoutBrowserReady, async prewarmRecipient(lane, wire, signal) {
        assert.equal(lane.readyUntil, undefined);
        assert.equal(lane.forwardUntil, undefined);
        assert.equal(lane.acquisitionToken, undefined);
        assert.equal(JSON.parse(wire).originalDeadline, scope.claimDeadline);
        trace.push('protected prewarm publication');
        return operations.startWitness(lane, signal);
    } }, clock);
}

test('a pre-Ready transport stays separate from acquisition and is consumed exactly once', async () => {
    const check = latchedFixture();
    const { args, clock, trace, operations } = check;
    args.preparedRecipient = await prewarmBeforeReady(check);
    assert.deepEqual(trace, ['protected prewarm publication', 'launch recipient', 'prewarmed recipient']);
    operations.prepareRecipient = async () => assert.fail('A prepared recipient must never be republished or relaunched.');
    assert.deepEqual(await runNoAnswerActors(args, clock), { outcome: 'stored' });
    assert.equal(trace.filter(x => x === 'launch recipient').length, 1);
    assert.ok(trace.indexOf('prepare once') < trace.indexOf('read protected claim'));
    await assert.rejects(runNoAnswerActors(args, clock), /absent, spent or outside/);
});

test('wrong capability scope and denied acquisition never send, and only the exact transport is stopped', async () => {
    const check = latchedFixture();
    const { args, scope, clock, trace, operations } = check;
    const token = await prewarmBeforeReady(check);
    await assert.rejects(runNoAnswerActors({ ...args, preparedRecipient: {} }, clock), /absent, spent or outside/);
    await assert.rejects(runNoAnswerActors({ ...args, scope: { ...scope, recipient: id(100) }, preparedRecipient: token }, clock),
        /absent, spent or outside/);
    assert.equal(trace.includes('prepare once'), false);
    operations.prepareOnce = async () => false;
    await assert.rejects(runNoAnswerActors({ ...args, preparedRecipient: token }, clock), /owner or was spent/);
    assert.equal(trace.filter(x => x === 'stop recipient').length, 1);
    assert.equal(trace.includes('reseal'), false);
    assert.equal(trace.includes('start custody'), false);
    assert.equal(trace.includes('forward'), false);
});

test('default-off candidate does not inspect its target or touch any operator operation', async () => {
    assert.deepEqual(await runNoAnswerCandidate({ operations: new Proxy({}, { get() { assert.fail('default-off touched an operation'); } }) }),
        { outcome: 'disabled' });
});

test('a prior owner is neither launched twice nor resealed by another run', async () => {
    const check = fixture();
    check.operations.prepareOnce = async () => false;
    await assert.rejects(runNoAnswerActors(check.args, check.clock), /already has an owner/);
    assert.deepEqual(check.trace, []);
});

test('only a matching acquisition readback can reseal after a lost prepare response', async () => {
    for (const won of [true, false]) {
        const check = fixture();
        let token;
        check.operations.prepareOnce = async exact => {
            token = exact.acquisitionToken;
            assert.match(token, /^[a-f0-9-]{36}$/);
            throw new Error('lost prepare response');
        };
        check.operations.readOwnership = async exact => {
            check.trace.push('read ownership');
            return { ...exact, acquisitionToken: won ? token : id(99) };
        };
        check.operations.reseal = async exact => {
            assert.equal(exact.acquisitionToken, token);
            check.trace.push('reseal');
            return true;
        };
        await assert.rejects(runNoAnswerActors(check.args, check.clock), /lost prepare response/);
        assert.deepEqual(check.trace, won ? ['read ownership', 'reseal'] : ['read ownership']);
    }
});

test('wrong role, wrong nonce and commit-only replay never authorize Station ARM', async () => {
    for (const wrong of [lane => `${readiness} ${tuple({ ...lane, nonce: id(5) })}`,
        lane => `${readiness} ${tuple({ ...lane, role: 'recipient' })}`,
        lane => `${acknowledgment} ${tuple(lane)} replayed ${'a'.repeat(64)}`]) {
        const check = fixture();
        check.operations.startWitness = async lane => ({ ready: async () => wrong(lane), committed: async () => '',
            stop: async () => { check.trace.push('stopped'); } });
        await assert.rejects(runNoAnswerActors(check.args, check.clock), /readiness scope/);
        assert.deepEqual(check.trace, ['prepare once', 'stopped', 'reseal']);
    }
});

test('the original forward cutoff and independent durable receipt block later work', async () => {
    const expired = fixture();
    const start = expired.operations.startWitness;
    expired.operations.startWitness = async lane => {
        if (lane.role === 'recipient') expired.advanceTo(expired.scope.forwardUntil);
        return start(lane);
    };
    await assert.rejects(runNoAnswerActors(expired.args, expired.clock), /fixture cutoff/);
    assert.ok(!expired.trace.includes('forward') && expired.trace.at(-1) === 'reseal');
    const changed = fixture();
    changed.operations.readCommitted = async lane => ({ ...lane, digest: 'c'.repeat(64) });
    await assert.rejects(runNoAnswerActors(changed.args, changed.clock), /independent commit readback/);
    assert.ok(!changed.trace.includes('close station') && !changed.trace.includes('apply') && changed.trace.at(-1) === 'reseal');
});

test('an expired or mismatched recipient receipt and a lost acquisition cannot close Station', async () => {
    for (const failure of ['expired', 'receipt token', 'owner token']) {
        const check = fixture();
        if (failure === 'owner token') {
            check.operations.readOwnership = async exact => ({ ...exact, acquisitionToken: id(6) });
        } else {
            const read = check.operations.readCommitted;
            check.operations.readCommitted = async (lane, digest) => {
                if (failure === 'expired') {
                    check.advanceTo(check.scope.captureUntil);
                    throw new Error('fixture cutoff');
                }
                return { ...await read(lane, digest), acquisitionToken: id(6) };
            };
        }
        await assert.rejects(runNoAnswerActors(check.args, check.clock), /cutoff|independent commit readback|exact acquisition/);
        assert.ok(!check.trace.includes('close station') && !check.trace.includes('ack station') && !check.trace.includes('apply'));
        assert.ok(check.trace.includes('stop recipient') && check.trace.includes('stop station'));
        assert.equal(check.trace.includes('reseal'), failure !== 'owner token');
    }
});

test('a false, late or lost Station close response prevents apply and is never retried', async () => {
    for (const failure of ['false', 'late', 'lost']) {
        const check = fixture();
        check.operations.closeStationAfterRecipient = async () => {
            check.trace.push('close station');
            if (failure === 'lost') throw new Error('lost Station close response');
            if (failure === 'late') check.advanceTo(check.scope.captureUntil);
            return failure !== 'false';
        };
        await assert.rejects(runNoAnswerActors(check.args, check.clock), /did not confirm|cutoff|lost Station close/);
        assert.equal(check.trace.filter(value => value === 'close station').length, 1);
        assert.ok(!check.trace.includes('ack station') && !check.trace.includes('apply'));
        assert.deepEqual(check.trace.slice(-3), ['stop recipient', 'stop station', 'reseal']);
    }
});

test('Call Later exposure requires exact worker role authentication and disabling never probes the worker', async () => {
    const calls = [];
    const worker = { podUID: id(9), image: `docker.io/projectpoutine-v2/callback-deferral@sha256:${'a'.repeat(64)}` };
    const settings = { enabled: true, worker, probeWorker: async () => ({ ...worker, authenticated: true,
        scanRole: 'v2_callback_deferral_scan_runtime', resumeRole: 'v2_callback_deferral_mutate_runtime' }),
        setExposure: async enabled => { calls.push(enabled); return true; } };
    await setCandidateCallLater(settings);
    await assert.rejects(setCandidateCallLater({ ...settings, probeWorker: async () => ({ ...worker, authenticated: false }) }), /authenticated deferral worker/);
    await setCandidateCallLater({ ...settings, enabled: false, probeWorker: async () => assert.fail('worker probe on disable') });
    assert.deepEqual(calls, [true, false]);
});

test('a lost apply response can be read back with no second submission', async () => {
    const check = fixture();
    const apply = check.operations.applyOnce;
    check.operations.applyOnce = async (scope, plan) => {
        await apply(scope, plan);
        throw new Error('lost apply response');
    };
    check.operations.recoverApplied = async (_scope, plan) => {
        assert.equal(plan.input.stationDigest, 'a'.repeat(64));
        check.trace.push('recover');
        return { outcome: 'stored' };
    };
    assert.deepEqual(await runNoAnswerActors(check.args, check.clock), { outcome: 'stored' });
    assert.equal(check.trace.filter(value => value === 'apply').length, 1);
    assert.deepEqual(check.trace.slice(-6), ['apply', 'recover', 'verify', 'stop recipient', 'stop station', 'reseal']);
});

test('exec launcher requires exact candidate image, Unix lane, activation and read-only mounted scope', () => {
    const image = `docker.io/projectpoutine-v2/voice@sha256:${'a'.repeat(64)}`;
    const target = { voicePod: id(9), image, voicewatchSHA256: 'b'.repeat(64), candidateScope: '0123456789' };
    const actor = { name: 'station-no-answer-recipient', image, imagePullPolicy: 'Never',
        securityContext: { runAsUser: 65555, runAsGroup: 65532, readOnlyRootFilesystem: true, allowPrivilegeEscalation: false },
        env: [{ name: 'V2_CALLBACK_STATION_PHYSICAL_RINGING', value: '1' }],
        volumeMounts: [{ name: 'no-answer-recipient-scope', mountPath: '/station-no-answer-scope', readOnly: true },
            { name: 'no-answer-recipient-tls', mountPath: '/station-no-answer-tls', readOnly: true }] };
    const pod = { metadata: { uid: id(9), name: 'voice-qa-0123456789ab-callback', annotations: { 'projectpoutine.station-no-answer-candidate': target.candidateScope },
        labels: { 'projectpoutine.version': 'v2', 'projectpoutine.callback-qualification': 'voice-qa-0123456789ab-callback' } }, spec: {
        nodeName: 'k3d-projectpoutine-v2-dev-server-0', automountServiceAccountToken: false, containers: [actor],
    }, status: { containerStatuses: [{ name: actor.name, imageID: image, ready: true }] } };
    const command = exactNoAnswerActorCommand(target, pod, 'recipient', Date.now() + 4000, 'c'.repeat(64));
    assert.equal(command[3], actor.name);
    assert.match(Buffer.from(command.at(-1).split(' ')[3], 'base64').toString(), /voicewatch station-witness-no-answer-recipient/);
    actor.volumeMounts[0].readOnly = false;
    assert.throws(() => exactNoAnswerActorCommand(target, pod, 'recipient', Date.now() + 4000, 'c'.repeat(64)), /candidate image, identity/);
});

function installedEvidence() {
    const image = `docker.io/projectpoutine-v2/voice@sha256:${'a'.repeat(64)}`;
    const pins = { deploymentUID: '4a0a8333-d8c8-4ca5-8475-36fb6679e559', replicaSetUID: id(21), podUID: id(22),
        tenant: id(23), runtime: id(24), replicaSet: 'voice-switch-12345', pod: 'voice-switch-12345-abcde',
        candidateScope: '0123456789', rollout: '1234567890', deliveryCredentialScope: '2345678901', image,
        voicewatchSHA256: 'b'.repeat(64), workerIngress: '10.43.12.100:9443', workerServerSHA256: 'c'.repeat(64) };
    const name = 'voice-switch';
    const annotations = { 'projectpoutine.station-no-answer-candidate': pins.candidateScope,
        'projectpoutine.station-physical-rollout': pins.rollout };
    const labels = { 'projectpoutine.version': 'v2', 'app.kubernetes.io/name': name };
    const namespace = 'projectpoutine-v2';
    const owner = (kind, name, uid) => ({ apiVersion: 'apps/v1', kind, name, uid, controller: true });
    const worker = (name, extras) => ({ name, image, imagePullPolicy: 'Never', ...extras });
    const running = { name: 'V2_CALLBACK_STATION_PHYSICAL_RINGING', value: '1' };
    const mount = (name, mountPath, readOnly, subPath) => ({ name, mountPath, ...(readOnly ? { readOnly } : {}), ...(subPath ? { subPath } : {}) });
    const volumes = ['no-answer-gate', 'no-answer-admission-scope'].map(name => ({ name, emptyDir: { medium: 'Memory' } }));
    const actors = Object.entries({ station: 65554, recipient: 65555, apply: 65556 }).map(([role, uid]) => {
        const lane = `no-answer-${role}`;
        volumes.push(...['scope', 'tls'].map(suffix => ({ name: `${lane}-${suffix}`, emptyDir: { medium: 'Memory' } })),
            { name: `${lane}-tls-source`, secret: { secretName: `callback-station-delivery-${pins.deliveryCredentialScope}-${lane}` } });
        const env = [{ name: 'V2_CALLBACK_WORKER_INGRESS', value: pins.workerIngress },
            { name: 'V2_CALLBACK_WORKER_SERVER_SHA256', value: pins.workerServerSHA256 }, running];
        const volumeMounts = [mount(`${lane}-scope`, '/station-no-answer-scope', true), mount(`${lane}-tls`, '/station-no-answer-tls', true)];
        if (role !== 'apply') {
            volumes.push({ name: `${lane}-spool`, persistentVolumeClaim: { claimName: `callback-station-${lane}-spool-${pins.candidateScope}` } });
            volumeMounts.push(mount(`${lane}-esl`, '/station-no-answer-scope/input/esl-password', true, 'input/esl-password'),
                mount(`${lane}-spool`, '/station-no-answer-spool', false));
        }
        if (role === 'recipient') volumeMounts.push(mount('no-answer-gate', '/station-no-answer-gate', false));
        return worker(`station-${lane}`, { securityContext: { runAsNonRoot: true, runAsUser: uid, runAsGroup: 65532,
            readOnlyRootFilesystem: true, allowPrivilegeEscalation: false, capabilities: { drop: ['ALL'] } }, env, volumeMounts });
    });
    const admission = worker('station-physical-admission', { securityContext: { runAsUser: 65538, runAsGroup: 65532,
        readOnlyRootFilesystem: true, allowPrivilegeEscalation: false },
        env: [running], volumeMounts: [mount('no-answer-gate', '/station-no-answer-gate', true),
            mount('no-answer-admission-scope', '/station-physical-admission/no-answer.json', true, 'input/no-answer.json')] });
    const publisher = worker('station-completion-plan-publisher', { volumeMounts: [
        mount('no-answer-admission-scope', '/station-no-answer-admission-scope/input', false, 'input')] });
    const containers = [admission, publisher, ...actors, ...Array.from({ length: 22 }, (_, index) => worker(`untouched-${index}`))];
    const initContainers = [worker('station-no-answer-worker-init'), ...Array.from({ length: 5 }, (_, index) => worker(`old-init-${index}`))];
    const spec = { containers, initContainers, volumes, automountServiceAccountToken: false };
    const template = { metadata: { labels, annotations }, spec };
    const deployment = { metadata: { name, uid: pins.deploymentUID, namespace, labels: { 'projectpoutine.version': 'v2' }, generation: 4 },
        spec: { replicas: 1, selector: { matchLabels: { 'app.kubernetes.io/name': name } }, template: structuredClone(template) },
        status: { observedGeneration: 4, readyReplicas: 1 } };
    const replicaSet = { metadata: { name: pins.replicaSet, uid: pins.replicaSetUID, namespace, labels,
        ownerReferences: [owner('Deployment', name, pins.deploymentUID)] },
        spec: { replicas: 1, template: structuredClone(template) }, status: { readyReplicas: 1 } };
    const pod = { metadata: { name: pins.pod, uid: pins.podUID, annotations, namespace, labels,
        ownerReferences: [owner('ReplicaSet', pins.replicaSet, pins.replicaSetUID)] },
        spec: { ...spec, nodeName: 'k3d-projectpoutine-v2-dev-server-0' }, status: { phase: 'Running', conditions: [{ type: 'Ready', status: 'True' }],
            containerStatuses: containers.map(spec => ({ name: spec.name, imageID: image, ready: true })),
            initContainerStatuses: initContainers.map(spec => ({ name: spec.name, imageID: image, state: { terminated: { exitCode: 0 } } })) } };
    return { pins, evidence: { deployment, replicaSet, pod } };
}

test('prepared Station stdin waits for the one-use claim digest and forward cutoff before executing', () => {
    const { pins, evidence } = installedEvidence();
    const originalDeadline = Math.ceil(Date.now()/1000)*1000 + 20000;
    const scope = { tenant:pins.tenant, runtime:pins.runtime, originalDeadline, captureUntil:originalDeadline + 10000,
        claimDeadline:new Date(originalDeadline).toISOString().replace('.000Z','Z'), attempt:id(5), switchCore:id(6),
        adapterBoot:id(7), nonce:id(8), recipient:id(9), recipientReadinessNonce:id(10) };
    const command = preparedStationCommand(pins,evidence,scope);
    assert.deepEqual(command.slice(0,5),['exec','-i',pins.pod,'-c','station-no-answer-station']);
    const script = Buffer.from(command.at(-1).split(' ')[3], 'base64').toString();
    assert.ok(script.includes('STATION_WITNESS_LANE_PREPARED ' + scope.attempt));
    assert.match(script,/read -r -n 80 frame[\s\S]*sha256sum \/station-no-answer-scope\/input\/scope.json[\s\S]*-lt "\$cutoff"[\s\S]*exec .*voicewatch/);
    assert.throws(() => preparedStationCommand(pins,evidence,{ ...scope, runtime:id(51) }),/Foreign/);
    if (process.env.V2_TEST_NO_ANSWER_BASH) {
        const gate = script.slice(script.indexOf('IFS='),script.indexOf('test "$(sha256sum',script.indexOf('IFS=')));
        const read = frame => execFileSync(process.env.V2_TEST_NO_ANSWER_BASH, ['-ec',gate+'printf %s "$expected"'],
            { input:frame, encoding:'utf8', windowsHide:true,timeout:3000 });
        const digest = 'a'.repeat(64);
        assert.equal(read(`${originalDeadline} ${digest}\n`),digest);
        assert.throws(() => read(`${originalDeadline} ${digest}x\n`));
        assert.throws(() => read(`${Date.now()-100} ${digest}\n`));
    }
});

test('installed launch command requires the exact reviewed lineage and selects only the gated recipient command', () => {
    const { pins, evidence } = installedEvidence();
    const command = exactInstalledNoAnswerActorCommand(pins, evidence, 'recipient', Date.now() + 4000, 'd'.repeat(64));
    assert.deepEqual(command.slice(0, 4), ['exec', pins.pod, '-c', 'station-no-answer-recipient']);
    const script = Buffer.from(command.at(-1).split(' ')[3], 'base64').toString();
    assert.match(script, /voicewatch station-witness-no-answer-recipient-gated$/);
    assert.match(script, /\/station-no-answer-scope\/input\/prewarm\.json/);
    assert.throws(() => exactNoAnswerActorCommand({ ...pins, voicePod: pins.podUID }, evidence.pod, 'recipient', Date.now() + 4000,
        'd'.repeat(64)), /isolated V2/);
    evidence.pod.metadata.ownerReferences[0].uid = id(999);
    assert.throws(() => exactInstalledNoAnswerActorCommand(pins, evidence, 'recipient', Date.now() + 4000, 'd'.repeat(64)), /lineage/);
});

test('only Deployment metadata may omit the app label and its exact selector and template remain mandatory', () => {
    const { pins, evidence } = installedEvidence();
    const launch = value => exactInstalledNoAnswerActorCommand(pins, value, 'station', Date.now() + 4000, 'd'.repeat(64));
    assert.doesNotThrow(() => launch(evidence));
    evidence.deployment.metadata.labels['app.kubernetes.io/name'] = 'voice-switch';
    assert.doesNotThrow(() => launch(evidence));
    for (const mutate of [
        value => { value.deployment.metadata.labels['app.kubernetes.io/name'] = 'foreign'; },
        value => { value.deployment.metadata.labels['app.kubernetes.io/name'] = null; },
        value => { delete value.deployment.spec.selector.matchLabels['app.kubernetes.io/name']; },
        value => { value.deployment.spec.selector.matchLabels['projectpoutine.version'] = 'v2'; },
        value => { value.deployment.spec.selector.matchExpressions = [{ key: 'extra', operator: 'Exists' }]; },
        value => { delete value.deployment.spec.template.metadata.labels['app.kubernetes.io/name']; },
        value => { delete value.deployment.spec.template.metadata.labels['projectpoutine.version']; },
        value => { delete value.replicaSet.metadata.labels['app.kubernetes.io/name']; },
        value => { delete value.pod.metadata.labels['app.kubernetes.io/name']; },
    ]) {
        const invalid = structuredClone(evidence);
        mutate(invalid);
        assert.throws(() => launch(invalid), /outside its commissioned lineage/);
    }
});

test('installed launch refuses a changed lane or an admission gate writable by a sibling', () => {
    const { pins, evidence } = installedEvidence();
    evidence.replicaSet.spec.template.spec.containers.find(item => item.name === 'station-no-answer-recipient').volumeMounts[0].readOnly = false;
    assert.throws(() => exactInstalledNoAnswerActorCommand(pins, evidence, 'apply', Date.now() + 4000, 'd'.repeat(64)), /dedicated mounts/);
    evidence.replicaSet.spec.template.spec.containers.find(item => item.name === 'station-no-answer-recipient').volumeMounts[0].readOnly = true;
    evidence.pod.spec.containers.find(item => item.name === 'untouched-0').volumeMounts = [{ name: 'no-answer-gate', mountPath: '/other' }];
    assert.throws(() => exactInstalledNoAnswerActorCommand(pins, evidence, 'recipient', Date.now() + 4000, 'd'.repeat(64)), /admission gate/);
});

test('installed mode requires commissioned pins and a valid local target before any operation', async () => {
    const { evidence } = installedEvidence();
    assert.throws(() => exactInstalledNoAnswerActorCommand({}, evidence, 'recipient', Date.now() + 4000, 'd'.repeat(64)), /commissioned pins/);
    await assert.rejects(runNoAnswerCandidate({ enabled: true, target: { profile: 'installed-local' },
        operations: new Proxy({}, { get() { assert.fail('uncommissioned attempt touched an operation'); } }) }),
    /commissioned pins|pinned local V2 Kubernetes context/);
});

test('candidate entry spawns scoped workers and reads their readiness and commit frames',
    { skip: process.env.V2_QUALIFY_NO_ANSWER_EXEC !== '1' }, async t => {
        const directory = mkdtempSync(join(tmpdir(), 'ppv2-callback333-'));
        t.after(() => rmSync(directory, { recursive: true, force: true }));
        const executable = join(directory, process.platform === 'win32' ? 'kubectl.exe' : 'kubectl');
        execFileSync('go', ['build', '-o', executable, join(__dirname, 'testdata', 'no_answer_kubectl_fixture.go')], { windowsHide: true });
        const now = Date.now();
        const scope = { tenant: id(1), attempt: id(2), runtime: id(3), nonce: id(4), forwardUntil: now + 2000,
            readyUntil: now + 2400, originalDeadline: now + 2500, captureUntil: now + 4000, applyUntil: now + 7000 };
        const podName = 'voice-qa-0123456789ab-callback';
        const image = `docker.io/projectpoutine-v2/voice@sha256:${'e'.repeat(64)}`;
        const kubernetes = join(directory, 'exact-kubeconfig');
        const environment = { V2_QA_NO_ANSWER_TUPLE: `${scope.attempt} ${scope.runtime} ${scope.nonce}`, V2_QA_NO_ANSWER_KUBECONFIG: kubernetes };
        for (const [key, value] of Object.entries(environment)) {
            const previous = process.env[key];
            process.env[key] = value;
            t.after(() => { if (previous === undefined) delete process.env[key]; else process.env[key] = previous; });
        }
        const target = { context: 'k3d-projectpoutine-v2-dev', namespace: 'projectpoutine-v2', kubeconfig: kubernetes,
            kubectl: executable, voicePod: id(9), image, voicewatchSHA256: 'd'.repeat(64), candidateScope: '0123456789' };
        const containers = ['station', 'recipient', 'apply'].map((role, index) => ({ name: `station-no-answer-${role}`, image,
            imagePullPolicy: 'Never', securityContext: { runAsUser: 65554 + index, runAsGroup: 65532, readOnlyRootFilesystem: true,
                allowPrivilegeEscalation: false }, env: [{ name: 'V2_CALLBACK_STATION_PHYSICAL_RINGING', value: '1' }],
            volumeMounts: ['scope', 'tls'].map(kind => ({ name: `no-answer-${role}-${kind}`, mountPath: `/station-no-answer-${kind}`, readOnly: true })) }));
        const pod = { metadata: { name: podName, uid: target.voicePod, annotations: { 'projectpoutine.station-no-answer-candidate': target.candidateScope },
            labels: { 'projectpoutine.version': 'v2', 'projectpoutine.callback-qualification': podName } },
        spec: { containers, nodeName: 'k3d-projectpoutine-v2-dev-server-0', automountServiceAccountToken: false },
        status: { containerStatuses: containers.map(({ name }) => ({ name, imageID: image, ready: true })) } };
        const check = fixture();
        check.operations.readCandidatePod = async () => pod;
        check.operations.publishWitnessScope = async lane => (lane.role === 'station' ? 'a' : 'b').repeat(64);
        check.operations.publishApplyOnce = async (_exact, plan) => {
            assert.ok(Date.now() >= scope.originalDeadline);
            assert.equal(plan.input.attempt, scope.attempt);
            assert.equal(plan.input.stationDigest, 'a'.repeat(64));
            assert.equal(plan.input.recipientDigest, 'b'.repeat(64));
            return 'c'.repeat(64);
        };
        assert.deepEqual(await runNoAnswerCandidate({ enabled: true, scope, target, operations: check.operations }), { outcome: 'stored' });
        assert.deepEqual(check.trace, ['prepare once', 'consume station', 'arm', 'prepare recipient', 'consume recipient', 'forward',
            'read recipient', 'read ownership', 'close station', 'read station', 'verify', 'reseal']);
    });
