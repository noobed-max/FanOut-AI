# 08 — API Gateway + WAF Build Guide

> **Traffic flow**: Client → Nginx+ModSecurity (WAF/TLS) → Kong (JWT/Rate limit/Route) → Microservices

```
Internet
  │ HTTPS
  ▼
Nginx + ModSecurity WAF    (TLS termination, OWASP CRS, rate zones)
  │ HTTP
  ▼
Kong Gateway               (JWT RS256 verify, per-user rate limit, routing)
  │
  ├─ /auth/*    → auth-service:80
  ├─ /posts/*   → post-service:80
  ├─ /feed/*    → feed-service:80
  ├─ /search/*  → search-service:80
  └─ /ai/*      → hermes-agent:8642
```

---

## 1. Kong API Gateway (DB-less mode)

### 1.1 Helm Install

```bash
helm repo add kong https://charts.konghq.com
helm repo update

helm install kong kong/kong \
  --namespace kong \
  --create-namespace \
  --set ingressController.installCRDs=false \
  --set deployment.kong.enabled=true \
  --set env.database=off \                  # DB-less mode
  --set env.declarative_config=/kong/declarative/kong.yaml \
  --set env.proxy_listen="0.0.0.0:8000" \
  --set env.admin_listen="0.0.0.0:8001" \
  --set env.plugins="bundled" \
  --set env.nginx_proxy_real_ip_header="X-Forwarded-For" \
  --set secretVolumes[0]=kong-declarative-config \
  --set podAnnotations."sidecar\.istio\.io/inject"=true
```

### 1.2 Declarative Config (`kong.yaml`)

Mount as a Secret: `kubectl create secret generic kong-declarative-config --from-file=kong.yaml -n kong`

```yaml
# kong.yaml — full declarative config
_format_version: "3.0"
_transform: true

services:
# ── Auth Service ──────────────────────────────────────────────────────────────
- name: auth-service
  url: http://auth-service.platform.svc.cluster.local:80
  routes:
  - name: auth-routes
    paths: ["/auth"]
    strip_path: false
    methods: [GET, POST, OPTIONS]
  plugins:
  - name: rate-limiting
    config:
      minute: 20
      policy: redis
      redis_host: valkey.valkey.svc.cluster.local
      redis_port: 6379
      redis_password: Valkey@2025!

# ── Post Service ──────────────────────────────────────────────────────────────
- name: post-service
  url: http://post-service.platform.svc.cluster.local:80
  routes:
  - name: post-routes
    paths: ["/posts"]
    strip_path: false
    methods: [GET, POST, PATCH, DELETE, PUT, OPTIONS]
  plugins:
  - name: jwt
    config:
      secret_is_base64: false
      key_claim_name: kid
      claims_to_verify: [exp]
  - name: request-transformer
    config:
      add:
        headers: ["X-User-ID:$(jwt.claims.sub)"]  # forward user ID downstream

# ── Feed Service ──────────────────────────────────────────────────────────────
- name: feed-service
  url: http://feed-service.platform.svc.cluster.local:80
  routes:
  - name: feed-routes
    paths: ["/feed"]
    strip_path: false
    methods: [GET, OPTIONS]
  plugins:
  - name: jwt
    config:
      claims_to_verify: [exp]
  - name: rate-limiting
    config:
      minute: 60
      policy: redis
      redis_host: valkey.valkey.svc.cluster.local
      redis_port: 6379
      redis_password: Valkey@2025!
      limit_by: consumer
  - name: prometheus  # increments feed_requests_pending
    config:
      status_code_metrics: true
      latency_metrics: true

# ── Search Service ────────────────────────────────────────────────────────────
- name: search-service
  url: http://search-service.platform.svc.cluster.local:80
  routes:
  - name: search-routes
    paths: ["/search"]
    strip_path: false
    methods: [GET, OPTIONS]
  plugins:
  - name: jwt
    config:
      claims_to_verify: [exp]
  - name: rate-limiting
    config:
      minute: 100
      policy: redis
      redis_host: valkey.valkey.svc.cluster.local
      redis_port: 6379
      redis_password: Valkey@2025!

# ── AI / Hermes ───────────────────────────────────────────────────────────────
- name: hermes-agent
  url: http://hermes-agent.platform.svc.cluster.local:8642
  routes:
  - name: ai-routes
    paths: ["/ai"]
    strip_path: false
    methods: [POST, OPTIONS]
  plugins:
  - name: jwt
    config:
      claims_to_verify: [exp]
  - name: rate-limiting
    config:
      hour: 100          # 100 AI generations per user per hour
      policy: redis
      redis_host: valkey.valkey.svc.cluster.local
      redis_port: 6379
      redis_password: Valkey@2025!
      limit_by: consumer
  - name: request-transformer
    config:
      add:
        headers: ["X-User-ID:$(jwt.claims.sub)"]

# ── Global JWT consumer (RS256) ───────────────────────────────────────────────
consumers:
- username: platform-jwt-consumer
  jwt_secrets:
  - algorithm: RS256
    # Public key fetched from OpenBao at Kong startup via init container
    # Stored in this secret as rsa_public_key
    rsa_public_key: |
      -----BEGIN PUBLIC KEY-----
      # Populated by init container — see §1.3
      -----END PUBLIC KEY-----

plugins:
# Global: add CORS headers
- name: cors
  config:
    origins: ["*"]
    methods: [GET, POST, PATCH, DELETE, PUT, OPTIONS]
    headers: [Authorization, Content-Type, X-User-ID]
    exposed_headers: [X-Auth-Token]
    credentials: true
    max_age: 3600
```

