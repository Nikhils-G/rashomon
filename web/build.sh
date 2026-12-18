#!/usr/bin/env bash
# Builds dist/rashomon.html, the one-file browser playground (design F17):
# the oracle/web module compiled to wasm, gzipped, base64-inlined with the
# page. Needs go (1.24+, for lib/wasm/wasm_exec.js) and node.
set -euo pipefail
export GOMAXPROCS="${GOMAXPROCS:-2}"
root="$(cd "$(dirname "$0")/.." && pwd)"
bin="$root/oracle/web/bin"
mkdir -p "$bin" "$root/dist"
(cd "$root/oracle/web" && GOOS=js GOARCH=wasm CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$bin/rashomon.wasm" .)
gzip -9 -n -c "$bin/rashomon.wasm" > "$bin/rashomon.wasm.gz"
node "$root/web/assemble.cjs" "$root" "$(go env GOROOT)/lib/wasm/wasm_exec.js" "$bin/rashomon.wasm.gz" "$root/dist/rashomon.html"
printf 'wasm %s bytes, gzipped %s; html gzipped %s bytes\n' \
  "$(wc -c < "$bin/rashomon.wasm")" "$(wc -c < "$bin/rashomon.wasm.gz")" "$(gzip -9 -c "$root/dist/rashomon.html" | wc -c)"
