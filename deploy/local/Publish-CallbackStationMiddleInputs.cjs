'use strict';

const { spawn } = require('node:child_process');
const diagnosticImages = require('./CallbackStationDiagnosticImages.json');
const { boundedOutput, podJSONLimit } = require('./CallbackStationPublisherOutput.cjs');
const { createHash } = require('node:crypto');
const { readFileSync } = require('node:fs');
const { resolve } = require('node:path');
const { performance } = require('node:perf_hooks');
const { BoundedLines } = require('./Register-CallbackStationAttempt.cjs');
const { publisherPod } = require('./Publish-CallbackStationCompletionInputs.cjs');
const { prepareMiddleInputs, buildClaimInputs, readParkBundle, buildCustodyInput } = require('./CallbackStationMiddleInputs.cjs');

const kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe';
const context = 'k3d-projectpoutine-v2-dev';
const namespace = 'projectpoutine-v2';
const flags = ['--kubeconfig', resolve(__dirname, '../../bin/projectpoutine-v2/kubeconfig.yaml'), '--context', context, '-n', namespace];
const baselineImage = 'docker.io/projectpoutine-v2/voice@sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481';
const prebridgePublisher = 'station-prebridge-plan-publisher';
const lanes = { admission: prebridgePublisher, bridge: 'station-completion-plan-publisher', custody: prebridgePublisher };
const preparedMarkers = {
    admission: 'STATION_ADMISSION_PUBLISHER_PREPARED',
    bridge: 'STATION_BRIDGE_PUBLISHER_PREPARED',
    custody: 'STATION_CUSTODY_PUBLISHER_PREPARED',
};
const shell = 'tr -d \\\\015 | /bin/sh -se';

function requireExact(valid, message) {
    if (!valid) throw new Error(message);
}

function checkedMiddlePod(pods, expectedUID, rolloutScope) {
    const noAnswer = require('./Callback333NoAnswerProfile.cjs').profileFor('rollout', rolloutScope);
    const ringing = noAnswer && noAnswer.podUID === expectedUID;
    let name;
    if (ringing) {
        const current = pods.items?.filter(item => !item.metadata.deletionTimestamp);
        const pod = current?.[0];
        requireExact(current?.length === 1 && pod.metadata.uid === expectedUID && pod.metadata.name === noAnswer.pod &&
            /^voice-switch-[a-z0-9]+-[a-z0-9]+$/.test(noAnswer.pod) && pod.metadata.namespace === namespace &&
            pod.metadata.labels?.['projectpoutine.version'] === 'v2' && pod.metadata.labels?.['app.kubernetes.io/name'] === 'voice-switch' &&
            pod.metadata.annotations?.['projectpoutine.station-physical-rollout'] === rolloutScope &&
            pod.metadata.annotations?.['projectpoutine.station-no-answer-candidate'] === noAnswer.candidateScope &&
            pod.metadata.ownerReferences?.some(owner => owner.controller && owner.kind === 'ReplicaSet' && owner.uid === noAnswer.replicaSetUID) &&
            pod.spec.nodeName === `${context}-server-0` && pod.spec.automountServiceAccountToken === false &&
            pod.spec.enableServiceLinks === false && !pod.spec.hostNetwork && !pod.spec.hostPID && !pod.spec.hostIPC &&
            !pod.spec.shareProcessNamespace && pod.spec.securityContext?.fsGroup === 65532 && pod.spec.containers.length === 27 &&
            /^docker\.io\/projectpoutine-v2\/voice@sha256:[a-f0-9]{64}$/.test(noAnswer.image),
        'The no-answer middle publisher is outside the exact installed boundary.');
        name = pod.metadata.name;
    } else name = publisherPod(pods, expectedUID, rolloutScope);
    const pod = pods.items.find(item => item.metadata.name === name && item.metadata.uid === expectedUID && !item.metadata.deletionTimestamp);
    const manual = [diagnosticImages.manual333, diagnosticImages.manual333Retry, diagnosticImages.manual333Next]
        .find(profile => profile.rollout === rolloutScope);
    const image = ringing ? noAnswer.image : manual ? manual.voice :
        pod.spec.containers[0].image === diagnosticImages.voice ? diagnosticImages.voice : baselineImage;
    const actors = pod.spec.containers.filter(item => item.name === prebridgePublisher);
    const states = pod.status.containerStatuses.filter(item => item.name === prebridgePublisher);
    const actor = actors[0];
    const guard = actor?.securityContext;
    const mount = actor?.volumeMounts?.[0];
    const planStorage = pod.spec.volumes?.filter(volume => volume.name === 'prebridge-plans');
    requireExact(actors.length === 1 && states.length === 1 && states[0].ready && states[0].imageID === image && actor.image === image &&
        actor.imagePullPolicy === 'Never' && !actor.env?.length && !actor.envFrom?.length && !actor.ports?.length &&
        !actor.volumeDevices?.length && guard?.runAsNonRoot === true && guard.runAsUser === 65532 && guard.runAsGroup === 65532 &&
        guard.readOnlyRootFilesystem === true && guard.allowPrivilegeEscalation === false && !guard.privileged &&
        guard.capabilities?.drop?.join('|') === 'ALL' && !guard.capabilities.add?.length && actor.volumeMounts.length === 1 &&
        mount.name === 'prebridge-plans' && mount.mountPath === '/station-prebridge-plans' && !mount.readOnly && !mount.subPath &&
        !mount.subPathExpr && !mount.mountPropagation && planStorage?.length === 1 &&
        Object.keys(planStorage[0]).sort().join('|') === 'emptyDir|name' && planStorage[0].emptyDir.medium === 'Memory' &&
        planStorage[0].emptyDir.sizeLimit === '1Mi', 'The original prebridge publisher is outside its plan-only boundary.');
    return name;
}

