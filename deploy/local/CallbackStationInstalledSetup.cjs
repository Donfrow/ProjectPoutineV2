'use strict';

const { spawn } = require('node:child_process');
const { win32 } = require('node:path');
const { performance } = require('node:perf_hooks');
const { BoundedLines, canonicalJSON } = require('./Register-CallbackStationAttempt.cjs');
const diagnosticImages = require('./CallbackStationDiagnosticImages.json');
const { browserPreparedMarker, parkWitnessPreparedMarker, parkWitnessReleaseMarker, eligibilityPreparedMarker,
    launchInstalledActor } = require('./CallbackStationInstalledActors.cjs');
const { readClaim, prepareInstalledClaimReader } = require('./CallbackStationInstalledClaim.cjs');

const uuid = '[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}';
const exactID = new RegExp(`^${uuid}$`);
const exactDeadline = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,5}[1-9])?Z$/;
const error = 'The original installed Station setup did not qualify before its cutoff.';
const startedBrowsers = new WeakMap();
const preparedEligibility = new WeakMap();
const timedNativeMarkers = {
    admission: { STATION_PHYSICAL_ADMISSION_JOINED: 'recipient-native-joined',
        STATION_PHYSICAL_ADMISSION_ORIGINATED: 'recipient-native-originated' },
    recipientProof: { STATION_RECIPIENT_PARK_PROOF_REPORTER_SYNCED: 'recipient-park-spooled' },
    bridge: { STATION_PHYSICAL_BRIDGE_GRANT_REQUEST_DURABLE: 'bridge-request-spooled',
        STATION_PHYSICAL_BRIDGE_GRANT_AUDIT_PUBLISHED: 'bridge-grant-verified',
        STATION_PHYSICAL_BRIDGE_QUEUED: 'bridge-native-queued' },
};

function trackNativeMilestones(output, phase, attempt, onTiming) {
    const markers = timedNativeMarkers[phase];
    if (!onTiming || !markers) return;
    const seen = new Set();
    let pending = '';
    output.on('data', chunk => {
        pending += chunk.toString('utf8');
        if (pending.length > 2048) { pending = ''; return; }
        const lines = pending.split('\n');
        pending = lines.pop();
        for (const line of lines) {
            const [name, id] = line.split(' ', 2);
            if (id?.trim() !== attempt || !Object.hasOwn(markers, name) || seen.has(name)) continue;
            seen.add(name);
            onTiming(markers[name]);
        }
    });
}

class InstalledStationActorFailure extends Error {
    constructor(actor, diagnostic, cause) {
        super(`Original ${actor} actor failed (${diagnostic.code}, ${diagnostic.elapsedMs} ms).`, { cause });
        this.actorCode = diagnostic.code;
    }
}

class InstalledStationSetupFailure extends Error {
    constructor(checkpoint, elapsedMs, cause) {
        super(`Original Station setup stopped at ${checkpoint} after ${elapsedMs} ms.`, { cause });
        this.diagnostic = Object.freeze({ checkpoint, elapsedMs,
            ...(cause instanceof InstalledStationActorFailure ? { actorCode: cause.actorCode } : {}) });
    }
}

function readInstalledStationSetupDiagnostic(failure) {
    return failure instanceof InstalledStationSetupFailure ? failure.diagnostic : undefined;
}

function check(valid) {
    if (!valid) throw new Error(error);
}

function microsStamp(value) {
    const fraction = (value % 1000000n).toString().padStart(6, '0').replace(/0+$/, '');
    const iso = new Date(Number(value / 1000000n) * 1000).toISOString();
    return iso.slice(0, 19) + (fraction ? '.' + fraction : '') + 'Z';
}

function qualifyBrowserReady(original, ready, deadline, now = Date.now()) {
    check(microsStamp(original) === deadline);
    if (ready >= original) throw new Error('The original Browser Ready window leaves no time for the connected lease.');
    const readyBy = Number(ready / 1000n);
    check(readyBy > now);
    return { readyUntil: microsStamp(ready), readyBy };
}

async function marker(actor, pattern, until) {
    for (;;) {
        const line = await actor.lines.next(Math.floor(until - Date.now()));
        const match = pattern.exec(line);
        if (match) return match;
    }
}

async function waitForInstalledBrowserListener(actor, nonce, cutoff) {
    check(new RegExp(`^${uuid}$`).test(nonce) && Number.isSafeInteger(cutoff) && cutoff > Date.now());
    await marker(actor, new RegExp(`^STATION_BROWSER_ADAPTER_LISTENING ${nonce}$`), cutoff);
    check(cutoff > Date.now());
}

