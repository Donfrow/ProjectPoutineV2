'use strict';

const { spawn } = require('node:child_process');
const { createHash, randomUUID, X509Certificate } = require('node:crypto');
const { resolve } = require('node:path');
const { performance } = require('node:perf_hooks');
const { readFileSync, unlinkSync } = require('node:fs');
const { setTimeout: sleep } = require('node:timers/promises');
const { Agent, request } = require('node:https');
const { BoundedLines, canonicalJSON, readPreflight } = require('../../local/Register-CallbackStationAttempt.cjs');
const { marker, prepareInstalledBrowser, readInstalledStationSetupDiagnostic, startInstalledBrowser,
    startInstalledSetup } = require('../../local/CallbackStationInstalledSetup.cjs');
const { launchInstalledActor } = require('../../local/CallbackStationInstalledActors.cjs');
const diagnosticImages = require('../../local/CallbackStationDiagnosticImages.json');
const { startRegistration } = require('../../local/CallbackStationInstalledRegistration.cjs');
const { prepareRecipientPublisher } = require('../../local/Publish-CallbackStationRecipientInputs.cjs');
const { preflightMiddlePublisher } = require('../../local/Publish-CallbackStationMiddleInputs.cjs');
const { preparePickupPublisher } = require('../../local/Publish-CallbackStationPickupInputs.cjs');
const { prepareCompletionPublisher, prepareWrapPublisher } = require('../../local/Publish-CallbackStationCompletionInputs.cjs');
const { openInstalledPhysicalBrowser } = require('./installed-physical-browser-qa.cjs');

const root = resolve(__dirname, '../../..');
const local = resolve(root, 'deploy/local');
const kube = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe';
const powershell = 'C:/Windows/System32/WindowsPowerShell/v1.0/powershell.exe';
const flags = ['--kubeconfig', resolve(root, 'bin/projectpoutine-v2/kubeconfig.yaml'), '--context',
    'k3d-projectpoutine-v2-dev', '-n', 'projectpoutine-v2'];
const originalTenant = 'f5bbc6f9-e004-477e-8953-0788632f00cc';
const originalQueue = '8583d7d5-420e-4197-bc1e-b9dedc099f26';
const baselineVoiceImage = 'docker.io/projectpoutine-v2/voice@sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481';
const baselinePlatformImage = 'docker.io/projectpoutine-v2/platform@sha256:4ef6343beb6e2d59b2370c6da97c425a8dc956f3b89388b22ea275a8dde7778c';
const launcherImage = 'docker.io/projectpoutine-v2/voice@sha256:eb991593f926b46f7ac9d18975d4c259587dc94ce4b392a7ab83720bfe2ee626';
const publisherImage = 'docker.io/projectpoutine-v2/voice@sha256:fd40ef567b67f6318d989edc9e7eb9eae986cd55fea648b6ee552da2f3b7c6ec';
const origin = 'https://localhost:28443';
const uuid = /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const scopePattern = /^[a-f0-9]{10}$/;
const rolloutAnnotation = 'projectpoutine.station-physical-rollout';
const replacementAnnotation = 'projectpoutine.station-replacement';
const diagnosticScopes = new Map([
    [diagnosticImages.replacement, ['0d1b4ed6-a2dc-4cdc-9adb-a37a79dde4fd', '8622d1a1-97f7-417a-b832-cafcebae5176']],
    [diagnosticImages.subsequentReplacement, [diagnosticImages.subsequentTenant, diagnosticImages.subsequentQueue]],
    [diagnosticImages.protectedReplacement, [diagnosticImages.protectedTenant, diagnosticImages.protectedQueue]],
    [diagnosticImages.preparedReplacement, [diagnosticImages.preparedTenant, diagnosticImages.preparedQueue]],
    [diagnosticImages.tenthReplacement, [diagnosticImages.tenthTenant, diagnosticImages.tenthQueue]],
    [diagnosticImages.eleventhReplacement, [diagnosticImages.eleventhTenant, diagnosticImages.eleventhQueue]],
    [diagnosticImages.twelfthReplacement, [diagnosticImages.twelfthTenant, diagnosticImages.twelfthQueue]],
    [diagnosticImages.thirteenthReplacement, [diagnosticImages.thirteenthTenant, diagnosticImages.thirteenthQueue]],
    [diagnosticImages.fourteenthReplacement, [diagnosticImages.fourteenthTenant, diagnosticImages.fourteenthQueue]],
    [diagnosticImages.fifteenthReplacement, [diagnosticImages.fifteenthTenant, diagnosticImages.fifteenthQueue]],
    [diagnosticImages.sixteenthReplacement, [diagnosticImages.sixteenthTenant, diagnosticImages.sixteenthQueue]],
    [diagnosticImages.seventeenthReplacement, [diagnosticImages.seventeenthTenant, diagnosticImages.seventeenthQueue]],
    [diagnosticImages.eighteenthReplacement, [diagnosticImages.eighteenthTenant, diagnosticImages.eighteenthQueue]],
    [diagnosticImages.nineteenthReplacement, [diagnosticImages.nineteenthTenant, diagnosticImages.nineteenthQueue]],
].filter(([scope]) => scope !== undefined));
const protectedScopes = new Set([diagnosticImages.protectedReplacement, diagnosticImages.preparedReplacement,
    diagnosticImages.tenthReplacement, diagnosticImages.eleventhReplacement, diagnosticImages.twelfthReplacement,
    diagnosticImages.thirteenthReplacement, diagnosticImages.fourteenthReplacement, diagnosticImages.fifteenthReplacement,
    diagnosticImages.sixteenthReplacement, diagnosticImages.seventeenthReplacement, diagnosticImages.eighteenthReplacement,
    diagnosticImages.nineteenthReplacement]
    .filter(scope => scope !== undefined));
const workerNames = [
    'voice-switch', 'voice-observer', 'voice-browser', 'station-relay', 'station-witness', 'station-browser-adapter',
    'station-prebridge-plan-publisher', 'station-recipient-control', 'station-terminal-writer', 'station-terminal-inspect',
    'station-terminal-proof', 'station-physical-transfer', 'station-physical-admission', 'station-recipient-broker',
    'station-recipient-reader', 'station-park-proof-reporter', 'station-physical-end', 'station-physical-terminal-pair',
    'station-physical-wrap', 'station-physical-pickup-project', 'station-completion-plan-publisher',
    'station-physical-bridge', 'station-physical-pickup-native', 'station-physical-connected',
];
const initNames = ['station-worker-init', 'station-prebridge-init', 'station-prebridge-custody-init', 'station-completion-worker-init',
    'station-middle-worker-init'];
let stage = 'local target preflight';

function check(valid, message = 'The installed callback acceptance scope changed.') {
    if (!valid) throw new Error(message);
}

function validID(value) {
    return typeof value === 'string' && value.length === 36 && uuid.test(value) && value !== '00000000-0000-0000-0000-000000000000';
}

function validScope(value) {
    return typeof value === 'string' && value.length === 10 && scopePattern.test(value);
}

