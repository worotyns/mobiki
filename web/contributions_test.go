package web

import (
	"bytes"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/worotyns/mobiki/internal/config"
	"github.com/worotyns/mobiki/internal/fsutil"
)

func TestContributionsPageContentMethodsAndSEO(t *testing.T) {
	env := newTestEnv(t)
	before, err := os.ReadDir(env.dir + "/pages")
	if err != nil {
		t.Fatal(err)
	}

	rec := env.get("/contributions")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /contributions = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("GET /contributions Content-Type = %q", ct)
	}
	body := rec.Body.String()

	for _, want := range []string{
		"<h1>Contributions</h1>",
		`href="https://github.com/worotyns/mobiki/issues/new/choose"`,
		`href="https://github.com/worotyns/mobiki/issues"`,
		`href="https://github.com/worotyns/mobiki"`,
		`href="https://github.com/worotyns/mobiki/blob/main/LICENSE"`,
		"We do not accept external contributions or pull requests.",
		"Pull requests will be closed without being merged.",
		`href="/login"`,
		`href="/create"`,
		"Wiki content vs software",
		"How to request a task",
		"What happens next",
		"What we do not accept",
		"MIT License",
		`class="external-link"`,
		`rel="noopener noreferrer"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("contributions body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "editor.bundle.js") {
		t.Error("contributions must not load the editor bundle")
	}
	main := body[strings.Index(body, "<main"):strings.Index(body, "</main>")]
	if strings.Contains(main, "<script") || strings.Contains(main, "<form") {
		t.Errorf("contributions main content must work without JS or forms:\n%s", main)
	}
	if strings.Contains(main, "style=") || strings.Contains(main, " onclick=") || strings.Contains(main, " onerror=") {
		t.Errorf("contributions main content must not contain inline styles or handlers:\n%s", main)
	}
	for _, ext := range []string{
		"https://github.com/worotyns/mobiki/issues/new/choose",
		"https://github.com/worotyns/mobiki/issues",
		"https://github.com/worotyns/mobiki",
		"https://github.com/worotyns/mobiki/blob/main/LICENSE",
	} {
		idx := strings.Index(body, `href="`+ext+`"`)
		if idx < 0 {
			t.Fatalf("missing external link %q", ext)
		}
		start := strings.LastIndex(body[:idx], "<a ")
		end := strings.Index(body[idx:], "</a>")
		if start < 0 || end < 0 {
			t.Fatalf("malformed external anchor for %q", ext)
		}
		anchor := body[start : idx+end+len("</a>")]
		if !strings.Contains(anchor, `class="external-link"`) || !strings.Contains(anchor, `rel="noopener noreferrer"`) {
			t.Errorf("external link %q missing class/rel: %s", ext, anchor)
		}
		if strings.Contains(anchor, "target=") {
			t.Errorf("external link %q must not use target: %s", ext, anchor)
		}
	}
	assertSecurityHeaders(t, rec)
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertNoInlineHandlers(t, rec.Body.Bytes())

	// System page SEO: indexable title + description, no canonical/OG/noindex.
	if !strings.Contains(body, "<title>Contributions · Test Wiki</title>") {
		t.Errorf("contributions title wrong:\n%s", body)
	}
	if desc := extractMetaByName(t, body, "description"); !strings.Contains(desc, "GitHub Issues") {
		t.Errorf("contributions description = %q", desc)
	}
	for _, bad := range []string{`name="robots"`, `rel="canonical"`, `property="og:title"`} {
		if strings.Contains(body, bad) {
			t.Errorf("contributions body must not contain %q", bad)
		}
	}

	// HEAD works, other methods return 405 with Allow: GET.
	head := env.doRequest(http.MethodHead, "/contributions", nil, "", nil, nil, "")
	if head.Code != http.StatusOK {
		t.Errorf("HEAD /contributions = %d, want 200", head.Code)
	}
	csrf, csrfCookie := env.anonCSRF()
	post := env.doRequest(http.MethodPost, "/contributions", []byte("x"), "application/x-www-form-urlencoded",
		[]*http.Cookie{csrfCookie}, map[string]string{"X-CSRF-Token": csrf}, "")
	if post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /contributions = %d, want 405", post.Code)
	}
	if got := post.Header().Get("Allow"); got != "GET" {
		t.Errorf("POST /contributions Allow = %q, want GET", got)
	}
	put := env.doRequest(http.MethodPut, "/contributions", nil, "", nil, nil, "")
	if put.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT /contributions = %d, want 405", put.Code)
	}
	if got := put.Header().Get("Allow"); got != "GET" {
		t.Errorf("PUT /contributions Allow = %q, want GET", got)
	}

	after, err := os.ReadDir(env.dir + "/pages")
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != len(after) {
		t.Fatalf("GET /contributions changed pages directory: before=%d after=%d", len(before), len(after))
	}
}

func TestContributionsEscapingAndTemplate(t *testing.T) {
	templates, err := loadTemplates()
	if err != nil {
		t.Fatalf("loadTemplates: %v", err)
	}
	tmpl := templates["contributions.html"]
	if tmpl == nil {
		t.Fatal("missing contributions.html template")
	}
	data := pageData{
		SiteName:        `<script>alert("site")</script>`,
		Title:           "Contributions",
		MetaTitle:       `</title><script>alert("title")</script>`,
		MetaDescription: `"><img src=x onerror=alert("desc")>`,
		Year:            2026,
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "base", data); err != nil {
		t.Fatalf("ExecuteTemplate: %v", err)
	}
	body := buf.String()
	for _, raw := range []string{`<script>alert(`, `<img src=x`, `"><img`, `onerror="`} {
		if strings.Contains(body, raw) {
			t.Errorf("hostile template value leaked raw %q:\n%s", raw, body)
		}
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("escaped hostile values missing:\n%s", body)
	}
	assertScriptsExternalOrJSON(t, buf.Bytes())
	assertNoInlineHandlers(t, buf.Bytes())

	env := newTestEnv(t, func(ec *envConfig) {
		ec.seo = config.SEOConfig{
			Mode:        "manual",
			Title:       `</title><script>alert(1)</script> & "quoted"`,
			Description: `"><img src=x onerror=alert(2)>`,
			Keywords:    []string{`<script>alert(3)</script>`},
		}
	})
	rec := env.get("/contributions")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /contributions with manual SEO = %d", rec.Code)
	}
	seoBody := rec.Body.String()
	for _, raw := range []string{`<script>alert(`, `"><img`, `<img src=x`, `onerror=`} {
		if strings.Contains(seoBody, raw) {
			t.Errorf("hostile manual SEO leaked raw %q:\n%s", raw, seoBody)
		}
	}
	if strings.Contains(seoBody, `name="robots"`) {
		t.Error("contributions must stay indexable even with manual SEO")
	}
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertNoInlineHandlers(t, rec.Body.Bytes())
}

