package auth

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnsureCSRFAnonymousCookie(t *testing.T) {
	svc := newTestService(t, nil, func(c *Config) {
		c.BaseURL = "https://wiki.example.com"
	})

	req := httptest.NewRequest("GET", "/login", nil)
	rec := httptest.NewRecorder()
	token := svc.EnsureCSRF(rec, req, nil)
	if token == "" {
		t.Fatal("EnsureCSRF returned empty token")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 {
		t.Fatalf("anonymous csrf token is not 32-byte base64url: %v len=%d", err, len(decoded))
	}
	cookie := findResponseCookie(rec, CSRFCookieName)
	if cookie == nil {
		t.Fatal("missing anonymous csrf cookie")
	}
	if cookie.Value != token || cookie.Path != "/" || !cookie.HttpOnly ||
		cookie.SameSite != http.SameSiteLaxMode || !cookie.Secure {
		t.Fatalf("unexpected csrf cookie: %+v", cookie)
	}

	// Existing cookie is reused without setting a new cookie.
	req2 := httptest.NewRequest("GET", "/login", nil)
	req2.AddCookie(cookie)
	rec2 := httptest.NewRecorder()
	if got := svc.EnsureCSRF(rec2, req2, nil); got != token {
		t.Fatalf("EnsureCSRF reused = %q, want %q", got, token)
	}
	if cookies := setCookies(rec2); len(cookies) != 0 {
		t.Fatalf("EnsureCSRF unexpectedly reset cookie: %v", cookies)
	}

	// Existing non-empty arbitrary cookie value is returned as-is.
	req3 := httptest.NewRequest("GET", "/login", nil)
	req3.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: "anon-existing"})
	rec3 := httptest.NewRecorder()
	if got := svc.EnsureCSRF(rec3, req3, nil); got != "anon-existing" {
		t.Fatalf("EnsureCSRF = %q, want existing", got)
	}
	if cookies := setCookies(rec3); len(cookies) != 0 {
		t.Fatal("EnsureCSRF overwrote existing cookie")
	}

	// Two anonymous requests get distinct tokens.
	rec4 := httptest.NewRecorder()
	token2 := svc.EnsureCSRF(rec4, httptest.NewRequest("GET", "/register", nil), nil)
	if token2 == "" || token2 == token {
		t.Fatalf("expected distinct anonymous token, got %q", token2)
	}
}

func TestEnsureCSRFSessionBound(t *testing.T) {
	svc := newTestService(t, nil)
	sess, _, err := svc.CreateSession(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/edit", nil)
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: "anon-cookie"})
	rec := httptest.NewRecorder()
	if got := svc.EnsureCSRF(rec, req, sess); got != sess.CSRFToken {
		t.Fatalf("session EnsureCSRF = %q, want session token", got)
	}
	if cookies := setCookies(rec); len(cookies) != 0 {
		t.Fatal("session EnsureCSRF set anonymous cookie")
	}
}

func TestEnsureCSRFSecureFlagFollowsServiceAndRequest(t *testing.T) {
	httpSvc := newTestService(t, nil, func(c *Config) { c.BaseURL = "http://localhost:8080" })
	rec := httptest.NewRecorder()
	httpSvc.EnsureCSRF(rec, httptest.NewRequest("GET", "/", nil), nil)
	c := findResponseCookie(rec, CSRFCookieName)
	if c == nil || c.Secure {
		t.Fatalf("http cookie should not be Secure: %+v", c)
	}

	httpsSvc := newTestService(t, nil, func(c *Config) { c.BaseURL = "https://wiki.example.com" })
	rec = httptest.NewRecorder()
	httpsSvc.EnsureCSRF(rec, httptest.NewRequest("GET", "/", nil), nil)
	c = findResponseCookie(rec, CSRFCookieName)
	if c == nil || !c.Secure {
		t.Fatalf("https cookie should be Secure: %+v", c)
	}

	// Package-level helper derives Secure from r.TLS.
	rec = httptest.NewRecorder()
	EnsureCSRF(rec, httptest.NewRequest("GET", "/", nil), nil)
	if c := findResponseCookie(rec, CSRFCookieName); c == nil || c.Secure {
		t.Fatalf("package-level http cookie should not be Secure: %+v", c)
	}
	tlsReq := httptest.NewRequest("GET", "/", nil)
	tlsReq.TLS = &tls.ConnectionState{}
	rec = httptest.NewRecorder()
	EnsureCSRF(rec, tlsReq, nil)
	if c := findResponseCookie(rec, CSRFCookieName); c == nil || !c.Secure {
		t.Fatalf("package-level TLS cookie should be Secure: %+v", c)
	}
}

