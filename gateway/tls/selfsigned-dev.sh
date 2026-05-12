#!/bin/bash
# gateway/tls/selfsigned-dev.sh — Generate self-signed TLS cert for dev/staging
#
# Creates a self-signed cert and stores it as a K8s Secret.
# Use cert-manager ClusterIssuer for production.
#
# Usage:
#   chmod +x selfsigned-dev.sh
#   DOMAIN=api.yourdomain.com ./selfsigned-dev.sh

set -euo pipefail

DOMAIN="${DOMAIN:-api.yourdomain.com}"
APP_DOMAIN="${APP_DOMAIN:-app.yourdomain.com}"
CERT_NAMESPACE="${CERT_NAMESPACE:-kong}"

log() { echo "[$(date '+%H:%M:%S')] $*"; }

log "Generating self-signed TLS cert for ${DOMAIN} and ${APP_DOMAIN}..."

# Generate private key + cert
openssl req -x509 -nodes -days 365 -newkey rsa:4096 \
  -keyout /tmp/tls.key \
  -out /tmp/tls.crt \
  -subj "/CN=${DOMAIN}/O=FanOut-AI-Dev" \
  -addext "subjectAltName=DNS:${DOMAIN},DNS:${APP_DOMAIN}"

log "Certificate generated (valid 365 days)"

# Create K8s TLS secrets
kubectl create secret tls platform-api-tls \
  --key /tmp/tls.key --cert /tmp/tls.crt \
  -n "${CERT_NAMESPACE}" \
  --dry-run=client -o yaml | kubectl apply -f -

kubectl create secret tls platform-frontend-tls \
  --key /tmp/tls.key --cert /tmp/tls.crt \
  -n platform \
  --dry-run=client -o yaml | kubectl apply -f -

# Cleanup temp files
rm -f /tmp/tls.key /tmp/tls.crt

log "TLS secrets created:"
log "  platform-api-tls      in namespace: ${CERT_NAMESPACE}"
log "  platform-frontend-tls in namespace: platform"
log ""
log "Note: Self-signed cert — browsers will warn. Use cert-manager for production."
