package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres is the production Store. Row locks (FOR UPDATE) serialize concurrent money movement
// on the same account or payment.
type Postgres struct {
	pool *pgxpool.Pool
}

// NewPostgres wraps a connection pool.
func NewPostgres(pool *pgxpool.Pool) *Postgres { return &Postgres{pool: pool} }

// InTx runs fn in a READ COMMITTED transaction and commits only if fn returns nil.
func (s *Postgres) InTx(ctx context.Context, fn func(Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return fn(&pgTx{tx: tx})
	})
}

type pgTx struct{ tx pgx.Tx }

func noRows[T any](v *T, err error) (*T, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

func (t *pgTx) Customer(ctx context.Context, id string) (*Customer, error) {
	var c Customer
	err := t.tx.QueryRow(ctx, `SELECT id, name, status FROM customers WHERE id = $1`, id).
		Scan(&c.ID, &c.Name, &c.Status)
	return noRows(&c, err)
}

func (t *pgTx) AccountForUpdate(ctx context.Context, customerID string) (*Account, error) {
	var a Account
	err := t.tx.QueryRow(ctx,
		`SELECT id, customer_id, currency, balance FROM accounts WHERE customer_id = $1 FOR UPDATE`, customerID).
		Scan(&a.ID, &a.CustomerID, &a.Currency, &a.Balance)
	return noRows(&a, err)
}

func (t *pgTx) UpdateBalance(ctx context.Context, accountID string, delta int64) error {
	tag, err := t.tx.Exec(ctx, `UPDATE accounts SET balance = balance + $2 WHERE id = $1`, accountID, delta)
	if err != nil {
		return fmt.Errorf("update balance: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("update balance: account %s not found", accountID)
	}
	return nil
}

const paymentColumns = `id, customer_id, amount, currency, installments, installment_amount,
	first_installment_amount, status, idempotency_key, request_hash, created_at`

func scanPayment(row pgx.Row) (*Payment, error) {
	var p Payment
	err := row.Scan(&p.ID, &p.CustomerID, &p.Amount, &p.Currency, &p.Installments, &p.InstallmentAmount,
		&p.FirstInstallmentAmount, &p.Status, &p.IdempotencyKey, &p.RequestHash, &p.CreatedAt)
	return noRows(&p, err)
}

func (t *pgTx) PaymentByIdempotencyKey(ctx context.Context, key string) (*Payment, error) {
	return scanPayment(t.tx.QueryRow(ctx,
		`SELECT `+paymentColumns+` FROM payments WHERE idempotency_key = $1`, key))
}

func (t *pgTx) PaymentForUpdate(ctx context.Context, id string) (*Payment, error) {
	return scanPayment(t.tx.QueryRow(ctx,
		`SELECT `+paymentColumns+` FROM payments WHERE id = $1 FOR UPDATE`, id))
}

func (t *pgTx) InsertPayment(ctx context.Context, p *Payment) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO payments (`+paymentColumns+`)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		p.ID, p.CustomerID, p.Amount, p.Currency, p.Installments, p.InstallmentAmount,
		p.FirstInstallmentAmount, p.Status, p.IdempotencyKey, p.RequestHash, p.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert payment: %w", err)
	}
	return nil
}

func (t *pgTx) RefundedTotal(ctx context.Context, paymentID string) (int64, error) {
	var total int64
	err := t.tx.QueryRow(ctx, `SELECT COALESCE(SUM(amount), 0) FROM refunds WHERE payment_id = $1`, paymentID).
		Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("refunded total: %w", err)
	}
	return total, nil
}

func (t *pgTx) InsertRefund(ctx context.Context, r *Refund) error {
	_, err := t.tx.Exec(ctx, `INSERT INTO refunds (id, payment_id, amount, created_at) VALUES ($1, $2, $3, $4)`,
		r.ID, r.PaymentID, r.Amount, r.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert refund: %w", err)
	}
	return nil
}

func (t *pgTx) InsertLedger(ctx context.Context, entries []LedgerEntry) error {
	for _, e := range entries {
		if _, err := t.tx.Exec(ctx,
			`INSERT INTO ledger_entries (id, ref_type, ref_id, account, amount) VALUES ($1, $2, $3, $4, $5)`,
			e.ID, e.RefType, e.RefID, e.Account, e.Amount); err != nil {
			return fmt.Errorf("insert ledger entry: %w", err)
		}
	}
	return nil
}
