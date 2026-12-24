'use strict';

const { execFileSync } = require('node:child_process');
const { createHash, randomBytes, X509Certificate } = require('node:crypto');
const { mkdtempSync, rmdirSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { isDeepStrictEqual } = require('node:util');
const { resolve } = require('node:path');
const { renderInstalledNoAnswerReceiver } = require('./Callback333NoAnswerReceiver.cjs');
const { installedProfile } = require('./Callback333NoAnswerProfile.cjs');
let pins;

const root = resolve(__dirname, '../..');
const kubePath = 'C:/Program Files/Docker/Docker/resources/bin/kubectl.exe';
const context = 'k3d-projectpoutine-v2-dev';
const namespace = 'projectpoutine-v2';
const deploymentUID = '53183434-8527-418d-b7d5-0410d96e5c8b';
const roles = ['v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply'];
const uuid = /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const sha = /^[a-f0-9]{64}$/;
const flags = ['--kubeconfig', resolve(root, 'bin/projectpoutine-v2/kubeconfig.yaml'), '--context', context, '-n', namespace, '--request-timeout=12s'];

function check(value, message = 'The exact 06 no-answer receiver boundary changed.') {
    if (!value) throw new Error(message);
}

function command(executable, args, input, timeout = 14000) {
    try {
        return execFileSync(executable, args, { cwd: root, input, encoding: 'utf8', timeout,
            maxBuffer: 2 * 1024 * 1024, windowsHide: true, stdio: ['pipe', 'pipe', 'pipe'] }).trim();
    } catch {
        throw new Error('A scoped 06 receiver command failed. Protected command output is withheld.');
    }
}

function kube(args, input) { return command(kubePath, [...flags, ...args], input); }
function json(...args) { return JSON.parse(kube([...args, '-o', 'json'])); }
function sql(query) {
    return kube(['exec', '-i', 'postgres-0', '--', 'psql', '-XqAtw', '-v', 'ON_ERROR_STOP=1', '-U', 'v2_bootstrap', '-d', 'poutine_v2'],
        `BEGIN READ ONLY;\n${query}\nROLLBACK;\n`);
}

function inspectBoundary({ allowRekeyedVoice = false } = {}) {
    const prior = installedProfile('333dec1606');
    const retry = pins.candidateScope === '333dec1611';
    const previous = retry ? installedProfile('333dec1610') : prior;
    check(prior.tenant === 'a98956e3-ae77-4dae-b490-ace2946ead01' && prior.runtime === 'd62fd12f-eaba-4136-bcfb-a235d316ca7a' &&
        prior.binding === 'b49d0438-8af6-41e0-8de8-d2fa1b937a88' &&
        [pins.tenant,pins.queue,pins.runtime,pins.generation,pins.binding].every(value => typeof value === 'string' && uuid.test(value)) &&
        [pins.platformPod, pins.deliveryVoiceUID, pins.nativeSecretUID].every(value => typeof value === 'string' && uuid.test(value)) &&
        /^[a-f0-9]{10}$/.test(pins.deliveryCredentialScope) && sha.test(pins.workerServerSHA256));
    check(kube(['config', 'view', '--minify', '-o', 'jsonpath={.clusters[0].cluster.server}']) === 'https://127.0.0.1:26472' &&
        kube(['get', 'pod', 'postgres-0', '-o', 'jsonpath={.metadata.uid}']) === pins.postgresPod);
    const deployment = json('get', 'deployment', 'platform-tenant');
    const pods = json('get', 'pods', '-l', 'app.kubernetes.io/name=platform-tenant').items;
    const voice = json('get', 'pods', '-l', 'app.kubernetes.io/name=voice-switch').items;
    const [pod] = pods;
    const template = deployment.spec.template;
    const route = json('get', 'configmap', 'voice-route-config');
    const rekeyed = allowRekeyedVoice && voice[0]?.metadata.uid === pins.podUID;
    check(deployment.metadata.uid === deploymentUID && deployment.status.observedGeneration === deployment.metadata.generation &&
        deployment.status.readyReplicas === 1 && pods.length === 1 && pod?.metadata.uid === pins.platformPod && !pod.metadata.deletionTimestamp &&
        pod.status.containerStatuses?.[0]?.ready && pod.status.containerStatuses[0].imageID === pins.platform &&
        isDeepStrictEqual(template.spec.containers[0].env, pod.spec.containers[0].env) &&
        pod.metadata.annotations?.['projectpoutine.station-replacement'] === pins.replacementScope &&
        template.spec.containers[0].env.every(entry => !/^V2_CALLBACK_(CALL_LATER|PLATFORM_PREFLIGHT|NO_ANSWER)/.test(entry.name)) &&
        voice.length === 1 && voice[0].metadata.uid === (rekeyed ? pins.podUID : pins.deliveryVoiceUID) && !voice[0].metadata.deletionTimestamp &&
        (!rekeyed || (voice[0].metadata.ownerReferences[0].uid === pins.replicaSetUID &&
            voice[0].metadata.annotations?.['projectpoutine.station-no-answer-candidate'] === pins.candidateScope)) &&
        voice[0].status.containerStatuses?.length === (rekeyed || pins !== prior ? 27 : 24) &&
        (rekeyed || pins === prior || (voice[0].metadata.uid !== pins.preparedVoicePod &&
            voice[0].metadata.ownerReferences[0].uid === pins.deliveryVoiceReplicaSet &&
            voice[0].metadata.annotations?.['projectpoutine.station-no-answer-candidate'] === previous.candidateScope)) &&
        voice[0].status.containerStatuses.every(state => state.ready && state.imageID === (rekeyed ? pins.voice : pins.predecessorVoiceImage)) &&
        route.data.generation === pins.binding && route.data.browserEnabled === 'true' && route.data.mediaEnabled === 'true');
    const replica = json('get', 'replicaset', pod.metadata.ownerReferences[0].name);
    check(replica.metadata.uid === pod.metadata.ownerReferences[0].uid && replica.metadata.ownerReferences[0].uid === deploymentUID);
    if (retry) check(sql(`SELECT count(*)=1 FROM v2_voice.callback_333_10_live_intake k
        JOIN v2_voice.callback_station_runtimes r USING (tenant_id,runtime_id)
        JOIN v2_voice.callback_local_no_answer_actor_ownership o USING (tenant_id,runtime_id,attempt_id)
        WHERE k.tenant_id='${previous.tenant}' AND k.runtime_id='${previous.runtime}'
          AND r.retired_at=r.drained_at AND o.closed_at IS NOT NULL;`) === 't');
    check(sql(`SELECT (SELECT system_identifier FROM pg_control_system())=7714077369538420775
      AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
      AND (SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained)=1
      AND EXISTS(SELECT FROM v2_voice.bindings WHERE (tenant_id,queue_id,generation)=('${pins.tenant}','${pins.queue}','${pins.binding}') AND enabled AND NOT drained)
      AND EXISTS(SELECT FROM v2_voice.callback_333_06_no_answer_release WHERE version=1 AND installed AND NOT commissioned
        AND (tenant,binding,runtime)=('${prior.tenant}','${prior.binding}','${prior.runtime}'))
      ${pins === prior ? '' : `AND EXISTS (SELECT FROM v2_voice.callback_333_06_live_commission c
          JOIN v2_voice.callback_station_runtimes r USING (tenant_id,runtime_id)
          WHERE c.tenant_id='${prior.tenant}' AND c.runtime_id='${prior.runtime}' AND c.not_after<clock_timestamp()
          AND r.retired_at IS NOT NULL AND r.drained_at IS NOT NULL)
        AND NOT EXISTS (SELECT FROM v2_voice.callback_333_06_live_intake)
        AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership WHERE closed_at IS NULL OR tenant_id='${pins.tenant}')
        AND to_regclass('v2_voice.callback_333_${retry ? '11' : '07'}_live_commission') IS NULL`}
      AND NOT EXISTS(SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected') OR tenant_id='${pins.tenant}')
      AND NOT EXISTS(SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
      AND NOT EXISTS(SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
      AND NOT EXISTS(SELECT FROM v2_voice.calls WHERE state<>'closed')
      AND NOT EXISTS(SELECT FROM v2_voice.callback_local_no_answer_receipt_registry WHERE enabled OR tenant_id='${pins.tenant}')
      AND NOT EXISTS(SELECT FROM v2_voice.callback_local_no_answer_apply_registry WHERE enabled OR tenant_id='${pins.tenant}');`) === 't');
    const roleReadback = JSON.parse(sql(`SELECT json_agg(json_build_object('role',a.rolname,'canLogin',a.rolcanlogin,
      'hasPassword',a.rolpassword IS NOT NULL,'elevated',a.rolsuper OR a.rolcreatedb OR a.rolcreaterole OR a.rolinherit OR a.rolreplication OR a.rolbypassrls,
      'memberships',(SELECT count(*) FROM pg_auth_members m WHERE a.oid IN (m.roleid,m.member)),
      'sessions',(SELECT count(*) FROM pg_stat_activity s WHERE s.usesysid=a.oid)))
      FROM pg_authid a WHERE a.rolname IN (${roles.map(role => `'${role}'`).join(',')});`));
    return { deployment, template, route, roleReadback, voicePod: voice[0].metadata.uid };
}

