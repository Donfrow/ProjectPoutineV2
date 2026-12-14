#!/bin/sh
set -eu

system_id=$1
tenant=$2
generation=$3
attempt=$4
mode=$5
case "$system_id" in ''|*[!0-9]*|7714077369538420775) exit 1;; esac
case "$mode" in prearm|claim-first|revoke-first) ;; *) exit 1;; esac
for id in "$tenant" "$generation" "$attempt"; do
    case "$id" in ''|*[!0-9a-f-]*) exit 1;; esac
    test "${#id}" -eq 36
done

sql() { psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -d poutine_v2 "$@"; }
owner() { PGPASSWORD="$(cat /station-db/pg-password)" sql -U v2_bootstrap "$@"; }
adapter() { PGPASSWORD="$adapter_password" sql -U v2_callback_browser_link_runtime "$@"; }
executor() { PGPASSWORD="$claim_password" sql -U v2_callback_station_service_executor "$@"; }
nonce() { od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n'; }
test "$(owner -c "SELECT system_identifier::text='$system_id' AND current_database()='poutine_v2' AND current_user='v2_bootstrap' FROM pg_control_system();")" = t
test "$(owner -c 'SELECT v2_voice.callback_local_native_arm_sealed();')" = t
scope=$(owner -c "SELECT concat_ws('|',e.runtime_id,l.browser_request_id,l.browser_revision,l.adapter_grant_id,l.adapter_boot,l.bound_epoch,
    encode(l.leaf_fingerprint,'hex'),i.agent_id,encode(i.session_hash,'hex'),i.interaction_id,e.native_request_id,encode(a.claim_leaf,'hex'))
    FROM v2_voice.callback_local_station_native_escrows e
    JOIN v2_voice.callback_enrollment_qa_authority a USING (tenant_id,station_generation)
    JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id,runtime_id)
    JOIN v2_voice.callback_browser_intents i USING (tenant_id,attempt_id)
    WHERE (e.tenant_id,e.station_generation,e.attempt_id)=('$tenant','$generation','$attempt') AND l.enabled AND l.ready_at IS NULL
      AND ('$mode'='prearm')=(NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms h
        WHERE (h.tenant_id,h.attempt_id,h.runtime_id)=(e.tenant_id,e.attempt_id,e.runtime_id)));")
case "$scope" in ''|*[!0-9a-f\|\-]*) exit 1;; esac
IFS='|' read -r runtime browser_request revision grant boot epoch adapter_leaf agent session interaction native_request claim_leaf <<EOF
$scope
EOF
test "${#adapter_leaf}" -eq 64
test "${#claim_leaf}" -eq 64
test "${#session}" -eq 64
test "$epoch" = 1

probe=$(mktemp -d /station-db/native-browser-facade.XXXXXX)
holder=
step='authenticate sealed actors on disposable server'
cleanup() {
    status=$?
    if test "$status" -ne 0; then printf '%s\n' "Native Browser fixture failed during: $step" >&2; fi
    if test -n "$holder"; then kill "$holder" 2>/dev/null || :; wait "$holder" 2>/dev/null || :; fi
    owner -c 'ALTER ROLE v2_callback_browser_link_runtime NOLOGIN PASSWORD NULL; ALTER ROLE v2_callback_station_service_executor NOLOGIN PASSWORD NULL;' >/dev/null
    rm -f "$probe/holder"
    rmdir "$probe"
}
trap cleanup EXIT
adapter_password=$(nonce)
printf "ALTER ROLE v2_callback_browser_link_runtime LOGIN PASSWORD '%s';\n" "$adapter_password" | owner >/dev/null
test "$(adapter -c "SELECT SESSION_USER=current_user AND current_user='v2_callback_browser_link_runtime';")" = t

legacy="SELECT outcome FROM v2_voice.callback_browser_station_link(decode('$adapter_leaf','hex'),'$tenant','$attempt','$runtime','$browser_request',$revision,'$grant','$boot',$epoch,'authorize',NULL,NULL);"
if denied=$(adapter -c "$legacy" 2>&1); then exit 1; fi
printf '%s\n' "$denied" | grep -Fq '42501:'
facade() {
    adapter -c "SELECT outcome FROM v2_voice.pilot_activate_callback_browser_station_link(decode('$adapter_leaf','hex'),'$tenant','$attempt','$runtime','$browser_request',$revision,'$grant','$boot',$epoch,'$1',$2,$3,$4);"
}
expect_empty() {
    response=$("$@") || return 1
    test -z "$response"
}
expect_guard_denial() {
    if denied=$(owner -c "$1" 2>&1); then return 1; fi
    printf '%s\n' "$denied" | grep -Eq '23514: (promoted Browser link mutation is outside its exact phase|callback browser station link identity and recorded phases are immutable)'
}
owner_args="'$agent',decode('$session','hex'),'$interaction'"
plain='NULL,NULL,NULL'
lease="decode('$(nonce)','hex')"
if test "$mode" = prearm; then
    step='refuse an exact adapter before issuing arm'
    expect_empty facade authorize NULL NULL "$plain"
    expect_empty facade checkout "$lease" NULL "$plain"
    printf '%s\n' 'NATIVE_BROWSER real SCRAM could neither authorize nor checkout before arm'
    exit 0
