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
    startInstalledSetup, startInstalledPlatformPreflight, startInstalledNoAnswer } = require('../../local/CallbackStationInstalledSetup.cjs');
const { launchInstalledActor } = require('../../local/CallbackStationInstalledActors.cjs');
const diagnosticImages = require('../../local/CallbackStationDiagnosticImages.json');
const { startRegistration } = require('../../local/CallbackStationInstalledRegistration.cjs');
const { prepareRecipientPublisher } = require('../../local/Publish-CallbackStationRecipientInputs.cjs');
const { checkedMiddlePod, preflightMiddlePublisher } = require('../../local/Publish-CallbackStationMiddleInputs.cjs');
const { preparePickupPublisher } = require('../../local/Publish-CallbackStationPickupInputs.cjs');
const { prepareCompletionPublisher, prepareWrapPublisher } = require('../../local/Publish-CallbackStationCompletionInputs.cjs');
const { openInstalledPhysicalBrowser } = require('./installed-physical-browser-qa.cjs');
const { waitForInstalledCallLaterResume } = require('./installed-call-later-resume.cjs');
const { readInstalledPlatformRetry, waitForInstalledPlatformRetryResume } = require('./installed-platform-retry-proof.cjs');
const { readInstalledPhysicalWrapProof } = require('./installed-physical-wrap-proof.cjs');
const { probeCandidateDeferralWorker } = require('../../local/Callback333NoAnswerActors.cjs');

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
const manualProfiles = new Map([diagnosticImages.manual333, diagnosticImages.manual333Retry, diagnosticImages.manual333Next]
    .map(profile => [profile.scope, profile]));
const faultProfile = diagnosticImages.platformPreflight333;
const faultScope = '333dec1604';
const faultProfiles = new Map([[faultScope, faultProfile], ['333dec1605', diagnosticImages.platformPreflight333Retry]]);
const coldScope = '333dec1606';
const noAnswerScope = '333dec1611';
const noAnswerProfile = diagnosticImages.installedNoAnswer333Eleventh;
const noAnswerTrialSeal = /^11 no-answer trial legacy credentials (sealed|replayed|never-armed|never-staged)\.$/;
const unreservedFaultOffer = '19e1feed-47bd-474e-ac9f-d0abb0363f1a';
const deferralImage = 'docker.io/projectpoutine-v2/callback-deferral@sha256:0a10a829ca973df37782b8a7edd9afbde89a4df19ba28e065b4d400a5c3e99f4';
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
    ...Array.from(manualProfiles.values(), profile => [profile.scope, [profile.tenant, profile.queue]]),
    ...Array.from(faultProfiles, ([scope, profile]) => [scope, profile ? [profile.tenant, profile.queue] : undefined])
        .filter(([, profile]) => profile),
].filter(([scope]) => scope !== undefined));
const protectedScopes = new Set([diagnosticImages.protectedReplacement, diagnosticImages.preparedReplacement,
    diagnosticImages.tenthReplacement, diagnosticImages.eleventhReplacement, diagnosticImages.twelfthReplacement,
    diagnosticImages.thirteenthReplacement, diagnosticImages.fourteenthReplacement, diagnosticImages.fifteenthReplacement,
    diagnosticImages.sixteenthReplacement, diagnosticImages.seventeenthReplacement, diagnosticImages.eighteenthReplacement,
    diagnosticImages.nineteenthReplacement, ...manualProfiles.keys(), ...faultProfiles.keys()]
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

async function waitForNoAnswerTrialCutoffs(originalDeadline, captureUntil, now = Date.now, wait = sleep) {
    const capture = captureUntil ?? originalDeadline + 30000;
    const instant = now();
    check([originalDeadline, capture, instant].every(Number.isSafeInteger) && originalDeadline > 0 &&
        capture >= originalDeadline && capture - originalDeadline <= 30000 && capture - instant <= 60000,
    'The original 06 claim and capture cutoffs are unavailable for safe recovery.');
    if (instant <= capture) await wait(capture - instant + 250);
    check(now() > capture, 'The original 06 capture window has not elapsed.');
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
    '-U', 'v2_bootstrap', '-d', 'poutine_v2'], 3300, 'BEGIN READ ONLY; SET LOCAL jit=off; SET LOCAL join_collapse_limit=1; SET LOCAL from_collapse_limit=1;\n' + query + '\nROLLBACK;\n');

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

