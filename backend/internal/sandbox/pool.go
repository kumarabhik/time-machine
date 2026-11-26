package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ClonePool keeps a few fresh template clones ready (review F-6, roadmap S08), so a case does
// not wait for CREATE DATABASE. Each clone is handed out exactly once and dropped after use by
// its taker: the fresh-clone-per-case-and-repeat rule (§33.6) is unchanged, only its timing.
type ClonePool struct {
	Cloner *Cloner
	Size   int
	// Tag is the owner tag (OwnerTag) in front of clone names; set it before Start so the
	// owner's reaper recognises the clones.
	Tag string

	id      string // per pool instance; a new worker never claims an old pool's clones
	ready   chan Clone
	seq     atomic.Int64
	cancel  context.CancelFunc
	done    chan struct{}
	mu      sync.Mutex
	lastErr error
}

// NewClonePool returns a pool; call Start to begin filling it.
func NewClonePool(c *Cloner, size int) *ClonePool {
	size = max(size, 1)
	return &ClonePool{Cloner: c, Size: size, id: "pool" + randomHex(4), ready: make(chan Clone, size)}
}

// Start fills the pool in the background until Close.
func (p *ClonePool) Start(ctx context.Context) {
	ctx, p.cancel = context.WithCancel(ctx)
	p.done = make(chan struct{})
	go p.fill(ctx)
}

func (p *ClonePool) fill(ctx context.Context) {
	defer close(p.done)
	for {
		cl, err := p.Cloner.New(ctx, p.nextName())
		if err != nil {
			p.mu.Lock()
			p.lastErr = err
			p.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second): // the server is struggling: back off, don't spin
				continue
			}
		}
		select {
		case p.ready <- cl:
		case <-ctx.Done():
			_ = p.Cloner.Drop(context.WithoutCancel(ctx), cl)
			return
		}
	}
}

// nextName is <pool id>n<seq>; the clone is run_<name>_g0, the shape the reaper parses.
func (p *ClonePool) nextName() string {
	name := p.Prefix() + strconv.FormatInt(p.seq.Add(1), 10) + "_g0"
	if p.Tag != "" {
		name = p.Tag + "_" + name
	}
	return name
}

// Get returns a pre-warmed clone if one is ready (warm == true), otherwise creates one now.
// The caller owns the clone and must Drop it.
func (p *ClonePool) Get(ctx context.Context) (cl Clone, warm bool, err error) {
	select {
	case cl := <-p.ready:
		return cl, true, nil
	default:
	}
	cl, err = p.Cloner.New(ctx, p.nextName())
	return cl, false, err
}

// Owns reports whether a run reference belongs to this pool; the reaper's active() must keep
// these while the pool is alive.
func (p *ClonePool) Owns(ref RunRef) bool {
	return strings.HasPrefix(ref.RunID, p.Prefix())
}

// LastError is the most recent fill failure (nil when filling works).
func (p *ClonePool) LastError() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastErr
}

// Close stops filling and drops every clone still waiting in the pool.
func (p *ClonePool) Close(ctx context.Context) error {
	if p.cancel == nil {
		return nil
	}
	p.cancel()
	select {
	case <-p.done:
	case <-ctx.Done():
		return fmt.Errorf("clone pool: close: %w", ctx.Err())
	}
	var errs []error
	for {
		select {
		case cl := <-p.ready:
			if err := p.Cloner.Drop(ctx, cl); err != nil {
				errs = append(errs, err)
			}
		default:
			return errors.Join(errs...)
		}
	}
}

// Prefix is the run-ID prefix of this pool's clones (their databases are run_<prefix>...).
func (p *ClonePool) Prefix() string { return p.id + "n" }
