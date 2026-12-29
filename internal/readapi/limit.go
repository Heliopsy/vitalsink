package readapi

import (
	"sync"
	"time"
)

// Burst requests may come at once, then one every refill.
const (
	Burst  = 60
	refill = time.Second
)

// limiter is a token bucket per hash of the presented token. It lives in memory, so each
// copy of the service counts on its own. Keys are hashes: the map must not hold tokens.
type limiter struct {
	mu      sync.Mutex
	buckets map[[32]byte]*bucket
	swept   time.Time
}

type bucket struct {
	left float64
	at   time.Time
}

func newLimiter() *limiter { return &limiter{buckets: map[[32]byte]*bucket{}} }

// take returns 0 if the request may go on, otherwise how long to wait.
func (l *limiter) take(key [32]byte, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	// A full bucket is the same as none, so old ones can go. Otherwise random tokens would
	// fill the memory.
	if now.Sub(l.swept) > time.Minute {
		for k, b := range l.buckets {
			if now.Sub(b.at) > Burst*refill {
				delete(l.buckets, k)
			}
		}
		l.swept = now
	}
	b := l.buckets[key]
	if b == nil {
		b = &bucket{left: Burst, at: now}
		l.buckets[key] = b
	}
	b.left = min(Burst, b.left+float64(now.Sub(b.at))/float64(refill))
	b.at = now
	if b.left < 1 {
		return time.Duration((1 - b.left) * float64(refill))
	}
	b.left--
	return 0
}
