# idempotency-service

Redis-backed idempotency middleware for Go HTTP services. Clients supply an `Idempotency-Key` header; the middleware caches the first response and replays it verbatim on retries — preventing duplicate charges, double-submissions or repeated side effects.

## How It Works

```
Client → POST /orders  Idempotency-Key: <uuid>
          │
          ▼
  [Redis lookup]
  ┌─ Key absent ──────────────────────────────────────┐
  │  Acquire processing lock (SET NX EX 30)            │
  │  Forward request to handler                        │
  │  Capture response (status + headers + body)        │
  │  SETEX result key with configured TTL              │
  │  DEL lock key                                      │
  └────────────────────────────────────────────────────┘
  ┌─ Key = "processing" ──────────────────────────────┐
  │  Return 409 Conflict (retry later)                 │
  └────────────────────────────────────────────────────┘
  ┌─ Key = stored response ───────────────────────────┐
  │  Replay stored response + Idempotent-Replayed: true│
  └────────────────────────────────────────────────────┘
```

## Usage

```go
import (
    "github.com/sangiya/idempotency-service/internal/idempotency"
    "github.com/sangiya/idempotency-service/internal/store"
)

s := store.New(redisClient, "idem:", 24*time.Hour)
mw := idempotency.Middleware(s)

mux.Handle("/api/orders", mw(orderHandler))
```

## Response Headers

| Header | Value |
|--------|-------|
| `Idempotent-Replayed` | `true` on cached responses |

## Status Codes

| Status | Meaning |
|--------|---------|
| 409 Conflict | Identical request currently in progress — safe to retry |
| 5xx | Store error — treat as transient |

## Running Locally

```bash
REDIS_ADDR=localhost:6379 go run ./cmd/server
```

## Testing

All tests use `miniredis` — no Redis instance required.

```bash
go test -race ./...
```

## Tech Stack

- Go 1.24
- go-redis/v9
- miniredis/v2 (test isolation)
