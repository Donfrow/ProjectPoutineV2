#!/bin/sh
# HBA-only overlay on top of the verified C15 pair. No TLS key handling.
set -eu
umask 077
export LC_ALL=C PGCONNECT_TIMEOUT=3
cd "$PGDATA"
[ "$(id -un)" = postgres ]
[ "$(pwd -P)" = /var/lib/postgresql/data/pgdata ]
mode=$1
scope=$2
dir=callback-tls-v1
sql() { psql -XqAtw -h /var/run/postgresql -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 -c "$1"; }
[ "$(sql 'SELECT system_identifier FROM pg_control_system()')" = "$3" ]
if [ "$scope" = installed ]; then
 [ "$3" = 7714077369538420775 ]
 [ "$(sql "SELECT NOT EXISTS(SELECT FROM v2_voice.callback_service_stations WHERE state<>'revoked')
 AND NOT EXISTS(SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
 AND NOT EXISTS(SELECT FROM v2_identity.sessions WHERE expires_at>now())
 AND NOT EXISTS(SELECT FROM v2_voice.calls WHERE state<>'closed')")" = t ]
else
 [ "$scope" = rehearsal ] && [ "$3" != 7714077369538420775 ] || exit 1
fi
[ "$(stat -c '%U:%a' "$dir")" = postgres:700 ]
[ "$(stat -c '%U:%a' pg_hba.conf)" = postgres:600 ]
[ ! -L pg_hba.conf ]
[ "$(sha256sum "$dir/manifest" | cut -d' ' -f1)" = "$4" ]
(cd "$dir";sha256sum -c manifest >/dev/null)
cmp postgresql.conf "$dir/postgresql.conf.after"
cmp postgresql.auto.conf "$dir/postgresql.auto.conf.before"
[ "$(sql "SELECT count(*) FROM pg_authid r WHERE rolname IN ('v2_callback_service_worker','v2_callback_service_receiver','v2_callback_native_witness','v2_callback_browser_link_control','v2_callback_browser_link_runtime','v2_callback_station_service_executor')
 AND NOT (rolcanlogin OR rolinherit OR rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls)
 AND rolpassword IS NULL AND NOT EXISTS(SELECT FROM pg_auth_members WHERE r.oid IN (member,roleid))
 AND NOT EXISTS(SELECT FROM pg_stat_activity WHERE usename=r.rolname)")" = 6 ]
old="$dir/pg_hba.conf.after"
new="$dir/pg_hba.conf.witness"
if [ ! -e "$new" ]; then
 [ "$mode" = install ]
 sed '1,3s/v2_callback_service_receiver /v2_callback_service_receiver,v2_callback_native_witness,v2_callback_browser_link_control,v2_callback_browser_link_runtime,v2_callback_station_service_executor /' "$old" > "$new"
fi
sed '1,3s/v2_callback_service_receiver /v2_callback_service_receiver,v2_callback_native_witness,v2_callback_browser_link_control,v2_callback_browser_link_runtime,v2_callback_station_service_executor /' "$old" | cmp "$new" -
case "$mode" in
 install) before=$old; after=$new;;
 rollback) before=$new; after=$old;;
 *) exit 1;;
esac
replace() {
 stage=$(mktemp "$dir/witness.XXXXXXXX")
 cp "$2" "$stage"
 cmp "$1" pg_hba.conf
 mv "$stage" pg_hba.conf
 sync -f .
 [ "$(sql 'SELECT pg_reload_conf()')" = t ]
 sleep 0.3
 [ "$(sql 'SELECT count(*) FROM pg_hba_file_rules WHERE error IS NOT NULL')" = 0 ]
}
if ! cmp -s pg_hba.conf "$after"; then
 cmp pg_hba.conf "$before"
 replace "$before" "$after"
fi
cmp pg_hba.conf "$after"
sha256sum pg_hba.conf | cut -d' ' -f1
