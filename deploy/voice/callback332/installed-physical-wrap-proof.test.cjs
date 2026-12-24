'use strict';

const assert = require('node:assert/strict');
const { test } = require('node:test');
const { readInstalledPhysicalWrapProof } = require('./installed-physical-wrap-proof.cjs');

const id = number => `a3330000-0000-4000-8000-${String(number).padStart(12, '0')}`;
const now = Date.parse('2026-12-17T10:00:00Z');
const stamp = offset => new Date(now + offset).toISOString().replace(/(\.\d*?[1-9])0+Z$/, '$1Z').replace(/\.000Z$/, 'Z');

function fixture() {
    const plan = { tenant: id(1), generation: id(2), voicePod: id(3), runtime: id(4), binding: id(5), queue: id(6),
        observation: id(7), switchCore: id(8), adapterBoot: id(9), interaction: id(10), agent: id(11), reserveRequest: id(12),
        sessionFingerprint: 'a'.repeat(64), tokenDigest: 'b'.repeat(64), offerRevision: 3 };
    const custody = { tenant: plan.tenant, attempt: id(13), runtime: plan.runtime, core: plan.switchCore, generation: plan.adapterBoot,
        recipient: id(14), deadline: stamp(-1000), captureUntil: stamp(19000) };
    const anchor = { tenant: plan.tenant, attempt: custody.attempt, runtime: plan.runtime, switchCore: plan.switchCore,
        adapterBoot: plan.adapterBoot, station: id(15), recipient: custody.recipient, grantId: id(16), nonce: id(17),
        proofDigest: 'c'.repeat(64), bridgeSequence: 100, commitAt: stamp(-3500) };
    const pickup = JSON.stringify({ anchor, interactionId: plan.interaction, revision: 5, eventId: id(18), projectedAt: stamp(-3000) });
    const input = { plan, custodyPlan: JSON.stringify(custody), pickup, endRequestId: id(19), endLeaf: 'd'.repeat(64),
        terminalReportLeaf: 'e'.repeat(64), terminalWrapLeaf: 'f'.repeat(64) };
    const row = { tenant: plan.tenant, attempt: custody.attempt, runtime: plan.runtime, grantId: anchor.grantId,
        digest: '9'.repeat(64), observedAt: stamp(0), deadline: stamp(18000) };
    return { input, row };
}

test('independent durable Wrap proof needs no worker stdout and retains the original cutoff', async () => {
    const { input, row } = fixture();
    const proof = await readInstalledPhysicalWrapProof(async query => {
        assert.match(query, /^BEGIN READ ONLY;/);
        assert.match(query, /callback_physical_end_pilot_claims used/);
        assert.match(query, new RegExp(input.endRequestId));
        assert.match(query, /sha256\(t.canonical_body\)=t.digest/);
        assert.match(query, /sample.now<least\(report.capture_until,report.not_after,wrap.not_after\)/);
        assert.match(query, /callback_physical_terminal_pilot_slot/);
        assert.doesNotMatch(query, /\b(?:UPDATE|DELETE|INSERT|FOR UPDATE|FOR SHARE)\b/);
        return JSON.stringify(row) + '\n';
    }, input, () => now);
    assert.deepEqual(proof, { kind: 'verified-installed-terminal', tenant: row.tenant, attempt: row.attempt,
        runtime: row.runtime, grantId: row.grantId, digest: row.digest, deadline: now + 18000, ready: true });
    assert.equal(Object.isFrozen(proof), true);
});

test('expired, cross-scope, missing and late SQL proofs cannot authorize Wrap', async () => {
    const { input, row } = fixture();
    await assert.rejects(readInstalledPhysicalWrapProof(async () => assert.fail('queried after original capture expiry'), input,
        () => now + 19000), /window has expired/);
    await assert.rejects(readInstalledPhysicalWrapProof(async () => '', input, () => now), /No exact/);
    await assert.rejects(readInstalledPhysicalWrapProof(async () => JSON.stringify({ ...row, grantId: id(20) }), input, () => now), /No exact/);
    await assert.rejects(readInstalledPhysicalWrapProof(async () => JSON.stringify({ ...row, deadline: stamp(20000) }), input, () => now), /No exact/);
    let current = now;
    await assert.rejects(readInstalledPhysicalWrapProof(async () => { current += 18000; return JSON.stringify(row); }, input, () => current), /expired/);
});

test('only an empty read can be polled for a just-committed terminal pair', async () => {
    const { input, row } = fixture();
    let reads = 0;
    const proof = await readInstalledPhysicalWrapProof(async () => ++reads === 1 ? '\n' : JSON.stringify(row), input, () => now);
    assert.equal(proof.digest, row.digest);
    assert.equal(reads, 2);
    reads = 0;
    await assert.rejects(readInstalledPhysicalWrapProof(async () => {
        reads++;
        return '{"unexpected":true}';
    }, input, () => now), /No exact/);
    assert.equal(reads, 1);
});
