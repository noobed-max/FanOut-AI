#!/bin/bash
# gateway/nginx/install.sh — Install Nginx ingress-nginx + ModSecurity WAF
#
# Prerequisites:
#   - kubectl configured
#   - helm >= 3.x installed
#   - Kong already installed (gateway/kong/install.sh)
#   - cert-manager installed (for TLS, optional in dev)
#
# Usage:
#   chmod +x install.sh && ./install.sh

set -euo pipefail

NAMESPACE="ingress-nginx"
RELEASE="nginx-ingress"
CHART="ingress-nginx/ingress-nginx"
VALUES_FILE="$(dirname "$0")/helm-values.yaml"

log() { echo "[$(date '+%H:%M:%S')] $*"; }

log "=== Nginx ingress-nginx + ModSecurity Install ==="

# ── 1. Helm repo ──────────────────────────────────────────────────────────────
log "Adding ingress-nginx Helm repo..."
helm repo add ingress-nginx https://kubernetes.github.io/ingress-nginx --force-update
helm repo update ingress-nginx
log "Chart version: $(helm search repo ingress-nginx/ingress-nginx --output json | python3 -c 'import sys,json; print(json.load(sys.stdin)[0]["version"])')"

# ── 2. Namespace ──────────────────────────────────────────────────────────────
kubectl create namespace "${NAMESPACE}" --dry-run=client -o yaml | kubectl apply -f -

# ── 3. Install ────────────────────────────────────────────────────────────────
log "Installing ingress-nginx (release: ${RELEASE})..."
helm upgrade --install "${RELEASE}" "${CHART}" \
  --namespace "${NAMESPACE}" \
  --values "${VALUES_FILE}" \
  --wait --timeout 5m
log "ingress-nginx Helm chart applied."

# ── 4. Rollout ────────────────────────────────────────────────────────────────
log "Waiting for ingress-nginx pods..."
kubectl rollout status deployment/"${RELEASE}-ingress-nginx-controller" \
  -n "${NAMESPACE}" --timeout=3m
log "ingress-nginx ready."

# ── 5. Apply Ingress resource ─────────────────────────────────────────────────
log "Applying platform API Ingress..."
kubectl apply -f "$(dirname "$0")/ingress.yaml"
log "Ingress applied."

# ── 6. External IP ────────────────────────────────────────────────────────────
log "Checking for external IP (may take 30-60s for LoadBalancer)..."
for i in $(seq 1 12); do
  EXTERNAL_IP=$(kubectl get svc "${RELEASE}-ingress-nginx-controller" \
    -n "${NAMESPACE}" \
    -o jsonpath='{.status.loadBalancer.ingress[0].ip}' 2>/dev/null || echo "")
  if [ -n "${EXTERNAL_IP}" ]; then
    log "External IP assigned: ${EXTERNAL_IP}"
    break
  fi
  log "Waiting for external IP... (${i}/12)"
  sleep 5
done

log ""
log "=== Nginx + WAF install complete ==="
log "External IP: ${EXTERNAL_IP:-"not yet assigned — check: kubectl get svc -n ingress-nginx"}"
log ""
log "Next steps:"
log "  1. Update DNS: api.yourdomain.com → ${EXTERNAL_IP:-"<external-ip>"}"
log "  2. Apply TLS:  bash gateway/tls/selfsigned-dev.sh  (dev)"
log "               OR apply cert-manager ClusterIssuer:  kubectl apply -f gateway/tls/cluster-issuer.yaml"
log "  3. Verify WAF: bash gateway/tests/gateway_test.sh"
