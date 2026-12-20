package web

import (
	"regexp"
	"strings"
	"testing"
)

func TestEmbeddedAssetsUseContentHashedURLs(t *testing.T) {
	hashURL := regexp.MustCompile(`^/static/[A-Za-z0-9_./-]+\?v=[0-9a-f]{12}$`)
	for _, path := range []string{
		"/static/css/app.css",
		"/static/js/app.js",
		"/static/js/auth.js",
		"/static/js/mcp.js",
		"/static/js/editor.bundle.js",
		"/static/vendor/alpine.csp.min.js",
	} {
		got := assetURL(path)
		if !hashURL.MatchString(got) {
			t.Errorf("assetURL(%q) = %q, want content hash query", path, got)
		}
		if strings.Count(got, "?v=") != 1 || !strings.HasPrefix(got, path+"?v=") {
			t.Errorf("assetURL(%q) = %q has unexpected shape", path, got)
		}
	}
	if got := assetURL("/other/x"); got != "/other/x" {
		t.Errorf("assetURL should leave non-static paths unchanged, got %q", got)
	}
	if got := assetURL("/static/does-not-exist.css"); got != "/static/does-not-exist.css" {
		t.Errorf("assetURL missing asset = %q, want unchanged path", got)
	}

	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("docs/page", "author-aaaaaa", "Doc Page", nil, "Body.")
	_, cookie := env.sessionFor("author-aaaaaa")

	home := env.get("/").Body.String()
	for _, want := range []string{
		`href="/static/css/app.css?v=`,
		`src="/static/js/app.js?v=`,
		`src="/static/vendor/alpine.csp.min.js?v=`,
	} {
		if !strings.Contains(home, want) {
			t.Errorf("home missing hashed asset reference %q", want)
		}
	}
	// Home no longer repeats the site name/tagline header.
	if strings.Contains(extractMain(t, home), `<header class="page-header">`) {
		t.Errorf("home main must not contain the site name/tagline header:\n%s", home)
	}
	login := env.get("/login").Body.String()
	if !strings.Contains(login, `src="/static/js/auth.js?v=`) {
		t.Errorf("login page missing hashed auth.js")
	}
	editor := env.get("/docs/page/edit", cookie).Body.String()
	if !strings.Contains(editor, `src="/static/js/editor.bundle.js?v=`) {
		t.Errorf("editor page missing hashed editor bundle")
	}
	profile := env.get("/author/author-aaaaaa", cookie).Body.String()
	for _, want := range []string{`src="/static/js/auth.js?v=`, `src="/static/js/mcp.js?v=`} {
		if !strings.Contains(profile, want) {
			t.Errorf("profile missing hashed script %q", want)
		}
	}

	sw, err := readEmbedded("static/sw.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mobiki-static-v3", "cache: 'no-cache'"} {
		if !strings.Contains(string(sw), want) {
			t.Errorf("service worker missing %q", want)
		}
	}
}

func extractMain(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, "<main")
	end := strings.Index(body, "</main>")
	if start < 0 || end < start {
		t.Fatalf("body has no main element")
	}
	return body[start:end]
}
