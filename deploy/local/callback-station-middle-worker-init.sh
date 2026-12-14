#!/bin/sh
set -eu
umask 077
test "$(id -u):$(id -g)" = 65532:65532

prepare_dir() {
    directory=$1
    mode=$2
    test ! -L "$directory"
    if [ ! -e "$directory" ]; then
        mkdir "$directory"
        chmod "$mode" "$directory"
    fi
    test "$(stat -c '%u:%g:%a' "$directory")" = "65532:65532:$mode"
}

pending=
trap '[ -z "$pending" ] || rm -f "$pending"' EXIT
copy_input() {
    source=$1
    destination=$2
    limit=$3
    pending=$(mktemp "${destination%/*}/.middle.XXXXXXXX")
    head -c "$((limit + 1))" "$source" > "$pending"
    size=$(wc -c < "$pending")
    test "$size" -gt 0
    test "$size" -le "$limit"
    case "$limit" in
        64) test "$size" -eq 64; LC_ALL=C grep -Eq '^[0-9a-f]{64}$' "$pending" ;;
        36) test "$size" -eq 36; LC_ALL=C grep -Eq '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' "$pending" ;;
    esac
    chmod 0440 "$pending"
    test "$(stat -c '%u:%g:%a:%h' "$pending")" = 65532:65532:440:1
    mv -f "$pending" "$destination"
    pending=
}

for lane in bridge native station recipient connected; do
    prepare_dir "/setup/$lane/tls/input" 2750
    for file in ca.crt tls.crt tls.key; do
        copy_input "/sources/$lane/tls/$file" "/setup/$lane/tls/input/$file" 16384
    done
done

for lane in native station recipient; do
    prepare_dir "/setup/$lane/id/private" 2750
    copy_input "/sources/pickup/$lane" "/setup/$lane/id/private/source-id" 36
    test "$(cat "/setup/$lane/id/private/source-id")" != 00000000-0000-0000-0000-000000000000
    placeholder="/setup/$lane/tls/input/source-id"
    test ! -L "$placeholder"
    if [ ! -e "$placeholder" ]; then (set -C; : > "$placeholder"); fi
    chmod 0440 "$placeholder"
    test ! -s "$placeholder"
done
for pair in 'native station' 'native recipient' 'station recipient'; do
    first=${pair% *}
    second=${pair#* }
    if cmp -s "/setup/$first/id/private/source-id" "/setup/$second/id/private/source-id"; then exit 1; fi
done

prepare_dir /setup/bridge/plan/input 2750
prepare_dir /setup/bridge/native/input 2750
prepare_dir /setup/bridge/grant-audit/input 2770
prepare_dir /setup/pickup/media-audit/input 2750
prepare_dir /setup/pickup/handoff/private 2750
prepare_dir /setup/pickup/handoff/private/control 2750
prepare_dir /setup/connected/plan/input 2750
prepare_dir /setup/connected/native/input 2750
prepare_dir /setup/connected/attestation/input 2750
copy_input /sources/native/station-bridge-key /setup/bridge/native/input/bridge-key 64
copy_input /sources/esl/password /setup/bridge/native/input/esl-password 64
copy_input /sources/native/station-connected-media-key /setup/connected/native/input/connected-key 64
copy_input /sources/esl/password /setup/connected/native/input/esl-password 64
copy_input /sources/signer/seed /setup/connected/attestation/input/seed 64

for file in /setup/bridge/native/input/bridge-key /setup/connected/native/input/connected-key /setup/connected/attestation/input/seed; do
    if cmp -s "$file" /setup/bridge/native/input/esl-password; then exit 1; fi
done
if cmp -s /setup/bridge/native/input/bridge-key /setup/connected/native/input/connected-key ||
   cmp -s /setup/bridge/native/input/bridge-key /setup/connected/attestation/input/seed ||
   cmp -s /setup/connected/native/input/connected-key /setup/connected/attestation/input/seed; then exit 1; fi