function namesAre(containers, names) {
    return containers?.length === names.length && containers.every((container, index) => container.name === names[index]);
}

function literal(container, name) {
    const matches = container?.env?.filter(entry => entry.name === name);
    check(matches?.length === 1 && !matches[0].valueFrom && typeof matches[0].value === 'string', 'Installed callback profile setting changed.');
    return matches[0].value;
}

function readScopedLogin(credentials, replacementScope) {
    const suffix = replacementScope === undefined ? '' : '-' + replacementScope;
    check(credentials.metadata?.namespace === 'projectpoutine-v2' && credentials.metadata.name === 'callback332-acceptance-login' + suffix &&
        validID(credentials.metadata.uid) && !credentials.metadata.deletionTimestamp && credentials.immutable === true &&
        credentials.type === 'Opaque' && credentials.metadata.labels?.['projectpoutine.version'] === 'v2' &&
        credentials.metadata.labels?.['projectpoutine.acceptance'] === 'callback332' &&
        (credentials.metadata.labels?.['projectpoutine.callback-replacement'] ?? undefined) === replacementScope);
    const login = Object.fromEntries(Object.entries(credentials.data).map(([name, value]) => [name, Buffer.from(value, 'base64').toString('utf8')]));
    check(typeof login.tenantSlug === 'string' && login.tenantSlug.length === 32 && /^callback332-[a-f0-9]{20}$/.test(login.tenantSlug) &&
        (replacementScope === undefined || login.tenantSlug.startsWith('callback332-' + replacementScope)) &&
        login.agentEmail === 'agent-' + login.tenantSlug + '@example.invalid' &&
        login.adminEmail === 'admin-' + login.tenantSlug + '@example.invalid' &&
        /^V2![a-f0-9]{64}$/.test(login.agentPassword) && /^V2![a-f0-9]{64}$/.test(login.adminPassword) &&
        login.agentPassword !== login.adminPassword, 'The installed acceptance login does not have the exact synthetic identity.');
    return login;
}

function execute(command, args, milliseconds, input) {
    return new Promise((finish, reject) => {
        const child = spawn(command, args, { cwd: root, windowsHide: true, shell: false });
        const clock = setTimeout(() => child.kill(), milliseconds);
        let output = '';
        child.stdout.on('data', chunk => {
            output += chunk;
            if (output.length > 340000) child.kill();
        });
        child.stderr.resume();
        child.stdin.on('error', () => child.kill());
        child.on('error', reject);
        child.on('close', code => {
            clearTimeout(clock);
            if (code === 0) finish(output);
            else reject(new Error('Scoped command failed during ' + stage + '.'));
        });
        child.stdin.end(input);
    });
}

const kubectl = (args, timeout = 4500, input) => execute(kube, [...flags, '--request-timeout=4s', ...args], timeout, input);
const json = async (...args) => JSON.parse(await kubectl([...args, '-o', 'json']));
const operator = (path, action, more = [], timeout = 8500) => execute(powershell, ['-NoProfile', '-NonInteractive', '-File',
    resolve(local, 'Invoke-CallbackStationOperator.ps1'), '-Action', action, '-PlanPath', path, ...more], timeout);
const script = (file, args, timeout = 7500) => execute(powershell,
    ['-NoProfile', '-NonInteractive', '-File', resolve(local, file), ...args], timeout);
const sql = query => kubectl(['exec', '-i', 'postgres-0', '--', 'psql', '-XqAtw', '-v', 'ON_ERROR_STOP=1',
    '-U', 'v2_bootstrap', '-d', 'poutine_v2'], 3300, 'BEGIN READ ONLY;\n' + query + '\nROLLBACK;\n');

async function readOwner(pod, deployment) {
    const owners = pod.metadata.ownerReferences?.filter(item => item.controller && item.kind === 'ReplicaSet');
    check(owners?.length === 1 && /^[a-z0-9-]+$/.test(owners[0].name) && validID(owners[0].uid));
    const replica = await json('get', 'replicaset', owners[0].name);
    return replica.metadata.uid === owners[0].uid && replica.metadata.ownerReferences?.some(item =>
        item.controller && item.kind === 'Deployment' && item.name === deployment.metadata.name && item.uid === deployment.metadata.uid);
}

function checkLauncher(launcher, pod, name, replacementScope, tenant, platform, platformPod, deliveryScope) {
    const labels = resource => resource.metadata.labels ?? {};
    const tenantLabel = 'projectpoutine.callback-tenant';
    const scopeLabel = 'projectpoutine.callback-replacement';
    const images = { 'station-enrollment': launcherImage, 'station-plan-publisher': publisherImage };
    check(pod.metadata.name === name && validID(pod.metadata.uid) && !pod.metadata.deletionTimestamp &&
        pod.spec.nodeName === 'k3d-projectpoutine-v2-dev-server-0' && pod.spec.automountServiceAccountToken === false &&
        !pod.spec.hostNetwork && !pod.spec.hostPID && !pod.spec.hostIPC &&
        namesAre(pod.spec.containers, ['station-enrollment', 'station-plan-publisher']) &&
        pod.spec.containers.every(container => container.image === images[container.name] && container.imagePullPolicy === 'Never') &&
        namesAre(pod.spec.initContainers, ['prepare']) && pod.spec.initContainers[0].image === publisherImage &&
        namesAre(pod.status.initContainerStatuses, ['prepare']) && pod.status.initContainerStatuses[0].imageID === publisherImage &&
        pod.status.initContainerStatuses[0].state?.terminated?.exitCode === 0 &&
        pod.status.containerStatuses.length === 2 && pod.status.containerStatuses.every(status => status.ready && status.imageID === images[status.name]) &&
        pod.spec.volumes.some(volume => volume.name === 'launcher-identity' && volume.secret?.secretName === name) &&
        [launcher, pod].every(item => labels(item)['projectpoutine.version'] === 'v2' &&
            labels(item)['projectpoutine.station-enrollment'] === 'launcher' &&
            labels(item)[scopeLabel] === replacementScope &&
            (replacementScope === undefined || labels(item)[tenantLabel] === tenant)));
    const generation = literal(platform.spec.containers[0], 'V2_CALLBACK_ENROLLMENT_GENERATION');
    const runtime = literal(platform.spec.containers[0], 'V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME');
    check(validID(generation) && validID(runtime));
    for (const spec of [platform.spec, platformPod.spec]) {
        const container = spec.containers[0];
        const endName = 'V2_CALLBACK_PHYSICAL_END_WORKER_DB';
        const db = container.env.filter(entry => entry.name === endName);
        check(literal(container, 'V2_CALLBACK_ENROLLMENT_TENANT') === tenant &&
            literal(container, 'V2_CALLBACK_ENROLLMENT_GENERATION') === generation &&
            literal(container, 'V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME') === runtime &&
            literal(container, 'V2_CALLBACK_ENROLLMENT_PROFILE') === 'installed-local' &&
            literal(container, 'V2_CALLBACK_ENROLLMENT_PROMOTION_PATHS') === 'true' &&
            literal(container, 'V2_CALLBACK_BROWSER_BINDING_PROFILE') === 'installed-local' &&
            literal(container, 'V2_CALLBACK_BROWSER_ACTIVATION_PROFILE') === 'installed-local' &&
            literal(container, 'V2_CALLBACK_PHYSICAL_DELIVERY_TENANT') === tenant &&
            literal(container, 'V2_CALLBACK_ENROLLMENT_LEAF_SHA256') === launcher.data['client-leaf.sha256'] &&
            db.length === 1 && !db[0].value && db[0].valueFrom?.secretKeyRef?.name === 'callback-station-delivery-' + deliveryScope &&
            db[0].valueFrom.secretKeyRef.key === endName && !db[0].valueFrom.secretKeyRef.optional,
        'Platform does not pin this enrollment launcher, tenant, and independent delivery scope.');
    }
}

