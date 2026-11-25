// Package refund refunds payments. It is on the Defense allowlist (refund/*.go).
package refund

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"paymentservice/apperr"
	"paymentservice/gateway"
	"paymentservice/ids"
	"paymentservice/jsonin"
	"paymentservice/store"
)

// Limits from contracts/business/payments-refund.yaml.
const (
	MinAmount = 1
	MaxAmount = 100_000_000
)

// Clock is the injected time source.
type Clock interface{ Now() time.Time }

// Service refunds payments.
type Service struct {
	Store   store.Store
	Gateway gateway.Gateway
	IDs     *ids.Generator
	Clock   Clock
}

// Result is the API view of a refund.
type Result struct {
	RefundID      string `json:"refund_id"`
	PaymentID     string `json:"payment_id"`
	Amount        int64  `json:"amount"`
	RefundedTotal int64  `json:"refunded_total"`
}

// Refund credits amount back to the payer. Checks follow the rule order in
// contracts/business/payments-refund.yaml: malformed JSON, unknown payment, invalid amount,
// already fully refunded, amount above what remains.
func (s *Service) Refund(ctx context.Context, paymentID string, body []byte) (Result, *apperr.Error) {
	obj, err := jsonin.Parse(body)
	if err != nil {
		return Result{}, apperr.New(http.StatusBadRequest, apperr.MalformedJSON, "request body is not valid JSON")
	}

	var res Result
	err = s.Store.InTx(ctx, func(tx store.Tx) error {
		payment, err := tx.PaymentForUpdate(ctx, paymentID)
		if err != nil {
			return err
		}
		if payment == nil {
			return apperr.New(http.StatusNotFound, apperr.PaymentNotFound, "payment not found")
		}

		amount, ok := obj.Int("amount", MinAmount, MaxAmount)
		if !ok {
			return apperr.Validation(apperr.InvalidAmount, fmt.Sprintf("amount must be an integer between %d and %d", MinAmount, MaxAmount))
		}

		refunded, err := tx.RefundedTotal(ctx, payment.ID)
		if err != nil {
			return err
		}
		remaining := payment.Amount - refunded
		if remaining <= 0 {
			return apperr.New(http.StatusConflict, apperr.AlreadyRefunded, "payment is already fully refunded")
		}
		if amount > remaining {
			return apperr.Validation(apperr.RefundExceedsPayment, "refund exceeds the remaining refundable amount")
		}

		account, err := tx.AccountForUpdate(ctx, payment.CustomerID)
		if err != nil {
			return err
		}
		if account == nil {
			return fmt.Errorf("payment %s has no customer account", payment.ID)
		}

		r := &store.Refund{ID: s.IDs.Next("ref"), PaymentID: payment.ID, Amount: amount, CreatedAt: s.Clock.Now().UTC()}
		if err := tx.InsertRefund(ctx, r); err != nil {
			return err
		}
		if err := tx.UpdateBalance(ctx, account.ID, amount); err != nil {
			return err
		}
		if err := tx.InsertLedger(ctx, []store.LedgerEntry{
			{ID: s.IDs.Next("led"), RefType: "refund", RefID: r.ID, Account: store.MerchantAccount, Amount: -amount},
			{ID: s.IDs.Next("led"), RefType: "refund", RefID: r.ID, Account: store.CustomerAccount(payment.CustomerID), Amount: amount},
		}); err != nil {
			return err
		}
		if err := s.Gateway.Refund(ctx, r.ID, payment.ID, amount); err != nil {
			return apperr.New(http.StatusBadGateway, apperr.GatewayError, "payment gateway error")
		}
		res = Result{RefundID: r.ID, PaymentID: payment.ID, Amount: amount, RefundedTotal: refunded + amount}
		return nil
	})
	if err != nil {
		var appErr *apperr.Error
		if errors.As(err, &appErr) {
			return Result{}, appErr
		}
		return Result{}, apperr.New(http.StatusInternalServerError, apperr.Internal, "internal error")
	}
	return res, nil
}
