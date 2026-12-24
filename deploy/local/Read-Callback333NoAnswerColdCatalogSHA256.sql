WITH relations AS (
    SELECT c.* FROM pg_class c WHERE c.relnamespace='v2_voice'::regnamespace AND c.relname IN (
        'callback_333_06_no_answer_release','callback_333_no_answer_installed_cohort','callback_333_no_answer_cohort_acquisition')
), objects AS (
    SELECT 'table' AS kind,r.relname AS name,jsonb_build_array(r.relowner::regrole::text,r.relacl,r.relrowsecurity,r.relforcerowsecurity) AS spec
    FROM relations r
    UNION ALL SELECT 'column',r.relname||':'||a.attname,jsonb_build_array(a.attnum,format_type(a.atttypid,a.atttypmod),a.attnotnull,a.attacl)
    FROM relations r JOIN pg_attribute a ON a.attrelid=r.oid AND a.attnum>0 AND NOT a.attisdropped
    UNION ALL SELECT 'constraint',r.relname||':'||c.conname,jsonb_build_array(pg_get_constraintdef(c.oid),c.convalidated)
    FROM relations r JOIN pg_constraint c ON c.conrelid=r.oid
    UNION ALL SELECT 'index',r.relname||':'||i.relname,jsonb_build_array(pg_get_indexdef(i.oid),k.indisvalid,k.indisready)
    FROM relations r JOIN pg_index k ON k.indrelid=r.oid JOIN pg_class i ON i.oid=k.indexrelid
    UNION ALL SELECT 'trigger',r.relname||':'||t.tgname,jsonb_build_array(pg_get_triggerdef(t.oid),t.tgenabled)
    FROM relations r JOIN pg_trigger t ON t.tgrelid=r.oid AND NOT t.tgisinternal
    UNION ALL SELECT 'policy',r.relname||':'||p.polname,jsonb_build_array(p.polcmd,p.polpermissive,p.polroles,
         pg_get_expr(p.polqual,p.polrelid),pg_get_expr(p.polwithcheck,p.polrelid))
    FROM relations r JOIN pg_policy p ON p.polrelid=r.oid
    UNION ALL SELECT 'routine',p.proname||':'||pg_get_function_identity_arguments(p.oid),
        jsonb_build_array(pg_get_functiondef(p.oid),p.proowner::regrole::text,p.proacl)
    FROM pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace AND p.proname IN (
        'callback_333_06_no_answer_scope','callback_333_06_kernel_acquire','callback_333_06_kernel_read','callback_333_06_kernel_close',
        'acquire_installed_callback_no_answer_actors','read_installed_callback_no_answer_actor_ownership','close_installed_callback_no_answer_actors',
        'keep_callback_333_no_answer_installed_cohort','keep_callback_no_answer_actor_owner')
)
SELECT sha256(convert_to(jsonb_agg(jsonb_build_array(kind,name,spec) ORDER BY kind,name)::text,'UTF8')) FROM objects
