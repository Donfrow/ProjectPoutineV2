'use strict';

const { createHash } = require('node:crypto');
const { canonicalJSON } = require('./Register-CallbackStationAttempt.cjs');
const { readAnchor } = require('./Read-CallbackStationPhysicalPickup.cjs');

const failure = 'Station terminal inputs differ from the original committed Pickup.';
const bridgeScope = ['tenant', 'attempt', 'runtime', 'switchCore', 'adapterBoot', 'station', 'recipient', 'grantId', 'proofDigest'];
const proofFields = [...bridgeScope.slice(0, -1), 'nonce', 'proofDigest', 'kind', 'sourceId', 'bridgeSequence',
    'commitAt', 'firstSequence', 'lastSequence', 'packets', 'firstRawAt', 'lastRawAt', 'observedAt'];
const grantFields = ['outcome', 'grantId', 'tenant', 'attempt', 'runtime', 'request', 'switchCore', 'adapterBoot',
    'station', 'recipient', 'proofDigest', 'anchorDigest', 'v4GrantDigest', 'envelopeDigest', 'originalDeadline', 'executeUntil'];

function check(valid) {
    if (!valid) throw new Error(failure);
}

function sameFields(value, keys) {
    return !!value && Object.keys(value).join('|') === keys.join('|');
}

function micros(value) {
    check(typeof value === 'string' && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,5}[1-9])?Z$/.exec(value)?.[0] === value);
    const seconds = Date.parse(value.slice(0, 19) + 'Z');
    check(Number.isSafeInteger(seconds) && seconds > 0 && new Date(seconds).toISOString().slice(0, 19) === value.slice(0, 19));
    return BigInt(seconds) * 1000n + BigInt(value.slice(20, -1).padEnd(6, '0'));
}

function parseWithExactIntegers(source, limit) {
    const names = 'bridgeSequence|firstSequence|lastSequence|packets|revision';
    const number = '(0|[1-9][0-9]{0,18})';
    const property = `("(?:${names})":)`;
    const protectedText = source.replace(new RegExp(property + number + '(?=[,}])', 'g'), '$1"$2"');
    const parsed = canonicalJSON(protectedText, limit, failure);
    check(protectedText.replace(new RegExp(property + '"' + number + '"(?=[,}])', 'g'), '$1$2') === source);
    return parsed;
}

function prepareCompletionInputs({ plan, custodyPlan, grant, nativeBundle, pickup }, now = Date.now()) {
    const custody = canonicalJSON(custodyPlan, 1800, failure);
    const bridge = canonicalJSON(grant, 1800, failure);
    check(sameFields(bridge, grantFields) && bridge.outcome === 'stored' &&
        [bridge.tenant, bridge.attempt, bridge.runtime, bridge.switchCore, bridge.adapterBoot, bridge.recipient, bridge.originalDeadline].join('|') ===
        [custody.tenant, custody.attempt, custody.runtime, custody.core, custody.generation, custody.recipient, custody.deadline].join('|'));

    const bundle = parseWithExactIntegers(nativeBundle, 3000);
    check(sameFields(bundle, ['proof', 'ack']) && sameFields(bundle.proof, proofFields) &&
        sameFields(bundle.ack, ['outcome', 'digest', 'recordedAt']));
    const rawProof = /^\{"proof":(\{[^{}]+\}),"ack":\{[^{}]+\}\}$/.exec(nativeBundle)?.[1];
    const { proof, ack } = bundle;
    check(rawProof && ack.outcome === 'stored' && ack.digest === createHash('sha256').update(rawProof).digest('hex') &&
        bridgeScope.every(name => bridge[name] === proof[name]) && proof.kind === 'native_bridge' && proof.packets === '0' &&
        proof.firstSequence === proof.bridgeSequence && proof.lastSequence === proof.bridgeSequence && proof.firstRawAt === proof.lastRawAt);
    const anchorFields = [...proofFields.slice(0, 10), 'bridgeSequence', 'commitAt'];
    const anchor = JSON.stringify(Object.fromEntries(anchorFields.map(name => [name, proof[name]])))
        .replace(/"bridgeSequence":"([1-9][0-9]{0,18})"/, '"bridgeSequence":$1');
    readAnchor(`{"anchor":${anchor}}`, plan, now);

    const stored = parseWithExactIntegers(pickup, 2000);
    check(sameFields(stored, ['anchor', 'interactionId', 'revision', 'eventId', 'projectedAt']) &&
        pickup.startsWith(`{"anchor":${anchor},"interactionId":`) && stored.interactionId === plan.interaction &&
        /^[1-9][0-9]{0,18}$/.test(stored.revision) && BigInt(stored.revision) <= 9223372036854775807n &&
        pickup.includes(`,"revision":${stored.revision},"eventId":`));
    const commit = micros(proof.commitAt);
    const observed = micros(proof.observedAt);
    const recorded = micros(ack.recordedAt);
    const projected = micros(stored.projectedAt);
    const original = micros(custody.deadline);
    const host = BigInt(now) * 1000n;
    check(micros(bridge.executeUntil) <= original && commit < micros(bridge.executeUntil) &&
        micros(proof.firstRawAt) <= observed && commit <= observed && observed <= recorded && recorded <= projected &&
        projected <= host + 999n && projected < commit + 2000000n && host < original &&
        micros(custody.captureUntil) === original + 20000000n);

    const captureUntil = JSON.stringify(custody.captureUntil);
    return {
        reporterScope: `{"pickup":${pickup},"captureUntil":${captureUntil}}`,
        writerAudit: `{"grant":${grant},"bridge":${rawProof},"pickup":${pickup},"captureUntil":${captureUntil}}`,
    };
}

module.exports = { prepareCompletionInputs };
