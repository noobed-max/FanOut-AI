# 01 — Database Schema & Data Infrastructure Build Guide

> **Stack**: PostgreSQL (CNPG HA) · pgBouncer · Flyway · Debezium CDC · OpenSearch · Kafka

---

## 1. PostgreSQL DDL

### 1.1 `users`

```sql
CREATE TABLE users (
    id            UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    username      TEXT        NOT NULL UNIQUE,
    email         TEXT        NOT NULL UNIQUE,
    password_hash TEXT,                          -- NULL for OAuth-only accounts
    display_name  TEXT,
    avatar_url    TEXT,
    bio           TEXT,
    follower_count INT        NOT NULL DEFAULT 0,
    is_active     BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

### 1.2 `posts`

```sql
CREATE TABLE posts (
    id           UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    author_id    UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title        TEXT        NOT NULL,
    slug         TEXT        NOT NULL UNIQUE,
    excerpt      TEXT,
    content      JSONB       NOT NULL,           -- Tiptap JSON document
    content_text TEXT,                           -- plain-text strip for FTS / CDC
    status       TEXT        NOT NULL DEFAULT 'draft'
                             CHECK (status IN ('draft','published','deleted')),
    published_at TIMESTAMPTZ,
    deleted_at   TIMESTAMPTZ,                    -- soft delete
    view_count   BIGINT      NOT NULL DEFAULT 0,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

### 1.3 `hashtags`

```sql
CREATE TABLE hashtags (
    id         SERIAL      PRIMARY KEY,
    name       TEXT        NOT NULL UNIQUE,      -- lowercase, no #
    post_count INT         NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

### 1.4 `post_hashtags`

```sql
CREATE TABLE post_hashtags (
    post_id    UUID    NOT NULL REFERENCES posts(id)    ON DELETE CASCADE,
    hashtag_id INT     NOT NULL REFERENCES hashtags(id) ON DELETE CASCADE,
    PRIMARY KEY (post_id, hashtag_id)
);
```

### 1.5 `follows`

```sql
CREATE TABLE follows (
    follower_id UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    followee_id UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (follower_id, followee_id),
    CHECK (follower_id <> followee_id)
);
```

### 1.6 `refresh_tokens`

```sql
CREATE TABLE refresh_tokens (
    token_hash  TEXT        PRIMARY KEY,         -- SHA-256 of the raw token
    user_id     UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at  TIMESTAMPTZ NOT NULL,
    revoked     BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

---

## 2. Flyway Migration Files

```
db/migration/
├── V1__init.sql
└── V2__indexes.sql
```

### `V1__init.sql`

```sql
-- V1__init.sql
CREATE EXTENSION IF NOT EXISTS "pgcrypto";

CREATE TABLE users (
    id            UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    username      TEXT        NOT NULL UNIQUE,
    email         TEXT        NOT NULL UNIQUE,
    password_hash TEXT,
    display_name  TEXT,
    avatar_url    TEXT,
    bio           TEXT,
    follower_count INT        NOT NULL DEFAULT 0,
    is_active     BOOLEAN     NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE posts (
    id           UUID        PRIMARY KEY DEFAULT gen_random_uuid(),
    author_id    UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title        TEXT        NOT NULL,
    slug         TEXT        NOT NULL UNIQUE,
    excerpt      TEXT,
    content      JSONB       NOT NULL,
    content_text TEXT,
    status       TEXT        NOT NULL DEFAULT 'draft'
                             CHECK (status IN ('draft','published','deleted')),
    published_at TIMESTAMPTZ,
    deleted_at   TIMESTAMPTZ,
    view_count   BIGINT      NOT NULL DEFAULT 0,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE hashtags (
    id         SERIAL      PRIMARY KEY,
    name       TEXT        NOT NULL UNIQUE,
    post_count INT         NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE post_hashtags (
    post_id    UUID NOT NULL REFERENCES posts(id)    ON DELETE CASCADE,
    hashtag_id INT  NOT NULL REFERENCES hashtags(id) ON DELETE CASCADE,
    PRIMARY KEY (post_id, hashtag_id)
);

CREATE TABLE follows (
    follower_id UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    followee_id UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (follower_id, followee_id),
    CHECK (follower_id <> followee_id)
);

CREATE TABLE refresh_tokens (
    token_hash  TEXT        PRIMARY KEY,
    user_id     UUID        NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at  TIMESTAMPTZ NOT NULL,
    revoked     BOOLEAN     NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

### `V2__indexes.sql`

```sql
-- V2__indexes.sql

-- posts
CREATE INDEX idx_posts_author_id      ON posts(author_id);
CREATE INDEX idx_posts_status         ON posts(status);
CREATE INDEX idx_posts_published_at   ON posts(published_at DESC) WHERE status = 'published';
CREATE INDEX idx_posts_slug           ON posts(slug);
CREATE INDEX idx_posts_content_fts    ON posts USING GIN (to_tsvector('english', content_text));
CREATE INDEX idx_posts_content_jsonb  ON posts USING GIN (content);

-- follows
CREATE INDEX idx_follows_follower     ON follows(follower_id);
CREATE INDEX idx_follows_followee     ON follows(followee_id);

-- post_hashtags
CREATE INDEX idx_post_hashtags_tag    ON post_hashtags(hashtag_id);

-- refresh_tokens
CREATE INDEX idx_refresh_user         ON refresh_tokens(user_id);
CREATE INDEX idx_refresh_expires      ON refresh_tokens(expires_at);

-- users
CREATE INDEX idx_users_username       ON users(username);
CREATE INDEX idx_users_email          ON users(email);
```

---

## 3. pgBouncer — Kubernetes Deployment

```yaml
# pgbouncer-config.yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: pgbouncer-config
  namespace: platform
data:
  pgbouncer.ini: |
    [databases]
    platform = host=postgres-ha-rw.platform.svc.cluster.local port=5432 dbname=platform

    [pgbouncer]
    listen_addr     = 0.0.0.0
    listen_port     = 5432
    auth_type       = md5
    auth_file       = /etc/pgbouncer/userlist.txt
    pool_mode       = transaction
    max_client_conn = 200
    default_pool_size = 20
    reserve_pool_size = 5
    reserve_pool_timeout = 3
    server_idle_timeout = 60
    log_connections = 0
    log_disconnections = 0

  userlist.txt: |
    "platform_user" "Platform@2025!"
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: pgbouncer
  namespace: platform
spec:
  replicas: 2
  selector:
    matchLabels:
      app: pgbouncer
  template:
    metadata:
      labels:
        app: pgbouncer
    spec:
      containers:
      - name: pgbouncer
        image: bitnami/pgbouncer:1.22.1
        ports:
        - containerPort: 5432
        env:
        - name: PGBOUNCER_DATABASE
          value: platform
        - name: POSTGRESQL_HOST
          value: postgres-ha-rw.platform.svc.cluster.local
        - name: POSTGRESQL_PORT
          value: "5432"
        volumeMounts:
        - name: config
          mountPath: /etc/pgbouncer
      volumes:
      - name: config
        configMap:
          name: pgbouncer-config
---
apiVersion: v1
kind: Service
metadata:
  name: pgbouncer
  namespace: platform
spec:
  selector:
    app: pgbouncer
  ports:
  - port: 5432
    targetPort: 5432
```

---

## 4. Debezium CDC — PostgreSQL → Kafka `post.cdc`

### 4.1 Enable WAL logical replication on PostgreSQL

```sql
-- Run on primary once
ALTER SYSTEM SET wal_level = logical;
ALTER SYSTEM SET max_replication_slots = 10;
ALTER SYSTEM SET max_wal_senders = 10;
-- Reconnect required
CREATE PUBLICATION debezium_pub FOR TABLE posts, users, hashtags, post_hashtags, follows;
```

### 4.2 Debezium connector config

```json
{
  "name": "postgres-cdc-connector",
  "config": {
    "connector.class": "io.debezium.connector.postgresql.PostgresConnector",
    "database.hostname": "postgres-ha-rw.platform.svc.cluster.local",
    "database.port": "5432",
    "database.user": "platform_user",
    "database.password": "Platform@2025!",
    "database.dbname": "platform",
    "database.server.name": "platform",
    "plugin.name": "pgoutput",
    "publication.name": "debezium_pub",
    "slot.name": "debezium_slot",
    "table.include.list": "public.posts,public.users,public.hashtags,public.post_hashtags",
    "topic.prefix": "post",
    "topic.creation.default.replication.factor": "2",
    "topic.creation.default.partitions": "6",
    "transforms": "route",
    "transforms.route.type": "org.apache.kafka.connect.transforms.ReplaceField$Value",
    "key.converter": "org.apache.kafka.connect.json.JsonConverter",
    "value.converter": "org.apache.kafka.connect.json.JsonConverter",
    "heartbeat.interval.ms": "10000",
    "snapshot.mode": "initial"
  }
}
```

> **Apply**: `curl -X POST http://kafka-connect:8083/connectors -H 'Content-Type: application/json' -d @connector.json`

CDC events land on topic **`post.cdc`** (auto-created by Debezium). The OpenSearch sink connector or a Fluent Bit pipeline consumes this to keep the search index in sync.

---

## 5. OpenSearch Posts Index Mapping

```bash
curl -X PUT "https://opensearch-cluster-master.opensearch.svc.cluster.local:9200/posts" \
  -u admin:OpenSearch@2025! \
  -H "Content-Type: application/json" \
  -d '
{
  "settings": {
    "number_of_shards": 3,
    "number_of_replicas": 1,
    "analysis": {
      "analyzer": {
        "hashtag_edge_ngram": {
          "type": "custom",
          "tokenizer": "hashtag_edge_tokenizer",
          "filter": ["lowercase"]
        }
      },
      "tokenizer": {
        "hashtag_edge_tokenizer": {
          "type": "edge_ngram",
          "min_gram": 2,
          "max_gram": 20,
          "token_chars": ["letter", "digit"]
        }
      }
    }
  },
  "mappings": {
    "properties": {
      "post_id":         { "type": "keyword" },
      "author_id":       { "type": "keyword" },
      "author_username": { "type": "keyword" },
      "title": {
        "type": "text",
        "analyzer": "english",
        "boost": 2.0
      },
      "content_text": {
        "type": "text",
        "analyzer": "english"
      },
      "excerpt": {
        "type": "text",
        "analyzer": "english"
      },
      "hashtags": {
        "type": "text",
        "analyzer": "hashtag_edge_ngram",
        "search_analyzer": "standard",
        "fields": {
          "keyword": { "type": "keyword" }
        }
      },
      "slug":         { "type": "keyword" },
      "published_at": { "type": "date" },
      "status":       { "type": "keyword" }
    }
  }
}'
```

---

## 6. Flyway Migration — Kubernetes Job

```yaml
# flyway-migration-job.yaml
apiVersion: batch/v1
kind: Job
metadata:
  name: flyway-migrate
  namespace: platform
spec:
  ttlSecondsAfterFinished: 300
  template:
    spec:
      restartPolicy: Never
      initContainers: []
      containers:
      - name: flyway
        image: flyway/flyway:10.11-alpine
        args: ["migrate"]
        env:
        - name: FLYWAY_URL
          value: jdbc:postgresql://pgbouncer.platform.svc.cluster.local:5432/platform
        - name: FLYWAY_USER
          value: platform_user
        - name: FLYWAY_PASSWORD
          value: "Platform@2025!"
        - name: FLYWAY_LOCATIONS
          value: filesystem:/flyway/sql
        - name: FLYWAY_BASELINE_ON_MIGRATE
          value: "true"
        volumeMounts:
        - name: migrations
          mountPath: /flyway/sql
      volumes:
      - name: migrations
        configMap:
          name: flyway-migrations
---
# Bundle V1 + V2 SQL into a ConfigMap
apiVersion: v1
kind: ConfigMap
metadata:
  name: flyway-migrations
  namespace: platform
data:
  V1__init.sql: |
    -- (paste V1__init.sql content here)
  V2__indexes.sql: |
    -- (paste V2__indexes.sql content here)
```

> **Run**: `kubectl apply -f flyway-migration-job.yaml -n platform`  
> Monitor: `kubectl logs -f job/flyway-migrate -n platform`

---

## 7. Kafka Topic Creation

Kafka bootstrap: `platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092`

```bash
BOOTSTRAP=platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092

for TOPIC in \
  ai-requests \
  ai-results \
  post.published \
  post.edited \
  post.deleted \
  post.viewed \
  embed.requested \
  user.signup \
  feed.invalidate; do
  kubectl exec -n kafka -it platform-kafka-kafka-0 -- \
    bin/kafka-topics.sh \
      --bootstrap-server $BOOTSTRAP \
      --create \
      --topic $TOPIC \
      --partitions 6 \
      --replication-factor 2 \
      --if-not-exists
  echo "Created: $TOPIC"
done
```

Verify:
```bash
kubectl exec -n kafka -it platform-kafka-kafka-0 -- \
  bin/kafka-topics.sh --bootstrap-server $BOOTSTRAP --list
```

---

## Quick Reference

| Component | Connection |
|---|---|
| PostgreSQL primary | `postgres-ha-rw.platform.svc.cluster.local:5432` |
| PostgreSQL read | `postgres-ha-ro.platform.svc.cluster.local:5432` |
| pgBouncer | `pgbouncer.platform.svc.cluster.local:5432` |
| Kafka | `platform-kafka-kafka-bootstrap.kafka.svc.cluster.local:9092` |
| OpenSearch | `opensearch-cluster-master.opensearch.svc.cluster.local:9200` |
| Debezium Connect | `kafka-connect.kafka.svc.cluster.local:8083` |

**Execution order**:
1. Create Kafka topics (§7)
2. Run Flyway Job (§6) → schema created
3. Deploy pgBouncer (§3)
4. Enable WAL replication on PG (§4.1)
5. Create OpenSearch index (§5)
6. Register Debezium connector (§4.2)

---

## 8. Valkey Key Namespace (Full Reference)

> `valkey.valkey.svc.cluster.local:6379`  auth: `Valkey@2025!`

### AI / LLM Layer (pluggable — set at session start)

| Key | Value | Set by |
|---|---|---|
| `llm:endpoint:current` | OpenAI-compatible base URL — e.g. `https://generativelanguage.googleapis.com/v1beta/openai` (Gemini) or `https://xxxx.ngrok-free.app` (vLLM) | Colab startup notebook **or** manual `valkey-cli SET` for Gemini |
| `llm:api_key:current` | API key string — Gemini API key **or** vLLM bearer token | Same as above |
| `embed:endpoint:current` | ngrok URL of embedding model running on Colab, e.g. `https://yyyy.ngrok-free.app` | Colab embedding notebook |

> All three are **no TTL** — they persist until the next session overwrites them.
> Services read these at startup and re-poll every 30s to pick up session rotations automatically.

**Set for Gemini (one-time until changed):**
```bash
kubectl exec -n valkey -it valkey-0 -- valkey-cli \
  -a Valkey@2025! \
  SET llm:endpoint:current "https://generativelanguage.googleapis.com/v1beta/openai"

kubectl exec -n valkey -it valkey-0 -- valkey-cli \
  -a Valkey@2025! \
  SET llm:api_key:current "YOUR_GEMINI_API_KEY"
```

**Set for vLLM on Colab (each session):**
```python
import redis
r = redis.Redis(host="CLUSTER_EXTERNAL_IP", port=6379, password="Valkey@2025!")
r.set("llm:endpoint:current", public_url)          # ngrok URL
r.set("llm:api_key:current",  "your-bearer-token") # or empty string if no auth
r.set("embed:endpoint:current", embed_ngrok_url)   # embedding model ngrok URL
```

### Feed Keys

| Key | Type | TTL | Notes |
|---|---|---|---|
| `feed:{user_id}` | Sorted Set | 7 days | Score = publish_ts ms. Cap 800 entries |
| `feed:global` | Sorted Set | none | Trending posts, updated by Analytics |
| `author:{author_id}:posts` | Sorted Set | none | Celebrity author post IDs |
| `celeb_threshold:{author_id}` | String | 24h | `"1"` if >10k followers |
| `post:{post_id}:meta` | Hash | 24h | title, slug, excerpt, author, hashtags |
| `cursor:{user_id}:{session}` | String | 2h | Last timestamp for infinite scroll |

### Auth Keys

| Key | TTL | Notes |
|---|---|---|
| `rt:{refresh_token}` | 30 days sliding | value = `user_id` |
| `pkce:{state}` | 10 minutes | value = `code_verifier` |
| `ratelimit:{user_id}:{window}` | window duration | Kong sliding window counter |

### Embedding Cache

| Key | TTL | Notes |
|---|---|---|
| `embed:{sha256(query)}` | 1 hour | Serialised 384-dim float32 vector |
