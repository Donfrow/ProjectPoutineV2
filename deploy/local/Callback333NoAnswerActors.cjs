'use strict';

const { performance } = require('node:perf_hooks');
const { setTimeout: delay } = require('node:timers/promises');
const { execFile, spawn } = require('node:child_process');
const { createHash, randomUUID } = require('node:crypto');
const { isAbsolute, resolve } = require('node:path');
const { createInterface } = require('node:readline');
const { isDeepStrictEqual, promisify } = require('node:util');
const { installedProfile } = require('./Callback333NoAnswerProfile.cjs');
const { readInstalledNoAnswerReceipt, readInstalledNoAnswerOutcome } = require('./Callback333NoAnswerProof.cjs');
const { readNoAnswerApplyReceipt } = require('./Callback333NoAnswerInputPublication.cjs');

const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const digest = /^(?!0{64}$)[a-f0-9]{64}$/;
const readiness = 'PHYSICAL_NO_ANSWER_WITNESS_READY';
const prewarmed = 'PHYSICAL_NO_ANSWER_WITNESS_PREWARMED';
const acknowledgment = 'PHYSICAL_NO_ANSWER_WITNESS_COMMITTED';
const minimumRingingWindow = 2350;
const preparedRecipients = new WeakMap();

function recipientPrewarmPlan(scope, now) {
    const ids = ['tenant', 'attempt', 'runtime', 'switchCore', 'adapterBoot', 'nonce', 'recipient', 'recipientReadinessNonce'];
    const stamp = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,5}[1-9])?Z$/;
    if (!scope || !ids.every(key => typeof scope[key] === 'string' && uuid.test(scope[key])) || scope.recipient === scope.attempt ||
        scope.nonce === scope.recipientReadinessNonce || typeof scope.claimDeadline !== 'string' || !stamp.test(scope.claimDeadline) ||
        !Number.isSafeInteger(scope.originalDeadline) || !Number.isSafeInteger(scope.captureUntil) ||
        Date.parse(scope.claimDeadline) !== scope.originalDeadline || !(now < scope.originalDeadline && scope.originalDeadline <= now + 45000 &&
            scope.originalDeadline <= scope.captureUntil && scope.captureUntil <= scope.originalDeadline + 30000)) {
        throw new Error('No-answer recipient prewarm requires the exact original signed attempt.');
    }
    return JSON.stringify({ tenant: scope.tenant, attempt: scope.attempt, runtime: scope.runtime, switchCore: scope.switchCore,
        adapterBoot: scope.adapterBoot, operatorNonce: scope.nonce, recipient: scope.recipient,
        readinessNonce: scope.recipientReadinessNonce, originalDeadline: scope.claimDeadline });
}

// Before the durable Browser Ready, this capability may open only the native
// recipient subscription. The gate still needs an independently bound grant.
async function prepareNoAnswerRecipientTransport({ enabled = false, scope, prewarmRecipient }, clock = boundedClock()) {
    if (enabled === false) return { outcome: 'disabled' };
    if (enabled !== true || typeof prewarmRecipient !== 'function') throw new Error('No-answer prewarm requires its protected recipient launcher.');
    const plan = recipientPrewarmPlan(scope, clock.started);
    const lane = Object.freeze({ ...scope, role: 'recipient' });
    const prewarmBy = Math.min(clock.started + 5000, scope.originalDeadline);
    let actor;
    try {
        await clock.by(prewarmBy, async signal => {
            const current = await prewarmRecipient(lane, plan, signal);
            if (current && typeof current.stop === 'function') {
                if (signal.aborted) await current.stop();
                else actor = current;
            }
        });
        if (!actor || typeof actor.ready !== 'function' || typeof actor.committed !== 'function' ||
            await clock.by(prewarmBy, signal => actor.ready(signal)) !== `${prewarmed} ${actorTuple(lane)}`) {
            throw new Error('No-answer recipient witness did not confirm its exact prewarmed subscription.');
        }
    } catch (err) {
        if (actor) await actor.stop();
        throw err;
    }
    const token = Object.freeze({});
    const expiration = setTimeout(() => {
        if (!preparedRecipients.delete(token)) return;
        Promise.resolve().then(() => actor.stop()).catch(() => {});
    }, scope.originalDeadline - clock.started);
    expiration.unref();
    preparedRecipients.set(token, { plan, captureUntil: scope.captureUntil, actor, expiration });
    return token;
}

function protectedClaimScope(frame, scope) {
    const { marker, wire } = frame ?? {};
    const expected = `STATION_EXECUTOR_RELAY_SCOPE ${scope.executorNonce} `;
    const stamp = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,5}[1-9])?Z$/;
    const failure = 'No-answer Station lacked an exact protected claim-latch scope.';
    if (typeof wire !== 'string' || Buffer.byteLength(wire) > 1536 || typeof marker !== 'string' ||
        !marker.startsWith(expected) || !digest.test(marker.slice(expected.length)) ||
        createHash('sha256').update(wire).digest('hex') !== marker.slice(expected.length)) {
        throw new Error(failure);
    }
    let claim;
    try { claim = JSON.parse(wire); } catch { throw new Error(failure); }
    const fields = ['tenant', 'attempt', 'runtime', 'core', 'generation', 'digest', 'statusMac', 'issuedAt', 'deadline'];
    if (!claim || JSON.stringify(claim) !== wire || Object.keys(claim).join(',') !== fields.join(',') ||
        claim.tenant !== scope.tenant || claim.attempt !== scope.attempt || claim.runtime !== scope.runtime ||
        claim.core !== scope.switchCore || claim.generation !== scope.adapterBoot || claim.digest !== scope.tokenDigest ||
        typeof claim.statusMac !== 'string' || !digest.test(claim.statusMac) ||
        typeof claim.issuedAt !== 'string' || !stamp.test(claim.issuedAt) || typeof claim.deadline !== 'string' ||
        !stamp.test(claim.deadline) || claim.deadline !== scope.claimDeadline || Date.parse(claim.deadline) !== scope.originalDeadline ||
        !(Date.parse(claim.issuedAt) < scope.forwardUntil)) throw new Error(failure);
    return { wire, relayDigest: marker.slice(expected.length) };
}

