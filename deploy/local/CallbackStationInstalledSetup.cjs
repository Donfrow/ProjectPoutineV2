'use strict';

const { spawn } = require('node:child_process');
const { win32 } = require('node:path');
const { performance } = require('node:perf_hooks');
const { BoundedLines, canonicalJSON } = require('./Register-CallbackStationAttempt.cjs');
const diagnosticImages = require('./CallbackStationDiagnosticImages.json');
const { browserPreparedMarker, parkWitnessPreparedMarker, parkWitnessReleaseMarker, eligibilityPreparedMarker,
    launchInstalledActor, manual333Profile } = require('./CallbackStationInstalledActors.cjs');
const { readClaim, prepareInstalledClaimReader } = require('./CallbackStationInstalledClaim.cjs');
const { prepareNoAnswerCandidateRecipient, discardPreparedNoAnswerCandidateRecipient, runNoAnswerCandidate } = require('./Callback333NoAnswerActors.cjs');

const uuid = '[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}';
const exactID = new RegExp(`^${uuid}$`);
const exactDeadline = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,5}[1-9])?Z$/;
const error = 'The original installed Station setup did not qualify before its cutoff.';
const startedBrowsers = new WeakMap();
const preparedEligibility = new WeakMap();
const timedNativeMarkers = {
    noAnswerRelay: { STATION_TERMINAL_RELAY_READY: 'no-answer-relay-ready',
        STATION_TERMINAL_REPORT_AVAILABLE: 'no-answer-report-available',
        STATION_TERMINAL_CONTINUATION_READY: 'no-answer-continuation-ready',
        STATION_TERMINAL_TRANSFER_READY: 'no-answer-transfer-ready',
        STATION_TERMINAL_RECIPIENT_READY: 'no-answer-recipient-ready' },
    noAnswerWriter: { STATION_TERMINAL_ANCHOR_ACKED: 'no-answer-anchor-acked' },
    noAnswerAdmission: { STATION_PHYSICAL_ADMISSION_JOINED: 'no-answer-admission-joined' },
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
        const coldGate = cause instanceof NoAnswerColdGateFailure ? cause.gate : undefined;
        super(`Original Station setup stopped at ${checkpoint}${coldGate ? ` (${coldGate})` : ''} after ${elapsedMs} ms.`, { cause });
        this.diagnostic = Object.freeze({ checkpoint, elapsedMs,
            ...(coldGate ? { coldGate } : {}),
            ...(cause instanceof InstalledStationActorFailure ? { actorCode: cause.actorCode } : {}) });
    }
}

class NoAnswerColdGateFailure extends Error {
    constructor(gate, cause) {
        super('The exact no-answer cold readiness gate did not confirm readiness.', { cause });
        this.gate = gate;
    }
}

async function requireNoAnswerColdGate(gate, readiness) {
    try {
        return await readiness;
    } catch (cause) {
        throw new NoAnswerColdGateFailure(gate, cause);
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
                exactBrowserTargetPath(original.kubeconfig) === kubeconfig && original.context === context && original.namespace === namespace &&
                Boolean(original.noAnswer) === Boolean(target.noAnswer));
            const frame = browserReleaseFrame({ ...worker, runtime: original.scope.runtime }, cutoff);
            const handle = attachInstalledBrowser(original, pod, worker, actor, onTiming);
            released = true;
            if (original.noAnswer === true) actor.input.write(frame);
            else actor.input.end(frame);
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

function releasePreparedEligibility(actor, attempt, parkDigest, readyBy, preparedDeadline = readyBy) {
    const prepared = preparedEligibility.get(actor);
    check(prepared && prepared.attempt === attempt && prepared.readyBy === preparedDeadline &&
        Number.isSafeInteger(readyBy) && readyBy <= preparedDeadline && readyBy > Date.now() &&
        typeof parkDigest === 'string' && /^[a-f0-9]{64}$/.exec(parkDigest)?.[0] === parkDigest &&
        actor.running() && !actor.input.writableEnded);
    preparedEligibility.delete(actor);
    actor.input.end(`${readyBy} ${parkDigest}\n`);
}

async function startInstalledSetup({ target, pod, worker, middle, registration, onActors, onTiming, onVerifiedReady, earlyBrowser,
    parkGate = false, fastTransfer = false, fastClaim = false }) {
    const manual = Boolean(manual333Profile(pod, target.scope));
    const pickupAfterReady = typeof target.scope.tenant === 'string' && (
        manual ||
        (diagnosticImages.seventeenthReplacement === '332dec13fd' && target.scope.tenant === diagnosticImages.seventeenthTenant) ||
        (diagnosticImages.eighteenthReplacement === '332dec13fe' && target.scope.tenant === diagnosticImages.eighteenthTenant) ||
        (diagnosticImages.nineteenthReplacement === '332dec13ff' && target.scope.tenant === diagnosticImages.nineteenthTenant));
    const claimTenant = typeof target.scope.tenant === 'string' && (
        manual ||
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

function readProofMicros(value) {
    const match = typeof value === 'string' && /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,6}))?Z$/.exec(value);
    check(match);
    const milliseconds = Date.parse(match[1] + 'Z');
    check(Number.isSafeInteger(milliseconds) && new Date(milliseconds).toISOString().slice(0, 19) === match[1]);
    return BigInt(milliseconds) * 1000n + BigInt((match[2] || '').padEnd(6, '0'));
}

