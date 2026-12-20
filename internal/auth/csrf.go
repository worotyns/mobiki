package auth

import (
	"crypto/subtle"
	"net/http"
	"strings"
	"time"
)

const (
	csrfHeaderName = "X-CSRF-Token"
	// maxCSRFMultipartMemory bounds in-memory buffering when a multipart
	// request authenticates CSRF via the csrf_token form field. Larger parts
	// spill to temporary files (and asset uploads normally use the header).
	maxCSRFMultipartMemory = 1 << 20
)

// ClearCSRFCookie instructs the browser to delete the anonymous CSRF cookie.
func (s *Service) ClearCSRFCookie(w http.ResponseWriter) {
	if w == nil {
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CSRFCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cookieSecure,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0).UTC(),
	})
}

// EnsureCSRF returns the CSRF token expected for the request. For an
// authenticated session it returns the session-bound token. For anonymous
// requests it returns the existing mobiki_csrf cookie value or generates a new
// one and sets the cookie (HttpOnly, SameSite=Lax, Secure per configuration,
// Path=/).
func (s *Service) EnsureCSRF(w http.ResponseWriter, r *http.Request, sess *Session) string {
	return ensureCSRF(w, r, sess, s.cookieSecure)
}

// EnsureCSRF is the package-level convenience variant. It derives the cookie
// Secure flag from r.TLS; services should normally call the method to honor
// configured cookie security.
func EnsureCSRF(w http.ResponseWriter, r *http.Request, sess *Session) string {
	return ensureCSRF(w, r, sess, r != nil && r.TLS != nil)
}

func ensureCSRF(w http.ResponseWriter, r *http.Request, sess *Session, secure bool) string {
	if sess != nil && sess.CSRFToken != "" {
		return sess.CSRFToken
	}
	if r != nil {
		if c, err := r.Cookie(CSRFCookieName); err == nil && c.Value != "" {
			return c.Value
		}
	}
	token, err := randomToken(csrfTokenRandomBytes)
	if err != nil {
		return ""
	}
	if w != nil {
		http.SetCookie(w, &http.Cookie{
			Name:     CSRFCookieName,
			Value:    token,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   secure,
		})
	}
	return token
}

// VerifyCSRF checks the request CSRF token against the expected token: the
// session-bound token when sess is non-nil, otherwise the anonymous
// mobiki_csrf cookie. The candidate token is read from the X-CSRF-Token header
// or the csrf_token form field (URL-encoded or multipart) and compared in
// constant time.
func VerifyCSRF(r *http.Request, sess *Session) bool {
	if r == nil {
		return false
	}
	var expected string
	if sess != nil {
		expected = sess.CSRFToken
	} else {
		c, err := r.Cookie(CSRFCookieName)
		if err != nil {
			return false
		}
		expected = c.Value
	}
	if expected == "" {
		return false
	}

	got := r.Header.Get(csrfHeaderName)
	if got == "" {
		ct := strings.ToLower(r.Header.Get("Content-Type"))
		if strings.HasPrefix(ct, "multipart/form-data") {
			// The header is preferred for multipart uploads, but also accept a
			// multipart form field when the request has not been parsed yet.
			if r.MultipartForm == nil && r.Body != nil {
				_ = r.ParseMultipartForm(maxCSRFMultipartMemory)
			}
		} else if r.PostForm == nil && r.Body != nil {
			_ = r.ParseForm()
		}
		if r.PostForm != nil {
			got = r.PostForm.Get("csrf_token")
		}
	}
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
}

// VerifyCSRF is the method form of the package-level VerifyCSRF helper.
func (s *Service) VerifyCSRF(r *http.Request, sess *Session) bool {
	return VerifyCSRF(r, sess)
}
