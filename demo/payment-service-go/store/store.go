// Package store holds the domain records and the transactional storage interface.
// It is NOT on the Defense allowlist: patches may only touch payment/ and refund/.
package store

import (
	"context"
	"time"
)

// Customer statuses.
const (
	CustomerActive = "active"
	CustomerClosed = "closed"
)

// PaymentCaptured is the only payment status in v1.
const PaymentCaptured = "CAPTURED"

// MerchantAccount is the ledger account that receives payments.
const MerchantAccount = "merchant"

// Customer is a payer.
type Customer struct {
	ID     string
	Name   string
	Status string
}

// Account holds a customer's balance in minor units.
type Account struct {
	ID         string
	CustomerID string
	Currency   string
	Balance    int64
}

// Payment is a captured charge with an installment plan.
type Payment struct {
	ID                     string
	CustomerID             string
	Amount                 int64
	Currency               string
	Installments           int64
	InstallmentAmount      int64
	FirstInstallmentAmount int64
	Status                 string
	IdempotencyKey         *string
	RequestHash            string
	CreatedAt              time.Time
}

// Refund returns part or all of a payment.
type Refund struct {
	ID        string
	PaymentID string
	Amount    int64
	CreatedAt time.Time
}

// LedgerEntry is one side of a money movement. Entries per reference sum to zero.
type LedgerEntry struct {
	ID      string
	RefType string // "payment" | "refund"
	RefID   string
	Account string // "customer:<id>" | "merchant"
	Amount  int64
}

// CustomerAccount names a customer's ledger account.
func CustomerAccount(customerID string) string { return "customer:" + customerID }

// Store runs a function inside one transaction. If fn returns an error, nothing is committed.
type Store interface {
	InTx(ctx context.Context, fn func(Tx) error) error
}

// Tx is the set of operations available inside a transaction.
// Lookups return (nil, nil) when the record does not exist.
type Tx interface {
	Customer(ctx context.Context, id string) (*Customer, error)
	AccountForUpdate(ctx context.Context, customerID string) (*Account, error)
	UpdateBalance(ctx context.Context, accountID string, delta int64) error

	PaymentByIdempotencyKey(ctx context.Context, key string) (*Payment, error)
	PaymentForUpdate(ctx context.Context, id string) (*Payment, error)
	InsertPayment(ctx context.Context, p *Payment) error

	RefundedTotal(ctx context.Context, paymentID string) (int64, error)
	InsertRefund(ctx context.Context, r *Refund) error

	InsertLedger(ctx context.Context, entries []LedgerEntry) error
}
