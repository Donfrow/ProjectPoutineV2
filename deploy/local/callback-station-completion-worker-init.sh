#!/bin/sh
set -eu
umask 077
test "$(id -u):$(id -g)" = 65532:65532

private_directory() {
    directory=$1
    test ! -L "$directory"
    if [ ! -e "$directory" ]; then
        mkdir "$directory"
        chmod 2750 "$directory"
    fi
    test "$(stat -c '%u:%g:%a' "$directory")" = 65532:65532:2750
}

pending=
trap '[ -z "$pending" ] || rm -f "$pending"' EXIT
copy_private() {
    source=$1
    destination=$2
    maximum=$3
    pending=$(mktemp "${destination%/*}/.completion.XXXXXXXX")
    head -c "$((maximum + 1))" "$source" > "$pending"
    size=$(wc -c < "$pending")
    test "$size" -gt 0 && test "$size" -le "$maximum"
    if [ "$maximum" = 64 ]; then
        test "$size" -eq 64
        LC_ALL=C grep -Eq '^[0-9a-f]{64}$' "$pending"
    fi
    chmod 0440 "$pending"
    test "$(stat -c '%u:%g:%a:%h' "$pending")" = 65532:65532:440:1
    mv -f "$pending" "$destination"
    pending=
}

for lane in end report wrap pickup; do
    child=input
    case "$lane" in wrap|pickup) child=private ;; esac
    private_directory "/setup/$lane/plan/$child"
    private_directory "/setup/$lane/tls/$child"
    for file in ca.crt tls.crt tls.key; do
        copy_private "/sources/$lane/tls/$file" "/setup/$lane/tls/$child/$file" 16384
    done
done

private_directory /setup/end/native/input
copy_private /sources/end/key/station-physical-end-key /setup/end/native/input/end-key 64
copy_private /sources/end/esl/password /setup/end/native/input/esl-password 64
if cmp -s /setup/end/native/input/end-key /setup/end/native/input/esl-password; then exit 1; fi
private_directory /setup/report/pin/input
copy_private /sources/report/pin/public-key /setup/report/pin/input/public-key 64
private_directory /setup/report/audit/input