async function installedTarget(interaction, replacementScope, recoverOffer = false) {
    check(validID(interaction) && (replacementScope === undefined || validScope(replacementScope)));
    const manual = manualProfiles.get(replacementScope);
    const platformPreflight = faultProfiles.has(replacementScope);
    check(!recoverOffer || (replacementScope === faultScope && interaction === unreservedFaultOffer));
    const noAnswer = replacementScope === noAnswerScope;
    const profile = noAnswer ? noAnswerProfile : platformPreflight ? faultProfiles.get(replacementScope) : manual;
    if (manual || platformPreflight || noAnswer) check((noAnswer ? profile?.replacementScope : profile?.scope) === replacementScope &&
        validID(profile.binding) && validScope(profile.rollout),
        'The 3.33 acceptance scope has not been commissioned.');
    if (noAnswer) check(profile.candidateScope === noAnswerScope && validID(profile.podUID) && validID(profile.replicaSetUID) &&
        validID(profile.acceptanceVoiceCore) && validID(profile.acceptancePlatformPod) && profile.voice === profile.image &&
        validID(profile.launcherUID) && validID(profile.launcherTrustUID) && validID(profile.launcherCredentialUID),
    'The exact installed no-answer Voice and receiver are not commissioned.');
    const diagnostic = diagnosticScopes.has(replacementScope);
    const voiceImage = profile ? profile.voice : diagnostic ? diagnosticImages.voice : baselineVoiceImage;
    const correctedPlatform = ['332dec13fa', '332dec13fb'].includes(replacementScope);
    const ownerLeasePlatform = replacementScope === '332dec13fc';
    const answerReadPlatform = replacementScope === '332dec13fd';
    const pickupPlannerPlatform = replacementScope === '332dec13fe';
    const custodyRetryPlatform = replacementScope === '332dec13ff';
    const platformImage = noAnswer ? profile.acceptancePlatformImage : profile ? profile.platform : custodyRetryPlatform ? diagnosticImages.nineteenthPlatform :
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
    const deployedWorkers = noAnswer ? [...workerNames, 'station-no-answer-station', 'station-no-answer-recipient', 'station-no-answer-apply'] : workerNames;
    const deployedInitializers = noAnswer ? [...initNames, 'station-no-answer-worker-init'] : initNames;
    check(endpoint === 'https://127.0.0.1:26472' && pg === (noAnswer ? noAnswerProfile.postgresPod : profile ? '36740ce8-b923-4849-82e0-903180fd8c94' : 'e2a52b82-dee8-4499-8cd1-2c998b459b7d') &&
        deployment.metadata.uid === '4a0a8333-d8c8-4ca5-8475-36fb6679e559' &&
        deployment.status.observedGeneration === deployment.metadata.generation && deployment.status.readyReplicas === 1 &&
        pods.items.length === 1 && validID(pod.metadata.uid) && validScope(scope) &&
        (replacementScope === undefined ? scope === 'db7cb79948' : scope !== 'db7cb79948' && scope !== replacementScope) &&
        scope === voiceTemplate.metadata.annotations?.[rolloutAnnotation] &&
        !pod.metadata.deletionTimestamp && pod.spec.nodeName === 'k3d-projectpoutine-v2-dev-server-0' &&
        namesAre(pod.spec.containers, deployedWorkers) && namesAre(voiceTemplate.spec.containers, deployedWorkers) &&
        namesAre(pod.spec.initContainers, deployedInitializers) && namesAre(pod.status.initContainerStatuses, deployedInitializers) &&
        (!(diagnostic || noAnswer) || (namesAre(voiceTemplate.spec.initContainers, deployedInitializers) &&
            [...voiceTemplate.spec.containers, ...voiceTemplate.spec.initContainers]
                .every(container => container.image === voiceImage && container.imagePullPolicy === 'Never'))) &&
        pod.spec.initContainers.every(container => container.image === voiceImage && container.imagePullPolicy === 'Never') &&
        pod.status.initContainerStatuses.every(status => status.imageID === voiceImage && status.state?.terminated?.exitCode === 0) &&
        pod.status.containerStatuses.length === deployedWorkers.length &&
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
    if (profile) {
        if (manual) check(checkedMiddlePod(pods, pod.metadata.uid, scope) === pod.metadata.name);
        if (profile.runtime) {
            check(pod.metadata.uid === (noAnswer ? profile.podUID : profile.acceptanceVoicePod) && platformPod.metadata.uid === profile.acceptancePlatformPod &&
                literal(platformPod.spec.containers[0], 'V2_CALLBACK_BROWSER_ACTIVATION_RUNTIME') === profile.runtime,
            'The 3.33 retry is outside its exact commissioned live workload generation.');
        }
        for (const owner of [platformTemplate, platformPod]) {
            const container = owner.spec.containers[0];
            if (noAnswer) {
                check(literal(container, 'V2_CALLBACK_NO_ANSWER_RECEIPT_PROFILE') === 'installed-local' &&
                    literal(container, 'V2_CALLBACK_NO_ANSWER_APPLY_ENABLED') === 'true' &&
                    !container.env.some(entry => /^V2_CALLBACK_(PLATFORM_PREFLIGHT|CALL_LATER)/.test(entry.name)),
                'The installed Platform has not opened the exact isolated no-answer receiver.');
                continue;
            }
            const enabled = platformPreflight ? 'V2_CALLBACK_PLATFORM_PREFLIGHT_ENABLED' : 'V2_CALLBACK_CALL_LATER_ENABLED';
            check(literal(container, enabled) === 'true' && !container.env.some(entry => entry.name !== enabled &&
                /^V2_CALLBACK_(NO_ANSWER|PLATFORM_PREFLIGHT|CALL_LATER)/.test(entry.name)),
            'The installed Platform has not opened this isolated 3.33 acceptance profile.');
        }
        const { items } = await json('get', 'pods', '-l', 'app.kubernetes.io/name=callback-deferral,projectpoutine.version=v2');
        check(items.length === 1, 'The exact deferral worker is unavailable.');
        await probeCandidateDeferralWorker({ kubeconfig: flags[1], context: flags[3], namespace: flags[5], kubectl: kube },
            items[0], { image: deferralImage, podUID: items[0].metadata.uid }, AbortSignal.timeout(4500));
    }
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
    if (profile) check(binding === profile.binding && scope === profile.rollout);
    if (noAnswer) check(tenant === profile.tenant && queue === profile.queue && core.trim() === profile.acceptanceVoiceCore &&
        credentials.metadata.uid === profile.loginSecretUID && launcherPod.metadata.uid === profile.launcherUID &&
        launcher.metadata.uid === profile.launcherTrustUID && launcherCredential.split('|')[0] === profile.launcherCredentialUID &&
        pod.metadata.ownerReferences?.some(owner => owner.controller && owner.uid === profile.replicaSetUID),
    'The original no-answer workload, login or native core changed.');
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
    const acceptedTuple = profile ? `concat_ws('|',i.id,q.source_task,to_char(i.enqueued_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'))` : 'i.id';
    const admission = recoverOffer ? `i.state='callback_offered' AND i.revision=4 AND i.offer_expires_at<clock_timestamp()
  AND i.assigned_agent_id='c8d7c4c6-3e12-41d1-979d-46dd02e32c28' AND i.callback_source_id='f4a4502d-5c96-44d1-a40a-25e8dcffc043'
  AND i.enqueued_at='2026-12-17T04:09:10.457786Z' AND (SELECT count(*) FROM v2_routing.interactions a
    WHERE a.tenant_id=i.tenant_id AND a.work_kind='callback')=1
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations r WHERE r.tenant_id=i.tenant_id)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes r WHERE r.tenant_id=i.tenant_id)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults f WHERE f.tenant_id=i.tenant_id)
  AND NOT EXISTS (SELECT FROM pg_roles WHERE rolcanlogin AND rolname IN
    ('v2_callback_browser_link_runtime','v2_callback_station_service_executor'))` : "i.state='callback_waiting'";
    const admitted = await sql(`
SELECT ${acceptedTuple} FROM v2_voice.callback_requests q
JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(q.tenant_id,q.callback_task)
JOIN v2_voice.calls c ON (c.tenant_id,c.id,c.binding,c.queue_id)=(q.tenant_id,q.call_id,q.binding,q.queue_id)
JOIN v2_voice.observations o ON (o.tenant_id,o.id,o.binding)=(c.tenant_id,c.observation,c.binding)
JOIN v2_voice.bindings b ON (b.tenant_id,b.generation)=(q.tenant_id,q.binding)
JOIN v2_identity.tenants t ON t.id=q.tenant_id
WHERE (q.tenant_id,q.queue_id,q.binding,i.id)=('${tenant}','${queue}','${binding}','${interaction}')
  AND t.slug='${login.tenantSlug}' AND q.recipient_kind='local_fixture' AND b.enabled AND NOT b.drained
  AND c.core_uuid='${core.trim()}' AND c.state='closed' AND o.retired_at IS NULL AND ${admission}
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_operator_plans WHERE tenant_id=q.tenant_id)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
 ${profile ? `AND i.callback_source_id=q.source_task
  AND EXISTS (SELECT FROM v2_voice.callback_local_deferral_policy p WHERE (p.tenant_id,p.queue_id,p.binding)=(q.tenant_id,q.queue_id,q.binding)
         AND ${platformPreflight ? 'p.platform_minutes=5 AND p.max_platform_faults=3' :
        'p.customer_minutes=1 AND p.max_customer_attempts>1'})` : ''}; `);
    const [admittedId, source, originalEnqueuedAt, ...unexpected] = admitted.trim().split('|');
    check(admittedId === interaction && (!profile || (validID(source) && /^[0-9TZ.:-]{27}$/.test(originalEnqueuedAt) && !unexpected.length)));
    let protectedSip;
    if (protectedScopes.has(replacementScope) || noAnswer) {
        protectedSip = JSON.parse(await script('Read-InstalledCallbackStationProtectedSip.ps1',
            ['-VoicePodUID', pod.metadata.uid, '-RolloutScope', scope], 12000));
        check(protectedSip.voicePod === pod.metadata.uid && protectedSip.core === core.trim() && protectedSip.rollout === scope &&
            validID(protectedSip.configUID) && /^[a-f0-9]{64}$/.test(protectedSip.sha256) &&
            (!platformPreflight || (protectedSip.kind === 'platform-preflight-absent' && protectedSip.replacementScope === replacementScope)),
        'The exact native SIP profiles are unavailable.');
        if (noAnswer) check(!protectedSip.kind && protectedSip.configUID === profile.sipConfigUID,
            'The exact installed no-answer native guard is unavailable.');
    }
    const [routeVersion, voiceUID, platformVersion] = await Promise.all([
        kubectl(['get', 'configmap', 'voice-route-config', '-o', 'jsonpath={.metadata.resourceVersion}']),
        kubectl(['get', 'pod', pod.metadata.name, '-o', 'jsonpath={.metadata.uid}']),
        kubectl(['get', 'deployment', 'platform-tenant', '-o', 'jsonpath={.metadata.resourceVersion}']),
    ]);
    check(routeVersion.trim() === route.metadata.resourceVersion && voiceUID.trim() === pod.metadata.uid &&
        platformVersion.trim() === platform.metadata.resourceVersion);
    const result = { pod, scope, tenant, queue, binding, replacementScope, launcherName, sources: sources.data, protectedSip,
        endpoint: service.spec.clusterIP + ':9443', pin, serverSHA256: launcher.data['server-leaf.sha256'],
        ...(profile ? { resumeScope: { interaction, queue, binding, source, originalEnqueuedAt } } : {}) };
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

async function requestClaimStop(interaction, scope) {
    const pins = diagnosticImages.installedNoAnswer333Ninth;
    check(scope === '333dec1609' && pins.replacementScope === scope && interaction === 'ebe82247-05af-4c0d-84fd-84c8db2bf674');
    const credentials = await json('get','secret','callback332-acceptance-login-' + scope);
    const { items } = await json('get','pods','-l','app.kubernetes.io/name=platform-tenant');
    const [pod] = items;
    check(credentials.metadata.uid === pins.loginSecretUID && items.length === 1 &&
        pod.metadata.uid === pins.acceptancePlatformPod && pod.status.containerStatuses[0].ready &&
        pod.status.containerStatuses[0].imageID === pins.acceptancePlatformImage &&
        (await kubectl(['config','view','--minify','-o','jsonpath={.clusters[0].cluster.server}'])).trim() === 'https://127.0.0.1:26472');
    const login = readScopedLogin(credentials,scope);
    const web = forward('pod/' + pod.metadata.name,'28443:8443');
    try {
        await web.ready;
        const state = await sql(`SELECT count(*) FROM v2_voice.callback_station_claims c
          JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
          WHERE c.tenant_id='${pins.tenant}' AND c.runtime_id='${pins.runtime}' AND r.agent_id='${pins.agent}'
          AND r.interaction_id='${interaction}' AND c.attempt_id='ca60efd2-2bae-4d4f-bac8-38b4436449f2'
          AND c.settled_at IS NULL AND r.state='reserved' AND clock_timestamp()>r.deadline
          AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775;`);
        check(state.trim() === '1');
        await reconcileExpiredReservation(login,pins.tenant);
        return { interaction, scope, reservation: null };
    } finally { web.close(); ca.destroy(); }
}

async function reconcileFailedPlatformPreflight() {
    const attempt = 'b48cd7e0-cf60-4458-9081-791c63eb3ea3';
    const { tenant, queue, binding, runtime, acceptancePlatformPod } = faultProfile;
    const [credentials, platform, endpoint, postgresUID] = await Promise.all([
        json('get', 'secret', 'callback332-acceptance-login-' + faultScope), json('get', 'pods', '-l', 'app.kubernetes.io/name=platform-tenant'),
        kubectl(['config', 'view', '--minify', '-o', 'jsonpath={.clusters[0].cluster.server}']),
        kubectl(['get', 'pod', 'postgres-0', '-o', 'jsonpath={.metadata.uid}']),
    ]);
    const [pod] = platform.items;
    const login = readScopedLogin(credentials, faultScope);
    check(endpoint.trim() === 'https://127.0.0.1:26472' && postgresUID.trim() === '36740ce8-b923-4849-82e0-903180fd8c94' &&
        tenant === 'ca715421-25df-4076-9a3e-359b29984e04' && [queue, binding, runtime].every(validID) &&
        platform.items.length === 1 && pod.metadata.uid === acceptancePlatformPod && !pod.metadata.deletionTimestamp &&
        pod.status.containerStatuses[0].ready && pod.status.containerStatuses[0].imageID === faultProfile.platform &&
        credentials.metadata.uid === faultProfile.loginSecretUID && literal(pod.spec.containers[0], 'V2_CALLBACK_PLATFORM_PREFLIGHT_ENABLED') === 'true');
    const state = async () => (await sql(`
SELECT concat_ws('|',r.state,i.state,i.revision)
FROM v2_voice.callback_reservations r JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
JOIN v2_voice.callback_browser_station_links l ON (l.tenant_id,l.attempt_id)=(r.tenant_id,r.attempt_id)
WHERE (r.tenant_id,r.attempt_id,r.queue_id,r.binding,r.interaction_id,r.agent_id,r.deadline,r.offer_revision,l.runtime_id,l.ready_at,l.ready_until)=
    ('${tenant}','${attempt}','${queue}','${binding}','${unreservedFaultOffer}','c8d7c4c6-3e12-41d1-979d-46dd02e32c28',
     '2026-12-17T04:15:15.381571Z',6,'${runtime}','2026-12-17T04:15:04.858833Z','2026-12-17T04:15:09.858833Z')
  AND i.enqueued_at='2026-12-17T04:09:10.457786Z' AND i.callback_source_id='f4a4502d-5c96-44d1-a40a-25e8dcffc043'
  AND r.deadline<clock_timestamp() AND (SELECT count(*) FROM v2_voice.callback_reservations z WHERE z.tenant_id=r.tenant_id)=1
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE c.tenant_id=r.tenant_id)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults f WHERE f.tenant_id=r.tenant_id);`)).trim();
    const original = await state();
    if (original === 'expired|callback_waiting|8') return { attempt, state: 'expired', revision: 8 };
    check(original === 'reserved|callback_reserved|7', 'The exact expired 04 reservation changed.');
    const web = forward('service/platform-tenant', '28443:8443');
    try {
        await web.ready;
        await reconcileExpiredReservation(login, tenant);
        check(await state() === 'expired|callback_waiting|8', '04 expiration was not recorded at the original rank.');
        return { attempt, state: 'expired', revision: 8 };
    } finally {
        web.close();
        ca.destroy();
    }
}

const failedNoAnswerInteraction = '3c7cff24-983f-4590-8b50-6515d4f7b148';
async function reconcileColdNoAnswerFailure(preview) {
    stage = 'read-only original 06 expired reservation boundary';
    const { tenant, queue, binding, runtime, agent, acceptancePlatformImage,
        acceptanceVoiceCore, loginSecretUID, voice } = diagnosticImages.installedNoAnswer333;
    const restart = require('../../local/Callback333ColdRestart.json');
    const { pod: voiceName, podUID, acceptancePlatformPod, postgresPod } = restart;
    const verifyRestart = async () => {
        const guard = JSON.parse(await script('Test-Callback333RestartGuard.ps1', [], 30000));
        check(guard.core === restart.acceptanceVoiceCore && guard.podUID === podUID && guard.pod === voiceName &&
            guard.core !== acceptanceVoiceCore, 'The replacement Voice guard changed.');
    };
    await verifyRestart();
    const attempt = 'a85d3895-d28f-4a64-b724-d86e7c164b49';
    const source = '2b003a22-cafe-416f-85b1-9a7cd1588e0e';
    const rank = '2026-12-17T15:57:37.014885Z';
    const roles = ['v2_callback_browser_link_runtime','v2_callback_station_service_executor','v2_callback_station_witness',
        'v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer',
        'v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply'].map(role => `'${role}'`).join(',');
    const flags = ['exec',voiceName,'-c','voice-switch','--','/opt/freeswitch/bin/fs_cli','-n','-x'];
    const [credentials, platform, pod, config, endpoint, database, core, channels] = await Promise.all([
        json('get','secret','callback332-acceptance-login-333dec1606'), json('get','pods','-l','app.kubernetes.io/name=platform-tenant'),
        json('get','pod',voiceName), json('get','configmap','voice-route-config'),
        kubectl(['config','view','--minify','-o','jsonpath={.clusters[0].cluster.server}']),
        kubectl(['get','pod','postgres-0','-o','jsonpath={.metadata.uid}']),
        kubectl([...flags,'global_getvar core_uuid','voice-switch']), kubectl([...flags,'show channels count','voice-switch']),
    ]);
    const [receiver, ...extra] = platform.items;
    check(endpoint.trim() === 'https://127.0.0.1:26472' && database.trim() === postgresPod && !extra.length &&
        receiver.metadata.uid === acceptancePlatformPod && receiver.status.containerStatuses[0].ready &&
        receiver.status.containerStatuses[0].imageID === acceptancePlatformImage && !receiver.metadata.deletionTimestamp &&
        pod.metadata.uid === podUID && !pod.metadata.deletionTimestamp && pod.status.containerStatuses.length === 27 &&
        pod.status.containerStatuses.every(container => container.ready && container.imageID === voice) &&
        core.trim() === restart.acceptanceVoiceCore && /^0 total\.$/m.test(channels) && config.data.generation === binding &&
        credentials.metadata.uid === loginSecretUID, 'The exact original cold 06 workload or authorization changed.');
    const deployment = await json('get','deployment','platform-tenant');
    check(deployment.metadata.uid === '53183434-8527-418d-b7d5-0410d96e5c8b' &&
        deployment.status.observedGeneration === deployment.metadata.generation && deployment.spec.replicas === 1 &&
        deployment.status.readyReplicas === 1 && receiver.metadata.ownerReferences[0].uid === diagnosticImages.installedNoAnswer333.acceptancePlatformReplicaSet &&
        await readOwner(receiver, deployment), 'The restarted Platform owner changed.');
    const login = readScopedLogin(credentials,coldScope);
    const state = async () => (await sql(`SELECT concat_ws('|',r.state,i.state,i.revision,a.available::text,COALESCE(i.assigned_agent_id::text,'-'))
      FROM v2_voice.callback_reservations r JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
      JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
      JOIN v2_voice.callback_station_runtimes t ON (t.tenant_id,t.runtime_id,t.binding,t.queue_id)=(r.tenant_id,'${runtime}',r.binding,r.queue_id)
      WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id,r.queue_id,r.binding,r.deadline,r.offer_revision,i.callback_source_id,i.enqueued_at)=
        ('${tenant}','${attempt}','${failedNoAnswerInteraction}','${agent}','${queue}','${binding}','2026-12-17T15:58:31.692709Z',2,'${source}','${rank}')
        AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775 AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
        AND clock_timestamp()>r.deadline+interval '10 seconds' AND (t.switch_core,t.retired_at,t.drained_at) IS NOT DISTINCT FROM ('${acceptanceVoiceCore}'::uuid,NULL::timestamptz,NULL::timestamptz)
        AND (SELECT count(*) FROM v2_routing.interactions j WHERE j.tenant_id=r.tenant_id AND j.work_kind='callback')=1
        AND (SELECT count(*) FROM v2_voice.callback_reservations z WHERE z.tenant_id=r.tenant_id)=1
        AND EXISTS (SELECT FROM v2_voice.bindings b WHERE (b.tenant_id,b.queue_id,b.generation)=(r.tenant_id,r.queue_id,r.binding) AND b.enabled AND NOT b.drained)
        AND NOT EXISTS (SELECT FROM v2_identity.sessions WHERE user_id=r.agent_id AND expires_at>clock_timestamp())
        AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE tenant_id=r.tenant_id AND enabled)
        AND NOT EXISTS (SELECT FROM v2_voice.callback_browser_station_links l WHERE l.tenant_id=r.tenant_id AND l.ready_at IS NOT NULL)
        AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE tenant_id=r.tenant_id)
        AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
        AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
        AND NOT EXISTS (SELECT FROM v2_voice.callback_333_06_live_intake)
        AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipts WHERE tenant_id=r.tenant_id)
        AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_outcomes WHERE tenant_id=r.tenant_id)
        AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults WHERE tenant_id=r.tenant_id)
        AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due WHERE tenant_id=r.tenant_id)
        AND (SELECT count(*) FROM pg_authid p WHERE p.rolname IN (${roles}) AND NOT p.rolcanlogin AND p.rolpassword IS NULL
          AND NOT EXISTS (SELECT FROM pg_stat_activity s WHERE s.usesysid=p.oid))=10;`)).trim();
    const expired = 'expired|callback_waiting|4|false|-';
    const before = await state();
    check(before === expired || before === `reserved|callback_reserved|3|true|${agent}`,
        'The original expired 06 Agent or reservation state changed.');
    if (preview) return { scope:coldScope,interaction:failedNoAnswerInteraction,attempt,source,
        originalEnqueuedAt:rank,action:'reconciliation-preview',alreadyExpired:before === expired };
    if (before !== expired) {
        const web = forward('pod/' + receiver.metadata.name,'28443:8443');
        try {
            await web.ready;
            await verifyRestart();
            check(await state() === before,'The original 06 state changed before ordinary reservation lookup.');
            stage = 'ordinary GET of the original expired 06 reservation';
            await reconcileExpiredReservation(login,tenant);
        } finally {
            web.close();
            ca.destroy();
        }
    }
    check(await state() === expired,'The original 06 expiration did not verify at its original queue rank.');
    return { scope:coldScope,interaction:failedNoAnswerInteraction,attempt,source,originalEnqueuedAt:rank,
        resolution:'expired-before-ready',state:'callback_waiting',revision:4,agentAvailable:false };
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
    browser, enqueue, onCompleted, onDeferred, resumeScope, pickupPreparation, onTiming,
    keepPickupLaneFree = false, terminal = 'complete' }) {
    check(terminal === 'complete' || (terminal === 'call-later' && typeof onDeferred === 'function' &&
        resumeScope && enqueue === undefined && onCompleted === undefined),
    'Call Later requires exact deferred-receipt resealing and independent due resumption.');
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
    const terminalActor = start('terminal', terminalLimit + 12000);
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
    onTiming?.('keyboard-end-ack');
    const nextWork = terminal === 'complete' ? (keepPickupLaneFree ? enqueue() : enqueue) : undefined;
    nextWork?.catch?.(() => {});
    let terminalEvidence;
    let terminalDigest;
    const nativeOutputDeadline = terminal === 'call-later' ? Math.min(Date.now() + 2200, terminalLimit) : terminalLimit;
    try {
        await marker(end, new RegExp(`^STATION_PHYSICAL_END_CLAIM_SPENT ${worker.attempt} ${ended.requestId}$`), nativeOutputDeadline);
        onTiming?.('native-end-claim-spent');
        const ack = await marker(terminalActor, new RegExp(`^STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_ACK ${worker.attempt} stored ([a-f0-9]{64})$`),
            terminal === 'call-later' ? nativeOutputDeadline : terminalLimit + 12000);
        if (terminal === 'call-later') {
            await Promise.race([terminalActor.closed, sleep(Math.max(0, nativeOutputDeadline - Date.now()), undefined, { ref: false })
                .then(() => { throw new Error('Original terminal reporter exit was not confirmed.'); })]);
        } else {
            await terminalActor.closed;
        }
        terminalEvidence = { terminalAck: ack[0] };
        terminalDigest = ack[1];
        onTiming?.('paired-terminal-ack');
    } catch (failure) {
        if (terminal !== 'call-later' || !Number.isSafeInteger(terminalLimit) || Date.now() >= terminalLimit) throw failure;
        const readOnlyProof = query => kubectl(['exec', '-i', 'postgres-0', '--', 'psql', '-XqAtw', '-v', 'ON_ERROR_STOP=1',
            '-U', 'v2_bootstrap', '-d', 'poutine_v2'], 2200, query);
        const terminalProof = await readInstalledPhysicalWrapProof(readOnlyProof, { plan: target.scope, custodyPlan, pickup,
            endRequestId: ended.requestId, endLeaf: target.pins.endLeaf, terminalReportLeaf: target.pins.terminalReportLeaf,
            terminalWrapLeaf: target.pins.terminalWrapLeaf });
        check(terminalProof?.ready === true, 'The original paired terminal could not be confirmed within its authority window.');
        terminalEvidence = { terminalProof };
        terminalDigest = terminalProof.digest;
        onTiming?.('paired-terminal-durable-readback');
    }
    const wrap = await wrapWriter({ custodyPlan, pickup, ...terminalEvidence });
    const wrapActor = start('wrap', wrap.deadline);
    check(await wrapActor.lines.next(wrap.deadline - Date.now()) === 'stored');
    await wrapActor.closed;
    if (terminal === 'call-later') {
        stage = 'signed-in Call Later and exact replay';
        const result = await browser.callLater({ onStored: receipt => onDeferred(receipt, terminalDigest) });
        stage = 'natural deferral resume at the original queue rank';
        const resume = await waitForInstalledCallLaterResume(sql, { ...resumeScope, tenant: target.scope.tenant,
            runtime: target.scope.runtime, attempt: worker.attempt, terminalDigest }, result);
        return { result, resume, ended, media, terminalDigest };
    }
    stage = 'signed-in Complete, exact replay and ordinary Next';
    const result = await browser.completeAndNext({ expectedNextInteractionId: keepPickupLaneFree ? await nextWork : nextWork,
        onStored: receipt => onCompleted?.(receipt.requestId, terminalDigest) });
    return { result, ended, media, terminalDigest };
}

async function runInstalled(interaction, replacementScope, recoverOffer = false) {
    const current = await installedTarget(interaction, replacementScope, recoverOffer);
    const manual = manualProfiles.has(replacementScope);
    const platformPreflight = faultProfiles.has(replacementScope);
    const noAnswer = replacementScope === noAnswerScope;
    const prepareNoAnswerHost = noAnswer ? require('../../local/Callback333NoAnswerHostOperations.cjs').prepareInstalledNoAnswerOperations : undefined;
    if (noAnswer) check(typeof prepareNoAnswerHost === 'function', 'The exact installed no-answer host driver is unavailable.');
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
    let noAnswerCaptureUntil;
    let staged = false;
    let closing = false;
    const began = performance.now();
    const timeline = [];
    const mark = name => timeline.push(name + '=' + Math.round(performance.now() - began));
    const keepPickupLaneFree = manual || (replacementScope === '332dec13fe' && replacementScope === diagnosticImages.eighteenthReplacement) ||
        (replacementScope === '332dec13ff' && replacementScope === diagnosticImages.nineteenthReplacement);
    const pickupAfterReady = keepPickupLaneFree || (replacementScope === '332dec13fd' && replacementScope === diagnosticImages.seventeenthReplacement);
    const fastPickup = pickupAfterReady || (replacementScope === '332dec13fc' && replacementScope === diagnosticImages.sixteenthReplacement);
    const fastClaim = fastPickup || (replacementScope === '332dec13fb' && replacementScope === diagnosticImages.fifteenthReplacement);
    const fastTransfer = fastClaim || (replacementScope === '332dec13f9' && replacementScope === diagnosticImages.thirteenthReplacement) ||
        (replacementScope === '332dec13fa' && replacementScope === diagnosticImages.fourteenthReplacement);
    const observeICE = noAnswer || platformPreflight || (replacementScope === '332dec13f7' && replacementScope === diagnosticImages.eleventhReplacement) ||
        (replacementScope === '332dec13f8' && replacementScope === diagnosticImages.twelfthReplacement) || fastTransfer;
    const parkGate = (replacementScope === '332dec13f6' && replacementScope === diagnosticImages.tenthReplacement) || observeICE;
    const warmBrowser = !platformPreflight && (replacementScope === diagnosticImages.preparedReplacement || parkGate);
    try {
        const preparations = [web.ready, media.ready];
        if (warmBrowser) {
            const target = { noAnswer, scope: { voicePod: pod.metadata.uid, tenant, queue, binding, switchCore: current.protectedSip.core,
                runtime: noAnswer ? noAnswerProfile.runtime : manualProfiles.get(replacementScope)?.runtime },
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
                email: login.agentEmail, password: login.agentPassword, tenantId: tenant, queueId: queue, replacementScope, observeICE,
                ...((manual || platformPreflight || noAnswer) ? { withSibling: manual } : {}) }),
            api('/api/login', { tenant: login.tenantSlug, email: login.adminEmail, password: login.adminPassword }),
        ]);
        check(admin.status === 200 && admin.body.tenantId === tenant && admin.body.tenantSlug === login.tenantSlug &&
            admin.body.email === login.adminEmail && admin.body.role === 'admin' &&
            admin.cookie?.startsWith('__Host-poutinev2=' + tenant + '.'));
        const reserved = await browser.pauseReserve();
        if (recoverOffer) check(reserved.revision === 6, 'The original expired callback did not produce its exact new offer.');
        originalDeadline = Date.parse(reserved.offerDeadline);
        mark('offer');
        await script('New-CallbackStationOfferPlan.ps1', ['-InteractionId', interaction, '-SessionFingerprint', reserved.sessionFingerprint,
            '-ReserveRequestId', reserved.requestId, '-OfferRevision', String(reserved.revision), '-PlanPath', path,
            ...(manual || platformPreflight || noAnswer ? ['-AcceptanceScope', replacementScope] : [])]);
        const preparedWorker = prepareWorkerPublication(path, originalDeadline, warmBrowser || platformPreflight,
            fastClaim || platformPreflight || noAnswer).then(writer => {
            if (closing) writer.stop();
            else workerWriter = writer;
            return writer;
        });
        preparedWorker.catch(() => {});
        // The publisher only reads the immutable plan and checks the pod until
        // publish-after-arm. Overlap those reads with staging, never with release.
        if (manual || platformPreflight) await preparedWorker;
        if (warmBrowser) preparedBrowser.assertAlive(originalDeadline);
        if (observeICE) check(media.alive(), 'The original local Browser media forward closed before signed Stage.');
        staged = true;
        check((await operator(path, 'Stage')).trim() === 'Station operator plan staged.');
        if (noAnswer) await preparedWorker;
        mark('signed-stage');
        stage = 'exact original reservation and launcher promotion';
        const targetReady = operator(path, 'RegistrationPreflight').then(readPreflight);
        targetReady.catch(() => {});
        if (noAnswer) {
            const pending = Promise.all([
                startRegistration(targetReady, current.sources, path).then(value => { registration = value; return value; }),
                prepareRecipientPublisher(pod.metadata.uid),
                preflightMiddlePublisher(pod.metadata.uid, scope, true, true),
                preparedWorker,
            ]);
            pending.catch(() => {});
            const held = await browser.releaseReserve();
            check((await operator(path, 'Enroll')).trim() === 'STATION_CALLBACK_ENROLLMENT promoted');
            const target = { ...await targetReady, noAnswer: true };
            check(agentId === noAnswerProfile.agent && target.scope.agent === agentId && target.scope.interaction === interaction &&
                target.scope.voicePod === pod.metadata.uid && target.scope.switchCore === current.protectedSip.core &&
                target.scope.tenant === tenant && target.scope.queue === queue && target.scope.binding === binding);
            stage = 'no-answer original keyboard Connect and receipt-lane preparation';
            const [bound, [registrar, recipientWriter, middleWriter, workerInput]] = await Promise.all([
                browser.connectAfterPromotion().then(async intent => { await browser.prepareIceOwner(); return intent; }), pending,
            ]);
            check(preparedBrowser && media.alive() && Date.now() < originalDeadline);
            preparedBrowser.assertAlive(originalDeadline);
            check((await operator(path, 'Arm', ['-OpenWorkers'])).trim() === 'Station operator plan armed.');
            const [worker, middle] = await Promise.all([workerInput.publish(), registrar.registerRecipient().then(async recipient => {
                const initial = { plan: target.scope, rolloutScope: scope, prior: registrar.prepared.recipientFrame,
                    registration: recipient, readinessProof: registrar.prepared.readinessProof, nativePublicKey: target.nativePublicKey };
                const [, publisher] = await Promise.all([recipientWriter.publish(initial),
                    middleWriter.bind({ ...initial, bridgeRequest: registrar.prepared.delivery.bridgeRequest })]);
                return publisher;
            })]);
            check(worker.attempt === held.attemptId && worker.browserRequest === bound.requestId &&
                worker.browserRevision === bound.revision && worker.deadline === held.deadline);
            const host = await prepareNoAnswerHost({ target, current, interaction, agentId, sql, kubectl, operator,
                path, worker, registration: registrar, bound, held });
            check(typeof host?.finish === 'function' && host.scope?.originalDeadline === originalDeadline &&
                Number.isSafeInteger(host.scope.captureUntil) && host.scope.captureUntil >= originalDeadline &&
                host.scope.captureUntil <= originalDeadline + 30000);
            noAnswerCaptureUntil = host.scope.captureUntil;
            stage = 'original no-answer Browser Ready, native SIP and durable application';
            const releaseBrowser = () => {
                check(!closing && media.alive() && Date.now() < originalDeadline);
                earlyBrowser = preparedBrowser.release({ target, worker, onTiming: mark });
                return earlyBrowser;
            };
            const result = await startInstalledNoAnswer({ target, pod, worker, releaseBrowser, scope: host.scope, middle,
                registration: registrar, operations: host.operations, publication: host.publication,
                onActors: active => { setup = active; }, onTiming: mark });
            await browser.unavailableAfterNoAnswer();
            await browser.close();
            browser = undefined;
            stage = 'same-owner sealed no-answer natural resume';
            const { proof, resume } = await host.finish(result);
            return { interaction, attempt: worker.attempt, runtime: target.scope.runtime, binding, voicePod: pod.metadata.uid,
                switchCore: target.scope.switchCore, proof, resume, sealed: true, planPath: path };
        }
        if (platformPreflight) {
            const held = await browser.releaseReserve();
            check((await operator(path, 'Enroll')).trim() === 'STATION_CALLBACK_ENROLLMENT promoted');
            const target = { ...await targetReady, platformPreflight: true };
            check(target.scope.interaction === interaction && target.scope.agent === agentId && target.scope.voicePod === pod.metadata.uid &&
                target.scope.tenant === tenant && target.scope.queue === queue && target.scope.binding === binding &&
                target.scope.switchCore === current.protectedSip.core);
            stage = 'original keyboard Connect and preflight worker authorization';
            const bound = await browser.connectAfterPromotion();
            await browser.prepareIceOwner();
            check(media.alive() && Date.now() < originalDeadline);
            check((await operator(path, 'Arm', ['-OpenWorkers'])).trim() === 'Station operator plan armed.');
            const worker = await (await preparedWorker).publish();
            check(worker.attempt === held.attemptId && worker.browserRequest === bound.requestId &&
                worker.browserRevision === bound.revision && worker.deadline === held.deadline);
            const proofScope = { ...current.resumeScope, tenant, agent: agentId, attempt: worker.attempt,
                runtime: target.scope.runtime, requestId: target.scope.nativeRequest, switchCore: target.scope.switchCore,
                adapterBoot: target.scope.adapterBoot, claimLeaf: target.scope.claimLeaf, originalDeadline: worker.deadline,
                browserEpoch: worker.epoch, offerRevision: target.scope.offerRevision, platformMinutes: 5 };
            stage = 'original Browser Ready and native preclaim platform fault';
            earlyBrowser = startInstalledBrowser({ target, pod, worker });
            const { proof } = await startInstalledPlatformPreflight({ target, pod, worker, earlyBrowser, proofScope,
                readCommitted: record => readInstalledPlatformRetry(sql, record), onActors: active => { setup = active; } });
            await browser.close();
            browser = undefined;
            stage = 'scoped platform retry worker reseal';
            const sealed = (await operator(path, 'Reseal', ['-PlatformPreflightFault'], 55000)).trim();
            check(/^Platform preflight worker credentials (?:resealed|replayed)\.$/.test(sealed));
            stage = 'independent installed platform due resume';
            const resume = await waitForInstalledPlatformRetryResume(sql, proofScope, proof);
            return { interaction, attempt: worker.attempt, runtime: proofScope.runtime, binding, voicePod: pod.metadata.uid,
                switchCore: proofScope.switchCore, proof, resume, sealed: true, planPath: path,
                nativeInputs: { executorDigest: worker.executorDigest, browserDigest: worker.browserDigest, nonce: worker.nonce } };
        }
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
        const enqueue = manual ? undefined : (keepPickupLaneFree ? requestFollowOn : requestFollowOn());
        if (!keepPickupLaneFree) enqueue.catch(() => {});
        const result = await finishNative({ state: setup, current, target, worker, custodyPlan: recipient.custodyPlan,
            pickupWriter, audit: pickupAudit, completeWriter, wrapWriter, browser, enqueue, pickupPreparation: pickupReady,
            onTiming: fastPickup ? mark : undefined, keepPickupLaneFree,
            ...(manual ? {
                terminal: 'call-later', resumeScope: current.resumeScope,
                onDeferred: (receipt, digest) => {
                    completionSeal = ['-PhysicalCallLaterRequestId', receipt.requestId, '-PhysicalTerminalDigest', digest];
                },
            } : { onCompleted: (request, digest) => {
                completionSeal = ['-PhysicalCompletionRequestId', request, '-PhysicalTerminalDigest', digest];
            } }) });
        stage = 'original-cutoff physical receipt readback and credential reseal';
        await sleep(Math.max(0, Date.parse(worker.deadline) - Date.now() + 150));
        check(completionSeal);
        const sealed = await operator(path, 'Reseal', completionSeal, 15000);
        check(/^Station worker credentials (?:resealed|replayed)\.$/.test(sealed.trim()));
        if (manual) return { interaction, attempt: worker.attempt, runtime: target.scope.runtime, voicePod: pod.metadata.uid,
            core: current.protectedSip.core, deferral: result.result, resume: result.resume,
            terminalDigest: result.terminalDigest, outboundPackets: result.media.outboundPackets,
            inboundPackets: result.media.inboundPackets, planPath: path };
        unlinkSync(path);
        return { interaction, attempt: worker.attempt, completeRevision: result.result.completedRevision,
            nextInteraction: result.result.next.interactionId, outboundPackets: result.media.outboundPackets, inboundPackets: result.media.inboundPackets,
            ...(parkGate ? { completionRequestId: result.result.requestId } : {}) };
    } catch (failure) {
        const failedAt = stage;
        process.stderr.write('Installed acceptance checkpoints in elapsed ms ' + timeline.join(' ') + '\n');
        process.stderr.write('Installed acceptance failure ' + failure.message.split('\n')[0].slice(0, 240) + '\n');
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
        if (noAnswer && staged) {
            setup?.abort();
            let disposition;
            let cleanupFailure;
            try {
                await waitForNoAnswerTrialCutoffs(originalDeadline, noAnswerCaptureUntil);
                const reply = (await operator(path, 'RecoverNoAnswerTrial', [], 12000)).trim();
                disposition = noAnswerTrialSeal.exec(reply)?.[1];
                check(disposition, 'The 11 legacy credential recovery returned no exact readback.');
            } catch (error) {
                cleanupFailure = error;
            }
            const threeSealed = await sql(`SELECT count(*)=3 AND current_database()='poutine_v2' AND current_user='v2_bootstrap'
                AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
                AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
                AND NOT EXISTS (SELECT FROM pg_stat_activity s JOIN pg_authid r ON r.oid=s.usesysid
                    WHERE r.rolname IN ('v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply'))
                FROM pg_authid WHERE rolname IN ('v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply')
                AND NOT rolcanlogin AND rolpassword IS NULL;`).then(value => value.trim() === 't', () => false);
            stage = failedAt;
            if (cleanupFailure || !threeSealed) {
                throw new Error(`${failure.message} The 11 legacy credential recovery ${disposition ?? 'remains unconfirmed'}.` +
                    ` The three no-answer roles are ${threeSealed ? 'sealed' : 'unconfirmed'}. The signed inputs and receipts are retained.`,
                { cause: cleanupFailure ? new AggregateError([failure, cleanupFailure], 'Original 06 failure and recovery readback') : failure });
            }
            throw new Error(`${failure.message} The 11 legacy credential recovery returned ${disposition}; all three no-answer roles are sealed.`,
                { cause: failure });
        }
        if (!platformPreflight && !noAnswer && staged && Number.isFinite(originalDeadline)) {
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
        if (mode === '--request-claim-stop' && !extra.length) return requestClaimStop(interaction,replacementScope);
        const coldNoAnswer = ['--preview-cold-no-answer','--reconcile-cold-no-answer'].includes(mode);
        check(['--preflight', '--run', '--run-call-later', '--run-platform-preflight', '--run-no-answer', '--recover-platform-preflight-offer',
            '--reconcile-failed-platform-preflight', '--preview-cold-no-answer', '--reconcile-cold-no-answer'].includes(mode) && extra.length === 0 &&
            (mode !== '--run' || (!manualProfiles.has(replacementScope) && !faultProfiles.has(replacementScope) && replacementScope !== noAnswerScope)) &&
            (mode !== '--run-call-later' || manualProfiles.has(replacementScope)) &&
            (mode !== '--run-platform-preflight' || faultProfiles.has(replacementScope)) &&
            (mode !== '--run-no-answer' || replacementScope === noAnswerScope) &&
            (mode !== '--recover-platform-preflight-offer' || (replacementScope === faultScope && interaction === unreservedFaultOffer)) &&
            (mode !== '--reconcile-failed-platform-preflight' || (replacementScope === faultScope && interaction === unreservedFaultOffer)) &&
            (coldNoAnswer ? (replacementScope === coldScope && interaction === failedNoAnswerInteraction) : replacementScope !== coldScope && !['333dec1607','333dec1608','333dec1609','333dec1610'].includes(replacementScope)) &&
            (replacementScope === undefined || validScope(replacementScope)));
        if (mode === '--reconcile-failed-platform-preflight') return reconcileFailedPlatformPreflight();
        if (coldNoAnswer) return reconcileColdNoAnswerFailure(mode === '--preview-cold-no-answer');
        return mode !== '--preflight' ? runInstalled(interaction, replacementScope, mode === '--recover-platform-preflight-offer') : installedTarget(interaction, replacementScope).then(current => ({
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

module.exports = { installedTarget, runInstalled, finishNative, waitForNoAnswerTrialCutoffs };
