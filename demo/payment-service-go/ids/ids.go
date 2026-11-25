// Package ids generates resource IDs from a seeded RNG so replays are deterministic (§32.3).
package ids

import (
	"fmt"
	"math/rand/v2"
	"sync"
)

// Generator produces IDs like "pay_1a2b3c4d5e6f". Safe for concurrent use.
type Generator struct {
	mu  sync.Mutex
	rng *rand.Rand
}

// New returns a generator seeded with seed; the same seed yields the same ID sequence.
func New(seed uint64) *Generator {
	return &Generator{rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}

// Next returns a new ID with the given prefix.
func (g *Generator) Next(prefix string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return fmt.Sprintf("%s_%012x", prefix, g.rng.Uint64()&0xffffffffffff)
}
