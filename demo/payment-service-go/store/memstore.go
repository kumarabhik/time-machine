package store

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
)

// Mem is an in-memory Store with all-or-nothing transactions. Used by unit tests; replays use
// Postgres so the trusted DB inspector can diff real rows.
type Mem struct {
	mu   sync.Mutex
	data memData
}

type memData struct {
	customers map[string]Customer
	accounts  map[string]Account // by account ID
	payments  map[string]Payment
	refunds   []Refund
	ledger    []LedgerEntry
}

func (d memData) clone() memData {
	return memData{
		customers: maps.Clone(d.customers),
		accounts:  maps.Clone(d.accounts),
		payments:  maps.Clone(d.payments),
		refunds:   slices.Clone(d.refunds),
		ledger:    slices.Clone(d.ledger),
	}
}

// NewMem returns an empty in-memory store.
func NewMem() *Mem {
	return &Mem{data: memData{
		customers: map[string]Customer{},
		accounts:  map[string]Account{},
		payments:  map[string]Payment{},
	}}
}

// Seed adds a customer and an account.
func (m *Mem) Seed(c Customer, a Account) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data.customers[c.ID] = c
	if a.ID != "" {
		m.data.accounts[a.ID] = a
	}
}

// InTx runs fn with exclusive access and rolls back every change if fn returns an error.
func (m *Mem) InTx(_ context.Context, fn func(Tx) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	snapshot := m.data.clone()
	if err := fn(&memTx{d: &m.data}); err != nil {
		m.data = snapshot
		return err
	}
	return nil
}

// Snapshot returns copies of all rows, for assertions.
func (m *Mem) Snapshot() (accounts map[string]Account, payments map[string]Payment, refunds []Refund, ledger []LedgerEntry) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.data.clone()
	return d.accounts, d.payments, d.refunds, d.ledger
}

type memTx struct{ d *memData }

func (t *memTx) Customer(_ context.Context, id string) (*Customer, error) {
	c, ok := t.d.customers[id]
	if !ok {
		return nil, nil
	}
	return &c, nil
}

func (t *memTx) AccountForUpdate(_ context.Context, customerID string) (*Account, error) {
	for _, a := range t.d.accounts {
		if a.CustomerID == customerID {
			return &a, nil
		}
	}
	return nil, nil
}

func (t *memTx) UpdateBalance(_ context.Context, accountID string, delta int64) error {
	a, ok := t.d.accounts[accountID]
	if !ok {
		return fmt.Errorf("account %s not found", accountID)
	}
	a.Balance += delta
	t.d.accounts[accountID] = a
	return nil
}

func (t *memTx) PaymentByIdempotencyKey(_ context.Context, key string) (*Payment, error) {
	for _, p := range t.d.payments {
		if p.IdempotencyKey != nil && *p.IdempotencyKey == key {
			return &p, nil
		}
	}
	return nil, nil
}

func (t *memTx) PaymentForUpdate(_ context.Context, id string) (*Payment, error) {
	p, ok := t.d.payments[id]
	if !ok {
		return nil, nil
	}
	return &p, nil
}

func (t *memTx) InsertPayment(_ context.Context, p *Payment) error {
	if _, exists := t.d.payments[p.ID]; exists {
		return fmt.Errorf("duplicate payment id %s", p.ID)
	}
	t.d.payments[p.ID] = *p
	return nil
}

func (t *memTx) RefundedTotal(_ context.Context, paymentID string) (int64, error) {
	var total int64
	for _, r := range t.d.refunds {
		if r.PaymentID == paymentID {
			total += r.Amount
		}
	}
	return total, nil
}

func (t *memTx) InsertRefund(_ context.Context, r *Refund) error {
	t.d.refunds = append(t.d.refunds, *r)
	return nil
}

func (t *memTx) InsertLedger(_ context.Context, entries []LedgerEntry) error {
	t.d.ledger = append(t.d.ledger, entries...)
	return nil
}
