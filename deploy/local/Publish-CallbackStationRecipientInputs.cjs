'use strict';

const { spawn } = require('node:child_process');
const { boundedOutput, podJSONLimit } = require('./CallbackStationPublisherOutput.cjs');
const { createHash } = require('node:crypto');
const { readFileSync } = require('node:fs');
const { resolve } = require('node:path');

const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;
const hex = /^(?!0{64}$)[0-9a-f]{64}$/;
const stamp = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,5}[1-9])?Z$/;
const kubectl = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe';
const kubeconfig = resolve(__dirname, '../../bin/projectpoutine-v2/kubeconfig.yaml');
const scope = ['--kubeconfig', kubeconfig, '--context', 'k3d-projectpoutine-v2-dev', '-n', 'projectpoutine-v2'];
const publisher = 'station-prebridge-plan-publisher';
const custodyFields = ['tenant', 'attempt', 'runtime', 'core', 'generation', 'recipient', 'deadline', 'captureUntil'];
const paths = [
    'park-challenge', 'checkpoint.json', 'eligibility.json', 'transfer.json', 'park-witness/scope.json',
    'terminal/scope.json', 'terminal/physical.json', 'transfer-secret/scope.json', 'transfer-secret/ready.json',
    'receipt-pins/pins.json', 'receipt-pins/public-key', 'park-proof/scope.json',
];

function requireMatch(valid, message) {
    if (!valid) throw new Error(message);
}

function matches(value, pattern) {
    return typeof value === 'string' && pattern.exec(value)?.[0] === value;
}

function sha256(value) {
    return createHash('sha256').update(value).digest('hex');
}

function utc(value) {
    if (!matches(value, stamp)) return NaN;
    const milliseconds = Date.parse(value);
    return Number.isFinite(milliseconds) && new Date(milliseconds).toISOString().slice(0, 19) === value.slice(0, 19)
        ? milliseconds : NaN;
}

// Accept the validated recipient frame and committed response from the Station registration driver.
function prepareRecipientInputs({ plan, prior, registration, readinessProof, nativePublicKey }, now = Date.now()) {
    requireMatch(plan && prior?.phase === 'recipient' && registration?.phase === 'recipient' &&
        ['registered', 'replayed'].includes(registration.outcome), 'A committed recipient registration is required.');
    const body = registration.custodyPlan;
    requireMatch(typeof body === 'string' && body.length <= 1024 && /^[\x20-\x7e]+$/.test(body), 'Invalid committed custody bytes.');
    let custody;
    try { custody = JSON.parse(body); } catch { throw new Error('Invalid committed custody bytes.'); }
    requireMatch(custody && !Array.isArray(custody) && JSON.stringify(custody) === body &&
        Object.keys(custody).join('|') === custodyFields.join('|'), 'Invalid committed custody bytes.');
    const { tenant, attempt, runtime, core, generation, recipient, deadline, captureUntil } = custody;
    const { challenge, request, readinessNonce, readinessDigest, recipient: requestedRecipient } = prior.recipient ?? {};
    requireMatch([tenant, attempt, runtime, core, generation, recipient, plan.observation, plan.voicePod, challenge,
        request, readinessNonce].every(value => matches(value, uuid)) &&
        new Set([attempt, recipient, challenge, request, readinessNonce]).size === 5 && tenant === plan.tenant &&
        runtime === plan.runtime && core === plan.switchCore && generation === plan.adapterBoot && recipient === requestedRecipient,
    'Recipient registration differs from the original Station plan.');
    const until = utc(deadline);
    requireMatch(until > now && until - now <= 60000 && utc(captureUntil) - until === 20000 &&
        deadline.slice(19) === captureUntil.slice(19), 'Recipient registration does not have the original live cutoff.');
    requireMatch([readinessProof, readinessDigest, plan.tokenDigest, nativePublicKey].every(value => matches(value, hex)) &&
        sha256(Buffer.from(readinessProof, 'hex')) === readinessDigest, 'Recipient readiness or native public pin differs from its enrollment.');

    const transfer = { tenant, attempt, runtime, request, recipient, readinessNonce, planDigest: sha256(body), challenge, deadline };
    const checkpoint = { tenant, attempt, runtime, switchCore: core, adapterBoot: generation, observationId: plan.observation, challenge };
    const payload = [challenge, checkpoint, { tenant, attempt, runtime, request, recipient }, transfer,
        { challenge, tenant, attempt, runtime, core, generation, deadline }, custody,
        { observationId: plan.observation, challenge }, transfer, { readinessNonce, readinessProof },
        { nonce: readinessNonce, capabilityDigest: plan.tokenDigest, receiptPublicKey: nativePublicKey }, nativePublicKey,
        { tenant, attempt, runtime, switchCore: core, adapterBoot: generation, recipient, capabilityDigest: plan.tokenDigest,
            nonce: readinessNonce, receiptPublicKey: nativePublicKey, originalDeadline: deadline },
    ].map(value => typeof value === 'string' ? value : JSON.stringify(value));
    requireMatch(payload[5] === body && payload.length === paths.length, 'The custody publication must preserve its committed bytes.');
    return { deadline: until, voicePod: plan.voicePod, attempt, digest: sha256(payload.join('\n')),
        files: Object.fromEntries(paths.map((path, index) => [path, payload[index]])) };
}

