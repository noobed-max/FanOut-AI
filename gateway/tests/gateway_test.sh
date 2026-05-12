#!/bin/bash
# gateway/tests/gateway_test.sh — Kong + Nginx integration tests
#
# Verifies gateway is correctly configured before deploying to production.
# Requires: kubectl configured + Kong/Nginx deployed.
#
# Usage:
#   bash gateway/tests/gateway_test.sh
#
# Set KONG_ADMIN_URL if using a different port-forward:
#   KONG_ADMIN_URL=http://localhost:8001 bash gateway_test.sh
#
# Set EXTERNAL_URL for WAF/rate-limit tests (requires LoadBalancer IP):
#   EXTERNAL_URL=https://api.yourdomain.com bash gateway_test.sh

set -euo pipefail

KONG_ADMIN_URL="${KONG_ADMIN_URL:-http://localhost:8001}"
EXTERNAL_URL="${EXTERNAL_URL:-}"   # set for WAF/rate-limit tests
KONG_PROXY_URL="${KONG_PROXY_URL:-http://localhost:8000}"

PASS=0
FAIL=0
TESTS=0

log()  { echo "[$(date '+%H:%M:%S')] $*"; }
pass() { ((PASS++)); ((TESTS++)); log "  ✅ PASS: $1"; }
fail() { ((FAIL++)); ((TESTS++)); log "  ❌ FAIL: $1  (${2:-})"; }

# ── Port-forward setup ────────────────────────────────────────────────────────
PF_ADMIN_PID=""
PF_PROXY_PID=""

setup_port_forwards() {
  if ! curl -sf "${KONG_ADMIN_URL}/status" >/dev/null 2>&1; then
    log "Starting port-forward for Kong admin (8001)..."
    kubectl port-forward -n kong svc/kong-kong-admin 8001:8001 >/dev/null 2>&1 &
    PF_ADMIN_PID=$!
    sleep 3
  fi
  if ! curl -sf "${KONG_PROXY_URL}" >/dev/null 2>&1; then
    log "Starting port-forward for Kong proxy (8000)..."
    kubectl port-forward -n kong svc/kong-kong-proxy 8000:8000 >/dev/null 2>&1 &
    PF_PROXY_PID=$!
    sleep 3
  fi
}

cleanup() {
  [ -n "${PF_ADMIN_PID}" ] && kill "${PF_ADMIN_PID}" 2>/dev/null || true
  [ -n "${PF_PROXY_PID}" ] && kill "${PF_PROXY_PID}" 2>/dev/null || true
}
trap cleanup EXIT

# ─────────────────────────────────────────────────────────────────────────────

log "=== Gateway Integration Tests ==="
setup_port_forwards

# ── TEST 1: Kong /status returns 200 ─────────────────────────────────────────
log "Test 1: Kong Admin API /status"
STATUS_CODE=$(curl -sf -o /dev/null -w "%{http_code}" "${KONG_ADMIN_URL}/status" 2>/dev/null || echo "0")
if [ "${STATUS_CODE}" = "200" ]; then
  pass "Kong /status returns 200"
else
  fail "Kong /status returns 200" "got HTTP ${STATUS_CODE}"
fi

# ── TEST 2: Kong routes count ≥ 5 ────────────────────────────────────────────
log "Test 2: Kong routes loaded (expect ≥ 5)"
ROUTE_COUNT=$(curl -sf "${KONG_ADMIN_URL}/routes" | python3 -c "import sys,json; print(json.load(sys.stdin)['total'])" 2>/dev/null || echo "0")
if [ "${ROUTE_COUNT}" -ge 5 ] 2>/dev/null; then
  pass "Kong routes loaded: ${ROUTE_COUNT} routes"
else
  fail "Kong routes loaded" "expected ≥5, got ${ROUTE_COUNT}"
fi

# ── TEST 3: Kong services count ≥ 5 ──────────────────────────────────────────
log "Test 3: Kong services loaded (expect ≥ 5)"
SERVICE_COUNT=$(curl -sf "${KONG_ADMIN_URL}/services" | python3 -c "import sys,json; print(json.load(sys.stdin)['total'])" 2>/dev/null || echo "0")
if [ "${SERVICE_COUNT}" -ge 5 ] 2>/dev/null; then
  pass "Kong services loaded: ${SERVICE_COUNT} services"
else
  fail "Kong services loaded" "expected ≥5, got ${SERVICE_COUNT}"
fi

# ── TEST 4: JWT plugin active on /posts ──────────────────────────────────────
log "Test 4: /posts without JWT → 401"
POSTS_CODE=$(curl -sf -o /dev/null -w "%{http_code}" \
  "${KONG_PROXY_URL}/posts" 2>/dev/null || echo "0")
if [ "${POSTS_CODE}" = "401" ]; then
  pass "/posts without JWT returns 401"
else
  fail "/posts without JWT" "expected 401, got ${POSTS_CODE}"
fi

# ── TEST 5: JWT plugin active on /feed ───────────────────────────────────────
log "Test 5: /feed without JWT → 401"
FEED_CODE=$(curl -sf -o /dev/null -w "%{http_code}" \
  "${KONG_PROXY_URL}/feed" 2>/dev/null || echo "0")
if [ "${FEED_CODE}" = "401" ]; then
  pass "/feed without JWT returns 401"
else
  fail "/feed without JWT" "expected 401, got ${FEED_CODE}"
fi

# ── TEST 6: JWT plugin active on /search ─────────────────────────────────────
log "Test 6: /search without JWT → 401"
SEARCH_CODE=$(curl -sf -o /dev/null -w "%{http_code}" \
  "${KONG_PROXY_URL}/search?q=test" 2>/dev/null || echo "0")
