#!/bin/sh
set -eu
umask 077
test "$(id -u):$(id -g)" = 65532:65532

private_directory() {
    directory=$1
    permissions=$2
    test ! -L "$directory"
    mkdir -p "$directory"
    case "$permissions" in
        700) chmod 00700 "$directory" ;;
        2750) chmod 2750 "$directory" ;;
        *) exit 1 ;;
    esac
    test "$(stat -c '%u:%g:%a' "$directory")" = "65532:65532:$permissions"
}

private_directory /provision/input 700
private_directory /provision/ipc 2750
private_directory /provision/ipc/control 2750
private_directory /setup/native-executor/private 700
private_directory /setup/handoff/private 2750
private_directory /setup/handoff/private/control 2750
private_directory /setup/sip-plan/private 2750
private_directory /setup/claim/private 2750
private_directory /setup/witness/private 2750
private_directory /setup/witness-scope/private 700
private_directory /setup/browser/private 2750

pending=
trap '[ -z "$pending" ] || rm -f "$pending"' EXIT
copy_private_file() {
    source=$1
    target=$2
    permissions=$3
    limit=$4
    pending=$(mktemp "${target%/*}/.station.XXXXXXXX")
    # Projected Secrets use symlinks. Workers receive ordinary owned files instead.
    head -c "$((limit + 1))" "$source" > "$pending"
    size=$(wc -c < "$pending")
    [ "$size" -ge 1 ] && [ "$size" -le "$limit" ]
    chmod "$permissions" "$pending"
    test "$(stat -c '%u:%g:%a:%h' "$pending")" = "65532:65532:$permissions:1"
    mv -f "$pending" "$target"
    pending=
}

for lane in claim witness browser; do
    for file in ca.crt tls.crt tls.key; do
        copy_private_file "/sources/$lane/$file" "/setup/$lane/private/$file" 440 16384
    done
done
copy_private_file /sources/esl/password /setup/native-executor/private/esl-password 400 64
copy_private_file /sources/native/station-qa-key /setup/native-executor/private/signing-key 400 64
for credential in esl-password signing-key; do
    test "$(wc -c < "/setup/native-executor/private/$credential")" -eq 64
    LC_ALL=C grep -Eq '^[0-9a-f]{64}$' "/setup/native-executor/private/$credential"
done

# The readonly witness receives a bind mount of the scope inode. Only the
# switch writes that inode, so it never needs to mount the witness TLS volume.
# Leave both paths empty until the installed operator provisions the attempt.
for scope_file in /setup/witness/private/scope.json /setup/witness-scope/private/scope.json; do
    test ! -L "$scope_file"
    if [ ! -e "$scope_file" ]; then
        (set -C; : > "$scope_file")
    fi
    chmod 0440 "$scope_file"
    test "$(stat -c '%u:%g:%a:%h' "$scope_file")" = 65532:65532:440:1
done
