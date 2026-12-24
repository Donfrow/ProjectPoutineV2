'use strict';

const { spawn, spawnSync } = require('node:child_process');
const { randomBytes, randomUUID } = require('node:crypto');
const { readFileSync } = require('node:fs');
const { request } = require('node:https');
const { resolve } = require('node:path');
const { checkServerIdentity } = require('node:tls');

const namespace = 'projectpoutine-v2';
const context = 'k3d-projectpoutine-v2-dev';
const installation = resolve(__dirname, '../../bin/projectpoutine-v2');
const kubeFlags = ['--kubeconfig', resolve(installation, 'kubeconfig.yaml'), '--context', context, '-n', namespace];
const originalSecret = 'callback332-acceptance-login';
const labels = { 'projectpoutine.version': 'v2', 'projectpoutine.acceptance': 'callback332' };
const uuid = /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const children = new Set();
const sessions = new Map();

function verify(condition, message) {
    if (!condition) throw new Error(message);
}

function options(args) {
    if (args.length === 0) return { secretName: originalSecret, secretLabels: labels };
    const [flag, replacementScope, ...rest] = args;
    verify(flag === '--replacement-scope' && typeof replacementScope === 'string' &&
        replacementScope.length === 10 && /^[a-f0-9]{10}$/.test(replacementScope),
    'Use --replacement-scope followed by exactly ten lowercase hex characters.');
    const result = { replacementScope, secretName: originalSecret + '-' + replacementScope,
        secretLabels: { ...labels, 'projectpoutine.callback-replacement': replacementScope } };
    for (let index = 0; index < rest.length; index++) {
        if (rest[index] === '--preview' && !result.preview) result.preview = true;
        else if (rest[index] === '--platform-canary' && !result.canary) result.canary = true;
        else if (rest[index] === '--expected-secret-uid' && !result.expectedUID && index + 1 < rest.length) {
            result.expectedUID = identifier(rest[++index], 'replacement credential Secret UID');
        } else throw new Error('Unexpected replacement acceptance option.');
    }
    verify(!result.canary || (!result.preview && replacementScope === '333dec1601' &&
        result.expectedUID === '51e3058c-3888-4267-8bf2-8f97a3913369'), 'Expected the commissioned 3.33 Platform canary scope.');
    return result;
}

function kube(args, { input, absent = false } = {}) {
    const result = spawnSync('kubectl', [...kubeFlags, '--request-timeout=10s', ...args], {
        input, encoding: 'utf8', timeout: 12000, windowsHide: true, maxBuffer: 2 << 20,
    });
    if (absent && result.status === 0 && result.stdout.trim() === '') return null;
    verify(result.status === 0, `Local V2 Kubernetes ${args[0]} ${args[1]} failed.`);
    return result.stdout.trim();
}

function verifyInstallation() {
    verify(kube(['config', 'current-context']) === context, 'Unexpected local Kubernetes context.');
    verify(kube(['config', 'view', '--minify', '-o', 'jsonpath={.clusters[0].cluster.server}']) ===
        'https://127.0.0.1:26472', 'Unexpected local Kubernetes API endpoint.');
    const targetNamespace = JSON.parse(kube(['get', 'namespace', namespace, '-o', 'json']));
    verify(targetNamespace.metadata.labels['projectpoutine.version'] === 'v2', 'Unexpected namespace version.');
    for (const name of ['platform-system', 'platform-tenant']) {
        const service = JSON.parse(kube(['get', 'service', name, '-o', 'json']));
        const deployment = JSON.parse(kube(['get', 'deployment', name, '-o', 'json']));
        verify(service.metadata.labels['projectpoutine.version'] === 'v2' &&
            deployment.metadata.labels['projectpoutine.version'] === 'v2' && deployment.status.readyReplicas === 1 &&
            service.spec.type === 'ClusterIP' && !service.spec.externalIPs?.length &&
            service.spec.selector['app.kubernetes.io/name'] === name &&
            service.spec.ports.length === 1 && service.spec.ports[0].port === 8443 && !service.spec.ports[0].nodePort,
        `Unexpected private V2 deployment or service for ${name}.`);
    }
}

