'use strict';

const assert = require('node:assert/strict');
const { test } = require('node:test');
const { readInstalledNoAnswerReceipt, readInstalledNoAnswerOutcome, waitForInstalledNoAnswerResume } = require('./Callback333NoAnswerProof.cjs');

const id = suffix => `333dec16-0000-4000-8000-${String(suffix).padStart(12, '0')}`;
const scope = { ...Object.fromEntries(['tenant', 'attempt', 'runtime', 'interaction', 'queue', 'binding', 'source', 'agent', 'switchCore',
    'adapterBoot', 'cohort', 'nonce', 'acquisitionToken'].map((key, index) => [key, id(index + 1)])), offerRevision: 2,
    claimDeadline: '2027-01-15T08:00:06.123456Z', originalEnqueuedAt: '2027-01-15T07:59:47.654321Z',
    stationLeaf: 'a'.repeat(64), recipientLeaf: 'b'.repeat(64), applyLeaf: 'c'.repeat(64), planDigest: 'f'.repeat(64) };
const plan = { input: { tenant: scope.tenant, attempt: scope.attempt, runtime: scope.runtime,
    stationDigest: 'd'.repeat(64), recipientDigest: 'e'.repeat(64) } };
const readyMicros = BigInt(Date.parse('2027-01-15T08:00:01Z')) * 1000n + 123456n;
const ringing = { browserReadyAt: '2027-01-15T08:00:01.123456Z', nativeProgressUtcMicros: `${readyMicros + 2650000n}`,
    browserReadyToRingingMicros: 2650000 };
const outcome = { attempt: scope.attempt, interactionId: scope.interaction, revision: 4, state: 'callback_deferred', customerAttemptCount: 1,
    occurredAt: '2027-01-15T08:00:06.646121Z', dueAt: '2027-01-15T08:01:06.646121Z', originalEnqueuedAt: scope.originalEnqueuedAt,
    ...ringing };

for (const trial of ['07','08','09','10','11']) test(`successor ${trial} readback selects only its own immutable commission and intake`, async () => {
    const lane = { ...scope, replacementScope: '333dec16'+trial, role: 'recipient' };
    await assert.rejects(readInstalledNoAnswerReceipt(async query => {
        assert.ok(query.includes(`callback_333_${trial}_live_intake`));
        assert.ok(query.includes(`callback_333_${trial}_live_commission`));
        assert.ok(query.includes(`'333dec16${trial}'`));
        assert.doesNotMatch(query, /333_06|333dec1606/);
        return '';
    }, lane, 'd'.repeat(64)), /No exact independent/);
    await assert.rejects(readInstalledNoAnswerReceipt(async () => assert.fail('unexpected SQL'),
        { ...lane, replacementScope: '333dec1699' }, 'd'.repeat(64)), /Unrecognized no-answer trial/);
});

