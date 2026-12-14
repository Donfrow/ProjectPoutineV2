#!/bin/sh
set -eu
umask 077
test "$(id -u):$(id -g)" = 65532:65532
test "$#" -eq 2
case "$1" in ''|*[!0-9]*) exit 1 ;; esac
case "$2" in ''|*[!0-9a-f]*) exit 1 ;; esac
test "${#2}" -eq 64
limit=$1
digest=$2
test "$(date -u +%s%3N)" -lt "$limit"
cd /station-prebridge-plans
test "$(stat -c '%u:%g' .)" = 0:65532
test ! -L .recipient-published

# These targets are already mounted as individual read-only files in their actors.
inodes='park-challenge checkpoint.json eligibility.json transfer.json'
ordinary='park-witness/scope.json terminal/scope.json terminal/physical.json transfer-secret/scope.json transfer-secret/ready.json receipt-pins/pins.json receipt-pins/public-key park-proof/scope.json'
for dir in park-witness terminal transfer-secret receipt-pins park-proof; do
    test ! -L "$dir"
    test "$(stat -c '%u:%g:%a' "$dir")" = 65532:65532:2750
done

mkdir .recipient-lock
mutated=no
marker=.recipient-published
stage() { printf '.recipient-lock/%s' "$(printf '%s' "$1" | tr / _)"; }
mode() { if [ "$1" = park-challenge ]; then printf 400; else printf 440; fi; }
cleanup() {
    if [ "$mutated" = yes ] && [ ! -e "$marker" ]; then
        for target in $inodes; do
            test ! -L "$target" || continue
            chmod 0600 "$target" && : > "$target" && chmod "0$(mode "$target")" "$target"
        done
        for target in $ordinary; do rm -f "$target"; done
    fi
    for target in $inodes $ordinary; do rm -f "$(stage "$target")"; done
    rm -f .recipient-lock/marker
    rmdir .recipient-lock
}
trap cleanup EXIT
trap 'exit 1' INT TERM

for target in $inodes $ordinary; do
    IFS= read -r line
    test -n "$line"
    test "${#line}" -le 1368
    next=$(stage "$target")
    printf '%s' "$line" | base64 -d > "$next"
    test -s "$next"
    test "$(wc -c < "$next")" -le 1024
    chmod "0$(mode "$target")" "$next"
done
extra=
if IFS= read -r extra || [ -n "$extra" ]; then exit 1; fi
actual=$(
    for target in $inodes $ordinary; do
        if [ "$target" != park-challenge ]; then printf '\n'; fi
        cat "$(stage "$target")"
    done | sha256sum | cut -d ' ' -f 1
)
test "$actual" = "$digest"
test "$(date -u +%s%3N)" -lt "$limit"

if [ -e "$marker" ]; then
    test "$(stat -c '%u:%g:%a:%h' "$marker")" = 65532:65532:400:1
    test "$(cat "$marker")" = "$digest"
    for target in $inodes $ordinary; do
        test ! -L "$target"
        test -f "$target"
        test "$(stat -c '%u:%g:%a:%h' "$target")" = "65532:65532:$(mode "$target"):1"
        cmp -s "$target" "$(stage "$target")"
    done
    printf 'replayed\n'
    exit 0
fi

for target in $inodes; do
    test ! -L "$target"
    test -f "$target"
    test ! -s "$target"
    test "$(stat -c '%u:%g:%a:%h' "$target")" = "65532:65532:$(mode "$target"):1"
done
for target in $ordinary; do
    test ! -e "$target"
    test ! -L "$target"
done
mutated=yes
for target in $inodes; do
    chmod 0600 "$target"
    cat "$(stage "$target")" > "$target"
    chmod "0$(mode "$target")" "$target"
done
for target in $ordinary; do
    next=$(stage "$target")
    ln "$next" "$target"
    rm -f "$next"
done
printf '%s' "$digest" > .recipient-lock/marker
chmod 0400 .recipient-lock/marker
test "$(date -u +%s%3N)" -lt "$limit"
ln .recipient-lock/marker "$marker"
rm -f .recipient-lock/marker
printf 'published\n'
