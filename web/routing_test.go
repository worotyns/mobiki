package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublicRoutesLandingAndPWA(t *testing.T) {
	env := newTestEnv(t)

	// Landing page when no "home" page exists.
	rec := env.get("/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"Test Wiki", "Sections", "No sections yet.", "Recently changed", "No pages yet.", "Sign in"} {
		if !strings.Contains(body, want) {
			t.Errorf("landing page missing %q", want)
		}
	}
	main := body[strings.Index(body, "<main"):strings.Index(body, "</main>")]
	if strings.Contains(main, `action="/search"`) || strings.Contains(main, `action="/create"`) || strings.Contains(main, `action="/new"`) {
		t.Error("home main content must not contain search or create forms")
	}
	assertSecurityHeaders(t, rec)
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertNoInlineHandlers(t, rec.Body.Bytes())
	if strings.Contains(body, "editor.bundle.js") {
		t.Error("landing page must not load the editor bundle")
	}
	if strings.Contains(body, "/static/js/auth.js") {
		t.Error("landing page should not load auth.js")
	}

	// GET never creates pages.
	entries, err := os.ReadDir(filepath.Join(env.dir, "pages"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("GET / created page files: %v", entries)
	}

	// 404 create screen.
	rec = env.get("/missing-page")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /missing-page = %d, want 404", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Create this page") || !strings.Contains(rec.Body.String(), "/login?next=") {
		t.Errorf("missing create screen: %s", rec.Body.String())
	}
	entries, _ = os.ReadDir(filepath.Join(env.dir, "pages"))
	if len(entries) != 0 {
		t.Fatal("GET missing page created files")
	}

	// Invalid paths and reserved conflicts.
	for _, target := range []string{"/Bad", "/foo//bar", "/foo/", "/login/extra", "/recent/edit", "/../etc/passwd"} {
		rec := env.get(target)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400", target, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "Invalid page path") {
			t.Errorf("GET %s missing invalid-path message", target)
		}
	}

	// Healthz.
	rec = env.get("/healthz")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "ok" {
		t.Fatalf("healthz = %d %q", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "data") {
		t.Fatal("healthz leaked sensitive data")
	}

	// Empty indices screens.
	if rec := env.get("/recent"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "No pages yet") {
		t.Fatalf("GET /recent = %d %q", rec.Code, rec.Body.String())
	}
	if rec := env.get("/search?q="); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Search the wiki") {
		t.Fatalf("GET /search empty = %d", rec.Code)
	}
	if rec := env.get("/random"); rec.Code != http.StatusFound || rec.Header().Get("Location") != "/" {
		t.Fatalf("GET /random empty = %d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := env.get("/login"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Create author with passkey") {
		t.Fatalf("GET /login = %d", rec.Code)
	}
	if rec := env.get("/register"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "display_name") {
		t.Fatalf("GET /register = %d", rec.Code)
	}
	if rec := env.get("/login"); !strings.Contains(rec.Body.String(), "/static/js/auth.js") {
		t.Error("login page missing auth.js")
	}

	// Method not allowed with Allow header.
	rec = env.doRequest(http.MethodPut, "/recent", nil, "", nil, nil, "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" {
		t.Fatalf("PUT /recent = %d Allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
	rec = env.doRequest(http.MethodDelete, "/api/draft", nil, "", nil, nil, "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
		t.Fatalf("DELETE /api/draft = %d Allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("API error Content-Type = %q", ct)
	}
	rec = env.doRequest(http.MethodPost, "/healthz", nil, "", nil, nil, "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" {
		t.Fatalf("POST /healthz = %d Allow=%q", rec.Code, rec.Header().Get("Allow"))
	}
	rec = env.doRequest(http.MethodDelete, "/static/css/app.css", nil, "", nil, nil, "")
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET" {
		t.Fatalf("DELETE static = %d Allow=%q", rec.Code, rec.Header().Get("Allow"))
	}

	// Unknown API returns JSON 404.
	rec = env.get("/api/nope")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /api/nope = %d, want 404", rec.Code)
	}
	if out := decodeJSONBody(t, rec); out["code"] != "not_found" {
		t.Fatalf("unknown API body = %v", out)
	}

	// PWA manifest and service worker.
	rec = env.get("/manifest.webmanifest")
	if rec.Code != http.StatusOK {
		t.Fatalf("manifest = %d", rec.Code)
	}
	var manifest struct {
		Name      string `json:"name"`
		ShortName string `json:"short_name"`
		StartURL  string `json:"start_url"`
		Scope     string `json:"scope"`
		Display   string `json:"display"`
		Icons     []struct {
			Src   string `json:"src"`
			Sizes string `json:"sizes"`
			Type  string `json:"type"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &manifest); err != nil {
		t.Fatalf("manifest JSON: %v", err)
	}
	if manifest.StartURL != "/" || manifest.Scope != "/" || manifest.Display != "standalone" {
		t.Fatalf("manifest fields = %+v", manifest)
	}
	if len(manifest.Icons) < 2 {
		t.Fatalf("manifest icons = %+v", manifest.Icons)
	}
	sizes := map[string]bool{}
	for _, icon := range manifest.Icons {
		sizes[icon.Sizes] = true
		if icon.Type != "image/png" {
			t.Errorf("icon type = %q", icon.Type)
		}
	}
	if !sizes["192x192"] || !sizes["512x512"] {
		t.Fatalf("manifest sizes = %v", sizes)
	}

	rec = env.get("/sw.js")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "CACHE_NAME") {
		t.Fatalf("sw.js = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "pathname.startsWith('/static/')") {
		t.Error("sw.js does not limit caching to /static/")
	}

	// Static files and icons.
	for _, tc := range []struct {
		path string
		ct   string
	}{
		{"/static/css/app.css", "text/css"},
		{"/static/js/app.js", "text/javascript"},
		{"/static/js/auth.js", "text/javascript"},
		{"/static/vendor/alpine.csp.min.js", "text/javascript"},
		{"/static/js/editor.bundle.js", "text/javascript"},
		{"/static/icons/icon-192.png", "image/png"},
		{"/static/icons/icon-512.png", "image/png"},
		{"/favicon.ico", "image/png"},
	} {
		rec := env.get(tc.path)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s = %d", tc.path, rec.Code)
			continue
		}
		if !strings.HasPrefix(rec.Header().Get("Content-Type"), tc.ct) {
			t.Errorf("GET %s Content-Type = %q, want prefix %q", tc.path, rec.Header().Get("Content-Type"), tc.ct)
		}
		if rec.Header().Get("Cache-Control") == "" {
			t.Errorf("GET %s missing Cache-Control", tc.path)
		}
	}
	if rec := env.get("/static/icons/icon-192.png"); len(rec.Body.Bytes()) < 8 || string(rec.Body.Bytes()[:8]) != "\x89PNG\r\n\x1a\n" {
		t.Error("icon-192 is not a PNG")
	}
	if rec := env.get("/static/icons/icon-512.png"); len(rec.Body.Bytes()) < 8 || string(rec.Body.Bytes()[:8]) != "\x89PNG\r\n\x1a\n" {
		t.Error("icon-512 is not a PNG")
	}
	if rec := env.get("/static/missing.css"); rec.Code != http.StatusNotFound {
		t.Errorf("missing static = %d, want 404", rec.Code)
	}
	if rec := env.get("/static/"); rec.Code != http.StatusNotFound {
		t.Errorf("static dir = %d, want 404", rec.Code)
	}

	// Asset 404s.
	for _, target := range []string{"/assets/", "/assets/nope", "/assets/asset-abcdef123456", "/assets/../x"} {
		if rec := env.get(target); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, rec.Code)
		}
	}
}

func TestHomeIsAlwaysSystemLandingAndHomePageStaysAtHome(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("home", "author-aaaaaa", "Welcome Home", []string{"start"}, "<!-- block:block-b1 -->\nWelcome to **the wiki** UNIQUE_HOME_MARKER\n")

	// "/" is always the system home (sections + recent), never the home page.
	rec := env.get("/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<strong>the wiki</strong>") || strings.Contains(body, "<article") || strings.Contains(body, "UNIQUE_HOME_MARKER\n") {
		t.Fatal("GET / must not render the home page content")
	}
	if strings.Contains(body, "/home/history") || strings.Contains(body, "/login?next=%2Fhome%2Fedit") {
		t.Fatal("GET / must not render home page actions")
	}
	for _, want := range []string{"Sections", "Recently changed", "Welcome Home"} {
		if !strings.Contains(body, want) {
			t.Errorf("system home missing %q", want)
		}
	}
	main := body[strings.Index(body, "<main"):strings.Index(body, "</main>")]
	if strings.Contains(main, `action="/search"`) || strings.Contains(main, `action="/create"`) || strings.Contains(main, `action="/new"`) {
		t.Error("system home must not contain search or create forms in main")
	}
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())

	// The legacy home page remains an ordinary page at /home.
	rec = env.get("/home")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /home = %d", rec.Code)
	}
	body = rec.Body.String()
	if !strings.Contains(body, "Welcome Home") || !strings.Contains(body, "<strong>the wiki</strong>") {
		t.Fatalf("home page not rendered at /home: %s", body)
	}
	if !strings.Contains(body, "/home/history") || !strings.Contains(body, "/login?next=%2Fhome%2Fedit") {
		t.Error("home page links should target /home/...")
	}
	if !strings.Contains(body, "/login?next=%2Fhome%2Fedit") {
		t.Errorf("anonymous edit link missing login next: %s", body)
	}
	// The home page is a normal page, not an auto section index.
	if strings.Contains(body, "This is an automatic section index") {
		t.Error("GET /home rendered a section auto-index instead of the page")
	}
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
}

func TestCorruptPageReturns500(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("broken", "author-aaaaaa", "Broken", nil, "<!-- block:block-b1 -->\nOriginal content\n")
	manifestPath := filepath.Join(env.dir, "pages", "broken", "current.json")
	if err := os.WriteFile(manifestPath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := env.get("/broken")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET corrupt page = %d, want 500", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "This page&#39;s data could not be loaded") && !strings.Contains(body, "This page's data could not be loaded") {
		t.Errorf("corrupt page missing error message: %s", body)
	}
	if strings.Contains(body, "Create this page") {
		t.Error("corrupt page must not show create screen")
	}
	assertSecurityHeaders(t, rec)

	// History of corrupt page also returns 500 when broken index is marked, or
	// a storage-level corrupt error via rebuild.
	if err := env.wiki.RebuildIndexes(); err != nil {
		t.Fatalf("RebuildIndexes: %v", err)
	}
	rec = env.get("/broken/history")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET corrupt history = %d, want 500", rec.Code)
	}
}

func TestGetAndCreateFlowsDoNotCreatePagesImplicitly(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	// Authenticated missing page edit shows create form without creating a page or draft.
	rec := env.get("/fresh-page/edit", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /fresh-page/edit = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Create page") || !strings.Contains(body, `action="/fresh-page/create"`) || !strings.Contains(body, "csrf_token") {
		t.Fatalf("missing create form: %s", body)
	}
	if entries, _ := os.ReadDir(filepath.Join(env.dir, "pages")); len(entries) != 0 {
		t.Fatal("GET edit created pages")
	}
	if entries, _ := os.ReadDir(filepath.Join(env.dir, "drafts")); len(entries) != 0 {
		t.Fatal("GET edit created a draft")
	}

	// Missing page returns 404 create screen even for authenticated user.
	rec = env.get("/fresh-page", cookie)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `href="/fresh-page/edit"`) {
		t.Fatalf("GET missing authenticated = %d", rec.Code)
	}

	// POST create with CSRF form field starts a draft and redirects to edit.
	rec = env.postForm(sess, cookie, "/fresh-page/create", map[string][]string{"title": {"Fresh Title"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/fresh-page/edit" {
		t.Fatalf("POST /fresh-page/create = %d location=%q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	// Still not published; page GET remains 404.
	rec = env.get("/fresh-page", cookie)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET unpublished new page = %d, want 404", rec.Code)
	}
	draftEntries, _ := os.ReadDir(filepath.Join(env.dir, "drafts"))
	if len(draftEntries) != 1 {
		t.Fatalf("expected one draft, got %d", len(draftEntries))
	}

	// Edit now loads the editor config for the new draft.
	rec = env.get("/fresh-page/edit", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /fresh-page/edit after create = %d", rec.Code)
	}
	cfg := extractEditorConfig(t, rec.Body.Bytes())
	tags, _ := cfg["tags"].([]any)
	if len(tags) != 0 {
		t.Fatalf("editor config tags = %v", cfg["tags"])
	}
	if cfg["isNew"] != true || cfg["title"] != "Fresh Title" || cfg["path"] != "fresh-page" {
		t.Fatalf("editor config = %+v", cfg)
	}

	// POST /create validates path, redirects to edit, and never publishes.
	rec = env.postForm(sess, cookie, "/create", map[string][]string{"path": {"Bad Path"}, "title": {"Nope"}})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid page path") {
		t.Fatalf("POST /create invalid = %d", rec.Code)
	}
	env.addAuthor("author-bbbbbb", "Bob Jones")
	sessA, cookieA := env.sessionFor("author-aaaaaa")
	rec = env.postForm(sessA, cookieA, "/create", map[string][]string{"path": {"other-page"}, "title": {"Other"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/other-page/edit" {
		t.Fatalf("POST /create valid = %d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := env.get("/other-page"); rec.Code != http.StatusNotFound {
		t.Fatalf("GET /create-created page before publish = %d, want 404", rec.Code)
	}
}
