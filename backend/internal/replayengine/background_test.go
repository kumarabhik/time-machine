package replayengine

import (
	"errors"
	"testing"
)

func TestBackgroundCollectsErrors(t *testing.T) {
	var seen []error
	b := &Background{OnError: func(err error) { seen = append(seen, err) }}
	boom := errors.New("boom")
	b.Go(func() error { return nil })
	b.Go(func() error { return boom })
	if err := b.Wait(); !errors.Is(err, boom) {
		t.Fatalf("Wait = %v, want boom", err)
	}
	if len(seen) != 1 {
		t.Fatalf("OnError saw %d errors", len(seen))
	}
	if err := b.Wait(); err != nil {
		t.Fatalf("errors not cleared: %v", err)
	}
}
