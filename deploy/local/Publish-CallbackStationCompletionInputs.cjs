'use strict';

const { spawn } = require('node:child_process');
const diagnosticImages = require('./CallbackStationDiagnosticImages.json');
const { boundedOutput, podJSONLimit } = require('./CallbackStationPublisherOutput.cjs');
const { createHash, X509Certificate } = require('node:crypto');
const { readFileSync } = require('node:fs');
const { resolve } = require('node:path');
const { performance } = require('node:perf_hooks');
const { prepareCompletionInputs } = require('./CallbackStationCompletionInputs.cjs');
const { buildWrapInput, privateVoiceEndpoint } = require('./CallbackStationWrapInputs.cjs');

const kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe';
const kubeconfig = resolve(__dirname, '../../bin/projectpoutine-v2/kubeconfig.yaml');
const context = 'k3d-projectpoutine-v2-dev';
const namespace = 'projectpoutine-v2';
const expectedImage = 'docker.io/projectpoutine-v2/voice@sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481';
const publisher = 'station-completion-plan-publisher';
const rolloutAnnotation = 'projectpoutine.station-physical-rollout';
const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;
const mounts = {
    'completion-terminal-audit': ['/station-physical-terminal-pair-audit/input', 'input', false],
    'completion-end-plan': ['/station-physical-end-plan/input', 'input', false],
    'completion-report-plan': ['/station-physical-terminal-pair-plan/input', 'input', false],
    'completion-wrap-plan': ['/station-wrap-plan', 'private', false],
    'completion-pickup-plan': ['/station-pickup-project-plan', 'private', false],
    'middle-bridge-plan': ['/station-physical-bridge-plan/input', 'input', false],
    'middle-connected-plan': ['/station-physical-connected-plan/input', 'input', false],
    'middle-pickup-media-audit': ['/station-physical-pickup-audit/input', 'input', false],
    'middle-native-source-id': ['/station-pickup-source-ids/native', 'private/source-id', true],
    'middle-station-source-id': ['/station-pickup-source-ids/station', 'private/source-id', true],
    'middle-recipient-source-id': ['/station-pickup-source-ids/recipient', 'private/source-id', true],
};

function requireExact(valid, message) {
    if (!valid) throw new Error(message);
}

function exactString(value, pattern) {
    return typeof value === 'string' && pattern.exec(value)?.[0] === value;
}

function pinnedPublisherImage(pod, rolloutScope) {
    const manual = [diagnosticImages.manual333, diagnosticImages.manual333Retry, diagnosticImages.manual333Next]
        .find(profile => profile.rollout === rolloutScope);
    if (manual) return manual.voice;
    return pod.spec?.containers?.[0]?.image === diagnosticImages.voice ? diagnosticImages.voice : expectedImage;
}

function publisherPod(pods, expectedUID, rolloutScope) {
    const problem = 'The original Station completion publisher is outside the exact installed boundary.';
    requireExact(exactString(expectedUID, uuid) && exactString(rolloutScope, /^[0-9a-f]{10}$/) && Array.isArray(pods?.items), problem);
    const current = pods.items.filter(item => !item.metadata.deletionTimestamp);
    requireExact(current.length === 1, problem);
    const pod = current[0];
    const meta = pod.metadata;
    const spec = pod.spec;
    const image = pinnedPublisherImage(pod, rolloutScope);
    requireExact(meta.uid === expectedUID && meta.namespace === namespace && /^voice-switch-[a-z0-9]+-[a-z0-9]+$/.test(meta.name) &&
        meta.labels?.['projectpoutine.version'] === 'v2' && meta.labels?.['app.kubernetes.io/name'] === 'voice-switch' &&
        meta.annotations?.[rolloutAnnotation] === rolloutScope && spec?.nodeName === `${context}-server-0` &&
        spec.automountServiceAccountToken === false && spec.enableServiceLinks === false &&
        !spec.hostNetwork && !spec.hostPID && !spec.hostIPC && !spec.shareProcessNamespace &&
        spec.securityContext?.fsGroup === 65532 && spec.securityContext?.seccompProfile?.type === 'RuntimeDefault', problem);
    const actors = spec.containers?.filter(container => container.name === publisher);
    const states = pod.status?.containerStatuses?.filter(container => container.name === publisher);
    requireExact(actors?.length === 1 && states?.length === 1 && states[0].ready && states[0].imageID === image, problem);
    const actor = actors[0];
    const guard = actor.securityContext;
    requireExact(actor.image === image && actor.imagePullPolicy === 'Never' && !actor.env?.length && !actor.envFrom?.length &&
        !actor.ports?.length && !actor.volumeDevices?.length && guard?.runAsNonRoot === true && guard.runAsUser === 65532 &&
        guard.runAsGroup === 65532 && guard.readOnlyRootFilesystem === true && guard.allowPrivilegeEscalation === false &&
        !guard.privileged && guard.capabilities?.drop?.join('|') === 'ALL' && !guard.capabilities.add?.length, problem);
    requireExact(actor.volumeMounts?.length === Object.keys(mounts).length &&
        new Set(actor.volumeMounts.map(mount => mount.name)).size === Object.keys(mounts).length, problem);
    for (const mount of actor.volumeMounts) {
        const expected = Object.hasOwn(mounts, mount.name) ? mounts[mount.name] : null;
        const volumes = spec.volumes?.filter(item => item.name === mount.name);
        requireExact(expected && mount.mountPath === expected[0] && mount.subPath === expected[1] &&
            !!mount.readOnly === expected[2] && !mount.mountPropagation && !mount.subPathExpr && volumes?.length === 1 &&
            Object.keys(volumes[0]).sort().join('|') === 'emptyDir|name' && volumes[0].emptyDir?.medium === 'Memory' &&
            volumes[0].emptyDir?.sizeLimit === '1Mi', problem);
    }
    return meta.name;
}