// The fault candidate consumes the existing Browser Ready and signed executor
// provision once. Its process status cannot prove a durable platform decision.
async function startInstalledPlatformPreflight({ target, pod, worker, earlyBrowser, proofScope, readCommitted, onActors }) {
    const { tenant, runtime, switchCore, adapterBoot, nativeRequest, interaction, queue, binding, agent, offerRevision } = target.scope;
    const deadline = Date.parse(worker.deadline);
    const now = Date.now();
    const began = performance.now();
    const browser = startedBrowsers.get(earlyBrowser);
    check(target.platformPreflight === true && target.context === 'k3d-projectpoutine-v2-dev' && target.namespace === 'projectpoutine-v2' &&
        target.scope.voicePod === pod.metadata.uid && browser?.target === target && browser.pod === pod && browser.worker === worker &&
        browser.attempt === worker.attempt && browser.nonce === worker.nonce && browser.deadline === deadline &&
        [tenant, runtime, switchCore, adapterBoot, nativeRequest, interaction, queue, binding, agent, worker.attempt, worker.nonce]
            .every(value => typeof value === 'string' && exactID.test(value)) &&
        typeof worker.executorDigest === 'string' && /^[a-f0-9]{64}$/.test(worker.executorDigest) &&
        Number.isSafeInteger(offerRevision) && offerRevision > 0 && Number.isSafeInteger(worker.epoch) && worker.epoch > 0 &&
        Number.isSafeInteger(deadline) && deadline > now && deadline - now <= 30000 &&
        typeof readCommitted === 'function' && (onActors === undefined || typeof onActors === 'function'));
    const scope = Object.freeze({ ...proofScope });
    check(scope.tenant === tenant && scope.runtime === runtime && scope.attempt === worker.attempt && scope.requestId === nativeRequest &&
        scope.switchCore === switchCore && scope.adapterBoot === adapterBoot && scope.originalDeadline === worker.deadline &&
        scope.interaction === interaction && scope.queue === queue && scope.binding === binding && scope.agent === agent &&
        scope.offerRevision === offerRevision && scope.browserEpoch === worker.epoch);
    startedBrowsers.delete(earlyBrowser);
    const actors = new Map([['browser', browser.actor]]);
    const abort = () => { for (const actor of actors.values()) actor.stop(); };
    let checkpoint = 'platform fault executor preparation';
    try {
        const phase = 'preflightExecutor';
        const executor = launchInstalledActor(target, pod, phase, deadline, undefined, false,
            { tenant, attempt: worker.attempt, nonce: worker.nonce, executorDigest: worker.executorDigest, original: deadline });
        actors.set(phase, executor);
        executor.lines = new BoundedLines(executor.output, 1024, 8, phase);
        onActors?.({ actors, abort });
        const prepared = await observeInstalledActorFailure(executor, phase, executor.lines.next(deadline - Date.now()));
        check(prepared === `STATION_CLAIM_LANE_PREPARED ${phase} ${worker.attempt}`);
        checkpoint = 'platform fault Browser Ready';
        await browser.listening;
        const ready = await observeInstalledActorFailure(browser.actor, 'Browser', marker(browser.actor,
            new RegExp(`^STATION_BROWSER_ADAPTER_READY ${worker.nonce} ${worker.attempt} ${adapterBoot} ([1-9][0-9]{0,15}) ([1-9][0-9]{0,15})$`), deadline));
        const { readyBy, readyUntil } = qualifyBrowserReady(BigInt(ready[1]), BigInt(ready[2]), worker.deadline);
        check(executor.running() && !executor.input.writableEnded && browser.actor.alive() &&
            Date.now() < readyBy && performance.now() < began + (readyBy - now));
        checkpoint = 'platform fault executor release';
        executor.input.end(`${readyBy} ${worker.executorDigest}\n`);
        await executor.closed.catch(() => {});
        checkpoint = 'platform fault durable readback';
        const proofBudget = Math.min(5000, deadline - Date.now());
        check(proofBudget > 0);
        const proofStop = performance.now() + proofBudget;
        const proofAbort = new AbortController();
        const signal = proofAbort.signal;
        const timer = setTimeout(() => proofAbort.abort(), proofBudget);
        let rejectRead;
        const aborted = new Promise((_, reject) => { rejectRead = () => reject(new Error(error)); });
        signal.addEventListener('abort', rejectRead, { once: true });
        try {
            const proof = await Promise.race([readCommitted(Object.freeze({ ...scope, readyUntil }), signal), aborted]);
            check(!signal.aborted && performance.now() < proofStop && Date.now() < deadline &&
                proof?.state === 'before_due' && proof.requestId === nativeRequest &&
                proof.revision === offerRevision + 2 && proof.faultCount === 1 && /^[a-f0-9]{64}$/.test(proof.bodyDigest) &&
                readProofMicros(proof.observedAt) <= readProofMicros(proof.occurredAt) &&
                readProofMicros(proof.occurredAt) < BigInt(ready[2]) && readProofMicros(proof.dueAt) > readProofMicros(proof.occurredAt));
            return { proof, readyUntil };
        } finally {
            clearTimeout(timer);
            signal.removeEventListener('abort', rejectRead);
        }
    } catch (failure) {
        throw new InstalledStationSetupFailure(checkpoint, Math.round(performance.now() - began), failure);
    } finally {
        abort();
    }
}