function validate(scope, operations, now) {
    if (!scope || !['tenant', 'attempt', 'runtime', 'nonce'].every(key => typeof scope[key] === 'string' && uuid.test(scope[key])) ||
        !['forwardUntil', 'readyUntil', 'originalDeadline', 'captureUntil', 'applyUntil'].every(key => Number.isSafeInteger(scope[key])) ||
        !(now < scope.forwardUntil && scope.forwardUntil <= scope.readyUntil && scope.readyUntil <= scope.originalDeadline &&
          scope.originalDeadline <= scope.captureUntil && scope.captureUntil <= scope.originalDeadline + 30000 &&
          scope.captureUntil < scope.applyUntil && scope.applyUntil <= scope.originalDeadline + 60000 && scope.originalDeadline <= now + 45000)) {
        throw new Error('No-answer actors require the original callback clocks and exact scope.');
    }
    for (const name of ['prepareOnce', 'readOwnership', 'startWitness', 'consumeReady', 'armStation', 'prepareRecipient', 'forwardRecipient',
        'readCommitted', 'closeStationAfterRecipient', 'applyOnce', 'verifyApplied', 'reseal']) {
        if (typeof operations?.[name] !== 'function') throw new Error(`No-answer scope has no ${name} operation.`);
    }
}

function actorTuple(scope) {
    return `${scope.attempt} ${scope.runtime} ${scope.nonce} ${scope.role}`;
}

function ownsLaunch(record, scope) {
    return record?.tenant === scope.tenant && record.attempt === scope.attempt && record.runtime === scope.runtime &&
        record.nonce === scope.nonce && record.acquisitionToken === scope.acquisitionToken;
}

function canonicalUTC(millis) {
    return new Date(millis).toISOString().replace(/\.000Z$/, 'Z').replace(/(\.\d*?[1-9])0+Z$/, '$1Z');
}

function committedDigest(line, scope) {
    const prefix = `${acknowledgment} ${actorTuple(scope)} `;
    const fields = typeof line === 'string' && line.startsWith(prefix) ? line.slice(prefix.length).split(' ') : [];
    if (fields.length !== 2 || !['stored', 'replayed'].includes(fields[0]) || !digest.test(fields[1])) {
        throw new Error(`No-answer ${scope.role} witness lacks an exact committed receipt.`);
    }
    return fields[1];
}

function boundedClock() {
    const started = Date.now();
    const first = performance.now();
    const elapsed = () => Math.max(0, performance.now() - first);
    const remaining = until => Math.min(until - Date.now(), until - started - elapsed());

    async function by(until, work) {
        const budget = remaining(until);
        if (budget <= 0) throw new Error('The original no-answer actor cutoff closed.');
        const controller = new AbortController();
        let timer;
        try {
            const ended = new Promise((_, reject) => {
                timer = setTimeout(() => {
                    controller.abort();
                    reject(new Error('The original no-answer actor cutoff closed.'));
                }, Math.ceil(budget));
            });
            const value = await Promise.race([ended, Promise.resolve().then(() => work(controller.signal))]);
            if (remaining(until) <= 0) throw new Error('The original no-answer actor cutoff closed.');
            return value;
        } finally {
            clearTimeout(timer);
        }
    }

    async function after(original, until) {
        await by(until, async signal => {
            let wait = Math.max(original - Date.now(), original - started - elapsed());
            while (wait > 0) {
                await delay(Math.ceil(wait), undefined, { signal });
                wait = Math.max(original - Date.now(), original - started - elapsed());
            }
        });
    }

    return { started, by, after };
}

