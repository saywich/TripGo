package resilience

import (
	"sync"
	"time"
)

type Bucket struct {
	mu                     sync.Mutex
	last                   time.Time
	tokens, rate, capacity float64
}

func NewBucket(rate float64, burst int) *Bucket {
	return &Bucket{last: time.Now(), tokens: float64(burst), rate: rate, capacity: float64(burst)}
}

func (b *Bucket) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	b.tokens = min(b.capacity, b.tokens+now.Sub(b.last).Seconds()*b.rate)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
