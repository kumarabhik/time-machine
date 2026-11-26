package artifact

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// ERR-034: on Windows, two writers renaming identical content onto the same content-addressed
// path can get "Access is denied" from the loser's rename. Publishing the same bytes is
// idempotent, so every writer must succeed and the file must hold those bytes.
func TestWriteAtomicConcurrentSameContent(t *testing.T) {
	data := []byte(`{"snapshot":"same content from every writer"}`)
	for round := 0; round < 40; round++ {
		path := filepath.Join(t.TempDir(), "sha256", "ab", "cdef")
		var wg sync.WaitGroup
		errs := make(chan error, 16)
		start := make(chan struct{})
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs <- writeAtomic(path, data)
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("round %d: concurrent publish of identical content failed: %v", round, err)
			}
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("round %d: published %q (%v)", round, got, err)
		}
	}
}

// A destination that holds different bytes is never accepted as "already published".
func TestPublishedMatches(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blob")
	if err := os.WriteFile(path, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if publishedMatches(path, []byte("mine")) {
		t.Fatal("different bytes accepted")
	}
	if !publishedMatches(path, []byte("other")) {
		t.Fatal("identical bytes refused")
	}
	if publishedMatches(filepath.Join(t.TempDir(), "absent"), []byte("x")) {
		t.Fatal("missing file accepted")
	}
}
