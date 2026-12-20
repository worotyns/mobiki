package web

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const defaultIconLink = `<link rel="icon" href="/static/icons/icon-192.png" type="image/png">`
const defaultAppleIconLink = `<link rel="apple-touch-icon" href="/static/icons/icon-192.png">`

func assertFaviconLinks(t *testing.T, body string, href, typ string) {
	t.Helper()
	wantIcon := `<link rel="icon" href="` + href + `"`
	if typ != "" {
		wantIcon += ` type="` + typ + `"`
	}
	wantIcon += `>`
	wantApple := `<link rel="apple-touch-icon" href="` + href + `">`
	if !strings.Contains(body, wantIcon) {
		t.Errorf("layout missing %s", wantIcon)
	}
	if !strings.Contains(body, wantApple) {
		t.Errorf("layout missing %s", wantApple)
	}
}

// withFavicon rebuilds the server over the same services with a raw favicon
// value, deliberately bypassing config.Validate to exercise web-layer fallback.
func withFavicon(t *testing.T, env *testEnv, favicon string) *testEnv {
	t.Helper()
	cfg := env.cfg
	cfg.Favicon = favicon
	logger := slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
	srv, err := New(cfg, env.wiki, env.auth, env.assets,
		WithLogger(logger),
		WithClock(env.clock.Now),
	)
	if err != nil {
		t.Fatalf("web.New with favicon %q: %v", favicon, err)
	}
	env.cfg = cfg
	env.srv = srv
	env.handler = srv.Handler()
	return env
}

func TestFaviconDefault(t *testing.T) {
	env := newTestEnv(t)

	page := env.get("/login")
	if page.Code != http.StatusOK {
		t.Fatalf("GET /login = %d", page.Code)
	}
	assertFaviconLinks(t, page.Body.String(), defaultFaviconHref, defaultFaviconType)
	if !strings.Contains(page.Body.String(), defaultIconLink) || !strings.Contains(page.Body.String(), defaultAppleIconLink) {
		t.Fatalf("default favicon links missing from layout")
	}

	rec := env.get("/favicon.ico")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /favicon.ico = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("/favicon.ico Content-Type = %q, want image/png", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "max-age=") {
		t.Errorf("/favicon.ico Cache-Control = %q", cc)
	}
	if body := rec.Body.Bytes(); len(body) < 8 || string(body[:8]) != "\x89PNG\r\n\x1a\n" {
		t.Errorf("/favicon.ico body is not a PNG")
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Errorf("default /favicon.ico must not redirect, Location = %q", loc)
	}

	head := env.doRequest(http.MethodHead, "/favicon.ico", nil, "", nil, nil, "")
	if head.Code != http.StatusOK {
		t.Fatalf("HEAD /favicon.ico = %d, want 200", head.Code)
	}
	if ct := head.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("HEAD /favicon.ico Content-Type = %q, want image/png", ct)
	}
	if head.Body.Len() != 0 {
		t.Errorf("HEAD /favicon.ico body length = %d, want 0", head.Body.Len())
	}
}

func TestFaviconConfiguredStatic(t *testing.T) {
	env := newTestEnv(t, func(ec *envConfig) {
		ec.favicon = "/static/icons/icon-512.png"
	})

	page := env.get("/login")
	if page.Code != http.StatusOK {
		t.Fatalf("GET /login = %d", page.Code)
	}
	assertFaviconLinks(t, page.Body.String(), "/static/icons/icon-512.png", "image/png")
	if strings.Contains(page.Body.String(), "/static/icons/icon-192.png") {
		t.Fatal("default icon still present in configured layout")
	}

	rec := env.get("/favicon.ico")
	if rec.Code != http.StatusFound {
		t.Fatalf("GET /favicon.ico = %d, want 302", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/static/icons/icon-512.png" {
		t.Errorf("Location = %q", loc)
	}
	if cc := rec.Header().Get("Cache-Control"); cc == "" {
		t.Error("configured /favicon.ico missing Cache-Control")
	}

	head := env.doRequest(http.MethodHead, "/favicon.ico", nil, "", nil, nil, "")
	if head.Code != http.StatusFound {
		t.Fatalf("HEAD /favicon.ico = %d, want 302", head.Code)
	}
	if loc := head.Header().Get("Location"); loc != "/static/icons/icon-512.png" {
		t.Errorf("HEAD Location = %q", loc)
	}
	if head.Body.Len() != 0 {
		t.Errorf("HEAD /favicon.ico body length = %d, want 0", head.Body.Len())
	}

	target := env.get(rec.Header().Get("Location"))
	if target.Code != http.StatusOK {
		t.Fatalf("GET %s = %d", rec.Header().Get("Location"), target.Code)
	}
	if ct := target.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("target Content-Type = %q", ct)
	}
	if body := target.Body.Bytes(); len(body) < 8 || string(body[:8]) != "\x89PNG\r\n\x1a\n" {
		t.Error("configured static favicon target is not a PNG")
	}
}

