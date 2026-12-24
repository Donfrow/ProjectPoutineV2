'use strict';

const { spawn } = require('node:child_process');
const diagnosticImages = require('./CallbackStationDiagnosticImages.json');
const { performance } = require('node:perf_hooks');

const image = 'docker.io/projectpoutine-v2/voice@sha256:ac21172f6d7681c26734f5d51ac511f62dbc7e4abf8a716cd5425a2e07622481';
const voicewatch = '/opt/freeswitch/bin/voicewatch';
const browsermedia = '/opt/freeswitch/bin/browsermedia';
const binaries = {
    [voicewatch]: '59510110b2733ccffb42c2927695b9657bef55d7b8469785fc06150aa6847072',
    [browsermedia]: '503d36e0cc5b8b864376c1cfc375f9182385b9ca81f68db2596bd518b2e1c5ad',
};
const custody = 'V2_CALLBACK_PHYSICAL_TERMINAL_CUSTODY_V6=1';
const pickup = 'V2_CALLBACK_PHYSICAL_PICKUP_NATIVE=1';
// The installed containers also serve connected calls and inherit these switches.
const ringingCustody = '-u V2_CALLBACK_PHYSICAL_TERMINAL_CUSTODY_V6 -u V2_CALLBACK_PHYSICAL_PICKUP_NATIVE -u V2_CALLBACK_PHYSICAL_BRIDGE_NATIVE_QA';
const browserPreparedMarker = 'STATION_BROWSER_ACTOR_PREPARED';
const eligibilityPreparedMarker = 'STATION_RECIPIENT_ELIGIBILITY_PREPARED';
const parkWitnessPreparedMarker = 'STATION_PARK_WITNESS_PREPARED';
const parkWitnessReleaseMarker = 'STATION_RELEASE_PARK_WITNESS';
const browserGateStatuses = new Map([
    ['STATION_BROWSER_ACTOR_DENIED identity', 'remote-identity'],
    ['STATION_BROWSER_ACTOR_DENIED token', 'remote-token'],
    ['STATION_BROWSER_ACTOR_DENIED binary', 'remote-binary'],
    ['STATION_BROWSER_ACTOR_DENIED cutoff', 'remote-cutoff'],
    ['STATION_BROWSER_ACTOR_DENIED frame', 'remote-frame'],
    ['STATION_BROWSER_ACTOR_DENIED provision', 'remote-provision'],
]);
const parkWitnessDiagnostics = new Map([
    ['STATION_PARK_WITNESS_DENIED identity', 'park-identity'],
    ['STATION_PARK_WITNESS_DENIED token', 'park-token'],
    ['STATION_PARK_WITNESS_DENIED binary', 'park-binary'],
    ['STATION_PARK_WITNESS_DENIED cutoff', 'park-cutoff'],
    ['STATION_PARK_WITNESS_DENIED frame', 'park-release'],
    ['STATION_PARK_WITNESS_DENIED socket', 'park-socket'],
    ['stat station relay socket: no such file or directory', 'park-socket-absent'],
    ['station Park checkpoint socket is unavailable', 'park-socket-unavailable'],
    ['station Park checkpoint peer identity mismatch', 'park-socket-peer'],
    ['station Park checkpoint was incomplete or sealed', 'park-socket-sealed'],
    ['station Park read scope is unavailable', 'park-scope-unavailable'],
    ['station Park proof scope does not match the provisioned native observation', 'park-scope-mismatch'],
    ['station proof requires a private pipe and pinned installed ingress', 'park-pipe-invalid'],
    ['station Park bundle did not publish the first committed proof inside its original window', 'park-bundle-unconfirmed'],
    ['callback Park or eligibility did not receive an exact durable acknowledgment', 'park-platform-unconfirmed'],
]);
const actorActions = {
    executor: ['voice-switch', 65532, 65532, 'station-execute'],
    preflightExecutor: ['voice-switch', 65532, 65532, 'station-execute', 'V2_CALLBACK_STATION_PREFLIGHT_FAULT=only'],
    noAnswerExecutor: ['voice-switch', 65532, 65532, 'station-execute', 'V2_CALLBACK_STATION_PHYSICAL_RINGING=1'],
    noAnswerClaimScope: ['voice-switch', 65532, 65532, 'station-execute'],
    noAnswerAdmission: ['station-physical-admission', 65538, 65532, 'station-execute-physical-admission-no-answer', 'V2_CALLBACK_STATION_PHYSICAL_RINGING=1'],
    noAnswerRecipient: ['station-recipient-reader', 65534, 65532, 'station-recipient-admission-read-ringing', 'V2_CALLBACK_STATION_PHYSICAL_RINGING=1'],
    // Both ends use the recipient-proof handshake. V6 requires a live pickup/bridge witness.
    noAnswerRelay: ['station-relay', 65532, 65532, 'station-relay-terminal-custody-recipient-proof', ringingCustody],
    noAnswerWriter: ['station-terminal-writer', 65533, 65533, 'station-terminal-custody-recipient-proof', ringingCustody],
    readyPublisher: ['voice-switch', 65532, 65532, 'station-execute'],
    browser: ['station-browser-adapter', 65534, 65534, 'callback-station', 'V2_CALLBACK_PHYSICAL_PICKUP_MEDIA=1', browsermedia],
    relay: ['station-relay', 65532, 65532, 'station-relay-terminal-custody-recipient-proof', custody + ' ' + pickup],
    parkRelay: ['station-relay', 65532, 65532, 'station-relay-park'],
    custodyWriter: ['station-terminal-writer', 65533, 65533, 'station-terminal-custody-recipient-proof', custody],
    custodyReport: ['station-terminal-proof', 65536, 65536, 'station-witness-terminal-custody-continue'],
    park: ['station-witness', 65533, 65533, 'station-witness-park-submit', 'V2_CALLBACK_PARK_PROOF_BUNDLE=required', voicewatch, 'output'],
    eligibility: ['station-recipient-control', 65535, 65535, 'station-recipient-eligibility', undefined, voicewatch, 'input'],
    transfer: ['station-physical-transfer', 65537, 65537, 'station-request-physical-recipient-transfer',
        'V2_CALLBACK_PHYSICAL_RECIPIENT_REGISTRATION_GATE=required', voicewatch, 'duplex'],
    admission: ['station-physical-admission', 65538, 65538, 'station-execute-physical-admission'],
    recipientBroker: ['station-recipient-broker', 65539, 65532, 'station-recipient-admission-broker-park'],
    recipientReader: ['station-recipient-reader', 65534, 65532, 'station-recipient-admission-read-bridge-media', 'V2_CALLBACK_PHYSICAL_PICKUP_MEDIA=1'],
    recipientProof: ['station-park-proof-reporter', 65540, 65532, 'station-recipient-park-proof-submit'],
    bridge: ['station-physical-bridge', 65541, 65532, 'station-physical-bridge-grant', 'V2_CALLBACK_PHYSICAL_PICKUP_NATIVE=1'],
    pickupNative: ['station-physical-pickup-native', 65542, 65532, 'station-witness-physical-pickup-native',
        'V2_CALLBACK_PICKUP_NATIVE_PROOF_BUNDLE=required', voicewatch, 'output'],
    pickupProject: ['station-physical-pickup-project', 65549, 65532, 'station-project-physical-pickup'],
    connected: ['station-physical-connected', 65545, 65532, 'station-physical-connected'],
    end: ['station-physical-end', 65543, 65532, 'station-dispatch-physical-end'],
    terminal: ['station-physical-terminal-pair', 65544, 65532, 'station-witness-terminal-pair-submit'],
    wrap: ['station-physical-wrap', 65548, 65532, 'station-project-physical-wrap'],
};