function checkLauncherCredential(wire, launcher, replacementScope, tenant) {
    if (replacementScope === undefined) return;
    const fields = wire.trim().split('|');
    check(fields.length === 5 && validID(fields[0]) && fields[1] === 'true' && fields[2] === replacementScope && fields[3] === tenant &&
        typeof fields[4] === 'string' && fields[4].length > 0 && fields[4].length <= 8192,
    'The replacement launcher credential is outside the immutable tenant scope.');
    const certificate = new X509Certificate(Buffer.from(fields[4], 'base64'));
    check(createHash('sha256').update(certificate.raw).digest('hex') === launcher.data['client-leaf.sha256'],
        'The replacement launcher credential does not match its public leaf pin.');
}

async function installedTarget(interaction, replacementScope) {
    check(validID(interaction) && (replacementScope === undefined || validScope(replacementScope)));
    const diagnostic = diagnosticScopes.has(replacementScope);
    const voiceImage = diagnostic ? diagnosticImages.voice : baselineVoiceImage;
    const correctedPlatform = ['332dec13fa', '332dec13fb'].includes(replacementScope);
    const ownerLeasePlatform = replacementScope === '332dec13fc';
    const answerReadPlatform = replacementScope === '332dec13fd';
    const pickupPlannerPlatform = replacementScope === '332dec13fe';
    const custodyRetryPlatform = replacementScope === '332dec13ff';
    const platformImage = custodyRetryPlatform ? diagnosticImages.nineteenthPlatform :
        pickupPlannerPlatform ? diagnosticImages.eighteenthPlatform : answerReadPlatform ? diagnosticImages.seventeenthPlatform :
        ownerLeasePlatform ? diagnosticImages.sixteenthPlatform : correctedPlatform ? diagnosticImages.fourteenthPlatform :
        ['332dec13f8', '332dec13f9'].includes(replacementScope) ? diagnosticImages.twelfthPlatform :
            diagnostic ? diagnosticImages.platform : baselinePlatformImage;
    check(/^docker\.io\/projectpoutine-v2\/platform@sha256:[a-f0-9]{64}$/.test(platformImage) &&
        (!correctedPlatform || (diagnostic && platformImage !== diagnosticImages.twelfthPlatform)) &&
        (!ownerLeasePlatform || (diagnostic && platformImage !== diagnosticImages.fourteenthPlatform)) &&
        (!answerReadPlatform || (diagnostic && platformImage !== diagnosticImages.sixteenthPlatform)) &&
        (!pickupPlannerPlatform || (diagnostic && platformImage !== diagnosticImages.seventeenthPlatform)) &&
        (!custodyRetryPlatform || (diagnostic && platformImage !== diagnosticImages.eighteenthPlatform)),
        'The exact installed acceptance Platform image is unavailable.');
    const suffix = replacementScope === undefined ? '' : '-' + replacementScope;
    const launcherName = 'station-enrollment-launcher' + suffix;
    const [endpoint, pg, pods, route, deployment, platform, platformPods] = await Promise.all([
        kubectl(['config', 'view', '--minify', '-o', 'jsonpath={.clusters[0].cluster.server}']),
        kubectl(['get', 'pod', 'postgres-0', '-o', 'jsonpath={.metadata.uid}']),
        json('get', 'pod', '-l', 'app.kubernetes.io/name=voice-switch'),
        json('get', 'configmap', 'voice-route-config'),
        json('get', 'deployment', 'voice-switch'),
        json('get', 'deployment', 'platform-tenant'),
        json('get', 'pod', '-l', 'app.kubernetes.io/name=platform-tenant'),
    ]);
    const pod = pods.items[0];
    const platformPod = platformPods.items[0];
    const scope = pod?.metadata.annotations?.[rolloutAnnotation];
    const voiceTemplate = deployment.spec.template;
    const platformTemplate = platform.spec.template;
    check(endpoint === 'https://127.0.0.1:26472' && pg === 'e2a52b82-dee8-4499-8cd1-2c998b459b7d' &&
        deployment.metadata.uid === '4a0a8333-d8c8-4ca5-8475-36fb6679e559' &&
        deployment.status.observedGeneration === deployment.metadata.generation && deployment.status.readyReplicas === 1 &&
        pods.items.length === 1 && validID(pod.metadata.uid) && validScope(scope) &&
        (replacementScope === undefined ? scope === 'db7cb79948' : scope !== 'db7cb79948' && scope !== replacementScope) &&
        scope === voiceTemplate.metadata.annotations?.[rolloutAnnotation] &&
        !pod.metadata.deletionTimestamp && pod.spec.nodeName === 'k3d-projectpoutine-v2-dev-server-0' &&
        namesAre(pod.spec.containers, workerNames) && namesAre(voiceTemplate.spec.containers, workerNames) &&
        namesAre(pod.spec.initContainers, initNames) && namesAre(pod.status.initContainerStatuses, initNames) &&
        (!diagnostic || (namesAre(voiceTemplate.spec.initContainers, initNames) &&
            [...voiceTemplate.spec.containers, ...voiceTemplate.spec.initContainers]
                .every(container => container.image === voiceImage && container.imagePullPolicy === 'Never'))) &&
        pod.spec.initContainers.every(container => container.image === voiceImage && container.imagePullPolicy === 'Never') &&
        pod.status.initContainerStatuses.every(status => status.imageID === voiceImage && status.state?.terminated?.exitCode === 0) &&
        pod.status.containerStatuses.length === workerNames.length &&
        pod.spec.containers.every(container => container.image === voiceImage && container.imagePullPolicy === 'Never') &&
        pod.status.containerStatuses.every(status => status.ready && status.imageID === voiceImage) &&
        route.metadata.labels?.['projectpoutine.version'] === 'v2' && route.data.browserEnabled === 'true' &&
        route.data.mediaEnabled === 'true' && validID(route.data.generation));
    check(platform.metadata.uid === '53183434-8527-418d-b7d5-0410d96e5c8b' &&
        platform.status.observedGeneration === platform.metadata.generation && platform.status.readyReplicas === 1 &&
        platformPods.items.length === 1 && validID(platformPod.metadata.uid) && !platformPod.metadata.deletionTimestamp &&
        platformPod.spec.nodeName === 'k3d-projectpoutine-v2-dev-server-0' && namesAre(platformPod.spec.containers, ['platform']) &&
        namesAre(platformTemplate.spec.containers, ['platform']) && !platformTemplate.spec.containers[0].envFrom &&
        !platformPod.spec.containers[0].envFrom && platformTemplate.spec.containers[0].image === platformImage &&
        (!diagnostic || platformPod.spec.containers[0].image === platformImage) &&
        platformPod.status.containerStatuses.length === 1 && platformPod.status.containerStatuses[0].ready &&
        platformPod.status.containerStatuses[0].imageID === platformImage &&
        platformTemplate.metadata.annotations?.[replacementAnnotation] === replacementScope &&
        platformPod.metadata.annotations?.[replacementAnnotation] === replacementScope);
    const [core, sources, service, launcher, launcherPod, credentials, tls, voiceOwner, platformOwner, launcherCredential] = await Promise.all([
        kubectl(['exec', pod.metadata.name, '-c', 'voice-switch', '--', '/opt/freeswitch/bin/fs_cli',
            '-n', '-x', 'global_getvar core_uuid', 'voice-switch']),
        json('get', 'configmap', 'callback-station-pickup-sources-' + scope),
        json('get', 'service', 'voice-ingress'),
        json('get', 'configmap', launcherName),
        json('get', 'pod', launcherName),
        json('get', 'secret', 'callback332-acceptance-login' + suffix),
        kubectl(['get', 'secret', 'platform-tenant-tls', '-o', 'jsonpath={.data.tls\\.crt}']),
        readOwner(pod, deployment),
        readOwner(platformPod, platform),
        replacementScope === undefined ? null : kubectl(['get', 'secret', launcherName, '-o',
            'jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\\.callback-replacement}|{.metadata.labels.projectpoutine\\.callback-tenant}|{.data.tls\\.crt}']),
    ]);
    check(voiceOwner && platformOwner);
    const login = readScopedLogin(credentials, replacementScope);
    const active = (await sql(`
SELECT concat_ws('|',b.tenant_id,b.queue_id,b.generation)
FROM v2_voice.bindings b JOIN v2_identity.tenants t ON t.id=b.tenant_id
WHERE b.generation='${route.data.generation}' AND t.slug='${login.tenantSlug}'
 AND b.enabled AND NOT b.drained AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
 AND (SELECT count(*) FROM v2_voice.bindings WHERE enabled)=1
 AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
 AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384;`)).trim().split('|');
    check(active.length === 3 && active.every(validID) && active[2] === route.data.generation);
    const [tenant, queue, binding] = active;
    check(replacementScope === undefined ? tenant === originalTenant && queue === originalQueue :
        tenant !== originalTenant && queue !== originalQueue);
    check(validID(core.trim()) && sources.immutable === true && sources.metadata.labels?.['projectpoutine.callback-tenant'] === tenant &&
        sources.metadata.labels?.['projectpoutine.station-physical-rollout'] === scope &&
        service.spec.type === 'ClusterIP' && service.spec.selector?.['app.kubernetes.io/name'] === 'platform-tenant' &&
        service.spec.ports.length === 1 && service.spec.ports[0].port === 9443 && route.data.ingressAddress === service.spec.clusterIP &&
        launcher.metadata.name === launcherName && launcher.immutable === true &&
        /^[a-f0-9]{64}$/.test(launcher.data['server-leaf.sha256']) && /^[a-f0-9]{64}$/.test(launcher.data['client-leaf.sha256']));
    if (diagnostic) {
        const [pinnedTenant, pinnedQueue] = diagnosticScopes.get(replacementScope);
        check(tenant === pinnedTenant && queue === pinnedQueue);
    }
    checkLauncher(launcher, launcherPod, launcherName, replacementScope, tenant, platformTemplate, platformPod, scope);
    checkLauncherCredential(launcherCredential, launcher, replacementScope, tenant);
    for (const entry of [voiceTemplate, pod]) {
        check(literal(entry.spec.containers[0], 'V2_CALLBACK_WORKER_SERVER_SHA256') === launcher.data['server-leaf.sha256'] &&
            literal(entry.spec.containers[0], 'V2_CALLBACK_WORKER_INGRESS') === service.spec.clusterIP + ':9443');
    }
    const pin = createHash('sha256').update(new X509Certificate(Buffer.from(tls, 'base64')).publicKey.export({
        type: 'spki', format: 'der',
    })).digest('base64');
    const admitted = await sql(`
SELECT i.id FROM v2_voice.callback_requests q
JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(q.tenant_id,q.callback_task)
JOIN v2_voice.calls c ON (c.tenant_id,c.id,c.binding,c.queue_id)=(q.tenant_id,q.call_id,q.binding,q.queue_id)
JOIN v2_voice.observations o ON (o.tenant_id,o.id,o.binding)=(c.tenant_id,c.observation,c.binding)
JOIN v2_voice.bindings b ON (b.tenant_id,b.generation)=(q.tenant_id,q.binding)
JOIN v2_identity.tenants t ON t.id=q.tenant_id
WHERE (q.tenant_id,q.queue_id,q.binding,i.id)=('${tenant}','${queue}','${binding}','${interaction}')
  AND t.slug='${login.tenantSlug}' AND q.recipient_kind='local_fixture' AND b.enabled AND NOT b.drained
  AND c.core_uuid='${core.trim()}' AND c.state='closed' AND o.retired_at IS NULL AND i.state='callback_waiting'
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_operator_plans WHERE tenant_id=q.tenant_id)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected')); `);
    check(admitted.trim() === interaction);
    let protectedSip;
    if (protectedScopes.has(replacementScope)) {
        protectedSip = JSON.parse(await script('Read-InstalledCallbackStationProtectedSip.ps1',
            ['-VoicePodUID', pod.metadata.uid, '-RolloutScope', scope], 12000));
        check(protectedSip.voicePod === pod.metadata.uid && protectedSip.core === core.trim() && protectedSip.rollout === scope &&
            validID(protectedSip.configUID) && /^[a-f0-9]{64}$/.test(protectedSip.sha256), 'The exact native SIP profiles are unavailable.');
    }
    const [routeVersion, voiceUID, platformVersion] = await Promise.all([
        kubectl(['get', 'configmap', 'voice-route-config', '-o', 'jsonpath={.metadata.resourceVersion}']),
        kubectl(['get', 'pod', pod.metadata.name, '-o', 'jsonpath={.metadata.uid}']),
        kubectl(['get', 'deployment', 'platform-tenant', '-o', 'jsonpath={.metadata.resourceVersion}']),
    ]);
    check(routeVersion.trim() === route.metadata.resourceVersion && voiceUID.trim() === pod.metadata.uid &&
        platformVersion.trim() === platform.metadata.resourceVersion);
    const result = { pod, scope, tenant, queue, binding, replacementScope, launcherName, sources: sources.data, protectedSip,
        endpoint: service.spec.clusterIP + ':9443', pin, serverSHA256: launcher.data['server-leaf.sha256'] };
    return Object.defineProperty(result, 'login', { value: login });
}

