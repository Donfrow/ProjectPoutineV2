'use strict';

const { setTimeout: delay } = require('node:timers/promises');
const { canonicalJSON } = require('../../local/Register-CallbackStationAttempt.cjs');
const { readAnchor } = require('../../local/Read-CallbackStationPhysicalPickup.cjs');

const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const digest = /^(?!0{64}$)[a-f0-9]{64}$/;
const clock = /^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.(\d{1,6}))?Z$/;
const unavailable = 'No exact installed terminal proof is ready for Wrap.';
const expired = 'The original installed terminal proof window has expired.';

function requireExact(valid) {
    if (!valid) throw new Error(unavailable);
}

function micros(value) {
    const match = typeof value === 'string' && clock.exec(value);
    requireExact(match);
    const seconds = Date.parse(match[1] + 'Z');
    requireExact(Number.isSafeInteger(seconds) && seconds > 0 && new Date(seconds).toISOString().slice(0, 19) === match[1]);
    return BigInt(seconds) * 1000n + BigInt((match[2] || '').padEnd(6, '0'));
}

function installedScope({ plan, custodyPlan, pickup, endRequestId, endLeaf, terminalReportLeaf, terminalWrapLeaf }, now) {
    requireExact(plan && [plan.tenant, plan.generation, plan.voicePod, plan.runtime, plan.binding, plan.queue, plan.observation,
        plan.switchCore, plan.adapterBoot, plan.interaction, plan.agent, plan.reserveRequest, endRequestId]
        .every(value => typeof value === 'string' && uuid.test(value)) &&
        [plan.sessionFingerprint, plan.tokenDigest, endLeaf, terminalReportLeaf, terminalWrapLeaf]
            .every(value => typeof value === 'string' && digest.test(value)) &&
        new Set([endLeaf, terminalReportLeaf, terminalWrapLeaf]).size === 3 && Number.isSafeInteger(plan.offerRevision) &&
        plan.offerRevision > 0 && plan.offerRevision <= Number.MAX_SAFE_INTEGER - 2 && Number.isSafeInteger(now));
    const custody = canonicalJSON(custodyPlan, 1024, unavailable);
    requireExact(Object.keys(custody).join('|') === 'tenant|attempt|runtime|core|generation|recipient|deadline|captureUntil' &&
        custody.tenant === plan.tenant && custody.runtime === plan.runtime && custody.core === plan.switchCore &&
        custody.generation === plan.adapterBoot && [custody.attempt, custody.recipient].every(value => uuid.test(value)));
    requireExact(micros(custody.captureUntil) === micros(custody.deadline) + 20000000n);
    if (BigInt(now) * 1000n >= micros(custody.captureUntil)) throw new Error(expired);
    requireExact(typeof pickup === 'string' && pickup.length <= 2000);
    const anchorBody = /^\{"anchor":(\{[^{}]+\}),"interactionId":/.exec(pickup)?.[1];
    requireExact(anchorBody);
    const anchor = readAnchor(`{"anchor":${anchorBody}}`, plan, now);
    const protectedPickup = pickup.replace(/"(bridgeSequence|revision)":([1-9][0-9]{0,18})(?=[,}])/g, '"$1":"$2"');
    const pickupRow = canonicalJSON(protectedPickup, 2004, unavailable);
    requireExact(anchor.attempt === custody.attempt && anchor.recipient === custody.recipient && pickupRow.interactionId === plan.interaction &&
        Object.keys(pickupRow).join('|') === 'anchor|interactionId|revision|eventId|projectedAt' && uuid.test(pickupRow.eventId) &&
        pickupRow.revision === String(plan.offerRevision + 2) && pickup.includes(`,"revision":${pickupRow.revision},"eventId":`) &&
        micros(anchor.commitAt) <= micros(pickupRow.projectedAt) && micros(pickupRow.projectedAt) < micros(custody.deadline));
    const signedPlan = JSON.stringify(plan);
    requireExact(Buffer.byteLength(signedPlan) <= 4096);
    return { custody, anchor, pickupRow, pickup, plan, signedPlan, endRequestId, endLeaf, terminalReportLeaf, terminalWrapLeaf };
}

