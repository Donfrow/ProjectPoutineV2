'use strict';

const { createHash } = require('node:crypto');
const { canonicalJSON } = require('./Register-CallbackStationAttempt.cjs');
const { prepareRecipientInputs } = require('./Publish-CallbackStationRecipientInputs.cjs');

const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const utc = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,5}[1-9])?Z$/;
const claimFields = ['outcome','tenant','attempt','runtime','request','binding','queue','switchCore','adapterBoot',
    'observationId','tokenDigest','issuedAt','deadline','browserReadyUntil'];
const checkpointFields = ['tenant','attempt','runtime','switchCore','adapterBoot','observationId','challenge','leg',
    'sequence','rawAt','commitAt','observedAt'];
const invalid = 'Station middle inputs do not match the original committed attempt.';

function check(valid) {
    if (!valid) throw new Error(invalid);
}

function match(value, pattern) {
    return typeof value === 'string' && pattern.exec(value)?.[0] === value;
}

function keys(value, list) {
    return !!value && typeof value === 'object' && !Array.isArray(value) && Object.keys(value).join('|') === list.join('|');
}

function micros(value) {
    check(match(value, utc));
    const roundSeconds = Date.parse(value.slice(0, 19) + 'Z');
    check(Number.isSafeInteger(roundSeconds) && roundSeconds > 0 && new Date(roundSeconds).toISOString().slice(0, 19) === value.slice(0, 19));
    return BigInt(roundSeconds) * 1000n + BigInt(value.slice(20, -1).padEnd(6, '0'));
}

function wallMicros(now) {
    check(Number.isSafeInteger(now) && now > 0);
    return BigInt(now) * 1000n;
}

function prepareMiddleInputs(input, now = Date.now()) {
    const { plan, bridgeRequest } = input;
    const initial = prepareRecipientInputs(input, now);
    const custody = JSON.parse(initial.files['terminal/scope.json']);
    const transfer = JSON.parse(initial.files['transfer.json']);
    const proof = initial.files['park-proof/scope.json'];
    check([plan.binding,plan.queue,plan.nativeRequest,bridgeRequest].every(value => match(value, uuid)) &&
        ![custody.attempt,custody.recipient,transfer.request,transfer.challenge,transfer.readinessNonce,plan.nativeRequest].includes(bridgeRequest));
    return Object.freeze({
        binding: plan.binding, queue: plan.queue, observation: plan.observation, tokenDigest: plan.tokenDigest,
        nativeRequest: plan.nativeRequest, voicePod: initial.voicePod, bridgeRequest, proof,
        custodyScopeDigest: createHash('sha256').update(initial.files['terminal/scope.json']).digest('hex'),
        readinessDigest: input.prior.recipient.readinessDigest,
        custody: Object.freeze(custody), transfer: Object.freeze(transfer),
    });
}

// claim is the first stored native claim wire, or an exact reconstruction from verified committed readback.
// readyUntil is the value independently verified against the original Browser request and bound epoch.
function buildClaimInputs(context, { claim, readyUntil }, now = Date.now()) {
    const saved = canonicalJSON(claim, 1024, invalid);
    const { custody, transfer } = context;
    check(keys(saved, claimFields) && saved.outcome === 'stored' && saved.tenant === custody.tenant &&
        saved.attempt === custody.attempt && saved.runtime === custody.runtime && saved.request === context.nativeRequest &&
        saved.binding === context.binding && saved.queue === context.queue && saved.switchCore === custody.core &&
        saved.adapterBoot === custody.generation && saved.observationId === context.observation &&
        saved.tokenDigest === context.tokenDigest && saved.deadline === custody.deadline && saved.browserReadyUntil === readyUntil);
    const sampled = wallMicros(now);
    const original = micros(saved.deadline);
    const issued = micros(saved.issuedAt);
    const ready = micros(readyUntil);
    check(issued <= sampled + 999n && issued < ready && sampled < ready && ready < original && ready - issued <= 5000000n);
    const cutoff = Number(ready / 1000n);
    check(cutoff > now);
    const admission = JSON.stringify({ ...transfer, switchCore: custody.core, adapterBoot: custody.generation,
        stationTokenDigest: context.tokenDigest, readinessDigest: context.readinessDigest, issuedAt: saved.issuedAt, physicalBridge: true });
    const bridge = `{"proof":${context.proof},"request":${JSON.stringify(context.bridgeRequest)},"setupUntil":${JSON.stringify(readyUntil)}}`;
    return { admission, bridge, cutoff };
}

function readParkBundle(context, parkBundle, now = Date.now()) {
    check(typeof parkBundle === 'string' && parkBundle.length <= 1800);
    const protectedWire = parkBundle.replace(/"sequence":([1-9][0-9]{0,18})(?=,"rawAt":)/, '"sequence":"$1"');
    check(protectedWire !== parkBundle);
    const parsed = canonicalJSON(protectedWire, 1802, invalid);
    check(keys(parsed, ['checkpoint','parkAck']) && keys(parsed.checkpoint, checkpointFields) &&
        keys(parsed.parkAck, ['outcome','digest','recordedAt']));
    const { checkpoint, parkAck } = parsed;
    const { custody, observation, transfer } = context;
    check(/^[1-9][0-9]{0,18}$/.test(checkpoint.sequence) && BigInt(checkpoint.sequence) <= 9223372036854775807n &&
        checkpoint.tenant === custody.tenant && checkpoint.attempt === custody.attempt && checkpoint.runtime === custody.runtime &&
        checkpoint.switchCore === custody.core && checkpoint.adapterBoot === custody.generation && checkpoint.observationId === observation &&
        checkpoint.challenge === transfer.challenge && match(checkpoint.leg, uuid) && ![custody.attempt,custody.recipient].includes(checkpoint.leg));
    const wire = /^\{"checkpoint":(\{[^{}]+\}),"parkAck":(\{[^{}]+\})\}$/.exec(parkBundle);
    check(wire && parkAck.outcome === 'stored' && createHash('sha256').update(wire[1]).digest('hex') === parkAck.digest);
    const observed = micros(checkpoint.observedAt);
    const recorded = micros(parkAck.recordedAt);
    const sampled = wallMicros(now);
    const original = micros(custody.deadline);
    check(micros(checkpoint.rawAt) <= observed && micros(checkpoint.commitAt) <= observed && observed <= recorded &&
        recorded <= sampled + 999n && recorded < original && sampled < original && recorded < observed + 2000000n);
    return { digest: parkAck.digest, checkpoint: wire[1], parkAck: wire[2], observed, recorded, original };
}

// eligibility comes from the original purpose-pinned actor queried with eligibilityParkDigest.
function buildCustodyInput(context, { parkBundle, eligibility, eligibilityParkDigest }, now = Date.now()) {
    const proof = readParkBundle(context, parkBundle, now);
    const ack = canonicalJSON(eligibility, 512, invalid);
    check(eligibilityParkDigest === proof.digest && keys(ack, ['outcome','eligibilityId','expiresAt']) &&
        ack.outcome === 'stored' && match(ack.eligibilityId, uuid) && ack.eligibilityId !== context.custody.attempt);
    const expires = micros(ack.expiresAt);
    check(proof.recorded < expires && expires <= proof.observed + 2000000n && expires <= proof.original);
    const cutoff = Number(expires / 1000n);
    check(cutoff > now);
    return { wire: `{"checkpoint":${proof.checkpoint},"parkAck":${proof.parkAck},"eligibility":${eligibility}}`, cutoff };
}

module.exports = { prepareMiddleInputs, buildClaimInputs, readParkBundle, buildCustodyInput };
