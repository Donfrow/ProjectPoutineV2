'use strict';

const { performance } = require('node:perf_hooks');
const { setTimeout: delay } = require('node:timers/promises');

const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const digest = /^(?!0{64}$)[a-f0-9]{64}$/;
const utc = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?Z$/;
const roles = { station: 'v2_callback_no_answer_station_report', recipient: 'v2_callback_no_answer_recipient_report' };
const timestamp = column => `to_char(${column} AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`;
const validTime = value => typeof value === 'string' && utc.test(value) && Number.isFinite(Date.parse(value));
const exactMicros = value => value.slice(0, 19) + (value.slice(19, -1).slice(1) + '000000').slice(0, 6);

function verifyScope(scope) {
    if (!scope || !['tenant', 'attempt', 'runtime', 'interaction', 'queue', 'binding', 'source', 'agent', 'switchCore',
        'adapterBoot', 'cohort', 'nonce', 'acquisitionToken'].every(key => typeof scope[key] === 'string' && uuid.test(scope[key])) ||
        !['claimDeadline', 'originalEnqueuedAt'].every(key => validTime(scope[key])) ||
        !['stationLeaf', 'recipientLeaf', 'applyLeaf', 'planDigest'].every(key => typeof scope[key] === 'string' && digest.test(scope[key])) ||
        new Set([scope.stationLeaf, scope.recipientLeaf, scope.applyLeaf]).size !== 3 ||
        !Number.isSafeInteger(scope.offerRevision) || scope.offerRevision < 1 || scope.offerRevision > Number.MAX_SAFE_INTEGER - 3) {
        throw new Error('Missing exact installed no-answer proof scope.');
    }
}

function liveOwnership(scope, record) {
    const trial = require('./Callback333NoAnswerProfile.cjs').trialNumber(
        scope.replacementScope === undefined ? '333dec1606' : scope.replacementScope);
    return `JOIN v2_voice.callback_local_no_answer_actor_ownership o ON (o.tenant_id,o.attempt_id,o.runtime_id)=
        (${record}.tenant_id,${record}.attempt_id,${record}.runtime_id)
      JOIN v2_voice.callback_333_${trial}_live_intake k ON (k.tenant_id,k.attempt_id,k.runtime_id,k.nonce,k.acquisition_token,k.cohort_id,k.plan_digest)=
        (o.tenant_id,o.attempt_id,o.runtime_id,o.nonce,o.acquisition_token,'${scope.cohort}',decode('${scope.planDigest}','hex'))
      JOIN v2_voice.callback_333_${trial}_live_commission c ON (c.cohort_id,c.tenant_id,c.runtime_id,c.queue_id,c.binding,c.core,c.scope)=
        (k.cohort_id,k.tenant_id,k.runtime_id,'${scope.queue}','${scope.binding}','${scope.switchCore}','333dec16${trial}')
      JOIN v2_voice.callback_local_station_operator_plans op ON (op.tenant_id,op.station_generation,op.plan_digest)=
        (k.tenant_id,c.generation,k.plan_digest)
      JOIN v2_voice.callback_enrollment_qa_authority g_scope ON (g_scope.tenant_id,g_scope.station_generation,g_scope.voice_pod,g_scope.switch_core,g_scope.adapter_boot)=
        (c.tenant_id,c.generation,c.voice_pod,c.core,'${scope.adapterBoot}')
      JOIN v2_voice.callback_browser_station_links l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.ready_at,l.ready_until,l.claim_proof_digest)=
        (k.tenant_id,k.attempt_id,k.runtime_id,k.ready_at,k.ready_until,k.ready_digest)`;
}

function liveOwnerFence(scope) {
    return `(o.nonce,o.acquisition_token)=('${scope.nonce}','${scope.acquisitionToken}')
      AND c.leaves=ARRAY[decode('${scope.stationLeaf}','hex'),decode('${scope.recipientLeaf}','hex'),decode('${scope.applyLeaf}','hex')]
      AND o.leaves=c.leaves AND c.not_before<=o.acquired_at AND o.apply_until<=c.not_after`;
}

