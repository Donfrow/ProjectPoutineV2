#!/bin/sh
set -eu
umask 077
test "$(id -u):$(id -g)" = 65532:65532

private_directory() {
    path=$1
    test ! -L "$path"
    mkdir -p "$path"
    chmod 2750 "$path"
    test "$(stat -c '%u:%g:%a' "$path")" = 65532:65532:2750
}

blank_file() {
    file=$1
    mode=$2
    test ! -L "$file"
    if [ ! -e "$file" ]; then (set -C; : > "$file"); fi
    test ! -s "$file"
    chmod "$mode" "$file"
    test "$(stat -c '%u:%g:%a:%h' "$file")" = "65532:65532:$mode:1"
}

pending=
trap '[ -z "$pending" ] || rm -f "$pending"' EXIT
copy_private_file() {
    source=$1
    target=$2
    pending=$(mktemp "${target%/*}/.station.XXXXXXXX")
    head -c 16385 "$source" > "$pending"
    size=$(wc -c < "$pending")
    test "$size" -ge 1 && test "$size" -le 16384
    chmod 0440 "$pending"
    test "$(stat -c '%u:%g:%a:%h' "$pending")" = 65532:65532:440:1
    mv -f "$pending" "$target"
    pending=
}

for name in park-witness terminal transfer-secret receipt-pins park-proof; do
    private_directory "/prepare/plans/$name"
done
for name in park-ipc terminal-report transfer-ready admission-handoff park-proof-ipc; do
    private_directory "/prepare/$name/private"
    private_directory "/prepare/$name/private/control"
done

# A publisher may fill only the precreated scope inodes, not the parent
# credential directories. Their consumer file mounts remain read-only.
blank_file /prepare/plans/park-challenge 400
blank_file /prepare/relay-input/park-challenge 400
for name in checkpoint eligibility transfer admission; do
    blank_file "/prepare/plans/$name.json" 440
done

for lane in checkpoint eligibility custody transfer parkproof; do
    private_directory "/prepare/tls/$lane/private"
    for file in ca.crt tls.crt tls.key; do
        copy_private_file "/sources/$lane/$file" "/prepare/tls/$lane/private/$file"
    done
done
for lane in checkpoint eligibility transfer; do
    blank_file "/prepare/tls/$lane/private/scope.json" 440
done

private_directory /prepare/admission-signer/private
private_directory /prepare/admission-auth/input
blank_file /prepare/admission-signer/private/scope.json 440
copy_private_file /sources/native/station-qa-key /prepare/admission-signer/private/station-key
copy_private_file /sources/native/station-recipient-admission-key /prepare/admission-auth/input/admission-key
copy_private_file /sources/esl/password /prepare/admission-signer/private/esl-password
copy_private_file /sources/esl/password /prepare/admission-auth/input/esl-password
for key in /prepare/admission-signer/private/station-key /prepare/admission-auth/input/admission-key \
    /prepare/admission-signer/private/esl-password /prepare/admission-auth/input/esl-password; do
    test "$(wc -c < "$key")" -eq 64
    LC_ALL=C grep -Eq '^[0-9a-f]{64}$' "$key"
done
! cmp -s /prepare/admission-signer/private/station-key /prepare/admission-auth/input/admission-key
! cmp -s /prepare/admission-signer/private/station-key /prepare/admission-signer/private/esl-password
! cmp -s /prepare/admission-auth/input/admission-key /prepare/admission-auth/input/esl-password
test ! -e /prepare/admission-plan/input && test ! -L /prepare/admission-plan/input