function createResource(resource, preview) {
    const kind = resource.kind.toLowerCase();
    const absent = kube(['get', kind, resource.metadata.name, '--ignore-not-found', '-o', 'name']);
    check(!absent, 'A scoped 06 receiver resource already exists.');
    const args = ['create', ...(preview ? ['--dry-run=server'] : []), '-f', '-', '-o', 'jsonpath={.metadata.uid}'];
    const uid = kube(args, JSON.stringify(resource));
    if (!preview) {
        check(uuid.test(uid), 'The exact immutable 06 receiver object was not acknowledged.');
        const installed = json('get', kind, resource.metadata.name);
        const expectedData = { ...resource.data };
        for (const [key, value] of Object.entries(resource.stringData ?? {})) {
            expectedData[key] = Buffer.from(value).toString('base64');
        }
        check(installed.metadata.uid === uid && installed.immutable === true && !installed.metadata.deletionTimestamp &&
            isDeepStrictEqual(installed.metadata.labels, resource.metadata.labels) &&
            isDeepStrictEqual(installed.data, expectedData), 'The staged immutable 06 receiver object changed.');
    }
    return uid;
}

function receiverInputs() {
    const ingress = kube(['get', 'secret', 'voice-ingress-server', '-o', 'jsonpath={.data.ca\\.crt}|{.data.tls\\.crt}']).split('|');
    check(ingress.length === 2 && ingress.every(Boolean));
    return { ingressCA: ingress[0], ingressLeaf: ingress[1] };
}

