"use strict";
// Local V2 schema only. Does not certify the host for a workload release.
const assert=require("node:assert/strict"),fs=require("node:fs"),path=require("node:path");
const S=require("./Release-State.cjs"),C=require("./Release-CallbackC1.cjs");
const V=require("./Release-VoiceU1.cjs"),top=require("./FreeSwitchTopology.cjs");
const approved="c0159fb0d3cea801d9047789771f1363dc24687d148d3072a86601cd32f70d66";
const get=(...args)=>JSON.parse(S.k(["get",...args,"-o","json"]));
function snapshot(){
 S.guard();
 const c=C.current(),host=C.run("Check-RecoveryHost");
 const comparison=top.comparisonHost(host,c.voice);
 assert.equal(host.stationBase,"5ae02fbcfc443727a4fd5da5e34b4b8ab9a3a3eb40db22ef2b9a1a20e3931693");
 assert.equal(comparison.stationBase,"4c12cd32cd9004a12d124f575243f413c9f0c36568f0c4c7849c2b75788ade8e");
 top.requireStations(comparison,JSON.parse(fs.readFileSync(path.join(S.cache,"fs-v1-stations.json"))),Date.now(),true,c.voice.stationBase);
 top.requireSetup(get);
 const pg=get("pod","postgres-0");
 assert.equal(pg.metadata.uid,"3ba6529f-a1f8-4f1b-9582-1a5c5e7ec0b4");
 assert.equal(pg.metadata.ownerReferences[0].uid,"4046144a-364d-4119-b367-b2291829330d");
 assert.equal(pg.status.containerStatuses[0].imageID,"docker.io/library/postgres@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37");
 require("./CallbackC7.cjs").baseline();
 const p=V.ready();
 assert.equal(V.fence(p),c.voice.journal);
 assert.equal(p.metadata.uid,c.voice.pod);
 const trust=C.run("Check-VoiceU1Trust");
 assert.ok(trust.ok&&trust.inactiveStationCertificates.expired===0&&trust.liveArms===0&&trust.plans===0);
 S.idle();
 return {stationBase:host.stationBase,pods:host.readyPods,containers:host.containers.count,tenant:c.pod,voice:c.voice.pod};
}
const sealed=Object.values(require("./CallbackC7Profile.cjs").roles).map(x=>"'"+x+"'").join(",");
const locked=`
LOCK TABLE v2_identity.sessions,v2_voice.bindings,v2_voice.callback_station_runtimes,
 v2_voice.callback_reservations,v2_voice.calls,v2_voice.callback_enrollment_qa_authority,
 v2_voice.callback_local_station_native_arms IN SHARE MODE;
LOCK TABLE v2_voice.callback_requests IN ACCESS EXCLUSIVE MODE;
DO $idle$ BEGIN
 IF session_user<>current_user OR (SELECT oid FROM pg_database WHERE datname=current_database())<>16384
 OR EXISTS(SELECT FROM v2_identity.sessions WHERE expires_at>clock_timestamp())
 OR EXISTS(SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
 OR EXISTS(SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)
 OR EXISTS(SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
 OR EXISTS(SELECT FROM v2_voice.calls WHERE state<>'closed')
 OR EXISTS(SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)
 OR EXISTS(SELECT FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>clock_timestamp())
 OR EXISTS(SELECT FROM pg_stat_activity WHERE usename IN (${sealed}))
 OR (SELECT count(*) FROM pg_authid a WHERE rolname IN (${sealed}) AND rolpassword IS NULL
 AND NOT EXISTS(SELECT FROM pg_auth_members m WHERE a.oid IN(m.member,m.roleid))
 AND NOT (rolsuper OR rolcanlogin OR rolinherit OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls))<>5
 THEN RAISE EXCEPTION 'unexpected database identity or active work'; END IF;
END $idle$;`;
const prior=`DO $prior$ BEGIN
 IF NOT EXISTS(SELECT FROM pg_constraint WHERE conrelid='v2_voice.callback_requests'::regclass
 AND convalidated AND conname='callback_requests_recipient_kind_check'
 AND pg_get_constraintdef(oid)=$expected$CHECK ((recipient_kind = 'local_fixture'::text))$expected$)
 THEN RAISE EXCEPTION 'unexpected recipient constraint'; END IF;
END $prior$;`;
function inactive(list,permissions){
 return `DO $verify$ BEGIN
 IF (SELECT count(*) FROM pg_authid r WHERE rolname IN (${list}) AND rolpassword IS NULL
 AND NOT (rolsuper OR rolcanlogin OR rolinherit OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls)
 AND NOT EXISTS(SELECT FROM pg_auth_members m WHERE r.oid IN (m.member,m.roleid)))<>3
 OR EXISTS(SELECT FROM v2_voice.callback_service_stations)
 OR EXISTS(SELECT FROM v2_voice.callback_service_outbox)
 OR (SELECT count(*) FROM pg_proc p WHERE p.pronamespace='v2_voice'::regnamespace
 AND starts_with(p.proname,'callback_service_') AND NOT has_function_privilege('public',p.oid,'EXECUTE'))<>12
 OR NOT EXISTS(SELECT FROM pg_trigger WHERE tgrelid='v2_voice.callback_reservations'::regclass
 AND tgname='callback_service_enqueue' AND tgenabled='O' AND tgfoid='v2_voice.callback_service_enqueue()'::regprocedure)
 OR NOT (${permissions})
 THEN RAISE EXCEPTION 'service is not inactive or catalog differs'; END IF;
END $verify$;`;
}
module.exports={approved,snapshot,locked,prior,inactive};
