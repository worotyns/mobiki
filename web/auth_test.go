package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/auth"
)

func TestAuthRedirectsCSRFAndLogout(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	// Anonymous edit redirect to login with safe next.
	rec := env.get("/docs/hello/edit")
	if rec.Code != http.StatusFound {
		t.Fatalf("GET edit anonymous = %d, want 302", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if loc != "/login?next=%2Fdocs%2Fhello%2Fedit" {
		t.Fatalf("anonymous edit redirect = %q", loc)
	}

	// Login page honors safe local next only.
	rec = env.get("/login?next=" + url.QueryEscape("/docs/hello/edit"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `data-auth-next="/docs/hello/edit"`) {
		t.Fatalf("login next not reflected: %d", rec.Code)
	}
	for _, bad := range []string{"//evil.example/x", "https://evil.example/", "/\\evil"} {
		rec = env.get("/login?next=" + url.QueryEscape(bad))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /login bad next = %d", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "evil.example") || strings.Contains(rec.Body.String(), `data-auth-next="//`) {
			t.Errorf("unsafe next leaked for %q: %s", bad, rec.Body.String())
		}
	}

	// GET /create requires auth and preserves the canonical next target.
	rec = env.get("/create")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login?next=%2Fcreate" {
		t.Fatalf("GET /create anonymous = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	rec = env.get("/create", cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `name="path"`) || !strings.Contains(rec.Body.String(), "csrf_token") || !strings.Contains(rec.Body.String(), `action="/create"`) {
		t.Fatalf("GET /create authenticated = %d", rec.Code)
	}
	// Legacy /new redirects to /create.
	rec = env.get("/new")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/create" {
		t.Fatalf("GET /new anonymous = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	rec = env.get("/new", cookie)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/create" {
		t.Fatalf("GET /new authenticated = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	// CSRF required for JSON POST (no header).
	rec = env.postJSON(sess, cookie, "/api/heartbeat", map[string]any{"page_id": "page-abcdef", "token": "x"})
	// postJSON always sends header; test explicit missing CSRF below.
	if rec.Code == http.StatusForbidden {
		t.Fatal("postJSON unexpectedly failed CSRF")
	}
	rec = env.doRequest(http.MethodPost, "/api/heartbeat", []byte(`{"page_id":"page-abcdef","token":"x"}`), "application/json", []*http.Cookie{cookie}, nil, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST API without CSRF = %d, want 403", rec.Code)
	}
	if out := decodeJSONBody(t, rec); out["code"] != "invalid_csrf" {
		t.Fatalf("CSRF error body = %v", out)
	}

	// CSRF required for HTML form POST.
	rec = env.postForm(nil, cookie, "/logout", url.Values{})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST /logout without CSRF = %d, want 403", rec.Code)
	}
	if rec := env.get("/author/author-aaaaaa", cookie); rec.Code != http.StatusOK {
		t.Fatalf("session should remain valid after rejected logout: %d", rec.Code)
	}

	// Logout confirmation screen works; POST invalidates session and clears cookie.
	rec = env.get("/logout", cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `action="/logout"`) || !strings.Contains(rec.Body.String(), "csrf_token") {
		t.Fatalf("GET /logout = %d", rec.Code)
	}
	rec = env.postForm(sess, cookie, "/logout", url.Values{})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("POST /logout = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	var cleared bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("logout did not clear session cookie")
	}
	// Old session token no longer valid.
	if _, ok := env.auth.ValidateSession(cookie.Value); ok {
		t.Fatal("session still valid after logout")
	}
	if rec := env.get("/create", cookie); rec.Code != http.StatusFound {
		t.Fatalf("GET /create with logged-out cookie = %d, want redirect", rec.Code)
	}

	// Logged-in login/register redirects.
	rec = env.get("/login", cookie)
	if rec.Code != http.StatusOK {
		// cookie from earlier was destroyed; create a fresh session
	}
	_, freshCookie := env.sessionFor("author-aaaaaa")
	rec = env.get("/login", freshCookie)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("GET /login logged in = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestAuthorProfile(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("docs/one", "author-aaaaaa", "Doc One", []string{"tag"}, "<!-- block:block-b1 -->\nHello profile\n")
	env.publishPage("docs/two", "author-aaaaaa", "Doc Two", nil, "<!-- block:block-b2 -->\nMore\n")

	// Public profile.
	rec := env.get("/author/author-aaaaaa")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET author = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Alice Smith", "Created blocks", "Unique edited blocks", "Published changes", "Current blocks", "Doc One", "Doc Two"} {
		if !strings.Contains(body, want) {
			t.Errorf("profile missing %q", want)
		}
	}
	if strings.Contains(body, "Add passkey") || strings.Contains(body, "Sign out") {
		t.Error("anonymous profile should not show self account controls")
	}
	if !strings.Contains(body, "/static/js/auth.js") {
		t.Error("profile page should load auth.js")
	}
	if strings.Contains(body, "Ranking") || strings.Contains(body, "Reputation") {
		t.Error("profile must not include ranking/reputation")
	}

	// Self profile.
	sess, cookie := env.sessionFor("author-aaaaaa")
	rec = env.get("/author/author-aaaaaa", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET self profile = %d", rec.Code)
	}
	body = rec.Body.String()
	if !strings.Contains(body, "Add passkey") || !strings.Contains(body, "Sign out") || !strings.Contains(body, "data-auth-action=\"add-passkey\"") {
		t.Error("self profile missing passkey controls")
	}
	if !strings.Contains(body, "data-reindex-button") {
		t.Error("self profile missing reindex control")
	}
	// Add passkey requires auth + CSRF.
	rec = env.postJSON(nil, nil, "/api/auth/passkeys/begin", map[string]any{})
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("POST passkeys/begin anonymous = %d", rec.Code)
	}
	rec = env.doRequest(http.MethodPost, "/api/auth/passkeys/begin", []byte(`{}`), "application/json", []*http.Cookie{cookie}, nil, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST passkeys/begin without CSRF = %d, want 403", rec.Code)
	}
	rec = env.postJSON(sess, cookie, "/api/auth/passkeys/begin", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST passkeys/begin = %d body=%s", rec.Code, rec.Body.String())
	}
	out := decodeJSONBody(t, rec)
	if _, ok := out["publicKey"]; !ok {
		t.Fatalf("passkey begin response missing publicKey: %v", out)
	}

	// Invalid and missing author IDs.
	if rec := env.get("/author/NotValid"); rec.Code != http.StatusBadRequest {
		t.Errorf("GET invalid author = %d, want 400", rec.Code)
	}
	if rec := env.get("/author/author-zzzzzz"); rec.Code != http.StatusNotFound {
		t.Errorf("GET missing author = %d, want 404", rec.Code)
	}
	if rec := env.get("/author/author-aaaaaa/extra"); rec.Code != http.StatusBadRequest {
		t.Errorf("GET multi author path = %d, want 400", rec.Code)
	}
}

func TestRegisterFormUsesFullNameField(t *testing.T) {
	env := newTestEnv(t)
	for _, target := range []string{"/register", "/login"} {
		rec := env.get(target)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", target, rec.Code)
		}
		body := rec.Body.String()
		for _, want := range []string{
			`for="register-display-name">Imię i nazwisko</label>`,
			`name="display_name"`,
			`maxlength="80"`,
			`autocomplete="name"`,
			`placeholder="Mateusz Worotyński"`,
			"Podaj imię i nazwisko. Jeśli nazwa jest już zajęta, numer np. #2 zostanie dodany automatycznie.",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s body missing %q", target, want)
			}
		}
		for _, bad := range []string{`autocomplete="nickname"`, "Your public pseudonym", "pseudonym", "Display name"} {
			if strings.Contains(body, bad) {
				t.Errorf("GET %s body still contains %q", target, bad)
			}
		}
	}
}

func TestAuthorProfileShowsUniqueSuffix(t *testing.T) {
	env := newTestEnv(t)
	const displayName = "Mateusz Worotyński #2"
	env.addAuthor("author-aaaaaa", displayName)
	env.publishPage("docs/one", "author-aaaaaa", "Doc One", nil, "<!-- block:block-b1 -->\nHello suffix\n")

	rec := env.get("/author/author-aaaaaa")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET author = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<h1>"+displayName+"</h1>") {
		t.Errorf("profile missing suffixed display name %q", displayName)
	}
	if !strings.Contains(body, displayName) {
		t.Errorf("profile body missing %q", displayName)
	}
	// The suffixed name is represented by initials in the signed-in header and
	// the full name is not shown there.
	_, cookie := env.sessionFor("author-aaaaaa")
	rec = env.get("/", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / authenticated = %d", rec.Code)
	}
	header := headerHTML(t, rec.Body.String())
	if !strings.Contains(header, `href="/author/author-aaaaaa"`) || !strings.Contains(header, `>MW</a>`) {
		t.Errorf("signed-in header missing avatar initials MW: %s", header)
	}
	if strings.Contains(header, displayName) || strings.Contains(header, "Sign out") {
		t.Errorf("signed-in header must not show full name or Sign out: %s", header)
	}
}

