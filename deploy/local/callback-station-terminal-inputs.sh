#!/bin/sh
set -eu
test "$(id -u):$(id -g)" = 65532:65532
test "$#" -eq 1
case "$1" in ''|*[!0-9]*) exit 1 ;; esac
test "${#1}" -eq 13
report=/station-physical-terminal-pair-plan/input
audit=/station-physical-terminal-pair-audit/input
for directory in "$report" "$audit"; do
    test -d "$directory"
    test ! -L "$directory"
    test "$(stat -c '%u:%g:%a' "$directory")" = 65532:65532:2750
done
umask 077
lock="$audit/.publish.lock"
test ! -L "$lock"
if [ ! -e "$lock" ]; then (set -C; : > "$lock") || exit 1; fi
test -f "$lock"
test "$(stat -c '%u:%g:%a:%h' "$lock")" = 65532:65532:600:1
test ! -s "$lock"
exec 9<>"$lock"
flock -n 9
report_temp=
audit_temp=
trap 'test -z "$report_temp" || rm -f "$report_temp"; test -z "$audit_temp" || rm -f "$audit_temp"' EXIT
trap 'exit 1' INT TERM
within_cutoff() {
    now=$(date +%s%3N)
    test "$now" -lt "$1"
}
within_cutoff "$1"
report_temp=$(mktemp "$report/.scope.XXXXXXXX")
audit_temp=$(mktemp "$audit/.pickup.XXXXXXXX")
IFS= read -r report_value
IFS= read -r audit_value
if IFS= read -r trailing || [ -n "$trailing" ]; then exit 1; fi
printf '%s' "$report_value" | base64 -d > "$report_temp"
printf '%s' "$audit_value" | base64 -d > "$audit_temp"
test -s "$report_temp"
test "$(wc -c < "$report_temp")" -le 2048
test -s "$audit_temp"
test "$(wc -c < "$audit_temp")" -le 6000
chmod 0440 "$report_temp" "$audit_temp"
report_file="$report/scope.json"
audit_file="$audit/pickup.json"
test ! -L "$report_file"
test ! -L "$audit_file"
verified_file() {
    test -f "$1"
    test "$(stat -c '%u:%g:%a:%h' "$1")" = 65532:65532:440:1
    cmp -s "$1" "$2"
}
if [ -e "$audit_file" ]; then
    verified_file "$report_file" "$report_temp"
    verified_file "$audit_file" "$audit_temp"
    within_cutoff "$1"
    printf '%s\n' replayed
    exit 0
fi
within_cutoff "$1"
outcome=published
if [ -e "$report_file" ]; then
    verified_file "$report_file" "$report_temp"
    outcome=replayed
else
    mv -T -n "$report_temp" "$report_file"
    test ! -e "$report_temp"
fi
within_cutoff "$1"
mv -T -n "$audit_temp" "$audit_file"
test ! -e "$audit_temp"
printf '%s\n' "$outcome"
