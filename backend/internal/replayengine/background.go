package replayengine

import (
	"errors"
	"sync"
)

// Background runs replay teardown off the caller's critical path (S08b). Errors are kept, never
// dropped: Wait returns them, and OnError (if set) sees each one as it happens.
type Background struct {
	OnError func(error)

	wg   sync.WaitGroup
	mu   sync.Mutex
	errs []error
}

// Go runs fn in the background.
func (b *Background) Go(fn func() error) {
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		if err := fn(); err != nil {
			b.mu.Lock()
			b.errs = append(b.errs, err)
			b.mu.Unlock()
			if b.OnError != nil {
				b.OnError(err)
			}
		}
	}()
}

// Wait blocks until every teardown has finished and returns their errors (then clears them).
func (b *Background) Wait() error {
	b.wg.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()
	err := errors.Join(b.errs...)
	b.errs = nil
	return err
}
