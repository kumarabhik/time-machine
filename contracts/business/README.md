# Business contracts

Human-written, versioned definitions of **correct behavior** per route (design doc §33.3). They answer the question "who defines correct behavior?"

- They are hashed into every Replay Manifest and mounted **read-only** in the worker. Defense and Prosecutor can never change them.
- A route with no contract can never get PROVEN. Its verdict is UNPROVEN.
- Every file validates against [`contract.schema.json`](contract.schema.json).
- Changing a contract needs the user's approval and a `DEC-###` in SYSTEMS.md. Bump `contract_version` on every change.

## How the Judge reads a contract

1. Rules are checked **in order**. The first rule whose `when` predicate matches the request (and the fixture state) is the expected branch.
2. `when` uses **named predicates** that the Go Judge implements deterministically. There are no free-text conditions.
3. `expect` lists exactly what the trusted observers must see:
   - `allowed_status`: the HTTP status must be in this set. Matching the status class alone is not enough.
   - `error_code`: the JSON `error.code` must equal this exactly.
   - `row_effects`: per-table effects checked by the DB row inspector, by primary key and column.
   - `outbound_calls`: exact call counts per dependency, from the mock recorder.
   - `response_fields`: required JSON fields in the response.
4. `invariants` must hold after **every** case, whatever branch was taken.

## Demo domain: payment-service (synthetic data only)

Money is stored as integer minor units (cents). No floats anywhere.

| Table | Columns | Notes |
|---|---|---|
| `customers` | id, name, status | `status` = `active` / `closed` |
| `accounts` | id, customer_id, currency, balance | One account per customer; `balance` ≥ 0 |
| `payments` | id, customer_id, amount, currency, installments, installment_amount, first_installment_amount, status, idempotency_key, request_hash, created_at | `status` = `CAPTURED` |
| `refunds` | id, payment_id, amount, created_at | |
| `ledger_entries` | id, ref_type, ref_id, account, amount | Two entries per money movement; amounts sum to 0 |

Accounts: the customer account is named `customer:<customer_id>` and the merchant account is `merchant`.

Installment plan: `installment_amount = floor(amount / installments)` and `first_installment_amount = amount - installment_amount * (installments - 1)`. So the plan always sums to `amount`.

Outbound dependency: `payment_gateway` (strict mock). It is charged once per successful payment and refunded once per successful refund.
