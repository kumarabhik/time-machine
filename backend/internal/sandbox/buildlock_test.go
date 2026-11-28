package sandbox

import (
	"context"
	"errors"
	"testing"
	"time"
)

// ERR-045: two slots that need the same new image must not compile it twice at once. The second
// waits for the first and then finds the image cached.
func TestBuildLocksSerializeOneTag(t *testing.T) {
	var b BuildLocks
	ctx := context.Background()
	unlock, err := b.Lock(ctx, "tm-app:a")
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan struct{})
	go func() {
		u, err := b.Lock(ctx, "tm-app:a")
		if err != nil {
			t.Error(err)
			return
		}
		close(got)
		u()
	}()
	select {
	case <-got:
		t.Fatal("a second build of the same tag started while the first held it")
	case <-time.After(50 * time.Millisecond):
	}
	unlock()
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("the second build never started after the first finished")
	}
}

func TestBuildLocksLetOtherTagsRun(t *testing.T) {
	var b BuildLocks
	ctx := context.Background()
	ua, err := b.Lock(ctx, "tm-app:a")
	if err != nil {
		t.Fatal(err)
	}
	defer ua()
	done := make(chan error, 1)
	go func() {
		ub, err := b.Lock(ctx, "tm-app:b")
		if err == nil {
			ub()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a different tag waited for an unrelated build")
	}
}

func TestBuildLocksWaitEndsWithTheContext(t *testing.T) {
	var b BuildLocks
	unlock, err := b.Lock(context.Background(), "tm-app:a")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := b.Lock(ctx, "tm-app:a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the context's deadline", err)
	}
	// unlocking twice is harmless and the tag is free again afterwards
	unlock()
	unlock()
	u, err := b.Lock(context.Background(), "tm-app:a")
	if err != nil {
		t.Fatal(err)
	}
	u()
}
