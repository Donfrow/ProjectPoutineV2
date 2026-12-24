(
  (f.tenant_id,f.attempt_id,f.runtime_id,f.interaction_id,f.station_digest,f.recipient_digest)=
    ('50026b51-5001-4a3b-a9db-000a928e09f6','c0966594-35ab-43ab-9636-e1a156fcd6e8',
     'f1974792-7431-457b-b944-8ae40d493f79','636ed8bc-af05-482e-977d-0c3621c5768e',
     decode('0206a2339d8a8c922aa19162404d5c82e6a02d43eb5481497b259edd74b274aa','hex'),
     decode('4969e9821707fd24dedb891005b9a670acb717fd4f1b0b9e7adc17056625b48a','hex'))
  AND (k.cohort_id,k.nonce,k.acquisition_token,k.plan_digest,k.ready_at,k.ready_until)=
    ('ea7eb53c-692c-4fdd-af17-ea3bc12c418c','2281953b-8241-4882-9e6c-3755df53c33b','17bf68be-cc82-4639-a3e6-0e4635a425c5',
     decode('0fd398e4bcc937437b127984e9cec172e41551712f08d01d58236aa2dd351bfa','hex'),
     '2026-12-21T21:58:09.438026Z','2026-12-21T21:58:14.438026Z')
  AND (o.acquired_at,o.capture_until,o.apply_until,o.closed_at)=
    ('2026-12-21T21:58:09.544108Z','2026-12-21T21:58:31.399Z','2026-12-21T21:58:46.399Z','2026-12-21T21:58:22.4538Z')
  AND o.leaves=ARRAY[decode('72779c9e775f49501ecaca690ce25213035d3c11945b727f14a4f4a3371f0013','hex'),
                     decode('b1eaea5d08fc5e54740b17e7e3f1fa57f591e726e103da01494fcae21ba2edfa','hex'),
                     decode('05ce331bbf39dcf82068a49ab94fd098d5ab7cfb125aa1afd13e39035df4b221','hex')]
  AND EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry ar
     WHERE (ar.tenant_id,ar.attempt_id,ar.runtime_id,ar.role_oid,ar.leaf_fingerprint,ar.not_before,ar.not_after)=
        (f.tenant_id,f.attempt_id,f.runtime_id,'v2_callback_no_answer_apply'::regrole,o.leaves[3],o.acquired_at,o.apply_until)
       AND NOT ar.enabled)
  AND (SELECT count(*) FROM v2_voice.callback_local_no_answer_receipts wr
       JOIN v2_voice.callback_local_no_answer_receipt_registry gr USING (tenant_id,attempt_id,runtime_id,kind,role_oid,leaf_fingerprint)
       WHERE (wr.tenant_id,wr.attempt_id,wr.runtime_id)=(f.tenant_id,f.attempt_id,f.runtime_id)
         AND (wr.kind,wr.digest,wr.role_oid,wr.leaf_fingerprint) IN
           (('station',f.station_digest,'v2_callback_no_answer_station_report'::regrole,o.leaves[1]),
            ('recipient',f.recipient_digest,'v2_callback_no_answer_recipient_report'::regrole,o.leaves[2]))
         AND wr.digest=sha256(wr.canonical_body) AND wr.recorded_at>=o.acquired_at AND wr.recorded_at<least(o.capture_until,o.closed_at)
         AND NOT gr.enabled AND (gr.not_before,gr.capture_until,gr.not_after)=(o.acquired_at,o.capture_until,o.capture_until))=2
  AND EXISTS (SELECT FROM v2_voice.callback_333_10_pair_recovery audit
     WHERE audit.authorization_id='33b167a5-8e52-4348-a04d-4428206ffdd6'
       AND (audit.tenant_id,audit.attempt_id,audit.runtime_id,audit.interaction_id,audit.station_digest,
            audit.recipient_digest,audit.applied_at,audit.due_at)=
           (f.tenant_id,f.attempt_id,f.runtime_id,f.interaction_id,f.station_digest,f.recipient_digest,f.occurred_at,f.due_at)
       AND audit.actor='v2_bootstrap' AND audit.authorized_at<=audit.applied_at AND audit.applied_at<audit.expires_at
       AND audit.expires_at<=audit.authorized_at+interval '15 seconds'
       AND audit.authorized_at>o.apply_until AND audit.authorized_at>o.closed_at)
)
