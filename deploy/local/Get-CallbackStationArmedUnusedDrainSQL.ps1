. (Join-Path $PSScriptRoot 'CallbackStationPublishedUnusedPins.ps1')

function Get-CallbackStationArmedUnusedDrainSQL([string] $PlanSQL, [switch] $Published, [switch] $ReadyUnclaimed, [switch] $AnsweredUnclaimed) {
    if (@(@($Published,$ReadyUnclaimed,$AnsweredUnclaimed) | Where-Object IsPresent).Count -gt 1) {
        throw 'Select one exact prepared recovery path.'
    }
    $prepSelect = ''
    $prepJoin = ''
    $prepLock = ''
    $prepChange = ''
    $prepInvalidReplay = ''
    $prepGuard = @'
          AND NOT EXISTS (SELECT FROM v2_voice.callback_recipient_eligibility_preparations c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
'@
    $browserGuard = 'AND l.checkout_at IS NULL AND l.answer_at IS NULL AND l.ready_at IS NULL'
    if ($Published -or $ReadyUnclaimed -or $AnsweredUnclaimed) {
        $noDownstreamReceipts = @('callback_physical_bridge_grants','callback_physical_park_proofs',
            'callback_physical_park_proof_sequences','callback_physical_pickups','callback_physical_connected_leases',
            'callback_connected_broker_claims','callback_connected_broker_confirmations','callback_physical_end_pilot_intents',
            'callback_physical_end_pilot_claims','callback_physical_terminal_pilot_sequences','callback_physical_terminal_pilot_wraps') |
            ForEach-Object { "AND NOT EXISTS (SELECT FROM v2_voice.$_ q WHERE (q.tenant_id,q.attempt_id)=(m.tenant_id,m.attempt_id))" }
        $prepSelect = ', pe.enabled AS eligibility_enabled, pc.enabled AS custody_enabled'
        $prepJoin = @'
        JOIN v2_voice.callback_recipient_eligibility_preparations pe USING (tenant_id,attempt_id,runtime_id)
        JOIN v2_voice.callback_custody_preparations pc USING (tenant_id,attempt_id,runtime_id)
'@
        $prepLock = ',pe,pc'
        if ($AnsweredUnclaimed) {
            $sixteenth = Get-CallbackStationSixteenthAnsweredUnclaimedPin
            $pins = @(Get-CallbackStationAnsweredUnclaimedPin; Get-CallbackStationEleventhAnsweredUnclaimedPin; $sixteenth)
            $answeredTuples = @($pins | ForEach-Object {
                "('$($_.Attempt)','$($_.Interaction)','$($_.Runtime)','$($_.CheckoutAt)',decode('$($_.LeaseDigest)','hex')," +
                "'$($_.AnswerAt)',decode('$($_.AnswerDigest)','hex'))"
            }) -join ', '
            $prepLock += ',l'
            $browserGuard = @"
          AND (m.attempt_id,r.interaction_id,l.runtime_id,l.checkout_at,l.lease_digest,l.answer_at,l.answer_digest) IN ($answeredTuples)
          AND h.armed_at<l.checkout_at AND l.checkout_at<l.answer_at AND l.answer_at<r.deadline
          AND l.ready_at IS NULL AND l.ready_until IS NULL AND l.claim_proof_digest IS NULL
          AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority q WHERE q.enabled)
          AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations q WHERE q.state IN ('reserved','connected'))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims q WHERE q.settled_at IS NULL)
          AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes q
                          WHERE q.drained_at IS NULL AND (q.tenant_id,q.runtime_id)<>(m.tenant_id,m.runtime_id))
          AND (m.attempt_id<>'$($sixteenth.Attempt)'::uuid OR (true
                $($noDownstreamReceipts -join [char]10)))