// The operator supplies independent receipts and the protected actor launches.
// A false prepareOnce means the exact launch is already held or spent.
async function runNoAnswerActors({ enabled = false, claimLatched = false, preparedRecipient, scope: input, operations }, clock = boundedClock()) {
    if (enabled === false) return { outcome: 'disabled' };
    if (enabled !== true) throw new Error('Invalid no-answer actor activation.');
    const scope = Object.freeze({ ...input, acquisitionToken: randomUUID() });
    validate(scope, operations, clock.started);
    if (claimLatched !== false && (claimLatched !== true ||
        !['executorNonce', 'switchCore', 'adapterBoot'].every(key => typeof scope[key] === 'string' && uuid.test(scope[key])) ||
        typeof scope.tokenDigest !== 'string' || !digest.test(scope.tokenDigest) ||
        typeof scope.claimDeadline !== 'string' || Date.parse(scope.claimDeadline) !== scope.originalDeadline ||
        scope.forwardUntil > scope.readyUntil - minimumRingingWindow ||
        typeof operations.readClaimLatch !== 'function' || typeof operations.startRecipientCustody !== 'function')) {
        throw new Error('Claim-latched no-answer requires the original executor scope and native ringing window.');
    }
    const actors = [];
    let prepared;
    if (preparedRecipient !== undefined) {
        prepared = preparedRecipients.get(preparedRecipient);
        if (!claimLatched || !prepared || prepared.captureUntil !== scope.captureUntil || prepared.plan !== recipientPrewarmPlan(scope, clock.started)) {
            throw new Error('No-answer prepared recipient capability is absent, spent or outside its exact attempt.');
        }
        preparedRecipients.delete(preparedRecipient);
        clearTimeout(prepared.expiration);
        actors.push(prepared.actor);
    }
    let owned = false;
    let refused = false;
    let result;
    let failure;

    try {
        const acquired = await clock.by(scope.forwardUntil, signal => operations.prepareOnce(scope, signal));
        if (acquired === false) {
            refused = true;
            throw new Error('No-answer launch already has an owner or was spent.');
        }
        if (acquired !== true) throw new Error('No-answer launch could not confirm its one-use scope.');
        owned = true;

        const start = async (role, claimWire) => {
            const lane = Object.freeze({ ...scope, role });
            const actor = await clock.by(scope.forwardUntil, async signal => {
                const current = await operations.startWitness(lane, signal, claimWire);
                if (current && typeof current.stop === 'function') {
                    if (signal.aborted) await current.stop();
                    else actors.push(current);
                }
                return current;
            });
            if (!actor || typeof actor.stop !== 'function' || typeof actor.ready !== 'function' || typeof actor.committed !== 'function') {
                throw new Error(`No-answer ${role} witness did not start in its exact lane.`);
            }
            return { actor, lane };
        };
        const acceptReady = async ({ actor, lane }) => {
            if (await clock.by(scope.forwardUntil, signal => actor.ready(signal)) !== `${readiness} ${actorTuple(lane)}`) {
                throw new Error(`No-answer ${lane.role} witness did not acknowledge the exact readiness scope.`);
            }
            if (await clock.by(scope.forwardUntil, signal => operations.consumeReady(lane, signal)) !== true) {
                throw new Error(`No-answer ${lane.role} readiness was refused or already spent.`);
            }
        };

        let recipient;
        let claim;
        const prepareRecipient = async () => {
            if (await clock.by(scope.forwardUntil, signal => operations.prepareRecipient(scope, signal)) !== true) {
                throw new Error('No-answer setup did not confirm the original protected recipient scope.');
            }
            return start('recipient');
        };
        if (claimLatched) {
            if (prepared) {
                recipient = { actor: prepared.actor, lane: Object.freeze({ ...scope, role: 'recipient' }) };
            } else {
                recipient = await prepareRecipient();
                if (await clock.by(scope.forwardUntil, signal => recipient.actor.ready(signal)) !== `${prewarmed} ${actorTuple(recipient.lane)}`) {
                    throw new Error('No-answer recipient witness did not confirm its exact prewarmed subscription.');
                }
            }
            claim = protectedClaimScope(await clock.by(scope.forwardUntil, signal => operations.readClaimLatch(scope, signal)), scope);
        }
        const station = await start('station', claim?.wire);
        await acceptReady(station);
        if (await clock.by(scope.forwardUntil, signal => operations.armStation(station.lane, signal, claim?.relayDigest)) !== true) {
            throw new Error('No-answer Station did not release its original claim latch.');
        }
        if (claimLatched) {
            // This starts the native join. The protected recipient witness must
            // confirm its bound subscription before native admission can send.
            if (await clock.by(scope.forwardUntil, signal => operations.startRecipientCustody(recipient.lane, signal)) !== true) {
                throw new Error('No-answer recipient custody did not start on its protected native gate.');
            }
        } else {
            recipient = await prepareRecipient();
        }
        await acceptReady(recipient);
        if (await clock.by(scope.forwardUntil, signal => operations.forwardRecipient(recipient.lane, signal)) !== true) {
            throw new Error('No-answer recipient forwarding did not acknowledge the original scope.');
        }

        const committed = async ({ actor, lane }) => {
            const expected = committedDigest(await clock.by(scope.captureUntil, signal => actor.committed(signal)), lane);
            const record = await clock.by(scope.captureUntil, signal => operations.readCommitted(lane, expected, signal));
            if (!ownsLaunch(record, lane) || record.role !== lane.role || record.digest !== expected) {
                throw new Error(`No-answer ${lane.role} receipt did not match the independent commit readback.`);
            }
            return expected;
        };
        const recipientDigest = await committed(recipient);
        owned = false;
        const currentOwner = await clock.by(scope.captureUntil, signal => operations.readOwnership(scope, signal));
        if (!ownsLaunch(currentOwner, scope)) {
            refused = true;
            throw new Error('No-answer Station close lost its exact acquisition.');
        }
        owned = true;
        // An ambiguous response leaves only the retained authority/evidence for
        // reconciliation. This invocation never sends a second Station close.
        if (await clock.by(scope.captureUntil, signal => operations.closeStationAfterRecipient(station.lane, recipientDigest, signal)) !== true) {
            throw new Error('No-answer Station close did not confirm the original dialog.');
        }
        const stationDigest = await committed(station);
        if (stationDigest === recipientDigest) throw new Error('No-answer apply requires two distinct receipt digests.');
        await clock.after(scope.originalDeadline, scope.applyUntil);
        const plan = Object.freeze({
            input: Object.freeze({ tenant: scope.tenant, attempt: scope.attempt, runtime: scope.runtime, stationDigest, recipientDigest }),
            notBefore: canonicalUTC(scope.originalDeadline),
            expiresAt: canonicalUTC(scope.applyUntil),
        });
        try {
            result = await clock.by(scope.applyUntil, signal => operations.applyOnce(scope, plan, signal));
        } catch (err) {
            // Only read back the frozen outcome here. Never submit another
            // apply command from this operator after an ambiguous result.
            if (typeof operations.recoverApplied !== 'function') throw err;
            result = await clock.by(scope.applyUntil, signal => operations.recoverApplied(scope, plan, signal));
        }
        if (!result || !['stored', 'replayed'].includes(result.outcome) ||
            await clock.by(scope.applyUntil, signal => operations.verifyApplied(scope, plan, result, signal)) !== true) {
            throw new Error('No-answer application did not independently confirm the exact two-receipt outcome.');
        }
    } catch (err) {
        failure = err;
    }

    if (!owned && !refused) {
        // An unacknowledged acquisition cannot reseal another invocation.
        const ownershipClock = boundedClock();
        try {
            const confirmed = await ownershipClock.by(ownershipClock.started + 5000, signal => operations.readOwnership(scope, signal));
            owned = ownsLaunch(confirmed, scope);
        } catch (err) {
            failure = new AggregateError([failure, err], 'No-answer acquisition and ownership readback were unconfirmed.');
        }
    }
    const cleanupClock = boundedClock();
    const cleanupBy = cleanupClock.started + 5000;
    const cleanup = await Promise.allSettled(actors.reverse().map(actor => cleanupClock.by(cleanupBy, signal => actor.stop(signal))));
    if (owned) {
        try {
            const sealClock = boundedClock();
            if (await sealClock.by(sealClock.started + 5000, signal => operations.reseal(scope, signal)) !== true) {
                throw new Error('Exact no-answer scope did not confirm resealing.');
            }
        } catch (err) {
            cleanup.push({ status: 'rejected', reason: err });
        }
    }
    const cleanupFailures = cleanup.filter(item => item.status === 'rejected').map(item => item.reason);
    if (cleanupFailures.length) throw new AggregateError(failure ? [failure, ...cleanupFailures] : cleanupFailures, 'No-answer actors did not fully drain and reseal.');
    if (failure) throw failure;
    return result;
}

const worker = '/opt/freeswitch/bin/voicewatch';
const workerRoles = {
    station: ['station-no-answer-station', 65554, 'station-witness-no-answer-station'],
    recipient: ['station-no-answer-recipient', 65555, 'station-witness-no-answer-recipient'],
    apply: ['station-no-answer-apply', 65556, 'station-apply-no-answer'],
};

const installedNamespace = 'projectpoutine-v2';
const installedVoice = 'voice-switch';
const installedVoiceUID = '4a0a8333-d8c8-4ca5-8475-36fb6679e559';
const candidateAnnotation = 'projectpoutine.station-no-answer-candidate';
const rolloutAnnotation = 'projectpoutine.station-physical-rollout';
const scopedName = /^[a-f0-9]{10}$/;
const imagePin = /^docker\.io\/projectpoutine-v2\/voice@sha256:[a-f0-9]{64}$/;
const kubectlPath = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe';
const kubeconfigPath = resolve(__dirname, '../../bin/projectpoutine-v2/kubeconfig.yaml');
const execFileAsync = promisify(execFile);

