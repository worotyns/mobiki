package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"sync"
	"time"
)

const (
	// SessionCookieName is the name of the session token cookie.
	SessionCookieName = "mobiki_session"
	// CSRFCookieName is the name of the anonymous CSRF token cookie.
	CSRFCookieName = "mobiki_csrf"

	sessionTokenRandomBytes = 32
	sessionIDRandomBytes    = 16
	csrfTokenRandomBytes    = 32
)

// Session is an authenticated author session held only in process memory.
// The plaintext session token is never stored; the store is keyed by its
// SHA-256 hash.
type Session struct {
	ID        string
	AuthorID  string
	CSRFToken string
	CreatedAt time.Time
	ExpiresAt time.Time
}

func cloneSession(s *Session) *Session {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}

// hashSessionToken returns the hex-encoded SHA-256 hash used as the map key.
func hashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// randomToken generates n cryptographically random bytes encoded as unpadded
// base64url (32 bytes -> 43 characters).
func randomToken(n int) (string, error) {
	if n <= 0 {
		return "", fmt.Errorf("random token size must be positive")
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

type sessionStore struct {
	mu       sync.Mutex
	sessions map[string]*Session // key: hex(sha256(token))
	now      func() time.Time
	ttl      time.Duration
}

func newSessionStore(ttl time.Duration, now func() time.Time) *sessionStore {
	if now == nil {
		now = time.Now
	}
	return &sessionStore{
		sessions: make(map[string]*Session),
		now:      now,
		ttl:      ttl,
	}
}

func (st *sessionStore) create(authorID string) (*Session, string, error) {
	token, err := randomToken(sessionTokenRandomBytes)
	if err != nil {
		return nil, "", fmt.Errorf("generate session token: %w", err)
	}
	csrf, err := randomToken(csrfTokenRandomBytes)
	if err != nil {
		return nil, "", fmt.Errorf("generate csrf token: %w", err)
	}
	id, err := randomToken(sessionIDRandomBytes)
	if err != nil {
		return nil, "", fmt.Errorf("generate session id: %w", err)
	}
	now := st.now()
	sess := &Session{
		ID:        id,
		AuthorID:  authorID,
		CSRFToken: csrf,
		CreatedAt: now,
		ExpiresAt: now.Add(st.ttl),
	}
	key := hashSessionToken(token)
	st.mu.Lock()
	st.pruneLocked(now)
	st.sessions[key] = sess
	st.mu.Unlock()
	return cloneSession(sess), token, nil
}

func (st *sessionStore) validate(token string) (*Session, bool) {
	if token == "" {
		return nil, false
	}
	key := hashSessionToken(token)
	st.mu.Lock()
	defer st.mu.Unlock()
	now := st.now()
	sess, ok := st.sessions[key]
	if !ok {
		return nil, false
	}
	if !now.Before(sess.ExpiresAt) {
		delete(st.sessions, key)
		return nil, false
	}
	return cloneSession(sess), true
}

func (st *sessionStore) destroy(token string) {
	if token == "" {
		return
	}
	key := hashSessionToken(token)
	st.mu.Lock()
	delete(st.sessions, key)
	st.mu.Unlock()
}

func (st *sessionStore) destroyForAuthor(authorID string) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := st.now()
	removed := 0
	for key, sess := range st.sessions {
		if sess.AuthorID == authorID || !now.Before(sess.ExpiresAt) {
			delete(st.sessions, key)
			if sess.AuthorID == authorID {
				removed++
			}
		}
	}
	return removed
}

func (st *sessionStore) rotate(oldToken string) (*Session, string, error) {
	if oldToken == "" {
		return nil, "", ErrSessionInvalid
	}
	key := hashSessionToken(oldToken)
	st.mu.Lock()
	now := st.now()
	sess, ok := st.sessions[key]
	if ok {
		delete(st.sessions, key)
	}
	st.mu.Unlock()
	if !ok || !now.Before(sess.ExpiresAt) {
		return nil, "", ErrSessionInvalid
	}
	return st.create(sess.AuthorID)
}

// pruneLocked removes expired sessions. Caller must hold st.mu.
func (st *sessionStore) pruneLocked(now time.Time) int {
	removed := 0
	for key, sess := range st.sessions {
		if !now.Before(sess.ExpiresAt) {
			delete(st.sessions, key)
			removed++
		}
	}
	return removed
}

func (st *sessionStore) pruneExpired() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.pruneLocked(st.now())
}

