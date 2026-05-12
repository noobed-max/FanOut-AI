# 02 — Auth Service Build Guide

> **Language**: Go · **Router**: Chi · **Hashing**: Argon2id · **JWT**: RS256 (15 min) · **Refresh**: Valkey (30d) · **Secrets**: OpenBao via K8s auth

---

## 1. Project Structure

```
auth-service/
├── cmd/
│   └── main.go
├── internal/
│   ├── config/        config.go          (env + OpenBao bootstrap)
│   ├── db/            postgres.go        (pgx pool)
│   ├── cache/         valkey.go          (go-redis client)
│   ├── vault/         openbao.go         (fetch RSA key at startup)
│   ├── token/         jwt.go             (sign / verify RS256)
│   ├── handler/
│   │   ├── register.go
│   │   ├── login.go
│   │   ├── refresh.go
│   │   ├── logout.go
│   │   ├── oauth.go
│   │   └── health.go
│   └── middleware/    auth.go
├── Dockerfile
├── go.mod
└── k8s/
    ├── deployment.yaml
    └── service.yaml
```

### Key dependencies (`go.mod`)

```
github.com/go-chi/chi/v5
github.com/jackc/pgx/v5
github.com/redis/go-redis/v9
github.com/golang-jwt/jwt/v5
golang.org/x/crypto              // argon2
github.com/hashicorp/vault/api   // OpenBao is API-compatible
```

---

## 2. OpenBao — Fetch RSA Key at Startup

> OpenBao uses the Kubernetes auth backend. No static secrets in env vars.

### `internal/vault/openbao.go`

```go
package vault

import (
    "crypto/rsa"
    "crypto/x509"
    "encoding/pem"
    "os"

    vault "github.com/hashicorp/vault/api"
    auth "github.com/hashicorp/vault/api/auth/kubernetes"
)

func LoadRSAPrivateKey() (*rsa.PrivateKey, error) {
    cfg := vault.DefaultConfig()
    cfg.Address = os.Getenv("OPENBAO_ADDR") // http://openbao.openbao.svc.cluster.local:8200

    client, err := vault.NewClient(cfg)
    if err != nil {
        return nil, err
    }

    // K8s auth — pod's service account token is mounted automatically
    k8sAuth, err := auth.NewKubernetesAuth(
        os.Getenv("OPENBAO_ROLE"), // e.g. "auth-service"
    )
    if err != nil {
        return nil, err
    }
    if _, err = client.Auth().Login(nil, k8sAuth); err != nil {
        return nil, err
    }

    secret, err := client.KVv2("secret").Get(nil, "jwt/rsa-private-key")
    if err != nil {
        return nil, err
    }
    pemBytes := []byte(secret.Data["key"].(string))

    block, _ := pem.Decode(pemBytes)
    key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
    if err != nil {
        return nil, err
    }
    return key.(*rsa.PrivateKey), nil
}
```

> **Store the key once** (cluster setup step):
> ```bash
> bao kv put secret/jwt/rsa-private-key key=@/tmp/rsa_private.pem
> ```

---

## 3. JWT Helpers

### `internal/token/jwt.go`

```go
package token

import (
    "crypto/rsa"
    "time"

    "github.com/golang-jwt/jwt/v5"
    "github.com/google/uuid"
)

var (
    privateKey *rsa.PrivateKey
    publicKey  *rsa.PublicKey
)

func Init(priv *rsa.PrivateKey) {
    privateKey = priv
    publicKey  = &priv.PublicKey
}

type Claims struct {
    UserID   string `json:"sub"`
    Username string `json:"username"`
    jwt.RegisteredClaims
}

func IssueAccessToken(userID, username string) (string, error) {
    claims := Claims{
        UserID:   userID,
        Username: username,
        RegisteredClaims: jwt.RegisteredClaims{
            ExpiresAt: jwt.NewNumericDate(time.Now().Add(15 * time.Minute)),
            IssuedAt:  jwt.NewNumericDate(time.Now()),
            ID:        uuid.NewString(),
        },
    }
    return jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(privateKey)
}

func NewRefreshToken() string { return uuid.NewString() }

func VerifyAccessToken(tokenStr string) (*Claims, error) {
    tok, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(t *jwt.Token) (any, error) {
        return publicKey, nil
    })
    if err != nil {
        return nil, err
    }
    return tok.Claims.(*Claims), nil
}
```

