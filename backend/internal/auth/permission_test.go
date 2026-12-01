package auth

import "testing"

// P2-21 (design §18.2): the permission table. "Create GitHub PR" needs an explicit grant even for
// a developer or an admin. Guests keep DEC-063 (they view and start, in replay only); ingest
// tokens and unknown roles get nothing (fail closed).
func TestCan_FollowsTheDesignPermissionTable(t *testing.T) {
	type row struct {
		name string
		p    Principal
		want map[Permission]bool
	}
	user := func(role Role, grant bool) Principal {
		return Principal{Kind: KindAdmin, UserID: "usr_x", Role: role, CanCreatePR: grant}
	}
	none := map[Permission]bool{}
	rows := []row{
		{"viewer", user(RoleViewer, false), map[Permission]bool{PermView: true}},
		{"viewer with the PR grant", user(RoleViewer, true), map[Permission]bool{PermView: true}},
		{"developer", user(RoleDeveloper, false), map[Permission]bool{PermView: true, PermStartInvestigation: true, PermReviewPatch: true}},
		{"developer with the PR grant", user(RoleDeveloper, true), map[Permission]bool{PermView: true, PermStartInvestigation: true, PermReviewPatch: true, PermCreatePR: true}},
		{"admin", user(RoleAdmin, false), map[Permission]bool{PermView: true, PermStartInvestigation: true, PermReviewPatch: true, PermConfigure: true}},
		{"admin with the PR grant", user(RoleAdmin, true), map[Permission]bool{PermView: true, PermStartInvestigation: true, PermReviewPatch: true, PermCreatePR: true, PermConfigure: true}},
		{"guest", Principal{Kind: KindGuest, UserID: "usr_guest", Role: RoleViewer}, map[Permission]bool{PermView: true, PermStartInvestigation: true}},
		{"guest that claims admin", Principal{Kind: KindGuest, UserID: "usr_guest", Role: RoleAdmin, CanCreatePR: true}, map[Permission]bool{PermView: true, PermStartInvestigation: true}},
		{"ingest token", Principal{Kind: KindIngest, Role: RoleAdmin}, none},
		{"unknown role", user("owner", true), none},
		{"empty role", user("", false), none},
		{"no principal", Principal{}, none},
	}
	for _, r := range rows {
		for _, perm := range AllPermissions {
			if got := Can(r.p, perm); got != r.want[perm] {
				t.Errorf("%s: Can(%s) = %v, want %v", r.name, perm, got, r.want[perm])
			}
		}
	}
	if Can(user(RoleAdmin, true), "delete_everything") {
		t.Error("an unknown permission is never granted")
	}
	if len(AllPermissions) != 5 {
		t.Errorf("AllPermissions = %v, want the 5 rows of §18.2", AllPermissions)
	}
}
