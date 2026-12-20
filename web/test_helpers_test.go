package web

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"math/rand"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/auth"
	"github.com/worotyns/mobiki/internal/config"
	"github.com/worotyns/mobiki/internal/i18n"
	"github.com/worotyns/mobiki/internal/storage"
	"github.com/worotyns/mobiki/internal/wiki"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type envConfig struct {
	siteName        string
	favicon         string
	ogImage         string
	baseURL         string
	seo             config.SEOConfig
	sections        []config.SectionConfig
	maxAssetBytes   int64
	maxVideoBytes   int64
	lockTTL         time.Duration
	authRateLimit   int
	authRateWin     time.Duration
	uploadThreshold int64
	assetBackend    assets.Backend
	workerLauncher  func(jobID string) error
	lang            string
	bundle          *i18n.Bundle
}

type testEnv struct {
	t       *testing.T
	dir     string
	cfg     config.Config
	clock   *fakeClock
	wiki    *wiki.Service
	auth    *auth.Service
	assets  *assets.Store
	srv     *Server
	handler http.Handler
}

func newTestEnv(t *testing.T, opts ...func(*envConfig)) *testEnv {
	t.Helper()
	ec := envConfig{
		siteName:      "Test Wiki",
		maxAssetBytes: 1 << 20,
		lockTTL:       15 * time.Minute,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&ec)
		}
	}
	dir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.SiteName = ec.siteName
	if ec.lang != "" {
		cfg.Lang = ec.lang
	}
	cfg.Favicon = ec.favicon
	cfg.OGImage = ec.ogImage
	cfg.SEO = ec.seo
	cfg.Sections = ec.sections
	cfg.BaseURL = "http://localhost:8080"
	if ec.baseURL != "" {
		cfg.BaseURL = ec.baseURL
	}
	cfg.MaxAssetBytes = ec.maxAssetBytes
	if ec.maxVideoBytes != 0 {
		cfg.MaxVideoBytes = ec.maxVideoBytes
	}
	if ec.uploadThreshold != 0 {
		cfg.UploadAsyncThresholdBytes = ec.uploadThreshold
	}
	cfg.PageLockTTL = ec.lockTTL.String()
	cfg.PageLockTTLDuration = ec.lockTTL
	if err := cfg.Validate(); err != nil {
		t.Fatalf("config validate: %v", err)
	}
	if err := config.InitDataDir(dir); err != nil {
		t.Fatalf("InitDataDir: %v", err)
	}
	pages, err := storage.NewPageStore(dir)
	if err != nil {
		t.Fatalf("NewPageStore: %v", err)
	}
	drafts, err := storage.NewDraftStore(dir)
	if err != nil {
		t.Fatalf("NewDraftStore: %v", err)
	}
	assetOpts := []assets.Option{assets.WithMaxVideoBytes(cfg.MaxVideoBytes)}
	if ec.assetBackend != nil {
		assetOpts = append(assetOpts, assets.WithBackend(ec.assetBackend))
	}
	assetStore, err := assets.NewStore(dir, cfg.MaxAssetBytes, assetOpts...)
	if err != nil {
		t.Fatalf("assets.NewStore: %v", err)
	}
	clock := &fakeClock{t: time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)}
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	wikiSvc, err := wiki.New(cfg, pages, drafts, assetStore,
		wiki.WithClock(clock.Now),
		wiki.WithRand(rand.New(rand.NewSource(7))),
		wiki.WithLogger(logger),
	)
	if err != nil {
		t.Fatalf("wiki.New: %v", err)
	}
	if err := wikiSvc.Load(); err != nil {
		t.Fatalf("wiki.Load: %v", err)
	}
	authCfg := auth.Config{
		DataDir:         dir,
		SiteName:        cfg.SiteName,
		BaseURL:         cfg.BaseURL,
		SessionTTL:      time.Hour,
		CookieSecure:    false,
		InsecureCookies: true,
		Now:             clock.Now,
		RateLimit:       ec.authRateLimit,
		RateLimitWindow: ec.authRateWin,
	}
	authSvc, err := auth.NewService(authCfg)
	if err != nil {
		t.Fatalf("auth.NewService: %v", err)
	}
	serverOpts := []Option{
		WithLogger(logger),
		WithClock(clock.Now),
	}
	if ec.workerLauncher != nil {
		serverOpts = append(serverOpts, WithWorkerLauncher(ec.workerLauncher))
	}
	if ec.bundle != nil {
		serverOpts = append(serverOpts, WithI18nBundle(ec.bundle))
	}
	srv, err := New(cfg, wikiSvc, authSvc, assetStore, serverOpts...)
	if err != nil {
		t.Fatalf("web.New: %v", err)
	}
	return &testEnv{
		t:       t,
		dir:     dir,
		cfg:     cfg,
		clock:   clock,
		wiki:    wikiSvc,
		auth:    authSvc,
		assets:  assetStore,
		srv:     srv,
		handler: srv.Handler(),
	}
}