function originalCredentialIdentity() {
    const fields = kube(['get', 'secret', originalSecret, '-o',
        'jsonpath={.metadata.uid}|{.metadata.resourceVersion}|{.metadata.namespace}|{.immutable}|{.type}|{.metadata.labels.projectpoutine\\.version}|{.metadata.labels.projectpoutine\\.acceptance}']).split('|');
    verify(fields.length === 7 && uuid.test(fields[0]) && /^[0-9]+$/.test(fields[1]) &&
        fields.slice(2).join('|') === namespace + '|true|Opaque|v2|callback332',
    'The original immutable acceptance credential Secret identity did not match.');
    return fields.slice(0, 2).join('|');
}

function readCredentials(scope) {
    const content = kube(['get', 'secret', scope.secretName, '--ignore-not-found', '-o', 'json'], { absent: true });
    if (content === null) return null;
    let secret;
    try {
        secret = JSON.parse(content);
    } catch {
        throw new Error('Invalid acceptance credential Secret response.');
    }
    verify(secret.metadata.namespace === namespace && secret.metadata.name === scope.secretName && !secret.metadata.deletionTimestamp &&
        uuid.test(secret.metadata.uid) && secret.immutable === true && secret.type === 'Opaque' &&
        Object.entries(scope.secretLabels).every(([key, value]) => secret.metadata.labels?.[key] === value),
    'Existing acceptance credential Secret has an unexpected identity.');
    const credentials = Object.fromEntries(Object.entries(secret.data).map(([key, value]) =>
        [key, Buffer.from(value, 'base64').toString('ascii')]));
    verify(/^callback332-[a-f0-9]{20}$/.test(credentials.tenantSlug) &&
        (!scope.replacementScope || credentials.tenantSlug.startsWith('callback332-' + scope.replacementScope)) &&
        (!scope.replacementScope || Object.keys(credentials).sort().join('|') === 'adminEmail|adminPassword|agentEmail|agentPassword|tenantSlug') &&
        credentials.adminEmail === `admin-${credentials.tenantSlug}@example.invalid` &&
        credentials.agentEmail === `agent-${credentials.tenantSlug}@example.invalid` &&
        /^V2![a-f0-9]{64}$/.test(credentials.adminPassword) && /^V2![a-f0-9]{64}$/.test(credentials.agentPassword) &&
        credentials.adminPassword !== credentials.agentPassword, 'Acceptance credential Secret has an invalid scope.');
    return { ...credentials, uid: secret.metadata.uid };
}

function verifyReplacementCredentials(scope, existing) {
    if (!scope.replacementScope) return;
    if (existing) {
        verify(existing.uid === scope.expectedUID,
            'Replacement credential Secret already exists. Resume only with its explicitly verified UID.');
    } else {
        verify(!scope.expectedUID, 'The expected replacement credential Secret no longer exists.');
    }
}

function ensureCredentials(scope) {
    const existing = readCredentials(scope);
    verifyReplacementCredentials(scope, existing);
    if (existing) return existing;
    const tenantSlug = 'callback332-' + (scope.replacementScope || '') + randomBytes(scope.replacementScope ? 5 : 10).toString('hex');
    const document = {
        apiVersion: 'v1', kind: 'Secret', immutable: true, type: 'Opaque',
        metadata: { name: scope.secretName, namespace, labels: scope.secretLabels },
        stringData: {
            tenantSlug, adminEmail: `admin-${tenantSlug}@example.invalid`, agentEmail: `agent-${tenantSlug}@example.invalid`,
            adminPassword: `V2!${randomBytes(32).toString('hex')}`, agentPassword: `V2!${randomBytes(32).toString('hex')}`,
        },
    };
    let createdUID;
    try {
        createdUID = identifier(kube(['create', '-f', '-', '-o', 'jsonpath={.metadata.uid}'],
            { input: JSON.stringify(document) }), 'created acceptance credential Secret UID');
    } catch (error) {
        if (scope.replacementScope) throw error;
        const created = readCredentials(scope);
        if (created) return created;
        throw error;
    }
    const created = readCredentials(scope);
    verify(created?.uid === createdUID && created.tenantSlug === tenantSlug, 'Acceptance credential Secret did not verify.');
    return created;
}