function middleInputScript(stage, wire, cutoff) {
    requireExact(Object.hasOwn(lanes, stage) && typeof wire === 'string' && wire.length > 0 && Buffer.byteLength(wire) <= 1024 &&
        /^[\x20-\x7e]+$/.test(wire) && Number.isSafeInteger(cutoff) && String(cutoff).length === 13,
    'The Station middle publication is outside its exact lane bounds.');
    const source = readFileSync(resolve(__dirname, 'callback-station-middle-inputs.sh'), 'utf8').replace(/\r/g, '');
    const payload = Buffer.from(wire).toString('base64');
    const digest = createHash('sha256').update(wire).digest('hex');
    return `program=$(cat <<'MIDDLE_PROGRAM'\n${source}\nMIDDLE_PROGRAM\n)\n` +
        `/bin/sh -ec "$program" sh ${stage} ${cutoff} ${digest} <<'MIDDLE_INPUT'\n${payload}\nMIDDLE_INPUT\n`;
}

function preparedMiddleCommand(stage, originalCutoff, attempt, scopeDigest, bridgePrefix) {
    requireExact(Object.hasOwn(preparedMarkers, stage) && Number.isSafeInteger(originalCutoff) && String(originalCutoff).length === 13 &&
        typeof attempt === 'string' && /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.exec(attempt)?.[0] === attempt &&
        (stage === 'bridge' ? typeof bridgePrefix === 'string' && bridgePrefix.length <= 1024 && /^[\x20-\x7e]+$/.test(bridgePrefix) &&
            bridgePrefix.includes(`"attempt":"${attempt}"`) :
            typeof scopeDigest === 'string' && /^[a-f0-9]{64}$/.exec(scopeDigest)?.[0] === scopeDigest),
    'The original middle publisher scope or cutoff is invalid.');
    const program = readFileSync(resolve(__dirname, 'callback-station-middle-inputs.sh'), 'utf8').replace(/\r/g, '');
    const scopedTerminal = `    scope=/station-prebridge-plans/terminal/scope.json
    test -f "$scope"
    test ! -L "$scope"
    test "$(stat -c '%u:%g:%a:%h' "$scope")" = 65532:65532:440:1
    test "$(sha256sum "$scope" | cut -d ' ' -f 1)" = '${scopeDigest}'`;
    const emptyAdmission = `    admitted=/station-prebridge-plans/admission.json
    test ! -L "$admitted"
    test "$(stat -c '%u:%g:%a:%h:%s' "$admitted")" = 65532:65532:440:1:0`;
    const emptyBridge = `    bridge=/station-physical-bridge-plan/input
    test ! -L "$bridge"
    test "$(stat -c '%u:%g:%a' "$bridge")" = 65532:65532:2750
    test ! -L "$bridge/scope.json"
    test ! -e "$bridge/scope.json"`;
    const claimScope = stage === 'bridge' ? emptyBridge : stage === 'admission' ? scopedTerminal + '\n' + emptyAdmission : scopedTerminal;
    const bridgeScope = stage === 'bridge' ? `prefix=$(printf %s '${Buffer.from(bridgePrefix).toString('base64')}' | base64 -d)
clock=$(printf %s "$wire" | sed -nE 's/^.*"setupUntil":"([^"]*)"}$/\\1/p')
[[ $clock =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\\.[0-9]{0,5}[1-9])?Z$ ]]
test "$wire" = "$(printf '%s%s"}' "$prefix" "$clock")"
test "$(date -u -d "$clock" +%s%3N)" = "$until"` : '';
    const script = `test "$(id -u):$(id -g)" = 65532:65532
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
check_scope() {
${claimScope}
}
check_scope
test "$(date +%s%3N)" -lt '${originalCutoff}'
printf '%s\\n' '${preparedMarkers[stage]}'
frame=$(head -c 1449 | base64 -w0)
decoded=$(printf %s "$frame" | base64 -d)
IFS=' ' read -r until digest payload extra <<< "$decoded"
[[ $until =~ ^[0-9]{13}$ && $digest =~ ^[a-f0-9]{64}$ && $payload =~ ^[A-Za-z0-9+/]+={0,2}$ && -z $extra ]]
test "$frame" = "$(printf '%s %s %s\\n' "$until" "$digest" "$payload" | base64 -w0)"
test "$until" -le '${originalCutoff}'
test "$(date +%s%3N)" -lt "$until"
check_scope
wire=$(printf %s "$payload" | base64 -d)
[[ $wire == *'"attempt":"${attempt}"'* ]]
${bridgeScope}
program=$(cat <<'MIDDLE_PROGRAM'
${program}
MIDDLE_PROGRAM
)
printf '%s\\n' "$payload" | /bin/sh -ec "$program" sh ${stage} "$until" "$digest"`;
    const encoded = Buffer.from(script).toString('base64');
    return ['/bin/bash', '-o', 'pipefail', '-ec', `source <(printf %s ${encoded} | base64 -d)`];
}

