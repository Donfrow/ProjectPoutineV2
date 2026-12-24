#!/bin/sh
set -eu
umask 077
test "$(id -u):$(id -g)" = 65532:65532

prepare_input() {
    directory=$1
    test ! -L "$directory"
    if [ ! -e "$directory" ]; then
        mkdir "$directory"
        chmod 2750 "$directory"
    fi
    test "$(stat -c '%u:%g:%a' "$directory")" = '65532:65532:2750'
}

pending=
trap '[ -z "$pending" ] || rm -f "$pending"' EXIT
copy_input() {
    source=$1
    destination=$2
    limit=$3
    pending=$(mktemp "${destination%/*}/.no-answer.XXXXXXXX")
    head -c "$((limit + 1))" "$source" > "$pending"
    size=$(wc -c < "$pending")
    test "$size" -gt 0 && test "$size" -le "$limit"
    if [ "$limit" -eq 64 ]; then
        test "$size" -eq 64
        LC_ALL=C grep -Eq '^[a-f0-9]{64}$' "$pending"
    fi
    chmod 0440 "$pending"
    test "$(stat -c '%u:%g:%a:%h' "$pending")" = '65532:65532:440:1'
    mv -f "$pending" "$destination"
    pending=
}

for lane in station recipient apply; do
    prepare_input "/setup/$lane/scope/input"
    prepare_input "/setup/$lane/tls/input"
    for file in ca.crt tls.crt tls.key; do
        copy_input "/sources/$lane/tls/$file" "/setup/$lane/tls/input/$file" 16384
    done
done
for lane in station recipient; do
    prepare_input "/setup/$lane/esl/input"
    copy_input /sources/esl/password "/setup/$lane/esl/input/esl-password" 64
    placeholder="/setup/$lane/scope/input/esl-password"
    test ! -L "$placeholder"
    if [ ! -e "$placeholder" ]; then (set -C; : > "$placeholder"); fi
    chmod 0440 "$placeholder"
    test ! -s "$placeholder"
done
test ! -e /setup/apply/scope/input/esl-password
for pair in 'station recipient' 'station apply' 'recipient apply'; do
    first=${pair% *}
    second=${pair#* }
    for file in tls.crt tls.key; do
        if cmp -s "/setup/$first/tls/input/$file" "/setup/$second/tls/input/$file"; then exit 1; fi
    done
done
