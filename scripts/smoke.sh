#!/usr/bin/env bash
set -euo pipefail

GO_PORT="${GO_PORT:-8088}"
RUST_PORT="${RUST_PORT:-8081}"
GRPC_PORT="${GRPC_PORT:-50051}"
SKIP_SPAWN="${SKIP_SPAWN:-0}"

cleanup() {
  if [[ "$SKIP_SPAWN" != "1" ]]; then
    kill "${PID_GRPC:-}" "${PID_RUST:-}" "${PID_GO:-}" 2>/dev/null || true
    wait 2>/dev/null || true
  fi
}
trap cleanup EXIT

if [[ "$SKIP_SPAWN" != "1" ]]; then
  GRPC_ADDR="127.0.0.1:${GRPC_PORT}" ./target/release/rust-grpc &
  PID_GRPC=$!

  HTTP_ADDR="127.0.0.1:${RUST_PORT}" ./target/release/api-rust &
  PID_RUST=$!

  HTTP_ADDR=":${GO_PORT}" RUST_GRPC_URL="127.0.0.1:${GRPC_PORT}" ./api-go/api-go &
  PID_GO=$!
fi

# Aguarda readiness real dos servidores HTTP (até 10s)
ready=0
for _ in $(seq 1 50); do
  if curl -fsS "http://127.0.0.1:${GO_PORT}/health" >/dev/null 2>&1 && \
     curl -fsS "http://127.0.0.1:${RUST_PORT}/health" >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 0.2
done

if [[ "$ready" -ne 1 ]]; then
  echo "[ERRO] Servidores não responderam /health a tempo." >&2
  exit 1
fi

assert_contains() {
  local label="$1"
  local body="$2"
  local expected="$3"
  if [[ "$body" != *"$expected"* ]]; then
    echo "[FALHA] ${label}: esperado conter '${expected}', recebido: ${body}" >&2
    exit 1
  fi
}

echo "=== [1/3] CRYPTO (4 topologias) ==="
CRYPTO_PAYLOAD='{"payload":"gorust-pipeline-payload","salt":"static-salt-v1","iterations":1000}'
CRYPTO_EXPECT='f4152bcadb90c53508509eb1064099160f11193b7a79421b5e0d5d342e1212ca'
for url in \
  "http://127.0.0.1:${GO_PORT}/go/crypto" \
  "http://127.0.0.1:${GO_PORT}/cgo/crypto" \
  "http://127.0.0.1:${GO_PORT}/grpc/crypto" \
  "http://127.0.0.1:${RUST_PORT}/rust/crypto"; do
  body=$(curl -fsS -X POST "$url" -H 'Content-Type: application/json' -d "$CRYPTO_PAYLOAD")
  assert_contains "$url" "$body" "$CRYPTO_EXPECT"
  printf "OK  %-38s -> %s\n" "$url" "$body"
done

echo "=== [2/3] DLP (4 topologias) ==="
DLP_PAYLOAD='{"logs":["user cpf=123.456.789-00 email=hellyel@example.com auth=sk_live_9f8e7d6c5b4a32109876"]}'
DLP_EXPECT='user cpf=[CPF:f788964b] email=[EMAIL:b992fd87] auth=[TOKEN:eb35dec5]'
for url in \
  "http://127.0.0.1:${GO_PORT}/go/dlp" \
  "http://127.0.0.1:${GO_PORT}/cgo/dlp" \
  "http://127.0.0.1:${GO_PORT}/grpc/dlp" \
  "http://127.0.0.1:${RUST_PORT}/rust/dlp"; do
  body=$(curl -fsS -X POST "$url" -H 'Content-Type: application/json' -d "$DLP_PAYLOAD")
  assert_contains "$url" "$body" "$DLP_EXPECT"
  assert_contains "$url" "$body" '"redactions_count":3'
  printf "OK  %-38s -> %s\n" "$url" "$body"
done

echo "=== [3/3] CONCURRENCY (4 topologias) ==="
CONC_PAYLOAD='{"tasks":1000,"io_delay_ms":1}'
for url in \
  "http://127.0.0.1:${GO_PORT}/go/concurrency" \
  "http://127.0.0.1:${GO_PORT}/cgo/concurrency" \
  "http://127.0.0.1:${GO_PORT}/grpc/concurrency" \
  "http://127.0.0.1:${RUST_PORT}/rust/concurrency"; do
  body=$(curl -fsS -X POST "$url" -H 'Content-Type: application/json' -d "$CONC_PAYLOAD")
  assert_contains "$url" "$body" '"completed_tasks":1000'
  assert_contains "$url" "$body" '"checksum":626701647711576428'
  printf "OK  %-38s -> %s\n" "$url" "$body"
done

echo "=== PARIDADE 12/12 VALIDADA COM SUCESSO ==="
