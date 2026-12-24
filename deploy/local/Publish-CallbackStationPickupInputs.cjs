'use strict';

const { spawn } = require('node:child_process');
const { boundedOutput, podJSONLimit } = require('./CallbackStationPublisherOutput.cjs');
const { createHash } = require('node:crypto');
const { readFileSync } = require('node:fs');
const { isIPv4 } = require('node:net');
const { resolve } = require('node:path');
const { performance } = require('node:perf_hooks');
const { BoundedLines, canonicalJSON } = require('./Register-CallbackStationAttempt.cjs');
const { readAnchor } = require('./Read-CallbackStationPhysicalPickup.cjs');
const { publisherPod } = require('./Publish-CallbackStationCompletionInputs.cjs');
const diagnosticImages = require('./CallbackStationDiagnosticImages.json');

const failure = 'Station Pickup inputs do not match the original committed attempt.';
const kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe';
const context = 'k3d-projectpoutine-v2-dev';
const namespace = 'projectpoutine-v2';
const flags = ['--kubeconfig', resolve(__dirname, '../../bin/projectpoutine-v2/kubeconfig.yaml'), '--context', context, '-n', namespace];
const publisher = 'station-completion-plan-publisher';
const mediaMarkers = {
    native: 'STATION_NATIVE_PICKUP_PUBLISHER_PREPARED',
    connected: 'STATION_CONNECTED_PICKUP_PUBLISHER_PREPARED',
};
const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;
const hex = /^(?!0{64}$)[0-9a-f]{64}$/;
const timestamp = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,5}[1-9])?Z$/;
const custodyKeys = ['tenant','attempt','runtime','core','generation','recipient','deadline','captureUntil'];
const proofKeys = ['tenant','attempt','runtime','switchCore','adapterBoot','station','recipient','grantId','nonce','proofDigest',
    'kind','sourceId','bridgeSequence','commitAt','firstSequence','lastSequence','packets','firstRawAt','lastRawAt','observedAt'];
const anchorKeys = [...proofKeys.slice(0, 10), 'bridgeSequence', 'commitAt'];

function check(valid) {
    if (!valid) throw new Error(failure);
}

function matches(value, pattern) {
    return typeof value === 'string' && pattern.exec(value)?.[0] === value;
}

function keys(value, names) {
    return value && !Array.isArray(value) && Object.keys(value).join('|') === names.join('|');
}

function micros(value) {
    check(matches(value, timestamp));
    const seconds = Date.parse(value.slice(0, 19) + 'Z');
    check(seconds > 0 && new Date(seconds).toISOString().slice(0, 19) === value.slice(0, 19));
    return BigInt(seconds) * 1000n + BigInt(value.slice(20, -1).padEnd(6, '0'));
}

function sha(value) {
    return createHash('sha256').update(value).digest('hex');
}

function parseNativeIntegers(wire, limit) {
    check(typeof wire === 'string');
    const property = /("(?:bridgeSequence|firstSequence|lastSequence|packets|revision)":)(0|[1-9][0-9]{0,18})(?=[,}])/g;
    const quoted = /("(?:bridgeSequence|firstSequence|lastSequence|packets|revision)":)"(0|[1-9][0-9]{0,18})"(?=[,}])/g;
    const converted = wire.replace(property, '$1"$2"');
    const record = canonicalJSON(converted, limit, failure);
    check(converted.replace(quoted, '$1$2') === wire);
    return record;
}

function privateEndpoint(value) {
    if (typeof value !== 'string') return false;
    const [host, port, extra] = value.split(':');
    if (extra !== undefined || port !== '9443' || !isIPv4(host)) return false;
    const [first, second] = host.split('.').map(Number);
    return first === 10 || (first === 172 && second >= 16 && second <= 31) || (first === 192 && second === 168);
}