func TestAuthAPIBeginFinishCeremonyCookie(t *testing.T) {
	env := newTestEnv(t)
	csrf, csrfCookie := env.anonCSRF()

	// Missing CSRF is rejected.
	rec := env.doRequest(http.MethodPost, "/api/auth/register/begin", []byte(`{"display_name":"Bob Jones"}`), "application/json", []*http.Cookie{csrfCookie}, nil, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("register begin without CSRF = %d, want 403", rec.Code)
	}
	if out := decodeJSONBody(t, rec); out["code"] != "invalid_csrf" {
		t.Fatalf("register begin CSRF body = %v", out)
	}

	// Register begin returns options and sets ceremony cookie.
	headers := map[string]string{"X-CSRF-Token": csrf}
	rec = env.doRequest(http.MethodPost, "/api/auth/register/begin", []byte(`{"display_name":"Bob Jones"}`), "application/json", []*http.Cookie{csrfCookie}, headers, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("register begin = %d body=%s", rec.Code, rec.Body.String())
	}
	out := decodeJSONBody(t, rec)
	pk, ok := out["publicKey"].(map[string]any)
	if !ok {
		t.Fatalf("register begin missing publicKey: %v", out)
	}
	if pk["challenge"] == nil || pk["user"] == nil || pk["rp"] == nil {
		t.Fatalf("register begin options incomplete: %v", pk)
	}
	var ceremonyCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "mobiki_ceremony" {
			ceremonyCookie = c
		}
	}
	if ceremonyCookie == nil || ceremonyCookie.Value == "" {
		t.Fatal("register begin did not set ceremony cookie")
	}
	if ceremonyCookie.Path != "/api/auth" || !ceremonyCookie.HttpOnly || ceremonyCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("ceremony cookie attributes = %+v", ceremonyCookie)
	}
	if ceremonyCookie.MaxAge != 300 {
		t.Errorf("ceremony cookie MaxAge = %d, want 300", ceremonyCookie.MaxAge)
	}

	// Invalid display names: blank, single word, digits and '#'.
	for _, payload := range []string{
		`{"display_name":"   "}`,
		`{"display_name":"Bob"}`,
		`{"display_name":"Bob 123"}`,
		`{"display_name":"Bob Jones #2"}`,
	} {
		rec = env.doRequest(http.MethodPost, "/api/auth/register/begin", []byte(payload), "application/json", []*http.Cookie{csrfCookie}, headers, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("register begin %s = %d, want 400", payload, rec.Code)
		}
		out = decodeJSONBody(t, rec)
		if out["code"] != "invalid_display_name" {
			t.Fatalf("invalid name %s code = %v", payload, out)
		}
		if msg, _ := out["error"].(string); !strings.Contains(msg, "first and last name") {
			t.Fatalf("invalid name %s message = %q, want readable full-name error", payload, msg)
		}
	}

	// Finish with the ceremony cookie but malformed WebAuthn body fails and
	// always clears the ceremony cookie.
	rec = env.doRequest(http.MethodPost, "/api/auth/register/finish", []byte(`{}`), "application/json", []*http.Cookie{csrfCookie, ceremonyCookie}, headers, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("register finish invalid = %d body=%s", rec.Code, rec.Body.String())
	}
	if out := decodeJSONBody(t, rec); out["code"] != "registration_failed" {
		t.Fatalf("register finish invalid code = %v", out)
	}
	var cleared bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == "mobiki_ceremony" && c.MaxAge < 0 && c.Path == "/api/auth" {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("register finish did not clear ceremony cookie")
	}
	// Finish without ceremony cookie fails with invalid_ceremony.
	rec = env.doRequest(http.MethodPost, "/api/auth/register/finish", []byte(`{}`), "application/json", []*http.Cookie{csrfCookie}, headers, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("register finish no cookie = %d", rec.Code)
	}
	if out := decodeJSONBody(t, rec); out["code"] != "invalid_ceremony" {
		t.Fatalf("register finish no cookie code = %v", out)
	}

	// Login begin returns assertion options and sets ceremony cookie.
	rec = env.doRequest(http.MethodPost, "/api/auth/login/begin", nil, "", []*http.Cookie{csrfCookie}, headers, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("login begin = %d body=%s", rec.Code, rec.Body.String())
	}
	out = decodeJSONBody(t, rec)
	lpk, ok := out["publicKey"].(map[string]any)
	if !ok || lpk["challenge"] == nil {
		t.Fatalf("login begin missing options: %v", out)
	}
	ceremonyCookie = nil
	for _, c := range rec.Result().Cookies() {
		if c.Name == "mobiki_ceremony" {
			ceremonyCookie = c
		}
	}
	if ceremonyCookie == nil {
		t.Fatal("login begin did not set ceremony cookie")
	}
	// Login finish with bad response consumes ceremony, clears cookie, returns 401.
	rec = env.doRequest(http.MethodPost, "/api/auth/login/finish", []byte(`{}`), "application/json", []*http.Cookie{csrfCookie, ceremonyCookie}, headers, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login finish invalid = %d body=%s", rec.Code, rec.Body.String())
	}
	if out := decodeJSONBody(t, rec); out["code"] != "authentication_failed" {
		t.Fatalf("login finish invalid code = %v", out)
	}
	cleared = false
	for _, c := range rec.Result().Cookies() {
		if c.Name == "mobiki_ceremony" && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("login finish did not clear ceremony cookie")
	}

	// Begin overwrites the previous ceremony cookie (one ceremony at a time).
	rec1 := env.doRequest(http.MethodPost, "/api/auth/login/begin", nil, "", []*http.Cookie{csrfCookie}, headers, "")
	var cer1 string
	for _, c := range rec1.Result().Cookies() {
		if c.Name == "mobiki_ceremony" {
			cer1 = c.Value
		}
	}
	rec2 := env.doRequest(http.MethodPost, "/api/auth/login/begin", nil, "", []*http.Cookie{csrfCookie}, headers, "")
	var cer2 string
	for _, c := range rec2.Result().Cookies() {
		if c.Name == "mobiki_ceremony" {
			cer2 = c.Value
		}
	}
	if cer1 == "" || cer2 == "" || cer1 == cer2 {
		t.Fatalf("ceremony cookies should be distinct: %q %q", cer1, cer2)
	}
}

