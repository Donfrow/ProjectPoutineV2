SELECT json_build_object('scope',json_build_object('tenant',m.tenant_id,'attempt',m.attempt_id,'runtime',m.runtime_id,
    'interaction',m.interaction_id,'queue',e.queue_id,'binding',e.binding,'source',e.source_task,
    'originalEnqueuedAt',to_char(e.original_enqueued_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
    'terminalDigest',encode(m.wrap_receipt_digest,'hex')),
    'receipt',json_build_object('requestId',m.request_id,'revision',e.deferred_revision,
    'dueAt',to_char(e.due_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')))
FROM v2_voice.callback_local_deferral_episodes e JOIN v2_voice.callback_local_manual_deferral_receipts m USING (tenant_id,attempt_id,interaction_id)
JOIN station_retirement_qa.input i ON (m.tenant_id,m.attempt_id,m.runtime_id)=(i.tenant_id,i.attempt_id,i.runtime_id);
