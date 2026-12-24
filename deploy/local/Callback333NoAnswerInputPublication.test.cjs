'use strict';

const assert = require('node:assert/strict');
const { execFile } = require('node:child_process');
const { createHash } = require('node:crypto');
const { test } = require('node:test');
const { createNoAnswerInputPublication, validateNoAnswerWitnessCommit, readNoAnswerApplyReceipt } =
    require('./Callback333NoAnswerInputPublication.cjs');

const uid = n => `33000000-0000-4000-8000-${String(n).padStart(12, '0')}`;
const hash = wire => createHash('sha256').update(wire).digest('hex');
const stamp = '2026-12-17T10:25:00.000001Z';
const deadline = Date.parse(stamp);
const scope = Object.freeze({
    tenant: uid(1), attempt: uid(2), runtime: uid(3), switchCore: uid(4), adapterBoot: uid(5), nonce: uid(6),
    recipient: uid(7), recipientReadinessNonce: uid(8), acquisitionToken: uid(9), tokenDigest: 'a'.repeat(64),
    claimDeadline: stamp, originalDeadline: deadline, forwardUntil: deadline - 4000, readyUntil: deadline - 500,
    readyUntilStamp: '2026-12-17T10:24:59.500001Z', applyUntil: deadline + 42000,
});
const claim = JSON.stringify({ tenant: scope.tenant, attempt: scope.attempt, runtime: scope.runtime,
    core: scope.switchCore, generation: scope.adapterBoot, digest: scope.tokenDigest, statusMac: 'b'.repeat(64),
    issuedAt: '2026-12-17T10:24:54.750001Z', deadline: stamp });
const plan = Object.freeze({ input: { tenant: scope.tenant, attempt: scope.attempt, runtime: scope.runtime,
    stationDigest: 'c'.repeat(64), recipientDigest: 'd'.repeat(64) },
notBefore: '2026-12-17T10:25:00Z', expiresAt: '2026-12-17T10:25:42Z' });

function fixture(writeProtectedInput) {
    const writes = [];
    let clock = deadline - 5100;
    return { writes, at: value => { clock = value; }, publisher: createNoAnswerInputPublication({ scope, now: () => clock,
        writeProtectedInput: writeProtectedInput ?? (async request => {
            writes.push(request);
            const { wire, limit, ...ack } = request;
            return ack;
        }) }) };
}

test('projects only canonical protected fields to four distinct fixed targets', async () => {
    const { publisher, writes, at } = fixture();
    const recipient = { ...scope, role: 'recipient' };
    const station = { ...scope, role: 'station' };
    assert.equal(await publisher.publishRecipientPrewarm(recipient), hash(writes[0].wire));
    assert.equal(writes[0].path, '/station-no-answer-recipient-scope/input/prewarm.json');
    assert.deepEqual(Object.keys(JSON.parse(writes[0].wire)), [
        'tenant', 'attempt', 'runtime', 'switchCore', 'adapterBoot', 'operatorNonce', 'recipient', 'readinessNonce', 'originalDeadline',
    ]);
    assert.equal(await publisher.publishWitnessScope(station, undefined, claim), hash(writes[1].wire));
    assert.equal(writes[1].wire, `{"nonce":"${scope.nonce}","scope":${claim}}`);
    await publisher.publishAdmission(scope);
    assert.equal(writes[2].strategy, 'fill-in-place');
    assert.deepEqual(JSON.parse(writes[2].wire), { operatorNonce: scope.nonce, readyUntil: scope.readyUntilStamp });
    at(deadline);
    await assert.rejects(publisher.publishApplyOnce(scope, plan), /outside its original scope or cutoff/);
    at(deadline + 1);
    await publisher.publishApplyOnce(scope, plan);
    assert.equal(writes[3].path, '/station-no-answer-apply-scope/input/scope.json');
    assert.deepEqual(JSON.parse(writes[3].wire), { ...plan, notBefore: stamp });
    assert.equal(new Set(writes.map(item => item.path)).size, 4);
    assert.ok(writes.every(item => item.mode === '0440' && item.container === 'station-completion-plan-publisher'));
});

