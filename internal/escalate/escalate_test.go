package escalate

import "testing"

func TestPickFallback(t *testing.T) {
	p := DefaultPolicy()
	if got := p.PickFallback("webhook"); got != "sms" {
		t.Fatalf("webhook fallback = %q, want sms", got)
	}
	if got := p.PickFallback("sms"); got != "email" {
		t.Fatalf("sms fallback = %q, want email", got)
	}
	if got := p.PickFallback("email"); got != "" {
		t.Fatalf("email fallback = %q, want empty", got)
	}
	if got := p.PickFallback("unknown"); got != "" {
		t.Fatalf("unknown fallback = %q, want empty", got)
	}
}

func TestShouldEscalate(t *testing.T) {
	p := DefaultPolicy()
	if p.ShouldEscalate(0) {
		t.Fatal("should not escalate at zero attempts")
	}
	if !p.ShouldEscalate(3) {
		t.Fatal("should escalate at threshold")
	}
	if !p.ShouldEscalate(6) {
		t.Fatal("should escalate at multiple of threshold")
	}
	if p.ShouldEscalate(4) {
		t.Fatal("should not escalate at non-multiple attempt")
	}
}
