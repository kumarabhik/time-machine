package project_test

import (
	"context"
	"testing"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/project"
	"timemachine/backend/internal/testdb"
)

// P2-21: on a fresh install the admin token's user is an admin of the demo project's organization,
// without the PR grant (§18.2: an explicit, separate decision); the guest gets no membership (its
// permissions come from its kind, DEC-063). Bootstrap stays idempotent.
func TestBootstrap_MakesTheAdminAMemberOfTheProjectsOrganization(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	cfg := project.Config{AdminToken: "adm", IngestToken: "ing", GuestToken: "gst"}
	for range 2 {
		if err := project.Bootstrap(ctx, pool, cfg, nil); err != nil {
			t.Fatal(err)
		}
	}
	r := &auth.Resolver{Pool: pool}
	admin, err := r.Resolve(ctx, "adm")
	if err != nil {
		t.Fatal(err)
	}
	if admin.Role != auth.RoleAdmin || admin.CanCreatePR || !auth.Can(admin, auth.PermConfigure) || auth.Can(admin, auth.PermCreatePR) {
		t.Errorf("admin principal = %+v", admin)
	}
	var memberships int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM memberships`).Scan(&memberships); err != nil || memberships != 1 {
		t.Errorf("%d memberships after two bootstraps (%v), want 1 (the admin)", memberships, err)
	}
	guest, err := r.Resolve(ctx, "gst")
	if err != nil {
		t.Fatal(err)
	}
	if guest.Role != "" || !auth.Can(guest, auth.PermStartInvestigation) || auth.Can(guest, auth.PermReviewPatch) {
		t.Errorf("guest principal = %+v", guest)
	}
}
