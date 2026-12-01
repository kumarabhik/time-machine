package auth_test

import (
	"context"
	"errors"
	"testing"

	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/testdb"
)

// P2-21: a resolved principal carries its role, so auth.Can can decide. Until memberships exist the
// role is the user's own (users.role); a revoked token and an unknown token resolve to nothing.
func TestResolve_CarriesTheRole(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	for _, s := range []string{
		`INSERT INTO projects (id, name) VALUES ('prj_1', 'p')`,
		`INSERT INTO users (id, email, name, role) VALUES ('usr_a', 'a@x.test', 'A', 'admin'), ('usr_d', 'd@x.test', 'D', 'developer'),
			('usr_v', 'v@x.test', 'V', 'viewer'), ('usr_g', 'g@x.test', 'G', 'guest')`,
		`INSERT INTO api_tokens (id, project_id, user_id, kind, token_hash) VALUES
			('t_a', 'prj_1', 'usr_a', 'admin', '` + auth.HashToken("a") + `'),
			('t_d', 'prj_1', 'usr_d', 'admin', '` + auth.HashToken("d") + `'),
			('t_v', 'prj_1', 'usr_v', 'admin', '` + auth.HashToken("v") + `'),
			('t_g', 'prj_1', 'usr_g', 'guest', '` + auth.HashToken("g") + `'),
			('t_i', 'prj_1', NULL, 'ingest', '` + auth.HashToken("i") + `')`,
		`INSERT INTO api_tokens (id, project_id, user_id, kind, token_hash, revoked_at) VALUES
			('t_r', 'prj_1', 'usr_a', 'admin', '` + auth.HashToken("revoked") + `', now())`,
	} {
		if _, err := pool.Exec(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	r := &auth.Resolver{Pool: pool}
	for token, want := range map[string]auth.Role{"a": auth.RoleAdmin, "d": auth.RoleDeveloper, "v": auth.RoleViewer, "g": "", "i": ""} {
		p, err := r.Resolve(ctx, token)
		if err != nil {
			t.Fatalf("%s: %v", token, err)
		}
		if p.Role != want || p.CanCreatePR {
			t.Errorf("token %s: role %q, can_create_pr %v; want %q, false", token, p.Role, p.CanCreatePR, want)
		}
	}
	for _, token := range []string{"revoked", "unknown", ""} {
		if _, err := r.Resolve(ctx, token); !errors.Is(err, auth.ErrUnknownToken) {
			t.Errorf("token %q: err = %v, want ErrUnknownToken", token, err)
		}
	}
}
