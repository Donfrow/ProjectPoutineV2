'use strict';

const assert = require('node:assert/strict');
const { createHash } = require('node:crypto');
const { test } = require('node:test');
const { prepareRecipientInputs } = require('./Publish-CallbackStationRecipientInputs.cjs');

function fixture() {
    const id = index => `10000000-0000-4000-8000-${String(index).padStart(12, '0')}`;
    const now = Date.parse('2026-12-13T19:05:10Z');
    const readinessProof = 'c'.repeat(64);
    const custody = {
        tenant: id(1), attempt: id(2), runtime: id(3), core: id(4), generation: id(5), recipient: id(6),
        deadline: '2026-12-13T19:05:15.123456Z', captureUntil: '2026-12-13T19:05:35.123456Z',
    };
    const prior = { phase: 'recipient', recipient: {
        challenge: id(7), recipient: id(6), request: id(8), readinessNonce: id(9),
        readinessDigest: createHash('sha256').update(Buffer.from(readinessProof, 'hex')).digest('hex'),
    } };
    const inputs = {
        plan: { tenant: id(1), runtime: id(3), switchCore: id(4), adapterBoot: id(5), observation: id(10), voicePod: id(11),
            tokenDigest: 'd'.repeat(64) },
        prior, registration: { phase: 'recipient', outcome: 'registered', custodyPlan: JSON.stringify(custody) },
        readinessProof, nativePublicKey: 'e'.repeat(64),
    };
    return { inputs, custody, now };
}

test('publishes the canonical custody bytes, exact worker selectors, and verified readiness proof', () => {
    const { inputs, custody, now } = fixture();
    const batch = prepareRecipientInputs(inputs, now);
    assert.equal(batch.deadline, Date.parse(custody.deadline));
    assert.equal(batch.attempt, custody.attempt);
    assert.equal(Object.keys(batch.files).length, 12);
    assert.equal(batch.files['terminal/scope.json'], inputs.registration.custodyPlan);
    assert.equal(batch.files['transfer.json'], batch.files['transfer-secret/scope.json']);
    assert.equal(JSON.parse(batch.files['transfer.json']).planDigest, createHash('sha256').update(inputs.registration.custodyPlan).digest('hex'));
    assert.equal(batch.files['park-challenge'], inputs.prior.recipient.challenge);
    assert.equal(JSON.parse(batch.files['park-witness/scope.json']).deadline, custody.deadline);
    assert.equal(JSON.parse(batch.files['checkpoint.json']).observationId, inputs.plan.observation);
    assert.equal(JSON.parse(batch.files['transfer-secret/ready.json']).readinessProof, inputs.readinessProof);
    assert.equal(batch.files['receipt-pins/public-key'], inputs.nativePublicKey);
    assert.equal(JSON.parse(batch.files['park-proof/scope.json']).originalDeadline, custody.deadline);
    assert.equal(Object.values(batch.files).filter(value => value.includes(inputs.readinessProof)).length, 1);
    assert.equal(batch.digest, createHash('sha256').update(Object.values(batch.files).join('\n')).digest('hex'));
    inputs.registration.outcome = 'replayed';
    assert.deepEqual(prepareRecipientInputs(inputs, now), batch);
});

test('rejects changed lineage, missing registration, changed secrets, and exact cutoff or altered capture precision', () => {
    for (const mutate of [
        ({ inputs }) => { inputs.registration.outcome = 'pending'; },
        ({ inputs }) => { inputs.plan.adapterBoot = inputs.plan.voicePod; },
        ({ inputs }) => { inputs.prior.recipient.request = inputs.prior.recipient.challenge; },
        ({ inputs }) => { inputs.prior.recipient.recipient = inputs.plan.voicePod; },
        ({ inputs }) => { inputs.readinessProof = 'a'.repeat(64); },
        ({ inputs }) => { inputs.nativePublicKey = '0'.repeat(64); },
        ({ inputs }) => { inputs.registration.custodyPlan += '\n'; },
        ({ inputs, custody }) => { inputs.registration.custodyPlan = JSON.stringify({ ...custody, captureUntil: '2026-12-13T19:05:35.123457Z' }); },
    ]) {
        const input = fixture();
        mutate(input);
        assert.throws(() => prepareRecipientInputs(input.inputs, input.now));
    }
    const { inputs, custody } = fixture();
    assert.throws(() => prepareRecipientInputs(inputs, Date.parse(custody.deadline)), /cutoff/);
});
