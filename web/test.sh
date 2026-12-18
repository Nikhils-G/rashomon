#!/usr/bin/env bash
# Tests the playground: web/test.cjs against the built wasm and the CLI, then,
# if a Chromium-family browser is installed, web/headless.cjs on the page.
# Run web/build.sh first. Optional: DOTENV_PKG=<node_modules/dotenv dir> also
# checks the vendored parse() against the package.
set -euo pipefail
export GOMAXPROCS="${GOMAXPROCS:-2}"
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
(cd "$root" && go build -o "$tmp/rashomon" ./cmd/rashomon)
node "$root/web/test.cjs" "$(go env GOROOT)/lib/wasm/wasm_exec.js" "$root/oracle/web/bin/rashomon.wasm.gz" "$tmp/rashomon" ${DOTENV_PKG:+"$DOTENV_PKG"}
for b in google-chrome chromium chromium-browser brave-browser; do
  if command -v "$b" >/dev/null; then
    exe="$(command -v "$b")"
    [ "$b" = brave-browser ] && [ -x /opt/brave.com/brave/brave ] && exe=/opt/brave.com/brave/brave # the wrapper script hung in headless runs here
    node "$root/web/headless.cjs" "$exe" "$root/dist/rashomon.html" "$tmp"
    exit
  fi
done
echo "no headless browser found: skipped web/headless.cjs"
