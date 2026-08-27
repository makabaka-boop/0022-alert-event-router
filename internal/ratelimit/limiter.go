// Package ratelimit provides per-channel rate limiting and circuit breaking
// for delivery senders.
package ratelimit

import (
	"sync"
	"time"
)

// Limiter enforces a token-bucket rate limit and an open/closed circuit.
//
// The circuit opens after a configurable number of consecutive failures and
// stays open for a cooldown period, during which every Permit call is denied.
// This prevents hammering a dead channel and provides backpressure before the
// retry worker re-attempts delivery.
type Limiter struct {
	mu sync.Mutex

	// Token bucket state.
	bucketTokens float64
	lastRefill   time.Time

	// Circuit breaker state.
	consecutiveFailures int
	openedAt            time.Time
	open                bool

	// Configuration.
	rate          float64 // tokens per second
	burst         int
	limitPerCall  int
	tokensPerCall int

	// Failure threshold and cooldown.
	failThreshold int
	cooldown      time.Duration

	now func() time.Time
}

// Config configures a Limiter.
type Config struct {
	Rate          float64       // sustained tokens per second
	Burst         int           // maximum bucket size
	TokensPerCall int           // tokens consumed by one permit
	FailThreshold int           // consecutive failures before opening
	Cooldown      time.Duration // how long the circuit stays open
}

// DefaultConfig returns sane defaults for a channel limiter.
func DefaultConfig() Config {
	return Config{
		Rate:          5,
		Burst:         10,
		TokensPerCall: 1,
		FailThreshold: 5,
		Cooldown:      30 * time.Second,
	}
}

// New builds a Limiter with the given configuration.
func New(cfg Config) *Limiter {
	if cfg.Rate <= 0 {
		cfg.Rate = 1
	}
	if cfg.Burst <= 0 {
		cfg.Burst = 1
	}
	if cfg.TokensPerCall <= 0 {
		cfg.TokensPerCall = 1
	}
	if cfg.FailThreshold <= 0 {
		cfg.FailThreshold = 1
	}
	if cfg.Cooldown <= 0 {
		cfg.Cooldown = time.Second
	}
	return &Limiter{
		bucketTokens:  float64(cfg.Burst),
		lastRefill:    time.Now(),
		rate:          cfg.Rate,
		burst:         cfg.Burst,
		limitPerCall:  cfg.TokensPerCall,
		tokensPerCall: cfg.TokensPerCall,
		failThreshold: cfg.FailThreshold,
		cooldown:      cfg.Cooldown,
		now:           time.Now,
	}
}

// Permit reports whether a send may proceed, and consumes tokens when allowed.
func (l *Limiter) Permit() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	// If the circuit is open, check cooldown expiry.
	if l.open {
		if now.Sub(l.openedAt) < l.cooldown {
			return false
		}
		l.open = false
		l.consecutiveFailures = 0
	}
	l.refillLocked(now)
	if l.bucketTokens < float64(l.limitPerCall) {
		return false
	}
	l.bucketTokens -= float64(l.limitPerCall)
	return true
}

// Success resets the consecutive failure counter and half-closes the circuit.
func (l *Limiter) Success() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.consecutiveFailures = 0
	l.open = false
}

// Failure records a failed send and opens the circuit when the threshold is hit.
func (l *Limiter) Failure() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.consecutiveFailures++
	if l.consecutiveFailures >= l.failThreshold {
		l.open = true
		l.openedAt = l.now()
	}
}

// Open reports whether the circuit is currently open.
func (l *Limiter) Open() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if !l.open {
		return false
	}
	if now.Sub(l.openedAt) >= l.cooldown {
		l.open = false
		l.consecutiveFailures = 0
		return false
	}
	return true
}

func (l *Limiter) refillLocked(now time.Time) {
	elapsed := now.Sub(l.lastRefill).Seconds()
	if elapsed <= 0 {
		return
	}
	l.bucketTokens += elapsed * l.rate
	if l.bucketTokens > float64(l.burst) {
		l.bucketTokens = float64(l.burst)
	}
	l.lastRefill = now
}

// Registry maps channel names to their limiters.
type Registry struct {
	mu       sync.RWMutex
	limiters map[string]*Limiter
	cfg      Config
	done     chan struct{}
}

// NewRegistry builds a limiter registry sharing one default config.
func NewRegistry(cfg Config) *Registry {
	return &Registry{
		limiters: map[string]*Limiter{},
		cfg:      cfg,
		done:     make(chan struct{}),
	}
}

// Close releases resources owned by the registry.
func (r *Registry) Close() {
	close(r.done)
}

// Get returns (creating if needed) the limiter for a channel.
func (r *Registry) Get(channel string) *Limiter {
	r.mu.RLock()
	l, ok := r.limiters[channel]
	r.mu.RUnlock()
	if ok {
		return l
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if l, ok = r.limiters[channel]; ok {
		return l
	}
	l = New(r.cfg)
	r.limiters[channel] = l
	return l
}
