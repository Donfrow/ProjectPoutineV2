'use strict';

const { createHash } = require('node:crypto');
const { performance } = require('node:perf_hooks');
const { setTimeout: delay } = require('node:timers/promises');

const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const timestamp = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?Z$/;
const digest = /^(?!0{64}$)[a-f0-9]{64}$/;

function validTime(value) {
    return typeof value === 'string' && timestamp.test(value) && Number.isFinite(Date.parse(value));
}

function platformRetryQuery(scope) {
    const { tenant, attempt, runtime, interaction, queue, binding, source, agent, requestId, switchCore, adapterBoot,
        claimLeaf, originalEnqueuedAt, originalDeadline, browserEpoch, offerRevision, platformMinutes } = scope;
    if (![tenant, attempt, runtime, interaction, queue, binding, source, agent, requestId, switchCore, adapterBoot]
        .every(value => typeof value === 'string' && uuid.test(value)) || typeof claimLeaf !== 'string' || !digest.test(claimLeaf) ||
        ![originalEnqueuedAt, originalDeadline].every(validTime) ||
        !Number.isSafeInteger(browserEpoch) || browserEpoch < 1 ||
        !Number.isSafeInteger(offerRevision) || offerRevision < 1 || offerRevision > Number.MAX_SAFE_INTEGER - 3 ||
        !Number.isInteger(platformMinutes) || platformMinutes < 1 || platformMinutes > 5) {
        throw new Error('The platform retry readback requires the exact installed scope and bounded policy.');
    }
    const utc = value => `to_char(${value} AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`;
    return `SELECT json_build_object(
      'state',CASE
        WHEN i.state='callback_deferred' AND i.revision=e.deferred_revision AND d.due_at=e.due_at
          AND d.revision=e.deferred_revision AND h.action IS NULL
        THEN CASE WHEN clock_timestamp()<e.due_at THEN 'before_due' ELSE 'pending' END
        WHEN i.state='callback_waiting' AND i.revision=e.deferred_revision+1 AND d.interaction_id IS NULL
          AND h.action='resume' AND h.occurred_at>=e.due_at AND h.scheduled_seconds=e.scheduled_seconds
          AND (SELECT count(*) FROM v2_routing.outbox o WHERE
            (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.occurred_at)=
            (e.tenant_id,e.interaction_id,i.revision,'interaction.callback_resumed',h.occurred_at) AND o.agent_id IS NULL)=1
        THEN 'resumed' END,
      'requestId',f.request_id,'revision',f.revision,'faultCount',f.platform_fault_count,'bodyDigest',encode(f.body_digest,'hex'),
      'observedAt',${utc('f.observed_at')},'occurredAt',${utc('f.occurred_at')},'dueAt',${utc('f.due_at')},
      'resumedAt',${utc('h.occurred_at')})
    FROM v2_voice.callback_local_preflight_faults f
    JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id)=
      (f.tenant_id,f.attempt_id,f.interaction_id,f.agent_id)
    JOIN v2_voice.callback_station_runtimes v ON (v.tenant_id,v.runtime_id,v.binding,v.queue_id,v.switch_core,v.adapter_boot)=
      (f.tenant_id,f.runtime_id,r.binding,r.queue_id,f.switch_core,f.adapter_boot)
    JOIN v2_voice.callback_station_service_intents x ON (x.tenant_id,x.attempt_id,x.runtime_id,x.request_id)=
      (f.tenant_id,f.attempt_id,f.runtime_id,f.request_id) AND x.claim_mode='browser' AND x.claimed_at IS NULL
    JOIN v2_voice.callback_station_service_grants g ON (g.tenant_id,g.attempt_id,g.runtime_id,g.purpose,g.role_oid,g.leaf_fingerprint)=
      (f.tenant_id,f.attempt_id,f.runtime_id,'claim','v2_callback_station_service_executor'::regrole,f.leaf_fingerprint)
    JOIN v2_voice.callback_browser_station_links l ON (l.tenant_id,l.attempt_id,l.runtime_id,l.adapter_boot,l.bound_epoch)=
      (f.tenant_id,f.attempt_id,f.runtime_id,f.adapter_boot,f.browser_epoch)
    JOIN v2_voice.callback_local_deferral_policy p ON (p.tenant_id,p.queue_id,p.binding)=(r.tenant_id,r.queue_id,r.binding)
    JOIN v2_voice.callback_local_deferral_episodes e ON
      (e.tenant_id,e.attempt_id,e.interaction_id,e.queue_id,e.binding,e.agent_id,e.source_kind,e.source_key,e.original_enqueued_at,
        e.deferred_revision,e.attempt_count,e.occurred_at,e.due_at)=
      (f.tenant_id,f.attempt_id,f.interaction_id,r.queue_id,r.binding,r.agent_id,'platform_fault',f.request_id,f.original_enqueued_at,
        f.revision,f.platform_fault_count,f.occurred_at,f.due_at)
    JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id,i.enqueued_at)=
      (e.tenant_id,e.interaction_id,e.queue_id,e.source_task,e.original_enqueued_at)
    JOIN v2_routing.interactions original ON (original.tenant_id,original.id,original.queue_id,original.enqueued_at)=
      (e.tenant_id,e.source_task,e.queue_id,e.original_enqueued_at) AND original.state='callback_converted'
    JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.queue_id,q.binding,q.source_task)=
      (e.tenant_id,e.interaction_id,e.queue_id,e.binding,e.source_task) AND q.recipient_kind='local_fixture' AND q.inbound_ended_at IS NOT NULL
    LEFT JOIN v2_voice.callback_local_deferral_due d ON (d.tenant_id,d.interaction_id)=(e.tenant_id,e.interaction_id)
    LEFT JOIN v2_voice.callback_local_deferral_transitions h ON (h.tenant_id,h.interaction_id,h.deferred_revision,h.due_at)=
      (e.tenant_id,e.interaction_id,e.deferred_revision,e.due_at)
    WHERE (f.tenant_id,f.attempt_id,f.runtime_id,f.interaction_id,r.queue_id,r.binding,e.source_task,f.agent_id,f.request_id,
      f.switch_core,f.adapter_boot,f.leaf_fingerprint,f.original_enqueued_at,r.deadline,f.browser_epoch,r.offer_revision)=
      ('${tenant}','${attempt}','${runtime}','${interaction}','${queue}','${binding}','${source}','${agent}','${requestId}',
       '${switchCore}','${adapterBoot}',decode('${claimLeaf}','hex'),'${originalEnqueuedAt}','${originalDeadline}',${browserEpoch},${offerRevision})
      AND f.stage='trunk_lookup_failed' AND f.platform_fault_count=1 AND f.max_platform_faults=3
      AND f.interaction_state='callback_deferred' AND f.revision=r.offer_revision+2 AND r.state='platform_fault_deferred'
      AND l.ready_at IS NOT NULL AND (f.observed_at>=greatest(l.ready_at,g.not_before) AND f.observed_at<=f.occurred_at
        AND f.occurred_at<least(l.ready_until,r.deadline,g.not_after) AND f.observed_at>=f.occurred_at-interval '5 seconds')
      AND p.platform_minutes=${platformMinutes} AND p.max_platform_faults=f.max_platform_faults
      AND e.scheduled_seconds=p.platform_minutes*60 AND e.due_at=e.occurred_at+make_interval(secs=>e.scheduled_seconds)
      AND i.work_kind='callback' AND i.assigned_agent_id IS NULL
      AND (SELECT count(*) FROM v2_voice.callback_local_deferral_episodes a WHERE
        (a.tenant_id,a.interaction_id)=(e.tenant_id,e.interaction_id))=1
      AND (SELECT count(*) FROM v2_routing.outbox o WHERE
        (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.occurred_at,o.agent_id)=
        (e.tenant_id,e.interaction_id,e.deferred_revision,'interaction.callback_platform_fault_deferred',e.occurred_at,e.agent_id))=1
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims a WHERE (a.tenant_id,a.attempt_id)=(f.tenant_id,f.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints a WHERE (a.tenant_id,a.attempt_id)=(f.tenant_id,f.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts a WHERE (a.tenant_id,a.attempt_id)=(f.tenant_id,f.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_execution_grants a WHERE (a.tenant_id,a.attempt_id)=(f.tenant_id,f.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grants a WHERE (a.tenant_id,a.attempt_id)=(f.tenant_id,f.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickups a WHERE (a.tenant_id,a.attempt_id)=(f.tenant_id,f.attempt_id))
      AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts a WHERE (a.tenant_id,a.attempt_id)=(f.tenant_id,f.attempt_id));`;
}

