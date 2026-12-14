#!/bin/sh
set -eu
umask 077
test "$(id -u):$(id -g)" = 65532:65532
test "$#" -eq 2
case "$1" in ''|*[!0-9]*) exit 1 ;; esac
case "$2" in ''|*[!a-f0-9]*) exit 1 ;; esac
test "${#1}" -eq 13
test "${#2}" -eq 64
within_cutoff() { test "$(date -u +%s%3N)" -lt "$1"; }
within_cutoff "$1"
directory=/station-wrap-plan
test ! -L "$directory"
test "$(stat -c '%u:%g:%a' "$directory")" = 65532:65532:2750

lock="$directory/.plan.lock"
test ! -L "$lock"
if [ ! -e "$lock" ]; then (set -C; : > "$lock") || exit 1; fi
test -f "$lock"
test "$(stat -c '%u:%g:%a:%h' "$lock")" = 65532:65532:600:1
test ! -s "$lock"
exec 9<>"$lock"
flock -n 9

next=$(mktemp "$directory/.plan.XXXXXXXX")
trap 'rm -f "$next"' EXIT
trap 'exit 1' INT TERM
IFS= read -r line
test -n "$line"
test "${#line}" -le 1368
trailing=
if IFS= read -r trailing || [ -n "$trailing" ]; then exit 1; fi
printf '%s' "$line" | base64 -d > "$next"
test -s "$next"
test "$(wc -c < "$next")" -le 1024
test "$(sha256sum "$next" | cut -d ' ' -f 1)" = "$2"
chmod 0440 "$next"
test "$(stat -c '%u:%g:%a:%h' "$next")" = 65532:65532:440:1

target="$directory/plan.json"
test ! -L "$target"
within_cutoff "$1"
if [ -e "$target" ]; then
    test -f "$target"
    test "$(stat -c '%u:%g:%a:%h' "$target")" = 65532:65532:440:1
    cmp -s "$target" "$next"
    within_cutoff "$1"
    printf 'replayed\n'
else
    mv -T -n "$next" "$target"
    test ! -e "$next"
    printf 'published\n'
fi
