package auth

import (
	"testing"
)

func TestLimiter(t *testing.T) {
	var l Limiter
	for i := 0; i < limitFailures; i++ {
		if !l.Allow("a") {
			t.Fatalf("blocked after %d", i)
		}
		l.Fail("a")
	}
	if l.Allow("a") || !l.Allow("b") {
		t.Fatal("wrong key blocked")
	}
	l.Reset("a")
	if !l.Allow("a") {
		t.Fatal("still blocked")
	}
}