function openTunnel(service) {
    return new Promise((resolvePort, reject) => {
        const child = spawn('kubectl', [...kubeFlags, 'port-forward', '--address', '127.0.0.1', `service/${service}`, ':8443'],
            { windowsHide: true, stdio: ['ignore', 'pipe', 'pipe'] });
        children.add(child);
        const timer = setTimeout(() => reject(new Error(`Local ${service} HTTPS tunnel timed out.`)), 15000);
        let output = '';
        child.stderr.resume();
        child.stdout.setEncoding('utf8').on('data', text => {
            output = (output + text).slice(-8192);
            const match = /(?:^|\n)Forwarding from 127\.0\.0\.1:([1-9][0-9]*) -> 8443\r?\n/.exec(output);
            if (match) {
                clearTimeout(timer);
                resolvePort(Number(match[1]));
            }
        });
        const fail = () => {
            clearTimeout(timer);
            reject(new Error(`Local ${service} HTTPS tunnel could not be established.`));
        };
        child.once('error', fail);
        child.once('exit', fail);
    });
}

function platform(port, hostname, host, ca) {
    return (path, { value, token, cookie, status = 200, plainNotFound = false } = {}) => new Promise((resolveResponse, reject) => {
        const headers = { Host: host, Accept: 'application/json' };
        const payload = value === undefined ? undefined : JSON.stringify(value);
        if (token) headers.Authorization = `Bearer ${token}`;
        if (cookie) headers.Cookie = cookie;
        if (payload !== undefined) {
            headers.Origin = `https://${host}`;
            headers['Content-Type'] = 'application/json';
            headers['Content-Length'] = Buffer.byteLength(payload);
        }
        const outgoing = request({ host: '127.0.0.1', port, path, method: payload === undefined ? 'GET' : 'POST',
            headers, agent: false, ca, rejectUnauthorized: true, minVersion: 'TLSv1.3',
            signal: AbortSignal.timeout(11000),
            servername: hostname === 'localhost' ? hostname : '',
            checkServerIdentity: (_name, cert) => checkServerIdentity(hostname, cert),
        }, incoming => {
            let response = '';
            incoming.setEncoding('utf8').on('data', chunk => {
                response += chunk;
                if (response.length > (2 << 20)) outgoing.destroy();
            });
            incoming.on('error', () => reject(new Error(`HTTPS response failed for ${path}.`)));
            incoming.on('end', () => {
                if (incoming.statusCode !== status) {
                    reject(new Error(`${path} returned HTTP ${incoming.statusCode}, expected ${status}.`));
                    return;
                }
                if (plainNotFound && status === 404 && response.trim() === '404 page not found') {
                    resolveResponse({ body: null });
                    return;
                }
                try {
                    resolveResponse({ body: response ? JSON.parse(response) : null, cookie: incoming.headers['set-cookie']?.[0] });
                } catch {
                    reject(new Error(`Invalid platform response for ${path}.`));
                }
            });
        });
        outgoing.setTimeout(10000, () => outgoing.destroy());
        outgoing.on('error', error => reject(new Error(`HTTPS request failed for ${path} (${error.code || 'transport'}).`)));
        outgoing.end(payload);
    });
}

function single(items, predicate, name) {
    const matches = (items || []).filter(predicate);
    verify(matches.length <= 1, `Multiple acceptance resources matched ${name}.`);
    return matches[0];
}

