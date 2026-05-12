#!/bin/bash
# gateway/kong/install.sh — Install Kong Gateway in DB-less mode
#
# Prerequisites:
#   - kubectl configured for target cluster
#   - helm >= 3.x installed
#   - Optionally: rsa_public_key in kong.yaml filled in (or OpenBao configured)
#
# Usage:
#   chmod +x install.sh && ./install.sh

set -euo pipefail

NAMESPACE="kong"
RELEASE="kong"
CHART="kong/kong"
VALUES_FILE="$(dirname "$0")/helm-values.yaml"
CONFIG_FILE="$(dirname "$0")/kong.yaml"

log() { echo "[$(date '+%H:%M:%S')] $*"; }

log "=== Kong Gateway Install ==="

# ── 1. Helm repo ──────────────────────────────────────────────────────────────
log "Adding Kong Helm repo..."
helm repo add kong https://charts.konghq.com --force-update
helm repo update kong
log "Kong chart version: $(helm search repo kong/kong --output json | python3 -c 'import sys,json; print(json.load(sys.stdin)[0]["version"])')"

# ── 2. Namespace ──────────────────────────────────────────────────────────────
kubectl create namespace "${NAMESPACE}" --dry-run=client -o yaml | kubectl apply -f -
log "Namespace '${NAMESPACE}' ensured."

# ── 3. Declarative config Secret ─────────────────────────────────────────────
log "Creating kong-declarative-config Secret from kong.yaml..."
kubectl create secret generic kong-declarative-config \
  --from-file=kong.yaml="${CONFIG_FILE}" \
  --namespace "${NAMESPACE}" \
  --dry-run=client -o yaml | kubectl apply -f -
log "Secret applied."

# ── 4. Helm install / upgrade ─────────────────────────────────────────────────
log "Installing Kong (release: ${RELEASE})..."
helm upgrade --install "${RELEASE}" "${CHART}" \
  --namespace "${NAMESPACE}" \
  --values "${VALUES_FILE}" \
  --set ingressController.installCRDs=false \
  --wait --timeout 5m
log "Kong Helm chart applied."

# ── 5. Wait for rollout ───────────────────────────────────────────────────────
log "Waiting for Kong pods to be ready..."
kubectl rollout status deployment/"${RELEASE}-kong" -n "${NAMESPACE}" --timeout=3m
log "Kong pods ready."

# ── 6. Quick verify ───────────────────────────────────────────────────────────
log "Verifying Kong Admin API..."
kubectl port-forward -n "${NAMESPACE}" svc/"${RELEASE}-kong-admin" 8001:8001 &
PF_PID=$!
sleep 3

STATUS=$(curl -sf http://localhost:8001/status | python3 -c "import sys,json; d=json.load(sys.stdin); print(d.get('database',{}).get('reachable','N/A'), 'db-less:',d.get('configuration',{}).get('database','?'))" 2>/dev/null || echo "FAILED")
log "Kong status: ${STATUS}"

ROUTE_COUNT=$(curl -sf http://localhost:8001/routes | python3 -c "import sys,json; print(json.load(sys.stdin)['total'])" 2>/dev/null || echo "0")
log "Routes loaded: ${ROUTE_COUNT}"

SERVICE_COUNT=$(curl -sf http://localhost:8001/services | python3 -c "import sys,json; print(json.load(sys.stdin)['total'])" 2>/dev/null || echo "0")
log "Services loaded: ${SERVICE_COUNT}"

kill $PF_PID 2>/dev/null || true

log ""
log "=== Kong install complete ==="
log "Admin API:  kubectl port-forward -n kong svc/kong-kong-admin 8001:8001"
log "Proxy:      http://kong-kong-proxy.kong.svc.cluster.local:8000 (in-cluster)"
log ""
log "Next: Run gateway/nginx/install.sh to deploy the WAF Ingress"
