// Package payment creates payments. It is on the Defense allowlist (payment/*.go).
package payment

import (
	"context"
	"errors"
	"net/http"
	"time"

	"paymentservice/apperr"
	"paymentservice/gateway"
	"paymentservice/ids"
	"paymentservice/store"
)

// Clock is the injected time source.
type Clock interface{ Now() time.Time }

// Service creates payments.
type Service struct {
	Store   store.Store
	Gateway gateway.Gateway
	IDs     *ids.Generator
	Clock   Clock
}

// Result is the API view of a payment.
type Result struct {
	PaymentID              string    `json:"payment_id"`
	CustomerID             string    `json:"customer_id"`
	Amount                 int64     `json:"amount"`
	Currency               string    `json:"currency"`
	Installments           int64     `json:"installments"`
	InstallmentAmount      int64     `json:"installment_amount"`
	FirstInstallmentAmount int64     `json:"first_installment_amount"`
	Status                 string    `json:"status"`
	CreatedAt              time.Time `json:"created_at"`
}

func resultOf(p *store.Payment) Result {
	return Result{
		PaymentID: p.ID, CustomerID: p.CustomerID, Amount: p.Amount, Currency: p.Currency,
		Installments: p.Installments, InstallmentAmount: p.InstallmentAmount,
		FirstInstallmentAmount: p.FirstInstallmentAmount, Status: p.Status, CreatedAt: p.CreatedAt,
	}
}

// Create charges the customer. It returns HTTP 201 for a new payment and 200 for an idempotent
// replay. Checks follow the rule order in contracts/business/payments-create.yaml.
func (s *Service) Create(ctx context.Context, req CreateRequest) (Result, int, *apperr.Error) {
	var (
		res    Result
		status int
	)
	err := s.Store.InTx(ctx, func(tx store.Tx) error {
		customer, err := tx.Customer(ctx, req.CustomerID)
		if err != nil {
			return err
		}
		if customer == nil {
			return apperr.New(http.StatusNotFound, apperr.CustomerNotFound, "customer not found")
		}
		account, err := tx.AccountForUpdate(ctx, customer.ID)
		if err != nil {
			return err
		}
		if account == nil {
			return apperr.New(http.StatusNotFound, apperr.AccountNotFound, "customer has no account")
		}
		if customer.Status == store.CustomerClosed {
			return apperr.Validation(apperr.CustomerClosed, "customer is closed")
		}

		hash := req.Hash()
		if req.IdempotencyKey != nil {
			existing, err := tx.PaymentByIdempotencyKey(ctx, *req.IdempotencyKey)
			if err != nil {
				return err
			}
			if existing != nil {
				if existing.RequestHash != hash {
					return apperr.New(http.StatusConflict, apperr.IdempotencyConflict, "idempotency_key reused with a different request")
				}
				res, status = resultOf(existing), http.StatusOK
				return nil
			}
		}

		if req.Currency != account.Currency {
			return apperr.Validation(apperr.CurrencyMismatch, "currency does not match the account currency")
		}
		if account.Balance < req.Amount {
			return apperr.Validation(apperr.InsufficientFunds, "insufficient funds")
		}

		installment, first, err := CalculateInstallment(req.Amount, req.Installments)
		if err != nil {
			return apperr.Validation(apperr.InvalidInstallments, err.Error())
		}

		p := &store.Payment{
			ID:                     s.IDs.Next("pay"),
			CustomerID:             customer.ID,
			Amount:                 req.Amount,
			Currency:               req.Currency,
			Installments:           req.Installments,
			InstallmentAmount:      installment,
			FirstInstallmentAmount: first,
			Status:                 store.PaymentCaptured,
			IdempotencyKey:         req.IdempotencyKey,
			RequestHash:            hash,
			CreatedAt:              s.Clock.Now().UTC(),
		}
		if err := tx.InsertPayment(ctx, p); err != nil {
			return err
		}
		if err := tx.UpdateBalance(ctx, account.ID, -req.Amount); err != nil {
			return err
		}
		if err := tx.InsertLedger(ctx, []store.LedgerEntry{
			{ID: s.IDs.Next("led"), RefType: "payment", RefID: p.ID, Account: store.CustomerAccount(customer.ID), Amount: -req.Amount},
			{ID: s.IDs.Next("led"), RefType: "payment", RefID: p.ID, Account: store.MerchantAccount, Amount: req.Amount},
		}); err != nil {
			return err
		}
		// Charge last: if the gateway fails, the transaction rolls back and no money moves.
		if err := s.Gateway.Charge(ctx, p.ID, customer.ID, req.Amount, req.Currency); err != nil {
			return apperr.New(http.StatusBadGateway, apperr.GatewayError, "payment gateway error")
		}
		res, status = resultOf(p), http.StatusCreated
		return nil
	})
	if err != nil {
		var appErr *apperr.Error
		if errors.As(err, &appErr) {
			return Result{}, 0, appErr
		}
		return Result{}, 0, apperr.New(http.StatusInternalServerError, apperr.Internal, "internal error")
	}
	return res, status, nil
}
