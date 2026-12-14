'use strict';

const { spawn } = require('node:child_process');
const { createHash, randomBytes, randomUUID } = require('node:crypto');
const { resolve } = require('node:path');
const { BoundedLines, canonicalJSON, readPhase, readTransferChallenge } = require('./Register-CallbackStationAttempt.cjs');

const error = 'Installed Station registration did not match its original attempt.';
const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;

function check(valid) {
    if (!valid) throw new Error(error);
}

function prepareRegistration(target, sources, recipient = randomUUID()) {
    const { pins, nativePublicKey } = target;
    const sourceIDs = [sources.native, sources.station, sources.recipient, sources.project];
    check(sourceIDs.every(value => typeof value === 'string' && uuid.exec(value)?.[0] === value) && new Set(sourceIDs).size === 4);
    const readinessProof = randomBytes(32).toString('hex');
    const recipientFrame = readPhase(JSON.stringify({ phase: 'recipient', recipient: {
        challenge: randomUUID(), recipient, request: randomUUID(), readinessNonce: randomUUID(),
        checkpointLeaf: pins.checkpointLeaf, eligibilityLeaf: pins.eligibilityLeaf,
        custodyWitnessLeaf: pins.custodyWitnessLeaf, physicalTransferLeaf: pins.physicalTransferLeaf,
        readinessDigest: createHash('sha256').update(Buffer.from(readinessProof, 'hex')).digest('hex'),
    } }), 'recipient', target);
    const delivery = {
        bridgeRequest: randomUUID(), pickupNativeSource: sources.native, pickupStationSource: sources.station,
        pickupRecipientSource: sources.recipient, pickupProjectSource: sources.project, parkLeaf: pins.parkLeaf,
        bridgeLeaf: pins.bridgeLeaf, nativePublicKey, pickupNativeLeaf: pins.pickupNativeLeaf,
        pickupStationLeaf: pins.pickupStationLeaf, pickupRecipientLeaf: pins.pickupRecipientLeaf,
        pickupProjectLeaf: pins.pickupProjectLeaf,
    };
    const completion = {
        brokerRequest: randomUUID(), brokerLeaf: pins.brokerLeaf, brokerPublicKey: sources['connected-public-key'],
        endLeaf: pins.endLeaf, terminalReportLeaf: pins.terminalReportLeaf, terminalWrapLeaf: pins.terminalWrapLeaf,
    };
    return { recipientFrame, delivery, completion, readinessProof };
}

async function startRegistration(targetReady, sourcePins, path, recipient) {
    const child = spawn(process.execPath, [resolve(__dirname, 'Register-CallbackStationAttempt.cjs'), resolve(path)],
        { windowsHide: true, shell: false, stdio: ['pipe', 'pipe', 'pipe'] });
    const responses = new BoundedLines(child.stdout, 4096, 3, 'installed controller response');
    child.on('error', () => responses.fail());
    child.stdin.on('error', () => responses.fail());
    child.stderr.resume();
    const closed = new Promise(finish => child.once('close', finish));
    const stop = () => { child.stdin.destroy(); child.kill(); };
    let target;
    let prepared;
    try {
        const [verifiedTarget, hello] = await Promise.all([targetReady, responses.next(16000)]);
        check(hello === '{"phase":"ready"}');
        target = verifiedTarget;
        prepared = prepareRegistration(target, sourcePins, recipient);
    } catch (failure) {
        stop();
        throw failure;
    }
    let stage = 'ready';
    let scope;
    return {
        prepared,
        stop,
        async registerRecipient() {
            check(stage === 'ready');
            stage = 'recipient waiting';
            child.stdin.write(JSON.stringify(prepared.recipientFrame) + '\n');
            const reply = canonicalJSON(await responses.next(3000), 3500, error);
            check(Object.keys(reply).join('|') === 'phase|outcome|custodyPlan' && reply.phase === 'recipient' &&
                (reply.outcome === 'registered' || reply.outcome === 'replayed'));
            scope = canonicalJSON(reply.custodyPlan, 1800, error);
            check(scope.tenant === target.scope.tenant && scope.runtime === target.scope.runtime &&
                scope.core === target.scope.switchCore && scope.generation === target.scope.adapterBoot &&
                scope.recipient === prepared.recipientFrame.recipient.recipient && Date.parse(scope.deadline) > Date.now());
            stage = 'recipient committed';
            return reply;
        },
        async registerTransfer(actor) {
            check(stage === 'recipient committed');
            stage = 'transfer waiting';
            const transfer = new BoundedLines(actor.output, 1024, 1, 'native transfer challenge');
            try {
                const until = Date.parse(scope.deadline) - Date.now();
                const grant = canonicalJSON(await transfer.next(until), 1024, error);
                const original = readTransferChallenge(grant, scope);
                const frame = JSON.stringify({ phase: 'delivery', grant, delivery: prepared.delivery, completion: prepared.completion });
                readPhase(frame, 'delivery', target);
                child.stdin.end(frame + '\n');
                const reply = canonicalJSON(await responses.next(original.remaining()), 1024, error);
                check(Object.keys(reply).join('|') === 'phase|delivery|completion|ack' && reply.phase === 'delivery' &&
                    [reply.delivery, reply.completion].every(result => result === 'registered' || result === 'replayed') &&
                    JSON.stringify(reply.ack) === JSON.stringify(original.ack) && !responses.error && !transfer.error);
                original.remaining();
                actor.input.end(JSON.stringify(original.ack) + '\n');
                await actor.closed;
                check(await closed === 0 && !responses.error && !transfer.error);
                stage = 'transferred';
                return { delivery: reply.delivery, completion: reply.completion };
            } catch (failure) {
                actor.stop();
                stop();
                throw failure;
            }
        },
    };
}

module.exports = { prepareRegistration, startRegistration };