"@
        } elseif ($ReadyUnclaimed) {
            $readyPin = Get-CallbackStationReadyUnclaimedPin
            $shortReadyPin = Get-CallbackStationThirteenthReadyUnclaimedPin
            $pins = @($readyPin,$shortReadyPin)
            $prepLock += ',l'
            $browserGuard = @"
          AND (((m.attempt_id,r.interaction_id,l.runtime_id,l.checkout_at,l.lease_digest,l.answer_at,l.answer_digest,l.ready_at,
               l.ready_until,l.claim_proof_digest)=
              ('$($readyPin.Attempt)','$($readyPin.Interaction)','$($readyPin.Runtime)','$($readyPin.CheckoutAt)',decode('$($readyPin.LeaseDigest)','hex'),
               '$($readyPin.AnswerAt)',decode('$($readyPin.AnswerDigest)','hex'),'$($readyPin.ReadyAt)',
               '$($readyPin.Deadline)',decode('$($readyPin.ClaimProofDigest)','hex'))
                AND l.ready_until=r.deadline)
               OR ((m.attempt_id,r.interaction_id,l.runtime_id,l.checkout_at,l.lease_digest,l.answer_at,l.answer_digest,l.ready_at,
               l.ready_until,l.claim_proof_digest)=
              ('$($shortReadyPin.Attempt)','$($shortReadyPin.Interaction)','$($shortReadyPin.Runtime)','$($shortReadyPin.CheckoutAt)',decode('$($shortReadyPin.LeaseDigest)','hex'),
               '$($shortReadyPin.AnswerAt)',decode('$($shortReadyPin.AnswerDigest)','hex'),'$($shortReadyPin.ReadyAt)',
               '$($shortReadyPin.ReadyUntil)',decode('$($shortReadyPin.ClaimProofDigest)','hex'))
                AND l.ready_until<r.deadline
                AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority q WHERE q.enabled)
                AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations q WHERE q.state IN ('reserved','connected'))
                AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims q WHERE q.settled_at IS NULL)
                AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes q
                                WHERE q.drained_at IS NULL AND (q.tenant_id,q.runtime_id)<>(m.tenant_id,m.runtime_id))
                $($noDownstreamReceipts -join [char]10)))
          AND h.armed_at<l.checkout_at AND l.checkout_at<l.answer_at AND l.answer_at<l.ready_at
          AND l.ready_at<l.ready_until
"@
        } else { $pins = @(Get-CallbackStationPublishedUnusedPins) }
        $pinnedTuples = @($pins | ForEach-Object {
            "('$($_.Tenant)','$($_.Generation)','$($_.Attempt)',decode('$($_.PlanDigest)','hex')," +
            "$($_.Epoch),'$($_.BrowserRequest)',$($_.BrowserRevision),'$($_.Challenge)','$($_.Recipient)','$($_.PreparationRequest)'," +
            "'$($_.NotBefore)','$($_.Deadline)',decode('$($_.CustodyDigest)','hex'))"
        }) -join ", "
        $prepGuard = @"
          AND (m.tenant_id,m.station_generation,m.attempt_id,op.plan_digest,ep.epoch,l.browser_request_id,l.browser_revision,
               pe.challenge,pe.recipient_id,pe.request_id,pe.not_before,pe.not_after,pc.plan_digest) IN ($pinnedTuples)
          AND (pe.switch_core,pe.adapter_boot,pe.observation_id,pe.browser_request_id,pe.browser_revision,pe.bound_epoch)=
              (v.switch_core,v.adapter_boot,v.observation_id,l.browser_request_id,l.browser_revision,l.bound_epoch)
          AND (pe.challenge,pe.recipient_id,pe.request_id,pe.not_before,pe.not_after)=
              (pc.challenge,pc.recipient_id,pc.request_id,pc.not_before,pc.not_after)
          AND h.armed_at<=pe.not_before AND pe.not_after=r.deadline
          AND pc.proof_source='physical-admission-v1'
          AND NOT EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_recipient_eligibilities c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_attestations c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfers c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_transfer_legs c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_custody_execution_grants c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_bridge_grant_preparations c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_park_proof_preparations c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickup_registry c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_connected_enrollments c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_connected_broker_workers c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_workers c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_registry c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_completions c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
