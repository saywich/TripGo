package config

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/saywich/tripgo/internal/infra/resilience"
)

type Resilience struct {
	Failures, Successes    int
	Pause                  time.Duration
	Retry                  resilience.Policy
	RPS                    float64
	Burst, Shards, Entries int
	TTL                    time.Duration
}

func parseResilience() (Resilience, error) {
	var c Resilience
	for _, o := range []struct {
		name, def string
		dst       *int
	}{
		{"PUSH_RETRY_MAX_ATTEMPTS", "3", &c.Retry.Attempts},
		{"PUSH_RATE_LIMIT_BURST", "4", &c.Burst},
		{"PUSH_BREAKER_FAILURES", "5", &c.Failures},
		{"PUSH_BREAKER_SUCCESSES", "2", &c.Successes},
		{"CACHE_SHARDS", "16", &c.Shards},
		{"CACHE_MAX_ENTRIES", "10000", &c.Entries},
	} {
		v, err := strconv.Atoi(envOr(o.name, o.def))
		if err != nil || v <= 0 {
			return c, fmt.Errorf("%s must be a positive integer", o.name)
		}
		*o.dst = v
	}
	for _, o := range []struct {
		name, def string
		dst       *time.Duration
	}{
		{"PUSH_BACKOFF_INITIAL", "100ms", &c.Retry.Initial},
		{"PUSH_BACKOFF_MAX", "2s", &c.Retry.Max},
		{"PUSH_BREAKER_PAUSE", "10s", &c.Pause},
		{"CACHE_TTL", "30s", &c.TTL},
	} {
		v, err := time.ParseDuration(envOr(o.name, o.def))
		if err != nil || v <= 0 {
			return c, fmt.Errorf("%s must be a positive duration", o.name)
		}
		*o.dst = v
	}
	for _, o := range []struct {
		name, def string
		dst       *float64
		low, high float64
	}{
		{"PUSH_BACKOFF_MULTIPLIER", "2", &c.Retry.Multiplier, 1, math.MaxFloat64},
		{"PUSH_BACKOFF_JITTER", "0.2", &c.Retry.Jitter, math.SmallestNonzeroFloat64, 1},
		{"PUSH_RATE_LIMIT_RPS", "10", &c.RPS, math.SmallestNonzeroFloat64, math.MaxFloat64},
	} {
		v, err := strconv.ParseFloat(envOr(o.name, o.def), 64)
		if err != nil || math.IsNaN(v) || v < o.low || v > o.high {
			return c, fmt.Errorf("invalid %s", o.name)
		}
		*o.dst = v
	}
	if c.Shards > c.Entries {
		return c, fmt.Errorf("CACHE_SHARDS exceeds CACHE_MAX_ENTRIES")
	}
	if c.Retry.Initial > c.Retry.Max {
		return c, fmt.Errorf("PUSH_BACKOFF_INITIAL exceeds PUSH_BACKOFF_MAX")
	}
	return c, nil
}
