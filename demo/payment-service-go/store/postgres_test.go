package store_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"paymentservice/store"
)

// Runs against a clone of the fixture template. Set PAYMENTS_TEST_DATABASE_URL to enable, e.g.
//
//	postgres://app:app@127.0.0.1:55433/<clone>?sslmode=disable
func pgStore(t *testing.T) (*store.Postgres, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("PAYMENTS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PAYMENTS_TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return store.NewPostgres(pool), pool
}

func TestPostgres_FullPaymentAndRefundFlow(t *testing.T) {
	st, pool := pgStore(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 24, 11, 32, 4, 0, time.UTC)
	key := "pg-test-key"

	err := st.InTx(ctx, func(tx store.Tx) error {
		c, err := tx.Customer(ctx, "cus_p1")
		if err != nil || c == nil || c.Status != store.CustomerActive {
			t.Fatalf("customer = %+v, %v", c, err)
		}
		missing, err := tx.Customer(ctx, "cus_ghost")
		if err != nil || missing != nil {
			t.Fatalf("missing customer = %+v, %v; want nil, nil", missing, err)
		}
		a, err := tx.AccountForUpdate(ctx, "cus_p1")
		if err != nil || a == nil || a.Balance != 100_000 {
			t.Fatalf("account = %+v, %v", a, err)
		}
		if err := tx.InsertPayment(ctx, &store.Payment{
			ID: "pay_pgtest", CustomerID: "cus_p1", Amount: 1000, Currency: "USD", Installments: 3,
			InstallmentAmount: 333, FirstInstallmentAmount: 334, Status: store.PaymentCaptured,
			IdempotencyKey: &key, RequestHash: "h", CreatedAt: now,
		}); err != nil {
			return err
		}
		if err := tx.UpdateBalance(ctx, a.ID, -1000); err != nil {
			return err
		}
		return tx.InsertLedger(ctx, []store.LedgerEntry{
			{ID: "led_pg1", RefType: "payment", RefID: "pay_pgtest", Account: "customer:cus_p1", Amount: -1000},
			{ID: "led_pg2", RefType: "payment", RefID: "pay_pgtest", Account: "merchant", Amount: 1000},
		})
	})
	if err != nil {
		t.Fatalf("payment tx: %v", err)
	}

	err = st.InTx(ctx, func(tx store.Tx) error {
		p, err := tx.PaymentByIdempotencyKey(ctx, key)
		if err != nil || p == nil || p.ID != "pay_pgtest" || !p.CreatedAt.Equal(now) {
			t.Fatalf("payment by key = %+v, %v", p, err)
		}
		if err := tx.InsertRefund(ctx, &store.Refund{ID: "ref_pg1", PaymentID: p.ID, Amount: 400, CreatedAt: now}); err != nil {
			return err
		}
		total, err := tx.RefundedTotal(ctx, p.ID)
		if err != nil || total != 400 {
			t.Fatalf("refunded total = %d, %v", total, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("refund tx: %v", err)
	}

	var balance int64
	if err := pool.QueryRow(ctx, `SELECT balance FROM accounts WHERE id = 'acc_p1'`).Scan(&balance); err != nil || balance != 99_000 {
		t.Fatalf("balance = %d, %v; want 99000", balance, err)
	}
}

func TestPostgres_RollbackOnError(t *testing.T) {
	st, pool := pgStore(t)
	ctx := context.Background()
	var before int64
	_ = pool.QueryRow(ctx, `SELECT balance FROM accounts WHERE id = 'acc_p2'`).Scan(&before)

	err := st.InTx(ctx, func(tx store.Tx) error {
		if err := tx.UpdateBalance(ctx, "acc_p2", -50); err != nil {
			return err
		}
		return context.Canceled // any error must roll back
	})
	if err == nil {
		t.Fatal("expected error")
	}
	var after int64
	_ = pool.QueryRow(ctx, `SELECT balance FROM accounts WHERE id = 'acc_p2'`).Scan(&after)
	if after != before {
		t.Fatalf("balance %d -> %d: transaction was not rolled back", before, after)
	}
}

func TestPostgres_BalanceCannotGoNegative(t *testing.T) {
	st, _ := pgStore(t)
	ctx := context.Background()
	err := st.InTx(ctx, func(tx store.Tx) error {
		return tx.UpdateBalance(ctx, "acc_p2", -1_000_000)
	})
	if err == nil {
		t.Fatal("CHECK (balance >= 0) must reject a negative balance")
	}
}