function forward(resource, mapping) {
    const child = spawn(kube, [...flags, 'port-forward', '--address', '127.0.0.1', resource, mapping], { windowsHide: true });
    let listening = false;
    let problem;
    const alive = () => listening && !problem && !child.killed && child.exitCode === null && child.signalCode === null;
    const ready = new Promise((finish, reject) => {
        const timer = setTimeout(() => child.kill(), 5000);
        child.stdout.on('data', chunk => {
            if (chunk.toString().includes('Forwarding from 127.0.0.1:' + mapping.replace(':', ' -> '))) {
                clearTimeout(timer);
                listening = true;
                finish();
            }
        });
        child.stderr.on('data', chunk => {
            if (/error forwarding port|lost connection to pod/i.test(chunk.toString())) problem ??= 'transport-failed';
        });
        child.on('error', error => { problem ??= 'child-failed'; reject(error); });
        child.on('close', () => {
            problem ??= 'child-closed';
            clearTimeout(timer);
            reject(new Error('A scoped local forward closed.'));
        });
    });
    ready.catch(() => {});
    return { ready, alive, diagnostic: () => problem ?? (alive() ? 'listening' : 'unavailable'), close: () => child.kill() };
}

const ca = new Agent({ ca: readFileSync(resolve(root, 'bin/projectpoutine-v2/platform-ca.pem')), maxSockets: 4 });
function api(path, value, cookie, method = 'POST') {
    const data = value === undefined ? '' : JSON.stringify(value);
    const headers = { Origin: origin, 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(data) };
    if (cookie) headers.Cookie = cookie;
    return new Promise((finish, reject) => {
        const handle = request(origin + path, { agent: ca, method, headers }, response => {
            let text = '';
            response.on('data', chunk => {
                text += chunk;
                if (text.length > 8000) handle.destroy();
            });
            response.on('end', () => {
                try {
                    finish({ status: response.statusCode, body: text ? JSON.parse(text) : null,
                        cookie: response.headers['set-cookie']?.[0]?.split(';')[0] });
                } catch (error) { reject(error); }
            });
        });
        handle.setTimeout(3500, () => handle.destroy());
        handle.on('error', reject);
        handle.end(data);
    });
}

