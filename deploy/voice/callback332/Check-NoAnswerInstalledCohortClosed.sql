
DO $test$
DECLARE
    c v2_voice.callback_333_no_answer_installed_cohort%ROWTYPE;
BEGIN
    SELECT * INTO STRICT c FROM v2_voice.callback_333_no_answer_installed_cohort;
    IF NOT EXISTS (SELECT FROM v2_voice.read_installed_callback_no_answer_actor_ownership(c.cohort_id,c.tenant_id,c.attempt_id,c.runtime_id)
        WHERE closed_at IS NOT NULL)
      OR EXISTS (SELECT FROM v2_voice.read_installed_callback_no_answer_actor_ownership(gen_random_uuid(),c.tenant_id,c.attempt_id,c.runtime_id))
      OR v2_voice.close_installed_callback_no_answer_actors(gen_random_uuid(),c.tenant_id,c.attempt_id,c.runtime_id,
         '333d0000-0000-0000-0000-00000000000c','333d0000-0000-0000-0000-000000000064')
      OR (SELECT count(*) FROM v2_voice.callback_333_no_answer_cohort_acquisition WHERE cohort_id=c.cohort_id)<>1 THEN
        RAISE EXCEPTION 'Exact cohort recovery did not remain bound to the original acquisition';
    END IF;
END;
$test$;
SELECT 'Exact successor cohort and all three sealed roles passed.';
