function Get-Callback333ClaimedFailureProof {
    $shared = Get-Content -LiteralPath (Join-Path $PSScriptRoot '../voice/callback332/recoverclaim/prepark07.sql') -Raw
    @"
SELECT ($shared) AND EXISTS (
 SELECT FROM v2_voice.callback_reservations r
 JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
 JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
 JOIN v2_voice.callback_station_service_intents n USING (tenant_id,attempt_id,runtime_id)
 JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
 JOIN v2_voice.callback_recipient_eligibility_preparations e USING (tenant_id,attempt_id,runtime_id)
 JOIN v2_voice.callback_custody_preparations p USING (tenant_id,attempt_id,runtime_id)
 JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
 JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
 WHERE (c.tenant_id,c.attempt_id,c.runtime_id,c.settlement_kind,r.state,i.state,i.revision)=
 ('c7f6483a-b1a1-42fe-8e0e-823160274055','d2bdd32a-b3ea-4a27-bc3a-b824cab5c67b','96fc19eb-f513-4bf6-af0b-70aa1b6ee287',
 'runtime-drained','expired','callback_waiting',4)
 AND c.settled_at>=c.evidence_at AND c.evidence_at=v.drained_at AND v.retired_at=v.drained_at AND v.drained_at>c.deadline
 AND NOT a.available AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL
 AND NOT n.enabled AND NOT l.enabled AND NOT e.enabled AND NOT p.enabled
 AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants g WHERE g.tenant_id=c.tenant_id AND g.enabled)
 AND NOT EXISTS (SELECT FROM v2_identity.sessions s WHERE s.tenant_id=c.tenant_id AND s.expires_at>clock_timestamp()))
 AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE settled_at IS NULL)
 AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
 AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
 AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
 AND session_user='v2_bootstrap' AND inet_server_addr() IS NULL AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
 AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
"@
}
