package ratelimit

import (
	"testing"
	"time"
)

func TestPermitConsumesTokens(t *testing.T) {
	l := New(Config{Rate: 1000, Burst: 3, TokensPerCall: 1, FailThreshold: 3, Cooldown: time.Second})
	for i := 0; i < 3; i++ {
		if !l.Permit() {
			t.Fatalf("expected permit %d to succeed", i)
		}
	}
	if l.Permit() {
		t.Fatal("expected permit to fail once bucket exhausted")
	}
}

func TestCircuitBreakerOpensOnFailures(t *testing.T) {
	l := New(Config{Rate: 1000, Burst: 10, TokensPerCall: 1, FailThreshold: 2, Cooldown: 50 * time.Millisecond})
	l.Failure()
	if l.Open() {
		t.Fatal("circuit should not open before threshold")
	}
	l.Failure()
	if !l.Open() {
		t.Fatal("circuit should open after threshold failures")
	}
	if l.Permit() {
		t.Fatal("permit should be denied while circuit open")
	}
}

func TestCircuitBreakerHalfCloses(t *testing.T) {
	l := New(Config{Rate: 1000, Burst: 10, TokensPerCall: 1, FailThreshold: 1, Cooldown: 10 * time.Millisecond})
	l.Failure()
	if !l.Open() {
		t.Fatal("circuit should be open")
	}
	time.Sleep(20 * time.Millisecond)
	if !l.Permit() {
		t.Fatal("circuit should have half-closed after cooldown")
	}
}

func TestSuccessResetsFailures(t *testing.T) {
	l := New(Config{Rate: 1000, Burst: 10, TokensPerCall: 1, FailThreshold: 2, Cooldown: time.Second})
	l.Failure()
	l.Success()
	l.Failure()
	if l.Open() {
		t.Fatal("circuit should not open; success reset the counter")
	}
}

func TestRegistryReturnsSharedLimiter(t *testing.T) {
	r := NewRegistry(DefaultConfig())
	a := r.Get("email")
	b := r.Get("email")
	if a != b {
		t.Fatal("expected same limiter instance for same channel")
	}
	if r.Get("sms") == a {
		t.Fatal("expected distinct limiter for different channel")
	}
}