function preparePickupContext({ target, sources, prepared, endpoint, serverPin }) {
    const plan = target?.scope;
    const { delivery, completion, recipientFrame } = prepared ?? {};
    const list = [sources?.native,sources?.station,sources?.recipient,sources?.project];
    const prior = recipientFrame?.phase === 'recipient' && recipientFrame.recipient;
    check(plan && delivery && completion && prior && list.every(id => matches(id, uuid)) && new Set(list).size === 4 &&
        [plan.tenant,plan.runtime,plan.switchCore,plan.adapterBoot,plan.interaction,plan.voicePod,prior.recipient,
            prior.readinessNonce,completion.brokerRequest,delivery.bridgeRequest].every(id => matches(id, uuid)) &&
        Number.isSafeInteger(plan.offerRevision) && plan.offerRevision > 0 &&
        completion.brokerRequest !== delivery.bridgeRequest &&
        new Set([...list, prior.recipient, prior.readinessNonce, completion.brokerRequest, delivery.bridgeRequest]).size === 8 &&
        [plan.tokenDigest,completion.brokerPublicKey,completion.brokerLeaf,delivery.pickupProjectLeaf,serverPin].every(pin => matches(pin, hex)) &&
        completion.brokerPublicKey === sources['connected-public-key'] && completion.brokerLeaf === target.pins?.brokerLeaf &&
        delivery.pickupProjectLeaf === target.pins?.pickupProjectLeaf && serverPin !== delivery.pickupProjectLeaf &&
        [delivery.pickupNativeSource,delivery.pickupStationSource,delivery.pickupRecipientSource,delivery.pickupProjectSource]
            .every((id, index) => id === list[index]) && privateEndpoint(endpoint));
    return {
        plan: Object.freeze({ ...plan }), endpoint, serverPin, sources: Object.freeze(list),
        projectLeaf: delivery.pickupProjectLeaf, recipient: prior.recipient, nonce: prior.readinessNonce,
        brokerRequest: completion.brokerRequest, brokerKey: completion.brokerPublicKey,
    };
}

function readCustody(scope, wire, now) {
    const custody = canonicalJSON(wire, 1024, failure);
    check(keys(custody, custodyKeys) && matches(custody.attempt, uuid) && custody.attempt !== scope.recipient &&
        [custody.tenant,custody.runtime,custody.core,custody.generation,custody.recipient].join('|') ===
        [scope.plan.tenant,scope.plan.runtime,scope.plan.switchCore,scope.plan.adapterBoot,scope.recipient].join('|') &&
        micros(custody.captureUntil) === micros(custody.deadline) + 20000000n &&
        Date.parse(custody.deadline) > now && Date.parse(custody.deadline) - now <= 60000);
    return custody;
}

function nativePickupInputs(scope, { custodyPlan, nativeBundle, readyUntil }, now = Date.now()) {
    const custody = readCustody(scope, custodyPlan, now);
    const bundle = parseNativeIntegers(nativeBundle, 1800);
    const { proof, ack } = bundle;
    check(keys(bundle, ['proof','ack']) && keys(proof, proofKeys) && keys(ack, ['outcome','digest','recordedAt']));
    const raw = /^\{"proof":(\{[^{}]+\}),"ack":\{[^{}]+\}\}$/.exec(nativeBundle)?.[1];
    check(raw && ack.outcome === 'stored' && sha(raw) === ack.digest && proof.kind === 'native_bridge' &&
        proof.sourceId === scope.sources[0] && proof.nonce === scope.nonce && proof.recipient === scope.recipient &&
        proof.attempt === custody.attempt && proof.packets === '0' && proof.bridgeSequence === proof.firstSequence &&
        proof.bridgeSequence === proof.lastSequence && proof.firstRawAt === proof.lastRawAt);
    const anchor = JSON.stringify(Object.fromEntries(anchorKeys.map(name => [name, proof[name]])))
        .replace(/"bridgeSequence":"([1-9][0-9]{0,18})"/, '"bridgeSequence":$1');
    const anchorRequest = `{"anchor":${anchor}}`;
    try { readAnchor(anchorRequest, scope.plan, now); }
    catch { throw new Error(failure); }
    const commit = micros(proof.commitAt);
    const seen = micros(proof.observedAt);
    const recorded = micros(ack.recordedAt);
    const setup = micros(readyUntil);
    const hard = micros(custody.deadline);
    const media = commit + 2000000n;
    const cutoff = Number((setup < media ? setup : media) / 1000n);
    check(micros(proof.firstRawAt) <= seen && commit <= seen && seen <= recorded &&
        recorded <= BigInt(now) * 1000n + 999n && cutoff > now && commit < setup && setup < hard &&
        setup - commit <= 5000000n && recorded < setup && recorded < media);
    const projector = `{"anchor":${anchor},"originalDeadline":${JSON.stringify(custody.deadline)},` +
        `"endpoint":${JSON.stringify(scope.endpoint)},"serverSha256":"${scope.serverPin}","clientSha256":"${scope.projectLeaf}"}`;
    return { custody, readyUntil, anchor, anchorRequest, proof, recorded, cutoff, files: [projector, anchor] };
}