function decodeProof(output, scope) {
    let row;
    try {
        row = JSON.parse(output);
    } catch {
        throw new Error('Installed platform retry did not produce one exact durable proof.');
    }
    if (!row || !['before_due', 'pending', 'resumed'].includes(row.state) || row.requestId !== scope.requestId ||
        row.revision !== scope.offerRevision + 2 || row.faultCount !== 1 ||
        typeof row.bodyDigest !== 'string' || !digest.test(row.bodyDigest) ||
        ![row.observedAt, row.occurredAt, row.dueAt].every(validTime) ||
        (row.state === 'resumed' ? !validTime(row.resumedAt) : row.resumedAt !== null)) {
        throw new Error('Installed platform retry proof did not match the original attempt.');
    }
    // Go formats UTC time with up to six decimal places here and trims trailing zeroes.
    const observedAt = row.observedAt.replace(/(\.\d*?[1-9])0+Z$/, '$1Z').replace(/\.0+Z$/, 'Z');
    const body = JSON.stringify({ tenant: scope.tenant, attempt: scope.attempt, runtime: scope.runtime, request: scope.requestId,
        switchCore: scope.switchCore, observedAt, stage: 'trunk_lookup_failed' });
    if (row.bodyDigest !== createHash('sha256').update(body).digest('hex')) {
        throw new Error('Installed platform retry did not preserve the canonical native report.');
    }
    return row;
}