function preparedCustodyCommand(originalCutoff, attempt, scopeDigest) {
    return preparedMiddleCommand('custody', originalCutoff, attempt, scopeDigest);
}

function prepareMiddleLane(pod, prepared, stage) {
    const originalCutoff = Date.parse(prepared.custody.deadline);
    const started = performance.now();
    const budget = originalCutoff - Date.now();
    requireExact(budget > 0 && budget <= 30000, 'The original middle publisher is outside its prepared window.');
    const bridgePrefix = stage === 'bridge' ?
        `{"proof":${prepared.proof},"request":${JSON.stringify(prepared.bridgeRequest)},"setupUntil":"` : undefined;
    const args = [...flags, 'exec', '-i', pod, '-c', lanes[stage], '--',
        ...preparedMiddleCommand(stage, originalCutoff, prepared.custody.attempt, prepared.custodyScopeDigest, bridgePrefix)];
    const child = spawn(kubectl, args, { windowsHide: true, shell: false });
    const lines = new BoundedLines(child.stdout, 128, 2, 'prepared middle publisher');
    const timer = setTimeout(() => child.kill(), budget);
    const stop = () => child.kill();
    const alive = () => !child.killed && child.exitCode === null && child.signalCode === null && !lines.ended && !lines.error;
    const closed = new Promise((finish, reject) => {
        child.once('error', () => reject(new Error('Could not open the prepared middle publisher.')));
        child.once('close', status => { clearTimeout(timer); finish(status); });
    });
    closed.catch(() => {});
    child.stderr.resume();
    child.stdin.on('error', stop);
    const ready = lines.next(originalCutoff - Date.now()).then(marker => {
        requireExact(marker === preparedMarkers[stage] && alive() && !lines.lines.length && !lines.pending,
            'The original middle publisher did not acknowledge preparation.');
    }).catch(failure => { stop(); throw failure; });
    let released = false;
    return { ready, stop, async release(wire, cutoff) {
        const remaining = Math.floor(Math.min(cutoff - Date.now(), started + budget - performance.now()));
        requireExact(!released && alive() && typeof wire === 'string' && Buffer.byteLength(wire) <= 1024 &&
            /^[\x20-\x7e]+$/.test(wire) && Number.isSafeInteger(cutoff) && remaining > 0 && cutoff <= originalCutoff,
        'The original middle publisher release changed or expired.');
        const digest = createHash('sha256').update(wire).digest('hex');
        const payload = Buffer.from(wire).toString('base64');
        released = true;
        const expiry = setTimeout(stop, remaining);
        try {
            const reply = lines.next(remaining);
            child.stdin.end(`${cutoff} ${digest} ${payload}\n`);
            requireExact(await reply === 'published' && await closed === 0 && !lines.error && !lines.lines.length &&
                !lines.pending && Date.now() < cutoff && performance.now() < started + budget,
                'The exact prepared middle publication was not acknowledged.');
            return 'published';
        } catch (failure) {
            stop();
            throw failure;
        } finally { clearTimeout(expiry); }
    } };
}