test('independent receipt readback uses one native lane and fails closed on cross-owner proof', async () => {
    const lane = { ...scope, role: 'recipient' };
    const hash = 'd'.repeat(64);
    const row = { tenant: lane.tenant, attempt: lane.attempt, runtime: lane.runtime, nonce: lane.nonce,
        acquisitionToken: lane.acquisitionToken, role: lane.role, digest: hash, ...ringing };
    assert.deepEqual(await readInstalledNoAnswerReceipt(async query => {
        assert.match(query, /v2_callback_no_answer_recipient_report/);
        assert.doesNotMatch(query, /v2_callback_no_answer_station_report/);
        assert.match(query, /callback_333_06_live_intake/);
        assert.match(query, /callback_333_06_live_commission/);
        assert.match(query, /g\.enabled\)=\(o\.acquired_at,o\.capture_until,o\.capture_until,o\.closed_at IS NULL\)/);
        assert.ok(query.includes(scope.planDigest));
        assert.doesNotMatch(query, /callback_333_no_answer_cohort_acquisition/);
        assert.match(query, /sha256\(r\.canonical_body\)/);
        assert.match(query, /nativeProgressUtcMicros/);
        assert.match(query, /extract\(epoch FROM l\.ready_at\)\*1000000/);
        assert.match(query, /BETWEEN 0 AND 2650000/);
        return JSON.stringify(row);
    }, lane, hash), row);
    await assert.rejects(readInstalledNoAnswerReceipt(async () => JSON.stringify({ ...row, acquisitionToken: id(91) }), lane, hash),
        /original actor/);
    await assert.rejects(readInstalledNoAnswerReceipt(async () => JSON.stringify({ ...row,
        nativeProgressUtcMicros: `${readyMicros + 2650001n}`, browserReadyToRingingMicros: 2650001 }), lane, hash), /original actor/);
    await assert.rejects(readInstalledNoAnswerReceipt(async () => JSON.stringify({ ...row,
        nativeProgressUtcMicros: `${readyMicros + 2649999n}` }), lane, hash), /original actor/);
    await assert.rejects(readInstalledNoAnswerReceipt(async () => assert.fail('invalid scope reached the database'),
        { ...lane, role: "recipient'" }, hash), /invalid no-answer receipt/i);
});

test('independent outcome requires two distinct receipts and retains the original rank and retry budget', async () => {
    assert.deepEqual(await readInstalledNoAnswerOutcome(async query => {
        assert.ok(query.includes(scope.originalEnqueuedAt));
        assert.match(query, /NOT EXISTS \(SELECT FROM v2_voice\.callback_local_preflight_faults/);
        assert.match(query, /callback_local_deferral_due/);
        assert.match(query, /'interaction.callback_deferred'/);
        assert.match(query, /'no-bridge'/);
        assert.match(query, /rr\.canonical_body.*'nativeProgressUtcMicros'/);
        return JSON.stringify(outcome);
    }, scope, plan), outcome);
    await assert.rejects(readInstalledNoAnswerOutcome(async () => JSON.stringify({ ...outcome, customerAttemptCount: 2 }), scope, plan),
        /separate retry budget/);
    await assert.rejects(readInstalledNoAnswerOutcome(async () => JSON.stringify({ ...outcome, originalEnqueuedAt: '2027-01-15T07:59:47.654322Z' }),
        scope, plan), /original work/);
    await assert.rejects(readInstalledNoAnswerOutcome(async () => 'x'.repeat(1025), scope, plan), /invalid independent/i);
});

test('the sealed intake resume readback requires exact observations on both sides of the one-minute due time', async () => {
    const now = Date.now();
    const dueAt = new Date(now + 1000).toISOString();
    const current = { ...outcome, occurredAt: new Date(now - 59000).toISOString(), dueAt };
    const waiting = { status: 'resumed', revision: outcome.revision + 1, source: scope.source, resumedAt: dueAt };
    let reads = 0;
    const result = await waitForInstalledNoAnswerResume(async query => {
        assert.match(query, /a\.enabled\)=\(o\.acquired_at,o\.apply_until,o\.closed_at IS NULL\)/);
        assert.match(query, /h\.occurred_at>=e\.due_at/);
        assert.match(query, /d\.interaction_id IS NULL/);
        assert.match(query, /interaction\.callback_resumed/);
        assert.ok(query.includes(scope.originalEnqueuedAt) && query.includes(dueAt));
        return JSON.stringify(++reads === 1 ? { status: 'before_due', revision: outcome.revision, source: scope.source } : waiting);
    }, scope, plan, current);
    assert.deepEqual(result, { revision: waiting.revision, source: scope.source, resumedAt: dueAt, observedBeforeDue: true });
    await assert.rejects(waitForInstalledNoAnswerResume(async () => JSON.stringify(waiting), scope, plan, current), /both sides/);
    await assert.rejects(waitForInstalledNoAnswerResume(async () => JSON.stringify({ ...waiting, source: id(90) }), scope, plan, current),
        /original source/);
});