async function reconcileExpiredReservation(login, tenant) {
    const session = await api('/api/login', { tenant: login.tenantSlug, email: login.agentEmail, password: login.agentPassword });
    check(session.status === 200 && session.body.tenantId === tenant && session.body.tenantSlug === login.tenantSlug &&
        session.body.email === login.agentEmail && session.body.role === 'agent' &&
        session.cookie?.startsWith('__Host-poutinev2=' + tenant + '.'));
    try {
        const state = await api('/api/agent/voice/callback/reservation', undefined, session.cookie, 'GET');
        check(state.status === 200 && state.body?.reservation === null, 'The installed reservation still requires settlement.');
    } finally {
        await api('/api/logout', {}, session.cookie).catch(() => {});
    }
}

async function startPickupAudit(path) {
    const child = spawn(process.execPath, [resolve(local, 'Read-CallbackStationPhysicalPickup.cjs'), path], { cwd: root, windowsHide: true });
    const lines = new BoundedLines(child.stdout, 4096, 2, 'installed Pickup audit');
    child.stderr.resume();
    child.stdin.on('error', () => lines.fail());
    child.once('error', () => lines.fail());
    const closed = new Promise(finish => child.once('close', finish));
    const stop = () => child.kill();
    try {
        check(await lines.next(16000) === '{"phase":"ready"}');
    } catch (failure) {
        stop();
        throw failure;
    }
    return {
        stop,
        async read(wire, cutoff) {
            child.stdin.end(wire + '\n');
            const result = await lines.next(cutoff - Date.now());
            check(await closed === 0 && !lines.error && Date.now() < cutoff);
            return result;
        },
    };
}

async function prepareWorkerPublication(path, cutoff, includeBrowserDigest, includeExecutorDigest) {
    const digestFlag = includeBrowserDigest ? ['-IncludeBrowserDigest'] : [];
    if (includeExecutorDigest) digestFlag.push('-IncludeExecutorDigest');
    const child = spawn(powershell, ['-NoProfile', '-NonInteractive', '-File',
        resolve(local, 'Publish-CallbackStationWorkerInputs.ps1'), '-PlanPath', path, '-Json', '-WaitForArm', ...digestFlag],
    { cwd: root, windowsHide: true });
    const lines = new BoundedLines(child.stdout, 2048, 2, 'prepared worker publication');
    const stop = () => child.kill();
    const timer = setTimeout(stop, Math.max(0, cutoff - Date.now()));
    child.stderr.resume();
    child.stdin.on('error', () => lines.fail());
    child.once('error', () => lines.fail());
    const closed = new Promise(finish => child.once('close', status => {
        clearTimeout(timer);
        finish(status);
    }));
    try {
        check(await lines.next(cutoff - Date.now()) === '{"phase":"ready"}', 'The original Worker publication could not be prepared.');
    } catch (failure) {
        stop();
        throw failure;
    }
    let released = false;
    return {
        stop,
        async publish() {
            check(!released && Date.now() < cutoff, 'The signed Worker publication window elapsed.');
            released = true;
            child.stdin.end('publish-after-arm\n');
            const message = 'The signed Worker publication was not confirmed.';
            const reply = canonicalJSON(await lines.next(cutoff - Date.now()), 2048, message);
            check(reply && Object.keys(reply).length === 6 + Number(includeBrowserDigest) + Number(includeExecutorDigest) &&
                ['attempt', 'nonce', 'browserRequest'].every(field => validID(reply[field])) &&
                typeof reply.deadline === 'string' && Number.isSafeInteger(reply.browserRevision) && reply.browserRevision > 0 &&
                Number.isSafeInteger(reply.epoch) && reply.epoch > 0 &&
                (!includeBrowserDigest || (typeof reply.browserDigest === 'string' && /^[a-f0-9]{64}$/.test(reply.browserDigest))) &&
                (!includeExecutorDigest || (typeof reply.executorDigest === 'string' && /^[a-f0-9]{64}$/.test(reply.executorDigest))) &&
                await closed === 0 && !lines.error && Date.now() < cutoff, message);
            return reply;
        },
    };
}