function validateInstalledNoAnswerPins(pins) {
    if (!pins || pins.deploymentUID !== installedVoiceUID ||
        ![pins.tenant, pins.runtime, pins.replicaSetUID, pins.podUID].every(value => typeof value === 'string' && uuid.test(value)) ||
        new Set([pins.deploymentUID, pins.replicaSetUID, pins.podUID]).size !== 3 ||
        !/^voice-switch-[a-z0-9]{1,16}$/.test(pins.replicaSet) || !new RegExp(`^${pins.replicaSet}-[a-z0-9]{5}$`).test(pins.pod) ||
        ![pins.candidateScope, pins.rollout, pins.deliveryCredentialScope].every(value => typeof value === 'string' && scopedName.test(value)) ||
        !imagePin.test(pins.image) || ![pins.voicewatchSHA256, pins.workerServerSHA256].every(value => typeof value === 'string' && digest.test(value)) ||
        !/^(?:10\.(?:[0-9]{1,3}\.){2}[0-9]{1,3}|172\.(?:1[6-9]|2[0-9]|3[01])\.[0-9]{1,3}\.[0-9]{1,3}|192\.168\.[0-9]{1,3}\.[0-9]{1,3}):9443$/.test(pins.workerIngress) ||
        pins.workerIngress.split(':')[0].split('.').some(part => Number(part) > 255 || String(Number(part)) !== part)) {
        throw new Error('The installed no-answer release does not have exact commissioned pins.');
    }
}

function ownsInstalledSubject(subject, kind, name, uid) {
    const owners = subject?.metadata?.ownerReferences;
    return owners?.length === 1 && owners[0].apiVersion === 'apps/v1' && owners[0].controller === true &&
        owners[0].kind === kind && owners[0].name === name && owners[0].uid === uid;
}

function pinnedInstalledMetadata(subject, name, uid, allowAbsentAppLabel = false) {
    const meta = subject?.metadata;
    return meta?.namespace === installedNamespace && meta.name === name && meta.uid === uid && !meta.deletionTimestamp &&
        meta.labels?.['projectpoutine.version'] === 'v2' &&
        (meta.labels['app.kubernetes.io/name'] === installedVoice ||
            (allowAbsentAppLabel && !Object.hasOwn(meta.labels, 'app.kubernetes.io/name'))) &&
        !Object.hasOwn(meta.labels, 'projectpoutine.callback-qualification');
}

function evaluateInstalledNoAnswerActorTarget(pins, evidence) {
    validateInstalledNoAnswerPins(pins);
    const { deployment, replicaSet, pod } = evidence ?? {};
    const lineage = [deployment?.spec?.template, replicaSet?.spec?.template, pod];
    if (!pinnedInstalledMetadata(deployment, installedVoice, pins.deploymentUID, true) ||
        !isDeepStrictEqual(deployment?.spec?.selector, { matchLabels: { 'app.kubernetes.io/name': installedVoice } }) ||
        deployment?.spec?.template?.metadata?.labels?.['app.kubernetes.io/name'] !== installedVoice ||
        deployment.spec.template.metadata.labels['projectpoutine.version'] !== 'v2' ||
        !pinnedInstalledMetadata(replicaSet, pins.replicaSet, pins.replicaSetUID) ||
        !pinnedInstalledMetadata(pod, pins.pod, pins.podUID) ||
        !ownsInstalledSubject(replicaSet, 'Deployment', installedVoice, pins.deploymentUID) ||
        !ownsInstalledSubject(pod, 'ReplicaSet', pins.replicaSet, pins.replicaSetUID) ||
        deployment?.spec?.replicas !== 1 || deployment?.status?.observedGeneration !== deployment?.metadata?.generation ||
        deployment?.status?.readyReplicas !== 1 || replicaSet?.spec?.replicas !== 1 || replicaSet?.status?.readyReplicas !== 1 ||
        pod?.spec?.nodeName !== 'k3d-projectpoutine-v2-dev-server-0' || pod?.status?.phase !== 'Running' ||
        !pod?.status?.conditions?.some(condition => condition.type === 'Ready' && condition.status === 'True') ||
        lineage.some(subject => subject?.metadata?.annotations?.[candidateAnnotation] !== pins.candidateScope ||
            subject.metadata.annotations[rolloutAnnotation] !== pins.rollout || subject?.spec?.automountServiceAccountToken !== false ||
            subject.spec.shareProcessNamespace || subject.spec.hostNetwork || subject.spec.hostPID || subject.spec.hostIPC ||
            subject.spec.containers?.length !== 27 || subject.spec.initContainers?.length !== 6 ||
            [...subject.spec.containers, ...subject.spec.initContainers].some(spec => spec.image !== pins.image || spec.imagePullPolicy !== 'Never')) ||
        pod.status.containerStatuses?.length !== 27 || pod.status.containerStatuses.some(status => !status.ready || status.imageID !== pins.image) ||
        pod.status.initContainerStatuses?.length !== 6 || pod.status.initContainerStatuses.some(status =>
            status.imageID !== pins.image || status.state?.terminated?.exitCode !== 0) ||
        pod.status.initContainerStatuses.filter(status => status.name === 'station-no-answer-worker-init').length !== 1) {
        throw new Error('The installed no-answer Pod, ReplicaSet or Deployment is outside its commissioned lineage.');
    }

    for (const [role, [name, uid]] of Object.entries(workerRoles)) {
        for (const subject of lineage) {
            const actor = subject.spec.containers.filter(spec => spec.name === name);
            const spec = actor[0];
            const mode = spec?.securityContext;
            const lane = `no-answer-${role}`;
            const expectedEnv = [
                { name: 'V2_CALLBACK_WORKER_INGRESS', value: pins.workerIngress },
                { name: 'V2_CALLBACK_WORKER_SERVER_SHA256', value: pins.workerServerSHA256 },
                { name: 'V2_CALLBACK_STATION_PHYSICAL_RINGING', value: '1' },
            ];
            const mounts = [
                { name: `${lane}-scope`, mountPath: '/station-no-answer-scope', readOnly: true },
                { name: `${lane}-tls`, mountPath: '/station-no-answer-tls', readOnly: true },
            ];
            if (role !== 'apply') mounts.push(
                { name: `${lane}-esl`, mountPath: '/station-no-answer-scope/input/esl-password', subPath: 'input/esl-password', readOnly: true },
                { name: `${lane}-spool`, mountPath: '/station-no-answer-spool', readOnly: false });
            if (role === 'recipient') mounts.push({ name: 'no-answer-gate', mountPath: '/station-no-answer-gate', readOnly: false });
            const relevantMounts = spec?.volumeMounts?.filter(mount => mount.name !== 'kube-api-access');
            const normalizedMounts = relevantMounts?.map(mount => ({ name: mount.name, mountPath: mount.mountPath,
                ...(mount.subPath ? { subPath: mount.subPath } : {}), readOnly: mount.readOnly === true }));
            const volume = name => subject.spec.volumes?.filter(item => item.name === name) ?? [];
            const tlsSource = volume(`${lane}-tls-source`);
            const spool = volume(`${lane}-spool`);
            if (actor.length !== 1 || mode?.runAsNonRoot !== true || mode.runAsUser !== uid || mode.runAsGroup !== 65532 ||
                mode.readOnlyRootFilesystem !== true || mode.allowPrivilegeEscalation !== false || !isDeepStrictEqual(mode.capabilities, { drop: ['ALL'] }) ||
                spec.envFrom?.length || !isDeepStrictEqual(spec.env, expectedEnv) ||
                relevantMounts?.length !== spec.volumeMounts?.length || !isDeepStrictEqual(normalizedMounts, mounts) ||
                ![`${lane}-scope`, `${lane}-tls`].every(name => volume(name).length === 1 && volume(name)[0].emptyDir?.medium === 'Memory') ||
                tlsSource.length !== 1 || tlsSource[0].secret?.secretName !== `callback-station-delivery-${pins.deliveryCredentialScope}-${lane}` ||
                (role !== 'apply' && (spool.length !== 1 || spool[0].persistentVolumeClaim?.claimName !==
                    `callback-station-no-answer-${role}-spool-${pins.candidateScope}`)) ||
                (role === 'apply' && spool.length !== 0)) {
                throw new Error('The installed no-answer actor identity, credentials or dedicated mounts changed.');
            }
        }
        if (pod.status.containerStatuses.filter(status => status.name === name).length !== 1) {
            throw new Error('The installed no-answer actor does not have one Ready container.');
        }
    }
    for (const subject of lineage) {
        const byName = name => subject.spec.containers.filter(spec => spec.name === name);
        const [admission] = byName('station-physical-admission');
        const [publisher] = byName('station-completion-plan-publisher');
        const [recipient] = byName('station-no-answer-recipient');
        const gateVolumes = subject.spec.volumes?.filter(volume =>
            ['no-answer-gate', 'no-answer-admission-scope'].includes(volume.name)) ?? [];
        const admissionFlags = admission?.env?.filter(item => item.name === 'V2_CALLBACK_STATION_PHYSICAL_RINGING') ?? [];
        const exactMount = (spec, name, path, readOnly, subPath) => spec?.volumeMounts?.filter(mount => mount.name === name).length === 1 &&
            spec.volumeMounts.some(mount => mount.name === name && mount.mountPath === path &&
                (mount.readOnly === true) === readOnly && mount.subPath === subPath);
        if (byName('station-physical-admission').length !== 1 || byName('station-completion-plan-publisher').length !== 1 ||
            admission.securityContext?.runAsUser !== 65538 || admission.securityContext.runAsGroup !== 65532 ||
            admission.securityContext.readOnlyRootFilesystem !== true || admission.securityContext.allowPrivilegeEscalation !== false ||
            gateVolumes.length !== 2 || new Set(gateVolumes.map(volume => volume.name)).size !== 2 ||
            gateVolumes.some(volume => volume.emptyDir?.medium !== 'Memory') ||
            !exactMount(admission, 'no-answer-gate', '/station-no-answer-gate', true) ||
            !exactMount(admission, 'no-answer-admission-scope', '/station-physical-admission/no-answer.json', true, 'input/no-answer.json') ||
            !exactMount(publisher, 'no-answer-admission-scope', '/station-no-answer-admission-scope/input', false, 'input') ||
            admissionFlags.length !== 1 || admissionFlags[0].value !== '1' || admissionFlags[0].valueFrom ||
            subject.spec.containers.some(spec => spec !== admission && spec !== recipient &&
                spec.volumeMounts?.some(mount => mount.name === 'no-answer-gate')) ||
            subject.spec.containers.some(spec => spec !== admission && spec !== publisher &&
                spec.volumeMounts?.some(mount => mount.name === 'no-answer-admission-scope'))) {
            throw new Error('The installed no-answer native admission gate or one-use publication path changed.');
        }
    }
    return pod;
}

