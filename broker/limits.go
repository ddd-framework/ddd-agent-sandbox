package main

// Rate limits (lean cut): one token bucket per key and route class in each replica (create, control) and
// one per sandbox for the data plane. 429 RATE_LIMITED with Retry-After and the RateLimit-* headers.

import (
	"encoding/json"
	"io"
	"math"
	"strconv"
	"sync"
	"time"
)

type bucket struct {
	tokens float64
	last   time.Time
}

type rateLimiter struct {
	mutex   sync.Mutex
	buckets map[string]*bucket
	now     func() time.Time
	sweptAt time.Time
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{buckets: map[string]*bucket{}, now: time.Now}
}

type rateDecision struct {
	allowed    bool
	limit      int
	remaining  int
	retryAfter int
	reset      int
}

// take spends one token of the bucket `key` that holds perMinute tokens and refills perMinute per minute.
func (limiter *rateLimiter) take(key string, perMinute int) rateDecision {
	limiter.mutex.Lock()
	defer limiter.mutex.Unlock()
	now := limiter.now()
	if now.Sub(limiter.sweptAt) > 10*time.Minute {
		// forget full buckets that nobody used for a while
		for name, held := range limiter.buckets {
			if now.Sub(held.last) > 10*time.Minute {
				delete(limiter.buckets, name)
			}
		}
		limiter.sweptAt = now
	}
	capacity := float64(perMinute)
	ratePerSecond := capacity / 60
	held := limiter.buckets[key]
	if held == nil {
		held = &bucket{tokens: capacity, last: now}
		limiter.buckets[key] = held
	}
	held.tokens = math.Min(capacity, held.tokens+now.Sub(held.last).Seconds()*ratePerSecond)
	held.last = now
	decision := rateDecision{limit: perMinute}
	if held.tokens >= 1 {
		held.tokens--
		decision.allowed = true
	} else {
		decision.retryAfter = int(math.Ceil((1 - held.tokens) / ratePerSecond))
	}
	decision.remaining = int(math.Floor(held.tokens))
	decision.reset = int(math.Ceil((capacity - held.tokens) / ratePerSecond))
	return decision
}

func (decision rateDecision) error() *apiError {
	err := newAPIError(429, "RATE_LIMITED", "too many calls; retry after the time in Retry-After")
	err.header("Retry-After", strconv.Itoa(max(1, decision.retryAfter)))
	err.header("RateLimit-Limit", strconv.Itoa(decision.limit))
	err.header("RateLimit-Remaining", strconv.Itoa(decision.remaining))
	err.header("RateLimit-Reset", strconv.Itoa(decision.reset))
	return err
}

// auditWriter writes one JSON line per record (stdout in production).
type auditWriter struct {
	mutex   sync.Mutex
	encoder *json.Encoder
}

func newAuditWriter(output io.Writer) *auditWriter {
	encoder := json.NewEncoder(output)
	encoder.SetEscapeHTML(false)
	return &auditWriter{encoder: encoder}
}

func (writer *auditWriter) write(record *auditRecord) {
	record.Time = time.Now().UTC().Format(time.RFC3339Nano)
	writer.mutex.Lock()
	defer writer.mutex.Unlock()
	writer.encoder.Encode(record)
}
