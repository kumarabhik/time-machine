package sandbox

import (
	"context"
	"sync"
)

// BuildLocks lets one build per image tag run at a time (ERR-045). When two slots need the same
// new candidate image, the second waits; EnsureImage then finds the image the first built. The
// zero value is ready to use; it must not be copied after first use.
type BuildLocks struct {
	mu   sync.Mutex
	held map[string]chan struct{}
}

// Lock waits until no other build holds tag, or until ctx ends. The returned unlock is safe to
// call more than once.
func (b *BuildLocks) Lock(ctx context.Context, tag string) (unlock func(), err error) {
	for {
		b.mu.Lock()
		if b.held == nil {
			b.held = map[string]chan struct{}{}
		}
		wait, busy := b.held[tag]
		if !busy {
			done := make(chan struct{})
			b.held[tag] = done
			b.mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					b.mu.Lock()
					delete(b.held, tag)
					b.mu.Unlock()
					close(done)
				})
			}, nil
		}
		b.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