function connectedInputs(scope, native, { pickup, pickupOutcome, transfer }, now = Date.now()) {
    check(pickupOutcome === 'stored' && ['registered','replayed'].includes(transfer?.delivery) &&
        ['registered','replayed'].includes(transfer?.completion));
    const stored = parseNativeIntegers(pickup, 1800);
    check(keys(stored, ['anchor','interactionId','revision','eventId','projectedAt']) &&
        pickup.startsWith(`{"anchor":${native.anchor},"interactionId":`) && stored.interactionId === scope.plan.interaction &&
        matches(stored.revision, /^[1-9][0-9]{0,18}$/) && BigInt(stored.revision) === BigInt(scope.plan.offerRevision) + 2n &&
        matches(stored.eventId, uuid));
    const projected = micros(stored.projectedAt);
    const commit = micros(native.proof.commitAt);
    const cutoff = Date.parse(native.readyUntil);
    check(native.recorded <= projected && projected <= BigInt(now) * 1000n + 999n &&
        projected < commit + 2000000n && projected < micros(native.readyUntil) && cutoff > now);
    const { proof, custody } = native;
    const wire = JSON.stringify({ tenant: custody.tenant, attempt: custody.attempt, runtime: custody.runtime, request: scope.brokerRequest,
        switchCore: proof.switchCore, adapterBoot: proof.adapterBoot, capabilityDigest: scope.plan.tokenDigest, station: proof.station,
        recipient: proof.recipient, bridgeGrant: proof.grantId, bridgeCommit: proof.commitAt, setupUntil: native.readyUntil,
        hardDeadline: custody.deadline, attestationPublicKey: scope.brokerKey });
    return { cutoff, files: [wire] };
}

function dispatchInputs(scope, custodyPlan, now = Date.now()) {
    const { tenant, runtime, deadline } = readCustody(scope, custodyPlan, now);
    return { cutoff: Date.parse(deadline), files: [JSON.stringify({ tenant, runtime, address: scope.endpoint })] };
}

function pickupInputScript(stage, batch, sourceIDs) {
    check(['native','connected','dispatch'].includes(stage) && batch.files.length === (stage === 'native' ? 2 : 1) &&
        Number.isSafeInteger(batch.cutoff) && String(batch.cutoff).length === 13 && Array.isArray(sourceIDs) &&
        sourceIDs.length === 4 && sourceIDs.every(id => matches(id, uuid)) &&
        batch.files.every(file => matches(file, /^[\x20-\x7e]{1,2048}$/)));
    const script = readFileSync(resolve(__dirname, 'callback-station-pickup-inputs.sh'), 'utf8').replace(/\r/g, '');
    const payload = batch.files.map(file => Buffer.from(file).toString('base64')).join('\n');
    const digests = batch.files.map(sha).join(' ');
    return `program=$(cat <<'PICKUP_SCRIPT'\n${script}\nPICKUP_SCRIPT\n)\n` +
        `/bin/sh -ec "$program" sh ${stage} ${batch.cutoff} ${sourceIDs.slice(0, 3).join(' ')} ${digests} <<'PICKUP_INPUT'\n${payload}\nPICKUP_INPUT\n`;
}