func TestFaviconConfiguredAsset(t *testing.T) {
	env := newTestEnv(t)
	data, err := readEmbedded("static/icons/icon-192.png")
	if err != nil {
		t.Fatal(err)
	}
	meta, err := env.assets.Save(bytes.NewReader(data), "favicon.png", "author-test")
	if err != nil {
		t.Fatal(err)
	}
	env = withFavicon(t, env, "/assets/"+meta.AssetID)

	page := env.get("/login")
	if page.Code != http.StatusOK {
		t.Fatalf("GET /login = %d", page.Code)
	}
	assertFaviconLinks(t, page.Body.String(), "/assets/"+meta.AssetID, "image/png")

	rec := env.get("/favicon.ico")
	if rec.Code != http.StatusFound {
		t.Fatalf("GET /favicon.ico = %d, want 302", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/assets/"+meta.AssetID {
		t.Errorf("Location = %q", loc)
	}

	target := env.get(rec.Header().Get("Location"))
	if target.Code != http.StatusOK {
		t.Fatalf("GET %s = %d", rec.Header().Get("Location"), target.Code)
	}
	if ct := target.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("asset target Content-Type = %q", ct)
	}

	head := env.doRequest(http.MethodHead, "/favicon.ico", nil, "", nil, nil, "")
	if head.Code != http.StatusFound || head.Body.Len() != 0 {
		t.Fatalf("HEAD /favicon.ico = %d body=%d, want 302 empty", head.Code, head.Body.Len())
	}
}

func TestFaviconFallsBackForMissingTargets(t *testing.T) {
	cases := []struct {
		name    string
		favicon string
	}{
		{name: "missing static", favicon: "/static/icons/missing.png"},
		{name: "missing asset", favicon: "/assets/asset-abcdef123456"},
		{name: "invalid external", favicon: "https://evil.example/favicon.ico"},
		{name: "invalid traversal", favicon: "/static/../icons/icon-192.png"},
		{name: "invalid protocol relative", favicon: "//evil.example/favicon.ico"},
		{name: "invalid script", favicon: "javascript:alert(1)"},
		{name: "invalid data", favicon: "data:image/png;base64,AAAA"},
		{name: "xss attempt", favicon: `/static/icons/x.png" onerror="alert(1)`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := withFavicon(t, newTestEnv(t), tc.favicon)
			page := env.get("/login")
			if page.Code != http.StatusOK {
				t.Fatalf("GET /login = %d", page.Code)
			}
			body := page.Body.String()
			assertFaviconLinks(t, body, defaultFaviconHref, defaultFaviconType)
			if strings.Contains(body, "onerror=") || strings.Contains(body, "evil.example") {
				t.Fatal("unsafe favicon leaked into layout")
			}

			rec := env.get("/favicon.ico")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /favicon.ico = %d, want 200 fallback", rec.Code)
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Errorf("fallback /favicon.ico Location = %q, want empty", loc)
			}
			if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
				t.Errorf("fallback /favicon.ico Content-Type = %q", ct)
			}
			if body := rec.Body.Bytes(); len(body) < 8 || string(body[:8]) != "\x89PNG\r\n\x1a\n" {
				t.Error("fallback /favicon.ico is not a PNG")
			}
		})
	}
}

func TestFaviconFallsBackForNonImageAsset(t *testing.T) {
	env := newTestEnv(t)
	meta, err := env.assets.Save(strings.NewReader("hello world"), "notes.txt", "author-test")
	if err != nil {
		t.Fatal(err)
	}
	if meta.Kind == "images" {
		t.Fatalf("text asset unexpectedly saved as image: %+v", meta)
	}
	env = withFavicon(t, env, "/assets/"+meta.AssetID)

	page := env.get("/login")
	assertFaviconLinks(t, page.Body.String(), defaultFaviconHref, defaultFaviconType)

	rec := env.get("/favicon.ico")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /favicon.ico = %d, want 200 fallback", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("fallback Content-Type = %q", ct)
	}
}

func TestFaviconMethodNotAllowed(t *testing.T) {
	env := newTestEnv(t)
	rec := env.doRequest(http.MethodPut, "/favicon.ico", nil, "", nil, nil, "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT /favicon.ico = %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); !strings.Contains(allow, "GET") {
		t.Errorf("Allow = %q", allow)
	}
}

func TestFaviconTemplateEscaping(t *testing.T) {
	env := newTestEnv(t)
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	rec := httptest.NewRecorder()
	env.srv.render(rec, req, http.StatusOK, "error.html", pageData{
		Favicon:     `/static/icons/x.png" onmouseover="alert(1)`,
		FaviconType: `image/png" onerror="alert(1)`,
		Data:        errorView{Heading: "Test", Message: "Test"},
	})
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("render status = %d, body: %s", rec.Code, body)
	}
	if strings.Contains(body, `onmouseover="alert(1)"`) || strings.Contains(body, `onerror="alert(1)"`) {
		t.Fatalf("template did not escape favicon attributes")
	}
	if !strings.Contains(body, "&#34;") && !strings.Contains(body, "ZgotmplZ") && !strings.Contains(body, "&quot;") {
		t.Fatalf("expected escaped or sanitized favicon in output")
	}
}

func TestFaviconStaticTypeLookup(t *testing.T) {
	cases := map[string]string{
		".png":  "image/png",
		".PNG":  "image/png",
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".gif":  "image/gif",
		".webp": "image/webp",
		".ico":  "image/x-icon",
		".svg":  "image/svg+xml",
	}
	for ext, want := range cases {
		got, ok := faviconTypeForStatic(ext)
		if !ok || got != want {
			t.Errorf("faviconTypeForStatic(%q) = %q,%v; want %q,true", ext, got, ok, want)
		}
	}
	if _, ok := faviconTypeForStatic(".js"); ok {
		t.Error("faviconTypeForStatic accepted .js")
	}
}
