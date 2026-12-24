'use strict';

const { createHash } = require('node:crypto');
const { setTimeout: delay } = require('node:timers/promises');

const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const digest = /^(?!0{64}$)[a-f0-9]{64}$/;
const utc = /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{0,5}[1-9]))?Z$/;
const targets = Object.freeze({
    station: { path: '/station-no-answer-station-scope/input/scope.json', strategy: 'exclusive', maxBytes: 2048 },
    recipient: { path: '/station-no-answer-recipient-scope/input/prewarm.json', strategy: 'exclusive', maxBytes: 2048 },
    admission: { path: '/station-no-answer-admission-scope/input/no-answer.json', strategy: 'fill-in-place', maxBytes: 512 },
    apply: { path: '/station-no-answer-apply-scope/input/scope.json', strategy: 'exclusive', maxBytes: 2048 },
});

function timeMicros(stamp) {
    const match = typeof stamp === 'string' && utc.exec(stamp);
    if (!match) return null;
    const millis = Date.parse(`${match[1]}Z`);
    if (!Number.isSafeInteger(millis) || millis <= 0 || new Date(millis).toISOString().slice(0, 19) !== match[1]) return null;
    return BigInt(millis) * 1000n + BigInt((match[2] ?? '').padEnd(6, '0'));
}

function millisUTC(millis) {
    return new Date(millis).toISOString().replace(/\.000Z$/, 'Z').replace(/(\.\d*?[1-9])0+Z$/, '$1Z');
}

function exactKeys(value, keys) {
    return value !== null && typeof value === 'object' && !Array.isArray(value) &&
        Object.keys(value).length === keys.length && keys.every(key => Object.hasOwn(value, key));
}

function boundedJSON(wire, limit, failure) {
    if (typeof wire !== 'string' || !wire.length || Buffer.byteLength(wire) > limit) throw new Error(failure);
    try {
        return JSON.parse(wire);
    } catch {
        throw new Error(failure);
    }
}

function original(scope) {
    const deadline = timeMicros(scope?.claimDeadline);
    const keys = ['tenant', 'attempt', 'runtime', 'switchCore', 'adapterBoot', 'nonce'];
    if (!keys.every(key => typeof scope?.[key] === 'string' && uuid.test(scope[key])) || deadline === null ||
        !Number.isSafeInteger(scope.originalDeadline) || deadline / 1000n !== BigInt(scope.originalDeadline)) {
        throw new Error('The no-answer publication requires the original signed scope.');
    }
    return Object.fromEntries([...keys, 'claimDeadline', 'originalDeadline'].map(key => [key, scope[key]]));
}

function canonicalPrewarm(lane) {
    if (lane.role !== 'recipient' || ![lane.recipient, lane.recipientReadinessNonce].every(value => typeof value === 'string' && uuid.test(value)) ||
        lane.recipient === lane.attempt || lane.recipientReadinessNonce === lane.nonce) {
        throw new Error('The no-answer prewarm requires the original recipient and gate nonce.');
    }
    return JSON.stringify({ tenant: lane.tenant, attempt: lane.attempt, runtime: lane.runtime,
        switchCore: lane.switchCore, adapterBoot: lane.adapterBoot, operatorNonce: lane.nonce, recipient: lane.recipient,
        readinessNonce: lane.recipientReadinessNonce, originalDeadline: lane.claimDeadline });
}

function stationPlan(lane, claimWire) {
    const failure = 'The original no-answer Station claim projection was refused.';
    const claim = boundedJSON(claimWire, 1536, failure);
    const keys = ['tenant', 'attempt', 'runtime', 'core', 'generation', 'digest', 'statusMac', 'issuedAt', 'deadline'];
    const issued = timeMicros(claim?.issuedAt);
    if (lane.role !== 'station' || !exactKeys(claim, keys) ||
        JSON.stringify(Object.fromEntries(keys.map(key => [key, claim[key]]))) !== claimWire ||
        claim.tenant !== lane.tenant || claim.attempt !== lane.attempt || claim.runtime !== lane.runtime ||
        claim.core !== lane.switchCore || claim.generation !== lane.adapterBoot || claim.deadline !== lane.claimDeadline ||
        typeof claim.digest !== 'string' || !digest.test(claim.digest) || claim.digest !== lane.tokenDigest ||
        typeof claim.statusMac !== 'string' || !digest.test(claim.statusMac) || issued === null ||
        !Number.isSafeInteger(lane.forwardUntil) || issued >= BigInt(lane.forwardUntil) * 1000n || issued >= timeMicros(claim.deadline)) {
        throw new Error(failure);
    }
    return JSON.stringify({ nonce: lane.nonce, scope: claim });
}

