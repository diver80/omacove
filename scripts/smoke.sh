#!/usr/bin/env bash
# Uses the real program: builds omacove and runs `omacove check` in a throwaway HOME on
#   - a valid JSX widget: must exit 0 and report menu bar "CI ok" and status "ok",
#   - a widget whose command fails: must exit 1 and say the command failed.
#
#   ./scripts/smoke.sh
#
# Never against the real Keychain: a config without a vault file seeds example values and
# saves them over the vault entries of the Keychain / Secret Service item, and -config does
# not redirect that (issue #9). So this script always runs with OMACOVE_NO_KEYCHAIN=1 (an
# in-memory store) and a throwaway HOME, and aborts if that HOME resolves to the caller's real
# HOME or a child process does not see the NO_KEYCHAIN variables.
set -euo pipefail
cd "$(dirname "$0")/.."

orig_home=$(cd "${HOME:-/nonexistent}" 2>/dev/null && pwd -P || true)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
go build -o "$work/omacove" ./cmd/omacove # before HOME moves, so Go keeps its caches
export HOME="$work/home" XDG_CONFIG_HOME="$work/home/.config" OMACOVE_NO_KEYCHAIN=1 OMAMAC_NO_KEYCHAIN=1
mkdir -p "$HOME"
refuse() { echo "smoke.sh: refusing to run: $*" >&2; exit 2; }
new_home=$(cd "$HOME" && pwd -P)
if [ -n "$orig_home" ] && [ "$new_home" = "$orig_home" ]; then refuse "throwaway HOME resolves to the real HOME ($orig_home)"; fi
# What the binary will see: a child process must get both variables and the new HOME.
seen=$(env sh -c 'printf "%s|%s|%s" "${OMACOVE_NO_KEYCHAIN:-}" "${OMAMAC_NO_KEYCHAIN:-}" "$HOME"')
[ "$seen" = "1|1|$HOME" ] || refuse "a child process sees '$seen', want '1|1|$HOME'"

mkdir -p "$work/widgets"
cat > "$work/widgets/smoke-ok.jsx" <<'EOF'
export const meta = { title: "CI smoke", icon: "✅" };
export const command = "echo 42";
export const refreshFrequency = 60000;
export const menubar = () => "CI ok";
export const status = () => "ok";
export const render = ({ output }) => <div>Answer: {output}</div>;
EOF
cat > "$work/widgets/smoke-broken.jsx" <<'EOF'
export const meta = { title: "CI broken" };
export const command = "echo broken >&2; exit 3";
export const refreshFrequency = 60000;
export const render = ({ output, error }) => <div>{error || output}</div>;
EOF

fail() { echo "SMOKE FAILED: $*" >&2; exit 1; }
check() { "$work/omacove" -config "$work/config.json" check "$1" 2>&1; }

set +e
out=$(check "$work/widgets/smoke-ok.jsx"); code=$?
set -e
echo "$out"
[ "$code" -eq 0 ] || fail "valid widget exited $code"
grep -q 'Menu bar: "CI ok" · status: "ok"' <<<"$out" || fail "valid widget: unexpected menu bar/status"
grep -q '42' <<<"$out" || fail "valid widget: command output missing from the state"

set +e
out=$(check "$work/widgets/smoke-broken.jsx"); code=$?
set -e
echo "$out"
[ "$code" -eq 1 ] || fail "broken widget exited $code, want 1"
grep -q 'FAILED: the command failed' <<<"$out" || fail "broken widget: failure not reported"

echo "smoke OK"