const browserDiagnostics = new Map([
    ['protected callback browser configuration mount is unavailable', 'mount-unavailable'],
    ['protected callback browser configuration mount is not private and read-only', 'mount-not-private'],
    ['invalid protected callback browser provision', 'plan-invalid'],
    ['noncanonical protected callback browser provision', 'plan-noncanonical'],
    ['protected callback browser media setup window is invalid', 'setup-cutoff'],
    ['private callback browser adapter credentials are unavailable', 'browser-credentials-unavailable'],
    ['private callback browser adapter credentials are invalid', 'browser-credentials-invalid'],
    ['private callback browser adapter certificate has the wrong purpose', 'browser-certificate-purpose'],
    ['physical pickup media authority is invalid', 'pickup-authority-invalid'],
    ['physical pickup media directory is not private and read-only', 'pickup-mount-not-private'],
    ['physical pickup media credentials are unavailable', 'pickup-credentials-unavailable'],
    ['physical pickup media credentials are invalid', 'pickup-credentials-invalid'],
    ['physical pickup media certificate has the wrong purpose', 'pickup-certificate-purpose'],
    ['invalid installed callback worker endpoint', 'worker-endpoint-invalid'],
    ['invalid installed callback worker server pin', 'worker-pin-invalid'],
    ['invalid installed callback worker credentials', 'worker-credentials-invalid'],
    ['installed callback worker certificate does not match its purpose', 'worker-certificate-purpose'],
    ['browser media could not bind pod loopback', 'ice-listener-unavailable'],
    ['protected callback browser checkout was not confirmed', 'checkout-unconfirmed'],
    ['protected callback browser checkout transport failed', 'checkout-transport'],
    ['protected callback browser checkout response was invalid', 'checkout-response'],
    ['protected callback browser checkout request was invalid', 'checkout-request'],
    ['protected callback browser checkout returned an unexpected status', 'checkout-status-unexpected'],
    ...[400, 401, 403, 405, 409, 415, 500, 502, 503, 504].map(status =>
        [`protected callback browser checkout returned HTTP ${status}`, `checkout-http-${status}`]),
    ['protected callback browser received an invalid checkout', 'checkout-invalid'],
    ['protected callback browser checkout exceeded the original cutoff', 'checkout-cutoff'],
    ['protected callback browser peer could not be created', 'peer-unavailable'],
    ['protected callback browser answer was not negotiated', 'answer-unnegotiated'],
    ['protected callback browser answer was not acknowledged', 'answer-unacknowledged'],
    ['protected callback browser did not select its exact ICE TCP pair', 'ice-pair-unavailable'],
    ['protected callback browser could not bind its fixed RTP endpoint', 'rtp-listener-unavailable'],
    ['protected callback browser readiness was not acknowledged', 'ready-unacknowledged'],
]);