function preparedPickupCommand(stage, custody, sourceIDs, dispatchDigest) {
    check(Object.hasOwn(mediaMarkers, stage) && [custody.tenant,custody.attempt,custody.runtime].every(value => matches(value, uuid)) &&
        matches(custody.deadline, timestamp) && sourceIDs.length === 4 && sourceIDs.every(value => matches(value, uuid)) &&
        matches(dispatchDigest, hex));
    const hard = Date.parse(custody.deadline);
    check(Number.isSafeInteger(hard) && String(hard).length === 13 && hard > Date.now());
    const program = readFileSync(resolve(__dirname, 'callback-station-pickup-inputs.sh'), 'utf8').replace(/\r/g, '');
    const native = stage === 'native';
    const directory = native ? '/station-pickup-project-plan' : '/station-physical-connected-plan/input';
    const destination = native ? 'plan.json' : 'request.json';
    const absentBridge = native ? 'test ! -L "$bridge"\ntest ! -e "$bridge"' : '';
    const checkWire = native ? `check_scope "$second"
[[ $first == '{"anchor":'"$second"',"'* ]]
[[ $first == *'"originalDeadline":"${custody.deadline}"'* ]]` : `test -f "$bridge"
test ! -L "$bridge"
test "$(stat -c '%u:%g:%a:%h' "$bridge")" = 65532:65532:440:1
test "$(stat -c '%s' "$bridge")" -le 2048
check_scope "$(cat "$bridge")"
[[ $first == *'"hardDeadline":"${custody.deadline}"'* ]]
ready=$(printf %s "$first" | sed -nE 's/^.*"setupUntil":"([^"]*)".*$/\\1/p')
[[ $ready =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\\.[0-9]{0,5}[1-9])?Z$ ]]
test "$(date -u -d "$ready" +%s%3N)" = "$until"`;
    const decode = native ? `[[ $d2 =~ ^[a-f0-9]{64}$ && $p2 =~ ^[A-Za-z0-9+/]+={0,2}$ ]]
second=$(printf %s "$p2" | base64 -d)` : 'test "$d2 $p2" = "- -"';
    const invoke = native ? `printf '%s\\n' "$p1" "$p2" | /bin/sh -ec "$program" sh native "$until" ${sourceIDs.slice(0, 3).join(' ')} "$d1" "$d2"` :
        `printf '%s\\n' "$p1" | /bin/sh -ec "$program" sh connected "$until" ${sourceIDs.slice(0, 3).join(' ')} "$d1"`;
    const script = `test "$(id -u):$(id -g)" = 65532:65532
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
media=/station-physical-pickup-audit/input
bridge=$media/bridge.json
check_lane() {
    for dir in "$media" '${directory}'; do
        test ! -L "$dir"
        test -d "$dir"
        test "$(stat -c '%u:%g:%a' "$dir")" = 65532:65532:2750
    done
    test ! -L '${directory}/${destination}'
    test ! -e '${directory}/${destination}'
    dispatch=/station-physical-end-plan/input/dispatch.json
    test -f "$dispatch"
    test ! -L "$dispatch"
    test "$(stat -c '%u:%g:%a:%h' "$dispatch")" = 65532:65532:440:1
    test "$(stat -c '%s' "$dispatch")" -le 2048
    test "$(sha256sum "$dispatch" | cut -d ' ' -f 1)" = '${dispatchDigest}'
${absentBridge}
}
check_source() {
    file=/station-pickup-source-ids/$1
    test ! -L "$file"
    test "$(stat -c '%u:%g:%a:%h:%s' "$file")" = 65532:65532:440:1:36
    test "$(cat "$file")" = "$2"
}
check_scope() {
    [[ $1 == *'"tenant":"${custody.tenant}"'* && $1 == *'"attempt":"${custody.attempt}"'* && $1 == *'"runtime":"${custody.runtime}"'* ]]
}
check_lane
check_source native '${sourceIDs[0]}'
check_source station '${sourceIDs[1]}'
check_source recipient '${sourceIDs[2]}'
test "$(date +%s%3N)" -lt '${hard}'
printf '%s\\n' '${mediaMarkers[stage]}'
frame=$(head -c ${native ? 5611 : 2817} | base64 -w0)
IFS= read -r release < <(printf %s "$frame" | base64 -d)
IFS=' ' read -r until d1 d2 p1 p2 extra <<< "$release"
[[ $until =~ ^[0-9]{13}$ && $d1 =~ ^[a-f0-9]{64}$ && $p1 =~ ^[A-Za-z0-9+/]+={0,2}$ && -z $extra ]]
test "$frame" = "$(printf '%s %s %s %s %s\\n' "$until" "$d1" "$d2" "$p1" "$p2" | base64 -w0)"
test "$until" -lt '${hard}'
test "$(date +%s%3N)" -lt "$until"
check_lane
first=$(printf %s "$p1" | base64 -d)
check_scope "$first"
${decode}
${checkWire}
program=$(cat <<'PICKUP_SCRIPT'
${program}
PICKUP_SCRIPT
)
${invoke}`;
    const encoded = Buffer.from(script).toString('base64');
    return ['/bin/bash', '-o', 'pipefail', '-ec', `source <(printf %s ${encoded} | base64 -d)`];
}