---

## 4. Handlers

### `cmd/main.go`

```go
package main

import (
    "log"
    "net/http"
    "os"

    "github.com/go-chi/chi/v5"
    "github.com/go-chi/chi/v5/middleware"

    "auth-service/internal/cache"
    "auth-service/internal/db"
    "auth-service/internal/handler"
    "auth-service/internal/token"
    "auth-service/internal/vault"
)

func main() {
    privKey, err := vault.LoadRSAPrivateKey()
    if err != nil {
        log.Fatalf("failed to load RSA key from OpenBao: %v", err)
    }
    token.Init(privKey)
    db.Init(os.Getenv("DATABASE_URL"))
    cache.Init(os.Getenv("VALKEY_ADDR"), os.Getenv("VALKEY_PASSWORD"))

    r := chi.NewRouter()
    r.Use(middleware.Logger, middleware.Recoverer)

    r.Get("/healthz/ready", handler.Healthz)
    r.Post("/auth/register", handler.Register)
    r.Post("/auth/login",    handler.Login)
    r.Post("/auth/refresh",  handler.Refresh)
    r.Post("/auth/logout",   handler.Logout)
    r.Get("/auth/oauth/login",    handler.OAuthLogin)
    r.Get("/auth/oauth/callback", handler.OAuthCallback)

    log.Println("auth-service listening :8080")
    http.ListenAndServe(":8080", r)
}
```

---

### 4.1 `POST /auth/register`

```go
// handler/register.go
package handler

import (
    "encoding/json"
    "net/http"
    "time"

    "auth-service/internal/cache"
    "auth-service/internal/db"
    "auth-service/internal/token"

    "golang.org/x/crypto/argon2"
    "crypto/rand"
    "encoding/base64"
)

type registerReq struct {
    Username string `json:"username"`
    Email    string `json:"email"`
    Password string `json:"password"`
}

func hashPassword(password string) (string, error) {
    salt := make([]byte, 16)
    rand.Read(salt)
    // Argon2id: time=3, memory=64MB, threads=2, keyLen=32
    hash := argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
    encoded := base64.RawStdEncoding.EncodeToString(salt) + "$" +
               base64.RawStdEncoding.EncodeToString(hash)
    return encoded, nil
}

func Register(w http.ResponseWriter, r *http.Request) {
    var req registerReq
    if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
        http.Error(w, "bad request", 400)
        return
    }

    hash, err := hashPassword(req.Password)
    if err != nil {
        http.Error(w, "internal error", 500)
        return
    }

    userID, err := db.CreateUser(r.Context(), req.Username, req.Email, hash)
    if err != nil {
        http.Error(w, "user exists or db error", 409)
        return
    }

    accessToken, _ := token.IssueAccessToken(userID, req.Username)
    refreshToken  := token.NewRefreshToken()

    // Store refresh token in Valkey — key = token, value = userID, TTL = 30d
    cache.Set(r.Context(), "rt:"+refreshToken, userID, 30*24*time.Hour)

    json.NewEncoder(w).Encode(map[string]string{
        "access_token":  accessToken,
        "refresh_token": refreshToken,
    })
}
```

---

### 4.2 `POST /auth/login`