function readInstalledActorDiagnostic(stream, lookup) {
    const started = performance.now();
    let stderr = '';
    let exceeded = false;
    let ended = false;
    stream.once('end', () => { ended = true; });
    stream.on('data', chunk => {
        if (exceeded || stderr.length + chunk.length > 512) {
            exceeded = true;
            stderr = '';
            return;
        }
        stderr += chunk.toString('utf8');
    });
    return () => {
        if (exceeded || !ended) return undefined;
        const [summary, wrapper, ...extra] = stderr.replace(/\r\n/g, '\n').replace(/\n$/, '').split('\n');
        const code = lookup(summary) ||
            (summary === 'command terminated with exit code 1' ? 'remote-command-exit' : undefined);
        if (!code || extra.length || (wrapper !== undefined && wrapper !== 'command terminated with exit code 1')) return undefined;
        return { code, elapsedMs: Math.round(performance.now() - started) };
    };
}

function readBrowserDiagnostic(stream) {
    return readInstalledActorDiagnostic(stream, summary => browserDiagnostics.get(summary) || browserGateStatuses.get(summary));
}

function readParkWitnessDiagnostic(stream) {
    return readInstalledActorDiagnostic(stream, summary => parkWitnessDiagnostics.get(summary));
}

const executorDiagnostics = new Map([
    ['station executor provision is invalid', 'executor-invalid-provision'],
    ['station executor provision is noncanonical', 'executor-noncanonical-provision'],
    ['station executor provision has no open original deadline', 'executor-cutoff'],
    ['station executor native credentials are unavailable', 'executor-credentials-unavailable'],
    ['station executor could not configure its private claim client', 'executor-client-unavailable'],
    ['station executor has no fresh acknowledged claim', 'executor-claim-unconfirmed'],
    ['station executor claim does not match its provisioned scope', 'executor-claim-scope'],
    ['station executor claim has an invalid browser readiness cutoff', 'executor-ready-cutoff'],
    ['station executor readiness was not qualified before native setup', 'executor-ready-unqualified'],
    ['station executor claim clock is outside its original window', 'executor-claim-outside-window'],
    ['station executor could not confirm the exact live switch boot', 'executor-switch-core'],
]);

const pickupProjectDiagnostics = new Map([
    ['STATION_PICKUP_PROJECT_RELEASE_DENIED', 'release-denied'],
    ['physical callback pickup projection failed', 'projection-failed'],
]);

function preparedBrowserGate(tenant, deadline, noAnswer) {
    if (/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.exec(tenant)?.[0] !== tenant) {
        throw new Error('The installed Browser preparation scope changed.');
    }
    return `printf '%s\\n' '${browserPreparedMarker}'
denied() { printf 'STATION_BROWSER_ACTOR_DENIED %s\\n' "$1" >&2; exit 1; }
${noAnswer ? `IFS= read -r -n 281 release || denied frame
wire=$(printf '%s\\n' "$release" | base64 -w0) || denied frame` : 'wire=$(head -c 281 | base64 -w0) || denied frame'}
IFS= read -r release < <(printf %s "$wire" | base64 -d) || denied frame
test "$wire" = "$(printf '%s\\n' "$release" | base64 -w0)" || denied frame
id_pattern='[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}'
clock_pattern='[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\\.[0-9]{0,5}[1-9])?Z'
frame_pattern="^release $id_pattern $id_pattern $id_pattern $id_pattern [1-9][0-9]{0,15} $clock_pattern [a-f0-9]{64}$"
[[ $release =~ $frame_pattern ]] || denied frame
IFS=' ' read -r action nonce attempt request runtime revision original digest <<< "$release"
limit=$(date -u -d "$original" +%s%3N 2>/dev/null) || denied cutoff
[[ $limit =~ ^[0-9]{13}$ ]] || denied cutoff
test "$((limit + 20000))" -lt "${deadline}" && test "$(date +%s%3N)" -lt "$limit" || denied cutoff
plan=/station-sip-plan/browser.json
test -f "$plan" && test ! -L "$plan" || denied provision
fields=$(stat -c '%u:%g:%a:%h:%s' "$plan") || denied provision
[[ $fields =~ ^65532:65532:440:1:[1-9][0-9]{0,3}$ ]] || denied provision
IFS=':' read -r owner group mode links bytes <<< "$fields"
test "$bytes" -le 1536 || denied provision
test "$(sha256sum "$plan" | cut -d ' ' -f 1)" = "$digest" || denied provision
body=$(cat "$plan") || denied provision
printf -v nonceFact '"nonce":"%s"' "$nonce"
printf -v attemptFact '"attempt":"%s"' "$attempt"
printf -v requestFact '"request":"%s"' "$request"
printf -v runtimeFact '"runtime":"%s"' "$runtime"
printf -v revisionFact '"revision":%s,' "$revision"
printf -v deadlineFact '"deadline":"%s"' "$original"
for fact in '"tenant":"${tenant}"' "$nonceFact" "$attemptFact" "$requestFact" "$runtimeFact" "$revisionFact" "$deadlineFact"; do
    [[ $body == *"$fact"* ]] || denied provision
done
test "$(date +%s%3N)" -lt "$limit" || denied cutoff
`;
}

