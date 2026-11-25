package artifact_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"timemachine/backend/internal/artifact"
	"timemachine/backend/internal/testdb"
)

func newStore(t *testing.T) *artifact.Store {
	t.Helper()
	pool := testdb.New(t)
	if _, err := pool.Exec(context.Background(), `INSERT INTO projects (id, name) VALUES ('prj_demo', 'demo')`); err != nil {
		t.Fatal(err)
	}
	return &artifact.Store{Pool: pool, Dir: t.TempDir()}
}

func TestStore_PutGetRoundTripAndDedupe(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	a, err := s.Put(ctx, "prj_demo", "application/json", []byte(`{"x":1}`))
	if err != nil || !strings.HasPrefix(a.ContentHash, "sha256:") {
		t.Fatalf("put: %+v %v", a, err)
	}
	again, err := s.Put(ctx, "prj_demo", "application/json", []byte(`{"x":1}`))
	if err != nil || again.ID != a.ID {
		t.Fatalf("identical content must dedupe to the same artifact: %v vs %v (%v)", again.ID, a.ID, err)
	}
	got, data, err := s.Get(ctx, "prj_demo", a.ID)
	if err != nil || string(data) != `{"x":1}` || got.SizeBytes != 7 {
		t.Fatalf("get: %+v %q %v", got, data, err)
	}
	if _, _, err := s.Get(ctx, "prj_other", a.ID); !errors.Is(err, artifact.ErrNotFound) {
		t.Fatalf("cross-project read: %v, want ErrNotFound", err)
	}
}

// J19 / S16: tampered or missing evidence fails closed.
func TestStore_TamperedOrMissingBlobFailsClosed(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	a, _ := s.Put(ctx, "prj_demo", "text/plain", []byte("original evidence"))
	path := filepath.Join(s.Dir, "sha256", a.ContentHash[7:9], a.ContentHash[9:])
	if err := os.WriteFile(path, []byte("tampered evidence"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, data, err := s.Get(ctx, "prj_demo", a.ID); !errors.Is(err, artifact.ErrDigestMismatch) || data != nil {
		t.Fatalf("tampered blob: data=%q err=%v, want ErrDigestMismatch and no data", data, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get(ctx, "prj_demo", a.ID); !errors.Is(err, artifact.ErrDigestMismatch) {
		t.Fatalf("missing blob: %v, want ErrDigestMismatch", err)
	}
}

// S09: an artifact pinned by a queued investigation cannot expire under it.
func TestStore_PinnedArtifactsCannotExpire(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	a, _ := s.Put(ctx, "prj_demo", "text/plain", []byte("request body"))
	if err := s.Pin(ctx, a.ID, "investigation", "inv_1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Expire(ctx, "prj_demo", a.ID); !errors.Is(err, artifact.ErrPinned) {
		t.Fatalf("expire pinned: %v, want ErrPinned", err)
	}
	if _, _, err := s.Get(ctx, "prj_demo", a.ID); err != nil {
		t.Fatalf("still readable while pinned: %v", err)
	}
	if err := s.Unpin(ctx, a.ID, "investigation", "inv_1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Expire(ctx, "prj_demo", a.ID); err != nil {
		t.Fatalf("expire unpinned: %v", err)
	}
	if _, _, err := s.Get(ctx, "prj_demo", a.ID); !errors.Is(err, artifact.ErrUnavailable) {
		t.Fatalf("read after expiry: %v, want ErrUnavailable", err)
	}
}

func TestStore_RejectsOversizedBlobs(t *testing.T) {
	s := newStore(t)
	if _, err := s.Put(context.Background(), "prj_demo", "x", make([]byte, artifact.MaxBlobBytes+1)); !errors.Is(err, artifact.ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}