function createNoAnswerInputPublication({ scope, writeProtectedInput, now = Date.now }) {
    const anchored = original(scope);
    if (typeof writeProtectedInput !== 'function' || typeof now !== 'function') throw new Error('No-answer publication requires its protected write transport.');
    canonicalPrewarm({ ...scope, role: 'recipient' });
    anchored.recipient = scope.recipient;
    anchored.recipientReadinessNonce = scope.recipientReadinessNonce;
    const spent = new Set();

    function authorize(lane) {
        if (!lane || Object.entries(anchored).some(([key, value]) => lane[key] !== value)) {
            throw new Error('The no-answer input is outside the original publication.');
        }
    }

    async function write(role, wire, limit, signal) {
        const { path, strategy, maxBytes } = targets[role];
        if (signal?.aborted || !Number.isSafeInteger(limit) || now() >= limit || spent.has(role) || Buffer.byteLength(wire) > maxBytes) {
            throw new Error('The original no-answer input publication closed or was spent.');
        }
        const sha256 = createHash('sha256').update(wire).digest('hex');
        const identity = { tenant: anchored.tenant, attempt: anchored.attempt, runtime: anchored.runtime,
            nonce: anchored.nonce, container: 'station-completion-plan-publisher', role, path, strategy, mode: '0440', sha256 };
        spent.add(role);
        try {
            const receipt = await writeProtectedInput(Object.freeze({ ...identity, wire, limit }), signal);
            if (now() < limit && !signal?.aborted && exactKeys(receipt, Object.keys(identity)) &&
                Object.entries(identity).every(([key, value]) => receipt[key] === value)) return sha256;
        } catch {
            // An arbitrary subprocess error may contain protected input. Keep only the bounded operation result.
        }
        throw new Error('The protected no-answer input write could not be confirmed.');
    }

    return Object.freeze({
        async publishRecipientPrewarm(lane, signal, wire) {
            authorize(lane);
            const expected = canonicalPrewarm(lane);
            if (wire !== undefined && wire !== expected) throw new Error('The no-answer recipient prewarm projection changed.');
            const cutoff = lane.forwardUntil ?? lane.originalDeadline;
            if (!Number.isSafeInteger(cutoff) || cutoff > lane.originalDeadline) throw new Error('Invalid original recipient prewarm cutoff.');
            return write('recipient', expected, cutoff, signal);
        },
        async publishWitnessScope(lane, signal, claimWire) {
            authorize(lane);
            if (!Number.isSafeInteger(lane.forwardUntil) || lane.forwardUntil > lane.originalDeadline) throw new Error('Invalid original Station cutoff.');
            return write('station', stationPlan(lane, claimWire), lane.forwardUntil, signal);
        },
        async publishAdmission(lane, signal) {
            authorize(lane);
            const ready = timeMicros(lane.readyUntilStamp);
            if (ready === null || !Number.isSafeInteger(lane.readyUntil) || ready / 1000n !== BigInt(lane.readyUntil) ||
                !Number.isSafeInteger(lane.forwardUntil) || lane.forwardUntil > lane.readyUntil || ready > timeMicros(lane.claimDeadline)) {
                throw new Error('The original no-answer admission cutoff could not be verified.');
            }
            return write('admission', JSON.stringify({ operatorNonce: lane.nonce, readyUntil: lane.readyUntilStamp }), lane.forwardUntil, signal);
        },
        async publishApplyOnce(lane, plan, signal) {
            authorize(lane);
            const failure = 'The two-receipt no-answer application projection is outside its original scope or cutoff.';
            const input = plan?.input;
            if (!exactKeys(plan, ['input', 'notBefore', 'expiresAt']) ||
                !exactKeys(input, ['tenant', 'attempt', 'runtime', 'stationDigest', 'recipientDigest']) ||
                input.tenant !== lane.tenant || input.attempt !== lane.attempt || input.runtime !== lane.runtime ||
                ![input.stationDigest, input.recipientDigest].every(value => typeof value === 'string' && digest.test(value)) ||
                input.stationDigest === input.recipientDigest || !Number.isSafeInteger(lane.applyUntil) ||
                lane.applyUntil <= lane.originalDeadline || lane.applyUntil > lane.originalDeadline + 60000 ||
                ![lane.claimDeadline, millisUTC(lane.originalDeadline)].includes(plan.notBefore) || plan.expiresAt !== millisUTC(lane.applyUntil)) {
                throw new Error(failure);
            }
            const exactDeadline = timeMicros(lane.claimDeadline);
            if (now() === lane.originalDeadline && exactDeadline % 1000n !== 0n && !signal?.aborted) {
                // The actor clock wakes at millisecond resolution, while the signed deadline retains microseconds.
                await delay(1, undefined, { signal });
            }
            const current = now();
            if (!Number.isSafeInteger(current) || BigInt(current) * 1000n < exactDeadline || current >= lane.applyUntil) throw new Error(failure);
            const wire = JSON.stringify({ input: { tenant: lane.tenant, attempt: lane.attempt, runtime: lane.runtime,
                stationDigest: input.stationDigest, recipientDigest: input.recipientDigest },
            notBefore: lane.claimDeadline, expiresAt: plan.expiresAt });
            return write('apply', wire, lane.applyUntil, signal);
        },
    });
}