function command(args, timeout, input, limit) {
    return new Promise((ok, reject) => {
        const child = spawn(kubectl, ['--kubeconfig', kubeconfig, '--context', context, '-n', namespace, ...args],
            { windowsHide: true, shell: false });
        const result = boundedOutput(limit);
        const timer = setTimeout(() => child.kill(), timeout);
        child.stdout.on('data', chunk => {
            if (!result.add(chunk)) child.kill();
        });
        child.stderr.resume();
        child.on('error', () => reject(new Error('Could not open the protected Station completion publisher.')));
        child.stdin.on('error', () => child.kill());
        child.on('close', code => {
            clearTimeout(timer);
            if (code === 0 && !result.exceeded) ok(result.text());
            else reject(new Error('The protected Station completion publication was not confirmed.'));
        });
        child.stdin.end(input);
    });
}

function terminalInputScript(batch, deadline) {
    requireExact(Number.isSafeInteger(deadline) && String(deadline).length === 13 &&
        typeof batch?.reporterScope === 'string' && Buffer.byteLength(batch.reporterScope) <= 2048 &&
        typeof batch?.writerAudit === 'string' && Buffer.byteLength(batch.writerAudit) <= 6000,
    'The exact Station completion files are outside their publication bounds.');
    const source = readFileSync(resolve(__dirname, 'callback-station-terminal-inputs.sh'), 'utf8').replace(/\r/g, '');
    const contents = [batch.reporterScope,batch.writerAudit].map(wire => Buffer.from(wire).toString('base64')).join('\n');
    return `program=$(cat <<'TERMINAL_PROGRAM'\n${source}\nTERMINAL_PROGRAM\n)\n` +
        `/bin/sh -ec "$program" sh ${deadline} <<'TERMINAL_INPUT'\n${contents}\nTERMINAL_INPUT\n`;
}

async function prepareCompletionPublisher({ plan, rolloutScope }) {
    const fields = ['tenant', 'runtime', 'switchCore', 'adapterBoot', 'interaction', 'voicePod'];
    requireExact(plan && fields.every(name => exactString(plan[name], uuid)) && exactString(rolloutScope, /^[0-9a-f]{10}$/),
        'Expected the original Station operator plan and authorized rollout.');
    const bound = Object.fromEntries(fields.map(name => [name, plan[name]]));
    const flags = ['--request-timeout=3s'];
    const [server, label, pods] = await Promise.all([
        command([...flags, 'config', 'view', '--minify', '-o', 'jsonpath={.clusters[0].cluster.server}'], 3500),
        command([...flags, 'get', 'namespace', namespace, '-o', 'jsonpath={.metadata.labels.projectpoutine\\.version}'], 3500),
        command([...flags, 'get', 'pod', '-l', 'app.kubernetes.io/name=voice-switch', '-o', 'json'], 3500, undefined, podJSONLimit),
    ]);
    requireExact(server === 'https://127.0.0.1:26472' && label === 'v2', 'Expected the dedicated local V2 Kubernetes publisher context.');
    const pod = publisherPod(JSON.parse(pods), bound.voicePod, rolloutScope);
    let published = false;
    return async function publish({ custodyPlan, grant, nativeBundle, pickup }) {
        requireExact(!published, 'The prepared Station completion publisher accepts one batch.');
        published = true;
        const sampled = Date.now();
        const monotonic = performance.now();
        const batch = prepareCompletionInputs({ plan: bound, custodyPlan, grant, nativeBundle, pickup }, sampled);
        const custody = JSON.parse(custodyPlan);
        const deadline = Date.parse(custody.deadline);
        const script = terminalInputScript(batch, deadline);
        const remaining = Math.min(deadline - Date.now(), Math.floor(deadline - sampled - (performance.now() - monotonic)));
        requireExact(remaining > 0, 'The original Station reservation cutoff elapsed.');
        const shell = 'tr -d \\\\015 | /bin/sh -se';
        const reply = await command(['--request-timeout=5s', 'exec', '-i', pod, '-c', publisher, '--', '/bin/sh', '-ec', shell],
            Math.min(remaining, 5500), script);
        requireExact(reply === 'published\n' || reply === 'replayed\n', 'The Station completion publisher did not return an exact outcome.');
        return { attempt: custody.attempt, outcome: reply.trim() };
    };
}

