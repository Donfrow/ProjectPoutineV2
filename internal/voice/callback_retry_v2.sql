-- Run in a single transaction after C28. Preserve the invoker/RLS guard,
-- binding locks and transition restrictions. A private offer (including a
-- retry) also needs an enrolled service and an admitted, uncancelled request.
DO $migration$
DECLARE
    guard_oid oid := 'v2_routing.guard_callback_offer_reservation_work()'::regprocedure;
    old_clause text := 'q.recipient_kind=''local_fixture''';
    new_clause text := $scope$(q.recipient_kind='local_fixture' OR
               (q.recipient_kind='private_sip'
                AND q.booking_cancelled_at IS NULL
                AND (q.booked_for IS NULL OR q.booking_admitted_at IS NOT NULL)
                AND v2_voice.callback_service_recipient(q.tenant_id,q.binding,q.queue_id)))$scope$;
    source_text text;
BEGIN
    SELECT replace(prosrc,chr(13),'') INTO STRICT source_text FROM pg_catalog.pg_proc
      WHERE oid=guard_oid AND NOT prosecdef AND proconfig=ARRAY['search_path=pg_catalog'];
    new_clause := replace(new_clause,chr(13),'');
    IF encode(sha256(convert_to(replace(source_text,new_clause,old_clause),'UTF8')),'hex')
       <> '3c7c507df2742b42fd6b1649d9e09a02d4475dea7c4d3ca5a34efd20a04f26f4' THEN
        RAISE EXCEPTION 'callback offer guard baseline mismatch';
    END IF;
    IF strpos(source_text,new_clause)=0 THEN
        EXECUTE replace(pg_catalog.pg_get_functiondef(guard_oid),old_clause,new_clause);
    END IF;
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_proc WHERE oid=guard_oid
         AND strpos(replace(prosrc,chr(13),''),new_clause)>0) THEN
        RAISE EXCEPTION 'callback offer guard successor missing';
    END IF;
END;
$migration$;