function run(apply) {
    const original = inspectBoundary();
    const { ingressCA, ingressLeaf } = receiverInputs();
    const pki = JSON.parse(command('go.exe', ['run', '-buildvcs=false', './cmd/callbackstationpki', 'no-answer'],
        JSON.stringify({ ca: ingressCA, leaf: ingressLeaf }), 90000));
    const passwords = Object.fromEntries(['station', 'recipient', 'apply'].map(lane => [lane, randomBytes(32).toString('hex')]));
    const plan = renderInstalledNoAnswerReceiver({ enabled: true, stageApplyCredential: true, platformTemplate: original.template,
        pki, ingressCA, ingressLeaf, roleReadback: original.roleReadback, passwords }, pins.replacementScope);
    check(plan.resources.length === 7 &&
        plan.template.spec.containers[0].env.find(entry => entry.name === 'V2_CALLBACK_NO_ANSWER_APPLY_ENABLED')?.value === 'false');
    for (const resource of plan.resources) createResource(resource, true);
    const health = inspectBoundary();
    check(health.deployment.metadata.resourceVersion === original.deployment.metadata.resourceVersion &&
        health.route.metadata.resourceVersion === original.route.metadata.resourceVersion && health.voicePod === original.voicePod);
    if (!apply) return { scope: pins.replacementScope, action: 'preview', resources: plan.resources.map(resource => resource.metadata.name) };
    const resources = Object.fromEntries(plan.resources.map(resource => [resource.metadata.name, createResource(resource, false)]));
    const after = inspectBoundary();
    check(after.deployment.metadata.resourceVersion === original.deployment.metadata.resourceVersion &&
        after.route.metadata.resourceVersion === original.route.metadata.resourceVersion && after.voicePod === original.voicePod);
    return { scope: pins.replacementScope, action: 'staged', resources,
        leafs: Object.fromEntries(Object.entries(pki.groups['no-answer'].identities).map(([lane, identity]) => [lane, identity.clientSha256])),
        preflightTemplateSHA256: createHash('sha256').update(JSON.stringify(original.template)).digest('hex') };
}

