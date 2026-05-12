# Platform Connections & Networking Reference

> **Read this before building any service.**  
> All internal DNS names are stable Kubernetes service names — use these in environment variables, not IPs.

---

## Cluster Topology

```
master-1   (10.128.0.10)  — k3s control plane, run kubectl here
worker-1   (10.128.0.11)  — application pods land here
worker-2   (10.128.0.12)  — Kafka, PostgreSQL, Valkey, OpenSearch, Milvus
storage-1  (10.128.0.14)  — Longhorn volumes + Garage S3
```

All nodes are in the same VPC (`10.128.0.0/20`). Istio mTLS is **STRICT** — every pod-to-pod call is encrypted automatically via sidecar.

---

## Internal Service DNS (use in env vars)

| Service | DNS | Port | Notes |
|---|---|---|---|
| PostgreSQL write | `postgres-ha-rw.platform.svc.cluster.local` | 5432 | Via pgBouncer pooler below |
| PostgreSQL read | `postgres-ha-ro.platform.svc.cluster.local` | 5432 | Direct, for read-only queries |
| pgBouncer (write) | `postgres-ha-pooler.platform.svc.cluster.local` | 5432 | Use this for all writes |
| Valkey | `valkey.valkey.svc.cluster.local` | 6379 | Auth: `Valkey@2025!` |
| Kafka bootstrap | `platform-kafka-kafka-bootstrap.kafka.svc.cluster.local` | 9092 | PLAINTEXT |
| Kafka TLS | `platform-kafka-kafka-bootstrap.kafka.svc.cluster.local` | 9093 | TLS (for prod) |
| Milvus | `milvus.milvus.svc.cluster.local` | 19530 | gRPC |
| OpenSearch | `opensearch-cluster-master.opensearch.svc.cluster.local` | 9200 | HTTPS, auth: admin/OpenSearch@2025! |
| OpenBao | `openbao.openbao.svc.cluster.local` | 8200 | HTTPS |
| Prometheus | `prom-stack-kube-prometheus-prometheus.monitoring.svc.cluster.local` | 9090 | |
| Garage S3 | `10.128.0.14` | 3900 | S3-compatible, region=`garage` |

### Inter-Service DNS (after you deploy them)

| Service | DNS | Port |
|---|---|---|
| auth-service | `auth-service.platform.svc.cluster.local` | 8080 |
| post-service | `post-service.platform.svc.cluster.local` | 8080 |
| feed-service | `feed-service.platform.svc.cluster.local` | 8080 |
| search-service | `search-service.platform.svc.cluster.local` | 8080 |
| analytics-service | `analytics-service.platform.svc.cluster.local` | 8080 |
| hermes-agent | `hermes-agent.platform.svc.cluster.local` | 8080 |
| embedding-client | `embedding-client.platform.svc.cluster.local` | 8080 |

---

## Credentials & Secrets

> ⚠️ OpenBao is deployed but NOT yet configured with app secrets.  
> Until it is, use the values below directly as env vars in dev. Migrate to OpenBao before production.

| Secret | Value | Used By |
|---|---|---|
| PostgreSQL user | `platform_user` | All services writing to DB |
| PostgreSQL password | `Platform@2025!` | All services |
| PostgreSQL database | `platform` | All services |
| Valkey password | `Valkey@2025!` | Auth, Feed, Search, Analytics, Hermes |
| OpenSearch admin password | `OpenSearch@2025!` | Search Service, Fluent Bit |
| Garage S3 Key ID | `GK694be3bd237ccb767d361337` | Post Service (media), Milvus |
| Garage S3 Secret | `a24930f4d96bb026413620b924987bae662954f1cef320edbc5c148b024b30fd` | Post Service, Milvus |
| Garage S3 Region | `garage` | Must be set — Garage rejects `us-east-1` |
| Garage S3 Endpoint | `http://10.128.0.14:3900` | All S3 clients |

### LLM / Embedding (dynamic — set in Valkey at runtime)

```
valkey key: llm:endpoint:current   → Gemini OpenAI-compat URL or vLLM ngrok URL
valkey key: llm:api_key:current    → Gemini API key OR vLLM bearer token
valkey key: embed:endpoint:current → Colab embedding server ngrok URL
```

---

## CORS Configuration

Each service must allow requests from:
- The Next.js frontend origin (your domain or `http://<master-1-external-ip>:3000` in dev)
- Kong API Gateway (internal — no CORS needed for internal calls)

**Allowed origins:**
```
http://<MASTER_1_EXTERNAL_IP>:3000        ← Next.js dev
https://YOUR_DOMAIN                        ← production
```

**Standard CORS headers all services must return:**
```
Access-Control-Allow-Origin: <frontend-origin>
Access-Control-Allow-Methods: GET, POST, PUT, PATCH, DELETE, OPTIONS
Access-Control-Allow-Headers: Authorization, Content-Type, X-Request-ID
Access-Control-Allow-Credentials: true
Access-Control-Max-Age: 86400
```

> CORS is best enforced at Kong (once configured). Individual services behind Kong don't need CORS headers since browsers never reach them directly — only Kong does.

---

## Kafka Topics Reference

All topics: 6 partitions, replication-factor=2

| Topic | Publisher | Consumer(s) |
|---|---|---|
| `post.published` | post-service | feed-service, embedding-client, analytics-service |
| `post.edited` | post-service | embedding-client (re-embed), search-service (reindex) |
| `post.deleted` | post-service | feed-service (remove), embedding-client (delete vector) |
| `post.viewed` | post-service | analytics-service |
| `feed.invalidate` | post-service (celebrity only) | feed-service (pull-refresh) |
| `ai-requests` | post-service | hermes-agent |
| `ai-results` | hermes-agent | post-service (WebSocket push) |
| `embed.requested` | search-service | embedding-client |
| `user.signup` | auth-service | analytics-service |