function wrapProofSQL({ custody: c, anchor: a, pickupRow: p, pickup, plan, signedPlan, endRequestId, endLeaf, terminalReportLeaf, terminalWrapLeaf }) {
    const wire = value => `decode('${Buffer.from(value, 'utf8').toString('hex')}','hex')`;
    const utc = sql => `to_char(${sql} AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`;
    return `BEGIN READ ONLY;
SET LOCAL search_path=pg_catalog,pg_temp;
SET LOCAL statement_timeout='1500ms';
SET LOCAL app.current_tenant='${c.tenant}';
WITH sample AS MATERIALIZED (SELECT clock_timestamp() AS now)
SELECT json_build_object('tenant',t.tenant_id,'attempt',t.attempt_id,'runtime',t.runtime_id,
    'grantId',t.bridge_grant_id,'digest',encode(t.digest,'hex'),'observedAt',${utc('sample.now')},
    'deadline',${utc('least(report.capture_until,report.not_after,wrap.not_after)')})
FROM sample
CROSS JOIN v2_voice.callback_physical_terminal_pilot_scope('${c.tenant}','${c.attempt}','${c.runtime}') s
JOIN v2_voice.callback_physical_terminal_pilot_receipts t ON
    (t.tenant_id,t.attempt_id,t.runtime_id,t.bridge_grant_id,t.switch_core,t.station_leg,t.recipient_leg,
        t.bridge_sequence,t.bridge_commit_at,t.pickup_event_id,t.pickup_revision)=
    ('${c.tenant}','${c.attempt}','${c.runtime}',s.grant_id,s.switch_core,s.station_leg,s.recipient_leg,
        s.bridge_sequence,s.bridge_commit_at,s.pickup_event_id,s.pickup_revision)
JOIN v2_voice.callback_local_station_operator_plans op ON (op.tenant_id,op.station_generation,op.plan_digest)=
    (t.tenant_id,'${plan.generation}',sha256(convert_to(convert_from(${wire(signedPlan)},'UTF8')::jsonb::text,'UTF8')))
JOIN v2_voice.callback_local_station_native_arms arm ON (arm.tenant_id,arm.station_generation,arm.attempt_id,arm.runtime_id,arm.deadline)=
    (op.tenant_id,op.station_generation,t.attempt_id,t.runtime_id,s.original_deadline)
JOIN v2_voice.callback_enrollment_qa_authority enrolled ON
    (enrolled.tenant_id,enrolled.station_generation,enrolled.binding,enrolled.queue_id,enrolled.observation_id,enrolled.voice_pod,
        enrolled.switch_core,enrolled.adapter_boot)=(op.tenant_id,op.station_generation,'${plan.binding}','${plan.queue}',
        '${plan.observation}','${plan.voicePod}',s.switch_core,s.adapter_boot)
JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.request_id,r.interaction_id,r.agent_id,r.binding,r.queue_id,r.session_hash,r.offer_revision)=
    (t.tenant_id,t.attempt_id,'${plan.reserveRequest}',s.interaction_id,s.agent_id,'${plan.binding}',s.queue_id,
        decode('${plan.sessionFingerprint}','hex'),${plan.offerRevision})
JOIN v2_voice.callback_station_claims claim ON (claim.tenant_id,claim.attempt_id,claim.runtime_id,claim.token_digest)=
    (t.tenant_id,t.attempt_id,t.runtime_id,decode('${plan.tokenDigest}','hex'))
JOIN v2_voice.callback_physical_end_pilot_intents e ON
    (e.tenant_id,e.attempt_id,e.runtime_id,e.request_id,e.interaction_id,e.agent_id,e.session_hash,e.pickup_revision,e.bridge_grant_id,
        e.switch_core,e.adapter_boot,e.station_leg,e.recipient_leg,e.bridge_sequence,e.bridge_commit_at,e.token_digest)=
    (t.tenant_id,t.attempt_id,t.runtime_id,'${endRequestId}',s.interaction_id,s.agent_id,r.session_hash,s.pickup_revision,s.grant_id,
        s.switch_core,s.adapter_boot,s.station_leg,s.recipient_leg,s.bridge_sequence,s.bridge_commit_at,claim.token_digest)
JOIN v2_voice.callback_browser_station_links l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot,l.bound_epoch)=
    (e.tenant_id,e.attempt_id,e.runtime_id,e.adapter_boot,e.bound_epoch)
JOIN v2_voice.callback_physical_end_pilot_claims used ON (used.tenant_id,used.attempt_id,used.request_id,used.role_oid,used.leaf_fingerprint)=
    (e.tenant_id,e.attempt_id,e.request_id,'v2_callback_physical_end_worker_local'::regrole,decode('${endLeaf}','hex'))
JOIN v2_voice.callback_physical_end_pilot_workers worker ON
    (worker.tenant_id,worker.attempt_id,worker.runtime_id,worker.role_oid,worker.leaf_fingerprint)=
    (e.tenant_id,e.attempt_id,e.runtime_id,used.role_oid,used.leaf_fingerprint)
JOIN v2_voice.callback_physical_terminal_pilot_registry report ON
    (report.tenant_id,report.attempt_id,report.runtime_id,report.purpose,report.role_oid,report.leaf_fingerprint,report.capture_until)=
    (t.tenant_id,t.attempt_id,t.runtime_id,'report',t.reporter_role_oid,t.reporter_leaf_fingerprint,t.capture_until)
JOIN v2_voice.callback_physical_terminal_pilot_registry wrap ON (wrap.tenant_id,wrap.attempt_id,wrap.runtime_id,wrap.purpose)=
    (t.tenant_id,t.attempt_id,t.runtime_id,'wrap')
CROSS JOIN LATERAL (SELECT convert_from(t.canonical_body,'UTF8')::json AS body) pair
CROSS JOIN LATERAL v2_voice.callback_physical_terminal_pilot_slot(pair.body->'station',t.anchor_digest,s.switch_core,
    'station_terminal',s.station_leg,s.bridge_sequence,s.pickup_projected_at,t.capture_until) ts
CROSS JOIN LATERAL v2_voice.callback_physical_terminal_pilot_slot(pair.body->'recipient',t.anchor_digest,s.switch_core,
    'recipient_terminal',s.recipient_leg,s.bridge_sequence,s.pickup_projected_at,t.capture_until) tr
WHERE SESSION_USER='v2_bootstrap' AND CURRENT_USER='v2_bootstrap' AND current_database()='poutine_v2'
  AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
  AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
  AND (s.grant_id,s.switch_core,s.adapter_boot,s.station_leg,s.recipient_leg,s.original_deadline,s.pickup_revision,s.pickup_event_id,
        s.interaction_id,s.agent_id,s.queue_id,s.bridge_sequence,s.bridge_commit_at,s.pickup_projected_at,s.readiness_nonce,s.proof_digest)=
    ('${a.grantId}','${plan.switchCore}','${plan.adapterBoot}','${a.station}','${a.recipient}','${c.deadline}',${p.revision},'${p.eventId}',
        '${plan.interaction}','${plan.agent}','${plan.queue}',${a.bridgeSequence},'${a.commitAt}','${p.projectedAt}','${a.nonce}',decode('${a.proofDigest}','hex'))
  AND s.work_state='callback_active' AND s.work_revision=s.pickup_revision AND r.state='connected' AND claim.settled_at IS NULL
  AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps w WHERE (w.tenant_id,w.attempt_id)=(t.tenant_id,t.attempt_id))
  AND worker.enabled AND worker.connected_enabled AND e.connected_lease_id IS NOT NULL
  AND used.claimed_at>=greatest(e.requested_at,worker.not_before) AND used.claimed_at<least(e.deadline,worker.not_after)
  AND t.station_raw_at>=greatest(used.claimed_at,s.bridge_commit_at) AND t.recipient_raw_at>=greatest(used.claimed_at,s.bridge_commit_at)
  AND greatest(t.station_raw_at,t.recipient_raw_at)<=e.deadline
  AND report.enabled AND report.role_oid='v2_callback_physical_terminal_report_runtime_local'::regrole
  AND report.leaf_fingerprint=decode('${terminalReportLeaf}','hex') AND t.capture_until='${c.captureUntil}'
  AND t.recorded_at>=greatest(report.not_before,t.station_observed_at,t.recipient_observed_at) AND t.recorded_at<report.not_after
  AND wrap.enabled AND wrap.role_oid='v2_callback_physical_terminal_wrap_runtime_local'::regrole
  AND wrap.leaf_fingerprint=decode('${terminalWrapLeaf}','hex')
  AND sample.now>=greatest(wrap.not_before,report.not_before,t.recorded_at)
  AND sample.now<least(report.capture_until,report.not_after,wrap.not_after)
  AND sha256(t.canonical_body)=t.digest AND sha256(convert_to((pair.body->'anchor')::text,'UTF8'))=t.anchor_digest
  AND convert_to((pair.body->'anchor'->'pickup')::text,'UTF8')=${wire(pickup)}
  AND convert_to((pair.body->'anchor'->'bridge')::text,'UTF8')=s.native_body
  AND convert_to((pair.body->'anchor'->'v5')::text,'UTF8')=s.v5_body
  AND pair.body->'anchor'->>'bridgeGrantDigest'=encode(s.bridge_grant_digest,'hex')
  AND (pair.body->'anchor'->>'captureUntil')::timestamptz=t.capture_until
  AND t.canonical_body=v2_voice.callback_physical_terminal_pilot_compact(json_build_object(
        'version',6,'anchor',pair.body->'anchor','anchorDigest',encode(t.anchor_digest,'hex'),
        'station',pair.body->'station','recipient',pair.body->'recipient'))
  AND (ts.native_sequence,ts.raw_at,ts.observed_at,ts.receipt_digest,tr.native_sequence,tr.raw_at,tr.observed_at,tr.receipt_digest)=
      (t.station_sequence,t.station_raw_at,t.station_observed_at,t.station_digest,
       t.recipient_sequence,t.recipient_raw_at,t.recipient_observed_at,t.recipient_digest)
  AND (SELECT count(*) FROM v2_voice.callback_physical_terminal_pilot_sequences seq
      WHERE (seq.switch_core,seq.tenant_id,seq.attempt_id)=(t.switch_core,t.tenant_id,t.attempt_id)
      AND (seq.leg,seq.native_sequence) IN ((t.station_leg,t.station_sequence),(t.recipient_leg,t.recipient_sequence)))=2
LIMIT 2;
ROLLBACK;`;
}