func TestRateLimitingAuthAPI(t *testing.T) {
	env := newTestEnv(t, func(c *envConfig) {
		c.authRateLimit = 2
		c.authRateWin = 5 * time.Minute
	})
	token, cookie := env.anonCSRF()
	headers := map[string]string{"X-CSRF-Token": token}

	for i := 0; i < 2; i++ {
		rec := env.doRequest(http.MethodPost, "/api/auth/login/begin", nil, "", []*http.Cookie{cookie}, headers, "203.0.113.5:1111")
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d = %d, want 200", i+1, rec.Code)
		}
	}
	// Third request from the same IP is limited, even with a spoofed X-Forwarded-For.
	spoof := map[string]string{"X-CSRF-Token": token, "X-Forwarded-For": "198.51.100.99"}
	rec := env.doRequest(http.MethodPost, "/api/auth/login/begin", nil, "", []*http.Cookie{cookie}, spoof, "203.0.113.5:2222")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("rate limited request = %d, want 429", rec.Code)
	}
	retry := rec.Header().Get("Retry-After")
	n, err := strconv.Atoi(retry)
	if err != nil || n <= 0 {
		t.Fatalf("Retry-After = %q, want positive seconds", retry)
	}
	if out := decodeJSONBody(t, rec); out["code"] != "rate_limited" {
		t.Fatalf("rate limit body = %v", out)
	}
	// A different client IP has its own bucket.
	rec = env.doRequest(http.MethodPost, "/api/auth/login/begin", nil, "", []*http.Cookie{cookie}, headers, "203.0.113.6:1111")
	if rec.Code != http.StatusOK {
		t.Fatalf("different IP request = %d, want 200", rec.Code)
	}
	// Other /api endpoints are not affected by the auth limiter.
	if rec := env.get("/healthz"); rec.Code != http.StatusOK {
		t.Fatalf("healthz affected by limiter: %d", rec.Code)
	}
}