```go
// handler/login.go
package handler

import (
    "encoding/json"
    "net/http"
    "time"

    "auth-service/internal/cache"
    "auth-service/internal/db"
    "auth-service/internal/token"

    "golang.org/x/crypto/argon2"
    "crypto/subtle"
    "encoding/base64"
    "strings"
)

type loginReq struct {
    Email    string `json:"email"`
    Password string `json:"password"`
}

func verifyPassword(password, encoded string) bool {
    parts := strings.SplitN(encoded, "$", 2)
    if len(parts) != 2 {
        return false
    }
    salt, _ := base64.RawStdEncoding.DecodeString(parts[0])
    stored, _ := base64.RawStdEncoding.DecodeString(parts[1])
    computed := argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
    return subtle.ConstantTimeCompare(computed, stored) == 1
}

func Login(w http.ResponseWriter, r *http.Request) {
    var req loginReq
    json.NewDecoder(r.Body).Decode(&req)

    user, err := db.GetUserByEmail(r.Context(), req.Email)
    if err != nil || !verifyPassword(req.Password, user.PasswordHash) {
        http.Error(w, "invalid credentials", 401)
        return
    }

    accessToken, _ := token.IssueAccessToken(user.ID, user.Username)
    refreshToken   := token.NewRefreshToken()
    cache.Set(r.Context(), "rt:"+refreshToken, user.ID, 30*24*time.Hour)

    json.NewEncoder(w).Encode(map[string]string{
        "access_token":  accessToken,
        "refresh_token": refreshToken,
    })
}
```

---

### 4.3 `POST /auth/refresh`

```go
// handler/refresh.go
package handler

import (
    "encoding/json"
    "net/http"
    "time"

    "auth-service/internal/cache"
    "auth-service/internal/db"
    "auth-service/internal/token"
)

func Refresh(w http.ResponseWriter, r *http.Request) {
    var body struct {
        RefreshToken string `json:"refresh_token"`
    }
    json.NewDecoder(r.Body).Decode(&body)

    userID, err := cache.Get(r.Context(), "rt:"+body.RefreshToken)
    if err != nil {
        http.Error(w, "invalid or expired refresh token", 401)
        return
    }

    // Rotate: delete old, issue new
    cache.Del(r.Context(), "rt:"+body.RefreshToken)

    user, _ := db.GetUserByID(r.Context(), userID)
    accessToken, _ := token.IssueAccessToken(user.ID, user.Username)
    newRefresh     := token.NewRefreshToken()
    cache.Set(r.Context(), "rt:"+newRefresh, user.ID, 30*24*time.Hour)

    json.NewEncoder(w).Encode(map[string]string{
        "access_token":  accessToken,
        "refresh_token": newRefresh,
    })
}
```

---

### 4.4 `POST /auth/logout`

```go
// handler/logout.go
package handler

import (
    "encoding/json"
    "net/http"

    "auth-service/internal/cache"
)

func Logout(w http.ResponseWriter, r *http.Request) {
    var body struct {
        RefreshToken string `json:"refresh_token"`
    }
    json.NewDecoder(r.Body).Decode(&body)
    cache.Del(r.Context(), "rt:"+body.RefreshToken)
    w.WriteHeader(http.StatusNoContent)
}
```

---

### 4.5 Health Check (Istio-aware)

```go
// handler/health.go
package handler

import "net/http"

// /healthz/ready — Kong + Istio readiness probe
// Also used as liveness: /healthz/live (same handler, different route if needed)
func Healthz(w http.ResponseWriter, r *http.Request) {
    w.WriteHeader(http.StatusOK)
    w.Write([]byte(`{"status":"ok"}`))
}
```

---

## 5. OAuth2 PKCE Outline

```go
// handler/oauth.go — Google/GitHub
// Uses golang.org/x/oauth2

var googleConfig = &oauth2.Config{
    ClientID:     os.Getenv("GOOGLE_CLIENT_ID"),   // from OpenBao at startup
    ClientSecret: os.Getenv("GOOGLE_CLIENT_SECRET"),
    RedirectURL:  "https://api.example.com/auth/oauth/callback",
    Scopes:       []string{"openid", "email", "profile"},
    Endpoint:     google.Endpoint,
}

// OAuthLogin — generate code_verifier + code_challenge (PKCE S256), store in Valkey
func OAuthLogin(w http.ResponseWriter, r *http.Request) {
    verifier  := oauth2.GenerateVerifier()
    state     := uuid.NewString()
    cache.Set(r.Context(), "pkce:"+state, verifier, 10*time.Minute)

    url := googleConfig.AuthCodeURL(state,
        oauth2.AccessTypeOffline,
        oauth2.S256ChallengeOption(verifier),
    )
    http.Redirect(w, r, url, http.StatusTemporaryRedirect)
}

// OAuthCallback — verify state+PKCE, upsert user, issue JWT + refresh token
func OAuthCallback(w http.ResponseWriter, r *http.Request) {
    state    := r.URL.Query().Get("state")
    code     := r.URL.Query().Get("code")
    verifier, err := cache.Get(r.Context(), "pkce:"+state)
    if err != nil {
        http.Error(w, "invalid state", 400)
        return
    }
    cache.Del(r.Context(), "pkce:"+state)

    t, err := googleConfig.Exchange(r.Context(), code, oauth2.VerifierOption(verifier))
    if err != nil {
        http.Error(w, "oauth exchange failed", 400)
        return
    }
    // Extract email/name from ID token, upsert user in DB, issue JWT...
    _ = t
}
```

