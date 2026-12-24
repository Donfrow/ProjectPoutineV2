'use strict';

const assert = require('node:assert/strict');
const { execFileSync } = require('node:child_process');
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

for (const trial of ['06','07','08','09','10']) test(`only the exact ${trial} no-answer rollout opens the ringing and original Browser control lanes`, () => {
    const uid = 'abd356de-2345-478b-9872-056774548aac';
    const tenant = 'abcdef12-3456-4789-abcd-123456789abc';
    const profile = { replacementScope: '333dec16'+trial, candidateScope: '333dec16'+trial, rollout: '55555aaaaa',
        image: diagnosticImages.voice, podUID: uid, pod: 'voice-switch-abc-def', voicewatchSHA256: 'a'.repeat(64), browserSHA256: 'b'.repeat(64) };
    const options = { 'voice-switch': [65532, 65532], 'station-browser-adapter': [65534, 65534],
        'station-relay': [65532, 65532], 'station-terminal-writer': [65533, 65533],
        'station-physical-admission': [65538, 65532], 'station-recipient-reader': [65534, 65532] };
    const pod = { metadata: { uid, name: profile.pod, labels: { 'projectpoutine.version': 'v2' }, annotations: {
        'projectpoutine.station-physical-rollout': profile.rollout, 'projectpoutine.station-no-answer-candidate': profile.candidateScope,
    } }, spec: { nodeName: 'k3d-projectpoutine-v2-dev-server-0', automountServiceAccountToken: false,
        containers: Object.entries(options).map(([name, [runAsUser, runAsGroup]]) => ({ name, image: profile.image, imagePullPolicy: 'Never',
            securityContext: { runAsUser, runAsGroup, readOnlyRootFilesystem: true, allowPrivilegeEscalation: false } })) },
    status: { containerStatuses: Object.keys(options).map(name => ({ name, ready: true, imageID: profile.image })) } };
    const cutoff = Date.now() + 15000;
    const hash = 'c'.repeat(64);
    const script = (phase, input, prepare, lane, release = profile) => Buffer.from(exactActorCommand(pod, uid, phase, cutoff, input, false,
        prepare, lane, false, false, false, release).at(-1).match(/printf %s ([A-Za-z0-9+/=]+) \| base64 -d/)[1], 'base64').toString();
    const browser = script('browser', undefined, tenant);
    assert.match(browser, /IFS= read -r -n 281 release/);
    assert.doesNotMatch(browser, /head -c 281/);
    assert.match(browser, /V2_CALLBACK_STATION_NO_ANSWER_CLOSE=1/);
    const lane = { tenant, attempt: tenant, nonce: uid, original: cutoff, executorDigest: hash };
    assert.match(script('noAnswerExecutor', undefined, undefined, lane), /V2_CALLBACK_STATION_PHYSICAL_RINGING=1.*station-execute/);
    const raw = script('noAnswerClaimScope', hash);
    assert.match(raw, /exec cat '\/station-relay-control\/input\/scope.json'/);
    assert.doesNotMatch(raw, /esl-password/);
    assert.match(script('noAnswerAdmission', hash), /station-execute-physical-admission-no-answer/);
    const reader = script('noAnswerClaimScope', undefined, undefined, lane);
    assert.match(reader, /STATION_CLAIM_LANE_PREPARED noAnswerClaimScope[\s\S]*65532:65532:400:1[\s\S]*sha256sum "\$scope"[\s\S]*cat '\/station-relay-control\/input\/scope.json'/);
    const admission = script('noAnswerAdmission', undefined, undefined, lane);
    assert.match(admission, /STATION_CLAIM_LANE_PREPARED noAnswerAdmission[\s\S]*65532:65532:440:1[\s\S]*sha256sum "\$scope"[\s\S]*station-execute-physical-admission-no-answer/);
    assert.match(script('noAnswerRecipient'), /station-recipient-admission-read-ringing/);
    const relay = script('noAnswerRelay', undefined, undefined, lane);
    const writer = script('noAnswerWriter');
    assert.match(relay, /STATION_CLAIM_LANE_PREPARED noAnswerRelay[\s\S]*scope=\/station-relay-input\/scope.json[\s\S]*sha256sum "\$scope"[\s\S]*station-relay-terminal-custody-recipient-proof/);
    assert.match(writer, /station-terminal-custody-recipient-proof/);
    for (const command of [writer, relay]) {
        assert.match(command, /exec env -u V2_CALLBACK_PHYSICAL_TERMINAL_CUSTODY_V6 -u V2_CALLBACK_PHYSICAL_PICKUP_NATIVE -u V2_CALLBACK_PHYSICAL_BRIDGE_NATIVE_QA /);
        assert.doesNotMatch(command, /PICKUP_NATIVE=|CUSTODY_V6=|BRIDGE_NATIVE_QA=/);
    }
    assert.throws(() => script('noAnswerRelay', hash), /original release digest/);
    assert.throws(() => script('custodyWriter'), /outside its commissioned/);
    assert.throws(() => script('relay', hash), /outside its commissioned/);
    assert.throws(() => script('bridge'), /outside its commissioned/);
    assert.throws(() => script('noAnswerExecutor'), /original release digest/);
    assert.throws(() => script('noAnswerClaimScope', hash, undefined, undefined, { ...profile, rollout: 'aaaaaaaaaa' }), /outside its commissioned/);
});

test('the 06 actor shell preserves the second private stdin frame across exec', {
    skip: !process.env.V2_TEST_NO_ANSWER_BASH,
}, () => {
    const original = 'release ' + 'a'.repeat(245);
    const close = '{"recipientReceiptDigest":"' + 'b'.repeat(64) + '"}';
    const result = execFileSync(process.env.V2_TEST_NO_ANSWER_BASH, ['-ec',
        'IFS= read -r -n 281 release; printf "%s\\n" "$release"; exec cat'], {
        encoding: 'utf8', input: original + '\n' + close + '\n', timeout: 3000, windowsHide: true,
    });
    assert.equal(result.replace(/\r\n/g, '\n'), original + '\n' + close + '\n');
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
