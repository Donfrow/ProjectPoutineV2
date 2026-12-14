set -eu
cd /station-enrollment-plan
test "$(stat -c '%u:%g:%a' .)" = 65532:65532:2750
tmp=$(mktemp .plan.XXXXXXXX)
trap 'rm -f -- "$tmp"' EXIT
head -c 1401 | tr -d '\015\012' | base64 -d >"$tmp"
size=$(wc -c <"$tmp")
test "$size" -gt 0 && test "$size" -le 1024
chmod 0440 "$tmp"
sync -f "$tmp"
# Link only when the final name is absent. The launcher requires one link.
if ! ln -- "$tmp" plan.json 2>/dev/null; then
    test ! -L plan.json && test "$(stat -c '%u:%g:%a:%h' plan.json)" = 65532:65532:440:1
    cmp -s "$tmp" plan.json || exit 1
fi
rm -f -- "$tmp"
sync -f .
