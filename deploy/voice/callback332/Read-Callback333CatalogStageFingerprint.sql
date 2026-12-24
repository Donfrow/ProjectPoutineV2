SELECT to_regclass('v2_voice.callback_local_deferral_install') IS NOT NULL AS included \gset stage_
\if :stage_included
SELECT coalesce(jsonb_agg(version ORDER BY version),'[]'::jsonb)::text AS marker FROM v2_voice.callback_local_deferral_install \gset stage_
\else
\set stage_marker '[]'
\endif

SELECT encode(sha256(convert_to(jsonb_build_array(
    :'stage_marker'::jsonb,
    (SELECT jsonb_agg(to_jsonb(r) ORDER BY r.rolname) FROM pg_roles r WHERE r.rolname LIKE 'v2\_%'),
    (SELECT jsonb_agg(to_jsonb(m) ORDER BY m.oid) FROM pg_auth_members m
        WHERE m.roleid IN (SELECT oid FROM pg_roles WHERE rolname LIKE 'v2\_%')),
    (SELECT jsonb_agg(jsonb_build_array(p.oid,n.nspname,p.proname,p.proowner,p.proacl,p.proconfig,p.prosrc) ORDER BY p.oid)
        FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname IN ('v2_voice','v2_routing')),
    (SELECT jsonb_agg(jsonb_build_array(c.oid,n.nspname,c.relname,c.relowner,c.relacl,c.relrowsecurity,c.relforcerowsecurity,obj_description(c.oid,'pg_class')) ORDER BY c.oid)
        FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN ('v2_voice','v2_routing')),
    (SELECT jsonb_agg(jsonb_build_array(c.oid,c.conrelid,c.conname,pg_get_constraintdef(c.oid),c.convalidated) ORDER BY c.oid)
        FROM pg_constraint c WHERE c.connamespace IN ('v2_voice'::regnamespace,'v2_routing'::regnamespace)),
    (SELECT jsonb_agg(jsonb_build_array(t.oid,t.tgrelid,t.tgenabled,pg_get_triggerdef(t.oid)) ORDER BY t.oid) FROM pg_trigger t
        WHERE t.tgrelid IN (SELECT c.oid FROM pg_class c WHERE c.relnamespace IN ('v2_voice'::regnamespace,'v2_routing'::regnamespace))),
    (SELECT jsonb_agg(to_jsonb(p) ORDER BY p.oid) FROM pg_policy p
        WHERE p.polrelid IN (SELECT c.oid FROM pg_class c WHERE c.relnamespace IN ('v2_voice'::regnamespace,'v2_routing'::regnamespace))))::text,'UTF8')),'hex');