function identifier(value, name) {
    verify(typeof value === 'string' && value.length === 36 && uuid.test(value) &&
        value !== '00000000-0000-0000-0000-000000000000', 'Invalid acceptance ' + name + ' identifier.');
    return value;
}

async function main() {
    const scope = options(process.argv.slice(2));
    verifyInstallation();
    const original = scope.replacementScope ? originalCredentialIdentity() : null;
    if (scope.canary) {
        const credentials = readCredentials(scope);
        verifyReplacementCredentials(scope, credentials);
        verify(credentials, 'The commissioned 3.33 canary identity is missing.');
        const port = await openTunnel('platform-tenant');
        const ca = readFileSync(resolve(installation, 'platform-ca.pem'));
        await ordinaryCanary(platform(port, 'localhost', 'localhost:28443', ca), credentials);
        verify(originalCredentialIdentity() === original, 'The previous enrollment identity changed.');
        console.log('Signed-in routing completed one ordinary synthetic item. Call Later stayed disabled.');
        return;
    }
    if (scope.preview) {
        const existing = readCredentials(scope);
        verifyReplacementCredentials(scope, existing);
        console.log(JSON.stringify({ action: 'preview', namespace, replacementScope: scope.replacementScope,
            credentialSecret: scope.secretName, credentialSecretUID: existing?.uid ?? null,
            originalCredentialSecret: originalSecret, originalCredentialSecretUID: original.split('|')[0] }, null, 2));
        return;
    }
    const ca = readFileSync(resolve(installation, 'platform-ca.pem'));
    const [systemPort, tenantPort] = await Promise.all([openTunnel('platform-system'), openTunnel('platform-tenant')]);
    const system = platform(systemPort, '127.0.0.1', '127.0.0.1:28444', ca);
    const tenant = platform(tenantPort, 'localhost', 'localhost:28443', ca);
    await Promise.all([system('/healthz', { status: 204 }), tenant('/healthz', { status: 204 })]);
    const token = Buffer.from(kube(['get', 'secret', 'platform-operator', '-o', 'jsonpath={.data.token}']), 'base64').toString('ascii');
    verify(/^[A-Za-z0-9_-]{64}$/.test(token), 'Invalid installed System operator credential.');
    const { tenantSlug, adminEmail, adminPassword, agentEmail, agentPassword, uid: credentialSecretUID } = ensureCredentials(scope);
    const tenantName = `3.32 acceptance ${tenantSlug}`;
    const tenantResult = (await system('/api/tenants', { token, status: 201, value: {
        slug: tenantSlug, name: tenantName, email: adminEmail, password: adminPassword, displayName: '3.32 Acceptance Admin',
    } })).body;
    const tenantId = identifier(tenantResult.id, 'tenant');
    verify(tenantResult.slug === tenantSlug && tenantResult.name === tenantName, 'System returned an unexpected acceptance tenant.');

    async function login(email, password, role) {
        const { body, cookie } = await tenant('/api/login', { value: { tenant: tenantSlug, email, password } });
        const parts = cookie?.split(';').map(item => item.trim()) || [];
        const prefix = `__Host-poutinev2=${tenantId}.`;
        const scopedCookie = parts[0]?.startsWith(prefix) && /^[A-Za-z0-9_-]{43}$/.test(parts[0].slice(prefix.length));
        if (scopedCookie) sessions.set(parts[0], tenant);
        verify(body.tenantId === tenantId && body.tenantSlug === tenantSlug && body.email === email && body.role === role &&
            scopedCookie && parts.includes('Secure') && parts.includes('HttpOnly') &&
            parts.includes('SameSite=Strict') && parts.includes('Path=/') && !parts.some(item => /^Domain=/i.test(item)),
        `Unexpected acceptance ${role} session.`);
        return { userId: identifier(body.userId, role), cookie: parts[0] };
    }

    const admin = await login(adminEmail, adminPassword, 'admin');
    const api = async (path, value, status) => (await tenant(path, { cookie: admin.cookie, value, status })).body;
    const snapshot = await api('/api/admin');
    const queueName = '3.32 Acceptance Callback Queue';
    const queue = single(snapshot.queues, item => item.name === queueName, 'queue') ||
        await api('/api/admin/queues', { name: queueName }, 201);
    const queueId = identifier(queue.id, 'queue');
    const agent = single(snapshot.agents, item => item.email === agentEmail, 'agent') ||
        await api('/api/admin/agents', { email: agentEmail, password: agentPassword, displayName: '3.32 Acceptance Agent' }, 201);
    const agentId = identifier(agent.id, 'agent');
    await api('/api/admin/members', { queueId, agentId });
    const signedAgent = await login(agentEmail, agentPassword, 'agent');
    verify(signedAgent.userId === agentId, 'Acceptance agent login did not match the configured identity.');
    await tenant('/api/agent/availability', { value: { available: true }, cookie: signedAgent.cookie });

    const dispositionId = 'callback332-complete';
    const dispositionLabel = 'Acceptance callback completed';
    const dispositions = (await api('/api/admin/dispositions')).dispositions;
    const disposition = single(dispositions, item => item.id === dispositionId, 'disposition') ||
        await api('/api/admin/dispositions', { id: dispositionId, label: dispositionLabel }, 201);
    verify(disposition.id === dispositionId && disposition.label === dispositionLabel, 'Unexpected acceptance disposition.');
    const groupName = '3.32 Acceptance Callback Outcomes';
    const groups = (await api('/api/admin/disposition-groups')).groups;
    const group = single(groups, item => item.name === groupName, 'disposition group') ||
        await api('/api/admin/disposition-groups', { name: groupName, memberIds: [dispositionId] }, 201);
    verify(/^dgrp-[a-f0-9]{32}$/.test(group.id) && group.memberIds?.length === 1 && group.memberIds[0] === dispositionId,
        'Unexpected acceptance disposition group.');
    const assignmentPath = `/api/admin/queues/${queueId}/disposition-groups`;
    const assigned = (await api(assignmentPath)).groupIds;
    verify(assigned?.length === 0 || (assigned?.length === 1 && assigned[0] === group.id), 'Unexpected queue disposition assignment.');
    if (assigned.length === 0) await api(assignmentPath, { expectedGroupIds: [], groupIds: [group.id] });

    const workflowName = '3.32 Acceptance Voice Callback';
    const graph = { revision: 'draft', channel: 'voice', role: 'standard', nodes: [
        { id: 'start', kind: 'start', exits: { next: 'menu' } },
        { id: 'menu', kind: 'menu', config: { digit: '1' }, exits: { 'digit:1': 'callback', noInput: 'enqueue', error: 'enqueue' } },
        { id: 'callback', kind: 'callback', config: { queueId }, exits: { failure: 'enqueue' } },
        { id: 'enqueue', kind: 'enqueue', config: { queueId } },
    ] };
    const workflowPath = '/api/admin/workflows';
    const workflow = single((await api(workflowPath)).workflows, item => item.name === workflowName, 'workflow') ||
        await api(workflowPath, { name: workflowName, graph }, 201);
    const workflowId = identifier(workflow.id, 'workflow');
    verify(workflow.head === 1 && [0, 1].includes(workflow.active), 'Unexpected acceptance workflow revision.');
    const workflowDetailPath = `${workflowPath}/${workflowId}`;
    if (workflow.active === 0) {
        await api(`${workflowDetailPath}/publish-voice`, { expectedHead: 1, expectedActive: 0 });
    }
    const published = await api(workflowDetailPath);
    const liveNodes = published.revision?.graph?.nodes;
    verify(published.id === workflowId && published.head === 1 && published.active === 1 && published.revision?.number === 1 &&
        /^[a-f0-9]{64}$/.test(published.revision?.digest) && liveNodes?.length === 4 &&
        liveNodes.some(node => node.kind === 'menu' && node.config?.digit === '1' && node.exits?.['digit:1'] === 'callback') &&
        liveNodes.some(node => node.kind === 'callback' && node.config?.queueId === queueId) &&
        liveNodes.some(node => node.kind === 'enqueue' && node.config?.queueId === queueId),
    'Published workflow did not verify the acceptance callback and queue.');

    await signOut(signedAgent.cookie, tenant);
    await signOut(admin.cookie, tenant);
    if (original) verify(originalCredentialIdentity() === original && readCredentials(scope)?.uid === credentialSecretUID,
        'The original or replacement immutable acceptance Secret changed during provisioning.');
    const replacement = scope.replacementScope ? { replacementScope: scope.replacementScope, credentialSecretUID } : {};
    console.log(JSON.stringify({ namespace, credentialSecret: scope.secretName, ...replacement, tenantSlug, tenantId, adminId: admin.userId,
        agentId, queueId, dispositionId, dispositionGroupId: group.id, workflowId, workflowRevision: published.active,
        workflowDigest: published.revision.digest }, null, 2));
}

