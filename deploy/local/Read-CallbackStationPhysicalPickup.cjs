'use strict';

const { spawn, spawnSync } = require('node:child_process');
const { randomBytes } = require('node:crypto');
const { resolve } = require('node:path');
const { performance } = require('node:perf_hooks');
const { canonicalJSON, readPreflight } = require('./Register-CallbackStationAttempt.cjs');

const powershell = 'C:/Windows/System32/WindowsPowerShell/v1.0/powershell.exe';
const postgresPod = 'postgres-0';
const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const digest = /^(?!0{64}$)[a-f0-9]{64}$/;
const utc = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{0,5}[1-9])?Z$/;
const anchorKeys = ['tenant', 'attempt', 'runtime', 'switchCore', 'adapterBoot', 'station', 'recipient',
    'grantId', 'nonce', 'proofDigest', 'bridgeSequence', 'commitAt'];
const lookupFailure = 'The original physical Pickup did not produce one exact committed audit.';
const invalidAnchor = 'The native Pickup anchor does not match the signed Station scope.';

class PickupAuditError extends Error {}

function requireValue(valid, message) {
    if (!valid) throw new PickupAuditError(message);
}

function matches(value, pattern) {
    return typeof value === 'string' && pattern.exec(value)?.[0] === value;
}

function exactInteger(value) {
    return matches(value, /^[1-9][0-9]{0,18}$/) && BigInt(value) <= 9223372036854775807n;
}

function clockMillis(value) {
    if (!matches(value, utc)) return NaN;
    const result = Date.parse(value);
    return Number.isFinite(result) && (result >= 0) &&
        new Date(result).toISOString().slice(0, 19) === value.slice(0, 19) ? result : NaN;
}

function clockMicros(value) {
    const milliseconds = clockMillis(value);
    const fraction = BigInt(value.slice(20, -1).padEnd(6, '0'));
    return BigInt(milliseconds - milliseconds % 1000) * 1000n + fraction;
}

function readAnchor(line, scope, now = Date.now()) {
    // Quote this one integer for validation so JSON.parse never rounds a native sequence.
    const protectedLine = line.replace(/"bridgeSequence":([1-9][0-9]{0,18})(?=,"commitAt":)/, '"bridgeSequence":"$1"');
    requireValue(protectedLine !== line, invalidAnchor);
    const frame = canonicalJSON(protectedLine, 1536, invalidAnchor);
    const anchor = frame?.anchor;
    requireValue(frame && Object.keys(frame).join('|') === 'anchor' && anchor &&
        Object.keys(anchor).join('|') === anchorKeys.join('|') &&
        anchorKeys.slice(0, 9).every(key => matches(anchor[key], uuid)) && matches(anchor.proofDigest, digest) &&
        exactInteger(anchor.bridgeSequence) && anchor.tenant === scope.tenant && anchor.runtime === scope.runtime &&
        anchor.switchCore === scope.switchCore && anchor.adapterBoot === scope.adapterBoot &&
        new Set([anchor.attempt, anchor.station, anchor.recipient]).size === 3 &&
        clockMillis(anchor.commitAt) <= now, invalidAnchor);
    return { ...anchor, wire: line.slice('{"anchor":'.length, -1) };
}

function sqlJSON(value) {
    return `convert_from(decode('${Buffer.from(value, 'ascii').toString('base64')}','base64'),'UTF8')::jsonb`;
}

function sessionProbe(prefix, target) {
    return `SET default_transaction_read_only = on;
SET statement_timeout = '2s';
SET idle_session_timeout = '34s';
SET idle_in_transaction_session_timeout = '2s';
SELECT '${prefix}|ready' WHERE SESSION_USER = 'v2_bootstrap' AND CURRENT_USER = 'v2_bootstrap'
    AND current_database() = 'poutine_v2'
    AND (SELECT system_identifier::text FROM pg_catalog.pg_control_system()) = '${target.system}'
    AND (SELECT oid::text FROM pg_catalog.pg_database WHERE datname = current_database()) = '${target.oid}';
`;
}

