#!/bin/sh
# Run by CallbackTLS.cjs as the PG file owner. No key, password or
# configuration file is ever copied back to the host.
set -eu
umask 077
export LC_ALL=C PGCONNECT_TIMEOUT=3
cd "$PGDATA"
[ "$(id -un)" = postgres ]
[ "$PGDATA" = /var/lib/postgresql/data/pgdata ]
[ "$(pwd -P)" = "$PGDATA" ]
[ "$(stat -c '%U:%a' .)" = postgres:700 ]
[ "$(stat -f -c %T /dev/shm)" = tmpfs ]
mode=$1
scope=$2
dir=callback-tls-v1
name=postgres.projectpoutine-v2.svc.cluster.local
sql() { psql -XqAtw -h /var/run/postgresql -U v2_bootstrap -d poutine_v2 -v ON_ERROR_STOP=1 -c "$1"; }
system=$(sql 'SELECT system_identifier FROM pg_control_system()')
[ "$system" = "$3" ]
if [ "$scope" = installed ]; then
 [ "$system" = 7714077369538420775 ]
else
 [ "$scope" = rehearsal ] && [ "$system" != 7714077369538420775 ] || exit 1
fi
check_idle() {
 [ "$(sql "SELECT count(*) FROM pg_roles WHERE rolname IN ('v2_callback_service_worker','v2_callback_service_receiver') AND NOT rolcanlogin")" = 2 ]
 [ "$(sql "SELECT count(*) FROM pg_stat_activity WHERE usename IN ('v2_callback_service_worker','v2_callback_service_receiver')")" = 0 ]
 if [ "$scope" = installed ]; then
  [ "$(sql "SELECT NOT EXISTS(SELECT FROM v2_voice.callback_service_stations WHERE state<>'revoked')
    AND NOT EXISTS(SELECT FROM v2_identity.sessions WHERE expires_at>now())
    AND NOT EXISTS(SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)
    AND NOT EXISTS(SELECT FROM v2_voice.calls WHERE state<>'closed')
    AND NOT EXISTS(SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))
    AND EXISTS(SELECT FROM v2_voice.callback_service_release WHERE version=1 AND sha256='c0159fb0d3cea801d9047789771f1363dc24687d148d3072a86601cd32f70d66')")" = t ]
 fi
}
hash() { sha256sum "$1" | cut -d' ' -f1; }
for file in postgresql.conf pg_hba.conf postgresql.auto.conf; do
 [ ! -L "$file" ] && [ -f "$file" ] && [ "$(stat -c '%U:%a' "$file")" = postgres:600 ] || exit 1