async function publishCompletionInputs(input) {
    const publish = await prepareCompletionPublisher(input);
    return publish(input);
}

function wrapInputScript(batch) {
    requireExact(typeof batch?.wire === 'string' && batch.wire.length > 0 && Buffer.byteLength(batch.wire) <= 1024 &&
        Number.isSafeInteger(batch.deadline) && String(batch.deadline).length === 13, 'The Station Wrap plan is outside its publication bounds.');
    const source = readFileSync(resolve(__dirname, 'callback-station-wrap-input.sh'), 'utf8').replace(/\r/g, '');
    const content = Buffer.from(batch.wire);
    const digest = createHash('sha256').update(content).digest('hex');
    return `program=$(cat <<'WRAP_PROGRAM'\n${source}\nWRAP_PROGRAM\n)\n` +
        `/bin/sh -ec "$program" sh ${batch.deadline} ${digest} <<'WRAP_INPUT'\n${content.toString('base64')}\nWRAP_INPUT\n`;
}

function literal(env, name) {
    const entries = env?.filter(item => item.name === name);
    return entries?.length === 1 && !entries[0].valueFrom ? entries[0].value : undefined;
}

function checkedWrapTrust(pods, service, platform, publicLeaf, { plan, rolloutScope, endpoint, serverSHA256, terminalWrapLeaf }) {
    const podName = publisherPod(pods, plan.voicePod, rolloutScope);
    const voice = pods.items.find(item => item.metadata.name === podName && item.metadata.uid === plan.voicePod);
    const image = pinnedPublisherImage(voice, rolloutScope);
    const core = voice.spec.containers.filter(item => item.name === 'voice-switch');
    const actor = voice.spec.containers.filter(item => item.name === 'station-physical-wrap');
    const recipient = voice.status.containerStatuses.filter(item => item.name === 'station-physical-wrap');
    const wrapMounts = actor[0]?.volumeMounts;
    const guard = actor[0]?.securityContext;
    const platformActor = platform.spec?.template?.spec?.containers;
    const env = platformActor?.[0]?.env;
    const issue = 'The installed Wrap projection trust, plan consumer, or private voice route changed.';
    requireExact(privateVoiceEndpoint(endpoint) && service.metadata?.name === 'voice-ingress' && service.metadata?.namespace === namespace &&
        service.metadata?.labels?.['projectpoutine.version'] === 'v2' && service.spec?.type === 'ClusterIP' &&
        service.spec.selector?.['app.kubernetes.io/name'] === 'platform-tenant' && service.spec.selector?.['projectpoutine.version'] === 'v2' &&
        service.spec?.ports?.length === 1 && service.spec.ports[0].port === 9443 && endpoint === `${service.spec.clusterIP}:9443`, issue);
    requireExact(core.length === 1 && literal(core[0].env, 'V2_CALLBACK_WORKER_INGRESS') === endpoint &&
        literal(core[0].env, 'V2_CALLBACK_WORKER_SERVER_SHA256') === serverSHA256 &&
        exactString(publicLeaf, /^[A-Za-z0-9+/]+={0,2}$/) &&
        createHash('sha256').update(new X509Certificate(Buffer.from(publicLeaf, 'base64')).raw).digest('hex') === serverSHA256, issue);
    requireExact(platform.metadata?.name === 'platform-tenant' && platform.metadata?.namespace === namespace &&
        platform.metadata?.uid === '53183434-8527-418d-b7d5-0410d96e5c8b' && platform.status?.readyReplicas === 1 &&
        platform.status?.observedGeneration === platform.metadata.generation && platformActor?.length === 1 &&
        literal(env, 'V2_CALLBACK_PHYSICAL_TERMINAL_PROFILE') === 'installed-local' &&
        literal(env, 'V2_CALLBACK_PHYSICAL_TERMINAL_TENANT') === plan.tenant && literal(env, 'V2_CALLBACK_PHYSICAL_TERMINAL_RUNTIME') === plan.runtime &&
        literal(env, 'V2_CALLBACK_PHYSICAL_TERMINAL_WRAP_LEAF_SHA256') === terminalWrapLeaf, issue);
    requireExact(actor.length === 1 && recipient.length === 1 && recipient[0].ready && recipient[0].imageID === image &&
        actor[0].image === image && actor[0].imagePullPolicy === 'Never' && guard?.runAsUser === 65548 && guard.runAsGroup === 65532 &&
        guard.readOnlyRootFilesystem === true && guard.allowPrivilegeEscalation === false && wrapMounts?.length === 2 &&
        wrapMounts.every(mount => mount.readOnly === true && mount.subPath === 'private' && !mount.subPathExpr && !mount.mountPropagation) &&
        wrapMounts.some(mount => mount.name === 'completion-wrap-plan' && mount.mountPath === '/station-wrap-plan') &&
        wrapMounts.some(mount => mount.name === 'completion-wrap-tls' && mount.mountPath === '/station-wrap-tls'), issue);
    return podName;
}

