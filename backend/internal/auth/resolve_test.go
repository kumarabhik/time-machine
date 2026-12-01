package auth_test

import (
	"context"
	"errors"
	"testing"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/testdb"
)

// P2-21 step 2 (design §8, §18.2): a user's role is its membership in the organization that owns
// the token's project. No membership there means no role (fail closed), even if the user is an
// admin of another organization; users.role is not consulted. A revoked or unknown token
// resolves to nothing.
func TestResolve_TheRoleComesFromTheMembershipInTheProjectsOrganization(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO organizations (id, name) VALUES ('org_a', 'a'), ('org_b', 'b')`,
		`INSERT INTO projects (id, name, organization_id) VALUES ('prj_a', 'pa', 'org_a'), ('prj_b', 'pb', 'org_b')`,
		`INSERT INTO users (id, email, name, role) VALUES ('usr_a', 'a@x.test', 'A', 'admin'), ('usr_d', 'd@x.test', 'D', 'viewer'),
			('usr_v', 'v@x.test', 'V', 'admin'), ('usr_g', 'g@x.test', 'G', 'guest'), ('usr_n', 'n@x.test', 'N', 'admin')`,
		`INSERT INTO memberships (organization_id, user_id, role, can_create_pr) VALUES
			('org_a', 'usr_a', 'admin', true), ('org_a', 'usr_d', 'developer', false), ('org_a', 'usr_v', 'viewer', false),
			('org_b', 'usr_n', 'admin', true)`,
		`INSERT INTO api_tokens (id, project_id, user_id, kind, token_hash) VALUES
			('t_a', 'prj_a', 'usr_a', 'admin', '` + auth.HashToken("a") + `'),
			('t_d', 'prj_a', 'usr_d', 'admin', '` + auth.HashToken("d") + `'),
			('t_v', 'prj_a', 'usr_v', 'admin', '` + auth.HashToken("v") + `'),
			('t_n', 'prj_a', 'usr_n', 'admin', '` + auth.HashToken("n") + `'),
			('t_g', 'prj_a', 'usr_g', 'guest', '` + auth.HashToken("g") + `'),
			('t_i', 'prj_a', NULL, 'ingest', '` + auth.HashToken("i") + `')`,
		`INSERT INTO api_tokens (id, project_id, user_id, kind, token_hash, revoked_at) VALUES
			('t_r', 'prj_a', 'usr_a', 'admin', '` + auth.HashToken("revoked") + `', now())`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	r := &auth.Resolver{Pool: pool}
	for _, tc := range []struct {
		token string
		role  auth.Role
		pr    bool
	}{
		{"a", auth.RoleAdmin, true},
		{"d", auth.RoleDeveloper, false}, // users.role says viewer: the membership wins
		{"v", auth.RoleViewer, false},    // users.role says admin: ignored
		{"n", "", false},                 // an admin of org_b has no role in org_a's project
		{"g", "", false},
		{"i", "", false},
	} {
		p, err := r.Resolve(ctx, tc.token)
		if err != nil {
			t.Fatalf("%s: %v", tc.token, err)
		}
		if p.Role != tc.role || p.CanCreatePR != tc.pr {
			t.Errorf("token %s: role %q, can_create_pr %v; want %q, %v", tc.token, p.Role, p.CanCreatePR, tc.role, tc.pr)
		}
	}
	for _, token := range []string{"revoked", "unknown", ""} {
		if _, err := r.Resolve(ctx, token); !errors.Is(err, auth.ErrUnknownToken) {
			t.Errorf("token %q: err = %v, want ErrUnknownToken", token, err)
		}
	}
}

// The migration puts every existing project in the default organization and keeps each user's
// existing role there, so an install that had one project keeps working.
func TestMigration_ExistingProjectsAndUsersLandInTheDefaultOrganization(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO projects (id, name) VALUES ('prj_old', 'old')`); err != nil {
		t.Fatalf("a project inserted without an organization: %v", err)
	}
	var org string
	if err := pool.QueryRow(ctx, `SELECT organization_id FROM projects WHERE id = 'prj_old'`).Scan(&org); err != nil || org != "org_default" {
		t.Errorf("organization = %q, %v; want org_default", org, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO memberships (organization_id, user_id, role) VALUES ('org_default', 'usr_missing', 'owner')`); err == nil {
		t.Error("a membership with an unknown role or user was accepted")
	}
}
