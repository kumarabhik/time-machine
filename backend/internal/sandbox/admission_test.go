package sandbox

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAdmissionPerInvestigationCap(t *testing.T) {
	a := NewAdmission(10, 2)
	ctx := context.Background()
	r1, err := a.Acquire(ctx, "inv1")
	if err != nil {
		t.Fatal(err)
	}
	r2, err := a.Acquire(ctx, "inv1")
	if err != nil {
		t.Fatal(err)
	}
	// A third sandbox for the same investigation waits...
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := a.Acquire(short, "inv1"); !errors.Is(err, ErrAdmission) {
		t.Fatalf("third acquire err = %v, want ErrAdmission", err)
	}
	// ...but another investigation is admitted.
	r3, err := a.Acquire(ctx, "inv2")
	if err != nil {
		t.Fatal(err)
	}
	// Releasing one lets a waiter in.
	got := make(chan error, 1)
	go func() {
		r, err := a.Acquire(ctx, "inv1")
		if err == nil {
			r()
		}
		got <- err
	}()
	time.Sleep(20 * time.Millisecond)
	r1()
	select {
	case err := <-got:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter not admitted after release")
	}
	r2()
	r3()
	if g, per := a.InUse("inv1"); g != 0 || per != 0 {
		t.Fatalf("in use after release: global=%d inv=%d", g, per)
	}
}

func TestAdmissionGlobalCap(t *testing.T) {
	a := NewAdmission(2, 2)
	ctx := context.Background()
	r1, _ := a.Acquire(ctx, "a")
	r2, _ := a.Acquire(ctx, "b")
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := a.Acquire(short, "c"); !errors.Is(err, ErrAdmission) {
		t.Fatalf("over global cap: err = %v", err)
	}
	r1()
	r2()
}

func TestAdmissionReleaseIsIdempotent(t *testing.T) {
	a := NewAdmission(1, 1)
	r, _ := a.Acquire(context.Background(), "x")
	r()
	r()
	if g, _ := a.InUse("x"); g != 0 {
		t.Fatalf("double release went negative or stuck: %d", g)
	}
	if _, err := a.Acquire(context.Background(), ""); err == nil {
		t.Fatal("empty investigation id admitted")
	}
}

// Under load, the caps hold at every instant.
func TestAdmissionNeverExceedsCaps(t *testing.T) {
	a := NewAdmission(3, 2)
	var global, perA atomic.Int32
	var maxG, maxA atomic.Int32
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			inv := "b"
			if i%2 == 0 {
				inv = "a"
			}
			r, err := a.Acquire(context.Background(), inv)
			if err != nil {
				t.Error(err)
				return
			}
			g := global.Add(1)
			for {
				m := maxG.Load()
				if g <= m || maxG.CompareAndSwap(m, g) {
					break
				}
			}
			if inv == "a" {
				p := perA.Add(1)
				for {
					m := maxA.Load()
					if p <= m || maxA.CompareAndSwap(m, p) {
						break
					}
				}
			}
			time.Sleep(time.Millisecond)
			// Bookkeeping ends before the slot is released, or the next holder overlaps it.
			if inv == "a" {
				perA.Add(-1)
			}
			global.Add(-1)
			r()
		}()
	}
	wg.Wait()
	if maxG.Load() > 3 || maxA.Load() > 2 {
		t.Fatalf("caps exceeded: global peak %d, inv peak %d", maxG.Load(), maxA.Load())
	}
}