### 1.3 Init Container — Fetch RS256 Public Key from OpenBao

Kong needs the RSA public key to verify JWTs. An init container fetches it at pod startup and writes it into the declarative config:

```yaml
# Add to Kong Helm values — custom init container
initContainers:
- name: fetch-jwt-pubkey
  image: curlimages/curl:latest
  command:
  - /bin/sh
  - -c
  - |
    # Authenticate with OpenBao using K8s service account
    TOKEN=$(cat /var/run/secrets/kubernetes.io/serviceaccount/token)
    VAULT_TOKEN=$(curl -s -X POST \
      http://openbao.openbao.svc.cluster.local:8200/v1/auth/kubernetes/login \
      -d "{\"role\":\"kong-gateway\",\"jwt\":\"$TOKEN\"}" \
      | grep -o '"client_token":"[^"]*"' | cut -d'"' -f4)

    # Fetch public key
    PUB_KEY=$(curl -s -H "X-Vault-Token: $VAULT_TOKEN" \
      http://openbao.openbao.svc.cluster.local:8200/v1/secret/data/jwt/rsa-public-key \
      | python3 -c "import sys,json; print(json.load(sys.stdin)['data']['data']['key'])")

    # Write into config (sed replace placeholder)
    sed -i "s|# Populated by init container.*|$PUB_KEY|" /kong/declarative/kong.yaml
    echo "Public key injected into Kong config"
  volumeMounts:
  - name: kong-declarative-config
    mountPath: /kong/declarative
```

**OpenBao setup (one-time)**:
```bash
bao kv put secret/jwt/rsa-public-key key=@/tmp/rsa_public.pem

bao policy write kong-gateway-policy - <<EOF
path "secret/data/jwt/rsa-public-key" { capabilities = ["read"] }
EOF

bao write auth/kubernetes/role/kong-gateway \
  bound_service_account_names=kong \
  bound_service_account_namespaces=kong \
  policies=kong-gateway-policy \
  ttl=1h
```

---

## 2. Nginx + ModSecurity WAF

### 2.1 Helm Install (nginx-ingress with ModSecurity)

