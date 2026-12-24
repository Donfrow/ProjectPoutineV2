'use strict';

const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
const { createHash, X509Certificate } = require('node:crypto');
const { mkdtempSync, readFileSync, rmSync, writeFileSync } = require('node:fs');
const { tmpdir } = require('node:os');
const { join, resolve } = require('node:path');
const { test } = require('node:test');
const { renderInstalledNoAnswerReceiver, renderNoAnswerReceiverPlan } = require('./Callback333NoAnswerReceiver.cjs');
const { installedProfile } = require('./Callback333NoAnswerProfile.cjs');

test('successor forbids archived identities and cross-lane leaf reuse', () => {
    const prior = installedProfile('333dec1606');
    const candidateScope = '333dec1607';
    const fresh = { candidateScope, replacementScope: candidateScope, deliveryCredentialScope: 'afa2967644',
        tenant: 'new tenant', binding: 'new binding', generation: 'new generation', runtime: 'new runtime' };
    const select = changes => installedProfile(candidateScope, { installedNoAnswer333: prior,
        installedNoAnswer333Successor: { ...fresh, ...changes } });
    assert.deepEqual(select({}), fresh);
    for (const key of ['tenant','binding','generation','runtime','deliveryCredentialScope']) {
        assert.throws(() => select({ [key]:prior[key] }), /reuses archived/);
    }
    assert.throws(() => select({ recipientLeaf: prior.stationLeaf }), /reuses archived/);
});

test('installed no-answer defaults off and refuses an uncommissioned activation', () => {
    const platformTemplate = { spec: { containers: [] } };
    assert.deepEqual(renderInstalledNoAnswerReceiver({ platformTemplate }), { template: platformTemplate, resources: [] });
    assert.throws(() => renderNoAnswerReceiverPlan({ enabled: true }, {}), /commissioned 06 pins/);
    assert.throws(() => renderNoAnswerReceiverPlan({ enableApply: true }, {}), /commissioned 06 pins/);
    assert.throws(() => renderNoAnswerReceiverPlan({ enabled: true }, { candidateScope: '333dec1605' }), /commissioned 06 pins/);
});