function pickupQuery(prefix, target, anchor) {
    const stamp = value => `regexp_replace(regexp_replace(to_char(${value} AT TIME ZONE 'UTC',
        'YYYY-MM-DD"T"HH24:MI:SS.US'),'0+$',''),'\\.$','') || 'Z'`;
    return `BEGIN READ ONLY;
SET LOCAL search_path = pg_catalog, pg_temp;
SET LOCAL lock_timeout = '200ms';
SET LOCAL statement_timeout = '750ms';
WITH input AS (
    SELECT ${sqlJSON(target.plan)} AS plan, ${sqlJSON(anchor.wire)} AS anchor
)
SELECT concat_ws('|','${prefix}','pickup',p.interaction_id,p.revision,p.event_id,${stamp('p.projected_at')},${stamp('r.deadline')})
FROM input x
JOIN v2_voice.callback_local_station_operator_plans op
  ON (op.tenant_id,op.station_generation,op.plan_digest)=
     ((x.plan->>'tenant')::uuid,(x.plan->>'generation')::uuid,sha256(convert_to(x.plan::text,'UTF8')))
JOIN v2_voice.callback_local_station_native_arms a USING (tenant_id,station_generation)
JOIN v2_voice.callback_enrollment_qa_authority e USING (tenant_id,station_generation)
JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
JOIN v2_voice.callback_physical_pickups p USING (tenant_id,attempt_id)
JOIN v2_voice.callback_physical_bridge_grants g USING (tenant_id,attempt_id,grant_id)
JOIN v2_voice.callback_physical_pickup_evidence n
  ON (n.tenant_id,n.attempt_id,n.grant_id,n.switch_core,n.bridge_sequence,n.commit_at,n.kind,n.digest)
    =(p.tenant_id,p.attempt_id,p.grant_id,g.switch_core,p.bridge_sequence,p.commit_at,'native_bridge',p.native_digest)
JOIN v2_voice.callback_physical_pickup_evidence s
  ON (s.tenant_id,s.attempt_id,s.grant_id,s.switch_core,s.bridge_sequence,s.commit_at,s.kind,s.digest)
    =(p.tenant_id,p.attempt_id,p.grant_id,g.switch_core,p.bridge_sequence,p.commit_at,'station_media',p.station_digest)
JOIN v2_voice.callback_physical_pickup_evidence b
  ON (b.tenant_id,b.attempt_id,b.grant_id,b.switch_core,b.bridge_sequence,b.commit_at,b.kind,b.digest)
    =(p.tenant_id,p.attempt_id,p.grant_id,g.switch_core,p.bridge_sequence,p.commit_at,'recipient_media',p.recipient_digest)
JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id,i.revision)
    =(r.tenant_id,p.interaction_id,r.queue_id,r.agent_id,p.revision)
JOIN v2_routing.outbox o ON (o.tenant_id,o.id,o.interaction_id,o.revision,o.agent_id,o.occurred_at,o.event_kind)
    =(r.tenant_id,p.event_id,p.interaction_id,p.revision,r.agent_id,p.commit_at,'interaction.callback_bridged')
WHERE (r.tenant_id,r.attempt_id,a.runtime_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg,p.grant_id,
       g.proof_digest,p.bridge_sequence,p.commit_at)
    =((x.anchor->>'tenant')::uuid,(x.anchor->>'attempt')::uuid,(x.anchor->>'runtime')::uuid,(x.anchor->>'switchCore')::uuid,
       (x.anchor->>'adapterBoot')::uuid,(x.anchor->>'station')::uuid,(x.anchor->>'recipient')::uuid,
       (x.anchor->>'grantId')::uuid,decode(x.anchor->>'proofDigest','hex'),(x.anchor->>'bridgeSequence')::bigint,
       (x.anchor->>'commitAt')::timestamptz)
  AND (e.binding,e.queue_id,e.observation_id,e.voice_pod,e.switch_core,e.adapter_boot)
    =((x.plan->>'binding')::uuid,(x.plan->>'queue')::uuid,(x.plan->>'observation')::uuid,
       (x.plan->>'voicePod')::uuid,g.switch_core,g.adapter_boot)
  AND (r.request_id,r.interaction_id,r.agent_id,r.binding,r.queue_id,r.session_hash,r.offer_revision)
    =((x.plan->>'reserveRequest')::uuid,(x.plan->>'interaction')::uuid,(x.plan->>'agent')::uuid,(x.plan->>'binding')::uuid,
       (x.plan->>'queue')::uuid,decode(x.plan->>'sessionFingerprint','hex'),(x.plan->>'offerRevision')::bigint)
  AND p.interaction_id=r.interaction_id AND p.revision-2=r.offer_revision
  AND i.state='callback_active' AND i.work_kind='callback' AND r.state='connected'
  AND a.runtime_id=g.runtime_id AND a.deadline=r.deadline AND g.original_deadline=r.deadline
  AND e.enabled AND clock_timestamp()>=e.not_before AND clock_timestamp()<e.not_after
  AND convert_from(n.canonical_body,'UTF8')::jsonb @> x.anchor
  AND convert_from(s.canonical_body,'UTF8')::jsonb @> x.anchor
  AND convert_from(b.canonical_body,'UTF8')::jsonb @> x.anchor
  AND p.commit_at>=g.granted_at AND p.commit_at<g.execute_until
  AND p.projected_at>=greatest(n.recorded_at,s.recorded_at,b.recorded_at)
  AND p.projected_at<least(r.deadline,p.commit_at+interval '2 seconds')
  AND p.projected_at<=clock_timestamp() AND clock_timestamp()<r.deadline
LIMIT 2;
COMMIT;
SELECT '${prefix}|done';
\\q
`;
}