function preparePickupLane(pod, stage, custody, sourceIDs, dispatchDigest) {
    const outer = Date.parse(custody.deadline);
    const budget = outer - Date.now();
    const monotonic = performance.now() + budget;
    check(budget > 0 && budget <= 60000);
    const child = spawn(kubectl, [...flags, 'exec', '-i', pod, '-c', publisher, '--',
        ...preparedPickupCommand(stage, custody, sourceIDs, dispatchDigest)],
        { windowsHide: true, shell: false });
    const lines = new BoundedLines(child.stdout, 128, 2, 'prepared Pickup publisher');
    const stop = () => child.kill();
    const timer = setTimeout(stop, budget);
    const closed = new Promise(finish => child.once('close', status => { clearTimeout(timer); finish(status); }));
    const live = () => !child.killed && child.exitCode === null && child.signalCode === null && !lines.ended && !lines.error;
    child.stderr.resume();
    child.once('error', () => lines.fail());
    child.stdin.once('error', () => { lines.fail(); stop(); });
    const ready = lines.next(Math.min(3500, budget)).then(marker => {
        check(marker === mediaMarkers[stage] && live() && !lines.lines.length && !lines.pending &&
            Date.now() < outer && performance.now() < monotonic);
    }).catch(() => { stop(); throw new Error(failure); });
    let released = false;
    return { ready, stop, async release(batch, at) {
        check(!released && live() && batch.files.length === (stage === 'native' ? 2 : 1) &&
            batch.files.every(file => matches(file, /^[\x20-\x7e]{1,2048}$/)) &&
            Number.isSafeInteger(batch.cutoff) && batch.cutoff < outer);
        const now = performance.now();
        const time = Math.floor(Math.min(batch.cutoff - Date.now(), batch.cutoff - at.wall - (now - at.monotonic), monotonic - now, 5000));
        check(time > 0);
        const limit = performance.now() + time;
        const [first, second] = batch.files;
        const [p1, p2 = '-'] = batch.files.map(file => Buffer.from(file).toString('base64'));
        released = true;
        const expiry = setTimeout(stop, time);
        try {
            const reply = lines.next(time);
            child.stdin.end(`${batch.cutoff} ${sha(first)} ${second === undefined ? '-' : sha(second)} ${p1} ${p2}\n`);
            const outcome = await reply;
            check((outcome === 'published' || outcome === 'replayed') && await closed === 0 &&
                !lines.error && !lines.lines.length && !lines.pending && Date.now() < batch.cutoff && performance.now() < limit);
            return outcome;
        } catch (error) { stop(); throw error; }
        finally { clearTimeout(expiry); }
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
        child.once('error', () => { clearTimeout(timer); reject(new Error(failure)); });
        child.stdin.once('error', () => child.kill());
        child.once('close', code => {
            clearTimeout(timer);
            if (code === 0 && !result.exceeded) resolveCommand(result.text());
            else reject(new Error(failure));
        });
        child.stdin.end(input);
    });
}

