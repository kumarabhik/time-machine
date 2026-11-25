package payment

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"

	"paymentservice/apperr"
	"paymentservice/jsonin"
)

// Limits from contracts/business/payments-create.yaml.
const (
	MinAmount       = 1
	MaxAmount       = 100_000_000
	MinInstallments = 1
	MaxInstallments = 24
	MaxKeyLength    = 64
)

var customerIDPattern = regexp.MustCompile(`^cus_[a-z0-9]{1,32}$`)

var supportedCurrencies = map[string]bool{"USD": true, "EUR": true, "INR": true}

// CreateRequest is a validated POST /api/payments body.
type CreateRequest struct {
	CustomerID     string
	Amount         int64
	Currency       string
	Installments   int64
	IdempotencyKey *string
}

// ParseCreateRequest applies the contract's input rules in field_order. The first invalid field
// decides the error code.
func ParseCreateRequest(body []byte) (CreateRequest, *apperr.Error) {
	obj, err := jsonin.Parse(body)
	if err != nil {
		return CreateRequest{}, apperr.New(400, apperr.MalformedJSON, "request body is not valid JSON")
	}
	var req CreateRequest

	id, ok := obj.String("customer_id")
	if !ok || !customerIDPattern.MatchString(id) {
		return req, apperr.Validation(apperr.InvalidCustomerID, "customer_id must look like cus_<id>")
	}
	req.CustomerID = id

	amount, ok := obj.Int("amount", MinAmount, MaxAmount)
	if !ok {
		return req, apperr.Validation(apperr.InvalidAmount, fmt.Sprintf("amount must be an integer between %d and %d", MinAmount, MaxAmount))
	}
	req.Amount = amount

	currency, ok := obj.String("currency")
	if !ok || !supportedCurrencies[currency] {
		return req, apperr.Validation(apperr.InvalidCurrency, "currency must be USD, EUR or INR")
	}
	req.Currency = currency

	installments, ok := obj.Int("installments", MinInstallments, MaxInstallments)
	if !ok {
		return req, apperr.Validation(apperr.InvalidInstallments, fmt.Sprintf("installments must be an integer between %d and %d", MinInstallments, MaxInstallments))
	}
	req.Installments = installments

	if obj.Present("idempotency_key") {
		key, ok := obj.String("idempotency_key")
		if !ok || len(key) < 1 || len(key) > MaxKeyLength {
			return req, apperr.Validation(apperr.InvalidIdempotencyKey, "idempotency_key must be 1-64 characters")
		}
		req.IdempotencyKey = &key
	}

	if req.Installments > req.Amount {
		return req, apperr.Validation(apperr.InvalidInstallments, "installments cannot exceed amount in minor units")
	}
	return req, nil
}

// Hash identifies the business content of the request (not the idempotency key) so that a
// reused key with a different body is detected.
func (r CreateRequest) Hash() string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s|%d|%s|%d", r.CustomerID, r.Amount, r.Currency, r.Installments))
	return hex.EncodeToString(sum[:])
}
