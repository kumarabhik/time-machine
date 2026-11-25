package payment

import "errors"

// ErrInvalidInstallments is returned when the installment count cannot form a valid plan.
var ErrInvalidInstallments = errors.New("invalid installment count")

// CalculateInstallment splits amount (minor units) into installments equal parts. The remainder
// goes on the first installment, so first + installment*(installments-1) == amount.
func CalculateInstallment(amount, installments int64) (installment, first int64, err error) {
	if installments <= 0 || installments > amount {
		return 0, 0, ErrInvalidInstallments
	}
	installment = amount / installments
	first = amount - installment*(installments-1)
	return installment, first, nil
}