function preparedParkWitnessGate(attempt, cutoff) {
    if (/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.exec(attempt)?.[0] !== attempt) {
        throw new Error('The installed Park witness preparation scope changed.');
    }
    return `denied() { printf 'STATION_PARK_WITNESS_DENIED %s\\n' "$1" >&2; exit 1; }
printf '%s\\n' '${parkWitnessPreparedMarker} ${attempt}'
wire=$(head -c 72 | base64 -w0) || denied frame
test "$wire" = "$(printf '%s\\n' '${parkWitnessReleaseMarker} ${attempt}' | base64 -w0)" || denied frame
socket=/station-park/control/station.sock
while ! test -S "$socket"; do
    test ! -e "$socket" && test ! -L "$socket" || denied socket
    test "$(date +%s%3N)" -lt "${cutoff}" || denied cutoff
    sleep 0.05
done
test ! -L "$socket" || denied socket
test "$(date +%s%3N)" -lt "${cutoff}" || denied cutoff
`;
}

function preparedEligibilityGate(attempt, cutoff) {
    if (/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.exec(attempt)?.[0] !== attempt) {
        throw new Error('The installed eligibility preparation scope changed.');
    }
    return `scope=/station-recipient-eligibility/scope.json
test -f "$scope"
test ! -L "$scope"
test "$(stat -c '%s' "$scope")" -le 1024
grep -Fq -- '"attempt":"${attempt}"' "$scope"
printf '%s\\n' '${eligibilityPreparedMarker} ${attempt}'
wire=$(head -c 80 | base64 -w0)
IFS= read -r release < <(printf %s "$wire" | base64 -d)
test "$wire" = "$(printf '%s\\n' "$release" | base64 -w0)"
[[ $release =~ ^[0-9]{13}\\ [a-f0-9]{64}$ ]]
IFS=' ' read -r ready digest <<< "$release"
now=$(date +%s%3N)
test "$ready" -le "${cutoff}"
test "$now" -lt "$ready"
remaining=$((ready-now))
printf -v eligibilityBudget '%d.%03ds' "$((remaining/1000))" "$((remaining%1000))"
`;
}

function preparedClaimLane(phase, lane, stopAt) {
    const id = /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
    const scopes = { executor: '/station-executor/provision.json', preflightExecutor: '/station-executor/provision.json',
        noAnswerExecutor: '/station-executor/provision.json', relay: '/station-relay-input/scope.json',
        noAnswerRelay: '/station-relay-input/scope.json',
        parkRelay: '/station-relay-input/scope.json', readyPublisher: '/station-relay-control/input/scope.json',
        noAnswerClaimScope: '/station-relay-control/input/scope.json', noAnswerAdmission: '/station-physical-admission/no-answer.json' };
    if (!Object.hasOwn(scopes, phase) ||
        ![lane.attempt, lane.nonce, lane.tenant].every(value => typeof value === 'string' && id.exec(value)?.[0] === value) ||
        typeof lane.executorDigest !== 'string' || !/^[a-f0-9]{64}$/.test(lane.executorDigest) ||
        !Number.isSafeInteger(lane.original) || lane.original <= Date.now() || lane.original > stopAt) {
        throw new Error('The installed prepared claim lane changed.');
    }
    const executor = ['executor', 'preflightExecutor', 'noAnswerExecutor'].includes(phase)
        ? "test \"$digest\" = '" + lane.executorDigest + "'\ngrep -Fq -- '\"nonce\":\"" + lane.nonce + "\"' \"$scope\"\n"
        : '';
    const admission = phase === 'noAnswerAdmission';
    return "printf '%s\\n' 'STATION_CLAIM_LANE_PREPARED " + phase + " " + lane.attempt + "'\n" +
        "wire=$(head -c 80 | base64 -w0)\n" +
        "IFS= read -r release < <(printf %s \"$wire\" | base64 -d)\n" +
        "test \"$wire\" = \"$(printf '%s\\n' \"$release\" | base64 -w0)\"\n" +
        "[[ $release =~ ^[0-9]{13}\\ [a-f0-9]{64}$ ]]\n" +
        "IFS=' ' read -r ready digest <<< \"$release\"\n" +
        "test \"$ready\" -lt '" + lane.original + "'\n" +
        "scope=" + scopes[phase] + "\n" +
        "test -f \"$scope\" && test ! -L \"$scope\"\n" +
        "test \"$(stat -c '%u:%g:%a:%h' \"$scope\")\" = '65532:65532:" + (admission ? '440' : '400') + ":1'\n" +
        "test \"$(stat -c '%s' \"$scope\")\" -le " + (admission ? 512 : 1536) + "\n" +
        "test \"$(sha256sum \"$scope\" | cut -d ' ' -f 1)\" = \"$digest\"\n" +
        (admission ? '' : "grep -Fq -- '\"tenant\":\"" + lane.tenant + "\"' \"$scope\"\n" +
        "grep -Fq -- '\"attempt\":\"" + lane.attempt + "\"' \"$scope\"\n") +
        executor +
        "now=$(date +%s%3N)\n" +
        "test \"$now\" -lt \"$ready\"\n" +
        "remaining=$((ready-now))\n" +
        "printf -v readyBudget '%d.%03ds' \"$((remaining/1000))\" \"$((remaining%1000))\"\n";
}

