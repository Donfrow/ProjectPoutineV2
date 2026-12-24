function Assert-Callback333ColdRestart($Identity) {
    $restart = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'Callback333ColdRestart.json') -Raw | ConvertFrom-Json
    $live = & (Join-Path $PSScriptRoot 'Test-Callback333RestartGuard.ps1') | ConvertFrom-Json
    if ($live.podUID -cne $restart.podUID -or $live.pod -cne $restart.pod -or $live.core -cne $restart.acceptanceVoiceCore -or
        $restart.postgresPod -cne '86ef0fae-7166-41d5-9391-5ddd881b969b' -or
        $restart.acceptancePlatformPod -cne '8c74db59-9e36-4488-9c65-8e2172ad77b2') {
        throw 'The replacement cold trial workload changed.'
    }
    # Only Kubernetes checks consume this copy. SQL always uses the original trial identity.
    foreach ($field in 'pod','podUID','acceptanceVoiceCore','postgresPod','acceptancePlatformPod') {
        $Identity.$field = $restart.$field
    }
}

function Get-Callback333ColdFailureProof {
    $root=(Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '../..')).Path
    . (Join-Path $PSScriptRoot 'CallbackStationReplacementTransition.ps1')
    $current=Get-Callback333NoAnswerIdentity
    $prior=Get-Callback333NoAnswerPredecessorProof (Join-Path $root '.cache/ppv2-333-installed-candidate/platform-fifth-chrome.json') -RetainedHistory
    $older=[IO.File]::ReadAllText((Join-Path $PSScriptRoot 'Read-CallbackStationNineteenthPredecessor.sql')).Trim().TrimEnd(';')
    $tenant=$current.tenant
    $roles="'v2_callback_browser_link_runtime','v2_callback_station_service_executor','v2_callback_station_witness','v2_callback_park_witness','v2_callback_recipient_eligibility','v2_callback_physical_custody_witness','v2_callback_physical_custody_transfer','v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply'"
    $core='425d1ff6-2828-4e52-a70e-1e564eb83d34'
    if ($current.podUID -cne 'e080c592-e75c-4089-85ec-74b3a9e2c153' -or $current.acceptanceVoiceCore -cne $core) {
        throw 'The archived failed 06 Voice scope changed.'
    }
    @"
SELECT ($older) AND ($prior) AND EXISTS (
  SELECT FROM v2_voice.callback_reservations r JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
  JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
  WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id,r.queue_id,r.binding,r.deadline,r.offer_revision,r.state,
      i.callback_source_id,i.enqueued_at,i.state,i.revision)=
    ('$tenant','a85d3895-d28f-4a64-b724-d86e7c164b49','3c7cff24-983f-4590-8b50-6515d4f7b148',
     '$($current.agent)','$($current.queue)','$($current.binding)','2026-12-17T15:58:31.692709Z',2,'expired',
     '2b003a22-cafe-416f-85b1-9a7cd1588e0e','2026-12-17T15:57:37.014885Z','callback_waiting',4)
  AND i.assigned_agent_id IS NULL AND NOT a.available AND clock_timestamp()>r.deadline+interval '10 seconds')
  AND (SELECT count(*) FROM v2_voice.callback_reservations WHERE tenant_id='$tenant')=1
  AND (SELECT count(*) FROM v2_routing.interactions WHERE tenant_id='$tenant' AND work_kind='callback')=1
  AND EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE (tenant_id,runtime_id,switch_core,binding,queue_id)=
      ('$tenant','$($current.runtime)','$core','$($current.binding)','$($current.queue)') AND retired_at=drained_at AND retired_at>'2026-12-17T15:58:31.692709Z')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_intents WHERE tenant_id='$tenant' AND (enabled OR claimed_at IS NOT NULL))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_preparations WHERE tenant_id='$tenant' AND enabled)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_recipient_eligibility_preparations WHERE tenant_id='$tenant' AND enabled)
  AND EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE (tenant_id,station_generation,voice_pod,switch_core)=
      ('$tenant','$($current.generation)','$($current.podUID)','$core') AND NOT enabled)
  AND NOT EXISTS (SELECT FROM v2_identity.sessions WHERE tenant_id='$tenant' AND expires_at>clock_timestamp())
  AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_browser_station_links WHERE tenant_id='$tenant' AND (enabled OR ready_at IS NOT NULL))
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_grants WHERE tenant_id='$tenant' AND enabled)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE tenant_id='$tenant' OR settled_at IS NULL)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_333_06_live_intake)
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_actor_ownership WHERE tenant_id='$tenant')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry WHERE tenant_id='$tenant')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry WHERE tenant_id='$tenant')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipts WHERE tenant_id='$tenant')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_outcomes WHERE tenant_id='$tenant')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_preflight_faults WHERE tenant_id='$tenant')
  AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes WHERE tenant_id='$tenant')
  AND (SELECT count(*) FROM pg_authid a WHERE a.rolname IN ($roles) AND NOT a.rolcanlogin AND a.rolpassword IS NULL
      AND NOT EXISTS (SELECT FROM pg_stat_activity s WHERE s.usesysid=a.oid))=10
  AND session_user='v2_bootstrap' AND inet_server_addr() IS NULL AND (SELECT system_identifier FROM pg_control_system())=7714077369538420775
  AND (SELECT oid FROM pg_database WHERE datname=current_database())=16384
"@
}