func (e *testEnv) addAuthor(id, displayName string) {
	e.t.Helper()
	record := map[string]any{
		"schema_version": auth.AuthorSchemaVersion,
		"author_id":      id,
		"display_name":   displayName,
		"created_at":     e.clock.Now().UTC().Format(time.RFC3339),
		"credentials":    []any{},
	}
	data, err := json.Marshal(record)
	if err != nil {
		e.t.Fatalf("marshal author: %v", err)
	}
	path := filepath.Join(e.dir, "authors", id+".json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		e.t.Fatalf("write author: %v", err)
	}
}

func (e *testEnv) sessionFor(authorID string) (*auth.Session, *http.Cookie) {
	e.t.Helper()
	sess, token, err := e.auth.CreateSession(authorID)
	if err != nil {
		e.t.Fatalf("CreateSession: %v", err)
	}
	cookie := &http.Cookie{Name: auth.SessionCookieName, Value: token}
	return sess, cookie
}

func (e *testEnv) doRequest(method, target string, body []byte, contentType string, cookies []*http.Cookie, headers map[string]string, remoteAddr string) *httptest.ResponseRecorder {
	e.t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(c)
		}
	}
	if remoteAddr == "" {
		remoteAddr = "192.0.2.10:1234"
	}
	req.RemoteAddr = remoteAddr
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) get(target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.doRequest(http.MethodGet, target, nil, "", cookies, nil, "")
}

func (e *testEnv) postJSON(sess *auth.Session, cookie *http.Cookie, target string, payload any) *httptest.ResponseRecorder {
	e.t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		e.t.Fatalf("marshal payload: %v", err)
	}
	headers := map[string]string{}
	if sess != nil {
		headers["X-CSRF-Token"] = sess.CSRFToken
	}
	return e.doRequest(http.MethodPost, target, body, "application/json", []*http.Cookie{cookie}, headers, "")
}

func (e *testEnv) postForm(sess *auth.Session, cookie *http.Cookie, target string, values url.Values) *httptest.ResponseRecorder {
	e.t.Helper()
	if sess != nil {
		values.Set("csrf_token", sess.CSRFToken)
	}
	return e.doRequest(http.MethodPost, target, []byte(values.Encode()), "application/x-www-form-urlencoded", []*http.Cookie{cookie}, nil, "")
}

func (e *testEnv) anonCSRF() (string, *http.Cookie) {
	e.t.Helper()
	rec := e.get("/login")
	if rec.Code != http.StatusOK {
		e.t.Fatalf("GET /login = %d, want 200", rec.Code)
	}
	token := extractMetaCSRF(e.t, rec.Body.Bytes())
	if token == "" {
		e.t.Fatal("missing csrf meta token on /login")
	}
	var csrfCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.CSRFCookieName {
			csrfCookie = c
		}
	}
	if csrfCookie == nil {
		e.t.Fatal("missing anonymous csrf cookie on /login")
	}
	return token, csrfCookie
}

func (e *testEnv) publishPage(path, authorID, title string, tags []string, content string) {
	e.t.Helper()
	sess, err := e.wiki.StartNewPage(path, authorID, title)
	if err != nil {
		e.t.Fatalf("StartNewPage(%q): %v", path, err)
	}
	draft, _, err := e.wiki.SaveDraft(authorID, sess.PageID, sess.LockToken, sess.DraftVersion, title, tags, content)
	if err != nil {
		e.t.Fatalf("SaveDraft(%q): %v", path, err)
	}
	if _, err := e.wiki.Publish(authorID, sess.PageID, sess.LockToken, 0, draft.DraftVersion, draft.Title, draft.Tags, draft.Content); err != nil {
		e.t.Fatalf("Publish(%q): %v", path, err)
	}
}

