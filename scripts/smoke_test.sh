#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

PORT="${PORT:-8080}"
BASE_URL="http://127.0.0.1:${PORT}"
DB_PATH="$(mktemp -d)/smoke.db"
PID=""

cleanup() {
  if [[ -n "${PID}" ]] && kill -0 "${PID}" 2>/dev/null; then
    kill "${PID}" 2>/dev/null || true
    wait "${PID}" 2>/dev/null || true
  fi
  rm -f "${DB_PATH}" "${DB_PATH}-wal" "${DB_PATH}-shm"
  rm -rf "$(dirname "${DB_PATH}")"
}
trap cleanup EXIT

echo "==> building server"
go build -o /tmp/alert-router-smoke ./cmd/server

echo "==> starting server on :${PORT}"
DB_PATH="${DB_PATH}" ADDR=":${PORT}" /tmp/alert-router-smoke &
PID=$!

echo "==> waiting for /healthz"
for i in $(seq 1 30); do
  if curl -fsS "${BASE_URL}/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 0.2
done

HEALTH="$(curl -fsS "${BASE_URL}/healthz")"
echo "healthz: ${HEALTH}"
if [[ "${HEALTH}" != *'"ok"'* ]]; then
  echo "healthz did not report ok" >&2
  exit 1
fi

echo "==> posting event"
NOW="$(date +%s)"
RESP="$(curl -fsS -X POST "${BASE_URL}/api/v1/events" \
  -H 'Content-Type: application/json' \
  -d "{\"source\":\"smoke\",\"level\":\"ERROR\",\"title\":\"smoke test\",\"message\":\"hello\",\"occurred_at\":${NOW},\"tags\":{\"env\":\"smoke\"}}")"
echo "create response: ${RESP}"

EVENT_ID="$(echo "${RESP}" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')"
if [[ -z "${EVENT_ID}" ]]; then
  echo "failed to extract event id" >&2
  exit 1
fi

echo "==> fetching event ${EVENT_ID}"
DETAIL="$(curl -fsS "${BASE_URL}/api/v1/events/${EVENT_ID}")"
if [[ "${DETAIL}" != *'"id":'"${EVENT_ID}"* ]]; then
  echo "event detail did not match" >&2
  exit 1
fi

echo "==> verifying dedup increments"
DUP="$(curl -fsS -X POST "${BASE_URL}/api/v1/events" \
  -H 'Content-Type: application/json' \
  -d "{\"source\":\"smoke\",\"level\":\"ERROR\",\"title\":\"smoke test\",\"message\":\"hello\",\"occurred_at\":${NOW},\"tags\":{\"env\":\"smoke\"}}")"
if [[ "${DUP}" != *'"deduped":true'* ]]; then
  echo "duplicate event did not report deduped" >&2
  exit 1
fi

echo "==> creating a route"
ROUTE="$(curl -fsS -X POST "${BASE_URL}/api/v1/routes" \
  -H 'Content-Type: application/json' \
  -d '{"name":"smoke-route","source_match":"*","level_match":["ERROR"],"tag_match":{},"channels":[{"type":"webhook","config":{"url":"http://127.0.0.1:1/hook"}}],"priority":1,"enabled":true}')"
if [[ "${ROUTE}" != *'"id":'* ]]; then
  echo "route creation failed" >&2
  exit 1
fi

echo "==> checking stats"
STATS="$(curl -fsS "${BASE_URL}/api/v1/stats")"
if [[ "${STATS}" != *'"summary"'* ]]; then
  echo "stats did not return summary" >&2
  exit 1
fi

echo "SMOKE OK"