async function finishNative({ state, current, target, worker, custodyPlan, pickupWriter, audit, completeWriter, wrapWriter,
    browser, enqueue, onCompleted, pickupPreparation, onTiming, keepPickupLaneFree = false }) {
    const { actors, start, readyUntil, transfer } = state;
    const setupLimit = Date.parse(readyUntil);
    const original = Date.parse(worker.deadline);
    const terminalLimit = original + 20000;
    stage = 'original native Bridge and reciprocal Pickup';
    const projector = actors.get('pickupProject');
    let connected;
    let connectedWaiting;
    let projectorWaiting;
    if (keepPickupLaneFree) {
        connected = start('connected', original);
        connectedWaiting = marker(connected, /^STATION_PHYSICAL_CONNECTED_WAITING$/, setupLimit)
            .then(() => onTiming?.('connected-waiting'));
        projectorWaiting = marker(projector, /^STATION_PICKUP_PROJECT_WAITING$/, setupLimit)
            .then(() => onTiming?.('pickup-projector-waiting'));
        connectedWaiting.catch(() => {});
        projectorWaiting.catch(() => {});
    }
    const nativeBundle = await actors.get('pickupNative').lines.next(setupLimit - Date.now());
    await actors.get('pickupNative').closed;
    const readGrant = () => {
        const file = '/station-physical-bridge-grant-audit/input/grant.json';
        return kubectl(['exec', current.pod.metadata.name, '-c', 'station-physical-bridge', '--', '/bin/sh',
            '-ec', 'test -f "$1" && test ! -L "$1" && test "$(stat -c %u:%g:%a:%h "$1")" = 65541:65532:440:1 && cat "$1"', 'sh', file], 1800);
    };
    let grantRead;
    await pickupPreparation;
    const native = await pickupWriter.publishNative({ nativeBundle, custodyPlan, readyUntil });
    onTiming?.('pickup-native-inputs-published');
    const match = kind => new RegExp(`^STATION_PHYSICAL_PICKUP_MEDIA_ACK ${worker.attempt} ${kind} [a-f0-9]{64}$`);
    await Promise.all([
        marker(actors.get('browser'), match('station_media'), native.cutoff).then(() => onTiming?.('pickup-station-media-ack')),
        marker(actors.get('recipientReader'), match('recipient_media'), native.cutoff).then(() => onTiming?.('pickup-recipient-media-ack')),
        projectorWaiting,
    ]);
    if (native.cutoff <= Date.now()) {
        if (keepPickupLaneFree) onTiming?.('pickup-projector-host-cutoff');
        check(false);
    }
    projector.input.end(String(native.cutoff) + '\n');
    onTiming?.('pickup-projector-released');
    let pickupOutcome;
    let pickup;
    try {
        if (keepPickupLaneFree) {
            check(await projector.lines.next(native.cutoff - Date.now()) === 'STATION_PICKUP_PROJECT_RELEASE_ACCEPTED');
            onTiming?.('pickup-projector-cutoff-accepted');
        }
        pickupOutcome = await projector.lines.next(native.cutoff - Date.now());
        if (keepPickupLaneFree) {
            check(pickupOutcome === 'stored');
            onTiming?.('pickup-committed-response');
            grantRead = readGrant();
            grantRead.catch(() => {});
            [pickup] = await Promise.all([audit.read(native.anchorRequest, setupLimit), projector.closed, connectedWaiting]);
            onTiming?.('pickup-projected');
        } else {
            await projector.closed;
            check(pickupOutcome === 'stored');
            onTiming?.('pickup-projected');
            pickup = await audit.read(native.anchorRequest, setupLimit);
        }
    } catch (failure) {
        if (keepPickupLaneFree) {
            const diagnostic = projector.readDiagnostic?.();
            if (diagnostic) onTiming?.('pickup-projector-' + diagnostic.code);
        }
        throw failure;
    }
    connected ??= start('connected', original);
    await pickupWriter.publishConnected({ pickup, pickupOutcome, transfer });
    onTiming?.('pickup-connected-plan-published');
    const grant = await (grantRead ?? readGrant());
    await completeWriter({ custodyPlan, grant, nativeBundle, pickup });
    const terminal = start('terminal', terminalLimit + 12000);
    const connectedConfirmed = marker(connected,
        new RegExp(`^STATION_PHYSICAL_CONNECTED_CONFIRMED ${worker.attempt} [a-f0-9-]{36} stored$`), original)
        .then(() => onTiming?.('pickup-connected-confirmed'));
    const end = keepPickupLaneFree ? await connectedConfirmed.then(() => start('end', original + 24000)) : actors.get('end');
    await Promise.all([
        connectedConfirmed,
        marker(actors.get('custodyWriter'), new RegExp(`^STATION_PHYSICAL_TERMINAL_V6_ANCHORED ${worker.attempt} [a-f0-9]{64}$`), original),
        marker(end, new RegExp(`^STATION_PHYSICAL_END_DISPATCH_FIRST_SCAN_COMPLETE ${target.scope.tenant} ${target.scope.runtime}$`), original),
    ]);
    await sleep(Math.max(0, setupLimit - Date.now() + 15));
    const media = await browser.verifyMedia();
    onTiming?.('reciprocal-media-verified');
    stage = 'original keyboard End and paired terminal receipts';
    const ended = await browser.end();
    const nextWork = keepPickupLaneFree ? enqueue() : enqueue;
    nextWork?.catch?.(() => {});
    await marker(end, new RegExp(`^STATION_PHYSICAL_END_CLAIM_SPENT ${worker.attempt} ${ended.requestId}$`), terminalLimit);
    const ack = await marker(terminal, new RegExp(`^STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_ACK ${worker.attempt} stored ([a-f0-9]{64})$`),
        terminalLimit + 12000);
    await terminal.closed;
    const wrap = await wrapWriter({ custodyPlan, pickup, terminalAck: ack[0] });
    const wrapActor = start('wrap', wrap.deadline);
    check(await wrapActor.lines.next(wrap.deadline - Date.now()) === 'stored');
    await wrapActor.closed;
    stage = 'signed-in Complete, exact replay and ordinary Next';
    const result = await browser.completeAndNext({ expectedNextInteractionId: keepPickupLaneFree ? await nextWork : nextWork,
        onStored: receipt => onCompleted?.(receipt.requestId, ack[1]) });
    return { result, ended, media, terminalDigest: ack[1] };
}

