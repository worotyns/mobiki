package auth

import (
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRateLimiterWindowAndKeys(t *testing.T) {
	clock := newFakeClock(testTime())
	rl := NewRateLimiter(3, time.Minute, clock.Now)

	for i := 0; i < 3; i++ {
		if !rl.Allow("ip-a") {
			t.Fatalf("request %d unexpectedly denied", i+1)
		}
	}
	if rl.Allow("ip-a") {
		t.Fatal("4th request in window allowed")
	}
	if got := rl.RetryAfter("ip-a"); got <= 0 || got > time.Minute {
		t.Fatalf("RetryAfter = %v, want (0, 1m]", got)
	}
	if !rl.Allow("ip-b") {
		t.Fatal("different key denied")
	}
	if got := rl.RetryAfter("ip-b"); got != 0 {
		t.Fatalf("RetryAfter for allowed key = %v, want 0", got)
	}

	clock.Advance(30 * time.Second)
	if rl.Allow("ip-a") {
		t.Fatal("request still allowed after 30s")
	}
	if got := rl.RetryAfter("ip-a"); got != 30*time.Second {
		t.Fatalf("RetryAfter after 30s = %v, want 30s", got)
	}
	ok, retry := rl.AllowWithRetry("ip-a")
	if ok || retry != 30*time.Second {
		t.Fatalf("AllowWithRetry = %v, %v; want false, 30s", ok, retry)
	}

	// Window resets at window boundary.
	clock.Advance(30 * time.Second)
	if !rl.Allow("ip-a") {
		t.Fatal("request denied after window reset")
	}
	if got := rl.RetryAfter("ip-a"); got != 0 {
		t.Fatalf("RetryAfter after reset = %v, want 0", got)
	}
	for i := 0; i < 2; i++ {
		if !rl.Allow("ip-a") {
			t.Fatalf("request %d after reset denied", i+2)
		}
	}
	if rl.Allow("ip-a") {
		t.Fatal("over-limit after reset allowed")
	}

	if rl.RetryAfter("never-seen") != 0 {
		t.Fatal("RetryAfter for unseen key should be zero")
	}
}

func TestRateLimiterCleanup(t *testing.T) {
	clock := newFakeClock(testTime())
	rl := NewRateLimiter(5, time.Minute, clock.Now)
	rl.Allow("old-1")
	rl.Allow("old-2")
	if rl.size() != 2 {
		t.Fatalf("size = %d, want 2", rl.size())
	}
	clock.Advance(2 * time.Minute)
	if !rl.Allow("new") {
		t.Fatal("new key denied")
	}
	if rl.size() != 1 {
		t.Fatalf("stale entries not cleaned: size = %d", rl.size())
	}

	rl.Allow("x")
	rl.Allow("y")
	clock.Advance(time.Minute)
	if removed := rl.CleanupExpired(); removed != 3 {
		t.Fatalf("CleanupExpired = %d, want 3", removed)
	}
	if rl.size() != 0 {
		t.Fatalf("size after cleanup = %d", rl.size())
	}
}

func TestRateLimiterEdgeCases(t *testing.T) {
	clock := newFakeClock(testTime())
	rl := NewRateLimiter(0, time.Minute, clock.Now)
	if rl.Allow("k") {
		t.Fatal("limit 0 allowed request")
	}
	rl = NewRateLimiter(1, 0, clock.Now)
	if !rl.Allow("k") {
		t.Fatal("default window limiter denied first request")
	}
	if rl.Allow("k") {
		t.Fatal("default window limiter allowed second request")
	}
	rl = NewRateLimiter(1, 5*time.Second, nil)
	if !rl.Allow("k") {
		t.Fatal("nil clock limiter denied first request")
	}
	if rl.Allow("k") {
		t.Fatal("nil clock limiter allowed second request")
	}
}

func TestRateLimiterConcurrent(t *testing.T) {
	rl := NewRateLimiter(10, time.Minute, nil)
	const workers = 100
	var allowed int32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if rl.Allow("same-key") {
				atomic.AddInt32(&allowed, 1)
			}
		}()
	}
	wg.Wait()
	if allowed != 10 {
		t.Fatalf("allowed = %d, want 10", allowed)
	}
}

func TestClientIPHelpers(t *testing.T) {
	cases := map[string]string{
		"203.0.113.5:54321":  "203.0.113.5",
		"[2001:db8::1]:1234": "2001:db8::1",
		"203.0.113.5":        "203.0.113.5",
		"2001:db8::1":        "2001:db8::1",
		"":                   "",
	}
	for addr, want := range cases {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = addr
		if got := ClientIP(req); got != want {
			t.Errorf("ClientIP(%q) = %q, want %q", addr, got, want)
		}
	}
	if ClientIP(nil) != "" {
		t.Fatal("ClientIP(nil) should be empty")
	}

	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "198.51.100.7:1111"
	req.Header.Set("X-Forwarded-For", "203.0.113.99, 10.0.0.1")
	if got := ClientIP(req); got != "198.51.100.7" {
		t.Fatalf("ClientIP trusted XFF: %q", got)
	}
	if got := ClientIPWithProxy(req, false); got != "198.51.100.7" {
		t.Fatalf("ClientIPWithProxy(false) = %q", got)
	}
	if got := ClientIPWithProxy(req, true); got != "203.0.113.99" {
		t.Fatalf("ClientIPWithProxy(true) = %q", got)
	}
	if got := ClientIPWithProxy(nil, true); got != "" {
		t.Fatalf("ClientIPWithProxy(nil) = %q", got)
	}
	req2 := httptest.NewRequest("GET", "/", nil)
	req2.RemoteAddr = "192.0.2.5:80"
	if got := ClientIPWithProxy(req2, true); got != "192.0.2.5" {
		t.Fatalf("ClientIPWithProxy no XFF = %q", got)
	}
}