func TestContributionsFooterLinkOnHomeAndProfile(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	for _, target := range []string{"/", "/contributions", "/author/author-aaaaaa"} {
		rec := env.get(target)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", target, rec.Code)
		}
		footer := footerHTML(t, rec.Body.String())
		if !strings.Contains(footer, `<a href="/contributions">Contributions</a>`) {
			t.Errorf("footer on %s missing Contributions link:\n%s", target, footer)
		}
	}
}

func TestContributionsReservedPath(t *testing.T) {
	for _, reserved := range []string{"contributions", "contributions/foo"} {
		if _, err := fsutil.NormalizePagePath(reserved); err == nil {
			t.Errorf("NormalizePagePath(%q) accepted reserved path", reserved)
		}
	}
	// Nested and prefixed names remain valid page paths.
	for _, good := range []string{"foo/contributions", "contributions-guide", "contributions2"} {
		if _, err := fsutil.NormalizePagePath(good); err != nil {
			t.Errorf("NormalizePagePath(%q) = %v, want valid", good, err)
		}
	}

	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")
	for _, reserved := range []string{"contributions", "contributions/foo"} {
		if _, err := env.wiki.StartNewPage(reserved, "author-aaaaaa", "Nope"); err == nil {
			t.Errorf("StartNewPage accepted reserved path %q", reserved)
		}
	}
	rec := env.postForm(sess, cookie, "/create", url.Values{"path": {"contributions"}, "title": {"Nope"}})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid page path") {
		t.Errorf("POST /create path contributions = %d, want 400 Invalid page path", rec.Code)
	}
	entries, err := os.ReadDir(env.dir + "/pages")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("reserved path created page files: %v", entries)
	}
}
