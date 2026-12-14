#!/bin/sh
set -eu

system_id=$1
tenant=$2
generation=$3
attempt=$4
case "$system_id" in ''|*[!0-9]*|7714077369538420775) exit 1;; esac
for id in "$tenant" "$generation" "$attempt"; do
    case "$id" in ''|*[!0-9a-f-]*) exit 1;; esac
    test "${#id}" -eq 36
done
export PGPASSWORD="$(cat /station-db/pg-password)"
sql() { psql -XqAt -w -v ON_ERROR_STOP=1 -v VERBOSITY=verbose -U v2_bootstrap -d poutine_v2 "$@"; }
test "$(sql -c "SELECT system_identifier::text='$system_id' AND current_database()='poutine_v2' AND current_user='v2_bootstrap' FROM pg_control_system();")" = t
test "$(sql -c 'SELECT count(*) FROM v2_voice.callback_local_station_native_arms;')" = 0

probe=$(mktemp -d /station-db/native-arm-race.XXXXXX)
holder=
first=
second=
cleanup() {
    for pid in "$holder" "$first" "$second"; do
        if test -n "$pid"; then kill "$pid" 2>/dev/null || :; wait "$pid" 2>/dev/null || :; fi
    done
    rm -f "$probe/first" "$probe/second"
    rmdir "$probe"
}
trap cleanup EXIT

lock="hashtextextended('$tenant',963634)"
arm="SELECT v2_voice.arm_local_callback_station_native_escrow('$tenant','$generation','$attempt');"
sql -c "BEGIN; SELECT pg_advisory_xact_lock($lock); SELECT pg_sleep(1.3); ROLLBACK;" >/dev/null &
holder=$!
tries=0
until test "$(sql -c "SELECT NOT pg_try_advisory_xact_lock($lock);")" = t; do
    tries=$((tries+1))
    test "$tries" -lt 12
    sleep .05
done
if denied=$(sql -c "$arm" 2>&1); then
    printf '%s\n' 'native arm bypassed the held tenant lock' >&2
    exit 1
fi
printf '%s\n' "$denied" | grep -Fq '55P03:'
wait "$holder"
holder=
sql -c "$arm" >"$probe/first" &
first=$!
sql -c "$arm" >"$probe/second" &
second=$!
wait "$first"
first=
wait "$second"
second=
test "$(cat "$probe/first" "$probe/second" | sort | paste -sd'|' -)" = 'armed|replayed'
printf '%s\n' 'NATIVE_ARM one armed, one inert replay; held tenant lock denied'
