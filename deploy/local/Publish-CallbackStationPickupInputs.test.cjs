'use strict';

const assert = require('node:assert/strict');
const { createHash } = require('node:crypto');
const { test } = require('node:test');
const { preparePickupContext, nativePickupInputs, connectedInputs, dispatchInputs, pickupInputScript } =
    require('./Publish-CallbackStationPickupInputs.cjs');

const id = n => `11110000-2222-4333-8444-${String(n).padStart(12, '0')}`;
const pin = n => n.toString(16).padStart(64, '0');
const sha = value => createHash('sha256').update(value).digest('hex');
const now = Date.parse('2026-12-13T11:12:12.5Z');
const sequence = '9223372036854775807';

function fixture() {
    const scope = { tenant:id(1), runtime:id(2), switchCore:id(3), adapterBoot:id(4), interaction:id(5), voicePod:id(6),
        offerRevision:9007199254740991, tokenDigest:pin(1) };
    const target = { scope, pins:{ pickupProjectLeaf:pin(21),brokerLeaf:pin(22) } };
    const sources = { native:id(9), station:id(10), recipient:id(11), project:id(12), 'connected-public-key':pin(25) };
    const prepared = {
        recipientFrame:{phase:'recipient',recipient:{recipient:id(13),readinessNonce:id(14)}},
        delivery:{ bridgeRequest:id(15),pickupNativeSource:sources.native,pickupStationSource:sources.station,
            pickupRecipientSource:sources.recipient,pickupProjectSource:sources.project,pickupProjectLeaf:target.pins.pickupProjectLeaf },
        completion:{ brokerRequest:id(16), brokerLeaf:target.pins.brokerLeaf, brokerPublicKey:sources['connected-public-key'] },
    };
    const pinned = {target,sources,prepared,endpoint:'10.43.0.6:9443',serverPin:pin(24)};
    const custodyPlan = JSON.stringify({tenant:scope.tenant,attempt:id(7),runtime:scope.runtime,core:scope.switchCore,
        generation:scope.adapterBoot,recipient:id(13),deadline:'2026-12-13T11:12:20.123456Z',captureUntil:'2026-12-13T11:12:40.123456Z'});
    const proof = {
        tenant:scope.tenant,attempt:id(7),runtime:scope.runtime,switchCore:scope.switchCore,adapterBoot:scope.adapterBoot,station:id(8),
        recipient:id(13),grantId:id(17),nonce:id(14),proofDigest:pin(26),kind:'native_bridge',sourceId:sources.native,
        bridgeSequence:sequence,commitAt:'2026-12-13T11:12:12.123456Z',firstSequence:sequence,lastSequence:sequence,packets:0,
        firstRawAt:'2026-12-13T11:12:12.023456Z',lastRawAt:'2026-12-13T11:12:12.023456Z',observedAt:'2026-12-13T11:12:12.223456Z',
    };
    const ack = {outcome:'stored',digest:'',recordedAt:'2026-12-13T11:12:12.323456Z'};
    return { pinned,custodyPlan,proof,ack,readyUntil:'2026-12-13T11:12:15.123456Z' };
}

function bundle(proof, ack) {
    const raw = JSON.stringify(proof).replaceAll('"' + sequence + '"', sequence);
    return `{"proof":${raw},"ack":${JSON.stringify({...ack,digest:ack.digest || sha(raw)})}}`;
}

function native(value = fixture(), time = now) {
    const scope = preparePickupContext(value.pinned);
    const result = nativePickupInputs(scope, { custodyPlan:value.custodyPlan,
        nativeBundle:bundle(value.proof,value.ack), readyUntil:value.readyUntil }, time);
    return {scope,result};
}

function pickup(result, overrides = {}) {
    const values = { interactionId:id(5), revision:'9007199254740993', eventId:id(18), projectedAt:'2026-12-13T11:12:12.411234Z', ...overrides };
    return `{"anchor":${result.anchor},${JSON.stringify(values).slice(1).replace('"9007199254740993"', '9007199254740993')}`;
}

test('native publishes the exact original Go integer in anchor and projector files', () => {
    const {scope,result} = native();
    assert.equal(result.anchorRequest, `{"anchor":${result.files[1]}}`);
    assert.match(result.files[1], /"bridgeSequence":9223372036854775807,/);
    assert.equal(result.cutoff, Date.parse('2026-12-13T11:12:14.123Z'));
    const [projector] = result.files;
    assert.equal(projector, `{"anchor":${result.files[1]},"originalDeadline":"2026-12-13T11:12:20.123456Z",` +
        `"endpoint":"${scope.endpoint}","serverSha256":"${scope.serverPin}","clientSha256":"${scope.projectLeaf}"}`);
    const command = pickupInputScript('native',result,scope.sources);
    assert.match(command, /mv -T -n "\$first_temp" "\$first_path"/);
    assert.match(command, /mv -T -n "\$second_temp" "\$second_path"/);
    assert.ok(command.indexOf(Buffer.from(projector).toString('base64')) < command.indexOf(Buffer.from(result.anchor).toString('base64')));
    assert.doesNotMatch(command, /BEGIN|INSERT|UPDATE/);
});

