'use strict';

const { createHash, createPrivateKey, X509Certificate } = require('node:crypto');
const { installedProfile } = require('./Callback333NoAnswerProfile.cjs');

const namespace = 'projectpoutine-v2';
const platformImage = 'docker.io/projectpoutine-v2/platform@sha256:27331b14f66a6c6e6defda2678ea718f3e0a54b7647ea59f07eea4c09400940a';
const prefix = 'V2_CALLBACK_NO_ANSWER_';
const caMount = '/etc/callback-no-answer-client';
const lanes = Object.entries({
    station: 'v2_callback_no_answer_station_report',
    recipient: 'v2_callback_no_answer_recipient_report',
    apply: 'v2_callback_no_answer_apply',
});
const sha = /^(?!0{64}$)[a-f0-9]{64}$/;
const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const clientAuth = '1.3.6.1.5.5.7.3.2';
const ingressHost = `voice-ingress.${namespace}.svc.cluster.local`;

function fingerprint(bytes) {
    return createHash('sha256').update(bytes).digest('hex');
}

function singleCertificate(pem) {
    if (typeof pem !== 'string' || !/^-----BEGIN CERTIFICATE-----\r?\n(?:[A-Za-z0-9+/=]+\r?\n)+-----END CERTIFICATE-----\r?\n?$/.test(pem)) {
        throw new Error('Expected exactly one no-answer certificate.');
    }
    const certificate = new X509Certificate(pem);
    if (!(Date.parse(certificate.validFrom) <= Date.now() && Date.now() < Date.parse(certificate.validTo))) {
        throw new Error('The no-answer certificate is outside its original lifetime.');
    }
    return certificate;
}

function decodePEM(base64) {
    const decoded = typeof base64 === 'string' && Buffer.from(base64, 'base64');
    if (!decoded?.length || decoded.toString('base64') !== base64) throw new Error('Invalid no-answer PKI encoding.');
    return decoded.toString('ascii');
}

function resource(scope, kind, name, purpose, tenant, fields) {
    return {
        apiVersion: 'v1', kind,
        metadata: { name, namespace, labels: { 'projectpoutine.version': 'v2', 'projectpoutine.callback-replacement': scope,
            'projectpoutine.callback-tenant': tenant, 'projectpoutine.callback-purpose': purpose } },
        immutable: true, ...fields,
    };
}

