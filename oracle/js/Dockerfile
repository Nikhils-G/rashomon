# rashomon/js:1 = pinned node:24.19.0-bookworm-slim + dotenv 18.0.10 from package-lock.json
# (npm ci checks the sha512 integrity hash). Runs harness.js; see docs/PROTOCOL.md.
FROM node:24.19.0-bookworm-slim@sha256:a9f5f7c91a432850b2a8a7797adf5eadb6c733ceed61167806cee7ea7fbc29df
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --ignore-scripts --no-audit --no-fund \
 && npm cache clean --force \
 && node -e 'const v=require("dotenv/package.json").version; if (v !== "18.0.10") throw new Error(v)' \
 && test "$(node --version)" = v24.19.0
COPY harness.js ./
