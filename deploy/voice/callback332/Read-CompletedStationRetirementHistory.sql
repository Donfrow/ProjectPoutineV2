SELECT encode(sha256(convert_to(jsonb_build_array(
    (SELECT jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)) FROM v2_voice.callback_reservations t),
    (SELECT jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)) FROM v2_routing.interactions t),
    (SELECT jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)) FROM v2_routing.outbox t),
    (SELECT jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)) FROM v2_routing.completion_receipts t),
    (SELECT jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)) FROM v2_voice.callback_physical_completions t),
    (SELECT jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)) FROM v2_voice.callback_physical_pickups t),
    (SELECT jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)) FROM v2_voice.callback_physical_terminal_pilot_receipts t),
    (SELECT jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)) FROM v2_voice.callback_physical_terminal_pilot_wraps t),
    (SELECT jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)) FROM v2_voice.callback_joined_attempts t),
    (SELECT jsonb_agg(to_jsonb(t)-ARRAY['settled_at','settlement_kind','station_leg','evidence_at'] ORDER BY t.attempt_id)
        FROM v2_voice.callback_station_claims t),
    (SELECT jsonb_agg(to_jsonb(t)-ARRAY['retired_at','drained_at'] ORDER BY t.runtime_id)
        FROM v2_voice.callback_station_runtimes t))::text,'UTF8')),'hex');
