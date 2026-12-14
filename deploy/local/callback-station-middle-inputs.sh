#!/bin/sh
set -eu
umask 077
test "$(id -u):$(id -g)" = 65532:65532
test "$#" -eq 3
case "$2" in ''|*[!0-9]*) exit 1 ;; esac
case "$3" in ''|*[!a-f0-9]*) exit 1 ;; esac
test "${#2}" -eq 13
test "${#3}" -eq 64
mode=rename
case "$1" in
    admission)
        directory=/station-prebridge-plans
        filename=admission.json
        mode=inode
        test "$(stat -c '%u:%g' "$directory")" = 0:65532
        ;;
    bridge)
        directory=/station-physical-bridge-plan/input
        filename=scope.json
        test "$(stat -c '%u:%g:%a' "$directory")" = 65532:65532:2750
        ;;
    custody)
        directory=/station-prebridge-plans/terminal
        filename=custody-p8.json
        test "$(stat -c '%u:%g:%a' "$directory")" = 65532:65532:2750
        ;;
    *) exit 1 ;;
esac
test ! -L "$directory"
deadline=$2
expected=$3
within_cutoff() { test "$(date -u +%s%3N)" -lt "$deadline"; }
within_cutoff

lock="$directory/.$filename.lock"
test ! -L "$lock"
if [ ! -e "$lock" ]; then (set -C; : > "$lock") || exit 1; fi
test -f "$lock"
test "$(stat -c '%u:%g:%a:%h' "$lock")" = 65532:65532:600:1
test ! -s "$lock"
exec 9<>"$lock"
flock -n 9

target="$directory/$filename"
temporary=
opened=no
cleanup() {
    if [ "$opened" = yes ] && [ ! -L "$target" ]; then
        chmod 0600 "$target" && : > "$target" && chmod 0440 "$target"
    fi
    if [ -n "$temporary" ]; then rm -f "$temporary"; fi
}
trap cleanup EXIT
trap 'exit 1' INT TERM
temporary=$(mktemp "$directory/.$filename.XXXXXXXX")
IFS= read -r line
test -n "$line"
test "${#line}" -le 1368
trailing=
if IFS= read -r trailing || [ -n "$trailing" ]; then exit 1; fi
printf '%s' "$line" | base64 -d > "$temporary"
test -s "$temporary"
test "$(wc -c < "$temporary")" -le 1024
test "$(sha256sum "$temporary" | cut -d ' ' -f 1)" = "$expected"
chmod 0440 "$temporary"
test "$(stat -c '%u:%g:%a:%h' "$temporary")" = 65532:65532:440:1
test ! -L "$target"
within_cutoff

if [ -e "$target" ]; then
    test -f "$target"
    test "$(stat -c '%u:%g:%a:%h' "$target")" = 65532:65532:440:1
    if cmp -s "$target" "$temporary"; then
        within_cutoff
        printf 'replayed\n'
        exit 0
    fi
    test "$mode" = inode
    test ! -s "$target"
    opened=yes
    chmod 0600 "$target"
    cat "$temporary" > "$target"
    chmod 0440 "$target"
    within_cutoff
    opened=no
else
    test "$mode" = rename
    within_cutoff
    mv -T -n "$temporary" "$target"
    test ! -e "$temporary"
fi
printf 'published\n'