async function runInstalled(interaction, replacementScope) {
    const current = await installedTarget(interaction, replacementScope);
    const { login, pin, scope, pod, tenant, queue, binding } = current;
    const agentEmail = Buffer.from(login.agentEmail).toString('base64');
    const agentId = (await sql(`SELECT id FROM v2_identity.users
       WHERE tenant_id='${tenant}' AND active AND role='agent'
       AND email=convert_from(decode('${agentEmail}','base64'),'UTF8');`)).trim();
    check(validID(agentId));
    const web = forward('service/platform-tenant', '28443:8443');
    const media = forward('pod/' + pod.metadata.name, '28572:28572');
    const path = resolve(root, '.cache', 'installed-callback332-' + interaction + '.json');
    let browser;
    let admin;
    let registration;
    let audit;
    let workerWriter;
    let earlyBrowser;
    let preparedBrowser;
    let preparedPickup;
    let setup;
    let end;
    let completionSeal;
    let originalDeadline;
    let staged = false;
    let closing = false;
    const began = performance.now();
    const timeline = [];
    const mark = name => timeline.push(name + '=' + Math.round(performance.now() - began));
    const keepPickupLaneFree = (replacementScope === '332dec13fe' && replacementScope === diagnosticImages.eighteenthReplacement) ||
        (replacementScope === '332dec13ff' && replacementScope === diagnosticImages.nineteenthReplacement);
    const pickupAfterReady = keepPickupLaneFree || (replacementScope === '332dec13fd' && replacementScope === diagnosticImages.seventeenthReplacement);
    const fastPickup = pickupAfterReady || (replacementScope === '332dec13fc' && replacementScope === diagnosticImages.sixteenthReplacement);
    const fastClaim = fastPickup || (replacementScope === '332dec13fb' && replacementScope === diagnosticImages.fifteenthReplacement);
    const fastTransfer = fastClaim || (replacementScope === '332dec13f9' && replacementScope === diagnosticImages.thirteenthReplacement) ||
        (replacementScope === '332dec13fa' && replacementScope === diagnosticImages.fourteenthReplacement);
    const observeICE = (replacementScope === '332dec13f7' && replacementScope === diagnosticImages.eleventhReplacement) ||
        (replacementScope === '332dec13f8' && replacementScope === diagnosticImages.twelfthReplacement) || fastTransfer;
    const parkGate = (replacementScope === '332dec13f6' && replacementScope === diagnosticImages.tenthReplacement) || observeICE;
    const warmBrowser = replacementScope === diagnosticImages.preparedReplacement || parkGate;
    try {
        const preparations = [web.ready, media.ready];
        if (warmBrowser) {
            const target = { scope: { voicePod: pod.metadata.uid, tenant, switchCore: current.protectedSip.core },
                kubectl: kube, kubeconfig: flags[1], context: flags[3], namespace: flags[5] };
            preparations.push(prepareInstalledBrowser({ target, pod, cutoff: Date.now() + 74000 }).then(prepared => {
                if (closing) prepared.stop();
                else preparedBrowser = prepared;
            }));
        }
        await Promise.all(preparations);
        stage = 'signed-in Chrome and original paused keyboard Reserve';
        [browser, admin] = await Promise.all([
            openInstalledPhysicalBrowser({ certPin: pin, tenantSlug: login.tenantSlug, agentId, interactionId: interaction,
                email: login.agentEmail, password: login.agentPassword, tenantId: tenant, queueId: queue, replacementScope, observeICE }),
            api('/api/login', { tenant: login.tenantSlug, email: login.adminEmail, password: login.adminPassword }),
        ]);
        check(admin.status === 200 && admin.body.tenantId === tenant && admin.body.tenantSlug === login.tenantSlug &&
            admin.body.email === login.adminEmail && admin.body.role === 'admin' &&
            admin.cookie?.startsWith('__Host-poutinev2=' + tenant + '.'));
        const reserved = await browser.pauseReserve();
        originalDeadline = Date.parse(reserved.offerDeadline);
        mark('offer');
        await script('New-CallbackStationOfferPlan.ps1', ['-InteractionId', interaction, '-SessionFingerprint', reserved.sessionFingerprint,
            '-ReserveRequestId', reserved.requestId, '-OfferRevision', String(reserved.revision), '-PlanPath', path]);
        const preparedWorker = prepareWorkerPublication(path, originalDeadline, warmBrowser, fastClaim).then(writer => {
            if (closing) writer.stop();
            else workerWriter = writer;
            return writer;
        });
        preparedWorker.catch(() => {});
        if (warmBrowser) preparedBrowser.assertAlive(originalDeadline);
        if (observeICE) check(media.alive(), 'The original local Browser media forward closed before signed Stage.');
        staged = true;
        check((await operator(path, 'Stage')).trim() === 'Station operator plan staged.');
        mark('signed-stage');
        stage = 'exact original reservation and launcher promotion';
        const targetReady = operator(path, 'RegistrationPreflight').then(readPreflight);
        const registrationReady = startRegistration(targetReady, current.sources, path).then(value => {
            if (closing) value.stop();
            else registration = value;
            return value;
        });
        const auditReady = startPickupAudit(path).then(value => {
            if (closing) value.stop();
            else audit = value;
            return value;
        });
        const readers = Promise.all([
            registrationReady,
            auditReady,
            targetReady.then(target => prepareCompletionPublisher({ plan: target.scope, rolloutScope: scope })),
            targetReady.then(target => prepareWrapPublisher({ plan: target.scope, rolloutScope: scope, endpoint: current.endpoint,
                serverSHA256: current.serverSHA256, terminalWrapLeaf: target.pins.terminalWrapLeaf })),
            Promise.all([targetReady, registrationReady]).then(([target, { prepared }]) =>
                preparePickupPublisher({ target, rolloutScope: scope, replacementScope, sources: current.sources, prepared })),
            prepareRecipientPublisher(pod.metadata.uid),
            preflightMiddlePublisher(pod.metadata.uid, scope, fastTransfer, fastClaim),
            preparedWorker,
        ]);
        readers.catch(() => {});
        const held = await browser.releaseReserve();
        check((await operator(path, 'Enroll')).trim() === 'STATION_CALLBACK_ENROLLMENT promoted');
        mark('promotion');
        const target = await targetReady;
        check(target.scope.interaction === interaction && target.scope.agent === agentId && target.scope.voicePod === pod.metadata.uid &&
            target.scope.tenant === tenant && target.scope.queue === queue && target.scope.binding === binding &&
            (!current.protectedSip || current.protectedSip.core === target.scope.switchCore));
        stage = 'original keyboard Connect and read-only publisher qualification';
        const browserBound = browser.connectAfterPromotion().then(async bound => {
            mark('browser-ack');
            if (observeICE) await browser.prepareIceOwner();
            return bound;
        });
        const [bound, [registrar, pickupAudit, completeWriter, wrapWriter, pickupWriter, recipientWriter, middleWriter, prepared]] =
            await Promise.all([browserBound, readers]);
        if (fastPickup) preparedPickup = pickupWriter;
        check(recipientWriter.pod === pod.metadata.name && middleWriter.pod === pod.metadata.name && Date.now() < originalDeadline,
            'The original Voice publisher preflight or cutoff changed before native Arm.');
        mark('publishers-prepared');
        stage = 'original bound Browser intent and isolated worker authorization';
        if (warmBrowser) preparedBrowser.assertAlive(originalDeadline);
        if (observeICE) check(media.alive(), 'The original local Browser media forward closed before signed Arm.');
        check((await operator(path, 'Arm', ['-OpenWorkers'])).trim() === 'Station operator plan armed.');
        mark('armed');
        const [worker, { recipient, middle, pickupPreparation, preparePickup }] = await Promise.all([
            prepared.publish().then(worker => {
                check(!closing && worker.attempt === held.attemptId && worker.browserRequest === bound.requestId &&
                    worker.browserRevision === bound.revision && worker.deadline === held.deadline);
                earlyBrowser = warmBrowser
                    ? preparedBrowser.release({ target, worker, onTiming: fastPickup ? mark : undefined })
                    : startInstalledBrowser({ target, pod, worker });
                mark('browser-start');
                return worker;
            }),
            registrar.registerRecipient().then(async recipient => {
                const initial = { plan: target.scope, rolloutScope: scope, prior: registrar.prepared.recipientFrame,
                    registration: recipient, readinessProof: registrar.prepared.readinessProof, nativePublicKey: target.nativePublicKey };
                const recipientPublished = recipientWriter.publish(initial);
                const custody = { custodyPlan: recipient.custodyPlan };
                const dispatch = pickupWriter.publishDispatch(custody);
                const preparePickup = () => pickupWriter.prepareMediaPublication(custody);
                const pickupPreparation = fastPickup && !pickupAfterReady ? dispatch.then(preparePickup) : undefined;
                pickupPreparation?.catch(() => {});
                const [, , middle] = await Promise.all([
                    recipientPublished,
                    dispatch,
                    middleWriter.bind({ ...initial, bridgeRequest: registrar.prepared.delivery.bridgeRequest }),
                ]);
                mark('recipient-published');
                return { recipient, middle, pickupPreparation, preparePickup };
            }),
        ]);
        if (!keepPickupLaneFree) {
            end = launchInstalledActor(target, pod, 'end', Date.parse(worker.deadline) + 24000);
            end.lines = new BoundedLines(end.output, 4096, 24, 'native End dispatcher');
        }
        stage = 'original Browser Ready, native claim, Park and transfer';
        let pickupReady = pickupPreparation;
        setup = await startInstalledSetup({ target, pod, worker, middle, registration: registrar, earlyBrowser, parkGate, fastTransfer, fastClaim,
            onTiming: fastClaim ? mark : undefined,
            onVerifiedReady: pickupAfterReady ? () => {
                check(!pickupReady && !closing);
                pickupReady = sleep(0, undefined, { ref: false }).then(preparePickup);
                pickupReady.catch(() => {});
            } : undefined,
            onActors: active => { setup = active; } });
        mark('setup');
        if (end) setup.actors.set('end', end);
        const requestFollowOn = () => api('/api/admin/interactions', { queueId: queue, subject: 'Milestone 3.32 acceptance follow-on',
            externalId: 'callback332-next-' + randomUUID() }, admin.cookie).then(reply => {
            check(reply.status === 201 && uuid.test(reply.body?.id));
            return reply.body.id;
        });
        const enqueue = keepPickupLaneFree ? requestFollowOn : requestFollowOn();
        if (!keepPickupLaneFree) enqueue.catch(() => {});
        const result = await finishNative({ state: setup, current, target, worker, custodyPlan: recipient.custodyPlan,
            pickupWriter, audit: pickupAudit, completeWriter, wrapWriter, browser, enqueue, pickupPreparation: pickupReady,
            onTiming: fastPickup ? mark : undefined, keepPickupLaneFree,
            onCompleted: (request, digest) => {
                completionSeal = ['-PhysicalCompletionRequestId', request, '-PhysicalTerminalDigest', digest];
            } });
        stage = 'original-cutoff physical receipt readback and credential reseal';
        await sleep(Math.max(0, Date.parse(worker.deadline) - Date.now() + 150));
        check(completionSeal);
        const sealed = await operator(path, 'Reseal', completionSeal, 15000);
        check(/^Station worker credentials (?:resealed|replayed)\.$/.test(sealed.trim()));
        unlinkSync(path);
        return { interaction, attempt: worker.attempt, completeRevision: result.result.completedRevision,
            nextInteraction: result.result.next.interactionId, outboundPackets: result.media.outboundPackets, inboundPackets: result.media.inboundPackets,
            ...(parkGate ? { completionRequestId: result.result.requestId } : {}) };
    } catch (failure) {
        const failedAt = stage;
        process.stderr.write('Installed acceptance checkpoints in elapsed ms ' + timeline.join(' ') + '\n');
        const setupDiagnostic = readInstalledStationSetupDiagnostic(failure);
        if (setupDiagnostic) process.stderr.write('Installed Station setup ' + JSON.stringify(setupDiagnostic) + '\n');
        if (observeICE) {
            const chrome = browser ? await Promise.race([browser.readIceDiagnostic().catch(() => undefined),
                sleep(350, undefined, { ref: false })]) : undefined;
            process.stderr.write('Installed Browser ICE ' + JSON.stringify({ forward: media.diagnostic(), chrome }) + '\n');
        }
        closing = true;
        if (!setup) {
            earlyBrowser?.stop();
            preparedBrowser?.stop();
        }
        preparedPickup?.stop();
        workerWriter?.stop();
        registration?.stop();
        audit?.stop();
        await browser?.close().catch(() => {});
        if (staged && Number.isFinite(originalDeadline)) {
            const span = setup?.actors.has('custodyWriter') ? 20150 : 250;
            await sleep(Math.max(0, originalDeadline - Date.now() + span));
            stage = 'exact expired attempt recovery';
            let recovered = false;
            for (let index = 0; index < 3 && !recovered; index++) {
                try {
                    if (!completionSeal) await reconcileExpiredReservation(login, tenant);
                    const reply = await operator(path, completionSeal ? 'Reseal' : 'Recover', completionSeal ?? [], 12000);
                    recovered = /^Station worker credentials (?:resealed|replayed)\.$/.test(reply.trim());
                } catch {
                    if (index < 2) await sleep(1500);
                }
            }
            stage = failedAt;
            if (!recovered) throw new Error('The original attempt failed and settlement did not permit credential reseal. Its signed inputs and evidence are retained.', { cause: failure });
            throw new Error(failure.message + ' Original authority was recovered after the cutoff.', { cause: failure });
        }
        stage = failedAt;
        throw failure;
    } finally {
        setup?.abort();
        earlyBrowser?.stop();
        preparedBrowser?.stop();
        preparedPickup?.stop();
        workerWriter?.stop();
        end?.stop();
        audit?.stop();
        registration?.stop();
        await browser?.close().catch(() => {});
        if (admin?.cookie) await api('/api/logout', {}, admin.cookie).catch(() => {});
        web.close();
        media.close();
        ca.destroy();
    }
}

if (require.main === module) {
    const [interaction, mode, replacementScope, ...extra] = process.argv.slice(2);
    const task = Promise.resolve().then(() => {
        check(['--preflight', '--run'].includes(mode) && extra.length === 0 &&
            (replacementScope === undefined || validScope(replacementScope)));
        return mode === '--run' ? runInstalled(interaction, replacementScope) : installedTarget(interaction, replacementScope).then(current => ({
            interaction, voicePod: current.pod.metadata.uid, rollout: current.scope,
            ...(current.protectedSip && { core: current.protectedSip.core, configSHA256: current.protectedSip.sha256 }),
            ...(current.replacementScope === undefined ? {} : { replacementScope: current.replacementScope,
                tenant: current.tenant, queue: current.queue }), ready: true,
        }));
    });
    task.then(result => process.stdout.write(JSON.stringify(result) + '\n')).catch(failure => {
        process.stderr.write('Installed acceptance stopped during ' + stage + ': ' + failure.message.split('\n')[0] + '\n');
        process.exitCode = 1;
    });
}

module.exports = { installedTarget, runInstalled, finishNative };