function manual333Profile(pod, scope) {
    const next = scope?.tenant === '3a02c610-cf7d-4d2e-b376-aef696e5f9fd';
    if (next || scope?.tenant === '1248ef6c-2b59-4a36-b496-772549d4ac45') {
        const retry = next ? diagnosticImages.manual333Next : diagnosticImages.manual333Retry;
        const expectedScope = next ? '333dec1603' : '333dec1602';
        const id = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
        if (retry?.scope !== expectedScope || retry.tenant !== scope.tenant || scope.voicePod !== pod?.metadata?.uid || scope.queue !== retry.queue ||
            scope.binding !== retry.binding || scope.runtime !== retry.runtime ||
            (next && (retry.acceptanceVoicePod !== scope.voicePod || retry.runtime !== '7950b76b-aef8-4841-a6e6-42348c914d6c')) ||
            ![retry.tenant, retry.queue, retry.binding, retry.runtime, scope.voicePod].every(value => typeof value === 'string' && id.test(value)) ||
            typeof retry.rollout !== 'string' || !/^[a-f0-9]{10}$/.test(retry.rollout) ||
            pod.metadata.annotations?.['projectpoutine.station-physical-rollout'] !== retry.rollout ||
            retry.voice !== diagnosticImages.manual333.voice || retry.voicewatchSHA256 !== diagnosticImages.manual333.voicewatchSHA256 ||
            retry.browserSHA256 !== diagnosticImages.manual333.browserSHA256) {
            throw new Error('The 3.33 retry actor does not belong to its exact commissioned tuple.');
        }
        return retry;
    }
    if (scope?.tenant === diagnosticImages.manual333.tenant) return diagnosticImages.manual333;
    return undefined;
}

