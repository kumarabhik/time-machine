package tmsdk

import (
	"testing"
	"time"
)

func TestJitter_StaysWithinHalfToOneAndAHalf(t *testing.T) {
	d := 200 * time.Millisecond
	for range 10000 {
		j := jitter(d)
		if j < d/2 || j > d/2+d {
			t.Fatalf("jitter(%v) = %v, outside [%v, %v]", d, j, d/2, d/2+d)
		}
	}
	if jitter(0) != 0 {
		t.Fatal("jitter(0) must be 0")
	}
}
