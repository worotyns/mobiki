package auth

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultAuthRateLimit is the default number of auth requests per window.
	DefaultAuthRateLimit = 30
	// DefaultAuthRateWindow is the default auth rate limiting window.
	DefaultAuthRateWindow = 5 * time.Minute
)

type rateLimitEntry struct {
	windowStart time.Time
	count       int
}

// RateLimiter is an in-memory fixed-window rate limiter keyed by arbitrary
// strings (typically client IP addresses). It is safe for concurrent use and
// uses an injectable clock for deterministic tests.
type RateLimiter struct {
	mu          sync.Mutex
	limit       int
	window      time.Duration
	now         func() time.Time
	entries     map[string]*rateLimitEntry
	lastCleanup time.Time
}

// NewRateLimiter creates a limiter allowing limit requests per window per key.
// The optional now function injects a clock for tests; nil defaults to
// time.Now. Non-positive limit denies every request; non-positive window
// defaults to DefaultAuthRateWindow.
func NewRateLimiter(limit int, window time.Duration, now ...func() time.Time) *RateLimiter {
	var clock func() time.Time
	if len(now) > 0 {
		clock = now[0]
	}
	if clock == nil {
		clock = time.Now
	}
	if window <= 0 {
		window = DefaultAuthRateWindow
	}
	return &RateLimiter{
		limit:       limit,
		window:      window,
		now:         clock,
		entries:     make(map[string]*rateLimitEntry),
		lastCleanup: clock(),
	}
}

// NewRateLimiterWithClock is an explicit-clock alias for NewRateLimiter.
func NewRateLimiterWithClock(limit int, window time.Duration, now func() time.Time) *RateLimiter {
	return NewRateLimiter(limit, window, now)
}

// Allow records a request for key and reports whether it is within the limit.
func (rl *RateLimiter) Allow(key string) bool {
	ok, _ := rl.AllowWithRetry(key)
	return ok
}

// AllowWithRetry is like Allow but also returns how long to wait before the
// next request for key is permitted. RetryAfter is zero when allowed.
func (rl *RateLimiter) AllowWithRetry(key string) (bool, time.Duration) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := rl.now()
	if !now.Before(rl.lastCleanup.Add(rl.window)) {
		rl.cleanupLocked(now)
		rl.lastCleanup = now
	}
	entry := rl.entries[key]
	if entry == nil || now.Sub(entry.windowStart) >= rl.window {
		// A new window starts; a negative clock jump also starts a fresh window.
		entry = &rateLimitEntry{windowStart: now}
		rl.entries[key] = entry
	}
	if rl.limit <= 0 || entry.count >= rl.limit {
		elapsed := now.Sub(entry.windowStart)
		retry := rl.window - elapsed
		if retry < 0 {
			retry = 0
		}
		return false, retry
	}
	entry.count++
	return true, 0
}

// RetryAfter reports how long key must wait before another request is allowed,
// or zero if the key is not currently limited.
func (rl *RateLimiter) RetryAfter(key string) time.Duration {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	entry := rl.entries[key]
	if entry == nil {
		return 0
	}
	now := rl.now()
	elapsed := now.Sub(entry.windowStart)
	if elapsed >= rl.window || entry.count < rl.limit {
		return 0
	}
	retry := rl.window - elapsed
	if retry < 0 {
		retry = 0
	}
	return retry
}

// CleanupExpired removes entries whose window has elapsed and returns the
// number of removed entries.
func (rl *RateLimiter) CleanupExpired() int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := rl.now()
	removed := rl.cleanupLocked(now)
	rl.lastCleanup = now
	return removed
}

func (rl *RateLimiter) cleanupLocked(now time.Time) int {
	removed := 0
	for key, entry := range rl.entries {
		if now.Sub(entry.windowStart) >= rl.window {
			delete(rl.entries, key)
			removed++
		}
	}
	return removed
}

func (rl *RateLimiter) size() int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return len(rl.entries)
}

// ClientIP extracts the client IP from the request RemoteAddr without trusting
// forwarded headers. The port is stripped; if no port is present the value is
// returned as-is.
func ClientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	return stripPort(r.RemoteAddr)
}

// ClientIPWithProxy is like ClientIP but, when trustProxy is true, uses the
// first address from X-Forwarded-For if present. Only enable this when the
// application runs behind a trusted reverse proxy that sanitizes the header.
func ClientIPWithProxy(r *http.Request, trustProxy bool) string {
	if r == nil {
		return ""
	}
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first := strings.TrimSpace(strings.Split(xff, ",")[0])
			if first != "" {
				return stripPort(first)
			}
		}
	}
	return ClientIP(r)
}

func stripPort(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	// Handle bare IPv6 addresses without brackets/port.
	if ip := net.ParseIP(strings.Trim(addr, "[]")); ip != nil {
		return ip.String()
	}
	return addr
}
