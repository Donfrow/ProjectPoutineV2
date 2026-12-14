'use strict';

const assert = require('node:assert/strict');
const { once } = require('node:events');
const { PassThrough } = require('node:stream');
const { test } = require('node:test');
const { browserPreparedMarker, parkWitnessPreparedMarker, parkWitnessReleaseMarker, eligibilityPreparedMarker, exactActorCommand,
    readBrowserDiagnostic, readParkWitnessDiagnostic } = require('./CallbackStationInstalledActors.cjs');
const diagnosticImages = require('./CallbackStationDiagnosticImages.json');

async function actorDiagnostic(reader, ...chunks) {
    const stream = new PassThrough();
    const complete = once(stream, 'end');
    const result = reader(stream);
    for (const chunk of chunks) stream.write(chunk);
    assert.equal(result(), undefined, 'an open stream cannot vouch for a complete diagnostic');
    stream.end();
    await complete;
    return result();
}

const diagnostic = (...chunks) => actorDiagnostic(readBrowserDiagnostic, ...chunks);

test('only a completed allowlisted Browser error gives a redacted code', async () => {
    const result = await diagnostic('protected callback browser checkout ', 'was not confirmed\ncommand terminated with exit code 1\n');
    assert.equal(result.code, 'checkout-unconfirmed');
    assert.ok(Number.isInteger(result.elapsedMs) && result.elapsedMs >= 0);
    assert.deepEqual(Object.keys(result), ['code', 'elapsedMs']);
});

test('arbitrary, mixed, and overflowing stderr are withheld', async () => {
    const allowed = 'protected callback browser checkout was not confirmed\n';
    assert.equal(await diagnostic('unexpected text'), undefined);
    assert.equal(await diagnostic(allowed, 'unexpected text'), undefined);
    assert.equal(await diagnostic(allowed, 'command terminated with exit code 1\n', 'unexpected text'), undefined);
    assert.equal(await diagnostic(allowed, 'x'.repeat(512)), undefined);
});

test('the prepared Browser uses one byte-bounded stdin release before executing the pinned binary', () => {
    const uid = 'abd356de-2345-478b-9872-056774548aac';
    const tenant = 'abcdef12-3456-4789-abcd-123456789abc';
    const name = 'station-browser-adapter';
    const pod = { metadata: { uid, name: 'voice-switch-abc-def', labels: { 'projectpoutine.version': 'v2' },
        annotations: { 'projectpoutine.station-physical-rollout': '55555aaaaa' } },
    spec: { nodeName: 'k3d-projectpoutine-v2-dev-server-0', automountServiceAccountToken: false, containers: [{ name,
        image: diagnosticImages.voice, imagePullPolicy: 'Never', securityContext: { runAsUser: 65534, runAsGroup: 65534,
            readOnlyRootFilesystem: true, allowPrivilegeEscalation: false } }] },
    status: { containerStatuses: [{ name, ready: true, imageID: diagnosticImages.voice }] } };
    const command = exactActorCommand(pod, uid, 'browser', Date.now() + 70000, undefined, true, tenant);
    const blob = command.at(-1).match(/printf %s ([A-Za-z0-9+/=]+) \| base64 -d/)[1];
    const body = Buffer.from(blob, 'base64').toString();
    assert.deepEqual(command.slice(0, 7), ['exec', '-i', pod.metadata.name, '-c', name, '--', 'timeout']);
    assert.ok(body.indexOf(diagnosticImages.browserSHA256) < body.indexOf(browserPreparedMarker));
    assert.ok(body.indexOf(browserPreparedMarker) < body.indexOf('wire=$(head -c 281 | base64 -w0)'));
    assert.ok(body.indexOf('id -G') < body.indexOf(browserPreparedMarker));
    assert.ok(body.indexOf('test "$wire"') < body.indexOf('sha256sum "$plan"'));
    assert.ok(body.indexOf('sha256sum "$plan"') < body.indexOf('/opt/freeswitch/bin/browsermedia callback-station'));
    assert.match(body, /"tenant":"abcdef12-3456-4789-abcd-123456789abc"/);
    assert.throws(() => exactActorCommand(pod, uid, 'browser', Date.now() + 70000, undefined, true, tenant + '\n'), /scope changed/);
});

test('prepared failures classify fixed remote outcomes only', async () => {
    assert.equal((await diagnostic('STATION_BROWSER_ACTOR_DENIED binary\ncommand terminated with exit code 1\n')).code, 'remote-binary');
    assert.equal((await diagnostic('command terminated with exit code 1\n')).code, 'remote-command-exit');
    assert.equal(await diagnostic('STATION_BROWSER_ACTOR_DENIED unexpected\n'), undefined);
    assert.equal(await diagnostic('STATION_BROWSER_ACTOR_DENIED binary\nprivate payload\n'), undefined);
});