fi
claim_password=$(nonce)
printf "ALTER ROLE v2_callback_station_service_executor LOGIN PASSWORD '%s';\n" "$claim_password" | owner >/dev/null
test "$(executor -c "SELECT SESSION_USER=current_user AND current_user='v2_callback_station_service_executor';")" = t
answer="decode('$(nonce)','hex')"
proof="decode('$(nonce)','hex')"
wrong_session="'$agent',decode('$(nonce)','hex'),'$interaction'"
wrong_leaf="SELECT outcome FROM v2_voice.pilot_activate_callback_browser_station_link(decode('$(nonce)','hex'),'$tenant','$attempt','$runtime','$browser_request',$revision,'$grant','$boot',$epoch,'authorize',NULL,NULL,NULL,NULL,NULL);"
claim="SELECT outcome FROM v2_voice.claim_callback_station_service_v2(decode('$claim_leaf','hex'),'$tenant','$attempt','$runtime','$native_request',$epoch,$proof);"
revoke="UPDATE v2_voice.callback_enrollment_qa_authority SET enabled=false WHERE (tenant_id,station_generation)=('$tenant','$generation') AND enabled;"
link="UPDATE v2_voice.callback_browser_station_links"
scope_filter="WHERE (tenant_id,attempt_id)=('$tenant','$attempt');"
lock="hashtextextended('$tenant',963634)"

step='deny mismatched adapter and early owner actions'
expect_empty facade authorize NULL NULL "$owner_args"
expect_empty facade owner-lease "$lease" NULL "$wrong_session"
expect_empty facade answer "$lease" "$answer" "$plain"
expect_empty adapter -c "$wrong_leaf"
step='commit checkout, answer and readiness phases'
test "$(facade authorize NULL NULL "$plain")" = authorized
test "$(facade checkout "$lease" NULL "$plain")" = stored
expect_empty facade checkout "$lease" NULL "$plain"
test "$(facade answer "$lease" "$answer" "$plain")" = stored
test "$(facade answer "$lease" "$answer" "$plain")" = replayed
expect_empty executor -c "$claim"
test "$(facade ready "$lease" "$proof" "$plain")" = stored
step='verify signed-in owner and freeze recorded Browser phases'
test "$(facade lease "$lease" NULL "$plain")" = authorized
test "$(facade owner-lease "$lease" NULL "$owner_args")" = authorized
expect_empty facade owner-lease "$lease" NULL "$plain"
expect_empty facade owner-lease "$lease" NULL "$wrong_session"
expect_guard_denial "$link SET browser_request_id=gen_random_uuid() $scope_filter"
expect_guard_denial "$link SET enabled=false,ready_until=ready_until+interval '1 microsecond' $scope_filter"
printf '%s\n' 'NATIVE_BROWSER legacy ACL, adapter phases, exact signed-in owner, and premature claim verified'

step="$mode race under tenant lock"
if test "$mode" = claim-first; then
    executor -c "BEGIN; $claim SELECT pg_sleep(1.5); COMMIT;" >"$probe/holder" &
    holder=$!
else
    owner -c "BEGIN; SELECT pg_advisory_xact_lock($lock); $revoke SELECT pg_sleep(1.5); COMMIT;" >"$probe/holder" &
    holder=$!
fi
tries=0
until test "$(owner -c "SELECT NOT pg_try_advisory_xact_lock($lock);")" = t; do
    tries=$((tries+1))
    test "$tries" -lt 12
    sleep .04
done

# A mismatched owner must return empty even while the tenant lock is held.
expect_empty facade owner-lease "$lease" NULL "$wrong_session"

if test "$mode" = claim-first; then
    if denied=$(owner -c "$revoke" 2>&1); then exit 1; fi
    printf '%s\n' "$denied" | grep -Fq '55P03: callback native Browser revoke is busy'
else
    if denied=$(executor -c "$claim" 2>&1); then exit 1; fi
    printf '%s\n' "$denied" | grep -Fq '55P03:'
fi

wait "$holder"
holder=
if test "$mode" = claim-first; then
    grep -Fxq stored "$probe/holder"
    owner -c "$revoke" >/dev/null
    expected='1|1|0|f|t'
else
    expected='0|0|0|f|t'
fi
expect_empty facade lease "$lease" NULL "$plain"
expect_empty executor -c "$claim"
step='verify final disabled link and exact grants'
expect_guard_denial "$link SET enabled=true $scope_filter"
actual=$(owner -c "SELECT (SELECT count(*) FROM v2_voice.callback_station_claims WHERE (tenant_id,attempt_id)=('$tenant','$attempt')),
   (SELECT count(*) FROM v2_voice.callback_station_service_grants WHERE (tenant_id,attempt_id,purpose)=('$tenant','$attempt','witness') AND enabled),
   (SELECT count(*) FROM v2_voice.callback_station_service_grants WHERE (tenant_id,attempt_id,purpose)=('$tenant','$attempt','claim') AND enabled),
   l.enabled,l.ready_at IS NOT NULL FROM v2_voice.callback_browser_station_links l WHERE (l.tenant_id,l.attempt_id)=('$tenant','$attempt');")
test "$actual" = "$expected"
printf '%s\n' "NATIVE_BROWSER $mode serialized with exact revocation and witness outcome"