function command(args, timeout, input, limit) {
    return new Promise((resolveCommand, reject) => {
        const child = spawn(kubectl, [...flags, ...args], { windowsHide: true, shell: false });
        const result = boundedOutput(limit);
        const timer = setTimeout(() => child.kill(), timeout);
        child.stdout.on('data', chunk => {
            if (!result.add(chunk)) child.kill();
        });
        child.stderr.resume();
        child.once('error', () => reject(new Error('Could not open the protected Station middle publisher.')));
        child.stdin.once('error', () => child.kill());
        child.once('close', code => {
            clearTimeout(timer);
            if (code === 0 && !result.exceeded) resolveCommand(result.text());
            else reject(new Error('The exact Station middle publication was not confirmed.'));
        });
        child.stdin.end(input);
    });
}

async function readMiddlePublisher(voicePod, rolloutScope) {
    const request = ['--request-timeout=3s'];
    const [server, version, pods] = await Promise.all([
        command([...request, 'config', 'view', '--minify', '-o', 'jsonpath={.clusters[0].cluster.server}'], 3500),
        command([...request, 'get', 'namespace', namespace, '-o', 'jsonpath={.metadata.labels.projectpoutine\\.version}'], 3500),
        command([...request, 'get', 'pod', '-l', 'app.kubernetes.io/name=voice-switch', '-o', 'json'], 3500, undefined, podJSONLimit),
    ]);
    requireExact(server === 'https://127.0.0.1:26472' && version === 'v2', 'Expected the dedicated local V2 publisher context.');
    return checkedMiddlePod(JSON.parse(pods), voicePod, rolloutScope);
}

function boundMiddlePublisher(prepared, pod, warmCustody, warmClaim, noAnswer = false) {
    const publish = async (stage, wire, cutoff, start) => {
        const input = middleInputScript(stage, wire, cutoff);
        const remaining = Math.min(cutoff - Date.now(), Math.floor(cutoff - start.wall - (performance.now() - start.monotonic)));
        requireExact(remaining > 0, 'The original Station middle publication cutoff elapsed.');
        const reply = await command(['--request-timeout=5s', 'exec', '-i', pod, '-c', lanes[stage], '--',
            '/bin/sh', '-ec', shell], Math.min(remaining, 5000), input);
        requireExact(reply === 'published\n' || reply === 'replayed\n', 'The middle publisher did not acknowledge the exact artifact.');
        return reply.trim();
    };
    let claimed = false;
    let readinessCutoff = null;
    let published = false;
    let custodyPublisher;
    const claimPublishers = new Map();
    let claimPrepared = false;
    let stopped = false;
    return {
        async prepareCustody() {
            requireExact(warmCustody && !custodyPublisher && !stopped, 'The original custody publisher can prepare only once.');
            custodyPublisher = prepareMiddleLane(pod, prepared, 'custody');
            await custodyPublisher.ready;
        },
        async prepareClaim() {
            requireExact(warmClaim && !claimPublishers.size && !stopped && !claimed, 'The original claim publisher can prepare only once.');
            try {
                for (const stage of noAnswer ? ['admission'] : ['admission', 'bridge']) claimPublishers.set(stage, prepareMiddleLane(pod, prepared, stage));
                await Promise.all(Array.from(claimPublishers.values(), actor => actor.ready));
                requireExact(!stopped, 'The original claim publisher stopped during preparation.');
                claimPrepared = true;
            } catch (failure) {
                for (const actor of claimPublishers.values()) {
                    actor.ready.catch(() => {});
                    actor.stop();
                }
                throw failure;
            }
        },
        stop() {
            stopped = true;
            custodyPublisher?.stop();
            for (const actor of claimPublishers.values()) actor.stop();
        },
        async publishClaim(input) {
            requireExact(!claimed && !stopped && (!warmClaim || claimPrepared), 'The prepared Station publisher accepts one exact claim.');
            const start = { wall: Date.now(), monotonic: performance.now() };
            const { admission, bridge, cutoff } = buildClaimInputs(prepared, input, start.wall);
            claimed = true;
            const results = await Promise.allSettled(Object.entries(noAnswer ? { admission } : { admission, bridge }).map(([stage, wire]) =>
                warmClaim ? claimPublishers.get(stage).release(wire, cutoff) : publish(stage, wire, cutoff, start)));
            for (const result of results) if (result.status === 'rejected') throw result.reason;
            readinessCutoff = cutoff;
            return noAnswer ? { admission: results[0].value } : { admission: results[0].value, bridge: results[1].value };
        },
        parkDigest(parkBundle) { return readParkBundle(prepared, parkBundle).digest; },
        async publishCustody(input) {
            requireExact(readinessCutoff !== null && !published && !stopped && (!warmCustody || custodyPublisher),
                'The prepared Station publisher accepts one custody bundle after claim publication.');
            const start = { wall: Date.now(), monotonic: performance.now() };
            const { wire, cutoff } = buildCustodyInput(prepared, input, start.wall);
            published = true;
            const until = Math.min(cutoff, readinessCutoff);
            return warmCustody ? custodyPublisher.release(wire, until) : publish('custody', wire, until, start);
        },
    };
}

