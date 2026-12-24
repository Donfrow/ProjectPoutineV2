'use strict';

const { performance } = require('node:perf_hooks');
const { setTimeout: delay } = require('node:timers/promises');

const uuid = /^(?!00000000-0000-0000-0000-000000000000$)[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const timestamp = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,6})?Z$/;

function exactResumeQuery(scope, receipt) {
    const { tenant, attempt, runtime, interaction, queue, binding, source, originalEnqueuedAt, terminalDigest } = scope;
    const { requestId, revision, dueAt } = receipt;
    if (![tenant, attempt, runtime, interaction, queue, binding, source, requestId].every(value => uuid.test(value)) ||
        ![originalEnqueuedAt, dueAt].every(value => timestamp.test(value) && Number.isFinite(Date.parse(value))) ||
        !/^[a-f0-9]{64}$/.test(terminalDigest) || !Number.isSafeInteger(revision) || revision < 6 || revision >= Number.MAX_SAFE_INTEGER) {
        throw new Error('The Call Later resume readback requires the original installed scope.');
    }
    return `SELECT CASE
      WHEN i.state='callback_deferred' AND i.revision=e.deferred_revision AND d.due_at=e.due_at AND h.action IS NULL
          THEN CASE WHEN clock_timestamp()<e.due_at THEN 'before_due' ELSE 'pending' END
      WHEN i.state='callback_waiting' AND i.revision=e.deferred_revision+1 AND d.interaction_id IS NULL AND h.action='resume'
          AND h.occurred_at>=e.due_at AND h.scheduled_seconds=e.scheduled_seconds
          AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.occurred_at)=
            (e.tenant_id,e.interaction_id,i.revision,'interaction.callback_resumed',h.occurred_at))=1 THEN 'resumed'
      END
    FROM v2_voice.callback_local_manual_deferral_receipts m
    JOIN v2_voice.callback_local_deferral_episodes e USING (tenant_id,attempt_id)
    JOIN v2_voice.callback_physical_terminal_pilot_receipts t ON (t.tenant_id,t.attempt_id,t.runtime_id,t.digest)=
      (m.tenant_id,m.attempt_id,m.runtime_id,m.wrap_receipt_digest)
    JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id,c.runtime_id,c.switch_core)=
      (t.tenant_id,t.attempt_id,t.runtime_id,t.switch_core)
    JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id,i.enqueued_at)=
      (e.tenant_id,e.interaction_id,e.queue_id,e.source_task,e.original_enqueued_at)
    JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.binding,r.queue_id,r.agent_id)=
      (e.tenant_id,e.attempt_id,e.interaction_id,e.binding,e.queue_id,e.agent_id)
    LEFT JOIN v2_voice.callback_local_deferral_due d ON (d.tenant_id,d.interaction_id)=(e.tenant_id,e.interaction_id)
    LEFT JOIN v2_voice.callback_local_deferral_transitions h ON (h.tenant_id,h.interaction_id,h.deferred_revision,h.due_at)=
      (e.tenant_id,e.interaction_id,e.deferred_revision,e.due_at)
    WHERE (m.tenant_id,m.attempt_id,m.runtime_id,m.interaction_id,m.request_id,m.wrap_receipt_digest)=
      ('${tenant}','${attempt}','${runtime}','${interaction}','${requestId}',decode('${terminalDigest}','hex'))
      AND (e.queue_id,e.binding,e.source_task,e.original_enqueued_at,e.deferred_revision,e.due_at,e.source_kind,e.source_key)=
      ('${queue}','${binding}','${source}','${originalEnqueuedAt}',${revision},'${dueAt}','manual',m.request_id)
      AND e.scheduled_seconds=60 AND e.attempt_count=1 AND e.deferred_revision=m.wrap_revision+1
      AND (SELECT count(*) FROM v2_voice.callback_local_deferral_episodes x WHERE (x.tenant_id,x.interaction_id)=
        (e.tenant_id,e.interaction_id))=1
      AND (c.settled_at,c.settlement_kind,c.station_leg,c.evidence_at)=(e.occurred_at,'station-terminal',t.station_leg,t.station_raw_at)
      AND r.state='manual_deferred' AND i.assigned_agent_id IS NULL
      AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind,o.occurred_at)=
        (e.tenant_id,e.interaction_id,e.deferred_revision,'interaction.callback_deferred',e.occurred_at))=1;`;
}

async function waitForInstalledCallLaterResume(sql, scope, receipt) {
    const query = exactResumeQuery(scope, receipt);
    // The installed acceptance fixture presets a one-minute delay.
    const timeLeft = Date.parse(receipt.dueAt) + 30000 - Date.now();
    if (timeLeft <= 0 || timeLeft > 90000) throw new Error('The original installed deferral verification window closed.');
    const stop = performance.now() + timeLeft;
    let observedBeforeDue = false;
    while (performance.now() < stop) {
        const state = (await sql(query)).trim();
        if (state === 'resumed' && observedBeforeDue && performance.now() < stop) {
            return { revision: receipt.revision + 1, source: scope.source, observedBeforeDue };
        }
        if (state === 'before_due') observedBeforeDue = true;
        else if (state !== 'pending') throw new Error('Installed readback did not verify both sides of the original Call Later deadline.');
        await delay(Math.max(0, Math.min(1000, stop - performance.now())));
    }
    throw new Error('The installed worker did not resume the original scoped deferral before the readback deadline.');
}

module.exports = { waitForInstalledCallLaterResume };