test('offline PKI renders separated worker trust and scoped receiver lanes', {
    skip: process.env.V2_TEST_NO_ANSWER_PKI !== '1', timeout: 120000,
}, () => {
    const work = mkdtempSync(join(tmpdir(), 'callback-no-answer-pki-'));
    try {
        const openssl = process.env.V2_TEST_OPENSSL_PATH || 'openssl';
        const run = (...args) => execFileSync(openssl, args, { cwd: work, stdio: 'pipe', windowsHide: true });
        const server = 'voice-ingress.projectpoutine-v2.svc.cluster.local';
        run('req', '-new', '-x509', '-newkey', 'rsa:2048', '-nodes', '-keyout', 'ca.key', '-out', 'ca.crt',
            '-days', '1', '-subj', '/CN=Disposable Voice Ingress CA', '-addext', 'basicConstraints=critical,CA:TRUE');
        run('req', '-new', '-newkey', 'rsa:2048', '-nodes', '-keyout', 'server.key', '-out', 'server.csr', '-subj', `/CN=${server}`);
        writeFileSync(join(work, 'server.ext'), `subjectAltName=DNS:${server}\nextendedKeyUsage=serverAuth\n`);
        run('x509', '-req', '-in', 'server.csr', '-CA', 'ca.crt', '-CAkey', 'ca.key', '-CAcreateserial',
            '-out', 'server.crt', '-days', '1', '-extfile', 'server.ext');

        const ca = readFileSync(join(work, 'ca.crt')).toString('base64');
        const leaf = readFileSync(join(work, 'server.crt'));
        const pki = JSON.parse(execFileSync('go', ['run', './cmd/callbackstationpki', 'no-answer'], {
            cwd: resolve(__dirname, '../..'), windowsHide: true, timeout: 90000,
            input: JSON.stringify({ ca, leaf: leaf.toString('base64') }), encoding: 'utf8',
        }));
        const pins = {
            tenant: '33000000-0000-4000-8000-000000000001', runtime: '33000000-0000-4000-8000-000000000002',
            candidateScope: '333dec1606', deliveryCredentialScope: '3a6cb4e201',
            workerServerSHA256: createHash('sha256').update(new X509Certificate(leaf).raw).digest('hex'),
        };
        const platformTemplate = { metadata: { annotations: { 'projectpoutine.station-replacement': pins.candidateScope },
            labels: { 'projectpoutine.version': 'v2', 'app.kubernetes.io/name': 'platform-tenant' } },
        spec: { containers: [{ name: 'platform', imagePullPolicy: 'Never',
            image: 'docker.io/projectpoutine-v2/platform@sha256:27331b14f66a6c6e6defda2678ea718f3e0a54b7647ea59f07eea4c09400940a',
            env: [{ name: 'V2_CALLBACK_PHYSICAL_OWNER_PROFILE', value: 'installed-local' },
                { name: 'V2_CALLBACK_PHYSICAL_DELIVERY_TENANT', value: pins.tenant },
                { name: 'V2_CALLBACK_PHYSICAL_DELIVERY_RUNTIME', value: pins.runtime }],
        }] } };
        const roleReadback = ['station_report', 'recipient_report', 'apply'].map(lane => ({ role: `v2_callback_no_answer_${lane}`,
            canLogin: false, hasPassword: false, sessions: 0, memberships: 0, elevated: false }));
        const passwords = { station: 'a'.repeat(64), recipient: 'b'.repeat(64), apply: 'c'.repeat(64) };
        const input = { enabled: true, enableApply: true, platformTemplate, ingressCA: ca, ingressLeaf: leaf.toString('base64'),
            pki, roleReadback, passwords };
        const rendered = renderNoAnswerReceiverPlan(input, pins);
        const successor = { ...pins, candidateScope: '333dec1607', deliveryCredentialScope: 'b2357faf22' };
        assert.throws(() => renderNoAnswerReceiverPlan(input, successor), /physical owner template/);
        const next = structuredClone(input);
        next.platformTemplate.metadata.annotations['projectpoutine.station-replacement'] = successor.candidateScope;
        const staged = renderNoAnswerReceiverPlan(next, successor);
        assert.equal(staged.resources.length, 7);
        assert.ok(staged.resources.every(item => item.metadata.labels['projectpoutine.callback-replacement'] === successor.candidateScope &&
            !rendered.resources.some(old => old.metadata.name === item.metadata.name)));
        const byKind = kind => rendered.resources.filter(item => item.kind === kind);
        const env = rendered.template.spec.containers[0].env;
        assert.equal(rendered.resources.length, 7);
        assert.ok(rendered.resources.every(item => item.immutable));
        assert.deepEqual(Object.keys(byKind('ConfigMap')[0].data), ['client-ca.crt']);
        assert.equal(byKind('ConfigMap')[0].data['client-ca.crt'], pki.groups['no-answer'].issuer);
        assert.equal(platformTemplate.spec.containers[0].env.length, 3);
        for (const [index, lane] of ['station', 'recipient', 'apply'].entries()) {
            const tls = byKind('Secret').find(item => item.metadata.name.endsWith(`-no-answer-${lane}`));
            const db = byKind('Secret').find(item => item.metadata.name.endsWith(`${lane}-db-333dec1606`));
            assert.deepEqual(Object.keys(tls.data).sort(), ['ca.crt', 'tls.crt', 'tls.key']);
            assert.deepEqual(Object.keys(db.stringData), ['dsn']);
            assert.match(db.stringData.dsn, new RegExp(`^postgres://${roleReadback[index].role}:${passwords[lane]}@postgres\\.`));
            assert.equal(env.find(entry => entry.name === `V2_CALLBACK_NO_ANSWER_RECEIPT_${lane.toUpperCase()}_DB`).valueFrom.secretKeyRef.name,
                db.metadata.name);
        }
        const receiptsOnly = renderNoAnswerReceiverPlan({ ...input, enableApply: false,
            passwords: { station: passwords.station, recipient: passwords.recipient } }, pins);
        assert.equal(receiptsOnly.resources.length, 6);
        assert.ok(receiptsOnly.template.spec.containers[0].env.every(entry => !entry.name.startsWith('V2_CALLBACK_NO_ANSWER_RECEIPT_APPLY_')));
        const stagedApplier = renderNoAnswerReceiverPlan({ ...input, enableApply: false, stageApplyCredential: true }, pins);
        assert.deepEqual(stagedApplier.resources, rendered.resources);
        assert.deepEqual(stagedApplier.template, receiptsOnly.template);
        assert.throws(() => renderNoAnswerReceiverPlan({ ...input, roleReadback: roleReadback.map(role => ({ ...role, canLogin: true })) },
            pins), /sealed roles/);
        assert.throws(() => renderNoAnswerReceiverPlan({ ...input, passwords: { ...passwords, station: passwords.recipient } },
            pins), /separate fresh database/);
        assert.throws(() => renderNoAnswerReceiverPlan({ ...input, ingressLeaf: ca }, pins), /original no-answer ingress trust/);
        const crossPurpose = structuredClone(pki);
        crossPurpose.groups['no-answer'].identities.station = crossPurpose.groups['no-answer'].identities.recipient;
        assert.throws(() => renderNoAnswerReceiverPlan({ ...input, pki: crossPurpose }, pins), /exact isolated purpose/);
    } finally {
        rmSync(work, { recursive: true, force: true });
    }
});
