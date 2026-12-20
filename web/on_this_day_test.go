package web

import (
	"bytes"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setEnvClock(env *testEnv, t time.Time) {
	env.clock.Advance(t.Sub(env.clock.Now()))
}

func TestOnThisDayPageGroupsYearsAndLinks(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.addAuthor("author-bbbbbb", "Bob Jones")

	setEnvClock(env, time.Date(2024, 2, 3, 10, 0, 0, 0, time.UTC))
	env.publishPage("docs/old", "author-aaaaaa", "Old Notes", []string{"history"}, "Old body.")
	setEnvClock(env, time.Date(2025, 2, 3, 11, 0, 0, 0, time.UTC))
	env.publishPage("guides/new", "author-bbbbbb", "New Guide", []string{"guide"}, "New body.")
	// A page edited today (current year) must not appear.
	setEnvClock(env, time.Date(2026, 2, 3, 12, 0, 0, 0, time.UTC))
	env.publishPage("today-page", "author-aaaaaa", "Today Page", nil, "Today body.")

	before, err := os.ReadDir(filepath.Join(env.dir, "pages"))
	if err != nil {
		t.Fatal(err)
	}
	rec := env.get("/on-this-day")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /on-this-day = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"<h1>On this day</h1>",
		`<time datetime="2026-02-03">3 February</time>`,
		`<h2 id="on-this-day-year-2025">2025</h2>`,
		`<h2 id="on-this-day-year-2024">2024</h2>`,
		`<a class="list-title" href="/guides/new">New Guide</a>`,
		`<a class="list-title" href="/docs/old">Old Notes</a>`,
		`href="/guides/new/revisions/1"`,
		`href="/docs/old/revisions/1"`,
		`href="/author/author-bbbbbb">Bob Jones</a>`,
		`href="/author/author-aaaaaa">Alice Smith</a>`,
		`<li class="tag">guide</li>`,
		`<li class="tag">history</li>`,
		`<a href="/on-this-day">On this day</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("on-this-day body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Today Page") || strings.Contains(body, "today-page") {
		t.Errorf("current-year page leaked into on-this-day:\n%s", body)
	}
	if strings.Index(body, "on-this-day-year-2025") > strings.Index(body, "on-this-day-year-2024") {
		t.Error("years are not grouped in descending order")
	}
	if strings.Contains(body, "editor.bundle.js") {
		t.Error("on-this-day must not load the editor bundle")
	}
	main := body[strings.Index(body, "<main"):strings.Index(body, "</main>")]
	if strings.Contains(main, "<script") || strings.Contains(main, "<form") {
		t.Errorf("on-this-day main content must work without JS or forms:\n%s", main)
	}
	assertSecurityHeaders(t, rec)
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertNoInlineHandlers(t, rec.Body.Bytes())

	// System-page SEO: title + description, indexable like /recent and no canonical/OG.
	if !strings.Contains(body, "<title>On this day · Test Wiki</title>") {
		t.Errorf("on-this-day title wrong:\n%s", body)
	}
	if desc := extractMetaByName(t, body, "description"); !strings.Contains(desc, "Pages edited on this day") {
		t.Errorf("on-this-day description = %q", desc)
	}
	for _, bad := range []string{`name="robots"`, `rel="canonical"`, `property="og:title"`} {
		if strings.Contains(body, bad) {
			t.Errorf("on-this-day body must not contain %q", bad)
		}
	}

	after, err := os.ReadDir(filepath.Join(env.dir, "pages"))
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("GET /on-this-day changed pages directory: before=%d after=%d", len(before), len(after))
	}
}

func TestOnThisDayEmptyStateMethodsAndReservedPath(t *testing.T) {
	env := newTestEnv(t)

	rec := env.get("/on-this-day")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /on-this-day = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"<h1>On this day</h1>",
		"3 February",
		"No pages were edited on this day in previous years.",
		`<a href="/on-this-day">On this day</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("empty on-this-day body missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "on-this-day-year") {
		t.Errorf("empty on-this-day rendered year groups:\n%s", body)
	}
	entries, err := os.ReadDir(filepath.Join(env.dir, "pages"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("GET /on-this-day created page files: %v", entries)
	}

	head := env.doRequest(http.MethodHead, "/on-this-day", nil, "", nil, nil, "")
	if head.Code != http.StatusOK {
		t.Fatalf("HEAD /on-this-day = %d, want 200", head.Code)
	}
	csrf, csrfCookie := env.anonCSRF()
	post := env.doRequest(http.MethodPost, "/on-this-day", []byte("x"), "application/x-www-form-urlencoded",
		[]*http.Cookie{csrfCookie}, map[string]string{"X-CSRF-Token": csrf}, "")
	if post.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /on-this-day = %d, want 405", post.Code)
	}
	if got := post.Header().Get("Allow"); got != "GET" {
		t.Errorf("POST /on-this-day Allow = %q, want GET", got)
	}
	rec = env.doRequest(http.MethodPut, "/on-this-day", nil, "", nil, nil, "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT /on-this-day = %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != "GET" {
		t.Errorf("PUT /on-this-day Allow = %q, want GET", got)
	}

	// The reserved path cannot be used for pages through the service or form.
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")
	for _, reserved := range []string{"on-this-day", "on-this-day/foo"} {
		if _, err := env.wiki.StartNewPage(reserved, "author-aaaaaa", "Nope"); err == nil {
			t.Errorf("StartNewPage accepted reserved path %q", reserved)
		}
	}
	rec = env.postForm(sess, cookie, "/create", url.Values{"path": {"on-this-day"}, "title": {"Nope"}})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid page path") {
		t.Errorf("POST /create path on-this-day = %d, want 400 Invalid page path", rec.Code)
	}
	entries, err = os.ReadDir(filepath.Join(env.dir, "pages"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("POST /create reserved path created page files: %v", entries)
	}
}

func TestOnThisDayEscapesTitleAndAuthorXSS(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", `<script>alert('author')</script>`)
	setEnvClock(env, time.Date(2025, 2, 3, 10, 0, 0, 0, time.UTC))
	env.publishPage("xss/page", "author-aaaaaa", `<script>alert('title')</script> & "quoted"`, nil, "Body.")
	setEnvClock(env, time.Date(2026, 2, 3, 12, 0, 0, 0, time.UTC))

	rec := env.get("/on-this-day")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /on-this-day = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, raw := range []string{`<script>alert('title')</script>`, `<script>alert('author')</script>`, `<script>alert(`} {
		if strings.Contains(body, raw) {
			t.Errorf("raw script %q leaked into on-this-day:\n%s", raw, body)
		}
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("escaped title/author text missing:\n%s", body)
	}
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertNoInlineHandlers(t, rec.Body.Bytes())
}

func TestOnThisDayTemplateEscapesHostilePathAndURLs(t *testing.T) {
	templates, err := loadTemplates()
	if err != nil {
		t.Fatalf("loadTemplates: %v", err)
	}
	tmpl := templates["on_this_day.html"]
	if tmpl == nil {
		t.Fatal("missing on_this_day.html template")
	}
	view := onThisDayView{
		Today:    "3 February",
		TodayISO: "2026-02-03",
		Groups: []onThisDayYearGroup{{
			Year: 2025,
			Entries: []onThisDayItem{{
				Path:        `x"><script>alert('path')</script>`,
				Title:       `</a><img src=x onerror=alert('title')>`,
				Revision:    1,
				UpdatedAt:   time.Date(2025, 2, 3, 10, 0, 0, 0, time.UTC),
				AuthorID:    `x"><script>alert('authorid')</script>`,
				AuthorName:  `<script>alert('author')</script>`,
				PageURL:     `/" ><script>alert('pageurl')</script>`,
				RevisionURL: `/" ><script>alert('revurl')</script>`,
				Tags:        []string{`<script>alert('tag')</script>`},
			}},
		}},
	}
	data := pageData{
		SiteName:        "Test Wiki",
		Title:           "On this day",
		MetaTitle:       "On this day · Test Wiki",
		MetaDescription: "Pages edited on this day in previous years on Test Wiki.",
		Year:            2026,
		Data:            view,
	}
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "base", data); err != nil {
		t.Fatalf("ExecuteTemplate: %v", err)
	}
	body := buf.String()
	for _, raw := range []string{
		`<script>alert(`, `<img src=x`, `"><script`, `onerror="`,
	} {
		if strings.Contains(body, raw) {
			t.Errorf("hostile template value leaked raw %q:\n%s", raw, body)
		}
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Errorf("escaped hostile values missing:\n%s", body)
	}
	assertScriptsExternalOrJSON(t, buf.Bytes())
	assertNoInlineHandlers(t, buf.Bytes())
}
