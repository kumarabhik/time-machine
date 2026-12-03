package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5/pgxpool"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/storage"
)

// auditEntry is one audit_events row (design §18.2, P2-21).
type auditEntry struct {
	resourceType, resourceID, investigationID string
}

// auditOf says whether a successful response of operationID is audited and what it names. Starts,
// cancels, context and reset change state; the manifest, report, certificate and export are the
// sensitive reads. Only success responses are audited; a refusal or an error is not an action.
func auditOf(operationID string, request, response any) (auditEntry, bool) {
	switch operationID {
	case "StartInvestigation":
		if r, ok := response.(gen.StartInvestigation202JSONResponse); ok {
			return auditEntry{"incident", r.IncidentId, r.InvestigationId}, true
		}
	case "CancelInvestigation":
		if _, ok := response.(gen.CancelInvestigation202JSONResponse); ok {
			id := request.(gen.CancelInvestigationRequestObject).InvestigationId
			return auditEntry{"investigation", id, id}, true
		}
	case "SubmitContext":
		if _, ok := response.(gen.SubmitContext202JSONResponse); ok {
			id := request.(gen.SubmitContextRequestObject).InvestigationId
			return auditEntry{"investigation", id, id}, true
		}
	case "CreateBranch":
		if _, ok := response.(gen.CreateBranch202JSONResponse); ok {
			id := request.(gen.CreateBranchRequestObject).InvestigationId
			return auditEntry{"investigation", id, id}, true
		}
	case "StartReproductionTrial":
		if _, ok := response.(gen.StartReproductionTrial202JSONResponse); ok {
			id := request.(gen.StartReproductionTrialRequestObject).InvestigationId
			return auditEntry{"investigation", id, id}, true
		}
	case "GetManifest":
		if _, ok := response.(gen.GetManifest200JSONResponse); ok {
			id := request.(gen.GetManifestRequestObject).InvestigationId
			return auditEntry{"investigation", id, id}, true
		}
	case "GetReport":
		if _, ok := response.(gen.GetReport200JSONResponse); ok {
			id := request.(gen.GetReportRequestObject).InvestigationId
			return auditEntry{"investigation", id, id}, true
		}
	case "GetCertificatePdf":
		if _, ok := response.(gen.GetCertificatePdf200ApplicationpdfResponse); ok {
			id := request.(gen.GetCertificatePdfRequestObject).InvestigationId
			return auditEntry{"investigation", id, id}, true
		}
	case "ExportRegressionTest":
		if _, ok := response.(gen.ExportRegressionTest200JSONResponse); ok {
			id := request.(gen.ExportRegressionTestRequestObject).InvestigationId
			return auditEntry{"investigation", id, id}, true
		}
	case "ResetDemoSession":
		if _, ok := response.(resetDemoSession204); ok {
			return auditEntry{"demo_session", "", ""}, true
		}
	case "SetMember":
		if _, ok := response.(gen.SetMember200JSONResponse); ok {
			return auditEntry{"membership", request.(gen.SetMemberRequestObject).UserId, ""}, true
		}
	case "RemoveMember":
		if _, ok := response.(gen.RemoveMember204Response); ok {
			return auditEntry{"membership", request.(gen.RemoveMemberRequestObject).UserId, ""}, true
		}
	}
	return auditEntry{}, false
}

// auditMiddleware records audited operations. A sensitive read whose audit row cannot be written is
// refused (fail closed: no unaudited read). A state change has already happened when its row is
// written, so a failed write is logged as an error and the response stands.
func auditMiddleware(pool *pgxpool.Pool, log *slog.Logger) gen.StrictMiddlewareFunc {
	return func(f gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
			response, err := f(ctx, w, r, request)
			if err != nil || pool == nil {
				return response, err
			}
			entry, ok := auditOf(operationID, request, response)
			if !ok {
				return response, nil
			}
			if werr := writeAudit(ctx, pool, operationID, entry); werr != nil {
				if isSensitiveRead(operationID) {
					return nil, werr
				}
				log.Error("audit write failed after the action", "operation", operationID, "error", werr, "request_id", RequestID(ctx))
			}
			return response, nil
		}
	}
}

func isSensitiveRead(operationID string) bool {
	switch operationID {
	case "GetManifest", "GetReport", "GetCertificatePdf", "ExportRegressionTest":
		return true
	}
	return false
}

func writeAudit(ctx context.Context, pool *pgxpool.Pool, operationID string, e auditEntry) error {
	p, _ := auth.FromContext(ctx)
	meta := map[string]string{"request_id": RequestID(ctx), "token_kind": p.Kind}
	if e.investigationID != "" {
		meta["investigation_id"] = e.investigationID
	}
	if s := demoSession(ctx); s != "" {
		meta["demo_session"] = s
	}
	b, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	var project, actor, resource any
	if p.ProjectID != "" {
		project = p.ProjectID
	}
	if p.UserID != "" {
		actor = p.UserID
	}
	if e.resourceID != "" {
		resource = e.resourceID
	}
	if _, err := pool.Exec(ctx, `INSERT INTO audit_events (id, project_id, actor_id, action, resource_type, resource_id, metadata)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, storage.NewID("aud"), project, actor, operationID, e.resourceType, resource, b); err != nil {
		return fmt.Errorf("audit %s: %w", operationID, err)
	}
	return nil
}