function sameOwner(row, scope) {
    return row?.tenant === scope.tenant && row.attempt === scope.attempt && row.runtime === scope.runtime &&
        row.nonce === scope.nonce && row.acquisitionToken === scope.acquisitionToken;
}

async function readProof(sql, query, signal) {
    const output = await sql(query, signal);
    if (signal?.aborted || typeof output !== 'string' || Buffer.byteLength(output) > 1024) {
        throw new Error('Invalid independent no-answer readback.');
    }
    try { return JSON.parse(output); } catch { throw new Error('No exact independent no-answer readback.'); }
}

const maxRingingStartMicros = 2650000;
const progressMicros = receipt => `(convert_from(${receipt}.canonical_body,'UTF8')::jsonb->>'nativeProgressUtcMicros')::bigint`;
const ringingGap = receipt => `(${progressMicros(receipt)}-extract(epoch FROM l.ready_at)*1000000)::bigint`;
const ringingFields = receipt => `,'browserReadyAt',${timestamp('l.ready_at')},'nativeProgressUtcMicros',${progressMicros(receipt)}::text,
        'browserReadyToRingingMicros',${ringingGap(receipt)}`;

function validRingingProof(row) {
    if (!validTime(row?.browserReadyAt) || !/^[1-9][0-9]{0,18}$/.test(row.nativeProgressUtcMicros ?? '') ||
        typeof row.nativeProgressUtcMicros !== 'string' || !Number.isSafeInteger(row.browserReadyToRingingMicros) ||
        row.browserReadyToRingingMicros < 0 || row.browserReadyToRingingMicros > maxRingingStartMicros) return false;
    const ready = exactMicros(row.browserReadyAt);
    const readyMicros = BigInt(Date.parse(`${ready.slice(0, 19)}Z`)) * 1000n + BigInt(ready.slice(19));
    return BigInt(row.nativeProgressUtcMicros) - readyMicros === BigInt(row.browserReadyToRingingMicros);
}

async function readInstalledNoAnswerReceipt(sql, scope, expectedDigest, signal) {
    verifyScope(scope);
    const role = Object.hasOwn(roles, scope.role) ? roles[scope.role] : undefined;
    if (!role || typeof expectedDigest !== 'string' || !digest.test(expectedDigest)) throw new Error('Invalid no-answer receipt identity.');
    const leaf = scope[scope.role + 'Leaf'];
    const recipient = scope.role === 'recipient';
    const query = `SELECT json_build_object('tenant',r.tenant_id,'attempt',r.attempt_id,'runtime',r.runtime_id,
        'nonce',o.nonce,'acquisitionToken',o.acquisition_token,'role',r.kind,'digest',encode(r.digest,'hex')${recipient ? ringingFields('r') : ''})
      FROM v2_voice.callback_local_no_answer_receipts r
      JOIN v2_voice.callback_local_no_answer_receipt_registry g ON
        (g.tenant_id,g.attempt_id,g.runtime_id,g.kind,g.role_oid,g.leaf_fingerprint)=
        (r.tenant_id,r.attempt_id,r.runtime_id,r.kind,r.role_oid,r.leaf_fingerprint)
      ${liveOwnership(scope, 'r')}
      JOIN v2_voice.callback_reservations v ON (v.tenant_id,v.attempt_id,v.interaction_id,v.deadline)=
        (r.tenant_id,r.attempt_id,r.interaction_id,r.original_deadline)
      WHERE (r.tenant_id,r.attempt_id,r.runtime_id,r.interaction_id,r.switch_core,r.adapter_boot,r.original_deadline,
        r.reserved_revision,r.kind,r.role_oid,r.leaf_fingerprint,r.digest,v.queue_id,v.binding,v.agent_id,c.cohort_id,o.nonce,o.acquisition_token)=
        ('${scope.tenant}','${scope.attempt}','${scope.runtime}','${scope.interaction}','${scope.switchCore}','${scope.adapterBoot}',
         '${scope.claimDeadline}',${scope.offerRevision + 1},'${scope.role}','${role}'::regrole,decode('${leaf}','hex'),
         decode('${expectedDigest}','hex'),'${scope.queue}','${scope.binding}','${scope.agent}','${scope.cohort}','${scope.nonce}','${scope.acquisitionToken}')
      AND ${liveOwnerFence(scope)}
      AND (g.not_before,g.capture_until,g.not_after,g.enabled)=(o.acquired_at,o.capture_until,o.capture_until,o.closed_at IS NULL)
      AND r.digest=sha256(r.canonical_body) AND r.ready_until=l.ready_until AND r.observed_at<g.capture_until
      AND r.recorded_at<g.not_after AND r.observed_at>=g.not_before
      ${recipient ? `AND ${ringingGap('r')} BETWEEN 0 AND ${maxRingingStartMicros}` : ''};`;
    const row = await readProof(sql, query, signal);
    if (!sameOwner(row, scope) || row.role !== scope.role || row.digest !== expectedDigest ||
        (recipient && !validRingingProof(row)) || signal?.aborted) {
        throw new Error('The independent no-answer receipt did not match the original actor.');
    }
    return row;
}