async function preparePickupPublisher(input) {
    const request = ['--request-timeout=3s'];
    const replacement = input.replacementScope;
    check(replacement === undefined || (typeof replacement === 'string' && /^[a-f0-9]{10}$/.exec(replacement)?.[0] === replacement));
    const launcher = replacement ? 'station-enrollment-launcher-' + replacement : 'station-enrollment-launcher';
    const [cluster, version, rawPods, rawService, rawPins] = await Promise.all([
        command([...request, 'config', 'view', '--minify', '-o', 'jsonpath={.clusters[0].cluster.server}'], 3500),
        command([...request, 'get', 'namespace', namespace, '-o', 'jsonpath={.metadata.labels.projectpoutine\\.version}'], 3500),
        command([...request, 'get', 'pod', '-l', 'app.kubernetes.io/name=voice-switch', '-o', 'json'], 3500, undefined, podJSONLimit),
        command([...request, 'get', 'service', 'voice-ingress', '-o', 'json'], 3500),
        command([...request, 'get', 'configmap', launcher, '-o', 'json'], 3500),
    ]);
    check(cluster === 'https://127.0.0.1:26472' && version === 'v2');
    const pods = JSON.parse(rawPods);
    const podName = publisherPod(pods, input.target.scope.voicePod, input.rolloutScope);
    const service = JSON.parse(rawService);
    const pins = JSON.parse(rawPins);
    const metadata = service.metadata;
    const network = service.spec;
    const port = network?.ports?.[0];
    check(metadata?.name === 'voice-ingress' && metadata.namespace === namespace && metadata.labels?.['projectpoutine.version'] === 'v2' &&
        network?.type === 'ClusterIP' && network.selector?.['app.kubernetes.io/name'] === 'platform-tenant' &&
        network.selector?.['projectpoutine.version'] === 'v2' && network.ports?.length === 1 && port.name === 'voice-https' &&
        port.port === 9443 && port.protocol === 'TCP' && port.targetPort === 'voice-https' && !network.externalIPs?.length &&
        pins.immutable === true && pins.metadata?.name === launcher && pins.metadata?.namespace === namespace &&
        pins.metadata?.labels?.['projectpoutine.version'] === 'v2' &&
        (!replacement || (pins.metadata?.labels?.['projectpoutine.callback-replacement'] === replacement &&
            pins.metadata?.labels?.['projectpoutine.callback-tenant'] === input.target.scope.tenant)) &&
        pins.data?.['client-leaf.sha256'] === input.target.scope.launcherLeaf);
    const scope = preparePickupContext({ ...input, endpoint: `${service.spec.clusterIP}:9443`, serverPin: pins.data['server-leaf.sha256'] });
    const manual = [diagnosticImages.manual333, diagnosticImages.manual333Retry, diagnosticImages.manual333Next]
        .find(profile => profile.scope === replacement);
    const warmMedia = Boolean(manual) || ['332dec13fc', '332dec13fd', '332dec13fe', '332dec13ff'].includes(replacement);
    const warmTenant = (manual && scope.plan.tenant === manual.tenant && scope.plan.queue === manual.queue &&
        scope.plan.binding === manual.binding) ||
        (diagnosticImages.sixteenthReplacement === '332dec13fc' && scope.plan.tenant === diagnosticImages.sixteenthTenant) ||
        (diagnosticImages.seventeenthReplacement === '332dec13fd' && scope.plan.tenant === diagnosticImages.seventeenthTenant) ||
        (diagnosticImages.eighteenthReplacement === '332dec13fe' && scope.plan.tenant === diagnosticImages.eighteenthTenant) ||
        (diagnosticImages.nineteenthReplacement === '332dec13ff' && scope.plan.tenant === diagnosticImages.nineteenthTenant);
    check(warmMedia === warmTenant);
    const pod = pods.items.find(item => item.metadata.name === podName);
    for (const actorName of ['station-physical-pickup-native','station-physical-connected']) {
        const lane = pod.spec.containers.filter(item => item.name === actorName);
        const entries = lane[0]?.env?.filter(entry => ['V2_CALLBACK_WORKER_INGRESS','V2_CALLBACK_WORKER_SERVER_SHA256'].includes(entry.name));
        check(lane.length === 1 && entries?.length === 2 && entries.every(entry => !entry.valueFrom &&
            entry.value === (entry.name === 'V2_CALLBACK_WORKER_INGRESS' ? scope.endpoint : scope.serverPin)) &&
            new Set(entries.map(entry => entry.name)).size === 2);
    }
    const start = () => ({ wall: Date.now(), monotonic: performance.now() });
    const remaining = (batch, at) => Math.min(batch.cutoff - Date.now(), Math.floor(batch.cutoff - at.wall - (performance.now() - at.monotonic)));
    const publish = async (stage, batch, at) => {
        const script = pickupInputScript(stage, batch, scope.sources);
        check(remaining(batch, at) > 0);
        const reply = await command(['--request-timeout=5s', 'exec', '-i', podName, '-c', publisher, '--',
            '/bin/sh', '-ec', 'tr -d \\\\015 | /bin/sh -se'], Math.min(remaining(batch, at), 5000), script);
        check(remaining(batch, at) > 0 && (reply === 'published\n' || reply === 'replayed\n'));
        return reply.trim();
    };
    let native;
    let nativeAcknowledged = false;
    let connected = false;
    let dispatched = false;
    let dispatchAttempt;
    let dispatchPlan;
    let dispatchDigest;
    const media = new Map();
    let mediaPrepared = false;
    let stopped = false;
    return {
        async prepareMediaPublication({ custodyPlan }) {
            check(warmMedia && !stopped && !native && !media.size && dispatchPlan && custodyPlan === dispatchPlan);
            const custody = readCustody(scope, custodyPlan, Date.now());
            try {
                for (const stage of ['native','connected']) media.set(stage, preparePickupLane(podName, stage, custody, scope.sources, dispatchDigest));
                await Promise.all(Array.from(media.values(), lane => lane.ready));
                check(!stopped);
                mediaPrepared = true;
            } catch (error) {
                for (const lane of media.values()) {
                    lane.ready.catch(() => {});
                    lane.stop();
                }
                throw error;
            }
        },
        stop() {
            stopped = true;
            for (const lane of media.values()) lane.stop();
        },
        async publishNative(value) {
            check(!native && !stopped && (!warmMedia || mediaPrepared && value.custodyPlan === dispatchPlan));
            const at = start();
            native = nativePickupInputs(scope, value, at.wall);
            check(!dispatchAttempt || dispatchAttempt === native.custody.attempt);
            const outcome = await (warmMedia ? media.get('native').release(native, at) : publish('native', native, at));
            nativeAcknowledged = true;
            return { outcome, anchorRequest: native.anchorRequest, cutoff: native.cutoff };
        },
        async publishConnected(value) {
            check(nativeAcknowledged && !connected && !stopped && (!warmMedia || mediaPrepared));
            const at = start();
            const batch = connectedInputs(scope, native, value, at.wall);
            connected = true;
            return warmMedia ? media.get('connected').release(batch, at) : publish('connected', batch, at);
        },
        async publishDispatch({ custodyPlan }) {
            check(!dispatched && !stopped);
            const at = start();
            const custody = readCustody(scope, custodyPlan, at.wall);
            check(!native || custody.attempt === native.custody.attempt);
            dispatchAttempt = custody.attempt;
            dispatched = true;
            const batch = dispatchInputs(scope, custodyPlan, at.wall);
            const outcome = await publish('dispatch', batch, at);
            dispatchPlan = custodyPlan;
            dispatchDigest = sha(batch.files[0]);
            return outcome;
        },
    };
}

module.exports = { preparePickupPublisher, preparePickupContext, nativePickupInputs, connectedInputs, dispatchInputs,
    pickupInputScript, preparedPickupCommand };