function receiverWithStagedCredentials(install, enableApply) {
    const original = inspectBoundary({ allowRekeyedVoice: true });
    check(original.voicePod === pins.podUID && uuid.test(pins.receiverCAUID) &&
        /^docker\.io\/projectpoutine-v2\/platform@sha256:[a-f0-9]{64}$/.test(pins.acceptancePlatformImage) &&
        pins.acceptancePlatformImage !== pins.platform, 'Expected the exact rebuilt Platform, rekeyed Voice and staged receiver trust.');
    const scopeLabel = 'projectpoutine.callback-replacement';
    const validate = (resource, uid, purpose) => check(resource.metadata.uid === uid && resource.immutable === true &&
        !resource.metadata.deletionTimestamp && resource.metadata.labels?.[scopeLabel] === pins.replacementScope &&
        resource.metadata.labels?.['projectpoutine.callback-tenant'] === pins.tenant &&
        resource.metadata.labels?.['projectpoutine.callback-purpose'] === purpose);
    const ca = json('get', 'configmap', `callback-station-no-answer-ca-${pins.replacementScope}`);
    validate(ca, pins.receiverCAUID, 'no-answer-client-ca');
    const identities = {};
    const passwords = {};
    for (const [index, lane] of ['station', 'recipient', 'apply'].entries()) {
        const tls = json('get', 'secret', `callback-station-delivery-${pins.deliveryCredentialScope}-no-answer-${lane}`);
        const db = json('get', 'secret', `callback-station-no-answer-${lane}-db-${pins.replacementScope}`);
        validate(tls, pins[lane + 'TLSSecretUID'], `no-answer-${lane}`);
        validate(db, pins[lane + 'DSNSecretUID'], `no-answer-${lane}-db`);
        const fingerprint = createHash('sha256').update(new X509Certificate(Buffer.from(tls.data['tls.crt'], 'base64')).raw).digest('hex');
        check(fingerprint === pins[lane + 'Leaf'] && Object.keys(db.data).length === 1);
        identities[lane] = { tls: tls.data, clientSha256: fingerprint };
        const dsn = new RegExp(`^postgres://${roles[index]}:([a-f0-9]{64})@postgres\\.${namespace}\\.svc\\.cluster\\.local:5432/poutine_v2\\?sslmode=disable$`)
            .exec(Buffer.from(db.data.dsn, 'base64').toString('ascii'));
        check(dsn, 'The exact isolated receiver credential identity changed.');
        passwords[lane] = dsn[1];
    }
    const pki = { serverSha256: pins.workerServerSHA256, groups: { 'no-answer': { issuer: ca.data['client-ca.crt'], identities } } };
    const plan = renderInstalledNoAnswerReceiver({ enabled: true, enableApply, stageApplyCredential: true, platformTemplate: original.template,
        pki, ...receiverInputs(), roleReadback: original.roleReadback, passwords }, pins.replacementScope);
    plan.template.spec.containers[0].image = pins.acceptancePlatformImage;
    const patch = JSON.stringify([
        { op: 'test', path: '/metadata/uid', value: deploymentUID },
        { op: 'test', path: '/metadata/resourceVersion', value: original.deployment.metadata.resourceVersion },
        { op: 'test', path: '/spec/template', value: original.template },
        { op: 'replace', path: '/spec/template', value: plan.template },
    ]);
    check(Buffer.byteLength(patch) <= 64 * 1024, 'The no-answer receiver template exceeded the bounded patch size.');
    const work = mkdtempSync(resolve(tmpdir(), 'callback-333-receipt-patch-'));
    const patchFile = resolve(work, 'deployment.json');
    try {
        writeFileSync(patchFile, patch, { mode: 0o600, flag: 'wx' });
        const patchArgs = ['patch', 'deployment', 'platform-tenant', '--type=json', '--patch-file', patchFile, '-o', 'json'];
        const admitted = JSON.parse(kube([...patchArgs, '--dry-run=server']));
        check(isDeepStrictEqual(admitted.spec.template, plan.template), 'The exact receiver Platform template did not match server admission.');
        if (!install) return { scope: pins.replacementScope, action: 'receipt-preview', applyEnabled: enableApply };
        const rollout = () => command(kubePath, [...flags, 'rollout', 'status', 'deployment/platform-tenant', '--timeout=120s'], undefined, 130000);
        try {
            const installed = JSON.parse(kube(patchArgs));
            check(isDeepStrictEqual(installed.spec.template, plan.template));
            rollout();
            // rollout status can return while the original pod is still terminating.
            const readPods = () => json('get', 'pods', '-l', 'app.kubernetes.io/name=platform-tenant').items;
            let members = readPods();
            const cutoff = Date.now() + 30000;
            while (members.length === 2 && members.some(item => item.metadata.uid === pins.platformPod &&
                item.metadata.deletionTimestamp) && Date.now() < cutoff) {
                Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, 500);
                members = readPods();
            }
            const [pod, ...others] = members;
            check(!others.length && pod.metadata.uid !== pins.platformPod && pod.status.containerStatuses[0].ready &&
                pod.status.containerStatuses[0].imageID === pins.acceptancePlatformImage && isDeepStrictEqual(pod.spec.containers[0].env, plan.template.spec.containers[0].env));
            return { scope: pins.replacementScope, action: 'receipt-enabled', applyEnabled: enableApply, platformPod: pod.metadata.uid,
                platformReplicaSet: pod.metadata.ownerReferences[0].uid };
        } catch (error) {
            const current = json('get','deployment','platform-tenant');
            check(current.metadata.uid === deploymentUID && (isDeepStrictEqual(current.spec.template,plan.template) ||
                isDeepStrictEqual(current.spec.template,original.template)), 'The receiver Deployment left its verified recovery boundary.');
            if (isDeepStrictEqual(current.spec.template,plan.template)) {
                writeFileSync(patchFile,JSON.stringify([
                    { op: 'test', path: '/metadata/uid', value: deploymentUID },
                    { op: 'test', path: '/metadata/resourceVersion', value: current.metadata.resourceVersion },
                    { op: 'test', path: '/spec/template', value: plan.template },
                    { op: 'replace', path: '/spec/template', value: original.template },
                ]));
                check(isDeepStrictEqual(JSON.parse(kube(patchArgs)).spec.template,original.template));
                rollout();
            }
            throw error;
        }
    } finally {
        rmSync(patchFile, { force: true });
        rmdirSync(work);
    }
}

if (require.main === module) {
    const args = process.argv.slice(2);
    try {
        const [mode, scope = '333dec1606'] = args;
        pins = installedProfile(scope);
        const receivers = ['--preview-receipts','--enable-receipts','--preview-receipts-with-applier','--enable-receipts-with-applier'];
        check(args.length <= 2 && ['--preview','--stage-credentials',...receivers].includes(mode),
            'Choose an explicit no-answer receiver stage.');
        const result = receivers.includes(mode)
            ? receiverWithStagedCredentials(mode.startsWith('--enable-'),mode.endsWith('-with-applier')) : run(mode === '--stage-credentials');
        process.stdout.write(JSON.stringify(result) + '\n');
    } catch (error) {
        process.stderr.write(error.message + '\n');
        process.exitCode = 1;
    }
}
