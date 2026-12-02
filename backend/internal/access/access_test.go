package access_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"timemachine/backend/internal/access"
	"timemachine/backend/internal/auth"
	"timemachine/backend/internal/testdb"
)

// Two admins demoting each other at the same moment: at most one change wins, so the
// organization always keeps an admin (the advisory lock per organization).
func TestConcurrentDemotionsKeepAnAdmin(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	for range 40 {
		if _, err := pool.Exec(ctx, `DELETE FROM memberships; DELETE FROM users`); err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{
			`INSERT INTO users (id, email, name, role) VALUES ('usr_1', '1@x.test', '1', 'admin'), ('usr_2', '2@x.test', '2', 'admin')`,
			`INSERT INTO memberships (organization_id, user_id, role) VALUES ('org_default', 'usr_1', 'admin'), ('org_default', 'usr_2', 'admin')`,
		} {
			if _, err := pool.Exec(ctx, s); err != nil {
				t.Fatal(err)
			}
		}
		svc := &access.Service{Pool: pool}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for i, user := range []string{"usr_1", "usr_2"} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if i == 0 {
					_, errs[i] = svc.Set(ctx, "org_default", user, auth.RoleViewer, false)
				} else {
					errs[i] = svc.Remove(ctx, "org_default", user)
				}
			}()
		}
		close(start)
		wg.Wait()
		var admins int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM memberships WHERE role = 'admin'`).Scan(&admins); err != nil {
			t.Fatal(err)
		}
		lost := 0
		for _, err := range errs {
			if errors.Is(err, access.ErrLastAdmin) {
				lost++
			} else if err != nil {
				t.Fatal(err)
			}
		}
		if admins != 1 || lost != 1 {
			t.Fatalf("admins left %d, refused changes %d; want 1 and 1", admins, lost)
		}
	}
}
