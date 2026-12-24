DO $stale$
DECLARE
    old_row v2_voice.callback_333_06_live_commission%ROWTYPE;
    candidate v2_voice.callback_333_07_live_commission%ROWTYPE;
BEGIN
    SELECT * INTO STRICT old_row FROM v2_voice.callback_333_06_live_commission;
    FOR risk IN 1..3 LOOP
        SELECT '333dec1607',gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),
            gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),
            ARRAY[decode(repeat('21',32),'hex'),decode(repeat('22',32),'hex'),decode(repeat('23',32),'hex')],
            now(),now()+interval '10 minutes' INTO candidate;
        CASE risk
            WHEN 1 THEN candidate.runtime_id:=old_row.runtime_id;
            WHEN 2 THEN candidate.generation:=old_row.generation;
            WHEN 3 THEN candidate.leaves[2]:=old_row.leaves[1];
        END CASE;
        BEGIN
            INSERT INTO v2_voice.callback_333_07_live_commission SELECT candidate.*;
            RAISE EXCEPTION 'Stale predecessor accepted';
        EXCEPTION WHEN raise_exception THEN
            IF SQLERRM <> 'The expired 06 commission or successor isolation changed' THEN RAISE; END IF;
        END;
    END LOOP;
END;
$stale$;