function command(args, timeout, input, limit) {
    return new Promise((ok, reject) => {
        const child = spawn(kubectl, [...scope, ...args], { windowsHide: true, shell: false });
        const result = boundedOutput(limit);
        const timer = setTimeout(() => child.kill(), timeout);
        child.stdout.on('data', chunk => {
            if (!result.add(chunk)) child.kill();
        });
        child.stderr.resume();
        child.on('error', reject);
        child.stdin.on('error', () => child.kill());
        child.on('close', code => {
            clearTimeout(timer);
            if (code === 0 && !result.exceeded) ok(result.text());
            else reject(new Error('The protected recipient publisher could not verify the operation.'));
        });
        child.stdin.end(input);
    });
}

function recipientScript(prepared) {
    requireMatch(Number.isSafeInteger(prepared.deadline) && matches(prepared.digest, hex), 'Invalid recipient publication batch.');
    const script = readFileSync(resolve(__dirname, 'callback-station-recipient-inputs.sh'), 'utf8').replace(/\r/g, '');
    const lines = paths.map(path => Buffer.from(prepared.files[path]).toString('base64')).join('\n');
    return `program=$(cat <<'RECIPIENT_PROGRAM'\n${script}\nRECIPIENT_PROGRAM\n)\n` +
        `/bin/sh -ec "$program" sh ${prepared.deadline} ${prepared.digest} <<'RECIPIENT_INPUT'\n${lines}\nRECIPIENT_INPUT\n`;
}

async function readRecipientPublisher(voicePod) {
    const flags = ['--request-timeout=3s'];
    const [cluster, namespace, pods] = await Promise.all([
        command([...flags, 'config', 'view', '--minify', '-o', 'jsonpath={.clusters[0].cluster.server}'], 3500),
        command([...flags, 'get', 'namespace', 'projectpoutine-v2', '-o', 'jsonpath={.metadata.labels.projectpoutine\\.version}'], 3500),
        command([...flags, 'get', 'pod', '-l', 'app.kubernetes.io/name=voice-switch', '-o', 'json'], 3500, undefined, podJSONLimit),
    ]);
    requireMatch(cluster === 'https://127.0.0.1:26472' && namespace === 'v2', 'Expected the dedicated local V2 publisher context.');
    const current = JSON.parse(pods).items?.filter(item => !item.metadata.deletionTimestamp &&
        item.metadata.labels?.['projectpoutine.version'] === 'v2' && item.spec.nodeName === 'k3d-projectpoutine-v2-dev-server-0');
    requireMatch(current?.length === 1 && current[0].metadata.uid === voicePod &&
        /^voice-switch-[a-z0-9]+-[a-z0-9]+$/.test(current[0].metadata.name), 'The original local Voice Pod is no longer current.');
    const pod = current[0];
    const actor = pod.spec.containers?.filter(container => container.name === publisher);
    const status = pod.status.containerStatuses?.filter(container => container.name === publisher);
    const mounts = actor?.[0]?.volumeMounts;
    const security = actor?.[0]?.securityContext;
    requireMatch(actor?.length === 1 && status?.length === 1 && status[0].ready &&
        /^docker\.io\/projectpoutine-v2\/voice@sha256:[0-9a-f]{64}$/.test(actor[0].image) && status[0].imageID === actor[0].image &&
        security?.runAsUser === 65532 && security?.runAsGroup === 65532 && security.readOnlyRootFilesystem &&
        security.allowPrivilegeEscalation === false && pod.spec.automountServiceAccountToken === false &&
        pod.spec.shareProcessNamespace !== true && mounts?.length === 1 && mounts[0].name === 'prebridge-plans' &&
        mounts[0].mountPath === '/station-prebridge-plans' && !mounts[0].readOnly && !mounts[0].subPath,
    'The recipient publisher does not match its protected plan-only layout.');
    return pod.metadata.name;
}

async function publishPreparedRecipient(prepared, pod) {
    const remaining = prepared.deadline - Date.now();
    requireMatch(remaining > 0, 'The recipient publication cutoff elapsed.');
    const shell = 'tr -d \\\\015 | /bin/sh -se';
    const reply = await command(['--request-timeout=5s', 'exec', '-i', pod, '-c', publisher, '--',
        '/bin/sh', '-ec', shell], Math.min(remaining, 5500), recipientScript(prepared));
    const outcome = reply.trim();
    requireMatch(outcome === 'published' || outcome === 'replayed', 'Recipient publisher did not acknowledge the original input batch.');
    return { attempt: prepared.attempt, outcome };
}

async function prepareRecipientPublisher(voicePod) {
    const pod = await readRecipientPublisher(voicePod);
    return {
        pod,
        async publish(inputs) {
            const prepared = prepareRecipientInputs(inputs);
            requireMatch(prepared.voicePod === voicePod, 'The recipient publication Pod differs from its preflight.');
            const remaining = prepared.deadline - Date.now();
            requireMatch(remaining > 0, 'The recipient publication cutoff elapsed.');
            const identity = await command(['--request-timeout=3s', 'get', 'pod', pod, '-o',
                'jsonpath={.metadata.uid}|{.metadata.deletionTimestamp}'], Math.min(remaining, 3500));
            requireMatch(identity === `${voicePod}|`, 'The original local Voice Pod is no longer current.');
            return publishPreparedRecipient(prepared, pod);
        },
    };
}

async function publishRecipientInputs(inputs) {
    const prepared = prepareRecipientInputs(inputs);
    return publishPreparedRecipient(prepared, await readRecipientPublisher(prepared.voicePod));
}

module.exports = { prepareRecipientInputs, prepareRecipientPublisher, publishRecipientInputs, recipientScript, readRecipientPublisher };
