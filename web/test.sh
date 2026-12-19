#!/usr/bin/env bash
# Tests the playground: the Go API's own tests, the commit stamp in the page footer, web/test.cjs
# against the built wasm and the CLI, then,
# if a Chromium-family browser is installed, web/headless.cjs on the page.
# Run web/build.sh first. Optional: DOTENV_PKG=<node_modules/dotenv dir> also
# checks the vendored parse() against the package.
set -euo pipefail
export GOMAXPROCS="${GOMAXPROCS:-2}"
root="$(cd "$(dirname "$0")/.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
(cd "$root" && go build -buildvcs=false -o "$tmp/rashomon" ./cmd/rashomon)
# The page's Go API, natively (oracle/web/api_test.go).
(cd "$root/oracle/web" && go test -count=1 -buildvcs=false .)
# The page names the commit it was built from (web/build.sh), and it is this checkout's.
stamp="$(grep -oE 'Built from commit <span id="commit">[0-9a-f]+(-dirty)?</span>' "$root/dist/rashomon.html" | sed -E 's/.*">([^<]*)<.*/\1/')"
[ -n "$stamp" ] || { echo "FAIL: dist/rashomon.html has no commit stamp" >&2; exit 1; }
head="$(git -C "$root" rev-parse --short HEAD 2>/dev/null || true)"
if [ -n "$head" ] && [ "${stamp%-dirty}" != "$head" ]; then
  echo "FAIL: the page was built from $stamp, the checkout is at $head: run web/build.sh" >&2
  exit 1
fi
echo "page commit stamp: $stamp"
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