async function observeInstalledActorFailure(actor, name, operation) {
    try {
        return await operation;
    } catch (failure) {
        let timer;
        try {
            await Promise.race([actor.closed.catch(() => {}), new Promise(resolve => { timer = setTimeout(resolve, 80); })]);
        } finally {
            clearTimeout(timer);
        }
        const detail = actor.readDiagnostic?.();
        if (detail) throw new InstalledStationActorFailure(name, detail, failure);
        throw failure;
    }
}

async function waitForPreparedParkWitness(witness, attempt, cutoff) {
    check(exactID.exec(attempt)?.[0] === attempt && Number.isSafeInteger(cutoff) && cutoff > Date.now());
    const prepared = await observeInstalledActorFailure(witness, 'Park witness', witness.lines.next(cutoff - Date.now()));
    check(prepared === `${parkWitnessPreparedMarker} ${attempt}` && witness.running() && cutoff > Date.now());
}

async function releasePreparedParkWitness(witness, relay, attempt, cutoff) {
    check(exactID.exec(attempt)?.[0] === attempt && Number.isSafeInteger(cutoff) && cutoff > Date.now() &&
        witness.running() && !witness.input.writableEnded);
    await marker(relay, new RegExp(`^STATION_RELAY_PARK_AVAILABLE ${attempt}$`), cutoff);
    check(cutoff > Date.now() && witness.running() && !witness.input.writableEnded);
    witness.input.end(`${parkWitnessReleaseMarker} ${attempt}\n`);
}

function attachInstalledBrowser(target, pod, worker, actor, onTiming) {
    const deadline = Date.parse(worker.deadline);
    check(deadline > Date.now() && deadline - Date.now() <= 30000 &&
        pod.metadata.uid === target.scope.voicePod && [worker.attempt, worker.nonce].every(id => exactID.test(id)));
    const listening = observeInstalledActorFailure(actor, 'Browser', waitForInstalledBrowserListener(actor, worker.nonce, deadline));
    listening.catch(() => {});
    if (onTiming) {
        const leaseAbort = new RegExp(`^STATION_BROWSER_ADAPTER_OWNER_LEASE_ABORT ${worker.nonce} ` +
            'phase=(initial|heartbeat|evidence) reason=(waiting_for_read|cutoff|peer_before_read|read_deadline|unconfirmed_response|denied|peer_after_read|lease_scope) ' +
            'http=(0|[1-5][0-9]{2}) peer=(new|connecting|connected|disconnected|failed|closed) elapsed_ms=[0-9]{1,4} remaining_ms=-?[0-9]{1,6}$');
        let pending = '';
        let noted = false;
        actor.output.on('data', chunk => {
            if (noted) return;
            const lines = (pending + chunk.toString('utf8')).split('\n');
            pending = lines.pop();
            if (pending.length > 512) pending = '';
            for (const line of lines) {
                const abort = leaseAbort.exec(line);
                if (!abort) continue;
                noted = true;
                onTiming(`browser-owner-${abort[1]}-${abort[2]}-http-${abort[3]}-peer-${abort[4]}`);
                break;
            }
        });
    }
    const handle = Object.freeze({ stop: actor.stop });
    startedBrowsers.set(handle, { target, pod, worker, nonce: worker.nonce, attempt: worker.attempt, deadline, actor, listening });
    return handle;
}

function startInstalledBrowser({ target, pod, worker }) {
    const deadline = Date.parse(worker.deadline);
    check(deadline > Date.now() && deadline - Date.now() <= 30000 &&
        pod.metadata.uid === target.scope.voicePod && [worker.attempt, worker.nonce].every(id => exactID.test(id)));
    const actor = launchInstalledActor(target, pod, 'browser', deadline + 20000);
    actor.lines = new BoundedLines(actor.output, 4096, 100, 'browser');
    return attachInstalledBrowser(target, pod, worker, actor);
}

