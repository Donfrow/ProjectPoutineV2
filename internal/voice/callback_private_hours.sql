-- C27 additive weekly hours. All legacy fixed windows remain valid.
ALTER TABLE v2_workflow.alert_hours ADD COLUMN weekly jsonb;
CREATE FUNCTION v2_workflow.validate_alert_weekly(w jsonb) RETURNS boolean
 LANGUAGE plpgsql STABLE STRICT SET search_path=pg_catalog,pg_temp AS $$
DECLARE item jsonb; start_at int; stop_at int; ranges int4multirange:='{}'; span int4range;
BEGIN
 IF jsonb_typeof(w) IS DISTINCT FROM 'object' OR w - 'zone' - 'intervals' - 'holidays'<>'{}'::jsonb
 OR jsonb_typeof(w->'intervals') IS DISTINCT FROM 'array'
 OR jsonb_typeof(w->'zone') IS DISTINCT FROM 'string'
 OR length(w->>'zone')>255 OR w->>'zone' !~ '^(UTC|[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z][A-Za-z0-9_+-]*)+)$'
 THEN RETURN false; END IF;
 IF jsonb_array_length(w->'intervals') NOT BETWEEN 1 AND 56
 OR NOT EXISTS(SELECT FROM pg_timezone_names WHERE name=w->>'zone') THEN RETURN false; END IF;
 IF w ? 'holidays' THEN
   IF jsonb_typeof(w->'holidays')<>'array' THEN RETURN false; END IF;
   IF jsonb_array_length(w->'holidays')>366 THEN RETURN false; END IF;
   FOR item IN SELECT value FROM jsonb_array_elements(w->'holidays') LOOP
     IF jsonb_typeof(item)<>'string' OR (item#>>'{}') !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$' THEN RETURN false; END IF;
     PERFORM (item#>>'{}')::date;
   END LOOP;
 END IF;
 FOR item IN SELECT value FROM jsonb_array_elements(w->'intervals') LOOP
   IF jsonb_typeof(item) IS DISTINCT FROM 'object' OR item - 'day' - 'start' - 'end' - 'overnight'<>'{}'::jsonb
   OR (item ? 'overnight' AND jsonb_typeof(item->'overnight')<>'boolean')
   OR jsonb_typeof(item->'day') IS DISTINCT FROM 'number' OR item->>'day' !~ '^[1-7]$'
   OR coalesce(item->>'start','') !~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'
   OR coalesce(item->>'end','') !~ '^(([01][0-9]|2[0-3]):[0-5][0-9]|24:00)$'
   THEN RETURN false; END IF;
   start_at:=(item->>'day')::integer*1440+extract(epoch FROM (item->>'start')::time)::integer/60;
   stop_at:=(item->>'day')::integer*1440+extract(epoch FROM (item->>'end')::time)::integer/60;
   IF coalesce((item->>'overnight')::boolean,false) THEN
     IF stop_at>=start_at THEN RETURN false; END IF;
     stop_at:=stop_at+1440;
   ELSIF start_at>=stop_at THEN RETURN false; END IF;
   span:=int4range(start_at,stop_at);
   IF ranges && span OR ranges && int4range(start_at+10080,stop_at+10080) THEN RETURN false; END IF;
   ranges:=ranges+int4multirange(span,int4range(start_at+10080,stop_at+10080));
 END LOOP;
 RETURN true;
EXCEPTION WHEN datetime_field_overflow OR invalid_datetime_format THEN RETURN false;
END $$;
REVOKE ALL ON FUNCTION v2_workflow.validate_alert_weekly(jsonb) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_workflow.validate_alert_weekly(jsonb) TO v2_routing;
ALTER TABLE v2_workflow.alert_hours ADD CONSTRAINT weekly_hours_valid CHECK (weekly IS NULL OR v2_workflow.validate_alert_weekly(weekly));

-- Resolve in the schedule's zone, independent of the session and agent. Reject
-- skipped local boundaries. At a fold PostgreSQL selects the later standard time.
CREATE FUNCTION v2_workflow.callback_alert_window(w jsonb, at_time timestamptz, first_at timestamptz,last_at timestamptz)
 RETURNS timestamptz[] LANGUAGE plpgsql STABLE SET search_path=pg_catalog,pg_temp AS $$
DECLARE zone_name text:=w->>'zone'; today date; service_day date; overnight boolean; item jsonb; local_start timestamp; local_end timestamp; a timestamptz; b timestamptz;
BEGIN
 IF at_time IS NULL OR NOT (at_time>=first_at AND at_time<last_at) THEN RETURN NULL; END IF;
 IF w IS NULL THEN RETURN ARRAY[first_at,last_at]; END IF;
 today:=(at_time AT TIME ZONE zone_name)::date;
 FOR item IN SELECT value FROM jsonb_array_elements(w->'intervals') LOOP
   overnight:=coalesce((item->>'overnight')::boolean,false);
   service_day:=today;
   IF (item->>'day')::int<>extract(isodow FROM today) THEN
     IF NOT overnight OR (item->>'day')::int<>extract(isodow FROM today-1) THEN CONTINUE; END IF;
     service_day:=today-1;
   END IF;
   IF w->'holidays' ? to_char(service_day,'YYYY-MM-DD') THEN CONTINUE; END IF;
   local_start:=service_day+(item->>'start')::time;
   local_end:=service_day+overnight::integer+(item->>'end')::time;
   IF overnight AND w->'holidays' ? to_char(service_day+1,'YYYY-MM-DD') THEN
     local_end:=(service_day+1)::timestamp;
   END IF;
   a:=local_start AT TIME ZONE zone_name;
   b:=local_end AT TIME ZONE zone_name;
   IF (a AT TIME ZONE zone_name)=local_start AND (b AT TIME ZONE zone_name)=local_end AND at_time>=a AND at_time<b THEN
     RETURN ARRAY[greatest(a,first_at),least(b,last_at)];
   END IF;
 END LOOP;
 RETURN NULL;
END $$;
REVOKE ALL ON FUNCTION v2_workflow.callback_alert_window(jsonb,timestamptz,timestamptz,timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION v2_workflow.callback_alert_window(jsonb,timestamptz,timestamptz,timestamptz) TO v2_callback_alert;

-- Recheck at the actual mark for both literal and variable workflow references.
-- During a mixed-version rollout an older worker also gets zero inserted rows.
CREATE FUNCTION v2_workflow.guard_alert_window() RETURNS trigger
 LANGUAGE plpgsql SET search_path=pg_catalog,pg_temp AS $$
DECLARE instant timestamptz:=clock_timestamp();
BEGIN
 IF EXISTS(SELECT FROM v2_workflow.alert_rules r JOIN v2_workflow.alert_hours h ON
   (h.tenant_id,h.id,h.revision)=(r.tenant_id,r.schedule_id,r.schedule_revision)
   WHERE (r.tenant_id,r.id)=(NEW.tenant_id,NEW.rule_id) AND r.enabled AND h.enabled
   AND instant<(v2_workflow.callback_alert_window(h.weekly,instant,h.opens,h.closes))[2]-make_interval(mins=>r.minutes_before_close))
 THEN RETURN NEW; END IF;
 RETURN NULL;
END $$;
REVOKE ALL ON FUNCTION v2_workflow.guard_alert_window() FROM PUBLIC;
CREATE TRIGGER guard_alert_window BEFORE INSERT ON v2_workflow.alert_fires FOR EACH ROW EXECUTE FUNCTION v2_workflow.guard_alert_window();
