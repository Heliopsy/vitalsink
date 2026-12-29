package readapi

import (
	"testing"
	"time"
)

// spec: read-api/Rate limit
func TestLimiter(t *testing.T) {
	l := newLimiter()
	now := time.Now()
	a, b := [32]byte{1}, [32]byte{2}
	for i := range Burst {
		if w := l.take(a, now); w != 0 {
			t.Fatalf("request %d waits %s", i, w)
		}
	}
	if w := l.take(a, now); w != refill {
		t.Errorf("after the burst: %s", w)
	}
	if w := l.take(b, now); w != 0 {
		t.Errorf("another token waits %s", w)
	}
	if w := l.take(a, now.Add(refill)); w != 0 {
		t.Errorf("after a refill: %s", w)
	}
	// Full buckets are forgotten, so random tokens cannot fill the memory.
	later := now.Add(time.Hour)
	l.take([32]byte{3}, later)
	if len(l.buckets) != 1 {
		t.Errorf("%d buckets", len(l.buckets))
	}
}