test('the prepared Park witness receives one exact release, checks its local socket and original cutoff, then executes once', () => {
    const uid = 'abd356de-2345-478b-9872-056774548aac';
    const attempt = 'abcdef12-3456-4789-abcd-123456789abc';
    const name = 'station-witness';
    const pod = { metadata: { uid, name: 'voice-switch-abc-def', labels: { 'projectpoutine.version': 'v2' },
        annotations: { 'projectpoutine.station-physical-rollout': '55555aaaaa' } },
    spec: { nodeName: 'k3d-projectpoutine-v2-dev-server-0', automountServiceAccountToken: false, containers: [{ name,
        image: diagnosticImages.voice, imagePullPolicy: 'Never', securityContext: { runAsUser: 65533, runAsGroup: 65533,
            readOnlyRootFilesystem: true, allowPrivilegeEscalation: false } }] },
    status: { containerStatuses: [{ name, ready: true, imageID: diagnosticImages.voice }] } };
    const cutoff = Date.now() + 5000;
    const decode = args => Buffer.from(args.at(-1).match(/printf %s ([A-Za-z0-9+/=]+) \| base64 -d/)[1], 'base64').toString();
    const script = decode(exactActorCommand(pod, uid, 'park', cutoff, attempt, true));
    assert.ok(script.includes(`${parkWitnessPreparedMarker} ${attempt}`));
    assert.ok(script.indexOf('head -c 72') < script.indexOf(`${parkWitnessReleaseMarker} ${attempt}`));
    assert.ok(script.indexOf(`${parkWitnessReleaseMarker} ${attempt}`) < script.indexOf('/station-park/control/station.sock'));
    assert.ok(script.indexOf('while ! test -S') < script.indexOf('station-witness-park-submit'));
    assert.match(script, /test ! -L "\$socket"/);
    assert.equal(script.split('station-witness-park-submit').length, 2);
    assert.match(script, /station-witness-park-submit \| cat/);
    assert.ok(script.lastIndexOf(`-lt "${cutoff}"`) < script.indexOf('station-witness-park-submit'));
    assert.equal(decode(exactActorCommand(pod, uid, 'park', cutoff, undefined, true)).includes(parkWitnessPreparedMarker), false);
    assert.throws(() => exactActorCommand(pod, uid, 'park', cutoff, 'different attempt', true), /preparation scope changed/);
});

test('Park diagnostics share only fixed signal and proof outcome classes', async () => {
    assert.equal((await actorDiagnostic(readParkWitnessDiagnostic,
        'STATION_PARK_WITNESS_DENIED cutoff\ncommand terminated with exit code 1\n')).code, 'park-cutoff');
    assert.equal((await actorDiagnostic(readParkWitnessDiagnostic,
        'callback Park or eligibility did not receive an exact durable acknowledgment\n')).code, 'park-platform-unconfirmed');
    assert.equal(await actorDiagnostic(readParkWitnessDiagnostic, 'unexpected native request content\n'), undefined);
});

test('prepared eligibility waits for one EOF-bounded digest before starting its unchanged native budget', () => {
    const uid = 'abd356de-2345-478b-9872-056774548aac';
    const attempt = 'abcdef12-3456-4789-abcd-123456789abc';
    const name = 'station-recipient-control';
    const pod = { metadata: { uid, name: 'voice-switch-abc-def', labels: { 'projectpoutine.version': 'v2' },
        annotations: { 'projectpoutine.station-physical-rollout': '55555aaaaa' } },
    spec: { nodeName: 'k3d-projectpoutine-v2-dev-server-0', automountServiceAccountToken: false, containers: [{ name,
        image: diagnosticImages.voice, imagePullPolicy: 'Never', securityContext: { runAsUser: 65535, runAsGroup: 65535,
            readOnlyRootFilesystem: true, allowPrivilegeEscalation: false } }] },
    status: { containerStatuses: [{ name, ready: true, imageID: diagnosticImages.voice }] } };
    const cutoff = Date.now() + 5000;
    const decode = args => Buffer.from(args.at(-1).match(/printf %s ([A-Za-z0-9+/=]+) \| base64 -d/)[1], 'base64').toString();
    const script = decode(exactActorCommand(pod, uid, 'eligibility', cutoff, attempt, true));
    assert.ok(script.indexOf('"attempt":"'+attempt+'"') < script.indexOf(eligibilityPreparedMarker));
    assert.ok(script.indexOf(eligibilityPreparedMarker) < script.indexOf('head -c 80'));
    assert.ok(script.indexOf('test "$wire"') < script.indexOf('test "$now" -lt "$ready"'));
    assert.match(script, /"\$eligibilityBudget" \/opt\/freeswitch\/bin\/voicewatch station-recipient-eligibility$/);
    assert.equal(script.match(/ station-recipient-eligibility$/gm).length, 1);
    assert.doesNotMatch(decode(exactActorCommand(pod, uid, 'eligibility', cutoff, undefined, true)), /PREPARED/);
    assert.throws(() => exactActorCommand(pod, uid, 'eligibility', cutoff, attempt + '\n', true), /preparation scope changed/);
});