function exactOutcomeSelection(scope, plan) {
    verifyScope(scope);
    const { input } = plan ?? {};
    if (!input || input.tenant !== scope.tenant || input.attempt !== scope.attempt || input.runtime !== scope.runtime ||
        ![input.stationDigest, input.recipientDigest].every(value => typeof value === 'string' && digest.test(value)) ||
        input.stationDigest === input.recipientDigest) throw new Error('No-answer outcome requires the two exact receipt identities.');
    return {
        tables: `FROM v2_voice.callback_local_no_answer_outcomes f
      JOIN v2_voice.callback_local_no_answer_apply_registry a ON (a.tenant_id,a.attempt_id,a.runtime_id)=
        (f.tenant_id,f.attempt_id,f.runtime_id)
      ${liveOwnership(scope, 'f')}
      JOIN v2_voice.callback_local_deferral_episodes e ON (e.tenant_id,e.interaction_id,e.attempt_id,e.agent_id,e.source_kind,e.source_key,
        e.deferred_revision,e.attempt_count,e.original_enqueued_at,e.occurred_at,e.due_at)=
        (f.tenant_id,f.interaction_id,f.attempt_id,f.agent_id,'no_answer',f.attempt_id,f.revision,f.customer_attempt_count,
         f.original_enqueued_at,f.occurred_at,f.due_at)
      JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id)=(f.tenant_id,f.attempt_id,f.interaction_id,f.agent_id)
      JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id,i.enqueued_at)=
        (e.tenant_id,e.interaction_id,e.queue_id,e.source_task,e.original_enqueued_at)
      JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.queue_id,q.binding,q.source_task)=
        (i.tenant_id,i.id,i.queue_id,r.binding,e.source_task)
      JOIN v2_voice.callback_local_no_answer_receipts sr ON (sr.tenant_id,sr.attempt_id,sr.runtime_id,sr.kind,sr.digest,sr.role_oid,sr.leaf_fingerprint)=
        (f.tenant_id,f.attempt_id,f.runtime_id,'station',f.station_digest,'v2_callback_no_answer_station_report'::regrole,decode('${scope.stationLeaf}','hex'))
      JOIN v2_voice.callback_local_no_answer_receipts rr ON (rr.tenant_id,rr.attempt_id,rr.runtime_id,rr.kind,rr.digest,rr.role_oid,rr.leaf_fingerprint)=
        (f.tenant_id,f.attempt_id,f.runtime_id,'recipient',f.recipient_digest,'v2_callback_no_answer_recipient_report'::regrole,decode('${scope.recipientLeaf}','hex'))
      JOIN v2_voice.callback_station_claims sc ON (sc.tenant_id,sc.attempt_id,sc.runtime_id,sc.station_leg,sc.evidence_at,sc.settled_at,sc.settlement_kind)=
        (f.tenant_id,f.attempt_id,f.runtime_id,sr.station_leg,sr.terminal_raw_at,f.occurred_at,'station-terminal')
      JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id,j.station_leg,j.recipient_leg,j.station_terminal_seq,j.station_terminal_at,
        j.recipient_terminal_seq,j.recipient_terminal_at,j.finalized_at,j.final_outcome)=
        (f.tenant_id,f.attempt_id,sr.station_leg,rr.recipient_leg,sr.sequence,sr.terminal_raw_at,rr.sequence,rr.terminal_raw_at,f.occurred_at,'no-bridge')
      LEFT JOIN v2_voice.callback_local_deferral_due d ON (d.tenant_id,d.interaction_id)=(i.tenant_id,i.id)
      LEFT JOIN v2_voice.callback_local_deferral_transitions h ON (h.tenant_id,h.interaction_id,h.deferred_revision,h.due_at)=
        (e.tenant_id,e.interaction_id,e.deferred_revision,e.due_at)`,
        facts: `(f.tenant_id,f.attempt_id,f.runtime_id,f.interaction_id,f.agent_id,r.queue_id,r.binding,e.source_task,f.original_enqueued_at,
        r.deadline,f.station_digest,f.recipient_digest,a.role_oid,a.leaf_fingerprint)=
        ('${scope.tenant}','${scope.attempt}','${scope.runtime}','${scope.interaction}','${scope.agent}','${scope.queue}','${scope.binding}',
         '${scope.source}','${scope.originalEnqueuedAt}','${scope.claimDeadline}',decode('${input.stationDigest}','hex'),
         decode('${input.recipientDigest}','hex'),'v2_callback_no_answer_apply'::regrole,decode('${scope.applyLeaf}','hex'))
      AND ${liveOwnerFence(scope)}
      AND (a.not_before,a.not_after,a.enabled)=(o.acquired_at,o.apply_until,o.closed_at IS NULL)
      AND f.occurred_at>=greatest(a.not_before,r.deadline,sr.recorded_at,rr.recorded_at) AND f.occurred_at<a.not_after
      AND r.state='no_answer_deferred' AND f.interaction_state='callback_deferred' AND f.revision=r.offer_revision+2
      AND i.work_kind='callback' AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL AND f.customer_attempt_count=1 AND f.max_attempts=3
      AND i.external_id='callback:'||q.id::text AND e.scheduled_seconds=60 AND f.due_at=f.occurred_at+interval '1 minute'
      AND sr.digest=sha256(sr.canonical_body) AND rr.digest=sha256(rr.canonical_body) AND j.bridge_at IS NULL AND j.bridge_claimed_at IS NULL
      AND ${ringingGap('rr')} BETWEEN 0 AND ${maxRingingStartMicros}
      AND (SELECT count(*) FROM v2_voice.callback_local_deferral_episodes z WHERE (z.tenant_id,z.interaction_id)=(f.tenant_id,f.interaction_id))=1
      AND (SELECT count(*) FROM v2_routing.outbox z WHERE (z.tenant_id,z.interaction_id,z.revision,z.event_kind,z.agent_id,z.occurred_at)=
          (f.tenant_id,f.interaction_id,f.revision,'interaction.callback_deferred',f.agent_id,f.occurred_at))=1
      AND (SELECT count(*) FROM v2_voice.callback_local_no_answer_outcomes z WHERE (z.tenant_id,z.interaction_id)=(f.tenant_id,f.interaction_id))=1
      AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults z WHERE (z.tenant_id,z.interaction_id)=(f.tenant_id,f.interaction_id))`,
    };
}

