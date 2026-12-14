'use strict';

const assert = require('node:assert/strict');
const { createHash } = require('node:crypto');
const { test } = require('node:test');
const { prepareMiddleInputs, buildClaimInputs, readParkBundle, buildCustodyInput } = require('./CallbackStationMiddleInputs.cjs');
const { middleInputScript, preparedMiddleCommand } = require('./Publish-CallbackStationMiddleInputs.cjs');

function fixture() {
    const id = index => `10000000-0000-4000-8000-${String(index).padStart(12,'0')}`;
    const time = Date.parse('2026-12-13T19:08:00Z');
    const sha = value => createHash('sha256').update(value).digest('hex');
    const plan = { tenant: id(1), runtime: id(3), switchCore: id(4), adapterBoot: id(5), observation: id(10), voicePod: id(11),
        binding: id(12), queue: id(13), nativeRequest: id(14), tokenDigest: 'f'.repeat(64) };
    const custody = { tenant: id(1), attempt: id(2), runtime: id(3), core: id(4), generation: id(5), recipient: id(6),
        deadline: '2026-12-13T19:08:15.123456Z', captureUntil: '2026-12-13T19:08:35.123456Z' };
    const readinessProof = 'e'.repeat(64);
    const readinessDigest = sha(Buffer.from(readinessProof,'hex'));
    const initial = { plan, prior: { phase: 'recipient', recipient: { challenge: id(7), request: id(8), recipient: id(6),
        readinessNonce: id(9), readinessDigest } }, registration: { phase: 'recipient', outcome: 'registered', custodyPlan: JSON.stringify(custody) },
        readinessProof, nativePublicKey: 'd'.repeat(64), bridgeRequest: id(15) };
    const prepared = prepareMiddleInputs(initial, time);
    const readyUntil = '2026-12-13T19:08:04.123456Z';
    const issuedAt = '2026-12-13T19:08:00.023456Z';
    const claim = JSON.stringify({ outcome: 'stored', tenant: id(1), attempt: id(2), runtime: id(3), request: id(14),
        binding: id(12), queue: id(13), switchCore: id(4), adapterBoot: id(5), observationId: id(10), tokenDigest: plan.tokenDigest,
        issuedAt, deadline: custody.deadline, browserReadyUntil: readyUntil });
    const checkpoint = JSON.stringify({ tenant: id(1), attempt: id(2), runtime: id(3), switchCore: id(4), adapterBoot: id(5),
        observationId: id(10), challenge: id(7), leg: id(16), sequence: '9223372036854775807',
        rawAt: '2026-12-13T19:08:00.120111Z', commitAt: '2026-12-13T19:08:00.12Z', observedAt: '2026-12-13T19:08:00.125Z' })
        .replace('"sequence":"9223372036854775807"', '"sequence":9223372036854775807');
    const parkDigest = sha(checkpoint);
    const parkAck = JSON.stringify({ outcome: 'stored', digest: parkDigest, recordedAt: '2026-12-13T19:08:00.140123Z' });
    const parkBundle = `{"checkpoint":${checkpoint},"parkAck":${parkAck}}`;
    const eligibility = JSON.stringify({ outcome: 'stored', eligibilityId: id(17), expiresAt: '2026-12-13T19:08:01.500111Z' });
    return { time, custody, initial, prepared, claim, readyUntil, issuedAt, parkBundle, parkDigest, checkpoint, eligibility };
}

test('publishes canonical admission and Bridge inputs using both original claim and Browser clocks', () => {
    const f = fixture();
    const batch = buildClaimInputs(f.prepared, f, f.time + 23);
    assert.equal(batch.cutoff, Date.parse(f.readyUntil));
    const expected = { ...f.prepared.transfer, switchCore: f.custody.core, adapterBoot: f.custody.generation,
        stationTokenDigest: f.initial.plan.tokenDigest, readinessDigest: f.initial.prior.recipient.readinessDigest,
        issuedAt: f.issuedAt, physicalBridge: true };
    assert.equal(batch.admission, JSON.stringify(expected));
    assert.equal(batch.bridge, `{"proof":${f.prepared.proof},"request":"${f.initial.bridgeRequest}","setupUntil":"${f.readyUntil}"}`);
    assert.throws(() => buildClaimInputs(f.prepared, { ...f, readyUntil: f.custody.deadline }, f.time + 30), /original/);
    assert.throws(() => buildClaimInputs(f.prepared, { ...f, claim: f.claim.replace('"stored"','"replayed"') }, f.time + 30), /original/);
    assert.throws(() => buildClaimInputs(f.prepared, { ...f, claim: f.claim.replace(f.initial.plan.nativeRequest,f.initial.plan.queue) }, f.time + 30), /original/);
    assert.throws(() => buildClaimInputs(f.prepared, f, batch.cutoff), /original/);
});