function exactActorCommand(pod, voicePod, phase, deadline, scopeHash, diagnostic = false, preparedTenant, lane, observePickupGate = false, manual = false,
    platformPreflight = false, noAnswer) {
    const actor = Object.hasOwn(actorActions, phase) && actorActions[phase];
    if (!actor || !Number.isSafeInteger(deadline) || deadline <= Date.now() || deadline - Date.now() > 75000 ||
        pod.metadata.uid !== voicePod || pod.metadata.deletionTimestamp ||
        !/^voice-switch-[a-z0-9]+-[a-z0-9]+$/.test(pod.metadata.name) ||
        !/^[a-f0-9]{10}$/.test(pod.metadata.annotations?.['projectpoutine.station-physical-rollout']) ||
        pod.metadata.labels?.['projectpoutine.version'] !== 'v2' || pod.spec.nodeName !== 'k3d-projectpoutine-v2-dev-server-0' ||
        pod.spec.automountServiceAccountToken !== false || pod.spec.shareProcessNamespace || pod.spec.hostNetwork ||
        pod.spec.hostPID || pod.spec.hostIPC) throw new Error('The installed Station actor target changed.');

    const [name, uid, gid, action, env, binary = voicewatch, pipes] = actor;
    const scopedOnly = phase.startsWith('noAnswer');
    const ringPhases = ['browser', 'noAnswerExecutor', 'noAnswerClaimScope', 'readyPublisher', 'parkRelay', 'park', 'eligibility',
        'noAnswerRelay', 'noAnswerWriter', 'custodyReport', 'recipientBroker', 'transfer', 'noAnswerAdmission', 'noAnswerRecipient'];
    if ((scopedOnly && !noAnswer) || (noAnswer && (!ringPhases.includes(phase) || platformPreflight || manual ||
        !['333dec1606','333dec1607','333dec1608','333dec1609','333dec1610','333dec1611'].includes(noAnswer.replacementScope) || noAnswer.candidateScope !== noAnswer.replacementScope ||
        pod.metadata.uid !== noAnswer.podUID || pod.metadata.name !== noAnswer.pod ||
        pod.metadata.annotations['projectpoutine.station-no-answer-candidate'] !== noAnswer.candidateScope ||
        pod.metadata.annotations['projectpoutine.station-physical-rollout'] !== noAnswer.rollout ||
        !/^docker\.io\/projectpoutine-v2\/voice@sha256:[a-f0-9]{64}$/.test(noAnswer.image) ||
        ![noAnswer.voicewatchSHA256, noAnswer.browserSHA256].every(value => /^[a-f0-9]{64}$/.test(value))))) {
        throw new Error('The no-answer setup actor is outside its commissioned cohort.');
    }
    if ((['noAnswerExecutor','noAnswerRelay'].includes(phase) && !lane) || (!lane && ['noAnswerClaimScope', 'noAnswerAdmission'].includes(phase) &&
        !/^[a-f0-9]{64}$/.test(scopeHash ?? ''))) throw new Error('The no-answer actor requires its original release digest.');
    const manualProfile = manual === true ? diagnosticImages.manual333 : manual || undefined;
    const faultProfile = [diagnosticImages.platformPreflight333, diagnosticImages.platformPreflight333Retry]
        .find(profile => profile && profile.rollout === pod.metadata.annotations['projectpoutine.station-physical-rollout']);
    if (phase === 'preflightExecutor' && (platformPreflight !== true || !lane) || platformPreflight && (
        !['browser', 'preflightExecutor'].includes(phase) || !faultProfile ||
        pod.metadata.annotations['projectpoutine.station-physical-rollout'] !== faultProfile.rollout ||
        !/^docker\.io\/projectpoutine-v2\/voice@sha256:[a-f0-9]{64}$/.test(faultProfile.voice) ||
        ![faultProfile.voicewatchSHA256, faultProfile.browserSHA256].every(value => /^[a-f0-9]{64}$/.test(value)))) {
        throw new Error('The isolated platform preflight actor has no commissioned image and release scope.');
    }
    if (manualProfile && pod.metadata.annotations['projectpoutine.station-physical-rollout'] !== manualProfile.rollout) {
        throw new Error('The 3.33 manual actor does not belong to its commissioned rollout.');
    }
    const pinnedImage = noAnswer?.image ?? (platformPreflight ? faultProfile.voice : manualProfile ? manualProfile.voice : diagnostic ? diagnosticImages.voice : image);
    const binaryHash = noAnswer ? (binary === voicewatch ? noAnswer.voicewatchSHA256 : noAnswer.browserSHA256) :
        platformPreflight ? (binary === voicewatch ? faultProfile.voicewatchSHA256 : faultProfile.browserSHA256) :
        manualProfile && binary === voicewatch ? manualProfile.voicewatchSHA256 :
            diagnostic && binary === browsermedia ? diagnosticImages.browserSHA256 : binaries[binary];
    const spec = pod.spec.containers.filter(container => container.name === name);
    const states = pod.status.containerStatuses.filter(container => container.name === name);
    const modes = spec[0]?.securityContext;
    if (spec.length !== 1 || states.length !== 1 || spec[0].image !== pinnedImage || spec[0].imagePullPolicy !== 'Never' ||
        states[0].imageID !== pinnedImage || !states[0].ready ||
        (modes?.runAsUser ?? pod.spec.securityContext?.runAsUser) !== uid ||
        (modes?.runAsGroup ?? pod.spec.securityContext?.runAsGroup) !== gid ||
        (uid !== 65532 && (!modes.readOnlyRootFilesystem || modes.allowPrivilegeEscalation !== false))) {
        throw new Error('The installed Station actor image or Unix identity changed.');
    }
    const activation = noAnswer && phase === 'browser' ? `${env} V2_CALLBACK_STATION_NO_ANSWER_CLOSE=1` : env;
    const run = [activation && 'env ' + activation, binary, action].filter(Boolean).join(' ');
    const eligibilityAttempt = phase === 'eligibility' ? scopeHash : undefined;
    const ingress = eligibilityAttempt ? 'printf \'%s\\n\' "$digest" | timeout --signal=TERM --kill-after=1s "$eligibilityBudget" ' :
        pipes === 'duplex' || pipes === 'input' ? 'cat | ' : '';
    const egress = pipes === 'duplex' || pipes === 'output' ? ' | cat' : '';
    const invoke = lane && phase === 'readyPublisher' ?
        "umask 077\nfile=$(mktemp /station-executor/.ready.XXXXXXXX)\n" +
        "trap 'rm -f \"$file\"' EXIT\nprintf '%s %s\\n' '" + lane.nonce + "' \"$digest\" > \"$file\"\n" +
        "test \"$(date +%s%3N)\" -lt \"$ready\"\nmv -T -n \"$file\" /station-executor/ready\ntest ! -e \"$file\"" :
        lane && ['executor', 'preflightExecutor', 'noAnswerExecutor', 'parkRelay', 'noAnswerAdmission'].includes(phase) ? 'exec timeout --signal=TERM --kill-after=1s "$readyBudget" ' + run :
            pipes ? ingress + run + egress : `exec ${run}`;
    const relay = phase === 'relay' || phase === 'parkRelay';
    if (relay && !lane && (typeof scopeHash !== 'string' || /^[a-f0-9]{64}$/.exec(scopeHash)?.[0] !== scopeHash)) {
        throw new Error('Station relay requires the exact executor scope digest.');
    }
    const relayCheck = relay && !lane ? `test "$(sha256sum /station-relay-input/scope.json | cut -d ' ' -f 1)" = "${scopeHash}"\n` : '';
    const cutoffCheck = `IFS= read -r release
[[ $release =~ ^[0-9]{13}$ ]]
test "$release" -le "${deadline}" && test "$(date +%s%3N)" -lt "$release"\n`;
    const gate = phase === 'pickupProject' ? (observePickupGate ? `printf '%s\\n' STATION_PICKUP_PROJECT_WAITING
if ! IFS= read -r release || ! [[ $release =~ ^[0-9]{13}$ ]] ||
   ! test "$release" -le "${deadline}" || ! test "$(date +%s%3N)" -lt "$release"; then
    printf '%s\\n' STATION_PICKUP_PROJECT_RELEASE_DENIED >&2
    exit 1
fi
printf '%s\\n' STATION_PICKUP_PROJECT_RELEASE_ACCEPTED
` : cutoffCheck) : '';
    if (preparedTenant && phase !== 'browser') throw new Error('Only the installed Browser actor can prepare its original launch.');
    if ((phase === 'readyPublisher' && !lane) || (lane && (scopeHash !== undefined || preparedTenant !== undefined))) {
        throw new Error('The original prepared claim release is required.');
    }
    const parkAttempt = phase === 'park' ? scopeHash : undefined;
    const remoteGate = preparedTenant ? 'STATION_BROWSER_ACTOR_DENIED' : parkAttempt ? 'STATION_PARK_WITNESS_DENIED' : '';
    const denied = reason => remoteGate ? ` || { printf '%s\\n' '${remoteGate} ${reason}' >&2; exit 1; }` : '';
    const prepared = preparedTenant ? `test "$(id -G)" = '65534 65532'${denied('identity')}\n${preparedBrowserGate(preparedTenant, deadline, noAnswer)}` :
        parkAttempt ? preparedParkWitnessGate(parkAttempt, deadline) :
            eligibilityAttempt ? preparedEligibilityGate(eligibilityAttempt, deadline) :
                lane ? preparedClaimLane(phase, lane, deadline) : '';
    const readOwnScope = phase === 'noAnswerClaimScope';
    const projectedFile = readOwnScope ? '/station-relay-control/input/scope.json' :
        phase === 'noAnswerAdmission' ? '/station-physical-admission/no-answer.json' : undefined;
    const verifyProjection = projectedFile && !lane ? `
test -f '${projectedFile}' && test ! -L '${projectedFile}'
test "$(stat -c '%u:%g:%a:%h' '${projectedFile}')" = '65532:65532:${readOwnScope ? '400' : '440'}:1'
test "$(stat -c '%s' '${projectedFile}')" -le ${readOwnScope ? 1536 : 512}
test "$(sha256sum '${projectedFile}' | cut -d ' ' -f 1)" = '${scopeHash}'
` : '';
    const actorScript = `test "$(id -u):$(id -g)" = "${uid}:${gid}"${denied('identity')}
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token${denied('token')}
test "$(sha256sum ${binary} | cut -d ' ' -f 1)" = "${binaryHash}"${denied('binary')}
test "$(date +%s%3N)" -lt "${deadline}"${denied('cutoff')}
${relayCheck}${gate}${prepared}${verifyProjection}${readOwnScope ? (lane ? `cat '${projectedFile}'; printf '\\n'` : `exec cat '${projectedFile}'`) : invoke}`;
    const budget = Math.ceil((deadline - Date.now()) / 1000);
    const encoded = Buffer.from(actorScript).toString('base64');
    return ['exec', '-i', pod.metadata.name, '-c', name, '--', 'timeout', '--signal=TERM', '--kill-after=1s',
        `${budget}s`, '/bin/bash', '-o', 'pipefail', '-ec', `source <(printf %s ${encoded} | base64 -d)`];
}