done
original() {
 if [ "$scope" = installed ]; then
  [ "$(hash postgresql.conf)" = 0d9ec5858d214d9dfdc76d6916cf0440da5ba7fdb7502ef5410a5e582b97170d ]
  [ "$(hash pg_hba.conf)" = af0fdb739b67d1a552cd82c19311b813e753d4f651a61e6b563f48b55dca5e74 ]
  [ "$(hash postgresql.auto.conf)" = 0874e665ecf5c0a6135a73158ea1b71a959dafb809574810da5c9cc28c0c63ed ]
 fi
}
checkfiles() {
 [ ! -L "$dir" ] && [ "$(stat -c '%U:%a' "$dir")" = postgres:700 ] || exit 1
 [ "$(stat -c '%U:%a' "$dir/server.key")" = postgres:600 ]
 (cd "$dir"; sha256sum -c manifest >/dev/null)
 cmp postgresql.auto.conf "$dir/postgresql.auto.conf.before"
}
legacy() {
 PGSSLMODE=disable psql -XqAtw -U v2_bootstrap -d poutine_v2 -h 127.0.0.1 -v ON_ERROR_STOP=1 -c "$1"
}
verified() {
 PGHOSTADDR=127.0.0.1 PGSSLMODE=verify-full PGSSLROOTCERT="$PGDATA/$dir/ca.crt" psql -XqAtw -U v2_bootstrap -d poutine_v2 -h "$1" -c 'SELECT ssl FROM pg_stat_ssl WHERE pid=pg_backend_pid()'
}
reload() {
 [ "$(sql 'SELECT pg_reload_conf()')" = t ]
 for i in $(seq 1 40); do
  if [ "$(sql 'SHOW ssl')" = "$1" ]; then return 0; fi
  sleep 0.1
 done
 return 1
}
verify() {
 checkfiles
 cmp postgresql.conf "$dir/postgresql.conf.after"
 roles="v2_callback_service_worker v2_callback_service_receiver"
 if [ "$mode" = verify-witness ]; then
  sed '1,3s/v2_callback_service_receiver /v2_callback_service_receiver,v2_callback_native_witness,v2_callback_browser_link_control,v2_callback_browser_link_runtime,v2_callback_station_service_executor /' "$dir/pg_hba.conf.after" | cmp pg_hba.conf -
  roles="$roles v2_callback_native_witness v2_callback_browser_link_control v2_callback_browser_link_runtime v2_callback_station_service_executor"
 else
  cmp pg_hba.conf "$dir/pg_hba.conf.after"
 fi
 [ "$(sql "SELECT (SELECT count(*) FROM pg_file_settings WHERE error IS NOT NULL)+(SELECT count(*) FROM pg_hba_file_rules WHERE error IS NOT NULL)")" = 0 ]
 [ "$(sql 'SHOW ssl_min_protocol_version')" = TLSv1.2 ]
 [ "$(verified "$name")" = t ]
 if verified wrong-host.invalid >/dev/null 2>&1; then return 1; fi
 [ "$(legacy 'SELECT ssl FROM pg_stat_ssl WHERE pid=pg_backend_pid()')" = f ]
 for role in $roles; do
  if denial=$(PGSSLMODE=disable psql -XqAtw -h 127.0.0.1 -U "$role" -d poutine_v2 -c 'SELECT 1' 2>&1); then return 1; fi
  echo "$denial" | grep -Fq 'pg_hba.conf rejects connection'
  if denial=$(psql -XqAtw -h /var/run/postgresql -U "$role" -d poutine_v2 -c 'SELECT 1' 2>&1); then return 1; fi
  echo "$denial" | grep -Fq 'pg_hba.conf rejects connection'
 done
 openssl verify -verify_hostname "$name" -purpose sslserver -CAfile "$dir/ca.crt" "$dir/server.crt" >/dev/null
 openssl x509 -checkend 604800 -in "$dir/server.crt" -noout >/dev/null
 echo "verified $(hash "$dir/ca.crt") $(hash "$dir/server.crt") $(hash "$dir/manifest")"
}
replace() {
 # Only install or restore a known pair, preserving any unrelated edit.
 for f in postgresql.conf pg_hba.conf; do
  cmp -s "$f" "$dir/$f.before" || cmp -s "$f" "$dir/$f.after" || return 1
 done
 for f in postgresql.conf pg_hba.conf; do
  cp "$dir/$f.$1" "$dir/$f.new"
  chmod 600 "$dir/$f.new"
  mv "$dir/$f.new" "$f"
 done
 sync -f .
}
restore() {
 check_idle
 checkfiles
 replace before
 reload off
 original
 [ "$(legacy 'SELECT 1')" = 1 ]
 cmp postgresql.conf "$dir/postgresql.conf.before"
 cmp pg_hba.conf "$dir/pg_hba.conf.before"
 echo restored
}
if [ "$mode" = verify ] || [ "$mode" = verify-witness ]; then verify; exit; fi
if [ "$mode" = ca ]; then checkfiles; cat "$dir/ca.crt"; exit; fi
check_idle
if [ "$mode" = rollback ]; then restore; exit; fi
[ "$mode" = install ]
original
[ "$(sql 'SHOW ssl')" = off ]
[ "$(legacy 'SELECT 1')" = 1 ]
[ "$(sql 'SHOW config_file')" = "$PGDATA/postgresql.conf" ]
[ "$(sql 'SHOW hba_file')" = "$PGDATA/pg_hba.conf" ]
mkdir -m 700 "$dir"
scratch=$(mktemp -d /dev/shm/callback-tls.XXXXXXXX)
changed=no
finish() {
 rc=$?
 trap - EXIT HUP INT TERM
 rm -f "$scratch/issuer.key" "$scratch/request" "$scratch/extensions" "$scratch/legacy"
 rmdir "$scratch"
 if [ "$changed" = yes ]; then restore >&2; fi
 exit "$rc"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM
openssl req -new -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 397 -sha256 \
 -subj '/CN=V2 PostgreSQL local C15' -addext 'basicConstraints=critical,CA:TRUE,pathlen:0' \
 -addext 'keyUsage=critical,keyCertSign,cRLSign' -keyout "$scratch/issuer.key" -out "$dir/ca.crt" 2>/dev/null
openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -subj "/CN=$name" \
 -keyout "$dir/server.key" -out "$scratch/request" 2>/dev/null
printf '%s\n' 'basicConstraints=critical,CA:FALSE' 'keyUsage=critical,digitalSignature' \
 'extendedKeyUsage=serverAuth' "subjectAltName=DNS:$name" > "$scratch/extensions"
openssl x509 -req -in "$scratch/request" -CA "$dir/ca.crt" -CAkey "$scratch/issuer.key" -set_serial 2 \
 -days 365 -sha256 -extfile "$scratch/extensions" -out "$dir/server.crt" 2>/dev/null
rm -f "$scratch/issuer.key"
for f in postgresql.conf pg_hba.conf postgresql.auto.conf; do cp "$f" "$dir/$f.before"; done
cp postgresql.conf "$dir/postgresql.conf.after"
printf "\nssl = on\nssl_min_protocol_version = 'TLSv1.2'\nssl_cert_file = '%s/server.crt'\nssl_key_file = '%s/server.key'\n" "$dir" "$dir" >> "$dir/postgresql.conf.after"
roles=v2_callback_service_worker,v2_callback_service_receiver
{
 echo "local all $roles reject"
 echo "hostssl poutine_v2 $roles all scram-sha-256"
 echo "host all $roles all reject"
 cat pg_hba.conf
} > "$dir/pg_hba.conf.after"
(cd "$dir"; sha256sum ca.crt server.crt server.key *.before *.after >manifest)
checkfiles
check_idle
original
legacy 'SELECT pg_backend_pid(); SELECT pg_sleep(3); SELECT pg_backend_pid()' > "$scratch/legacy" &
client=$!
sleep 0.3
changed=yes
replace after
reload on
verify
wait "$client"
awk 'NR==1 {first=$1} END {exit !(NR==3 && first>0 && first==$1)}' "$scratch/legacy"
changed=no
echo continuity