function browserReleaseFrame(worker, cutoff, now = Date.now()) {
    const { nonce, attempt, browserRequest, runtime, browserRevision, deadline, browserDigest } = worker;
    const expires = Date.parse(deadline);
    check([nonce, attempt, browserRequest, runtime].every(id => typeof id === 'string' && exactID.exec(id)?.[0] === id) &&
        Number.isSafeInteger(browserRevision) && browserRevision > 0 && typeof deadline === 'string' && exactDeadline.exec(deadline)?.[0] === deadline &&
        expires > now && expires - now <= 30000 && expires + 20000 < cutoff && new Date(expires).toISOString().slice(0, 19) === deadline.slice(0, 19) &&
        typeof browserDigest === 'string' && /^[a-f0-9]{64}$/.exec(browserDigest)?.[0] === browserDigest);
    return `release ${nonce} ${attempt} ${browserRequest} ${runtime} ${browserRevision} ${deadline} ${browserDigest}\n`;
}

function exactBrowserTargetPath(path) {
    check(typeof path === 'string' && /^[a-zA-Z]:[\\/]/.test(path) && win32.isAbsolute(path));
    return win32.normalize(path).toLowerCase();
}

async function prepareInstalledBrowser({ target, pod, cutoff }) {
    const { scope: { voicePod, tenant, switchCore }, context, namespace } = target;
    const kubectl = exactBrowserTargetPath(target.kubectl);
    const kubeconfig = exactBrowserTargetPath(target.kubeconfig);
    check(typeof switchCore === 'string' && exactID.exec(switchCore)?.[0] === switchCore);
    const actor = launchInstalledActor(target, pod, 'browser', cutoff, undefined, true);
    actor.lines = new BoundedLines(actor.output, 4096, 100, 'browser');
    let released = false;
    function assertAlive(originalDeadline) {
        check(!released && actor.running() && !actor.lines.ended && !actor.lines.error && actor.lines.lines.length === 0 &&
            cutoff > Date.now() && (originalDeadline === undefined || Number.isSafeInteger(originalDeadline) &&
                originalDeadline > Date.now() && originalDeadline + 20000 < cutoff));
    }
    try {
        const marker = await observeInstalledActorFailure(actor, 'Browser', actor.lines.next(cutoff - Date.now()));
        check(marker === browserPreparedMarker);
        assertAlive();
    } catch (failure) {
        actor.stop();
        throw failure;
    }
    return Object.freeze({
        stop: actor.stop,
        assertAlive,
        release({ target: original, worker, onTiming }) {
            assertAlive(Date.parse(worker.deadline));
            check(original.scope.voicePod === voicePod && original.scope.tenant === tenant &&
                original.scope.switchCore === switchCore && exactBrowserTargetPath(original.kubectl) === kubectl &&
                exactBrowserTargetPath(original.kubeconfig) === kubeconfig && original.context === context && original.namespace === namespace);
            const frame = browserReleaseFrame({ ...worker, runtime: original.scope.runtime }, cutoff);
            const handle = attachInstalledBrowser(original, pod, worker, actor, onTiming);
            released = true;
            actor.input.end(frame);
            return handle;
        },
    });
}

async function qualifyReady(target, pod, nonce, scopeDigest, cutoff) {
    check(new RegExp(`^${uuid}$`).test(nonce) && /^[0-9a-f]{64}$/.test(scopeDigest) &&
        Number.isSafeInteger(cutoff) && cutoff > Date.now());
    const guard = `set -eu
test "$(id -u):$(id -g)" = 65532:65532
test "$(date +%s%3N)" -lt "${cutoff}"
test "$(sha256sum /station-relay-control/input/scope.json | cut -d ' ' -f 1)" = "${scopeDigest}"
umask 077
file=$(mktemp /station-executor/.ready.XXXXXXXX)
trap 'rm -f "$file"' EXIT
printf '%s %s\\n' "${nonce}" "${scopeDigest}" > "$file"
test "$(date +%s%3N)" -lt "${cutoff}"
mv -T -n "$file" /station-executor/ready
test ! -e "$file"`;
    const encoded = Buffer.from(guard).toString('base64');
    const args = ['--kubeconfig', target.kubeconfig, '--context', target.context, '-n', target.namespace,
        'exec', pod.metadata.name, '-c', 'voice-switch', '--', '/bin/bash', '-ec', `source <(printf %s ${encoded} | base64 -d)`];
    await new Promise((resolve, reject) => {
        const child = spawn(target.kubectl, args, { windowsHide: true, stdio: 'ignore' });
        const timer = setTimeout(() => child.kill(), Math.max(1, cutoff - Date.now()));
        child.once('error', () => reject(new Error(error)));
        child.once('close', status => {
            clearTimeout(timer);
            if (status === 0 && Date.now() < cutoff) resolve();
            else reject(new Error(error));
        });
    });
}

