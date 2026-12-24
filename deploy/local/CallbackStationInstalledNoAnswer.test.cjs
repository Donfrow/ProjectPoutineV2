'use strict';

const assert = require('node:assert/strict');
const { PassThrough } = require('node:stream');
const { test } = require('node:test');
const actors = require('./CallbackStationInstalledActors.cjs');
const claim = require('./CallbackStationInstalledClaim.cjs');
const witnesses = require('./Callback333NoAnswerActors.cjs');

const id = n => `333dec16-0000-4000-8000-${String(n).padStart(12, '0')}`;

for (const trial of ['06','07','10']) for (const failPrewarm of [false, true]) test(failPrewarm ?
    trial + ' cold failure identifies the recipient gate without exposing the underlying message' :
    trial + ' does not release the original Browser until all cold claim and recipient lanes are ready', async () => {
    const oldActors = actors.launchInstalledActor;
    const oldClaim = claim.prepareInstalledClaimReader;
    const oldRecipient = witnesses.prepareNoAnswerCandidateRecipient;
    const oldRun = witnesses.runNoAnswerCandidate;
    const exerciseArm = trial === '10' && !failPrewarm;
    const readyBy = Date.now() + 5000;
    const hash = 'f'.repeat(64);
    const oldDiscard = witnesses.discardPreparedNoAnswerCandidateRecipient;
    const setupPath = require.resolve('./CallbackStationInstalledSetup.cjs');
    const oldSetup = require.cache[setupPath];
    const deadline = Date.now() + 20000;
    const stamp = new Date(deadline).toISOString().replace(/\.000Z$/, 'Z').replace(/(\.\d*?[1-9])0+Z$/, '$1Z');
    const target = { noAnswer: true, scope: { voicePod: id(1), tenant: id(2), runtime: id(3), switchCore: id(4), adapterBoot: id(5) } };
    const pod = { metadata: { uid: target.scope.voicePod } };
    const worker = { attempt: id(6), nonce: id(7), executorDigest: 'a'.repeat(64), deadline: stamp };
    const recipient = { recipient: id(8), readinessNonce: id(9) };
    const scope = { ...target.scope, replacementScope: '333dec16'+trial, attempt: worker.attempt, executorNonce: worker.nonce, claimDeadline: stamp,
        originalDeadline: deadline, captureUntil: deadline + 10000, recipient: recipient.recipient, recipientReadinessNonce: recipient.readinessNonce };
    const markers = {
        noAnswerWriter: `STATION_TERMINAL_WRITER_LISTENING ${worker.attempt}`,
        recipientBroker: 'STATION_RECIPIENT_PARK_BROKER_LISTENING',
        noAnswerRecipient: 'STATION_RECIPIENT_RINGING_READER_LISTENING',
        park: `${actors.parkWitnessPreparedMarker} ${worker.attempt}`,
        eligibility: `${actors.eligibilityPreparedMarker} ${worker.attempt}`,
    };
    const launched = new Set();
    const warm = Promise.withResolvers();
    const sql = Promise.withResolvers();
    const token = {};
    let released = false;
    let discarded = false;
    const relay = Promise.withResolvers();
    const subscribed = Promise.withResolvers();
    const releasedInputs = new Map();
    actors.launchInstalledActor = (actual, owner, phase, until, initialHash, prepared, lane) => {
        assert.equal(actual, target);
        assert.equal(owner, pod);
        launched.add(phase);
        const input = new PassThrough();
        const output = new PassThrough();
        if (exerciseArm && lane) input.once('data', chunk => {
            releasedInputs.set(phase, chunk.toString());
            if (phase === 'noAnswerExecutor') output.write(`STATION_EXECUTOR_RELAY_SCOPE ${worker.nonce} ${hash}\n`);
            if (phase === 'noAnswerClaimScope') output.write('claim\n');
            if (phase === 'noAnswerAdmission') output.write(`STATION_PHYSICAL_ADMISSION_READY ${worker.attempt}\n`);
            if (phase === 'parkRelay') output.write(`STATION_RELAY_PARK_SUBSCRIBED ${worker.attempt}\n`);
            if (phase === 'noAnswerRelay') subscribed.promise.then(() => output.write(`STATION_TERMINAL_RELAY_READY ${worker.attempt}\n`));
        });
        const stop = () => { input.destroy(); output.end(); };
        queueMicrotask(() => {
            if (phase === 'browser') {
                output.end(`STATION_BROWSER_ADAPTER_LISTENING ${worker.nonce}\n` +
                    `STATION_BROWSER_ADAPTER_READY ${worker.nonce} ${worker.attempt} ${scope.adapterBoot} ${deadline}000 ${exerciseArm ? readyBy : deadline}000\n`);
            } else if (phase === 'noAnswerRelay') {
                assert.equal(until, scope.captureUntil);
                assert.equal(lane.original, deadline);
                relay.promise.then(() => output.write(`STATION_CLAIM_LANE_PREPARED ${phase} ${worker.attempt}\n`));
            } else if (markers[phase]) output.write(`${markers[phase]}\n`);
            else if (['noAnswerExecutor', 'readyPublisher', 'parkRelay','noAnswerClaimScope','noAnswerAdmission'].includes(phase)) {
                output.write(`STATION_CLAIM_LANE_PREPARED ${phase} ${worker.attempt}\n`);
            }
        });
        return { input, output, stop, running: () => !input.destroyed, closed: Promise.resolve() };
    };
    claim.prepareInstalledClaimReader = () => sql.promise;
    witnesses.prepareNoAnswerCandidateRecipient = ({target}) => {
        assert.equal(target.candidateScope,scope.replacementScope);
        return warm.promise;
    };
    witnesses.discardPreparedNoAnswerCandidateRecipient = async prepared => { assert.equal(prepared, token); discarded = true; };
    if (exerciseArm) witnesses.runNoAnswerCandidate = async ({ operations }) => {
        const signal = new AbortController().signal;
        const station = { role: 'station' };
        const { wire } = await operations.readClaimLatch(scope, signal);
        await operations.publishWitnessScope(station, signal, wire);
        const armed = operations.armStation(station, signal, hash);
        await new Promise(resolve => setImmediate(resolve));
        for (const phase of ['noAnswerRelay','parkRelay']) assert.equal(releasedInputs.get(phase), `${readyBy} ${hash}\n`);
        assert.ok(releasedInputs.has('noAnswerAdmission'));
        assert.equal(releasedInputs.has('readyPublisher'), false);
        subscribed.resolve();
        assert.equal(await armed, true);
        assert.equal(releasedInputs.get('readyPublisher'), `${readyBy - 2350} ${hash}\n`);
        return 'armed';
    };
    delete require.cache[setupPath];
    const setup = require(setupPath);
    try {
        const run = setup.startInstalledNoAnswer({ target, pod, worker, scope,
            releaseBrowser() {
                released = true;
                for (const phase of Object.keys(markers)) assert.ok(launched.has(phase));
                return setup.startInstalledBrowser({ target, pod, worker });
            }, middle: { prepareClaim: async () => {}, prepareCustody: async () => {}, publishClaim: async () => {} },
            registration: { prepared: { recipientFrame: { recipient } }, registerTransfer: async () => {} },
            publication: { publishAdmission: async () => { assert.ok(exerciseArm); return hash; }, publishWitnessScope: async () => {} }, operations: {} });
        const failure = exerciseArm ? run.then(reply => assert.equal(reply.result,'armed')) : assert.rejects(run, failure => {
            if (!failPrewarm) return /original Browser Ready/.test(failure.message);
            const observed = setup.readInstalledStationSetupDiagnostic(failure);
            assert.equal(observed.checkpoint, 'no-answer cold claim, recipient and publisher readiness');
            assert.equal(observed.coldGate, 'recipient prewarm');
            assert.doesNotMatch(failure.message, /private upstream payload/);
            assert.doesNotMatch(JSON.stringify(observed), /private upstream payload/);
            assert.equal(failure.cause.cause.message, 'private upstream payload');
            return true;
        });
        await new Promise(resolve => setImmediate(resolve));
        assert.equal(released, false);
        if (failPrewarm) {
            warm.reject(new Error('private upstream payload'));
            sql.resolve({ stop() {} });
            await failure;
            assert.equal(released, false);
            return;
        }
        warm.resolve(token);
        await new Promise(resolve => setImmediate(resolve));
        assert.equal(released, false);
        sql.resolve({ stop() {}, read: async () => ({}) });
        await new Promise(resolve => setImmediate(resolve));
        assert.ok(launched.has('noAnswerRelay') && launched.has('parkRelay'));
        assert.equal(released, false);
        relay.resolve();
        await failure;
        assert.equal(released, true);
        assert.equal(discarded, true);
    } finally {
        actors.launchInstalledActor = oldActors;
        claim.prepareInstalledClaimReader = oldClaim;
        witnesses.prepareNoAnswerCandidateRecipient = oldRecipient;
        witnesses.runNoAnswerCandidate = oldRun;
        witnesses.discardPreparedNoAnswerCandidateRecipient = oldDiscard;
        if (oldSetup) require.cache[setupPath] = oldSetup;
        else delete require.cache[setupPath];
    }
});