test('native enforces equality to registered sources, recipient, nonce, scope, digest and bounded clocks', () => {
    const cases = [
        f => { f.proof.sourceId = id(22); },
        f => { f.proof.recipient = id(22); },
        f => { f.proof.nonce = id(22); },
        f => { f.proof.runtime = id(22); },
        f => { f.proof.attempt = id(22); },
        f => { f.proof.station = f.proof.recipient; },
        f => { f.proof.firstSequence = 37; },
        f => { f.proof.packets = 12; },
        f => { f.proof.observedAt = '2026-12-13T11:12:11Z'; },
        f => { f.ack.outcome = 'replayed'; },
        f => { f.ack.digest = pin(31); },
        f => { f.ack.recordedAt = '2026-12-13T11:12:12.222456Z'; },
        f => { f.readyUntil = '2026-12-13T11:12:12.499999Z'; },
        f => { f.readyUntil = '2026-12-13T11:12:17.123457Z'; },
        f => { f.pinned.prepared.delivery.pickupNativeSource = id(31); },
        f => { f.pinned.prepared.completion.brokerPublicKey = pin(29); },
        f => { f.pinned.endpoint = '127.0.0.1:9443'; },
        f => { f.pinned.serverPin = f.pinned.target.pins.pickupProjectLeaf; },
    ];
    for (const mutate of cases) {
        const value = fixture();
        mutate(value);
        assert.throws(() => native(value), /Station Pickup inputs/);
    }
    const earlier = fixture();
    earlier.readyUntil = '2026-12-13T11:12:13.234567Z';
    assert.equal(native(earlier).result.cutoff, Date.parse('2026-12-13T11:12:13.234Z'));
    assert.throws(() => native(fixture(), Date.parse('2026-12-13T11:12:14.123Z')), /Station Pickup inputs/);
});

test('Connected requires first Pickup actor success, exact committed readback, and earlier setup clock', () => {
    const {scope,result} = native();
    const transfer = {delivery:'registered',completion:'registered'};
    const reply = {pickup:pickup(result),pickupOutcome:'stored',transfer};
    const claimed = connectedInputs(scope,result,reply,now);
    assert.equal(claimed.cutoff, Date.parse(result.readyUntil));
    assert.deepEqual(JSON.parse(claimed.files[0]), {
        tenant:id(1),attempt:id(7),runtime:id(2),request:id(16),switchCore:id(3),adapterBoot:id(4),capabilityDigest:pin(1),
        station:id(8),recipient:id(13),bridgeGrant:id(17),bridgeCommit:result.proof.commitAt,
        setupUntil:result.readyUntil,hardDeadline:result.custody.deadline,attestationPublicKey:pin(25),
    });
    for (const alternate of [
        {pickupOutcome:'replayed'}, {transfer:undefined},
        {pickup:pickup(result,{interactionId:id(24)})},
        {pickup:pickup(result,{revision:'9007199254740992'})},
        {pickup:pickup(result,{projectedAt:'2026-12-13T11:12:12.311234Z'})},
        {pickup:reply.pickup.replace(result.proof.grantId,id(31))},
    ]) {
        assert.throws(() => connectedInputs(scope,result,{...reply,...alternate},now), /Station Pickup inputs/);
    }
    assert.throws(() => connectedInputs(scope,result,reply,claimed.cutoff), /Station Pickup inputs/);
    const late = {...reply,pickup:pickup(result,{projectedAt:'2026-12-13T11:12:14.123456Z'})};
    assert.throws(() => connectedInputs(scope,result,late,Date.parse('2026-12-13T11:12:14.3Z')), /Station Pickup inputs/);
});

test('End dispatch contains only exact tenant/runtime and fixed ClusterIP', () => {
    const {scope} = native();
    const {custodyPlan} = fixture();
    const dispatch = dispatchInputs(scope,custodyPlan,now);
    assert.equal(dispatch.files[0], `{"tenant":"${scope.plan.tenant}","runtime":"${scope.plan.runtime}","address":"${scope.endpoint}"}`);
    assert.throws(() => dispatchInputs(scope,custodyPlan.replace(scope.plan.runtime,id(20)),now), /Station Pickup inputs/);
    assert.throws(() => dispatchInputs(scope,custodyPlan,dispatch.cutoff), /Station Pickup inputs/);
    assert.throws(() => pickupInputScript('other',dispatch,scope.sources), /Station Pickup inputs/);
});