async function prepareWrapPublisher({ plan, rolloutScope, endpoint, serverSHA256, terminalWrapLeaf }) {
    const scopeFields = ['tenant', 'runtime', 'switchCore', 'adapterBoot', 'interaction', 'voicePod'];
    const fingerprint = /^(?!0{64}$)[a-f0-9]{64}$/;
    requireExact(plan && scopeFields.every(name => exactString(plan[name], uuid)) && exactString(rolloutScope, /^[0-9a-f]{10}$/) &&
        privateVoiceEndpoint(endpoint) && exactString(serverSHA256, fingerprint) && exactString(terminalWrapLeaf, fingerprint) &&
        serverSHA256 !== terminalWrapLeaf, 'Expected the authorized Station Wrap publisher scope.');
    const bound = Object.fromEntries([...scopeFields, 'offerRevision'].map(name => [name, plan[name]]));
    const trusted = { plan: bound, rolloutScope, endpoint, serverSHA256, terminalWrapLeaf };
    const flags = ['--request-timeout=3s'];
    const [server, label, pods, service, platform, publicLeaf] = await Promise.all([
        command([...flags, 'config', 'view', '--minify', '-o', 'jsonpath={.clusters[0].cluster.server}'], 3500),
        command([...flags, 'get', 'namespace', namespace, '-o', 'jsonpath={.metadata.labels.projectpoutine\\.version}'], 3500),
        command([...flags, 'get', 'pod', '-l', 'app.kubernetes.io/name=voice-switch', '-o', 'json'], 3500, undefined, podJSONLimit),
        command([...flags, 'get', 'service', 'voice-ingress', '-o', 'json'], 3500),
        command([...flags, 'get', 'deployment', 'platform-tenant', '-o', 'json'], 3500),
        command([...flags, 'get', 'secret', 'voice-ingress-server', '-o', 'jsonpath={.data.tls\\.crt}'], 3500),
    ]);
    requireExact(server === 'https://127.0.0.1:26472' && label === 'v2', 'Expected the dedicated local V2 Wrap publisher context.');
    const pod = checkedWrapTrust(JSON.parse(pods), JSON.parse(service), JSON.parse(platform), publicLeaf, trusted);
    let original;
    let active = false;
    return async function publishWrap({ custodyPlan, pickup, terminalAck, terminalProof }) {
        requireExact(!active, 'The original Station Wrap publication is already in progress.');
        const wall = Date.now();
        const monotonic = performance.now();
        const sampled = original?.sampled ?? { wall, monotonic };
        const batch = buildWrapInput({ ...trusted, custodyPlan, pickup, terminalAck, terminalProof }, sampled.wall);
        requireExact(!original || (original.custodyPlan === custodyPlan && original.pickup === pickup &&
            original.terminalAck === terminalAck && original.terminalProof === terminalProof && original.wire === batch.wire),
        'The prepared Station Wrap publisher accepts only the original evidence.');
        original ??= { sampled, custodyPlan, pickup, terminalAck, terminalProof, wire: batch.wire };
        const script = wrapInputScript(batch);
        const remaining = Math.min(batch.deadline - Date.now(), Math.floor(batch.deadline - sampled.wall - (performance.now() - sampled.monotonic)));
        requireExact(remaining > 0, 'The original Station Wrap publication cutoff elapsed.');
        active = true;
        try {
            const reply = await command(['--request-timeout=5s', 'exec', '-i', pod, '-c', publisher, '--', '/bin/sh', '-ec',
                'tr -d \\\\015 | /bin/sh -se'], Math.min(remaining, 5500), script);
            requireExact(reply === 'published\n' || reply === 'replayed\n', 'The Station Wrap publisher did not return an exact outcome.');
            return { attempt: batch.attempt, outcome: reply.trim(), deadline: batch.deadline };
        } finally {
            active = false;
        }
    };
}

module.exports = { prepareCompletionPublisher, publishCompletionInputs, publisherPod, terminalInputScript,
    prepareWrapPublisher, wrapInputScript, checkedWrapTrust };