function exactNoAnswerActorCommand(target, pod, role, deadline, scopeDigest, gated = false) {
    const actor = Object.hasOwn(workerRoles, role) && workerRoles[role];
    const now = Date.now();
    if (!actor || typeof scopeDigest !== 'string' || !digest.test(scopeDigest) ||
        typeof target?.voicewatchSHA256 !== 'string' || !digest.test(target.voicewatchSHA256) ||
        !Number.isSafeInteger(deadline) || deadline <= now || deadline > now + 105000 ||
        !uuid.test(target.voicePod) || target.voicePod !== pod?.metadata?.uid || pod.metadata.deletionTimestamp ||
        !/^voice-qa-[a-f0-9]{12}-callback$/.test(pod.metadata.name) ||
        !/^[a-f0-9]{10}$/.test(target.candidateScope) || pod.metadata.annotations?.['projectpoutine.station-no-answer-candidate'] !== target.candidateScope ||
        pod.metadata.labels?.['projectpoutine.version'] !== 'v2' ||
        pod.metadata.labels?.['projectpoutine.callback-qualification'] !== pod.metadata.name ||
        pod.metadata.labels?.['app.kubernetes.io/name'] === 'voice-switch' || pod.metadata.ownerReferences?.length ||
        !/^docker\.io\/projectpoutine-v2\/voice@sha256:[a-f0-9]{64}$/.test(target.image) ||
        pod.spec?.nodeName !== 'k3d-projectpoutine-v2-dev-server-0' || pod.spec.automountServiceAccountToken !== false ||
        pod.spec.shareProcessNamespace || pod.spec.hostNetwork || pod.spec.hostPID || pod.spec.hostIPC) {
        throw new Error('Expected an exact isolated V2 no-answer actor target.');
    }
    const [name, uid, command] = actor;
    const candidates = pod.spec.containers.filter(container => container.name === name);
    const statuses = pod.status.containerStatuses.filter(container => container.name === name);
    const spec = candidates[0];
    const mode = spec?.securityContext;
    const enabled = (spec?.env ?? []).filter(item => item.name === 'V2_CALLBACK_STATION_PHYSICAL_RINGING');
    if (candidates.length !== 1 || statuses.length !== 1 || !statuses[0].ready || statuses[0].imageID !== target.image ||
        spec.image !== target.image || spec.imagePullPolicy !== 'Never' || mode?.runAsUser !== uid || mode.runAsGroup !== 65532 ||
        mode.readOnlyRootFilesystem !== true || mode.allowPrivilegeEscalation !== false ||
        enabled.length !== 1 || enabled[0].value !== '1' || enabled[0].valueFrom ||
        !spec.volumeMounts?.some(mount => mount.name === `no-answer-${role}-scope` && mount.mountPath === '/station-no-answer-scope' && mount.readOnly === true) ||
        !spec.volumeMounts?.some(mount => mount.name === `no-answer-${role}-tls` && mount.mountPath === '/station-no-answer-tls' && mount.readOnly === true)) {
        throw new Error('No-answer candidate image, identity, activation or mounted scope changed.');
    }
    if (gated && (role !== 'recipient' || !spec.volumeMounts?.some(mount => mount.name === 'no-answer-gate' &&
        mount.mountPath === '/station-no-answer-gate' && mount.readOnly !== true))) {
        throw new Error('Gated no-answer requires the dedicated recipient admission socket.');
    }
    return pinnedActorExec(pod.metadata.name, name, uid, command, target.voicewatchSHA256, scopeDigest, deadline, now, gated);
}

