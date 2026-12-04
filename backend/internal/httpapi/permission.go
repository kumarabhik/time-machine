package httpapi

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"unicode"

	"timemachine/backend/internal/api/gen"
	"timemachine/backend/internal/auth"
)

// permNone marks an operation that needs no permission: health (no token) and the ingest routes,
// whose ingest token the contract's security scheme already checks.
const permNone auth.Permission = ""

// operationPermissions is the §18.2 table applied to every operation (P2-21). An operation that is
// not listed is refused for everyone (fail closed); TestEveryOperationHasARequiredPermission makes
// each new operation take a decision.
var operationPermissions = map[string]auth.Permission{
	"GetHealth":          permNone,
	"IngestEvents":       permNone,
	"RegisterDeployment": permNone,

	"GetTimeline": auth.PermView, "ListIncidents": auth.PermView, "GetIncident": auth.PermView,
	"GetIncidentEvents": auth.PermView, "GetInvestigation": auth.PermView, "GetManifest": auth.PermView,
	"GetFeasibility": auth.PermView, "StreamInvestigationEvents": auth.PermView, "ListPatches": auth.PermView,
	"GetResults": auth.PermView, "GetTrial": auth.PermView, "GetReport": auth.PermView,
	"GetCertificatePdf": auth.PermView, "ExportRegressionTest": auth.PermView, "ListBranches": auth.PermView,
	"GetDemoStatus": auth.PermView, "ResetDemoSession": auth.PermView,

	// "Start investigation / request experiment" (§18.2): starting, steering and stopping one.
	"StartInvestigation": auth.PermStartInvestigation, "SubmitContext": auth.PermStartInvestigation,
	"CancelInvestigation": auth.PermStartInvestigation, "CreateBranch": auth.PermStartInvestigation,

	// Who am I: any authenticated user or guest; the contract's security scheme keeps ingest out.
	"GetMe": permNone,
	// "Configure integration and retention" (§18.2): the organization's members.
	"ListMembers": auth.PermConfigure, "SetMember": auth.PermConfigure, "RemoveMember": auth.PermConfigure,

	// GitHub (Claude Code CB1, P2-15, P2-04). The webhook is authenticated by its HMAC signature
	// and served ahead of this router (cmd/api mountWebhook); "Create GitHub PR" needs the grant.
	"ReceiveGithubWebhook": permNone,
	"CreatePullRequest":    auth.PermCreatePR,

	// Git bisect (Claude Code CB2, P2-03): starting one requests experiments ("request experiment",
	// §18.2); reading it is viewing.
	"StartBisect": auth.PermStartInvestigation,
	"GetBisect":   auth.PermView,

	// Human jury (Claude Code CB3, P2-05): a decision on a patch is "review candidate patch" (§18.2:
	// developer and admin; viewers and guests cannot); reading the record is viewing.
	"RecordJuryAction": auth.PermReviewPatch,
	"GetJury":          auth.PermView,
	"VerifyLedger":     auth.PermView,
	"AnchorLedger":     auth.PermConfigure,

	// Evaluation dashboard (Claude Code CB5, P2-19): read-only metrics of the caller's project.
	"GetEvaluation": auth.PermView,

	// Explorer (Claude Code CB6 P2-12, CB7 P2-16): read-only views of the caller's project.
	"GetDependencyGraph": auth.PermView, "ListTraces": auth.PermView, "GetTrace": auth.PermView,

	// Automatic investigation status (Claude Code CB8, P2-14): read-only; configured on the server.
	"GetAutoInvestigation": auth.PermView,

	// Reproduction trials (P2-08): repeating the baseline is requesting experiments (§18.2).
	"StartReproductionTrial": auth.PermStartInvestigation,
	"ListReproductionTrials": auth.PermView,
	// Mutation runs (P2-09): running tests against mutants is requesting experiments (18.2).
	"StartMutationRun": auth.PermStartInvestigation,
	"ListMutationRuns": auth.PermView,
}

// OperationPermissions returns a copy of the table (tests).
func OperationPermissions() map[string]auth.Permission {
	out := make(map[string]auth.Permission, len(operationPermissions))
	for k, v := range operationPermissions {
		out[k] = v
	}
	return out
}

// Operations lists every operation of the contract, by the name the generated server uses.
func Operations() []string {
	spec, err := gen.GetSwagger()
	if err != nil {
		return nil
	}
	var out []string
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if op.OperationID == "" {
				continue
			}
			r := []rune(op.OperationID)
			r[0] = unicode.ToUpper(r[0])
			out = append(out, string(r))
		}
	}
	sort.Strings(out)
	return out
}

// errForbidden is a permission refusal; the router writes it as 403 FORBIDDEN.
var errForbidden = errors.New("forbidden")

// requirePermission refuses an operation the caller's role does not allow (design §18.2).
func requirePermission(f gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		perm, ok := operationPermissions[operationID]
		if !ok {
			return nil, errForbidden
		}
		if perm != permNone {
			p, _ := auth.FromContext(ctx)
			if !auth.Can(p, perm) {
				return nil, errForbidden
			}
		}
		return f(ctx, w, r, request)
	}
}