function pickupResult(text, prefix, scope, anchor, now = Date.now()) {
    const lines = text.replace(/\r\n/g, '\n').split('\n');
    requireValue(lines.length === 4 && lines[0] === `${prefix}|ready` && lines[2] === `${prefix}|done` &&
        lines[3] === '', lookupFailure);
    const [marker, action, interactionId, revision, eventId, projectedAt, originalDeadline, ...extra] = lines[1].split('|');
    requireValue(!extra.length && marker === prefix && action === 'pickup' && matches(interactionId, uuid) &&
        interactionId === scope.interaction && exactInteger(revision) && BigInt(revision) === BigInt(scope.offerRevision) + 2n &&
        matches(eventId, uuid) && clockMillis(projectedAt) <= now && clockMillis(originalDeadline) > now &&
        clockMicros(projectedAt) >= clockMicros(anchor.commitAt) && clockMicros(projectedAt) < clockMicros(originalDeadline) &&
        clockMicros(projectedAt) < clockMicros(anchor.commitAt) + 2000000n, lookupFailure);
    return `{"anchor":${anchor.wire},"interactionId":"${interactionId}","revision":${revision},"eventId":"${eventId}","projectedAt":"${projectedAt}"}`;
}

function collect(stream, length) {
    let data = Buffer.alloc(0);
    let failed = false;
    let arrived;
    let finished;
    const firstLine = new Promise(resolveLine => { arrived = resolveLine; });
    const end = new Promise(resolveEnd => { finished = resolveEnd; });
    stream.on('data', chunk => {
        if (!failed) {
            failed = data.length + chunk.length > length ||
                chunk.some(byte => byte !== 10 && byte !== 13 && (byte < 32 || byte > 126));
            if (!failed) data = Buffer.concat([data, chunk]);
        }
        if (failed || data.includes(10)) arrived();
        if (failed) finished();
    });
    stream.once('error', () => { failed = true; arrived(); finished(); });
    stream.once('end', () => { arrived(); finished(); });
    return { firstLine, end, text: () => { requireValue(!failed, lookupFailure); return data.toString('ascii'); } };
}

async function bounded(promise, milliseconds, message) {
    requireValue(milliseconds > 0, message);
    let timer;
    try {
        return await Promise.race([promise, new Promise((_resolve, reject) => {
            timer = setTimeout(() => reject(new PickupAuditError(message)), milliseconds);
        })]);
    } finally {
        clearTimeout(timer);
    }
}

function localCommand(command, args, timeout, message) {
    const result = spawnSync(command, args, { windowsHide: true, shell: false, encoding: 'utf8', timeout, maxBuffer: 16384 });
    requireValue(!result.error && result.status === 0 && !result.stderr, message);
    return result.stdout;
}

