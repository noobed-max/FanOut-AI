#!/bin/sh
# entrypoint.sh — writes Hermes .env from environment variables, then starts the agent.
# API key is hardcoded for initial build; update later via K8s secret/ConfigMap.

set -e

HERMES_DIR="/root/.hermes"
mkdir -p "${HERMES_DIR}"

# Write .env — Hermes reads this at startup
cat > "${HERMES_DIR}/.env" << EOF
HERMES_API_KEY=${HERMES_API_KEY:-test123}
LLM_ENDPOINT=${LLM_ENDPOINT:-https://generativelanguage.googleapis.com/v1beta/openai}
LLM_API_KEY=${LLM_API_KEY:-}
KAFKA_BROKERS=${KAFKA_BROKERS:-platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092}
AI_REQUESTS_TOPIC=ai-requests
AI_RESULTS_TOPIC=ai-results
HERMES_LOG_LEVEL=${HERMES_LOG_LEVEL:-info}
EOF

echo "[hermes-entrypoint] .env written to ${HERMES_DIR}/.env"
echo "[hermes-entrypoint] LLM_ENDPOINT=${LLM_ENDPOINT}"
echo "[hermes-entrypoint] Starting hermes gateway on port ${HERMES_PORT:-8642}..."

exec hermes gateway --port "${HERMES_PORT:-8642}" --config "${HERMES_DIR}/.env"
