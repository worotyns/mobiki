package web

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/worotyns/mobiki/internal/config"
)

func extractMetaByName(t *testing.T, body, name string) string {
	t.Helper()
	re := regexp.MustCompile(`<meta name="` + regexp.QuoteMeta(name) + `" content="([^"]*)">`)
	matches := re.FindAllStringSubmatch(body, -1)
	if len(matches) != 1 {
		t.Fatalf("expected exactly one meta[name=%q], found %d in:\n%s", name, len(matches), body)
	}
	return matches[0][1]
}

func extractCanonical(t *testing.T, body string) string {
	t.Helper()
	re := regexp.MustCompile(`<link rel="canonical" href="([^"]*)">`)
	matches := re.FindAllStringSubmatch(body, -1)
	if len(matches) != 1 {
		t.Fatalf("expected exactly one canonical link, found %d in:\n%s", len(matches), body)
	}
	return matches[0][1]
}

func TestContentPageAutoSEO(t *testing.T) {
	env := newTestEnv(t, func(ec *envConfig) {
		ec.baseURL = "https://wiki.example.com/prefix/"
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("docs/getting-started", "author-aaaaaa", "Getting Started", []string{"Go", "Wiki Basics"},
		"# Intro\n\nThis is **the** guide to self-hosting. Read [the docs](https://example.com) or [[other-page]].\n\n- item one\n- item two\n\n```go\nfmt.Println(\"hidden\")\n```\n")

	rec := env.get("/docs/getting-started")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET content page = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<title>Getting Started · Test Wiki</title>") {
		t.Errorf("missing/incorrect title:\n%s", body)
	}
	desc := extractMetaByName(t, body, "description")
	for _, want := range []string{"Intro", "self-hosting", "other-page", "item one"} {
		if !strings.Contains(desc, want) {
			t.Errorf("description missing %q: %q", want, desc)
		}
	}
	for _, bad := range []string{"**", "[[", "](", "<", ">", "<script>"} {
		if strings.Contains(desc, bad) {
			t.Errorf("description contains markup/noise %q: %q", bad, desc)
		}
	}
	keywords := extractMetaByName(t, body, "keywords")
	for _, want := range []string{"go", "wiki basics", "getting", "started", "intro", "guide", "hosting"} {
		if !strings.Contains(keywords, want) {
			t.Errorf("keywords missing %q: %q", want, keywords)
		}
	}
	for _, bad := range []string{"the", "to", "or"} {
		parts := strings.Split(keywords, ", ")
		for _, p := range parts {
			if p == bad {
				t.Errorf("keywords include stopword %q: %q", bad, keywords)
			}
		}
	}
	if got := extractCanonical(t, body); got != "https://wiki.example.com/prefix/docs/getting-started" {
		t.Errorf("canonical = %q", got)
	}
	if strings.Contains(body, `name="robots"`) {
		t.Error("content page should not be noindex")
	}
}

func TestLandingSEO(t *testing.T) {
	env := newTestEnv(t)
	rec := env.get("/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<title>Test Wiki</title>") {
		t.Errorf("landing title wrong:\n%s", body)
	}
	if desc := extractMetaByName(t, body, "description"); desc != "A lightweight, self-hosted wiki." {
		t.Errorf("landing description = %q", desc)
	}
	if keys := extractMetaByName(t, body, "keywords"); !strings.Contains(keys, "test") || !strings.Contains(keys, "wiki") {
		t.Errorf("landing keywords = %q", keys)
	}
	if got := extractCanonical(t, body); got != "http://localhost:8080/" {
		t.Errorf("landing canonical = %q", got)
	}
	if strings.Contains(body, `name="robots"`) {
		t.Error("landing should not be noindex")
	}
}

func TestHomePageSEO(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("home", "author-aaaaaa", "Welcome Home", []string{"start"},
		"# Welcome\n\nHello home body with useful words.\n")

	rec := env.get("/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<title>Test Wiki</title>") {
		t.Errorf("home title wrong:\n%s", body)
	}
	if desc := extractMetaByName(t, body, "description"); !strings.Contains(desc, "Welcome") || !strings.Contains(desc, "home body") {
		t.Errorf("home description = %q", desc)
	}
	if keys := extractMetaByName(t, body, "keywords"); !strings.Contains(keys, "start") || !strings.Contains(keys, "welcome") {
		t.Errorf("home keywords = %q", keys)
	}
	if got := extractCanonical(t, body); got != "http://localhost:8080/" {
		t.Errorf("home canonical = %q", got)
	}
}

func TestManualSEOSettings(t *testing.T) {
	env := newTestEnv(t, func(ec *envConfig) {
		ec.seo = config.SEOConfig{
			Mode:        "manual",
			Title:       "Manual SEO Title",
			Description: "Manual description for every page.",
			Keywords:    []string{"Alpha", "beta"},
		}
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("page", "author-aaaaaa", "Page Title", []string{"tag"}, "Body text with auto words.")

	rec := env.get("/page")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /page = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<title>Manual SEO Title</title>") {
		t.Errorf("manual title wrong:\n%s", body)
	}
	if desc := extractMetaByName(t, body, "description"); desc != "Manual description for every page." {
		t.Errorf("manual description = %q", desc)
	}
	if keys := extractMetaByName(t, body, "keywords"); keys != "alpha, beta" {
		t.Errorf("manual keywords = %q", keys)
	}
	if got := extractCanonical(t, body); got != "http://localhost:8080/page" {
		t.Errorf("manual canonical = %q", got)
	}

	// Manual title/description/keywords apply globally, including system pages.
	login := env.get("/login")
	if login.Code != http.StatusOK {
		t.Fatalf("GET /login = %d", login.Code)
	}
	loginBody := login.Body.String()
	if !strings.Contains(loginBody, "<title>Manual SEO Title</title>") {
		t.Errorf("manual global title missing on login")
	}
	if desc := extractMetaByName(t, loginBody, "description"); desc != "Manual description for every page." {
		t.Errorf("manual global description = %q", desc)
	}
	if robots := extractMetaByName(t, loginBody, "robots"); robots != "noindex" {
		t.Errorf("login robots = %q", robots)
	}
	if strings.Contains(loginBody, `rel="canonical"`) {
		t.Error("system page should not render canonical")
	}
}

func TestManualSEOEmptyFieldsFallbackToAuto(t *testing.T) {
	env := newTestEnv(t, func(ec *envConfig) {
		ec.seo = config.SEOConfig{Mode: "manual"}
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("fallback", "author-aaaaaa", "Fallback Page", []string{"topic"},
		"Some unique content for the automatic fallback description.")

	rec := env.get("/fallback")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /fallback = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<title>Fallback Page · Test Wiki</title>") {
		t.Errorf("fallback title wrong:\n%s", body)
	}
	if desc := extractMetaByName(t, body, "description"); !strings.Contains(desc, "unique content") {
		t.Errorf("fallback description = %q", desc)
	}
	if keys := extractMetaByName(t, body, "keywords"); !strings.Contains(keys, "topic") || !strings.Contains(keys, "fallback") {
		t.Errorf("fallback keywords = %q", keys)
	}
}

func TestSEOEscapingXSS(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	title := `</title><script>alert(1)</script> & "quoted"`
	tag := `"><img src=x onerror=alert(1)>`
	content := "Hello <script>alert(2)</script> \"quotes\" & <b>bold</b> text."
	env.publishPage("xss", "author-aaaaaa", title, []string{tag}, content)

	rec := env.get("/xss")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /xss = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<script>alert(1)") || strings.Contains(body, "<script>alert(2)") {
		t.Errorf("raw script leaked into page:\n%s", body)
	}
	if strings.Contains(body, `"><img`) {
		t.Errorf("raw attribute breakout leaked:\n%s", body)
	}
	if strings.Count(body, `<meta name="description"`) != 1 {
		t.Errorf("expected a single meta description")
	}
	desc := extractMetaByName(t, body, "description")
	if strings.Contains(desc, "<") || strings.Contains(desc, ">") || strings.Contains(desc, "onerror") {
		t.Errorf("description contains raw HTML: %q", desc)
	}
	keywords := extractMetaByName(t, body, "keywords")
	if strings.Contains(keywords, "<") || strings.Contains(keywords, ">") {
		t.Errorf("keywords contain raw HTML: %q", keywords)
	}
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertNoInlineHandlers(t, rec.Body.Bytes())
}

func TestSystemPagesNoIndexAndSafeDescriptions(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("docs/page", "author-aaaaaa", "Docs Page", []string{"docs"}, "Private-ish body should not leak into system meta.")

	cases := []struct {
		path        string
		title       string
		descPart    string
		status      int
		wantNoIndex bool
	}{
		{"/login", "Sign in · Test Wiki", "Sign in to Test Wiki", http.StatusOK, true},
		{"/search?q=docs", "Search · Test Wiki", "Search pages on Test Wiki", http.StatusOK, true},
		{"/docs/page/history", "History of Docs Page · Test Wiki", "Revision history of Docs Page", http.StatusOK, true},
		{"/docs/page/revisions/1", "Docs Page — revision 1 · Test Wiki", "Revision 1 of Docs Page", http.StatusOK, true},
		{"/missing-page", "Page not found · Test Wiki", "does not exist", http.StatusNotFound, true},
		{"/recent", "Recent changes · Test Wiki", "Recently updated pages", http.StatusOK, false},
	}
	for _, tc := range cases {
		rec := env.get(tc.path)
		if rec.Code != tc.status {
			t.Errorf("GET %s = %d, want %d", tc.path, rec.Code, tc.status)
			continue
		}
		body := rec.Body.String()
		if !strings.Contains(body, "<title>"+tc.title+"</title>") {
			t.Errorf("GET %s title missing %q", tc.path, tc.title)
		}
		desc := extractMetaByName(t, body, "description")
		if !strings.Contains(desc, tc.descPart) {
			t.Errorf("GET %s description = %q, want %q", tc.path, desc, tc.descPart)
		}
		if strings.Contains(desc, "Private-ish body") {
			t.Errorf("GET %s leaked page body into meta description", tc.path)
		}
		if tc.wantNoIndex {
			if robots := extractMetaByName(t, body, "robots"); robots != "noindex" {
				t.Errorf("GET %s robots = %q, want noindex", tc.path, robots)
			}
		} else if strings.Contains(body, `name="robots"`) {
			t.Errorf("GET %s should not be noindex", tc.path)
		}
		if strings.Contains(body, `rel="canonical"`) {
			t.Errorf("GET %s system page should not render canonical", tc.path)
		}
	}
}
