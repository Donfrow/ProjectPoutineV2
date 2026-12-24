INSERT INTO v2_voice.callback_333_06_live_commission
SELECT '333dec1606',gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),
    gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),
    ARRAY[decode(repeat('11',32),'hex'),decode(repeat('12',32),'hex'),decode(repeat('13',32),'hex')],
    now()-interval '20 minutes',now()-interval '10 minutes';