async function main() {
    requireValue(process.argv.length === 3, 'Usage: node Read-CallbackStationPhysicalPickup.cjs <planPath>');
    const preflightFailure = 'The installed Station Pickup audit scope could not be verified.';
    let target;
    try {
        target = readPreflight(localCommand(powershell, ['-NoLogo', '-NoProfile', '-NonInteractive', '-File',
            resolve(__dirname, 'Invoke-CallbackStationOperator.ps1'), '-Action', 'RegistrationPreflight',
            '-PlanPath', resolve(process.argv[2])], 15000, preflightFailure));
    } catch { throw new PickupAuditError(preflightFailure); }
    requireValue(matches(target.scope.interaction, uuid) && Number.isSafeInteger(target.scope.offerRevision) &&
        target.scope.offerRevision > 0, preflightFailure);
    const flags = ['--kubeconfig', target.kubeconfig, '--context', target.context, '-n', target.namespace];
    const podUID = localCommand(target.kubectl, [...flags, '--request-timeout=4s', 'get', 'pod', postgresPod,
        '-o', 'jsonpath={.metadata.uid}'], 5000, preflightFailure);
    requireValue(podUID === target.postgresUID, preflightFailure);
    const child = spawn(target.kubectl, [...flags, 'exec', '-i', postgresPod, '--', 'psql', '-XqAtw',
        '-v', 'ON_ERROR_STOP=1', '-U', 'v2_bootstrap', '-d', 'poutine_v2'], { windowsHide: true, shell: false });
    const response = collect(child.stdout, 1024);
    const input = collect(process.stdin, 1538);
    let childError = false;
    child.stdin.on('error', () => { childError = true; });
    child.stderr.on('data', () => { childError = true; });
    child.stderr.on('error', () => { childError = true; });
    const closed = new Promise(finish => { child.once('error', () => finish(null)); child.once('close', finish); });
    const prefix = randomBytes(16).toString('hex');
    process.stdout.on('error', () => {});
    const emit = frame => bounded(new Promise((resolveWrite, rejectWrite) => {
        process.stdout.write(frame + '\n', error => {
            if (error) rejectWrite(new PickupAuditError(lookupFailure));
            else resolveWrite();
        });
    }), 500, lookupFailure);
    try {
        child.stdin.write(sessionProbe(prefix, target));
        await bounded(Promise.race([response.firstLine, closed]), 5000, preflightFailure);
        requireValue(!childError && /^\S+\|ready\r?\n$/.test(response.text()) &&
            response.text().trimEnd() === `${prefix}|ready`, preflightFailure);
        await emit('{"phase":"ready"}');
        await bounded(Promise.race([input.end, closed]), 31000, invalidAnchor);
        const request = input.text();
        requireValue(/^[\x20-\x7e]+\r?\n$/.test(request), invalidAnchor);
        let anchor;
        try { anchor = readAnchor(request.replace(/\r?\n$/, ''), target.scope); }
        catch { throw new PickupAuditError(invalidAnchor); }
        const queryStarted = performance.now();
        const wallStarted = Date.now();
        const deadline = queryStarted + 1000;
        child.stdin.write(pickupQuery(prefix, target, anchor));
        requireValue(await bounded(closed, Math.floor(deadline - performance.now()), lookupFailure) === 0 &&
            !childError && performance.now() < deadline, lookupFailure);
        const checkedAt = Math.max(Date.now(), wallStarted + performance.now() - queryStarted);
        const result = pickupResult(response.text(), prefix, target.scope, anchor, checkedAt);
        requireValue(!process.stdout.writableNeedDrain && process.stdout.writableLength === 0, lookupFailure);
        await emit(result);
    } finally {
        process.stdin.destroy();
        child.stdin.destroy();
        if (child.exitCode === null && !child.killed) child.kill();
    }
}

if (require.main === module) {
    main().catch(error => {
        process.stderr.write(`${error instanceof PickupAuditError ? error.message : lookupFailure}\n`);
        process.exitCode = 1;
    });
}

module.exports = { readAnchor, sessionProbe, pickupQuery, pickupResult };
