'use strict';

const { canonicalJSON } = require('./Register-CallbackStationAttempt.cjs');
const { readAnchor } = require('./Read-CallbackStationPhysicalPickup.cjs');

const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const pin = /^(?!0{64}$)[a-f0-9]{64}$/;
const utc = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,5}[1-9])?Z$/;
const problem = 'The Station Wrap plan does not match its original committed terminal pair.';

function check(valid) {
    if (!valid) throw new Error(problem);
}

function match(value, regex) {
    return typeof value === 'string' && regex.exec(value)?.[0] === value;
}

function keys(value, list) {
    return !!value && typeof value === 'object' && !Array.isArray(value) && Object.keys(value).join('|') === list;
}

function micros(value) {
    check(match(value, utc));
    const seconds = Date.parse(value.slice(0, 19) + 'Z');
    check(Number.isSafeInteger(seconds) && seconds > 0 && new Date(seconds).toISOString().slice(0, 19) === value.slice(0, 19));
    return BigInt(seconds) * 1000n + BigInt(value.slice(20, -1).padEnd(6, '0'));
}

function privateVoiceEndpoint(value) {
    if (!match(value, /^(?:0|[1-9][0-9]{0,2})(?:\.(?:0|[1-9][0-9]{0,2})){3}:9443$/)) return false;
    const octets = value.slice(0, -5).split('.').map(Number);
    return octets.every(octet => octet <= 255) &&
        (octets[0] === 10 || (octets[0] === 172 && octets[1] >= 16 && octets[1] <= 31) ||
            (octets[0] === 192 && octets[1] === 168));
}

function buildWrapInput({ plan, custodyPlan, pickup, terminalAck, terminalProof, endpoint, serverSHA256, terminalWrapLeaf }, now = Date.now()) {
    check(plan && Number.isSafeInteger(now) && now > 0 && privateVoiceEndpoint(endpoint) &&
        match(serverSHA256, pin) && match(terminalWrapLeaf, pin) && serverSHA256 !== terminalWrapLeaf);
    const custody = canonicalJSON(custodyPlan, 1024, problem);
    check(keys(custody, 'tenant|attempt|runtime|core|generation|recipient|deadline|captureUntil') &&
        custody.tenant === plan.tenant && custody.runtime === plan.runtime && custody.core === plan.switchCore &&
        custody.generation === plan.adapterBoot);
    const original = micros(custody.deadline);
    const capture = micros(custody.captureUntil);
    check(capture === original + 20000000n);

    check(typeof pickup === 'string' && pickup.length <= 2000);
    const outer = /^\{"anchor":(\{[^{}]+\}),"interactionId":/.exec(pickup);
    check(outer);
    const anchor = readAnchor(`{"anchor":${outer[1]}}`, plan, now);
    check(anchor.attempt === custody.attempt && anchor.recipient === custody.recipient);
    const protectedPickup = pickup.replace(/"(bridgeSequence|revision)":([1-9][0-9]{0,18})(?=[,}])/g, '"$1":"$2"');
    const row = canonicalJSON(protectedPickup, 2004, problem);
    const offerRevision = typeof plan.offerRevision === 'number' && !Number.isSafeInteger(plan.offerRevision) ? '' : String(plan.offerRevision);
    check(keys(row, 'anchor|interactionId|revision|eventId|projectedAt') && row.interactionId === plan.interaction &&
        match(row.interactionId, uuid) && match(row.eventId, uuid) && ![row.interactionId, anchor.attempt].includes(row.eventId) &&
        match(row.revision, /^[1-9][0-9]{0,18}$/) && BigInt(row.revision) <= 9223372036854775807n &&
        match(offerRevision, /^[1-9][0-9]{0,18}$/) && BigInt(row.revision) === BigInt(offerRevision) + 2n &&
        pickup.includes(`,"revision":${row.revision},"eventId":`));
    const projected = micros(row.projectedAt);
    const commit = micros(anchor.commitAt);
    const sampled = BigInt(now) * 1000n;
    check(commit <= projected && projected < commit + 2000000n && projected < original && projected <= sampled + 999n);

    const ack = typeof terminalAck === 'string' && /^STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_ACK ([a-f0-9-]{36}) stored ([a-f0-9]{64})$/.exec(terminalAck);
    if (terminalProof) {
        check(terminalAck === undefined && terminalProof.kind === 'verified-installed-terminal' && terminalProof.ready === true &&
            terminalProof.tenant === custody.tenant && terminalProof.attempt === custody.attempt && terminalProof.runtime === custody.runtime &&
            terminalProof.grantId === anchor.grantId && match(terminalProof.digest, pin) && Number.isSafeInteger(terminalProof.deadline));
    } else {
        check(ack && ack[0] === terminalAck && ack[1] === custody.attempt && match(ack[2], pin));
    }
    const cutoff = Number((capture + 30000000n) / 1000n);
    const deadline = Math.min(cutoff, now + 30000, terminalProof?.deadline ?? cutoff);
    check(deadline > now);
    const stamp = new Date(deadline).toISOString().replace(/0+Z$/, 'Z').replace('.Z', 'Z');
    const wire = JSON.stringify({ tenant: custody.tenant, attempt: custody.attempt, runtime: custody.runtime, grantId: anchor.grantId,
        digest: terminalProof?.digest ?? ack[2], endpoint, serverSha256: serverSHA256, clientSha256: terminalWrapLeaf, deadline: stamp });
    return { wire, deadline, attempt: custody.attempt };
}

module.exports = { buildWrapInput, privateVoiceEndpoint };