```bash
helm repo add ingress-nginx https://kubernetes.github.io/ingress-nginx
helm repo update

helm install nginx-ingress ingress-nginx/ingress-nginx \
  --namespace ingress-nginx \
  --create-namespace \
  --set controller.podAnnotations."sidecar\.istio\.io/inject"=true \
  --set controller.config.enable-modsecurity=true \
  --set controller.config.enable-owasp-modsecurity-crs=true \
  --set controller.config.modsecurity-snippet="
    SecRuleEngine On
    SecRequestBodyAccess On
    SecAuditEngine RelevantOnly
    SecAuditLog /var/log/modsec_audit.log
    Include /etc/nginx/owasp-modsecurity-crs/nginx-modsecurity.conf
  " \
  --set controller.config.use-forwarded-headers=true \
  --set controller.config.ssl-protocols="TLSv1.3" \
  --set controller.config.ssl-ciphers="TLS_AES_256_GCM_SHA384:TLS_CHACHA20_POLY1305_SHA256" \
  --set controller.config.hsts=true \
  --set controller.config.hsts-max-age=31536000 \
  --set controller.config.hsts-include-subdomains=true \
  --set controller.service.type=LoadBalancer
```

### 2.2 Nginx Rate Limiting + ModSecurity ConfigMap

```yaml
# nginx-config.yaml — supplements Helm values
apiVersion: v1
kind: ConfigMap
metadata:
  name: nginx-ingress-ingress-nginx-controller
  namespace: ingress-nginx
data:
  # Rate limiting zones
  http-snippet: |
    limit_req_zone $binary_remote_addr zone=auth_zone:10m    rate=5r/m;
    limit_req_zone $binary_remote_addr zone=ai_gen_zone:10m  rate=100r/h;
    limit_req_zone $binary_remote_addr zone=feed_zone:10m    rate=60r/m;
    limit_req_zone $binary_remote_addr zone=global_zone:10m  rate=200r/m;

  # Apply zones per path via server-snippet in Ingress annotations
  # (see §2.3 Ingress resource)

  # ModSecurity OWASP CRS tuning
  modsecurity-snippet: |
    SecRuleEngine On
    SecRequestBodyAccess On
    SecRequestBodyLimit 20971520
    SecRequestBodyNoFilesLimit 1048576

    # OWASP CRS — exclude false positives for Tiptap JSON bodies
    SecRuleUpdateTargetById 949110 "!REQUEST_BODY"
    SecRuleUpdateTargetById 200002 "!REQUEST_BODY"

    # Paranoia level 1 (balanced — increase to 2 in production)
    SecAction "id:900000,phase:1,nolog,pass,t:none,setvar:tx.paranoia_level=1"

    # Block threshold
    SecAction "id:900110,phase:1,nolog,pass,t:none,setvar:tx.inbound_anomaly_score_threshold=5"

  ssl-protocols: "TLSv1.3"
  hsts: "true"
  hsts-max-age: "31536000"
  hsts-include-subdomains: "true"
```

### 2.3 Kubernetes Ingress Resource (Nginx → Kong)

```yaml
# ingress.yaml — routes all traffic from Nginx to Kong proxy service
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: platform-ingress
  namespace: kong
  annotations:
    kubernetes.io/ingress.class: nginx
    nginx.ingress.kubernetes.io/ssl-redirect: "true"
    nginx.ingress.kubernetes.io/use-regex: "true"

    # ModSecurity ON for all routes
    nginx.ingress.kubernetes.io/enable-modsecurity: "true"
    nginx.ingress.kubernetes.io/enable-owasp-core-rules: "true"

    # Rate limiting per path
    nginx.ingress.kubernetes.io/server-snippet: |
      location ~* ^/auth {
        limit_req zone=auth_zone burst=5 nodelay;
        limit_req_status 429;
        proxy_pass http://kong-kong-proxy.kong.svc.cluster.local:8000;
      }
      location ~* ^/ai {
        limit_req zone=ai_gen_zone burst=10 nodelay;
        limit_req_status 429;
        proxy_pass http://kong-kong-proxy.kong.svc.cluster.local:8000;
      }
      location ~* ^/feed {
        limit_req zone=feed_zone burst=20 nodelay;
        limit_req_status 429;
        proxy_pass http://kong-kong-proxy.kong.svc.cluster.local:8000;
      }
      location / {
        limit_req zone=global_zone burst=50 nodelay;
        limit_req_status 429;
        proxy_pass http://kong-kong-proxy.kong.svc.cluster.local:8000;
      }

    # TLS
    cert-manager.io/cluster-issuer: letsencrypt-prod
spec:
  tls:
  - hosts:
    - api.yourdomain.com
    secretName: platform-tls
  rules:
  - host: api.yourdomain.com
    http:
      paths:
      - path: /
        pathType: Prefix
        backend:
          service:
            name: kong-kong-proxy
            port:
              number: 8000
```

