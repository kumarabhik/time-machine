// Package apperr defines the error type returned to clients. Every error response body is
// {"error":{"code":"...","message":"..."}}; codes come from contracts/business/*.yaml.
package apperr

import "net/http"

// Error is a client-visible error with a stable code from the business contract.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// New builds an Error.
func New(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// Contract error codes.
const (
	MalformedJSON         = "MALFORMED_JSON"
	InvalidCustomerID     = "INVALID_CUSTOMER_ID"
	InvalidAmount         = "INVALID_AMOUNT"
	InvalidCurrency       = "INVALID_CURRENCY"
	InvalidInstallments   = "INVALID_INSTALLMENTS"
	InvalidIdempotencyKey = "INVALID_IDEMPOTENCY_KEY"
	CustomerNotFound      = "CUSTOMER_NOT_FOUND"
	AccountNotFound       = "ACCOUNT_NOT_FOUND"
	CustomerClosed        = "CUSTOMER_CLOSED"
	IdempotencyConflict   = "IDEMPOTENCY_CONFLICT"
	CurrencyMismatch      = "CURRENCY_MISMATCH"
	InsufficientFunds     = "INSUFFICIENT_FUNDS"
	PaymentNotFound       = "PAYMENT_NOT_FOUND"
	AlreadyRefunded       = "ALREADY_REFUNDED"
	RefundExceedsPayment  = "REFUND_EXCEEDS_PAYMENT"
	GatewayError          = "GATEWAY_ERROR"
	Internal              = "INTERNAL"
)

// Validation builds a 422 for an invalid field.
func Validation(code, message string) *Error {
	return New(http.StatusUnprocessableEntity, code, message)
}
