'use strict';

const assert = require('node:assert/strict');
const { test } = require('node:test');
const { buildWrapInput, privateVoiceEndpoint } = require('./CallbackStationWrapInputs.cjs');
const { wrapInputScript } = require('./Publish-CallbackStationCompletionInputs.cjs');

function fixture() {
    const id = index => `10000000-0000-4000-8000-${String(index).padStart(12,'0')}`;
    const plan = { tenant: id(1), runtime: id(3), switchCore: id(4), adapterBoot: id(5), interaction: id(12), offerRevision: '9223372036854775805' };
    const custody = { tenant: id(1), attempt: id(2), runtime: id(3), core: id(4), generation: id(5), recipient: id(6),
        deadline: '2026-12-13T19:08:10.123456Z', captureUntil: '2026-12-13T19:08:30.123456Z' };
    const anchor = JSON.stringify({ tenant: id(1), attempt: id(2), runtime: id(3), switchCore: id(4), adapterBoot: id(5),
        station: id(7), recipient: id(6), grantId: id(8), nonce: id(9), proofDigest: 'c'.repeat(64),
        bridgeSequence: '9007199254740993', commitAt: '2026-12-13T19:08:06.123456Z' }).replace('"9007199254740993"','9007199254740993');
    const pickup = `{"anchor":${anchor},"interactionId":"${id(12)}","revision":9223372036854775807,"eventId":"${id(10)}","projectedAt":"2026-12-13T19:08:07.123456Z"}`;
    const digest = 'd'.repeat(64);
    return {
        input: { plan, custodyPlan: JSON.stringify(custody), pickup,
            terminalAck: `STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_ACK ${custody.attempt} stored ${digest}`,
            endpoint: '10.43.44.85:9443', serverSHA256: 'e'.repeat(64), terminalWrapLeaf: 'f'.repeat(64) },
        custody, digest, grant: id(8),
    };
}

test('produces the precise Wrap wire from the original terminal and Pickup authority', () => {
    const { input, custody, digest, grant } = fixture();
    const sample = Date.parse('2026-12-13T19:08:20Z');
    const batch = buildWrapInput(input, sample);
    assert.equal(batch.deadline, sample + 30000);
    assert.equal(batch.wire, JSON.stringify({ tenant: custody.tenant, attempt: custody.attempt, runtime: custody.runtime, grantId: grant,
        digest, endpoint: input.endpoint, serverSha256: input.serverSHA256, clientSha256: input.terminalWrapLeaf, deadline: '2026-12-13T19:08:50Z' }));
    const nearCutoff = buildWrapInput(input, Date.parse('2026-12-13T19:08:59Z'));
    assert.equal(JSON.parse(nearCutoff.wire).deadline, '2026-12-13T19:09:00.123Z');
    assert.deepEqual(buildWrapInput(input, sample), batch);
    assert.throws(() => buildWrapInput(input, nearCutoff.deadline), /original/);
    const wire = wrapInputScript(batch).split("<<'WRAP_INPUT'\n")[1].split('\n')[0];
    assert.equal(Buffer.from(wire,'base64').toString(), batch.wire);
});

test('rejects another attempt, wrong receipt, unavailable cutoff, or substituted trust', () => {
    const { input, custody } = fixture();
    const sample = Date.parse('2026-12-13T19:08:20Z');
    for (const invalid of [
        { terminalAck: input.terminalAck.replace(custody.attempt,custody.tenant) },
        { terminalAck: input.terminalAck.replace('stored','replayed') },
        { terminalAck: input.terminalAck + '\n' },
        { pickup: input.pickup.replace('9223372036854775807','9223372036854775806') },
        { pickup: input.pickup.replace('9007199254740993','"9007199254740993"') },
        { pickup: input.pickup.replace('07.123456Z','09.123456Z') },
        { custodyPlan: input.custodyPlan.replace('30.123456Z','30.123457Z') },
        { endpoint: '127.0.0.1:9443' },
        { endpoint: '10.43.44.85:443' },
        { terminalWrapLeaf: input.serverSHA256 },
    ]) assert.throws(() => buildWrapInput({ ...input,...invalid }, sample));
    assert.equal(privateVoiceEndpoint('172.32.0.1:9443'),false);
    assert.equal(privateVoiceEndpoint('192.168.1.1:9443'),true);
    assert.equal(privateVoiceEndpoint('10.043.44.85:9443'),false);
});

test('an independently verified receipt can publish only the exact original pair before its authority cutoff', () => {
    const { input, custody, digest, grant } = fixture();
    const current = Date.parse('2026-12-13T19:08:25Z');
    const deadline = current + 1800;
    const terminalProof = { kind: 'verified-installed-terminal', ready: true, tenant: custody.tenant,
        attempt: custody.attempt, runtime: custody.runtime, grantId: grant, digest, deadline };
    const verified = { ...input, terminalAck: undefined, terminalProof };
    const wrap = buildWrapInput(verified, current);
    assert.equal(wrap.deadline, deadline);
    assert.equal(JSON.parse(wrap.wire).digest, digest);
    assert.throws(() => buildWrapInput(verified, deadline));
    assert.throws(() => buildWrapInput({ ...verified, terminalAck: input.terminalAck }, current));
    assert.throws(() => buildWrapInput({ ...verified, terminalProof: { ...terminalProof, grantId: custody.recipient } }, current));
});
