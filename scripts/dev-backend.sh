#!/bin/sh
# Builds and runs the server for development behind the Vite dev server, with
# every module on. DEV_PUBLIC is the origin browsers use: the Vite server's.
set -eu
cd "$(dirname "$0")/.."
go build -o bin/spacemate ./cmd/spacemate
export SPACEMATE_HTTP_LISTEN="${SPACEMATE_HTTP_LISTEN:-127.0.0.1:8097}"
export SPACEMATE_HTTP_EXTERNAL_URL="${DEV_PUBLIC:-http://127.0.0.1:5173}"
export SPACEMATE_HTTP_TRUSTED_PROXIES="${SPACEMATE_HTTP_TRUSTED_PROXIES:-127.0.0.1/32}"
export SPACEMATE_DATA_DIR="${SPACEMATE_DATA_DIR:-.data/dev}"
export SPACEMATE_LOG_FORMAT="${SPACEMATE_LOG_FORMAT:-text}"
export SPACEMATE_BOOTSTRAP_PASSWORD="${SPACEMATE_BOOTSTRAP_PASSWORD:-development-only}"
export SPACEMATE_FEATURES_MCP="${SPACEMATE_FEATURES_MCP:-true}"
export SPACEMATE_FEATURES_PULSE="${SPACEMATE_FEATURES_PULSE:-true}"
export SPACEMATE_FEATURES_WEBHOOKS="${SPACEMATE_FEATURES_WEBHOOKS:-true}"
exec ./bin/spacemate serve