test('wrong tuple, role, canonical claim and ambiguous transport are refused without leaking payload', async () => {
    const { publisher, writes } = fixture();
    await assert.rejects(publisher.publishRecipientPrewarm({ ...scope, role: 'recipient', recipient: uid(80) }), /outside the original/);
    await assert.rejects(publisher.publishWitnessScope({ ...scope, role: 'recipient' }, undefined, claim), /projection was refused/);
    await assert.rejects(publisher.publishWitnessScope({ ...scope, role: 'station' }, undefined, ` ${claim}`), /projection was refused/);
    await assert.rejects(publisher.publishWitnessScope({ ...scope, role: 'station' }, undefined, 'x'.repeat(1537)), /projection was refused/);
    assert.equal(writes.length, 0);
    const failed = fixture(async ({ wire }) => { throw new Error(wire); }).publisher;
    await assert.rejects(failed.publishWitnessScope({ ...scope, role: 'station' }, undefined, claim), {
        message: 'The protected no-answer input write could not be confirmed.',
    });
    await assert.rejects(failed.publishWitnessScope({ ...scope, role: 'station' }, undefined, claim), /closed or was spent/);
    const drifting = fixture(async ({ wire, limit, ...ack }) => ({ ...ack, sha256: '0'.repeat(64) })).publisher;
    await assert.rejects(drifting.publishWitnessScope({ ...scope, role: 'station' }, undefined, claim), /could not be confirmed/);
});

test('accepts only exact committed witness identity and ordered bounded apply receipt', () => {
    const lane = { ...scope, role: 'station' };
    const receipt = { ...lane, digest: 'c'.repeat(64) };
    assert.equal(validateNoAnswerWitnessCommit(receipt, lane, receipt.digest), true);
    assert.equal(validateNoAnswerWitnessCommit({ ...receipt, acquisitionToken: uid(80) }, lane, receipt.digest), false);
    const expected = { interactionId: uid(10), customerAttemptCount: 1, state: 'callback_deferred', revision: 8, delaySeconds: 60 };
    const result = { outcome: 'stored', interactionId: expected.interactionId, customerAttemptCount: 1, state: expected.state,
        revision: 8, dueAt: '2026-12-17T10:26:01.000001Z', occurredAt: '2026-12-17T10:25:01.000001Z' };
    assert.deepEqual(readNoAnswerApplyReceipt(`${JSON.stringify(result)}\n`, lane, expected), result);
    for (const invalid of [{ ...result, occurredAt: '2026-12-17T10:25:00Z' }, { ...result, dueAt: '2026-12-17T10:26:01Z' },
        { ...result, revision: 7 }, { ...result, missing: false }]) {
        assert.throws(() => readNoAnswerApplyReceipt(JSON.stringify(invalid), lane, expected), /original bounded outcome/);
    }
    assert.throws(() => readNoAnswerApplyReceipt(JSON.stringify(result).replace('"outcome":', '"outcome":"stored","outcome":'), lane, expected),
        /original bounded outcome/);
});

test('injected subprocess consumes private publication only on stdin and confirms its exact digest', {
    skip: process.env.V2_TEST_NO_ANSWER_INPUT_SUBPROCESS !== '1',
}, async () => {
    const { publisher } = fixture(request => new Promise((resolve, reject) => {
        const child = execFile(process.execPath, ['-e', `const hash = require('node:crypto').createHash('sha256');
            process.stdin.on('data', bytes => hash.update(bytes));
            process.stdin.on('end', () => process.stdout.write(hash.digest('hex')));`], { windowsHide: true }, (error, stdout) => {
            if (error) return reject(error);
            const { wire, limit, ...receipt } = request;
            resolve({ ...receipt, sha256: stdout });
        });
        child.stdin.end(request.wire);
    }));
    const expected = hash(`{"nonce":"${scope.nonce}","scope":${claim}}`);
    assert.equal(await publisher.publishWitnessScope({ ...scope, role: 'station' }, undefined, claim), expected);
});
