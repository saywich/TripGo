package cache

import (
	"container/list"
	"context"
	"errors"
	"hash/maphash"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/saywich/tripgo/internal/domain/trip"
)

type (
	Loader func(context.Context, trip.ID) (trip.Trip, error)
	Cache  struct {
		shards              []shard
		seed                maphash.Seed
		ttl                 time.Duration
		load                Loader
		requests, evictions metric.Int64Counter
		size                metric.Int64UpDownCounter
	}
)

type shard struct {
	sync.Mutex
	capacity int
	items    map[trip.ID]*list.Element
	lru      list.List
	loading  map[trip.ID]*flight
}
type entry struct {
	id      trip.ID
	value   trip.Trip
	expires time.Time
}
type flight struct {
	done  chan struct{}
	value trip.Trip
	err   error
}

func New(count, limit int, ttl time.Duration, load Loader, meter metric.Meter) (*Cache, error) {
	if count < 1 || limit < count || ttl <= 0 {
		return nil, errors.New("invalid cache settings")
	}
	requests, e1 := meter.Int64Counter("tripgo.cache.requests")
	evictions, e2 := meter.Int64Counter("tripgo.cache.evictions")
	size, e3 := meter.Int64UpDownCounter("tripgo.cache.size")
	if err := errors.Join(e1, e2, e3); err != nil {
		return nil, err
	}
	c := &Cache{seed: maphash.MakeSeed(), ttl: ttl, load: load, shards: make([]shard, count), requests: requests, evictions: evictions, size: size}
	for i := range c.shards {
		s := &c.shards[i]
		s.capacity = limit / count
		if i < limit%count {
			s.capacity++
		}
		s.items = make(map[trip.ID]*list.Element)
		s.loading = make(map[trip.ID]*flight)
	}
	return c, nil
}

func (c *Cache) shard(id trip.ID) *shard {
	return &c.shards[maphash.Bytes(c.seed, id[:])%uint64(len(c.shards))]
}

func (c *Cache) remove(ctx context.Context, s *shard, e *list.Element, reason string) {
	delete(s.items, s.lru.Remove(e).(entry).id)
	c.size.Add(ctx, -1)
	c.evictions.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", reason)))
}

func (c *Cache) Invalidate(ctx context.Context, id trip.ID) {
	s := c.shard(id)
	s.Lock()
	defer s.Unlock()
	delete(s.loading, id)
	if e := s.items[id]; e != nil {
		c.remove(ctx, s, e, "invalidated")
	}
}

func (c *Cache) SearchByID(ctx context.Context, id trip.ID) (trip.Trip, error) {
	if err := ctx.Err(); err != nil {
		return trip.Trip{}, err
	}
	s := c.shard(id)
	s.Lock()
	if e := s.items[id]; e != nil {
		v := e.Value.(entry)
		if time.Now().Before(v.expires) {
			s.lru.MoveToFront(e)
			s.Unlock()
			c.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "hit")))
			return v.value, nil
		}
		c.remove(ctx, s, e, "expired")
	}
	c.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "miss")))
	if f := s.loading[id]; f != nil {
		s.Unlock()
		select {
		case <-ctx.Done():
			return trip.Trip{}, ctx.Err()
		case <-f.done:
			return f.value, f.err
		}
	}
	f := &flight{done: make(chan struct{})}
	s.loading[id] = f
	s.Unlock()

	f.value, f.err = c.load(ctx, id)
	s.Lock()
	defer s.Unlock()
	defer close(f.done)
	// An intervening commit detaches this flight. Never overwrite a newer read.
	if s.loading[id] == f {
		delete(s.loading, id)
		if f.err == nil {
			if s.lru.Len() == s.capacity {
				c.remove(ctx, s, s.lru.Back(), "capacity")
			}
			s.items[id] = s.lru.PushFront(entry{id, f.value, time.Now().Add(c.ttl)})
			c.size.Add(ctx, 1)
		}
	}
	return f.value, f.err
}

func (c *Cache) Run(ctx context.Context) {
	ticker := time.NewTicker(c.ttl)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			for i := range c.shards {
				s := &c.shards[i]
				s.Lock()
				for _, e := range s.items {
					if !now.Before(e.Value.(entry).expires) {
						c.remove(ctx, s, e, "expired")
					}
				}
				s.Unlock()
			}
		}
	}
}
