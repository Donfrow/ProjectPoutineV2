#!/bin/sh
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
case "$2" in ''|*[!0-9]*) exit 1 ;; esac
test "${#2}" -eq 13
cutoff=$2
within_cutoff() { test "$(date +%s%3N)" -lt "$cutoff"; }

media=/station-physical-pickup-audit/input
case "$1" in
    native)
        test "$#" -eq 7
        first_dir=/station-pickup-project-plan
        first_path=$first_dir/plan.json
        second_path=$media/bridge.json
        ;;
    connected)
        test "$#" -eq 6
        first_dir=/station-physical-connected-plan/input
        first_path=$first_dir/request.json
        second_path=
        ;;
    dispatch)
        test "$#" -eq 6
        first_dir=/station-physical-end-plan/input
        first_path=$first_dir/dispatch.json
        second_path=
        ;;
    *) exit 1 ;;
esac
for directory in "$media" "$first_dir"; do
    test -d "$directory" && test ! -L "$directory"
    test "$(stat -c '%u:%g:%a' "$directory")" = 65532:65532:2750
done
check_source() {
    path=/station-pickup-source-ids/$1
    test -f "$path" && test ! -L "$path"
    test "$(stat -c '%u:%g:%a:%h' "$path")" = 65532:65532:440:1
    test "$(wc -c < "$path")" -eq 36 && test "$(cat "$path")" = "$2"
}
check_source native "$3"
check_source station "$4"
check_source recipient "$5"
umask 077
lock=$media/.pickup-inputs.lock
test ! -L "$lock"
if [ ! -e "$lock" ]; then (set -C; : > "$lock") || exit 1; fi
test -f "$lock" && test ! -s "$lock"
test "$(stat -c '%u:%g:%a:%h' "$lock")" = 65532:65532:600:1
exec 9<>"$lock"
flock -n 9
within_cutoff
first_temp=
second_temp=
trap 'test -z "$first_temp" || rm -f "$first_temp"; test -z "$second_temp" || rm -f "$second_temp"' EXIT
trap 'exit 1' INT TERM
decode() {
    IFS= read -r wire
    test "${#wire}" -le 2732
    printf '%s' "$wire" | base64 -d > "$1"
    test -s "$1" && test "$(wc -c < "$1")" -le 2048
    test "$(sha256sum "$1" | cut -d ' ' -f 1)" = "$2"
    chmod 0440 "$1"
}
first_temp=$(mktemp "$first_dir/.pickup.XXXXXXXX")
decode "$first_temp" "$6"
if [ -n "$second_path" ]; then
    second_temp=$(mktemp "$media/.bridge.XXXXXXXX")
    decode "$second_temp" "$7"
fi
if IFS= read -r trailer || [ -n "$trailer" ]; then exit 1; fi
existing() {
    test ! -L "$1"
    if [ -e "$1" ]; then
        test -f "$1"
        test "$(stat -c '%u:%g:%a:%h' "$1")" = 65532:65532:440:1
        cmp -s "$1" "$2"
    fi
}
existing "$first_path" "$first_temp"
if [ -n "$second_path" ]; then
    existing "$second_path" "$second_temp"
    if [ -e "$second_path" ]; then test -e "$first_path"; fi
fi
outcome=replayed
if [ ! -e "$first_path" ]; then
    within_cutoff
    mv -T -n "$first_temp" "$first_path"
    test ! -e "$first_temp"
    outcome=published
fi
if [ -n "$second_path" ] && [ ! -e "$second_path" ]; then
    within_cutoff
    mv -T -n "$second_temp" "$second_path"
    test ! -e "$second_temp"
    outcome=published
fi
within_cutoff
printf '%s\n' "$outcome"