### 2.4 TLS Certificate (cert-manager or manual)

**Option A — cert-manager** (recommended):
```bash
helm install cert-manager jetstack/cert-manager \
  --namespace cert-manager --create-namespace \
  --set installCRDs=true

kubectl apply -f - <<EOF
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata:
  name: letsencrypt-prod
spec:
  acme:
    server: https://acme-v02.api.letsencrypt.org/directory
    email: admin@yourdomain.com
    privateKeySecretRef:
      name: letsencrypt-prod
    solvers:
    - http01:
        ingress:
          class: nginx
EOF
```

**Option B — self-signed** (dev/staging):
```bash
openssl req -x509 -nodes -days 365 -newkey rsa:2048 \
  -keyout /tmp/tls.key -out /tmp/tls.crt \
  -subj "/CN=api.yourdomain.com"

kubectl create secret tls platform-tls \
  --key /tmp/tls.key --cert /tmp/tls.crt \
  -n kong
```

---

## 3. Route Table Summary

| Path | Kong Service | Auth | Rate limit |
|---|---|---|---|
| `/auth/*` | `auth-service:80` | ❌ No JWT | 20 req/min (Nginx: 5r/m on `/auth/login`) |
| `/posts/*` | `post-service:80` | ✅ RS256 JWT | global 200r/m |
| `/feed/*` | `feed-service:80` | ✅ RS256 JWT | 60 req/min per user |
| `/search/*` | `search-service:80` | ✅ RS256 JWT | 100 req/min per user |
| `/ai/*` | `hermes-agent:8642` | ✅ RS256 JWT | 100 req/hour per user |

`X-User-ID` header injected by Kong `request-transformer` plugin from JWT `sub` claim. Downstream services trust this header — no JWT re-verification needed.

---

## 4. Verify Stack

```bash
# 1. Kong admin — check routes loaded
kubectl port-forward -n kong svc/kong-kong-admin 8001:8001
curl http://localhost:8001/routes | python3 -m json.tool

# 2. Kong services
curl http://localhost:8001/services | python3 -m json.tool

# 3. ModSecurity — trigger a test block (should return 403)
curl -k "https://YOUR_EXTERNAL_IP/posts?id=1%27%20OR%20%271%27=%271" \
  -H "Host: api.yourdomain.com"
# Expected: 403 Forbidden (SQLi blocked by OWASP CRS)

# 4. Rate limit — should get 429 after threshold
for i in $(seq 1 25); do
  curl -s -o /dev/null -w "%{http_code}\n" \
    https://api.yourdomain.com/auth/login \
    -X POST -d '{"email":"x","password":"y"}'
done
```

---

## Quick Reference

| Component | Namespace | Service | Port |
|---|---|---|---|
| Nginx Ingress | `ingress-nginx` | `nginx-ingress-ingress-nginx-controller` | 80/443 |
| Kong Proxy | `kong` | `kong-kong-proxy` | 8000 |
| Kong Admin | `kong` | `kong-kong-admin` | 8001 (internal) |

**OWASP CRS protects against**: SQLi, XSS, RFI, path traversal, credential stuffing, bot detection  
**TLS**: 1.3 only, TLS 1.2 disabled, HSTS 1-year max-age  
**JWT flow**: Nginx (pass-through) → Kong (verify RS256 public key from OpenBao) → add `X-User-ID` header → microservice