test('prepared purposes pin only their authorized scope before accepting one released claim', () => {
    const f = fixture();
    const cutoff = Date.parse(f.custody.deadline);
    const scopeDigest = f.prepared.custodyScopeDigest;
    const decode = args => Buffer.from(args.at(-1).match(/printf %s ([A-Za-z0-9+/=]+) \| base64 -d/)[1], 'base64').toString();
    const admission = decode(preparedMiddleCommand('admission', cutoff, f.custody.attempt, scopeDigest));
    assert.ok(admission.indexOf(scopeDigest) < admission.indexOf('STATION_ADMISSION_PUBLISHER_PREPARED'));
    assert.ok(admission.indexOf('65532:65532:440:1:0') < admission.indexOf('STATION_ADMISSION_PUBLISHER_PREPARED'));
    assert.match(admission, /sh admission "\$until" "\$digest"$/);
    const prefix = `{"proof":${f.prepared.proof},"request":"${f.initial.bridgeRequest}","setupUntil":"`;
    const bridge = decode(preparedMiddleCommand('bridge', cutoff, f.custody.attempt, undefined, prefix));
    assert.ok(bridge.indexOf('test ! -e "$bridge/scope.json"') < bridge.indexOf('STATION_BRIDGE_PUBLISHER_PREPARED'));
    assert.ok(bridge.indexOf('head -c 1449') < bridge.indexOf(Buffer.from(prefix).toString('base64')));
    assert.ok(bridge.indexOf('test "$(date -u -d "$clock" +%s%3N)" = "$until"') < bridge.indexOf('sh bridge "$until" "$digest"'));
    assert.doesNotMatch(bridge, /sha256sum "\$scope"/);
    assert.throws(() => preparedMiddleCommand('bridge', cutoff, f.custody.recipient, undefined, prefix), /scope or cutoff/);
});

test('preserves the native signed int64 and both original acknowledgments in P8', () => {
    const f = fixture();
    const proof = readParkBundle(f.prepared, f.parkBundle, f.time + 140);
    assert.equal(proof.digest, f.parkDigest);
    const input = { ...f, eligibilityParkDigest: proof.digest };
    const p8 = buildCustodyInput(f.prepared, input, f.time + 200);
    assert.equal(p8.wire, f.parkBundle.slice(0,-1) + `,"eligibility":${f.eligibility}}`);
    assert.ok(p8.wire.includes('"sequence":9223372036854775807,'));
    assert.equal(p8.cutoff, f.time + 1500);
    assert.throws(() => buildCustodyInput(f.prepared, input, p8.cutoff), /original/);
    assert.throws(() => buildCustodyInput(f.prepared, { ...input, eligibilityParkDigest: 'a'.repeat(64) }, f.time + 200), /original/);
    assert.throws(() => buildCustodyInput(f.prepared, { ...input, eligibility: f.eligibility.replace('"stored"','"replayed"') }, f.time + 200), /original/);
    assert.throws(() => buildCustodyInput(f.prepared, { ...input, parkBundle: f.parkBundle.replace('9223372036854775807','"9223372036854775807"') }, f.time + 200), /original/);
    assert.throws(() => buildCustodyInput(f.prepared, { ...input, eligibility: f.eligibility.replace('01.500111Z','03.500111Z') }, f.time + 200), /original/);
    const script = middleInputScript('custody',p8.wire,p8.cutoff);
    const wire = script.split("<<'MIDDLE_INPUT'\n")[1].split('\n')[0];
    assert.equal(Buffer.from(wire,'base64').toString(),p8.wire);
    assert.throws(() => middleInputScript('unknown',p8.wire,p8.cutoff), /lane bounds/);
    assert.throws(() => middleInputScript('custody','x'.repeat(1025),p8.cutoff), /lane bounds/);
});