if [ "${SEARCH_CODE}" = "401" ]; then
  pass "/search without JWT returns 401"
else
  fail "/search without JWT" "expected 401, got ${SEARCH_CODE}"
fi

# ── TEST 7: JWT plugin active on /posts/ai ───────────────────────────────────
log "Test 7: /posts/ai/generate without JWT → 401"
AI_CODE=$(curl -sf -o /dev/null -w "%{http_code}" -X POST \
  -H "Content-Type: application/json" \
  -d '{"input":"test"}' \
  "${KONG_PROXY_URL}/posts/ai/generate" 2>/dev/null || echo "0")
if [ "${AI_CODE}" = "401" ]; then
  pass "/posts/ai/generate without JWT returns 401"
else
  fail "/posts/ai/generate without JWT" "expected 401, got ${AI_CODE}"
fi

# ── TEST 8: /auth passes through (no JWT) ────────────────────────────────────
log "Test 8: /auth endpoint is NOT blocked by JWT (passes to auth-service)"
# Should get 404 or 4xx from auth-service (not Kong 401 unauthorized)
# We check it's NOT 401 (which would mean Kong is incorrectly blocking auth)
AUTH_CODE=$(curl -sf -o /dev/null -w "%{http_code}" -X POST \
  -H "Content-Type: application/json" \
  -d '{"email":"x@x.com","password":"wrong"}' \
  "${KONG_PROXY_URL}/auth/login" 2>/dev/null || echo "000")
if [ "${AUTH_CODE}" != "401" ] && [ "${AUTH_CODE}" != "000" ]; then
  pass "/auth/login passes through Kong (got ${AUTH_CODE} from upstream, not Kong 401)"
else
  fail "/auth passes through Kong" "got ${AUTH_CODE} — Kong may be blocking auth wrongly"
fi

# ── TEST 9: CORS headers present ─────────────────────────────────────────────
log "Test 9: CORS headers present on OPTIONS request"
CORS_HEADER=$(curl -sf -o /dev/null -D - -X OPTIONS \
  -H "Origin: http://example.com" \
  -H "Access-Control-Request-Method: GET" \
  "${KONG_PROXY_URL}/feed" 2>/dev/null | grep -i "access-control-allow-origin" || echo "")
if [ -n "${CORS_HEADER}" ]; then
  pass "CORS Access-Control-Allow-Origin header present"
else
  fail "CORS header missing" "OPTIONS /feed — no Access-Control-Allow-Origin"
fi

# ── TEST 10: Kong DB-less mode confirmed ──────────────────────────────────────
log "Test 10: Kong running in DB-less mode"
DB_MODE=$(curl -sf "${KONG_ADMIN_URL}/status" | \
  python3 -c "import sys,json; d=json.load(sys.stdin); print(d.get('configuration',{}).get('database','unknown'))" 2>/dev/null || echo "unknown")
if [ "${DB_MODE}" = "off" ]; then
  pass "Kong running in DB-less mode (database=off)"
else
  fail "Kong DB-less mode" "expected 'off', got '${DB_MODE}'"
fi

# ── WAF tests (optional — need EXTERNAL_URL set) ──────────────────────────────
if [ -n "${EXTERNAL_URL}" ]; then
  log ""
  log "=== WAF Tests (EXTERNAL_URL=${EXTERNAL_URL}) ==="

  # TEST 11: SQLi blocked by ModSecurity
  log "Test 11: SQLi payload → 403"
  SQLI_CODE=$(curl -sk -o /dev/null -w "%{http_code}" \
    "${EXTERNAL_URL}/posts?id=1%27%20OR%20%271%27%3D%271" \
    -H "Host: api.yourdomain.com" 2>/dev/null || echo "0")
  if [ "${SQLI_CODE}" = "403" ]; then
    pass "SQLi payload blocked by ModSecurity (403)"
  else
    fail "SQLi payload should be blocked" "expected 403, got ${SQLI_CODE}"
  fi

  # TEST 12: XSS blocked by ModSecurity
  log "Test 12: XSS payload → 403"
  XSS_CODE=$(curl -sk -o /dev/null -w "%{http_code}" \
    "${EXTERNAL_URL}/posts?q=<script>alert(1)</script>" \
    -H "Host: api.yourdomain.com" 2>/dev/null || echo "0")
  if [ "${XSS_CODE}" = "403" ]; then
    pass "XSS payload blocked by ModSecurity (403)"
  else
    fail "XSS payload should be blocked" "expected 403, got ${XSS_CODE}"
  fi

  # TEST 13: Auth rate limit (>5 req/min → 429)
  log "Test 13: Auth rate limit (25 rapid requests → 429)"
  RATE_HIT="false"
  for i in $(seq 1 25); do
    CODE=$(curl -sk -o /dev/null -w "%{http_code}" -X POST \
      -H "Content-Type: application/json" \
      -d '{"email":"x@x.com","password":"y"}' \
      "${EXTERNAL_URL}/auth/login" 2>/dev/null || echo "0")
    if [ "${CODE}" = "429" ]; then
      RATE_HIT="true"
      break
    fi
  done
  if [ "${RATE_HIT}" = "true" ]; then
    pass "Auth rate limit triggers 429 after threshold"
  else
    fail "Auth rate limit" "25 requests did not trigger 429"
  fi
fi

# ── Summary ───────────────────────────────────────────────────────────────────
log ""
log "=== Test Results ==="
log "Passed: ${PASS}/${TESTS}"
log "Failed: ${FAIL}/${TESTS}"
log ""
if [ "${FAIL}" -eq 0 ]; then
  log "✅ All gateway tests passed!"
  exit 0
else
  log "❌ ${FAIL} test(s) failed — review output above"
  exit 1
fi
