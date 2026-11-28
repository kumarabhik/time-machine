package budget

import (
	"context"
	"errors"
	"time"

	"timemachine/backend/internal/agentclient"
	"timemachine/backend/internal/queue"
)

// Caller is the agent service client (*agentclient.Client).
type Caller interface {
	Do(ctx context.Context, call agentclient.Call) (agentclient.Response, error)
}

// settleTimeout bounds the write that settles a reservation after the call, which must happen
// even when the call's own context has run out.
const settleTimeout = 10 * time.Second

// AgentCall reserves min(MaxPerCall, remaining) provider requests under key, sends the call with
// that allowance, and settles the reservation by what happened (design §35.5):
//   - an answer is charged max(1, provider_requests), or the whole allowance if it gives no count;
//   - an error the service returned, or an answer that fails validation, is charged the whole
//     allowance (it was sent, and the count is unknown);
//   - a refusal before sending (agentclient.ErrNotSent) is released;
//   - anything else may have been sent: the reservation stays uncertain and fully counted.
//
// With nothing remaining it returns an *ExhaustedError and sends nothing. A settle that fails
// (a lost lease) is returned too: the reservation then stays counted.
func (b *Budget) AgentCall(ctx context.Context, l *queue.Lease, investigationID, key string, limit int, c Caller, call agentclient.Call) (agentclient.Response, error) {
	r, err := b.Reserve(ctx, l, investigationID, ProviderRequests, MaxPerCall, limit, key)
	if err != nil {
		return agentclient.Response{}, err
	}
	call.MaxProviderRequests = r.Amount
	resp, callErr := c.Do(ctx, call)

	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()
	var se *agentclient.ServiceError
	var settle error
	switch {
	case callErr == nil:
		sent := r.Amount
		if resp.ProviderRequests != nil {
			sent = *resp.ProviderRequests
		}
		settle = b.Charge(sctx, l, r, sent)
	case errors.Is(callErr, agentclient.ErrNotSent):
		settle = b.Release(sctx, l, r)
	case errors.As(callErr, &se), errors.Is(callErr, agentclient.ErrInvalidResponse), errors.Is(callErr, agentclient.ErrWrongAnswer):
		settle = b.Charge(sctx, l, r, r.Amount)
	default:
		settle = b.Uncertain(sctx, l, r)
	}
	if settle != nil {
		return resp, errors.Join(callErr, settle)
	}
	return resp, callErr
}
