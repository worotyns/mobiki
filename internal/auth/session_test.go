package auth

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSessionCreateValidateDestroy(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock, func(c *Config) { c.SessionTTL = time.Hour })

	sess, token, err := svc.CreateSession(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	if token == "" || len(token) != 43 {
		t.Fatalf("unexpected token length %d", len(token))
	}
	decodedToken, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decodedToken) != 32 {
		t.Fatalf("token is not 32-byte base64url: %v, len=%d", err, len(decodedToken))
	}
	decodedCSRF, err := base64.RawURLEncoding.DecodeString(sess.CSRFToken)
	if err != nil || len(decodedCSRF) != 32 {
		t.Fatalf("csrf token is not 32-byte base64url: %v, len=%d", err, len(decodedCSRF))
	}
	if sess.ID == "" || sess.AuthorID != testAuthorID {
		t.Fatalf("unexpected session: %+v", sess)
	}
	if !sess.CreatedAt.Equal(clock.Now()) || !sess.ExpiresAt.Equal(clock.Now().Add(time.Hour)) {
		t.Fatalf("unexpected session times: %+v", sess)
	}

	// The map must be keyed by SHA-256 hash, never by the plaintext token.
	svc.sessions.mu.Lock()
	if len(svc.sessions.sessions) != 1 {
		t.Fatalf("session map size = %d, want 1", len(svc.sessions.sessions))
	}
	for key := range svc.sessions.sessions {
		if key == token {
			t.Fatal("session map stores plaintext token")
		}
		if key != hashSessionToken(token) {
			t.Fatalf("session map key = %q, want hash", key)
		}
		if len(key) != 64 || strings.Contains(key, token) {
			t.Fatalf("unexpected map key %q", key)
		}
	}
	svc.sessions.mu.Unlock()

	got, ok := svc.ValidateSession(token)
	if !ok || got.ID != sess.ID || got.AuthorID != testAuthorID || got.CSRFToken != sess.CSRFToken {
		t.Fatalf("ValidateSession = %+v, %v", got, ok)
	}
	// Returned sessions are copies.
	got.AuthorID = "author-ffffffffffff"
	if again, ok := svc.ValidateSession(token); !ok || again.AuthorID != testAuthorID {
		t.Fatalf("session store was mutated through returned pointer: %+v", again)
	}

	for _, bad := range []string{"", "unknown", token + "x"} {
		if got, ok := svc.ValidateSession(bad); ok || got != nil {
			t.Errorf("ValidateSession(%q) = %+v, %v; want false", bad, got, ok)
		}
	}

	clock.Advance(59 * time.Minute)
	if _, ok := svc.ValidateSession(token); !ok {
		t.Fatal("session expired too early")
	}
	clock.Advance(time.Minute + time.Nanosecond)
	if got, ok := svc.ValidateSession(token); ok || got != nil {
		t.Fatal("session should expire at TTL")
	}
	if svc.sessions.count() != 0 {
		t.Fatalf("expired session not removed: %d", svc.sessions.count())
	}

	// Destroy.
	s2, tok2, err := svc.CreateSession(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := svc.ValidateSession(tok2); !ok {
		t.Fatal("new session invalid")
	}
	svc.DestroySession(tok2)
	if _, ok := svc.ValidateSession(tok2); ok {
		t.Fatal("destroyed session still valid")
	}
	svc.DestroySession(tok2)
	svc.DestroySession("")
	if s2.ID == "" {
		t.Fatal("unexpected empty session id")
	}

	// Expiry at exactly TTL.
	s3, tok3, err := svc.CreateSession(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	_ = s3
	clock.Set(s3.CreatedAt.Add(time.Hour))
	if _, ok := svc.ValidateSession(tok3); ok {
		t.Fatal("session should be invalid at exact ExpiresAt")
	}
}

func TestSessionRotation(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock, func(c *Config) { c.SessionTTL = time.Hour })

	old, oldToken, err := svc.CreateSession(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(5 * time.Minute)
	rotated, newToken, err := svc.RotateSession(oldToken)
	if err != nil {
		t.Fatal(err)
	}
	if newToken == oldToken {
		t.Fatal("rotated token equals old token")
	}
	if rotated.ID == old.ID || rotated.CSRFToken == old.CSRFToken {
		t.Fatal("rotation reused session ID or CSRF token")
	}
	if rotated.AuthorID != testAuthorID {
		t.Fatalf("rotated author = %q", rotated.AuthorID)
	}
	if !rotated.CreatedAt.Equal(clock.Now()) || !rotated.ExpiresAt.Equal(clock.Now().Add(time.Hour)) {
		t.Fatalf("unexpected rotated times: %+v", rotated)
	}
	if _, ok := svc.ValidateSession(oldToken); ok {
		t.Fatal("old token still valid after rotation")
	}
	if _, ok := svc.ValidateSession(newToken); !ok {
		t.Fatal("new token invalid after rotation")
	}
	if _, _, err := svc.RotateSession(oldToken); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("rotating used token error = %v, want ErrSessionInvalid", err)
	}
	if _, _, err := svc.RotateSession(""); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("rotating empty token error = %v, want ErrSessionInvalid", err)
	}
	if _, _, err := svc.RotateSession("does-not-exist"); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("rotating unknown token error = %v, want ErrSessionInvalid", err)
	}

	// Rotating an expired session fails and removes it.
	expired, expToken, err := svc.CreateSession(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	_ = expired
	clock.Advance(time.Hour + time.Second)
	if _, _, err := svc.RotateSession(expToken); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("rotating expired session error = %v, want ErrSessionInvalid", err)
	}
	if svc.sessions.count() != 1 {
		t.Fatalf("session count = %d, want 1", svc.sessions.count())
	}
}