---

## Garage S3 Bucket Map

| Bucket | Used By | Content |
|---|---|---|
| `media-uploads` | post-service | Blog post images |
| `milvus-segments` | Milvus (auto) | Vector index segment files |
| `model-weights` | embedding-client | E5-large-v2 model cache |
| `exports` | analytics-service | Data exports / admin dumps |

S3 path-style access (not virtual-host):
```
http://10.128.0.14:3900/media-uploads/some-image.jpg
```

---

## Environment Variables Per Service

Every service needs these base vars:

```env
# PostgreSQL
DB_HOST=postgres-ha-pooler.platform.svc.cluster.local
DB_PORT=5432
DB_NAME=platform
DB_USER=platform_user
DB_PASSWORD=Platform@2025!
DB_READ_HOST=postgres-ha-ro.platform.svc.cluster.local

# Valkey
VALKEY_ADDR=valkey.valkey.svc.cluster.local:6379
VALKEY_PASSWORD=Valkey@2025!

# Kafka
KAFKA_BROKERS=platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092

# OpenBao (once configured)
VAULT_ADDR=https://openbao.openbao.svc.cluster.local:8200
VAULT_ROLE=<service-name>
```

Service-specific additions:

```env
# auth-service only
JWT_RSA_KEY_PATH=/vault/secrets/jwt_private_key   (from OpenBao)

# post-service + embedding-client only
S3_ENDPOINT=http://10.128.0.14:3900
S3_ACCESS_KEY=GK694be3bd237ccb767d361337
S3_SECRET_KEY=a24930f4d96bb026413620b924987bae662954f1cef320edbc5c148b024b30fd
S3_REGION=garage
S3_BUCKET_MEDIA=media-uploads

# search-service + embedding-client only
MILVUS_ADDR=milvus.milvus.svc.cluster.local:19530
OPENSEARCH_ADDR=https://opensearch-cluster-master.opensearch.svc.cluster.local:9200
OPENSEARCH_USER=admin
OPENSEARCH_PASSWORD=OpenSearch@2025!

# hermes-agent only
LLM_ENDPOINT_VALKEY_KEY=llm:endpoint:current
LLM_APIKEY_VALKEY_KEY=llm:api_key:current
```

---

## File → Kubernetes Service Map

| Guide File | Kubernetes Service | Namespace | Image |
|---|---|---|---|
| `01_DATABASE_SCHEMA.md` | Flyway Job (one-off) + pgBouncer Pooler | `platform` | `ghcr.io/.../flyway-migrations` |
| `02_AUTH_SERVICE.md` | `auth-service` Deployment | `platform` | `ghcr.io/.../auth-service` |
| `03_POST_SERVICE.md` | `post-service` Deployment | `platform` | `ghcr.io/.../post-service` |
| `04_FEED_SERVICE.md` | `feed-service` Deployment (min 3 replicas) | `platform` | `ghcr.io/.../feed-service` |
| `05_SEARCH_SERVICE.md` | `search-service` Deployment | `platform` | `ghcr.io/.../search-service` |
| `06_ANALYTICS_SERVICE.md` | `analytics-service` Deployment | `platform` | `ghcr.io/.../analytics-service` |
| `07_AI_LAYER.md` | `hermes-agent` Deployment + `embedding-client` Deployment | `platform` | separate images for each |
| `08_GATEWAY_WAF.md` | Kong (Helm) + Nginx Ingress (Helm) | `kong` / `ingress-nginx` | Helm charts |
| `09_FRONTEND.md` | `frontend` Deployment | `platform` | `ghcr.io/.../frontend` |

### Startup Order

Services must start in this order (or have retry logic):

```
1. PostgreSQL (already running)
2. Flyway migrations Job         ← creates tables
3. Valkey (already running)
4. Kafka topics                  ← must exist before services start
5. auth-service                  ← no dependencies on other app services
6. post-service                  ← needs Kafka topics, S3
7. analytics-service             ← needs Kafka, PostgreSQL
8. embedding-client              ← needs Kafka, Milvus, Valkey (embed endpoint)
9. search-service                ← needs Milvus, OpenSearch, embedding-client
10. feed-service                 ← needs Valkey, PostgreSQL, Kafka
11. hermes-agent                 ← needs Kafka, Valkey (LLM endpoint)
12. Kong + Nginx WAF             ← route traffic to all services
13. frontend                     ← needs Kong external IP
```

---

## Container Registry

Images pushed to GitHub Container Registry via GitHub Actions on every push to `main`:

```
ghcr.io/noobed-max/fanout-ai/auth-service:latest
ghcr.io/noobed-max/fanout-ai/post-service:latest
...
```

Pull secret name in cluster: `ghcr-secret` (create once, add to all Deployments)

---

## Ports Exposed Externally

Only these ports are accessible from outside the cluster (via `--address 0.0.0.0` port-forwards or NodePort):

| Port | Service | Access |
|---|---|---|
| 3000 | Grafana | `http://<master-1-ip>:3000` |
| 5601 | OpenSearch Dashboards | `http://<master-1-ip>:5601` |
| 8080 | Longhorn UI | `http://<master-1-ip>:8080` |
| 8443 | ArgoCD | `https://<master-1-ip>:8443` |
| 9090 | Prometheus | `http://<master-1-ip>:9090` |
| 16686 | Jaeger | `http://<master-1-ip>:16686` |
| 80/443 | Nginx WAF → Kong → Services | Public API + Frontend (once deployed) |
