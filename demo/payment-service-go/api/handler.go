// Package api wires HTTP routes to the payment and refund services. Not on the Defense allowlist.
package api

import (
	"encoding/json"
	"io"
	"net/http"

	"paymentservice/apperr"
	"paymentservice/payment"
	"paymentservice/refund"
)

// maxBody bounds request bodies.
const maxBody = 1 << 20

// Handler serves the payment-service API.
type Handler struct {
	Payments *payment.Service
	Refunds  *refund.Service
}

// Routes returns a ServeMux with every route. Wrap it with the tmsdk recover middleware.
func (h *Handler) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /api/payments", h.createPayment)
	mux.HandleFunc("POST /api/payments/{id}/refund", h.refundPayment)
	return mux
}

func (h *Handler) createPayment(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	req, appErr := payment.ParseCreateRequest(body)
	if appErr != nil {
		writeError(w, appErr)
		return
	}
	res, status, appErr := h.Payments.Create(r.Context(), req)
	if appErr != nil {
		writeError(w, appErr)
		return
	}
	writeJSON(w, status, res)
}

func (h *Handler) refundPayment(w http.ResponseWriter, r *http.Request) {
	body, ok := readBody(w, r)
	if !ok {
		return
	}
	res, appErr := h.Refunds.Refund(r.Context(), r.PathValue("id"), body)
	if appErr != nil {
		writeError(w, appErr)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		writeError(w, apperr.New(http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "request body too large"))
		return nil, false
	}
	return body, true
}

func writeError(w http.ResponseWriter, e *apperr.Error) {
	writeJSON(w, e.Status, map[string]*apperr.Error{"error": e})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