func TestSessionDestroyForAuthorAndCleanup(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock, func(c *Config) { c.SessionTTL = 30 * time.Minute })

	_, aTok1, _ := svc.CreateSession(testAuthorID)
	_, aTok2, _ := svc.CreateSession(testAuthorID)
	_, bTok1, _ := svc.CreateSession(testAuthorID2)
	if n := svc.DestroySessionsForAuthor(testAuthorID); n != 2 {
		t.Fatalf("DestroySessionsForAuthor = %d, want 2", n)
	}
	if _, ok := svc.ValidateSession(aTok1); ok {
		t.Fatal("author session 1 still valid")
	}
	if _, ok := svc.ValidateSession(aTok2); ok {
		t.Fatal("author session 2 still valid")
	}
	if _, ok := svc.ValidateSession(bTok1); !ok {
		t.Fatal("other author's session invalidated")
	}

	// Cleanup removes expired sessions and CreateSession prunes automatically.
	_, cTok, _ := svc.CreateSession(testAuthorID2)
	clock.Advance(31 * time.Minute)
	if n := svc.CleanupExpiredSessions(); n != 2 {
		t.Fatalf("CleanupExpiredSessions = %d, want 2", n)
	}
	if _, ok := svc.ValidateSession(bTok1); ok {
		t.Fatal("expired session still valid")
	}
	if _, ok := svc.ValidateSession(cTok); ok {
		t.Fatal("expired session still valid")
	}

	_, _, _ = svc.CreateSession(testAuthorID)
	clock.Advance(time.Hour)
	if svc.sessions.count() != 1 {
		t.Fatalf("expected 1 stale session, got %d", svc.sessions.count())
	}
	if _, _, err := svc.CreateSession(testAuthorID2); err != nil {
		t.Fatal(err)
	}
	if svc.sessions.count() != 1 {
		t.Fatalf("CreateSession did not prune expired sessions: %d", svc.sessions.count())
	}

	if _, _, err := svc.CreateSession("invalid"); !errors.Is(err, ErrInvalidAuthorID) {
		t.Fatalf("invalid author id error = %v, want ErrInvalidAuthorID", err)
	}
	if _, _, err := svc.CreateSession(""); !errors.Is(err, ErrInvalidAuthorID) {
		t.Fatalf("empty author id error = %v, want ErrInvalidAuthorID", err)
	}
}

func TestSessionCookies(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock, func(c *Config) {
		c.BaseURL = "https://wiki.example.com"
		c.SessionTTL = 2 * time.Hour
	})
	if !svc.CookieSecure() {
		t.Fatal("expected secure cookies for https base URL")
	}
	rec := httptest.NewRecorder()
	svc.SetSessionCookie(rec, "token-value")
	cookies := setCookies(rec)
	if len(cookies) != 1 {
		t.Fatalf("got %d cookies, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != SessionCookieName || c.Value != "token-value" || c.Path != "/" ||
		!c.HttpOnly || c.SameSite != http.SameSiteLaxMode || !c.Secure {
		t.Fatalf("unexpected session cookie: %+v", c)
	}
	if c.MaxAge != 7200 {
		t.Fatalf("cookie MaxAge = %d, want 7200", c.MaxAge)
	}
	if !c.Expires.Equal(clock.Now().Add(2 * time.Hour)) {
		t.Fatalf("cookie Expires = %v", c.Expires)
	}

	rec = httptest.NewRecorder()
	svc.ClearSessionCookie(rec)
	cleared := findResponseCookie(rec, SessionCookieName)
	if cleared == nil || cleared.MaxAge >= 0 || cleared.Value != "" || cleared.Path != "/" || !cleared.HttpOnly || !cleared.Secure {
		t.Fatalf("unexpected cleared cookie: %+v", cleared)
	}

	rec = httptest.NewRecorder()
	svc.SetSessionCookie(rec, "tok")
	req := httptest.NewRequest("GET", "/", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "tok"})
	if tok, ok := SessionCookie(req); !ok || tok != "tok" {
		t.Fatalf("SessionCookie = %q, %v", tok, ok)
	}
	sess, tok, err := svc.CreateSession(testAuthorID)
	if err != nil || sess == nil {
		t.Fatal(err)
	}
	req2 := httptest.NewRequest("GET", "/", nil)
	req2.AddCookie(&http.Cookie{Name: SessionCookieName, Value: tok})
	if got, ok := svc.SessionFromRequest(req2); !ok || got.AuthorID != testAuthorID {
		t.Fatalf("SessionFromRequest = %+v, %v", got, ok)
	}
}

func TestSessionConcurrentAccess(t *testing.T) {
	svc := newTestService(t, nil)
	const workers = 32
	var wg sync.WaitGroup
	shared, sharedTok, err := svc.CreateSession(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	_ = shared
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				if _, ok := svc.ValidateSession(sharedTok); !ok {
					t.Errorf("shared session unexpectedly invalid")
					return
				}
				sess, tok, err := svc.CreateSession(testAuthorID2)
				if err != nil {
					t.Errorf("CreateSession: %v", err)
					return
				}
				if _, ok := svc.ValidateSession(tok); !ok {
					t.Errorf("new session invalid %s", sess.ID)
					return
				}
				svc.DestroySession(tok)
			}
		}()
	}
	wg.Wait()
	if _, ok := svc.ValidateSession(sharedTok); !ok {
		t.Fatal("shared session destroyed")
	}
	if svc.sessions.count() != 1 {
		t.Fatalf("final session count = %d, want 1", svc.sessions.count())
	}
}
