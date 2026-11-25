# payment-service (synthetic demo service)

The Go HTTP service that Time Machine investigates. Synthetic data only. Behavior is defined by
[`contracts/business/payments-create.yaml`](../../contracts/business/payments-create.yaml) and
[`payments-refund.yaml`](../../contracts/business/payments-refund.yaml).

## Routes

| Method | Path | Success |
|---|---|---|
| GET | `/healthz` | 200 |
| POST | `/api/payments` | 201 new payment, 200 idempotent replay |
| POST | `/api/payments/{id}/refund` | 201 |

Errors are always `{"error":{"code":"...","message":"..."}}` with codes from the contracts.

## Environment

| Variable | Default | Purpose |
|---|---|---|
| `PORT` | `8080` | Listen port |
| `DATABASE_URL` | `postgres://app:app@localhost:5432/payments?sslmode=disable` | Postgres (schema in `migrations/`) |
| `GATEWAY_URL` | `http://localhost:9090` | Payment gateway (a strict mock in replays) |
| `FROZEN_TIME` | unset (wall clock) | RFC 3339 instant; freezes the injected clock (§32.3) |
| `RNG_SEED` | `1` | Seed for resource IDs (§32.3) |
| `TM_INGEST_URL` / `TM_INGEST_TOKEN` | unset | Send telemetry to Time Machine; unset = discard |
| `SERVICE_NAME`, `ENVIRONMENT`, `DEPLOYMENT_ID` | `payment-service`, `development`, `local` | Event metadata |

## Defense allowlist (§33.8)

Only `payment/*.go` and `refund/*.go` may be edited by a candidate patch. Everything else is blocked: `api/`, `store/`, `jsonin/`, `gateway/`, `apperr/`, `ids/`, `main.go`, `migrations/`, `go.mod`, `go.sum` and `vendor/`.

## Tests

```bash
go test ./...
```

`api/contract_test.go` drives every contract rule through the real HTTP stack with the SDK middleware.