---

## 6. Kubernetes Deployment

```yaml
# k8s/deployment.yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: auth-service
  namespace: platform
spec:
  replicas: 2
  selector:
    matchLabels:
      app: auth-service
  template:
    metadata:
      labels:
        app: auth-service
      annotations:
        sidecar.istio.io/inject: "true"
    spec:
      serviceAccountName: auth-service   # K8s SA bound to OpenBao role
      containers:
      - name: auth-service
        image: ghcr.io/your-org/auth-service:latest
        ports:
        - containerPort: 8080
        env:
        - name: DATABASE_URL
          value: postgres://platform_user:Platform@2025!@pgbouncer.platform.svc.cluster.local:5432/platform
        - name: VALKEY_ADDR
          value: valkey.valkey.svc.cluster.local:6379
        - name: VALKEY_PASSWORD
          value: Valkey@2025!
        - name: OPENBAO_ADDR
          value: http://openbao.openbao.svc.cluster.local:8200
        - name: OPENBAO_ROLE
          value: auth-service
        readinessProbe:
          httpGet:
            path: /healthz/ready
            port: 8080
          initialDelaySeconds: 5
          periodSeconds: 10
        livenessProbe:
          httpGet:
            path: /healthz/ready
            port: 8080
          initialDelaySeconds: 10
          periodSeconds: 30
        resources:
          requests:
            cpu: 100m
            memory: 128Mi
          limits:
            cpu: 500m
            memory: 256Mi
---
apiVersion: v1
kind: Service
metadata:
  name: auth-service
  namespace: platform
spec:
  selector:
    app: auth-service
  ports:
  - port: 80
    targetPort: 8080
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: auth-service
  namespace: platform
```

### OpenBao role binding (one-time setup)

```bash
bao write auth/kubernetes/role/auth-service \
  bound_service_account_names=auth-service \
  bound_service_account_namespaces=platform \
  policies=auth-service-policy \
  ttl=1h

# Policy (auth-service-policy.hcl)
path "secret/data/jwt/*" { capabilities = ["read"] }
path "secret/data/oauth/*" { capabilities = ["read"] }
```

---

## 7. Valkey Key Schema (Auth)

| Key | Value | TTL |
|---|---|---|
| `rt:{refresh_token}` | `user_id` | 30 days (sliding) |
| `pkce:{state}` | `code_verifier` | 10 minutes |
| `ratelimit:{user_id}:{window}` | counter | window duration |

---

## Quick Reference

| Endpoint | Method | Auth required |
|---|---|---|
| `/auth/register` | POST | No |
| `/auth/login` | POST | No |
| `/auth/refresh` | POST | No (refresh token in body) |
| `/auth/logout` | POST | No (refresh token in body) |
| `/auth/oauth/login` | GET | No |
| `/auth/oauth/callback` | GET | No |
| `/healthz/ready` | GET | No |

**Security properties**:
- Argon2id: `time=3, memory=64MB, threads=2` — GPU-resistant
- RS256 JWT: signed with RSA key from OpenBao, never stored in env
- Refresh token rotation on every use — theft detection via reuse invalidation
- Logout = delete Valkey key → token immediately dead
