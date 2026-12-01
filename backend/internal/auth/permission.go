package auth

// Role is a user's role in the organization that owns the project (design §18.2, P2-21).
type Role string

// Roles from the §18.2 table.
const (
	RoleViewer    Role = "viewer"
	RoleDeveloper Role = "developer"
	RoleAdmin     Role = "admin"
)

// Permission is one row of the §18.2 table.
type Permission string

// Permissions, one per §18.2 row.
const (
	PermView               Permission = "view"                // view authorized incidents and approved logs
	PermStartInvestigation Permission = "start_investigation" // start an investigation or request an experiment
	PermReviewPatch        Permission = "review_patch"        // review a candidate patch
	PermCreatePR           Permission = "create_pr"           // create a GitHub PR: developer or admin with an explicit grant
	PermConfigure          Permission = "configure"           // configure integrations and retention
)

// AllPermissions lists every permission.
var AllPermissions = []Permission{PermView, PermStartInvestigation, PermReviewPatch, PermCreatePR, PermConfigure}

var rolePermissions = map[Role]map[Permission]bool{
	RoleViewer:    {PermView: true},
	RoleDeveloper: {PermView: true, PermStartInvestigation: true, PermReviewPatch: true, PermCreatePR: true},
	RoleAdmin:     {PermView: true, PermStartInvestigation: true, PermReviewPatch: true, PermCreatePR: true, PermConfigure: true},
}

// guestPermissions: a guest views and starts investigations, in replay mode only (DEC-063).
var guestPermissions = map[Permission]bool{PermView: true, PermStartInvestigation: true}

// Can reports whether p holds perm. Ingest tokens, unknown roles and unknown permissions hold
// nothing (fail closed). PermCreatePR also needs the principal's explicit grant (§18.2: "with
// explicit permission"). A guest's role is ignored: guests get the guest set only.
func Can(p Principal, perm Permission) bool {
	switch p.Kind {
	case KindGuest:
		return guestPermissions[perm]
	case KindAdmin:
	default:
		return false
	}
	if !rolePermissions[p.Role][perm] {
		return false
	}
	if perm == PermCreatePR {
		return p.CanCreatePR
	}
	return true
}
