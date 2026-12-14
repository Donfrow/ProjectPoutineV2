'use strict';

const assert = require('node:assert/strict');
const { randomUUID } = require('node:crypto');
const { test } = require('node:test');
const { publisherPod, terminalInputScript } = require('./Publish-CallbackStationCompletionInputs.cjs');

function fixture() {
    const image = 'docker.io/projectpoutine-v2/voice@sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481';
    const name = 'station-completion-plan-publisher';
    const mount = (name, mountPath, subPath = 'input', readOnly = false) => ({ name, mountPath, subPath, readOnly });
    const volumeMounts = [
        mount('completion-terminal-audit', '/station-physical-terminal-pair-audit/input'),
        mount('completion-report-plan', '/station-physical-terminal-pair-plan/input'),
        mount('completion-end-plan', '/station-physical-end-plan/input'),
        mount('completion-wrap-plan', '/station-wrap-plan', 'private'),
        mount('completion-pickup-plan', '/station-pickup-project-plan', 'private'),
        mount('middle-bridge-plan', '/station-physical-bridge-plan/input'),
        mount('middle-connected-plan', '/station-physical-connected-plan/input'),
        mount('middle-pickup-media-audit', '/station-physical-pickup-audit/input'),
        ...['native','station','recipient'].map(lane => mount(`middle-${lane}-source-id`, `/station-pickup-source-ids/${lane}`, 'private/source-id', true)),
    ];
    const uid = randomUUID();
    const rollout = 'abcdef0123';
    const actor = { name, image, imagePullPolicy: 'Never', volumeMounts,
        securityContext: { runAsNonRoot: true, runAsUser: 65532, runAsGroup: 65532, readOnlyRootFilesystem: true,
            allowPrivilegeEscalation: false, capabilities: { drop: ['ALL'] } } };
    const pod = {
        metadata: { name: 'voice-switch-1234-abcd', uid, namespace: 'projectpoutine-v2',
            labels: { 'projectpoutine.version': 'v2', 'app.kubernetes.io/name': 'voice-switch' },
            annotations: { 'projectpoutine.station-physical-rollout': rollout } },
        spec: { nodeName: 'k3d-projectpoutine-v2-dev-server-0', automountServiceAccountToken: false, enableServiceLinks: false,
            securityContext: { fsGroup: 65532, seccompProfile: { type: 'RuntimeDefault' } }, containers: [actor],
            volumes: volumeMounts.map(({ name }) => ({ name, emptyDir: { medium: 'Memory', sizeLimit: '1Mi' } })) },
        status: { containerStatuses: [{ name, imageID: image, ready: true }] },
    };
    return { pods: { items: [pod] }, pod, uid, rollout, actor };
}

test('requires exact completion Pod UID, rollout, Ready image, and plan-only mounts', () => {
    const { pods, pod, uid, rollout, actor } = fixture();
    assert.equal(publisherPod(pods, uid, rollout), pod.metadata.name);
    assert.throws(() => publisherPod(pods, randomUUID(), rollout), /boundary/);
    assert.throws(() => publisherPod(pods, uid, 'a'.repeat(10)), /boundary/);
    for (const change of [
        ({ pod }) => { pod.status.containerStatuses[0].imageID = 'other'; },
        ({ actor }) => { actor.image = 'other'; },
        ({ actor }) => { actor.volumeMounts[0].readOnly = true; },
        ({ actor }) => { actor.volumeMounts[1].subPath = 'different'; },
        ({ actor }) => { actor.volumeMounts[2].name = 'persisted-end-spool'; },
        ({ pod }) => { pod.spec.volumes[0].persistentVolumeClaim = { claimName: 'foreign' }; },
        ({ actor }) => { actor.env = [{ name: 'ESL_PASSWORD', value: 'not-available' }]; },
    ]) {
        const sample = fixture();
        change(sample);
        assert.throws(() => publisherPod(sample.pods, sample.uid, sample.rollout), /boundary/);
    }
});

test('passes both original wire artifacts over stdin and rejects oversized inputs', () => {
    const reporterScope = '{"pickup":{"revision":9007199254740993}}';
    const writerAudit = '{"bridge":{"bridgeSequence":9223372036854775807}}';
    const script = terminalInputScript({ reporterScope, writerAudit }, 1797188400000);
    const encoded = script.split("<<'TERMINAL_INPUT'\n")[1].split('\n');
    assert.equal(Buffer.from(encoded[0], 'base64').toString(), reporterScope);
    assert.equal(Buffer.from(encoded[1], 'base64').toString(), writerAudit);
    assert.throws(() => terminalInputScript({ reporterScope: 'x'.repeat(2049), writerAudit }, 1797188400000), /publication bounds/);
});