const scheduled = `i.state='callback_deferred' AND i.revision=e.deferred_revision AND (d.revision,d.due_at)=(e.deferred_revision,e.due_at)
      AND h.action IS NULL AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_transitions z
          WHERE (z.tenant_id,z.interaction_id)=(e.tenant_id,e.interaction_id))`;

function matchesOutcome(row, scope) {
    return row?.attempt === scope.attempt && row.interactionId === scope.interaction && row.revision === scope.offerRevision + 2 &&
        row.state === 'callback_deferred' && row.customerAttemptCount === 1 && validRingingProof(row) &&
        [row.occurredAt, row.dueAt, row.originalEnqueuedAt].every(validTime) &&
        exactMicros(row.originalEnqueuedAt) === exactMicros(scope.originalEnqueuedAt) &&
        exactMicros(row.dueAt).slice(19) === exactMicros(row.occurredAt).slice(19) && Date.parse(row.dueAt) - Date.parse(row.occurredAt) === 60000;
}

async function readInstalledNoAnswerOutcome(sql, scope, plan, signal) {
    const { tables, facts } = exactOutcomeSelection(scope, plan);
    const query = `SELECT json_build_object('attempt',f.attempt_id,'interactionId',f.interaction_id,'revision',f.revision,
        'state',f.interaction_state,'customerAttemptCount',f.customer_attempt_count,'dueAt',${timestamp('f.due_at')},
        'occurredAt',${timestamp('f.occurred_at')},'originalEnqueuedAt',${timestamp('f.original_enqueued_at')}${ringingFields('rr')})
      ${tables} WHERE ${facts} AND (${scheduled}) AND clock_timestamp()<f.due_at;`;
    const row = await readProof(sql, query, signal);
    if (!matchesOutcome(row, scope) || signal?.aborted) {
        throw new Error('The independent no-answer outcome did not preserve the original work and separate retry budget.');
    }
    return row;
}

