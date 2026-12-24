set -eu

cutoff=$2
mode=${3:-physical}
case "$mode" in physical|fault-only) ;; *) exit 1 ;; esac
case $cutoff in ''|*[!0-9]*) exit 1 ;; esac
test "${#cutoff}" = 13
before_cutoff() { test "$(date +%s%3N)" -lt "$cutoff"; }

test "$(id -u):$(id -g)" = 65532:65532
test "$(sha256sum /station-executor/capability | cut -d ' ' -f 1)" = "$1"
test "$(stat -c '%u:%g:%a:%h' /station-executor/capability)" = 65532:65532:400:1
test "$(stat -c '%u:%g:%a:%h' /station-witness-provision/scope.json)" = 65532:65532:440:1
test ! -L /station-witness-provision/scope.json && test ! -s /station-witness-provision/scope.json
test ! -e /station-executor/provision.json && test ! -L /station-executor/provision.json
test ! -e /station-sip-plan/browser.json && test ! -L /station-sip-plan/browser.json

IFS= read -r executor
IFS= read -r browser
witness=''
if [ "$mode" = physical ]; then IFS= read -r witness; fi
extra=''
if IFS= read -r extra || test -n "$extra"; then exit 1; fi
set -- "$executor" "$browser"
if [ "$mode" = physical ]; then set -- "$@" "$witness"; fi
for payload in "$@"; do
    case $payload in ''|*[!A-Za-z0-9+/=]*) exit 1 ;; esac
    test "${#payload}" -le 2048
    printf '%s' "$payload" | base64 -d > /dev/null
    test "$(printf '%s' "$payload" | base64 -d | base64 -w0)" = "$payload"
done

umask 077
before_cutoff
executor_file=$(mktemp /station-executor/.provision.XXXXXXXX)
browser_file=''
executor_linked=no
browser_linked=no
witness_written=no
published=no
cleanup() {
    rm -f "$executor_file"
    if [ -n "$browser_file" ]; then rm -f "$browser_file"; fi
    if [ "$published" = no ]; then
        if [ "$browser_linked" = yes ]; then rm -f /station-sip-plan/browser.json; fi
        if [ "$executor_linked" = yes ]; then rm -f /station-executor/provision.json; fi
        if [ "$witness_written" = yes ]; then
            chmod 0600 /station-witness-provision/scope.json
            : > /station-witness-provision/scope.json
            chmod 0440 /station-witness-provision/scope.json
        fi
    fi
}
trap cleanup EXIT
before_cutoff
browser_file=$(mktemp /station-sip-plan/.browser.XXXXXXXX)
printf '%s' "$executor" | base64 -d > "$executor_file"
printf '%s' "$browser" | base64 -d > "$browser_file"
test -s "$executor_file" && test -s "$browser_file"
chmod 0400 "$executor_file"
chmod 0440 "$browser_file"
before_cutoff
if [ "$mode" = physical ]; then
    chmod 0600 /station-witness-provision/scope.json
    witness_written=yes
    printf '%s' "$witness" | base64 -d > /station-witness-provision/scope.json
    test -s /station-witness-provision/scope.json
    chmod 0440 /station-witness-provision/scope.json
fi
before_cutoff
ln "$browser_file" /station-sip-plan/browser.json
browser_linked=yes
before_cutoff
ln "$executor_file" /station-executor/provision.json
executor_linked=yes
before_cutoff
published=yes