function pinnedActorExec(pod, name, uid, command, voicewatchSHA256, scopeDigest, deadline, now, gated = false, prepareAttempt) {
    const input = gated ? 'prewarm.json' : 'scope.json';
    const entry = gated ? 'station-witness-no-answer-recipient-gated' : command;
    const script = `test "$(id -u):$(id -g)" = "${uid}:65532"
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(sha256sum ${worker} | cut -d ' ' -f 1)" = "${voicewatchSHA256}"
${prepareAttempt ? `printf '%s\\n' 'STATION_WITNESS_LANE_PREPARED ${prepareAttempt}'
IFS= read -r -n 80 frame
[[ $frame =~ ^[0-9]{13}\\ [a-f0-9]{64}$ ]]
IFS=' ' read -r cutoff expected <<< "$frame"
test "$cutoff" -lt "${deadline}"
test "$(date +%s%3N)" -lt "$cutoff"
test "$(sha256sum ${worker} | cut -d ' ' -f 1)" = "${voicewatchSHA256}"` : ''}
test "$(sha256sum /station-no-answer-scope/input/${input} | cut -d ' ' -f 1)" = "${prepareAttempt ? '$expected' : scopeDigest}"
${prepareAttempt ? 'test "$(date +%s%3N)" -lt "$cutoff"' : ''}
test "$(date +%s%3N)" -lt "${deadline}"
exec ${worker} ${entry}`;
    const encoded = Buffer.from(script).toString('base64');
    return ['exec', ...(prepareAttempt ? ['-i'] : []), pod, '-c', name, '--', 'timeout', '--signal=TERM', '--kill-after=1s',
        `${Math.ceil((deadline - now) / 1000)}s`, '/bin/bash', '-o', 'pipefail', '-ec', `source <(printf %s ${encoded} | base64 -d)`];
}

function exactInstalledNoAnswerActorCommand(pins, evidence, role, deadline, scopeDigest) {
    const actor = Object.hasOwn(workerRoles, role) && workerRoles[role];
    const now = Date.now();
    if (!actor || typeof scopeDigest !== 'string' || !digest.test(scopeDigest) ||
        !Number.isSafeInteger(deadline) || deadline <= now || deadline > now + 105000) {
        throw new Error('The installed no-answer actor does not have an exact bounded command.');
    }
    const pod = evaluateInstalledNoAnswerActorTarget(pins, evidence);
    const [name, uid, command] = actor;
    return pinnedActorExec(pod.metadata.name, name, uid, command, pins.voicewatchSHA256, scopeDigest, deadline, now, role === 'recipient');
}

function assertCandidateKubeScope(target) {
    if (target?.context !== 'k3d-projectpoutine-v2-dev' || target.namespace !== 'projectpoutine-v2' ||
        typeof target.kubeconfig !== 'string' || !isAbsolute(target.kubeconfig) ||
        typeof target.kubectl !== 'string' || !isAbsolute(target.kubectl)) {
        throw new Error('No-answer actors require the pinned local V2 Kubernetes context.');
    }
}

function launchNoAnswerActor(target, pod, role, deadline, scopeDigest, signal, gated = false) {
    assertCandidateKubeScope(target);
    const command = exactNoAnswerActorCommand(target, pod, role, deadline, scopeDigest, gated);
    return launchExactNoAnswerActor(target, command, role, deadline, signal);
}

function launchExactNoAnswerActor(target, command, role, deadline, signal, prepare = false) {
    if (signal?.aborted) throw new Error('No-answer actor launch already expired.');
    const child = spawn(target.kubectl, ['--kubeconfig', target.kubeconfig, '--context', target.context, '-n', target.namespace, ...command],
        { windowsHide: true, shell: false, stdio: [prepare ? 'pipe' : 'ignore', 'pipe', 'pipe'] });
    child.stderr.resume();
    const reader = createInterface({ input: child.stdout, crlfDelay: Infinity });
    const lines = reader[Symbol.asyncIterator]();
    const abort = () => child.kill();
    if (prepare) child.stdin.once('error', abort);
    let bytes = 0;
    const timer = setTimeout(abort, deadline - Date.now());
    signal?.addEventListener('abort', abort, { once: true });
    child.stdout.on('data', chunk => { if ((bytes += chunk.length) > 2048) abort(); });
    let failure;
    let stopped = false;
    const closed = new Promise(resolve => child.once('close', code => {
        clearTimeout(timer);
        signal?.removeEventListener('abort', abort);
        reader.close();
        resolve(code);
    }));
    child.once('error', () => { failure = new Error(`No-answer ${role} actor could not start.`); });

    async function next(readSignal, last) {
        readSignal.addEventListener('abort', abort, { once: true });
        try {
            if (readSignal.aborted) abort();
            const result = await lines.next();
            if (failure || result.done || bytes > 2048 || readSignal.aborted) {
                throw failure ?? new Error(`No-answer ${role} actor returned no bounded acknowledgment.`);
            }
            if (last && (!(await lines.next()).done || await closed !== 0)) {
                throw new Error(`No-answer ${role} actor did not close after one acknowledgment.`);
            }
            return result.value;
        } finally {
            readSignal.removeEventListener('abort', abort);
        }
    }
    return {
        ...(prepare ? { release(hash, cutoff) {
            if (stopped || !child.stdin.writable || child.stdin.writableEnded || !digest.test(hash) ||
                !Number.isSafeInteger(cutoff) || cutoff <= Date.now() || cutoff >= deadline) {
                throw new Error('Invalid or expired Station witness release.');
            }
            child.stdin.end(`${cutoff} ${hash}\n`);
        } } : {}),
        ready: readSignal => next(readSignal, false),
        committed: readSignal => next(readSignal, true),
        result: readSignal => next(readSignal, true),
        stop: async () => {
            if (!stopped) { stopped = true; abort(); }
            await closed;
        },
    };
}

function installedNoAnswerPins(target, scope) {
    assertCandidateKubeScope(target);
    const pins = installedProfile(target.candidateScope);
    validateInstalledNoAnswerPins(pins);
    if (resolve(target.kubectl) !== resolve(kubectlPath) || resolve(target.kubeconfig) !== kubeconfigPath ||
        target.candidateScope !== pins.candidateScope || scope?.tenant !== pins.tenant || scope?.runtime !== pins.runtime) {
        throw new Error('The installed no-answer caller is outside its commissioned host, tenant or runtime.');
    }
    return pins;
}