async function readInstalledPhysicalWrapProof(sql, input, now = Date.now) {
    const scope = installedScope(input, now());
    const query = wrapProofSQL(scope);
    const capture = micros(scope.custody.captureUntil);
    let output;
    // Only a successful read with no rows is transient. Never retry a
    // malformed row, a failed query, or a missed original capture window.
    for (let retry = 0; retry < 4; retry++) {
        if (BigInt(now()) * 1000n >= capture) throw new Error(expired);
        output = await sql(query);
        if (typeof output !== 'string' || output.trim() || retry === 3) break;
        await delay(75);
    }
    let row;
    try { row = typeof output === 'string' && output.length < 1024 && JSON.parse(output); } catch { throw new Error(unavailable); }
    const { custody, anchor } = scope;
    requireExact(row && Object.keys(row).join('|') === 'tenant|attempt|runtime|grantId|digest|observedAt|deadline' &&
        row.tenant === custody.tenant && row.attempt === custody.attempt && row.runtime === custody.runtime &&
        row.grantId === anchor.grantId && typeof row.digest === 'string' && digest.test(row.digest));
    const cutoff = micros(row.deadline);
    const observed = micros(row.observedAt);
    const deadline = Number(cutoff / 1000n);
    requireExact(cutoff <= micros(custody.captureUntil) && observed < cutoff && observed >= micros(anchor.commitAt));
    if (deadline <= now()) throw new Error(expired);
    return Object.freeze({ kind: 'verified-installed-terminal', tenant: row.tenant, attempt: row.attempt, runtime: row.runtime,
        grantId: row.grantId, digest: row.digest, deadline, ready: true });
}

module.exports = { readInstalledPhysicalWrapProof };