"@
        $prepChange = @'
            IF NOT (unused.eligibility_enabled AND unused.custody_enabled) THEN
                RAISE EXCEPTION 'The published Station preparation state is inconsistent';
            END IF;
            UPDATE v2_voice.callback_recipient_eligibility_preparations SET enabled=false
                WHERE (tenant_id,attempt_id,runtime_id)=(unused.tenant_id,unused.attempt_id,unused.runtime_id) AND enabled;
            GET DIAGNOSTICS touched = ROW_COUNT;
            IF touched<>1 THEN RAISE EXCEPTION 'The published Station eligibility changed'; END IF;
            UPDATE v2_voice.callback_custody_preparations SET enabled=false
                WHERE (tenant_id,attempt_id,runtime_id)=(unused.tenant_id,unused.attempt_id,unused.runtime_id) AND enabled;
            GET DIAGNOSTICS touched = ROW_COUNT;
            IF touched<>1 THEN RAISE EXCEPTION 'The published Station custody changed'; END IF;
'@
        $prepInvalidReplay = ' OR unused.eligibility_enabled OR unused.custody_enabled'
    }
@"
    DECLARE
        unused record;
        touched integer;
    BEGIN
        WITH signed AS (SELECT $PlanSQL AS p)
        SELECT m.tenant_id,m.attempt_id,m.runtime_id,i.enabled,v.retired_at,v.drained_at$prepSelect
        INTO STRICT unused
        FROM signed
        JOIN v2_voice.callback_local_station_operator_plans op ON (op.tenant_id,op.station_generation,op.plan_digest)=
            ((p->>'tenant')::uuid,(p->>'generation')::uuid,sha256(convert_to(p::text,'UTF8')))
        JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
        JOIN v2_voice.callback_enrollment_qa_promotions m USING (tenant_id,station_generation)
        JOIN v2_voice.callback_enrollment_qa_receipts e USING (tenant_id,station_generation,attempt_id)
        JOIN v2_voice.callback_local_station_native_escrows x USING (tenant_id,station_generation,attempt_id,runtime_id)
        JOIN v2_voice.callback_local_station_native_arms h USING (tenant_id,station_generation,attempt_id,runtime_id)
        JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
        JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
        JOIN v2_voice.callback_station_runtimes v USING (tenant_id,runtime_id)
        JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
        JOIN v2_voice.callback_browser_link_epochs ep USING (tenant_id)
        JOIN v2_voice.callback_browser_intents b USING (tenant_id,attempt_id)
        $prepJoin
        WHERE NOT a.enabled AND NOT l.enabled AND NOT x.enabled AND r.state='expired'
          AND (a.voice_pod,a.switch_core,a.adapter_boot,m.runtime_id,r.interaction_id,r.agent_id,r.request_id,r.session_hash,r.offer_revision)=
             ((p->>'voicePod')::uuid,(p->>'switchCore')::uuid,(p->>'adapterBoot')::uuid,(p->>'runtime')::uuid,
              (p->>'interaction')::uuid,(p->>'agent')::uuid,(p->>'reserveRequest')::uuid,decode(p->>'sessionFingerprint','hex'),(p->>'offerRevision')::bigint)
          AND (v.binding,v.queue_id,v.observation_id,v.switch_core,v.adapter_boot,e.request_id,i.request_id,i.token_digest,
              l.adapter_grant_id,l.leaf_fingerprint,l.adapter_boot)=
             ((p->>'binding')::uuid,(p->>'queue')::uuid,(p->>'observation')::uuid,a.switch_core,a.adapter_boot,
              (p->>'prepareRequest')::uuid,(p->>'nativeRequest')::uuid,decode(p->>'tokenDigest','hex'),
              (p->>'adapterGrant')::uuid,decode(p->>'adapterLeaf','hex'),a.adapter_boot)
          AND (h.claim_role,h.witness_role,h.claim_leaf,h.witness_leaf)=
             ('v2_callback_station_service_executor'::regrole::oid,'v2_callback_station_witness'::regrole::oid,
              decode(p->>'claimLeaf','hex'),decode(p->>'witnessLeaf','hex'))
          AND (x.native_request_id,x.browser_request_id,x.browser_revision,x.bound_epoch,x.deadline,x.witness_report_until)=
             (i.request_id,l.browser_request_id,l.browser_revision,l.bound_epoch,h.deadline,h.witness_report_until)
          AND (l.browser_request_id,l.browser_revision,l.offer_digest,l.bound_epoch)=(b.request_id,b.revision,b.offer_digest,ep.epoch)
          AND (b.agent_id,b.session_hash,b.interaction_id,b.binding,b.queue_id,b.revision,b.deadline)=
             (r.agent_id,r.session_hash,r.interaction_id,r.binding,r.queue_id,r.offer_revision+1,r.deadline)
          AND ep.epoch>0 AND r.deadline=m.deadline AND r.deadline=e.deadline AND r.deadline=l.not_after AND r.deadline=h.deadline
          AND e.prepared_at<=m.promoted_at AND m.promoted_at<=b.issued_at AND b.issued_at<=x.prepared_at AND x.prepared_at<=h.armed_at
          AND h.armed_at<h.deadline AND clock_timestamp()>=greatest(r.deadline,a.not_after,h.witness_report_until)
          AND i.claimed_at IS NULL AND i.evidence_version=2 AND i.claim_mode='browser'
          $browserGuard
          AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g WHERE (g.tenant_id,g.attempt_id)=(m.tenant_id,m.attempt_id))=2
          AND (SELECT count(*) FROM v2_voice.callback_station_service_grants g
               WHERE (g.tenant_id,g.attempt_id,g.runtime_id,g.not_before)=(m.tenant_id,m.attempt_id,m.runtime_id,h.armed_at)
                 AND NOT g.enabled AND clock_timestamp()>=g.not_after
                 AND (g.role_oid,g.leaf_fingerprint,g.purpose,g.not_after) IN
                     ((h.claim_role,h.claim_leaf,'claim',h.deadline),(h.witness_role,h.witness_leaf,'witness',h.witness_report_until)))=2
          AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_evidence c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
        $prepGuard
          AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickup_evidence c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
          AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_receipts c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
        FOR UPDATE OF v,i$prepLock;

        IF unused.enabled AND unused.retired_at IS NULL AND unused.drained_at IS NULL THEN
            $prepChange
            UPDATE v2_voice.callback_station_service_intents
                SET enabled=false WHERE (tenant_id,attempt_id,runtime_id)=(unused.tenant_id,unused.attempt_id,unused.runtime_id) AND enabled;
            GET DIAGNOSTICS touched = ROW_COUNT;
            IF touched<>1 THEN RAISE EXCEPTION 'The exact unused Station intent changed'; END IF;
            UPDATE v2_voice.callback_station_runtimes SET retired_at=statement_timestamp(),drained_at=statement_timestamp()
                WHERE (tenant_id,runtime_id)=(unused.tenant_id,unused.runtime_id) AND retired_at IS NULL AND drained_at IS NULL;
            GET DIAGNOSTICS touched = ROW_COUNT;
            IF touched<>1 THEN RAISE EXCEPTION 'The exact unused Station runtime changed'; END IF;
        ELSIF unused.enabled OR unused.retired_at IS NULL OR unused.drained_at IS DISTINCT FROM unused.retired_at$prepInvalidReplay THEN
            RAISE EXCEPTION 'The armed-unused Station recovery state is inconsistent';
        END IF;
    END;
"@
}