function launchInstalledActor(target, pod, phase, deadline, scopeHash, prepare = false, lane) {
    const platformPreflight = target.platformPreflight === true;
    if (platformPreflight && ![diagnosticImages.platformPreflight333, diagnosticImages.platformPreflight333Retry]
        .some(profile => profile?.tenant === target.scope.tenant && profile.rollout === pod.metadata.annotations?.['projectpoutine.station-physical-rollout'])) {
        throw new Error('The isolated platform preflight actor is outside its commissioned tenant.');
    }
    const manual = manual333Profile(pod, target.scope);
    const noAnswer = target.noAnswer === true ? require('./Callback333NoAnswerProfile.cjs').profileFor('tenant', target.scope.tenant) : undefined;
    if (target.noAnswer === true && (!noAnswer || target.context !== 'k3d-projectpoutine-v2-dev' || target.namespace !== 'projectpoutine-v2' ||
        target.scope.tenant !== noAnswer.tenant || target.scope.runtime !== noAnswer.runtime ||
        target.scope.switchCore !== noAnswer.acceptanceVoiceCore || target.scope.voicePod !== noAnswer.podUID)) {
        throw new Error('The installed no-answer setup actor is outside its exact original scope.');
    }
    const diagnostic = Boolean(manual) || ['0d1b4ed6-a2dc-4cdc-9adb-a37a79dde4fd',
        diagnosticImages.subsequentTenant, diagnosticImages.protectedTenant, diagnosticImages.preparedTenant,
        diagnosticImages.tenthTenant, diagnosticImages.eleventhTenant, diagnosticImages.twelfthTenant,
        diagnosticImages.thirteenthTenant, diagnosticImages.fourteenthTenant, diagnosticImages.fifteenthTenant,
        diagnosticImages.sixteenthTenant, diagnosticImages.seventeenthTenant, diagnosticImages.eighteenthTenant, diagnosticImages.nineteenthTenant].filter(Boolean).includes(target.scope.tenant);
    const claimTenant = Boolean(manual) || (diagnosticImages.fifteenthReplacement === '332dec13fb' && target.scope.tenant === diagnosticImages.fifteenthTenant) ||
        (diagnosticImages.sixteenthReplacement === '332dec13fc' && target.scope.tenant === diagnosticImages.sixteenthTenant) ||
        (diagnosticImages.seventeenthReplacement === '332dec13fd' && target.scope.tenant === diagnosticImages.seventeenthTenant) ||
        (diagnosticImages.eighteenthReplacement === '332dec13fe' && target.scope.tenant === diagnosticImages.eighteenthTenant) ||
        (diagnosticImages.nineteenthReplacement === '332dec13ff' && target.scope.tenant === diagnosticImages.nineteenthTenant);
    if (lane && ((!claimTenant && !platformPreflight && !noAnswer) || lane.tenant !== target.scope.tenant)) {
        throw new Error('The prepared claim lane is outside the commissioned scope.');
    }
    const observePickupGate = phase === 'pickupProject' && typeof target.scope.tenant === 'string' && (Boolean(manual) ||
        (diagnosticImages.eighteenthReplacement === '332dec13fe' && target.scope.tenant === diagnosticImages.eighteenthTenant) ||
        (diagnosticImages.nineteenthReplacement === '332dec13ff' && target.scope.tenant === diagnosticImages.nineteenthTenant));
    const command = exactActorCommand(pod, target.scope.voicePod, phase, deadline, scopeHash, diagnostic,
        prepare ? target.scope.tenant : undefined, lane, observePickupGate, platformPreflight ? undefined : manual, platformPreflight, noAnswer);
    const flags = ['--kubeconfig', target.kubeconfig, '--context', target.context, '-n', target.namespace];
    const process = spawn(target.kubectl, [...flags, ...command], { windowsHide: true, shell: false, stdio: ['pipe', 'pipe', 'pipe'] });
    const readDiagnostic = phase === 'browser' ? readBrowserDiagnostic(process.stderr) :
        phase === 'park' && scopeHash ? readParkWitnessDiagnostic(process.stderr) :
            phase === 'executor' ? readInstalledActorDiagnostic(process.stderr, summary => executorDiagnostics.get(summary)) :
                observePickupGate ? readInstalledActorDiagnostic(process.stderr, summary => pickupProjectDiagnostics.get(summary)) : undefined;
    if (!readDiagnostic) process.stderr.resume();
    process.stdin.on('error', () => process.kill());
    const timer = setTimeout(() => process.kill(), deadline - Date.now());
    const closed = new Promise((resolve, reject) => {
        process.once('error', () => reject(new Error(`Installed Station actor ${phase} could not start.`)));
        process.once('close', code => {
            clearTimeout(timer);
            if (code === 0) resolve();
            else reject(new Error(`Installed Station actor ${phase} did not finish before its cutoff.`));
        });
    });
    closed.catch(() => {});
    if (!prepare && !lane && phase !== 'eligibility' && phase !== 'transfer' && phase !== 'pickupProject' &&
        !(phase === 'park' && scopeHash) && !(noAnswer && phase === 'browser')) process.stdin.end();
    const alive = () => process.exitCode === null && !process.signalCode && !process.killed;
    return { input: process.stdin, output: process.stdout, closed, readDiagnostic, stop: () => process.kill(),
        alive, running: () => alive() && !process.stdin.destroyed };
}

module.exports = { browserPreparedMarker, parkWitnessPreparedMarker, parkWitnessReleaseMarker, eligibilityPreparedMarker, launchInstalledActor, exactActorCommand, manual333Profile,
    readBrowserDiagnostic, readParkWitnessDiagnostic };
