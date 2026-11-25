-- payment-service schema (synthetic demo domain; see contracts/business/README.md).
-- Money is integer minor units. Every table has a primary key so the trusted DB inspector can
-- diff rows by key and column (design doc §33.7).

CREATE TABLE customers (
    id     TEXT PRIMARY KEY,
    name   TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('active', 'closed'))
);

CREATE TABLE accounts (
    id          TEXT PRIMARY KEY,
    customer_id TEXT NOT NULL UNIQUE REFERENCES customers(id),
    currency    TEXT NOT NULL CHECK (currency IN ('USD', 'EUR', 'INR')),
    balance     BIGINT NOT NULL CHECK (balance >= 0)
);

CREATE TABLE payments (
    id                       TEXT PRIMARY KEY,
    customer_id              TEXT NOT NULL REFERENCES customers(id),
    amount                   BIGINT NOT NULL CHECK (amount > 0),
    currency                 TEXT NOT NULL,
    installments             BIGINT NOT NULL,
    installment_amount       BIGINT NOT NULL,
    first_installment_amount BIGINT NOT NULL,
    status                   TEXT NOT NULL,
    idempotency_key          TEXT UNIQUE,
    request_hash             TEXT NOT NULL,
    created_at               TIMESTAMPTZ NOT NULL
);

CREATE TABLE refunds (
    id         TEXT PRIMARY KEY,
    payment_id TEXT NOT NULL REFERENCES payments(id),
    amount     BIGINT NOT NULL CHECK (amount > 0),
    created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX refunds_payment_id ON refunds(payment_id);

CREATE TABLE ledger_entries (
    id       TEXT PRIMARY KEY,
    ref_type TEXT NOT NULL CHECK (ref_type IN ('payment', 'refund')),
    ref_id   TEXT NOT NULL,
    account  TEXT NOT NULL,
    amount   BIGINT NOT NULL
);
CREATE INDEX ledger_entries_ref ON ledger_entries(ref_type, ref_id);