async function preflightMiddlePublisher(voicePod, rolloutScope, warmCustody = false, warmClaim = false) {
    const pod = await readMiddlePublisher(voicePod, rolloutScope);
    return {
        pod,
        async bind(input) {
            const prepared = prepareMiddleInputs(input);
            const candidate = require('./Callback333NoAnswerProfile.cjs').profileFor('rollout', rolloutScope);
            const noAnswer = Boolean(candidate) &&
                candidate.podUID === voicePod && candidate.tenant === prepared.custody.tenant && candidate.runtime === prepared.custody.runtime &&
                candidate.acceptanceVoiceCore === prepared.custody.core && candidate.queue === prepared.queue && candidate.binding === prepared.binding;
            const exactWarmClaim = noAnswer || [diagnosticImages.manual333, diagnosticImages.manual333Retry, diagnosticImages.manual333Next].some(profile =>
                profile.rollout === rolloutScope && profile.tenant === prepared.custody.tenant) ||
                (diagnosticImages.fifteenthReplacement === '332dec13fb' &&
                prepared.custody.tenant === diagnosticImages.fifteenthTenant) ||
                (diagnosticImages.sixteenthReplacement === '332dec13fc' && prepared.custody.tenant === diagnosticImages.sixteenthTenant) ||
                (diagnosticImages.seventeenthReplacement === '332dec13fd' && prepared.custody.tenant === diagnosticImages.seventeenthTenant) ||
                (diagnosticImages.eighteenthReplacement === '332dec13fe' && prepared.custody.tenant === diagnosticImages.eighteenthTenant) ||
                (diagnosticImages.nineteenthReplacement === '332dec13ff' && prepared.custody.tenant === diagnosticImages.nineteenthTenant);
            requireExact(prepared.voicePod === voicePod && input.rolloutScope === rolloutScope && warmClaim === exactWarmClaim &&
                (candidate?.rollout !== rolloutScope || noAnswer),
                'The Station middle publication target differs from its preflight.');
            const remaining = Date.parse(prepared.custody.deadline) - Date.now();
            requireExact(remaining > 0, 'The original Station middle publication cutoff elapsed.');
            const identity = await command(['--request-timeout=3s', 'get', 'pod', pod, '-o',
                'jsonpath={.metadata.uid}|{.metadata.deletionTimestamp}'], Math.min(remaining, 3500));
            requireExact(identity === `${voicePod}|`, 'The original Station middle publisher Pod is no longer current.');
            return boundMiddlePublisher(prepared, pod, warmCustody, warmClaim, noAnswer);
        },
    };
}

async function prepareMiddlePublisher(input) {
    const prepared = prepareMiddleInputs(input);
    return boundMiddlePublisher(prepared, await readMiddlePublisher(prepared.voicePod, input.rolloutScope));
}

module.exports = { prepareMiddlePublisher, preflightMiddlePublisher, middleInputScript, checkedMiddlePod, readMiddlePublisher,
    preparedCustodyCommand, preparedMiddleCommand };