async function collectNoAnswerClaimWire(actor, cutoff) {
    const wire = await actor.lines.next(cutoff - Date.now());
    await actor.closed;
    check(!actor.lines.error && !actor.lines.pending && !actor.lines.lines.length &&
        wire.length > 0 && wire.length <= 1536 && Date.now() < cutoff);
    return wire;
}

function noAnswerBrowserCloseFrame(scope, worker, recipientDigest) {
    check([scope.tenant, scope.runtime, scope.attempt, scope.switchCore, scope.adapterBoot, worker.nonce].every(value =>
        typeof value === 'string' && exactID.test(value)) && scope.attempt === worker.attempt &&
        scope.claimDeadline === worker.deadline && exactDeadline.test(worker.deadline) && /^[a-f0-9]{64}$/.test(recipientDigest));
    return JSON.stringify({ tenant: scope.tenant, runtime: scope.runtime, attempt: scope.attempt, switchCore: scope.switchCore,
        adapterBoot: scope.adapterBoot, browserNonce: worker.nonce, recipientReceiptDigest: recipientDigest,
        closeUntil: worker.deadline }) + '\n';
}

function prepareNoAnswerClaimActor(native, phase, worker, lane, deadline) {
    const actor = native(phase, deadline, undefined, lane);
    const listening = marker(actor, new RegExp(`^STATION_CLAIM_LANE_PREPARED ${phase} ${worker.attempt}$`), deadline);
    listening.catch(() => {});
    let used = false;
    async function release(hash, cutoff) {
        await listening;
        check(!used && actor.running() && !actor.input.writableEnded && Date.now() < cutoff && cutoff < deadline && /^[a-f0-9]{64}$/.test(hash));
        used = true;
        actor.input.end(`${cutoff} ${hash}\n`);
        return actor;
    }
    return { listening, release };
}