async function waitForInstalledNoAnswerResume(sql, scope, plan, outcome, signal) {
    const { tables, facts } = exactOutcomeSelection(scope, plan);
    if (!matchesOutcome(outcome, scope)) throw new Error('The no-answer resume proof requires the original durable due receipt.');
    const timeLeft = Date.parse(outcome.dueAt) + 30000 - Date.now();
    if (timeLeft <= 0 || timeLeft > 90000) throw new Error('The original installed no-answer resume window closed.');
    const deadline = AbortSignal.timeout(timeLeft);
    const readSignal = signal ? AbortSignal.any([deadline, signal]) : deadline;
    const query = `SELECT json_build_object('status',CASE
      WHEN ${scheduled} THEN CASE WHEN clock_timestamp()<e.due_at THEN 'before_due' ELSE 'pending' END
      WHEN i.state='callback_waiting' AND i.revision=e.deferred_revision+1 AND d.interaction_id IS NULL AND h.action='resume'
        AND h.occurred_at>=e.due_at AND h.scheduled_seconds=e.scheduled_seconds
        AND (SELECT count(*) FROM v2_voice.callback_local_deferral_transitions z WHERE (z.tenant_id,z.interaction_id)=(e.tenant_id,e.interaction_id))=1
        AND (SELECT count(*) FROM v2_routing.outbox z WHERE (z.tenant_id,z.interaction_id,z.revision,z.event_kind,z.occurred_at)=
          (e.tenant_id,e.interaction_id,i.revision,'interaction.callback_resumed',h.occurred_at))=1 THEN 'resumed' END,
      'revision',i.revision,'source',e.source_task,'resumedAt',${timestamp('h.occurred_at')})
      ${tables} WHERE ${facts} AND (f.revision,f.due_at,f.occurred_at)=(${outcome.revision},'${outcome.dueAt}','${outcome.occurredAt}');`;
    const cutoff = performance.now() + timeLeft;
    let observedBeforeDue = false;
    while (!readSignal.aborted && performance.now() < cutoff) {
        const row = await readProof(sql, query, readSignal);
        if (row?.source !== scope.source) throw new Error('No-answer resume did not preserve the original source.');
        if (row.status === 'resumed' && observedBeforeDue && performance.now() < cutoff && row.revision === outcome.revision + 1 &&
            validTime(row.resumedAt) && Date.parse(row.resumedAt) >= Date.parse(outcome.dueAt)) {
            return { revision: row.revision, source: row.source, resumedAt: row.resumedAt, observedBeforeDue };
        }
        if (row.status === 'before_due' && row.revision === outcome.revision) observedBeforeDue = true;
        else if (row.status !== 'pending' || row.revision !== outcome.revision) {
            throw new Error('No-answer resume did not verify both sides of the original due time.');
        }
        await delay(Math.max(0, Math.min(1000, cutoff - performance.now())), undefined, { signal: readSignal });
    }
    throw new Error('The installed worker did not resume the original no-answer deferral in its readback window.');
}

module.exports = { readInstalledNoAnswerReceipt, readInstalledNoAnswerOutcome, waitForInstalledNoAnswerResume };