function validateNoAnswerWitnessCommit(record, lane, expectedDigest) {
    return lane != null && record != null && ['station', 'recipient'].includes(lane.role) &&
        ['tenant', 'attempt', 'runtime', 'nonce'].every(key => typeof lane[key] === 'string' && uuid.test(lane[key])) &&
        typeof lane.acquisitionToken === 'string' && uuid.test(lane.acquisitionToken) &&
        typeof expectedDigest === 'string' && digest.test(expectedDigest) && record.digest === expectedDigest &&
        ['tenant', 'attempt', 'runtime', 'nonce', 'role', 'acquisitionToken'].every(key => record[key] === lane[key]);
}

function readNoAnswerApplyReceipt(wire, lane, expected) {
    const failure = 'The no-answer apply receipt does not match the original bounded outcome.';
    const receipt = boundedJSON(wire, 512, failure);
    const originalDeadline = timeMicros(lane?.claimDeadline);
    const occurred = timeMicros(receipt?.occurredAt);
    const deferred = expected?.state === 'callback_deferred';
    const keys = ['outcome', 'interactionId', 'customerAttemptCount', 'state', 'revision'];
    if (deferred) keys.push('dueAt');
    keys.push('occurredAt');
    const due = deferred ? timeMicros(receipt?.dueAt) : null;
    if (!exactKeys(receipt, keys) || JSON.stringify(Object.fromEntries(keys.map(key => [key, receipt[key]]))) !== wire.replace(/\n$/, '') ||
        !['stored', 'replayed'].includes(receipt.outcome) ||
        !['callback_deferred', 'callback_exhausted'].includes(expected?.state) || receipt.state !== expected.state ||
        typeof receipt.interactionId !== 'string' || !uuid.test(receipt.interactionId) || receipt.interactionId !== expected.interactionId ||
        !Number.isSafeInteger(receipt.customerAttemptCount) || receipt.customerAttemptCount < 1 ||
        receipt.customerAttemptCount !== expected.customerAttemptCount || !Number.isSafeInteger(receipt.revision) ||
        receipt.revision < 1 || receipt.revision !== expected.revision || originalDeadline === null || occurred === null ||
        !Number.isSafeInteger(lane.applyUntil) || occurred < originalDeadline || occurred >= BigInt(lane.applyUntil) * 1000n ||
        (deferred && (due === null || !Number.isSafeInteger(expected.delaySeconds) || expected.delaySeconds < 1 ||
            due - occurred !== BigInt(expected.delaySeconds) * 1000000n))) throw new Error(failure);
    return Object.freeze(receipt);
}

module.exports = { createNoAnswerInputPublication, validateNoAnswerWitnessCommit, readNoAnswerApplyReceipt };