async function installedCandidateEvidence(target, pins, signal) {
    const flags = ['--kubeconfig', target.kubeconfig, '--context', target.context, '-n', target.namespace, '--request-timeout=2s'];
    const resources = [['deployment', installedVoice], ['replicaset', pins.replicaSet], ['pod', pins.pod]];
    const [deployment, replicaSet, pod] = await Promise.all(resources.map(async resource => {
        const { stdout } = await execFileAsync(target.kubectl, [...flags, 'get', ...resource, '-o', 'json'],
            { signal, windowsHide: true, timeout: 2200, maxBuffer: 512 * 1024 });
        return JSON.parse(stdout);
    }));
    return { deployment, replicaSet, pod };
}

async function installedCandidatePod(target, pins, signal) {
    const flags = ['--kubeconfig', target.kubeconfig, '--context', target.context, '-n', target.namespace, '--request-timeout=2s'];
    const { stdout } = await execFileAsync(target.kubectl, [...flags, 'get', 'pod', pins.pod, '-o', 'json'],
        { signal, windowsHide: true, timeout: 2200, maxBuffer: 512 * 1024 });
    return JSON.parse(stdout);
}

function preparedStationCommand(pins, evidence, scope) {
    const now = Date.now();
    recipientPrewarmPlan(scope, now);
    const pod = evaluateInstalledNoAnswerActorTarget(pins, evidence);
    if (pins.tenant !== scope.tenant || pins.runtime !== scope.runtime) throw new Error('Foreign Station witness lane.');
    const [name, uid, command] = workerRoles.station;
    return pinnedActorExec(pod.metadata.name, name, uid, command, pins.voicewatchSHA256,
        undefined, scope.captureUntil, now, false, scope.attempt);
}

async function prepareNoAnswerCandidateLauncher(target, scope) {
    const installed = target?.profile === 'installed-local';
    const pins = installed ? installedNoAnswerPins(target, scope) : undefined;
    let checked;
    if (installed) {
        const { stdout } = await execFileAsync(target.kubectl,
            ['--kubeconfig', target.kubeconfig, '--context', target.context, 'config', 'view', '--minify',
                '-o', 'jsonpath={.clusters[0].cluster.server}'],
            { windowsHide: true, timeout: 2200, maxBuffer: 1024 });
        if (stdout.trim() !== 'https://127.0.0.1:26472') throw new Error('The installed no-answer Kubernetes endpoint changed.');
        checked = await installedCandidateEvidence(target, pins);
        evaluateInstalledNoAnswerActorTarget(pins, checked);
    }
    const launch = async (exact, role, deadline, scopeDigest, signal, gated) => {
        if (!installed) {
            const pod = await gated.readPod(exact, signal);
            return launchNoAnswerActor(target, pod, role, deadline, scopeDigest, signal, gated.recipient);
        }
        let evidence;
        if (role === 'apply') {
            evidence = await installedCandidateEvidence(target, pins, signal);
        } else {
            evidence = { ...checked, pod: await installedCandidatePod(target, pins, signal) };
        }
        const command = exactInstalledNoAnswerActorCommand(pins, evidence, role, deadline, scopeDigest);
        return launchExactNoAnswerActor(target, command, role, deadline, signal);
    };
    if (installed) {
        // The shell has no scope or authority until both the protected writer
        // and the fresh Pod readback agree on the original, acquired attempt.
        let station;
        launch.prepareStation = async signal => {
            station = launchExactNoAnswerActor(target, preparedStationCommand(pins, checked, scope),
                'station', scope.captureUntil, signal, true);
            if (await station.ready(signal) !== `STATION_WITNESS_LANE_PREPARED ${scope.attempt}`) {
                throw new Error('Station witness transport did not acknowledge the original attempt.');
            }
        };
        launch.stopStation = async () => station?.stop();
        launch.releaseStation = async (lane, signal, publish) => {
            const [hash, pod] = await Promise.all([publish(), installedCandidatePod(target, pins, signal)]);
            evaluateInstalledNoAnswerActorTarget(pins, { ...checked, pod });
            if (signal.aborted || lane.attempt !== scope.attempt || lane.captureUntil !== scope.captureUntil ||
                lane.forwardUntil > lane.readyUntil - minimumRingingWindow) throw new Error('Station witness release changed.');
            station.release(hash, lane.forwardUntil);
            return station;
        };
    }
    return launch;
}

function recipientTargetIdentity(target) {
    assertCandidateKubeScope(target);
    return JSON.stringify([target.profile, target.context, target.namespace, resolve(target.kubeconfig), resolve(target.kubectl),
        target.voicePod, target.image, target.voicewatchSHA256, target.candidateScope]);
}

async function prepareNoAnswerCandidateRecipient({ enabled = false, scope, target, operations }) {
    if (enabled === false) return { outcome: 'disabled' };
    if (enabled !== true || typeof operations?.publishRecipientPrewarm !== 'function') throw new Error('Invalid no-answer prewarm publisher.');
    const identity = recipientTargetIdentity(target);
    const launch = await prepareNoAnswerCandidateLauncher(target, scope);
    const token = await prepareNoAnswerRecipientTransport({ enabled, scope, async prewarmRecipient(lane, wire, signal) {
        const expectedDigest = createHash('sha256').update(wire).digest('hex');
        try {
            const [observedDigest] = await Promise.all([operations.publishRecipientPrewarm(lane, signal, wire),
                launch.prepareStation?.(signal)]);
            if (observedDigest !== expectedDigest || signal.aborted) throw new Error('No-answer protected prewarm file did not match its exact original plan.');
            const actor = await launch(lane, 'recipient', lane.captureUntil, expectedDigest, signal, { readPod: operations.readCandidatePod, recipient: true });
            if (!launch.stopStation) return actor;
            return { ...actor, async stop() { await Promise.all([actor.stop(), launch.stopStation()]); } };
        } catch (error) {
            await launch.stopStation?.();
            throw error;
        }
    } });
    preparedRecipients.get(token).targetIdentity = identity;
    preparedRecipients.get(token).launch = launch;
    return token;
}

async function discardPreparedNoAnswerCandidateRecipient(token) {
    const prepared = preparedRecipients.get(token);
    if (!prepared) return;
    preparedRecipients.delete(token);
    clearTimeout(prepared.expiration);
    await prepared.actor.stop();
}