async function ordinaryCanary(tenant, credentials) {
    const tenantId = '4a2495a6-a6a1-4d3d-9015-582e245dfd47';
    const queueId = '77b1273a-89be-4ecc-91a3-1bc90167a058';
    const login = async role => {
        const email = credentials[role + 'Email'];
        const { body, cookie } = await tenant('/api/login', { value: {
            tenant: credentials.tenantSlug, email, password: credentials[role + 'Password'],
        } });
        const session = cookie?.split(';')[0];
        verify(session?.startsWith(`__Host-poutinev2=${tenantId}.`) && body.tenantId === tenantId && body.role === role &&
            body.email === email, 'Unexpected signed-in canary scope.');
        sessions.set(session, tenant);
        return session;
    };
    await tenant('/healthz', { status: 204 });
    const admin = await login('admin');
    const agent = await login('agent');
    await tenant('/api/admin', { cookie: agent, status: 403 });
    await tenant('/api/agent/voice/callback/call-later', { cookie: agent, value: {}, status: 404, plainNotFound: true });
    const action = async (name, value = {}) => (await tenant('/api/agent/' + name, { cookie: agent, value })).body;
    verify(!(await action('next')).work, 'Expected an empty synthetic canary queue before intake.');
    const { body: created } = await tenant('/api/admin/interactions', { cookie: admin, status: 201, value: {
        queueId, subject: '3.33 dark Platform ordinary routing canary', externalId: 'callback333-dark-' + randomUUID(),
    } });
    const id = identifier(created.id, 'ordinary canary interaction');
    const offer = (await action('next')).work;
    verify(offer?.id === id && offer.state === 'offered' && !offer.callbackAttemptId, 'Normal Next did not select the exact ordinary intake.');
    const active = (await action('accept', { id, revision: offer.revision })).work;
    verify(active?.id === id && active.state === 'active', 'The original ordinary offer did not become active.');
    const wrap = (await action('wrap', { id, revision: active.revision })).work;
    verify(wrap?.id === id && wrap.state === 'wrap_up', 'The original ordinary interaction did not reach Wrap-up.');
    await action('complete', { id, requestId: randomUUID(), dispositionId: 'callback332-complete', revision: wrap.revision });
    verify(!(await action('next')).work, 'The ordinary completion did not release Agent capacity.');
    await signOut(agent, tenant);
    await signOut(admin, tenant);
}

async function signOut(cookie, tenant) {
    await tenant('/api/logout', { value: {}, cookie });
    sessions.delete(cookie);
}

main().catch(error => {
    console.error(error.message);
    process.exitCode = 1;
}).finally(async () => {
    await Promise.allSettled([...sessions].map(([cookie, tenant]) => signOut(cookie, tenant)));
    for (const child of children) child.kill();
});