func TestVerifyCSRFAnonymous(t *testing.T) {
	const token = "anon-token-value"
	newReq := func(body, contentType string) *http.Request {
		req := httptest.NewRequest("POST", "/login", strings.NewReader(body))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: token})
		return req
	}

	// Header match (JSON API style).
	req := newReq(`{"a":1}`, "application/json")
	req.Header.Set("X-CSRF-Token", token)
	if !VerifyCSRF(req, nil) {
		t.Fatal("matching header rejected")
	}
	// Header mismatch.
	req = newReq("{}", "application/json")
	req.Header.Set("X-CSRF-Token", "wrong")
	if VerifyCSRF(req, nil) {
		t.Fatal("wrong header accepted")
	}
	// Missing token.
	if VerifyCSRF(newReq("{}", "application/json"), nil) {
		t.Fatal("missing token accepted")
	}
	// Missing cookie.
	req = httptest.NewRequest("POST", "/login", nil)
	req.Header.Set("X-CSRF-Token", token)
	if VerifyCSRF(req, nil) {
		t.Fatal("missing anonymous cookie accepted")
	}
	// Empty cookie.
	req = httptest.NewRequest("POST", "/login", nil)
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: ""})
	req.Header.Set("X-CSRF-Token", "")
	if VerifyCSRF(req, nil) {
		t.Fatal("empty cookie token accepted")
	}

	// URL-encoded form field.
	req = newReq("csrf_token="+token+"&other=1", "application/x-www-form-urlencoded")
	if !VerifyCSRF(req, nil) {
		t.Fatal("matching urlencoded form token rejected")
	}
	req = newReq("csrf_token=wrong", "application/x-www-form-urlencoded")
	if VerifyCSRF(req, nil) {
		t.Fatal("wrong urlencoded form token accepted")
	}
	// Header takes precedence over a valid form field.
	req = newReq("csrf_token="+token, "application/x-www-form-urlencoded")
	req.Header.Set("X-CSRF-Token", "wrong")
	if VerifyCSRF(req, nil) {
		t.Fatal("wrong header accepted despite valid form token")
	}

	// Multipart form field and header.
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	if err := mw.WriteField("csrf_token", token); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest("POST", "/upload", bytes.NewReader(mp.Bytes()))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: token})
	if !VerifyCSRF(req, nil) {
		t.Fatal("matching multipart field token rejected")
	}

	req = httptest.NewRequest("POST", "/upload", strings.NewReader("binary"))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=xyz")
	req.Header.Set("X-CSRF-Token", token)
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: token})
	if !VerifyCSRF(req, nil) {
		t.Fatal("matching multipart header token rejected")
	}

	if VerifyCSRF(nil, nil) {
		t.Fatal("nil request accepted")
	}
}

func TestVerifyCSRFSessionVsAnonymous(t *testing.T) {
	sess := &Session{AuthorID: testAuthorID, CSRFToken: "session-token"}
	anon := "anon-token"

	req := httptest.NewRequest("POST", "/edit", nil)
	req.Header.Set("X-CSRF-Token", "session-token")
	if !VerifyCSRF(req, sess) {
		t.Fatal("matching session header rejected")
	}
	req = httptest.NewRequest("POST", "/edit", nil)
	req.Header.Set("X-CSRF-Token", anon)
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: anon})
	if VerifyCSRF(req, sess) {
		t.Fatal("anonymous token accepted for logged-in session")
	}
	if !VerifyCSRF(req, nil) {
		t.Fatal("anonymous token rejected when sess is nil")
	}
	// Session token must not be accepted anonymously.
	req = httptest.NewRequest("POST", "/edit", nil)
	req.Header.Set("X-CSRF-Token", "session-token")
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: anon})
	if VerifyCSRF(req, nil) {
		t.Fatal("session token accepted as anonymous token")
	}
	// Form field bound to session.
	req = httptest.NewRequest("POST", "/edit", strings.NewReader("csrf_token=session-token"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if !VerifyCSRF(req, sess) {
		t.Fatal("session form field rejected")
	}
	// Session with empty CSRF token never verifies.
	empty := &Session{AuthorID: testAuthorID}
	req = httptest.NewRequest("POST", "/edit", nil)
	req.Header.Set("X-CSRF-Token", "anything")
	if VerifyCSRF(req, empty) {
		t.Fatal("empty session CSRF token accepted")
	}
}

func TestClearCSRFCookie(t *testing.T) {
	svc := newTestService(t, nil)
	rec := httptest.NewRecorder()
	svc.ClearCSRFCookie(rec)
	c := findResponseCookie(rec, CSRFCookieName)
	if c == nil || c.MaxAge >= 0 || c.Value != "" || c.Path != "/" || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected cleared csrf cookie: %+v", c)
	}
}