async function waitForPreparedEligibility(actor, attempt, readyBy) {
    check(exactID.exec(attempt)?.[0] === attempt && Number.isSafeInteger(readyBy) && readyBy > Date.now());
    await marker(actor, new RegExp(`^${eligibilityPreparedMarker} ${attempt}$`), readyBy);
    check(actor.running() && readyBy > Date.now() && !preparedEligibility.has(actor));
    preparedEligibility.set(actor, { attempt, readyBy });
}

function releasePreparedEligibility(actor, attempt, parkDigest, readyBy) {
    const prepared = preparedEligibility.get(actor);
    check(prepared && prepared.attempt === attempt && prepared.readyBy === readyBy && readyBy > Date.now() &&
        typeof parkDigest === 'string' && /^[a-f0-9]{64}$/.exec(parkDigest)?.[0] === parkDigest &&
        actor.running() && !actor.input.writableEnded);
    preparedEligibility.delete(actor);
    actor.input.end(`${readyBy} ${parkDigest}\n`);
}

async function startInstalledSetup({ target, pod, worker, middle, registration, onActors, onTiming, onVerifiedReady, earlyBrowser,
    parkGate = false, fastTransfer = false, fastClaim = false }) {
    const pickupAfterReady = typeof target.scope.tenant === 'string' && (
        (diagnosticImages.seventeenthReplacement === '332dec13fd' && target.scope.tenant === diagnosticImages.seventeenthTenant) ||
        (diagnosticImages.eighteenthReplacement === '332dec13fe' && target.scope.tenant === diagnosticImages.eighteenthTenant) ||
        (diagnosticImages.nineteenthReplacement === '332dec13ff' && target.scope.tenant === diagnosticImages.nineteenthTenant));
    const claimTenant = typeof target.scope.tenant === 'string' && (
        (diagnosticImages.fifteenthReplacement === '332dec13fb' && target.scope.tenant === diagnosticImages.fifteenthTenant) ||
        (diagnosticImages.sixteenthReplacement === '332dec13fc' && target.scope.tenant === diagnosticImages.sixteenthTenant) ||
        pickupAfterReady);
    const transferTenant = typeof target.scope.tenant === 'string' && (
        (diagnosticImages.thirteenthReplacement === '332dec13f9' && target.scope.tenant === diagnosticImages.thirteenthTenant) ||
        (diagnosticImages.fourteenthReplacement === '332dec13fa' && target.scope.tenant === diagnosticImages.fourteenthTenant) ||
        claimTenant);
    const gatedTenant = (diagnosticImages.tenthReplacement === '332dec13f6' && target.scope.tenant === diagnosticImages.tenthTenant) ||
        (diagnosticImages.eleventhReplacement === '332dec13f7' && target.scope.tenant === diagnosticImages.eleventhTenant) ||
        (diagnosticImages.twelfthReplacement === '332dec13f8' && target.scope.tenant === diagnosticImages.twelfthTenant) || transferTenant;
    check(pod.metadata.uid === target.scope.voicePod &&
        (pickupAfterReady ? typeof onVerifiedReady === 'function' : onVerifiedReady === undefined) &&
        (fastClaim ? fastClaim === true && fastTransfer && claimTenant && typeof middle?.prepareClaim === 'function' :
            fastClaim === false && !claimTenant) &&
        (fastTransfer ? fastTransfer === true && transferTenant && parkGate && typeof middle?.prepareCustody === 'function' :
            fastTransfer === false && !transferTenant) &&
        [worker.attempt, worker.nonce].every(id => new RegExp(`^${uuid}$`).test(id)) &&
        (parkGate === false || (parkGate === true && earlyBrowser && gatedTenant && typeof target.scope.tenant === 'string' &&
            exactID.exec(target.scope.tenant)?.[0] === target.scope.tenant)));
    const deadline = Date.parse(worker.deadline);
    check(deadline > Date.now() && deadline - Date.now() <= 30000);
    const capture = deadline + 20000;
    const actors = new Map();
    const warmed = new Map();
    let claimReader;
    let claimPublishers;
    function start(phase, until, scopeDigest, lane) {
        const actor = launchInstalledActor(target, pod, phase, until, scopeDigest, false, lane);
        actors.set(phase, actor);
        if (phase !== 'transfer') actor.lines = new BoundedLines(actor.output, 4096, 100, phase);
        trackNativeMilestones(actor.output, phase, worker.attempt, onTiming);
        return actor;
    }
    async function releaseClaimActor(phase, digest, readyBy) {
        const prepared = warmed.get(phase);
        check(prepared && !prepared.released && typeof digest === 'string' && /^[a-f0-9]{64}$/.exec(digest)?.[0] === digest &&
            Date.now() < readyBy && readyBy < deadline);
        await prepared.listening;
        check(!prepared.released && prepared.actor.running() && !prepared.actor.input.writableEnded &&
            Date.now() < readyBy && performance.now() < prepared.started + (readyBy - prepared.wall));
        prepared.released = true;
        prepared.actor.input.end(readyBy + ' ' + digest + '\n');
        return prepared.actor;
    }
    function abort() {
        for (const actor of actors.values()) actor.stop();
        if (claimReader) claimReader.then(reader => reader.stop(), () => {});
        middle.stop?.();
        registration.stop();
    }
    if (onActors) onActors({ actors, start, abort });
    const began = performance.now();
    let checkpoint = 'Browser listener';
    try {
        const handle = earlyBrowser || startInstalledBrowser({ target, pod, worker });
        const browserRecord = startedBrowsers.get(handle);
        check(browserRecord && browserRecord.target === target && browserRecord.pod === pod && browserRecord.worker === worker &&
            browserRecord.nonce === worker.nonce && browserRecord.attempt === worker.attempt && browserRecord.deadline === deadline);
        startedBrowsers.delete(handle);
        const browser = browserRecord.actor;
        actors.set('browser', browser);
        await browserRecord.listening;
        checkpoint = 'Browser Ready';
        if (fastClaim) {
            const lane = { tenant: target.scope.tenant, attempt: worker.attempt, nonce: worker.nonce,
                executorDigest: worker.executorDigest, original: deadline };
            for (const phase of ['executor', 'relay', 'parkRelay', 'readyPublisher']) {
                const wall = Date.now();
                const started = performance.now();
                const actor = start(phase, phase === 'relay' ? capture : deadline, undefined, lane);
                const listening = observeInstalledActorFailure(actor, phase, actor.lines.next(deadline - Date.now()))
                    .then(first => check(first === 'STATION_CLAIM_LANE_PREPARED ' + phase + ' ' + worker.attempt));
                listening.catch(() => {});
                warmed.set(phase, { actor, listening, started, wall, released: false });
            }
            claimReader = prepareInstalledClaimReader(target, deadline);
            claimPublishers = middle.prepareClaim();
            claimReader.catch(() => {});
            claimPublishers.catch(() => {});
        }
        const earlyEligibility = fastTransfer ? start('eligibility', deadline, worker.attempt) : null;
        const custodyPrepared = fastTransfer ? middle.prepareCustody() : undefined;
        custodyPrepared?.catch(() => {});
        const writer = start('custodyWriter', capture);
        const reader = start('recipientReader', capture);
        const broker = start('recipientBroker', deadline);
        const report = start('custodyReport', deadline);
        const transfer = start('transfer', deadline);
        const transferred = registration.registerTransfer(transfer);
        transferred.catch(() => {});
        start('pickupNative', deadline);
        start('pickupProject', deadline);
        const ready = await observeInstalledActorFailure(browser, 'Browser', marker(browser,
            new RegExp(`^STATION_BROWSER_ADAPTER_READY ${worker.nonce} ${worker.attempt} ${target.scope.adapterBoot} ([1-9][0-9]{0,15}) ([1-9][0-9]{0,15})$`), deadline));
        const { readyUntil, readyBy } = qualifyBrowserReady(BigInt(ready[1]), BigInt(ready[2]), worker.deadline);
        onTiming?.('ready');
        onVerifiedReady?.();
        checkpoint = 'native Station claim';
        const executor = fastClaim ? await releaseClaimActor('executor', worker.executorDigest, readyBy) : start('executor', readyBy);
        const scope = await observeInstalledActorFailure(executor, 'executor', marker(executor,
            new RegExp(`^STATION_EXECUTOR_RELAY_SCOPE ${worker.nonce} ([a-f0-9]{64})$`), readyBy));
        onTiming?.('claim-scope');
        checkpoint = 'native Station relay subscriptions';
        const relayReady = fastClaim ? releaseClaimActor('relay', scope[1], readyBy) : Promise.resolve(start('relay', capture, scope[1]));
        const parkRelayReady = fastClaim ? releaseClaimActor('parkRelay', scope[1], readyBy) : Promise.resolve(start('parkRelay', readyBy, scope[1]));
        const park = start('park', readyBy, parkGate ? worker.attempt : undefined);
        const claimRead = fastClaim ? claimReader.then(reader => reader.read(target, worker, readyUntil, scope[0])) :
            readClaim(target, worker, readyUntil);
        const plans = Promise.all([claimRead, claimPublishers]).then(([claim]) => middle.publishClaim({ claim, readyUntil }));
        const [qualification, , , parkRelay] = await Promise.all([
            plans,
            marker(writer, new RegExp(`^STATION_TERMINAL_WRITER_LISTENING ${worker.attempt}$`), readyBy),
            relayReady.then(relay => marker(relay, new RegExp(`^STATION_TERMINAL_RELAY_READY ${worker.attempt}$`), readyBy)),
            parkRelayReady.then(async relay => {
                await marker(relay, new RegExp(`^STATION_RELAY_PARK_SUBSCRIBED ${worker.attempt}$`), readyBy);
                return relay;
            }),
            marker(reader, /^STATION_RECIPIENT_PARK_READER_LISTENING$/, readyBy),
            marker(broker, /^STATION_RECIPIENT_PARK_BROKER_LISTENING$/, readyBy),
            parkGate ? waitForPreparedParkWitness(park, worker.attempt, readyBy) : undefined,
        ]);
        onTiming?.('claim-published');
        const admission = start('admission', readyBy);
        const bridge = start('bridge', readyBy);
        const recipientProof = start('recipientProof', readyBy);
        checkpoint = 'native admission and bridge listeners';
        await Promise.all([
            marker(admission, new RegExp(`^STATION_PHYSICAL_ADMISSION_READY ${worker.attempt}$`), readyBy),
            marker(bridge, new RegExp(`^STATION_PHYSICAL_BRIDGE_GRANT_WAITING ${worker.attempt}$`), readyBy),
            marker(recipientProof, new RegExp(`^STATION_RECIPIENT_PARK_PROOF_REPORTER_WAITING ${worker.attempt}$`), readyBy),
            earlyEligibility ? waitForPreparedEligibility(earlyEligibility, worker.attempt, readyBy) : undefined,
            custodyPrepared,
        ]);
        checkpoint = 'native Park and recipient eligibility';
        if (fastClaim) {
            const publisher = await releaseClaimActor('readyPublisher', scope[1], readyBy);
            await publisher.closed;
            check(Date.now() < readyBy);
        } else await qualifyReady(target, pod, worker.nonce, scope[1], readyBy);
        onTiming?.('station-ready-published');
        if (parkGate) {
            checkpoint = 'native Park availability';
            await releasePreparedParkWitness(park, parkRelay, worker.attempt, readyBy);
            checkpoint = 'native Park proof';
        }
        const parkBundle = await observeInstalledActorFailure(park, 'Park witness', (async () => {
            const bundle = await park.lines.next(readyBy - Date.now());
            await park.closed;
            return bundle;
        })());
        onTiming?.('station-park-ack');
        if (parkGate) checkpoint = 'native recipient eligibility';
        const parkDigest = middle.parkDigest(parkBundle);
        const eligibility = earlyEligibility || start('eligibility', readyBy);
        if (earlyEligibility) releasePreparedEligibility(eligibility, worker.attempt, parkDigest, readyBy);
        else eligibility.input.end(parkDigest + '\n');
        const receipt = await eligibility.lines.next(readyBy - Date.now());
        canonicalJSON(receipt, 1024, error);
        await eligibility.closed;
        onTiming?.('eligibility-ack');
        await middle.publishCustody({ parkBundle, eligibility: receipt, eligibilityParkDigest: parkDigest });
        checkpoint = 'native recipient transfer';
        const transferReceipt = await transferred;
        onTiming?.('native-transfer-ack');
        checkpoint = 'native executor close';
        await executor.closed;
        return { actors, qualification, readyUntil, transfer: transferReceipt, start, abort };
    } catch (failure) {
        if (!onActors) abort();
        throw new InstalledStationSetupFailure(checkpoint, Math.round(performance.now() - began), failure);
    }
}

module.exports = { prepareInstalledBrowser, browserReleaseFrame, exactBrowserTargetPath, startInstalledBrowser, startInstalledSetup, microsStamp, marker,
    qualifyBrowserReady, waitForInstalledBrowserListener, waitForPreparedParkWitness, releasePreparedParkWitness,
    waitForPreparedEligibility, releasePreparedEligibility,
    readInstalledStationSetupDiagnostic };