async function runNoAnswerCandidate({ enabled = false, claimLatched = false, preparedRecipient, scope, target, operations }) {
    if (enabled === false) return { outcome: 'disabled' };
    if (enabled !== true) throw new Error('Invalid no-answer candidate activation.');
    const installed = target?.profile === 'installed-local';
    if (installed) installedNoAnswerPins(target, scope);
    if ((installed && (claimLatched !== true || preparedRecipient === undefined)) ||
        (preparedRecipient !== undefined && preparedRecipients.get(preparedRecipient)?.targetIdentity !== recipientTargetIdentity(target))) {
        throw new Error('No-answer candidate requires its exact one-use prepared recipient transport.');
    }
    if (installed && typeof operations?.readDurableSQL !== 'function') throw new Error('Installed no-answer requires independent durable readback.');
    const launch = preparedRecipients.get(preparedRecipient)?.launch ?? await prepareNoAnswerCandidateLauncher(target, scope);
    const mode = role => ({ readPod: operations.readCandidatePod, recipient: claimLatched === true && role === 'recipient' });
    const expected = exact => ({ state: 'callback_deferred', interactionId: exact.interaction,
        customerAttemptCount: 1, revision: exact.offerRevision + 2, delaySeconds: 60 });
    const exactUTC = value => value.replace(/(\.\d*?[1-9])0+Z$/, '$1Z').replace(/\.0+Z$/, 'Z');
    return runNoAnswerActors({ enabled, claimLatched, preparedRecipient, scope, operations: {
        ...operations,
        ...(installed ? {
            readCommitted: (lane, hash, signal) => readInstalledNoAnswerReceipt(operations.readDurableSQL, lane, hash, signal),
            async recoverApplied(exact, plan, signal) {
                const { interactionId, revision, state, dueAt, occurredAt, customerAttemptCount } =
                    await readInstalledNoAnswerOutcome(operations.readDurableSQL, exact, plan, signal);
                return { outcome: 'replayed', interactionId, customerAttemptCount, state, revision,
                    dueAt: exactUTC(dueAt), occurredAt: exactUTC(occurredAt) };
            },
            async verifyApplied(exact, plan, result, signal) {
                const typed = readNoAnswerApplyReceipt(JSON.stringify(result), exact, expected(exact));
                const row = await readInstalledNoAnswerOutcome(operations.readDurableSQL, exact, plan, signal);
                return exactUTC(row.occurredAt) === exactUTC(typed.occurredAt) && exactUTC(row.dueAt) === exactUTC(typed.dueAt);
            },
        } : {}),
        async startWitness(lane, signal, claimWire) {
            if (lane.role === 'station' && launch.releaseStation) {
                return launch.releaseStation(lane, signal, () => operations.publishWitnessScope(lane, signal, claimWire));
            }
            const scopeDigest = claimLatched && lane.role === 'recipient' ? await operations.publishRecipientPrewarm(lane, signal) :
                await operations.publishWitnessScope(lane, signal, claimWire);
            return launch(lane, lane.role, lane.captureUntil, scopeDigest, signal, mode(lane.role));
        },
        async applyOnce(exact, plan, signal) {
            const scopeDigest = await operations.publishApplyOnce(exact, plan, signal);
            const actor = await launch(exact, 'apply', exact.applyUntil, scopeDigest, signal, mode('apply'));
            try {
                const wire = await actor.result(signal);
                return installed ? readNoAnswerApplyReceipt(wire, exact, expected(exact)) : JSON.parse(wire);
            } finally {
                await actor.stop();
            }
        },
    } });
}

// Only exposure changes here. The independent worker remains available to drain
// prior committed rows, including after the action is disabled.
async function setCandidateCallLater({ enabled = false, worker, probeWorker, setExposure }) {
    if (enabled !== false && enabled !== true) throw new Error('Invalid Call Later activation.');
    const clock = boundedClock();
    const cutoff = clock.started + 5000;
    if (enabled) {
        const proof = await clock.by(cutoff, signal => probeWorker(signal));
        if (!uuid.test(worker?.podUID) || !/^docker\.io\/projectpoutine-v2\/callback-deferral@sha256:[a-f0-9]{64}$/.test(worker.image) ||
            proof?.podUID !== worker.podUID || proof.image !== worker.image || proof.authenticated !== true ||
            proof.scanRole !== 'v2_callback_deferral_scan_runtime' || proof.resumeRole !== 'v2_callback_deferral_mutate_runtime') {
            throw new Error('Call Later requires the exact authenticated deferral worker.');
        }
    }
    if (await clock.by(cutoff, signal => setExposure(enabled, signal)) !== true) throw new Error('Call Later exposure did not confirm its requested state.');
}

async function probeCandidateDeferralWorker(target, pod, worker, signal) {
    assertCandidateKubeScope(target);
    const spec = pod?.spec?.containers?.filter(container => container.name === 'worker');
    const statuses = pod?.status?.containerStatuses?.filter(container => container.name === 'worker');
    const security = pod?.spec?.securityContext;
    if (!uuid.test(worker?.podUID) || pod?.metadata?.uid !== worker.podUID || pod.metadata.deletionTimestamp ||
        !/^callback-deferral-[a-z0-9]+-[a-z0-9]+$/.test(pod.metadata.name) || pod.metadata.namespace !== target.namespace ||
        !/^docker\.io\/projectpoutine-v2\/callback-deferral@sha256:[a-f0-9]{64}$/.test(worker.image) ||
        pod.spec.automountServiceAccountToken !== false || pod.spec.hostNetwork || security?.runAsUser !== 65546 || security.runAsGroup !== 65532 ||
        spec?.length !== 1 || statuses?.length !== 1 || !statuses[0].ready || statuses[0].imageID !== worker.image ||
        spec[0].image !== worker.image || spec[0].imagePullPolicy !== 'Never' ||
        spec[0].securityContext?.readOnlyRootFilesystem !== true || spec[0].securityContext?.allowPrivilegeEscalation !== false ||
        !signal || signal.aborted) {
        throw new Error('Call Later could not verify the exact authenticated deferral worker target.');
    }
    const command = ['--kubeconfig', target.kubeconfig, '--context', target.context, '-n', target.namespace,
        'exec', pod.metadata.name, '-c', 'worker', '--', '/callbackdeferral', '--check'];
    await new Promise((resolve, reject) => {
        const child = spawn(target.kubectl, command, { windowsHide: true, shell: false, stdio: 'ignore', signal });
        child.once('error', () => reject(new Error('The authenticated deferral worker probe could not run.')));
        child.once('close', code => code === 0 ? resolve() : reject(new Error('The deferral worker rejected its authenticated readiness check.')));
    });
    return { podUID: worker.podUID, image: worker.image, authenticated: true, scanRole: 'v2_callback_deferral_scan_runtime',
        resumeRole: 'v2_callback_deferral_mutate_runtime' };
}

module.exports = { runNoAnswerActors, runNoAnswerCandidate, exactNoAnswerActorCommand, launchNoAnswerActor,
    prepareNoAnswerRecipientTransport, prepareNoAnswerCandidateRecipient, discardPreparedNoAnswerCandidateRecipient,
    evaluateInstalledNoAnswerActorTarget, exactInstalledNoAnswerActorCommand, preparedStationCommand,
    setCandidateCallLater, probeCandidateDeferralWorker, readiness, acknowledgment };
