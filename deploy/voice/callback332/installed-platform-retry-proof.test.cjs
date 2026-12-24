'use strict';

const assert = require('node:assert/strict');
const { createHash } = require('node:crypto');
const test = require('node:test');
const { readInstalledPlatformRetry, waitForInstalledPlatformRetryResume } = require('./installed-platform-retry-proof.cjs');

function fixture(observedAt = '2026-12-16T12:13:14.123400Z', canonicalTime = '2026-12-16T12:13:14.1234Z') {
    const ids = Array.from({ length: 11 }, (_, index) => `abc00000-0000-0000-0000-${String(index + 1).padStart(12, '0')}`);
    const [tenant, attempt, runtime, interaction, queue, binding, source, agent, requestId, switchCore, adapterBoot] = ids;
    const scope = { tenant, attempt, runtime, interaction, queue, binding, source, agent, requestId, switchCore, adapterBoot,
        claimLeaf: 'a1'.repeat(32), originalEnqueuedAt: '2026-12-16T12:13:10.000001Z',
        originalDeadline: '2026-12-16T12:13:21.000001Z', browserEpoch: 9, offerRevision: 2, platformMinutes: 5 };
    const report = { tenant, attempt, runtime, request: requestId, switchCore, observedAt: canonicalTime, stage: 'trunk_lookup_failed' };
    const first = { state: 'before_due', requestId, revision: 4, faultCount: 1,
        bodyDigest: createHash('sha256').update(JSON.stringify(report)).digest('hex'), observedAt,
        occurredAt: '2026-12-16T12:13:15.000004Z', dueAt: new Date(Date.now() + 1000).toISOString(), resumedAt: null };
    return { scope, first };
}

test('matches one immutable fault before due and the same naturally resumed work at the original rank', async () => {
    const { scope, first } = fixture();
    const proof = await readInstalledPlatformRetry(query => {
        assert.match(query, /callback_local_preflight_faults/);
        assert.match(query, /x\.claimed_at IS NULL/);
        assert.match(query, /f\.original_enqueued_at/);
        assert.match(query, /NOT EXISTS \(SELECT FROM v2_voice\.callback_station_claims/);
        assert.match(query, /NOT EXISTS \(SELECT FROM v2_voice\.callback_physical_bridge_grants/);
        assert.match(query, /NOT EXISTS \(SELECT FROM v2_voice\.callback_physical_pickups/);
        assert.match(query, /e\.tenant_id,e\.interaction_id,i\.revision,'interaction\.callback_resumed',h\.occurred_at/);
        return JSON.stringify(first);
    }, scope);
    const resumedAt = new Date(Date.parse(first.dueAt) + 2).toISOString();
    const resume = await waitForInstalledPlatformRetryResume(() => JSON.stringify({ ...first, state: 'resumed', resumedAt }), scope, proof);
    assert.deepEqual(resume, { revision: 5, source: scope.source, originalEnqueuedAt: scope.originalEnqueuedAt, resumedAt });
});

test('refuses malformed scope and extra rows without interpreting them as a deferral', async () => {
    const { scope, first } = fixture();
    await assert.rejects(readInstalledPlatformRetry(() => assert.fail('SQL should never run'), { ...scope, binding: "'or true--" }), /exact installed scope/);
    await assert.rejects(readInstalledPlatformRetry(() => JSON.stringify(first) + '\n' + JSON.stringify(first), scope), /one exact durable proof/);
    await assert.rejects(readInstalledPlatformRetry(() => '', scope), /one exact durable proof/);
    await assert.rejects(readInstalledPlatformRetry(() => JSON.stringify({ ...first, faultCount: 2 }), scope), /original attempt/);
    await assert.rejects(readInstalledPlatformRetry(() => JSON.stringify({ ...first, bodyDigest: 'aa'.repeat(32) }), scope), /canonical native report/);
    await assert.rejects(readInstalledPlatformRetry(() => JSON.stringify({ ...first, state: 'pending' }), scope), /before its due time/);
});

test('rejects changed resume evidence and accepts a UTC report on a whole second', async () => {
    const { scope, first } = fixture('2026-12-16T12:13:14.000000Z', '2026-12-16T12:13:14Z');
    assert.deepEqual(await readInstalledPlatformRetry(() => JSON.stringify(first), scope), first);
    await assert.rejects(waitForInstalledPlatformRetryResume(() => JSON.stringify({ ...first,
        state: 'resumed', occurredAt: '2026-12-16T12:13:15.000005Z', resumedAt: first.dueAt }), scope, first), /changed the original/);
});