// This renderer takes fresh, separately collected scope and role evidence. It never invokes Kubernetes or PostgreSQL.
function renderNoAnswerReceiverPlan(input, pins) {
    const { enabled = false, enableApply = false, stageApplyCredential = false, platformTemplate, pki, ingressCA, ingressLeaf,
        roleReadback, passwords } = input;
    if (enabled === false && enableApply === false && stageApplyCredential === false) return { template: platformTemplate, resources: [] };
    const scope = pins?.candidateScope;
    if (enabled !== true || typeof enableApply !== 'boolean' || typeof stageApplyCredential !== 'boolean' || !['333dec1606','333dec1607','333dec1608','333dec1609','333dec1610','333dec1611'].includes(scope) ||
        ![pins.tenant, pins.runtime].every(value => typeof value === 'string' && uuid.test(value)) ||
        !/^[a-f0-9]{10}$/.test(pins.deliveryCredentialScope ?? '') || !sha.test(pins.workerServerSHA256 ?? '')) {
        throw new Error('The installed no-answer receiver does not have exact commissioned 06 pins.');
    }

    const template = structuredClone(platformTemplate);
    const platform = template?.spec?.containers?.[0];
    if (template?.metadata?.annotations?.['projectpoutine.station-replacement'] !== scope ||
        template.metadata.labels?.['projectpoutine.version'] !== 'v2' ||
        template.metadata.labels?.['app.kubernetes.io/name'] !== 'platform-tenant' ||
        template.spec.containers.length !== 1 || platform?.name !== 'platform' || platform.image !== platformImage ||
        platform.imagePullPolicy !== 'Never' || platform.envFrom?.length || !Array.isArray(platform.env) ||
        platform.env.some(entry => typeof entry.name !== 'string' || entry.name.startsWith(prefix)) ||
        Object.entries({ V2_CALLBACK_PHYSICAL_OWNER_PROFILE: 'installed-local',
            V2_CALLBACK_PHYSICAL_DELIVERY_TENANT: pins.tenant, V2_CALLBACK_PHYSICAL_DELIVERY_RUNTIME: pins.runtime,
        }).some(([name, value]) => {
            const entries = platform.env.filter(entry => entry.name === name);
            return entries.length !== 1 || entries[0].valueFrom || entries[0].value !== value;
        })) {
        throw new Error('Expected the exact feature-off installed 06 physical owner template.');
    }

    const configuredLanes = lanes.filter(([lane]) => lane !== 'apply' || enableApply || stageApplyCredential);
    if (!Array.isArray(roleReadback) || roleReadback.length !== lanes.length || lanes.some(([, role]) => {
        const rows = roleReadback.filter(row => row.role === role);
        return rows.length !== 1 || rows[0].canLogin !== false || rows[0].hasPassword !== false ||
            rows[0].sessions !== 0 || rows[0].memberships !== 0 || rows[0].elevated !== false;
    }) || !passwords || Object.keys(passwords).length !== configuredLanes.length ||
        configuredLanes.some(([lane]) => typeof passwords[lane] !== 'string' || !sha.test(passwords[lane])) ||
        new Set(Object.values(passwords)).size !== configuredLanes.length) {
        throw new Error('No-answer receiver lanes require sealed roles and separate fresh database credentials.');
    }

    const group = pki?.groups?.['no-answer'];
    if (!group || Object.keys(pki.groups).length !== 1 || Object.keys(group.identities ?? {}).length !== lanes.length ||
        pki.serverSha256 !== pins.workerServerSHA256) throw new Error('Unexpected no-answer PKI bundle or ingress pin.');
    const serverCA = singleCertificate(decodePEM(ingressCA));
    const server = singleCertificate(decodePEM(ingressLeaf));
    const issuer = singleCertificate(group.issuer);
    if (!serverCA.ca || server.ca || !server.checkIssued(serverCA) || !server.verify(serverCA.publicKey) ||
        server.checkHost(ingressHost, { subject: 'never', wildcards: false }) !== ingressHost ||
        fingerprint(server.raw) !== pins.workerServerSHA256) throw new Error('The original no-answer ingress trust or leaf pin changed.');
    if (!issuer.ca || !issuer.checkIssued(issuer) || !issuer.verify(issuer.publicKey) ||
        issuer.keyUsage?.length !== 1 || issuer.keyUsage[0] !== clientAuth) {
        throw new Error('Expected one dedicated client-only no-answer root.');
    }
    const keyHash = cert => fingerprint(cert.publicKey.export({ type: 'spki', format: 'der' }));
    const keys = new Set([keyHash(serverCA), keyHash(server), keyHash(issuer)]);
    if (keys.size !== 3) throw new Error('The no-answer client issuer reused ingress authority.');

    const caName = `callback-station-no-answer-ca-${scope}`;
    const resources = [resource(scope, 'ConfigMap', caName, 'no-answer-client-ca', pins.tenant, { data: { 'client-ca.crt': group.issuer } })];
    platform.env.push(
        { name: `${prefix}RECEIPT_PROFILE`, value: 'installed-local' },
        { name: `${prefix}RECEIPT_CLIENT_CA`, value: `${caMount}/client-ca.crt` },
        { name: `${prefix}APPLY_ENABLED`, value: String(enableApply) },
    );
    for (const [lane, dbRole] of lanes) {
        const identity = group.identities[lane];
        const tls = identity?.tls;
        if (!tls || Object.keys(tls).length !== 3 || tls['ca.crt'] !== ingressCA) throw new Error('Unexpected no-answer actor trust files.');
        const leaf = singleCertificate(decodePEM(tls['tls.crt']));
        const purpose = `callback-no-answer-${lane}.projectpoutine-v2.internal`;
        const key = keyHash(leaf);
        if (leaf.ca || !leaf.checkIssued(issuer) || !leaf.verify(issuer.publicKey) || leaf.subject !== `CN=${purpose}` ||
            leaf.subjectAltName !== `DNS:${purpose}` || leaf.keyUsage?.length !== 1 || leaf.keyUsage[0] !== clientAuth ||
            !leaf.checkPrivateKey(createPrivateKey(decodePEM(tls['tls.key']))) || keys.has(key) ||
            identity.clientSha256 !== fingerprint(leaf.raw)) {
            throw new Error('No-answer actor leaf does not match its exact isolated purpose and key.');
        }
        keys.add(key);
        resources.push(resource(scope, 'Secret', `callback-station-delivery-${pins.deliveryCredentialScope}-no-answer-${lane}`,
            `no-answer-${lane}`, pins.tenant, { type: 'Opaque', data: { ...tls } }));
        if (lane === 'apply' && !enableApply && !stageApplyCredential) continue;
        const secret = `callback-station-no-answer-${lane}-db-${scope}`;
        const env = `${prefix}RECEIPT_${lane.toUpperCase()}`;
        const dsn = `postgres://${dbRole}:${passwords[lane]}@postgres.${namespace}.svc.cluster.local:5432/poutine_v2?sslmode=disable`;
        resources.push(resource(scope, 'Secret', secret, `no-answer-${lane}-db`, pins.tenant, { type: 'Opaque', stringData: { dsn } }));
        if (lane === 'apply' && !enableApply) continue;
        platform.env.push({ name: `${env}_LEAF_SHA256`, value: identity.clientSha256 },
            { name: `${env}_DB`, valueFrom: { secretKeyRef: { name: secret, key: 'dsn', optional: false } } });
    }
    if ((template.spec.volumes ?? []).some(entry => entry.name === caName) ||
        (platform.volumeMounts ?? []).some(entry => entry.name === caName || entry.mountPath === caMount)) {
        throw new Error('The no-answer CA has an existing mount.');
    }
    template.spec.volumes = [...(template.spec.volumes ?? []), { name: caName, configMap: {
        name: caName, optional: false, defaultMode: 0o644, items: [{ key: 'client-ca.crt', path: 'client-ca.crt' }],
    } }];
    platform.volumeMounts = [...(platform.volumeMounts ?? []), { name: caName, mountPath: caMount, readOnly: true }];
    return { template, resources };
}

function renderInstalledNoAnswerReceiver(input, scope = '333dec1606') {
    return renderNoAnswerReceiverPlan(input, installedProfile(scope));
}

module.exports = { renderInstalledNoAnswerReceiver, renderNoAnswerReceiverPlan };