var metaCSRFRe = regexp.MustCompile(`<meta name="csrf-token" content="([^"]*)">`)

func extractMetaCSRF(t *testing.T, body []byte) string {
	t.Helper()
	m := metaCSRFRe.FindSubmatch(body)
	if m == nil {
		return ""
	}
	return string(m[1])
}

var editorConfigRe = regexp.MustCompile(`(?s)<script type="application/json" id="editor-config">(.*?)</script>`)

func extractEditorConfig(t *testing.T, body []byte) map[string]any {
	t.Helper()
	m := editorConfigRe.FindSubmatch(body)
	if m == nil {
		t.Fatalf("editor config script not found in body")
	}
	var cfg map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(m[1]), &cfg); err != nil {
		t.Fatalf("decode editor config: %v\nraw: %s", err, m[1])
	}
	return cfg
}

func multipartUpload(t *testing.T, field, filename string, data []byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile(field, filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write multipart: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	return buf.Bytes(), w.FormDataContentType()
}

func (e *testEnv) uploadAsset(sess *auth.Session, cookie *http.Cookie, filename string, data []byte) *httptest.ResponseRecorder {
	e.t.Helper()
	body, ct := multipartUpload(e.t, "file", filename, data)
	headers := map[string]string{}
	if sess != nil {
		headers["X-CSRF-Token"] = sess.CSRFToken
	}
	return e.doRequest(http.MethodPost, "/api/assets", body, ct, []*http.Cookie{cookie}, headers, "")
}

func assertNoInlineHandlers(t *testing.T, body []byte) {
	t.Helper()
	re := regexp.MustCompile(`(?i)<[a-z][^>]*\s(?:on[a-z]+|style)\s*=\s*["']`)
	if loc := re.Find(body); loc != nil {
		t.Errorf("response body contains forbidden inline attribute: %q", loc)
	}
}

func assertScriptsExternalOrJSON(t *testing.T, body []byte) {
	t.Helper()
	re := regexp.MustCompile(`(?i)<script\b([^>]*)>`)
	for _, m := range re.FindAllSubmatch(body, -1) {
		attrs := strings.ToLower(string(m[1]))
		if strings.Contains(attrs, `src="/static/`) || strings.Contains(attrs, `src='/static/`) {
			continue
		}
		if strings.Contains(attrs, `type="application/json"`) &&
			(strings.Contains(attrs, `id="editor-config"`) || strings.Contains(attrs, `id="i18n"`)) {
			continue
		}
		t.Errorf("inline or unexpected script tag found: <script%s>", m[1])
	}
}

func assertSecurityHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self'",
		"img-src 'self'",
		"object-src 'none'",
		"base-uri 'none'",
		"frame-ancestors 'none'",
		"form-action 'self'",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP %q missing %q", csp, want)
		}
	}
	if strings.Contains(csp, "unsafe-eval") {
		t.Errorf("CSP must not contain unsafe-eval: %q", csp)
	}
	// Mermaid requires inline styles in its SVG; only style-src may contain
	// 'unsafe-inline' and script-src must remain strictly 'self'.
	if !strings.Contains(csp, "style-src 'self' 'unsafe-inline'") {
		t.Errorf("CSP style-src missing narrow inline-style allowance: %q", csp)
	}
	for _, directive := range strings.Split(csp, ";") {
		directive = strings.TrimSpace(directive)
		if strings.Contains(directive, "unsafe-inline") && !strings.HasPrefix(directive, "style-src ") {
			t.Errorf("CSP directive may not allow unsafe-inline: %q", directive)
		}
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q, want DENY", got)
	}
	if rec.Header().Get("Referrer-Policy") == "" {
		t.Error("missing Referrer-Policy")
	}
	if rec.Header().Get("Permissions-Policy") == "" {
		t.Error("missing Permissions-Policy")
	}
}

func decodeJSONBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v; body=%q", err, rec.Body.String())
	}
	return out
}