func (st *sessionStore) count() int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.sessions)
}

// CreateSession creates a new in-memory session for an author and returns the
// session record and the plaintext token. Only the token hash is stored.
func (s *Service) CreateSession(authorID string) (*Session, string, error) {
	if authorID == "" {
		return nil, "", fmt.Errorf("%w: empty author id", ErrInvalidAuthorID)
	}
	if err := validateAuthorID(authorID); err != nil {
		return nil, "", err
	}
	return s.sessions.create(authorID)
}

// ValidateSession looks up a session by plaintext token. Expired or unknown
// tokens return (nil, false); expired entries are removed.
func (s *Service) ValidateSession(token string) (*Session, bool) {
	return s.sessions.validate(token)
}

// DestroySession invalidates a single session token (logout).
func (s *Service) DestroySession(token string) {
	s.sessions.destroy(token)
}

// DestroySessionsForAuthor invalidates all sessions belonging to an author and
// returns the number of removed sessions.
func (s *Service) DestroySessionsForAuthor(authorID string) int {
	return s.sessions.destroyForAuthor(authorID)
}

// RotateSession invalidates oldToken and creates a fresh session (new token
// and new session-bound CSRF token) for the same author.
func (s *Service) RotateSession(oldToken string) (*Session, string, error) {
	return s.sessions.rotate(oldToken)
}

// CleanupExpiredSessions removes all expired sessions and returns how many
// were removed.
func (s *Service) CleanupExpiredSessions() int {
	return s.sessions.pruneExpired()
}

// SessionTTL returns the configured session lifetime.
func (s *Service) SessionTTL() time.Duration {
	return s.sessionTTL
}

// CookieSecure reports whether cookies set by this service carry the Secure
// attribute.
func (s *Service) CookieSecure() bool {
	return s.cookieSecure
}

// SetSessionCookie sets the session cookie on w with HttpOnly, SameSite=Lax,
// Path=/, Secure according to configuration and lifetime tied to SessionTTL.
func (s *Service) SetSessionCookie(w http.ResponseWriter, token string) {
	if w == nil {
		return
	}
	maxAge := int(s.sessionTTL / time.Second)
	if maxAge <= 0 {
		maxAge = 1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cookieSecure,
		MaxAge:   maxAge,
		Expires:  s.now().Add(s.sessionTTL),
	})
}

// ClearSessionCookie instructs the browser to delete the session cookie.
func (s *Service) ClearSessionCookie(w http.ResponseWriter) {
	if w == nil {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cookieSecure,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0).UTC(),
	})
}

// SessionCookie returns the raw session token from the request cookie.
func SessionCookie(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	c, err := r.Cookie(SessionCookieName)
	if err != nil || c.Value == "" {
		return "", false
	}
	return c.Value, true
}

// SessionFromRequest returns the validated session associated with the
// request's session cookie, if any.
func (s *Service) SessionFromRequest(r *http.Request) (*Session, bool) {
	token, ok := SessionCookie(r)
	if !ok {
		return nil, false
	}
	return s.ValidateSession(token)
}

// destroyRequestSession invalidates a session referenced by the request cookie,
// used when issuing a brand-new session on login/registration.
func (s *Service) destroyRequestSession(r *http.Request) {
	if token, ok := SessionCookie(r); ok {
		s.DestroySession(token)
	}
}