async function readInstalledPlatformRetry(sql, scope) {
    const proof = decodeProof(await sql(platformRetryQuery(scope)), scope);
    if (proof.state !== 'before_due') throw new Error('The original platform retry was not observed before its due time.');
    return proof;
}

async function waitForInstalledPlatformRetryResume(sql, scope, first) {
    const query = platformRetryQuery(scope);
    const original = decodeProof(JSON.stringify(first), scope);
    const timeLeft = Date.parse(original.dueAt) + 30000 - Date.now();
    if (original.state !== 'before_due' || timeLeft <= 0 || timeLeft > scope.platformMinutes * 60000 + 30000) {
        throw new Error('The original installed platform retry verification window closed.');
    }
    const stop = performance.now() + timeLeft;
    while (performance.now() < stop) {
        const row = decodeProof(await sql(query), scope);
        if (['requestId', 'revision', 'faultCount', 'bodyDigest', 'observedAt', 'occurredAt', 'dueAt'].some(key => row[key] !== original[key])) {
            throw new Error('Installed readback changed the original platform retry receipt.');
        }
        if (row.state === 'resumed' && performance.now() < stop) {
            return { revision: row.revision + 1, source: scope.source, originalEnqueuedAt: scope.originalEnqueuedAt, resumedAt: row.resumedAt };
        }
        await delay(Math.max(0, Math.min(1000, stop - performance.now())));
    }
    throw new Error('The installed worker did not resume the original scoped platform retry before the readback deadline.');
}

module.exports = { readInstalledPlatformRetry, waitForInstalledPlatformRetryResume };