async function startInstalledNoAnswer({ target, pod, worker, releaseBrowser, scope: identity, middle, registration, operations,
    publication, onActors, onTiming }) {
    const deadline = Date.parse(worker.deadline);
    const recipient = registration?.prepared?.recipientFrame?.recipient;
    check(target.noAnswer === true && typeof releaseBrowser === 'function' &&
        identity.tenant === target.scope.tenant && identity.runtime === target.scope.runtime && identity.attempt === worker.attempt &&
        identity.switchCore === target.scope.switchCore && identity.adapterBoot === target.scope.adapterBoot &&
        identity.claimDeadline === worker.deadline && identity.originalDeadline === deadline && identity.executorNonce === worker.nonce &&
        identity.recipient === recipient?.recipient && identity.recipientReadinessNonce === recipient?.readinessNonce &&
        /^[a-f0-9]{64}$/.test(worker.executorDigest) && deadline > Date.now() &&
        typeof middle?.prepareClaim === 'function' && typeof middle?.prepareCustody === 'function' &&
        typeof registration?.registerTransfer === 'function' && typeof publication?.publishAdmission === 'function');
    const actors = new Map();
    const candidate = { ...target, profile: 'installed-local',
        candidateScope: identity.replacementScope === undefined ? '333dec1606' : identity.replacementScope };
    const lane = { tenant: identity.tenant, attempt: worker.attempt, nonce: worker.nonce,
        executorDigest: worker.executorDigest, original: deadline };
    const native = (phase, until, hash, releaseLane) => {
        const actor = launchInstalledActor(target, pod, phase, until, hash, false, releaseLane);
        actors.set(phase, actor);
        if (phase === 'noAnswerClaimScope') actor.lines = new BoundedLines(actor.output, 1536, 2, phase);
        else if (phase !== 'transfer') actor.lines = new BoundedLines(actor.output, 4096, 100, phase);
        trackNativeMilestones(actor.output, phase, worker.attempt, onTiming);
        return actor;
    };
    const untilMarker = (actor, line, until) => marker(actor, new RegExp(`^${line}$`), until);
    let claimReader;
    let prepared;
    const publicationWindow = new AbortController();
    const abort = () => {
        publicationWindow.abort();
        operations.stopTransports?.();
        for (const actor of actors.values()) actor.stop();
        claimReader?.then(reader => reader.stop(), () => {});
        prepared?.then(discardPreparedNoAnswerCandidateRecipient, () => {}).catch(() => {});
        middle.stop?.();
        registration.stop?.();
    };
    onActors?.({ actors, abort });
    let checkpoint = 'no-answer preparation';
    const started = performance.now();
    try {
        const releaseExecutor = prepareNoAnswerClaimActor(native, 'noAnswerExecutor', worker, lane, deadline);
        const releaseReady = prepareNoAnswerClaimActor(native, 'readyPublisher', worker, lane, deadline);
        const releaseParkRelay = prepareNoAnswerClaimActor(native, 'parkRelay', worker, lane, deadline);
        const releaseCustodyRelay = prepareNoAnswerClaimActor(native, 'noAnswerRelay', worker, lane, identity.captureUntil);
        const releaseScope = prepareNoAnswerClaimActor(native, 'noAnswerClaimScope', worker, lane, deadline);
        const releaseAdmission = prepareNoAnswerClaimActor(native, 'noAnswerAdmission', worker, lane, deadline);
        claimReader = prepareInstalledClaimReader(target, deadline);
        const claimPublisher = middle.prepareClaim();
        const custodyPublisher = middle.prepareCustody();
        for (const pending of [claimReader, claimPublisher, custodyPublisher]) pending.catch(() => {});
        prepared = prepareNoAnswerCandidateRecipient({ enabled: true, scope: identity, target: candidate,
            operations: { publishRecipientPrewarm: publication.publishRecipientPrewarm } });
        prepared.catch(() => {});
        const writer = native('noAnswerWriter', identity.captureUntil);
        native('custodyReport', deadline);
        const broker = native('recipientBroker', deadline);
        const sip = native('noAnswerRecipient', deadline);
        const transferred = registration.registerTransfer(native('transfer', deadline));
        transferred.catch(() => {});
        const eligibility = native('eligibility', deadline, worker.attempt);
        const park = native('park', deadline, worker.attempt);

        checkpoint = 'no-answer cold claim, recipient and publisher readiness';
        const cold = [
            ['recipient prewarm', prepared],
            ['native claim executor', releaseExecutor.listening],
            ['native ready publisher', releaseReady.listening],
            ['native Park relay', releaseParkRelay.listening],
            ['terminal custody relay', releaseCustodyRelay.listening],
            ['claim scope reader', releaseScope.listening],
            ['native admission', releaseAdmission.listening],
            ['acquisition and input transports', operations.prepareTransports?.()],
            ['read-only PostgreSQL claim reader', claimReader],
            ['claim publisher', claimPublisher],
            ['custody publisher', custodyPublisher],
            ['terminal writer', untilMarker(writer, `STATION_TERMINAL_WRITER_LISTENING ${worker.attempt}`, deadline)],
            ['recipient SIP listener', untilMarker(sip, 'STATION_RECIPIENT_RINGING_READER_LISTENING', deadline)],
            ['recipient Park broker', untilMarker(broker, 'STATION_RECIPIENT_PARK_BROKER_LISTENING', deadline)],
            ['Park witness', waitForPreparedParkWitness(park, worker.attempt, deadline)],
            ['recipient eligibility', waitForPreparedEligibility(eligibility, worker.attempt, deadline)],
        ];
        const [preparedRecipient] = await Promise.all(cold.map(([gate, readiness]) => requireNoAnswerColdGate(gate, readiness)));
        check(Date.now() < deadline && !publicationWindow.signal.aborted);
        onTiming?.('no-answer-cold-ready');
        const handle = releaseBrowser();
        const browser = startedBrowsers.get(handle);
        check(browser?.target === target && browser.pod === pod && browser.worker === worker &&
            browser.attempt === worker.attempt && browser.nonce === worker.nonce && browser.deadline === deadline);
        actors.set('browser', browser.actor);
        startedBrowsers.delete(handle);
        checkpoint = 'no-answer original Browser Ready';
        await browser.listening;
        const ready = await marker(browser.actor,
            new RegExp(`^STATION_BROWSER_ADAPTER_READY ${worker.nonce} ${worker.attempt} ${identity.adapterBoot} ([1-9][0-9]{0,15}) ([1-9][0-9]{0,15})$`), deadline);
        const { readyUntil: readyUntilStamp, readyBy } = qualifyBrowserReady(BigInt(ready[1]), BigInt(ready[2]), worker.deadline);
        const forwardUntil = readyBy - 2350;
        check(Date.now() < forwardUntil);
        onTiming?.('no-answer-ready');
        const scope = Object.freeze({ ...identity, readyUntilStamp, readyUntil: readyBy, forwardUntil });
        const admissionInput = publication.publishAdmission(scope, publicationWindow.signal);
        admissionInput.catch(() => {});
        let claimDigest;
        let admissionReady;
        let relaySubscribed;
        let stationCloseSent = false;
        const result = await runNoAnswerCandidate({ enabled: true, claimLatched: true, preparedRecipient, scope, target: candidate, operations: {
            ...operations,
            publishWitnessScope(lane, signal, wire) {
                // The signed latch has been validated. Subscribe to Park while
                // publishing the witness scope, but keep ARM behind both gates.
                check(lane.role === 'station' && !relaySubscribed && !signal.aborted && Date.now() < forwardUntil);
                // Park submits the checkpoint. The separate custody relay must also
                // observe the original event to attest the anchor and deliver the grant.
                relaySubscribed = Promise.all([
                    releaseParkRelay.release(claimDigest, readyBy).then(relay =>
                        untilMarker(relay, `STATION_RELAY_PARK_SUBSCRIBED ${worker.attempt}`, forwardUntil)),
                    releaseCustodyRelay.release(claimDigest, readyBy).then(relay =>
                        untilMarker(relay, `STATION_TERMINAL_RELAY_READY ${worker.attempt}`, forwardUntil)),
                ]);
                relaySubscribed.catch(() => {});
                onTiming?.('no-answer-claim-verified');
                return publication.publishWitnessScope(lane, signal, wire);
            },
            publishApplyOnce: publication.publishApplyOnce,
            prepareRecipient: async () => false,
            async readClaimLatch(exact, signal) {
                checkpoint = 'no-answer signed claim latch';
                const executor = await releaseExecutor.release(worker.executorDigest, readyBy);
                const frame = await marker(executor, new RegExp(`^STATION_EXECUTOR_RELAY_SCOPE ${worker.nonce} ([a-f0-9]{64})$`), forwardUntil);
                claimDigest = frame[1];
                const qualification = claimReader.then(reader => reader.read(target, worker, readyUntilStamp, frame[0]));
                admissionReady = Promise.all([qualification.then(claim => middle.publishClaim({ claim, readyUntil: readyUntilStamp })),
                    admissionInput]).then(async ([, hash]) => {
                    check(!signal.aborted && !publicationWindow.signal.aborted && Date.now() < forwardUntil);
                    const admission = await releaseAdmission.release(hash, readyBy);
                    await untilMarker(admission, `STATION_PHYSICAL_ADMISSION_READY ${worker.attempt}`, forwardUntil);
                    return admission;
                });
                admissionReady.catch(() => {});
                const wire = await collectNoAnswerClaimWire(await releaseScope.release(claimDigest, forwardUntil), forwardUntil);
                return { marker: frame[0], wire };
            },
            async armStation(station, signal, claimHash) {
                checkpoint = 'no-answer ARM after independent Station readiness';
                check(claimHash === claimDigest && !signal.aborted && relaySubscribed);
                onTiming?.('no-answer-witness-ready');
                await Promise.all([admissionReady, relaySubscribed]);
                check(!signal.aborted && Date.now() < forwardUntil);
                await (await releaseReady.release(claimHash, forwardUntil)).closed;
                onTiming?.('no-answer-station-armed');
                return Date.now() < forwardUntil && !signal.aborted;
            },
            async startRecipientCustody(recipientLane, signal) {
                checkpoint = 'no-answer Park availability';
                check(!signal.aborted);
                await releasePreparedParkWitness(park, actors.get('parkRelay'), worker.attempt, forwardUntil);
                onTiming?.('no-answer-park-available');
                checkpoint = 'no-answer durable Park';
                const parkBundle = await park.lines.next(forwardUntil - Date.now());
                await park.closed;
                const parkDigest = middle.parkDigest(parkBundle);
                onTiming?.('no-answer-park-durable');
                checkpoint = 'no-answer recipient eligibility';
                // This actor warmed before Browser Ready. Bind the original
                // preparation deadline and release only until the shorter forwarding cutoff.
                releasePreparedEligibility(eligibility, worker.attempt, parkDigest, forwardUntil, deadline);
                const receipt = await eligibility.lines.next(forwardUntil - Date.now());
                canonicalJSON(receipt, 1024, error);
                await eligibility.closed;
                onTiming?.('no-answer-eligibility');
                checkpoint = 'no-answer custody publication';
                await middle.publishCustody({ parkBundle, eligibility: receipt, eligibilityParkDigest: parkDigest });
                onTiming?.('no-answer-custody-published');
                checkpoint = 'no-answer custody transfer';
                await transferred;
                onTiming?.('no-answer-transfer-registered');
                return !signal.aborted && Date.now() < forwardUntil;
            },
            async forwardRecipient(recipientLane, signal) {
                checkpoint = 'no-answer one native originate';
                await untilMarker(await admissionReady, `STATION_PHYSICAL_NO_ANSWER_SENT ${worker.attempt} ${recipientLane.recipient}`, forwardUntil);
                onTiming?.('no-answer-native-send');
                return !signal.aborted;
            },
            async closeStationAfterRecipient(station, recipientDigest, signal) {
                checkpoint = 'no-answer original A SIP close';
                check(!stationCloseSent && !signal.aborted && browser.actor.running() && !browser.actor.input.writableEnded && Date.now() < deadline);
                await untilMarker(sip, `STATION_RECIPIENT_RINGING_TRANSACTION_CLOSED ${worker.attempt} ${station.recipient}`, deadline);
                check(!signal.aborted && Date.now() < deadline);
                stationCloseSent = true;
                browser.actor.input.end(noAnswerBrowserCloseFrame(station, worker, recipientDigest));
                await untilMarker(browser.actor, `STATION_BROWSER_NO_ANSWER_CLOSE_CONFIRMED ${worker.attempt} ${worker.nonce} ${recipientDigest}`, deadline);
                onTiming?.('no-answer-browser-close-confirmed');
                checkpoint = 'no-answer Station receipt and durable application';
                return !signal.aborted;
            },
        } });
        return { result, readyUntil: readyUntilStamp };
    } catch (failure) {
        throw new InstalledStationSetupFailure(checkpoint, Math.round(performance.now() - started), failure);
    } finally {
        abort();
    }
}

module.exports = { prepareInstalledBrowser, browserReleaseFrame, exactBrowserTargetPath, startInstalledBrowser, startInstalledSetup, microsStamp, marker,
    qualifyBrowserReady, waitForInstalledBrowserListener, waitForPreparedParkWitness, releasePreparedParkWitness,
    waitForPreparedEligibility, releasePreparedEligibility,
    readInstalledStationSetupDiagnostic, startInstalledPlatformPreflight, startInstalledNoAnswer, noAnswerBrowserCloseFrame };
