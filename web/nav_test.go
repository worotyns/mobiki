package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func headerHTML(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `<header class="site-header"`)
	if start < 0 {
		t.Fatalf("response body missing site header:\n%s", body)
	}
	end := strings.Index(body[start:], "</header>")
	if end < 0 {
		t.Fatalf("response body has unterminated site header:\n%s", body)
	}
	return body[start : start+end+len("</header>")]
}

func footerHTML(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `<footer class="site-footer"`)
	if start < 0 {
		t.Fatalf("response body missing site footer:\n%s", body)
	}
	end := strings.Index(body[start:], "</footer>")
	if end < 0 {
		t.Fatalf("response body has unterminated site footer:\n%s", body)
	}
	return body[start : start+end+len("</footer>")]
}

func TestInitialsFor(t *testing.T) {
	cases := map[string]string{
		"Jan Kowalski":           "JK",
		"Jan Kowalski #2":        "JK",
		"Jan Kowalski #12":       "JK",
		"Alice":                  "A",
		"Alice #2":               "A",
		"  jan   kowalski  ":     "JK",
		"Bob Jones Smith":        "BJ",
		"łucja żółć":             "ŁŻ",
		"Élodie Dupont":          "ÉD",
		"":                       "?",
		"   ":                    "?",
		"#2":                     "?",
		"Anna Maria Nowak #3":    "AM",
		"  Zofia\u00a0Kowalska ": "ZK",
	}
	for name, want := range cases {
		if got := initialsFor(name); got != want {
			t.Errorf("initialsFor(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestHeaderAuthenticatedAndAnonymous(t *testing.T) {
	env := newTestEnv(t, func(c *envConfig) {
		c.siteName = "Moja Wiki"
	})
	const displayName = "Jan Kowalski"
	env.addAuthor("author-aaaaaa", displayName)
	_, cookie := env.sessionFor("author-aaaaaa")

	// Signed-in header: brand, global search, avatar with initials, no name or
	// secondary navigation links.
	rec := env.get("/", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / authenticated = %d", rec.Code)
	}
	body := rec.Body.String()
	header := headerHTML(t, body)
	for _, want := range []string{
		`href="/"`,
		`Moja Wiki`,
		`action="/search"`,
		`method="get"`,
		`name="q"`,
		`placeholder="Search…"`,
		`class="search-input-group"`,
		`class="search-submit"`,
		`aria-label="Search"`,
		`type="submit"`,
		`<svg viewBox="0 0 24 24"`,
		`href="/author/author-aaaaaa"`,
		`class="avatar"`,
		`aria-label="Your profile"`,
		`title="Profile"`,
		`>JK</a>`,
	} {
		if !strings.Contains(header, want) {
			t.Errorf("signed-in header missing %q:\n%s", want, header)
		}
	}
	for _, bad := range []string{
		displayName, "Sign out", "Recent", "Random", "New page", "Create page",
		`href="/recent"`, `href="/random"`, `href="/new"`, `href="/create"`,
		`href="/login"`, `href="/logout"`, `nav-toggle`, `mobileNav`, `site-nav`, `x-data`,
	} {
		if strings.Contains(header, bad) {
			t.Errorf("signed-in header must not contain %q:\n%s", bad, header)
		}
	}
	if strings.Contains(header, `>Search</button>`) {
		t.Errorf("header search submit must be icon-only, not text:\n%s", header)
	}

	// Signed-out header: compact sign-in link instead of the avatar.
	rec = env.get("/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / anonymous = %d", rec.Code)
	}
	header = headerHTML(t, rec.Body.String())
	for _, want := range []string{
		`href="/login"`,
		`aria-label="Sign in"`,
		`title="Sign in"`,
		`class="avatar avatar-signin"`,
		`Sign in`,
		`action="/search"`,
		`name="q"`,
	} {
		if !strings.Contains(header, want) {
			t.Errorf("anonymous header missing %q:\n%s", want, header)
		}
	}
	for _, bad := range []string{
		`href="/author/`, "Sign out", "Recent", "Random", "New page", "Create page",
		`href="/recent"`, `href="/random"`, `href="/new"`, `href="/create"`,
		`href="/logout"`, `nav-toggle`, `mobileNav`, `site-nav`, `x-data`,
	} {
		if strings.Contains(header, bad) {
			t.Errorf("anonymous header must not contain %q:\n%s", bad, header)
		}
	}
}

func TestFooterLinksAttributionAndTopAnchor(t *testing.T) {
	env := newTestEnv(t, func(c *envConfig) {
		c.siteName = "Custom Wiki"
	})
	rec := env.get("/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `<body id="top">`) {
		t.Errorf("body missing id=\"top\" anchor target:\n%s", body)
	}
	footer := footerHTML(t, body)
	for _, link := range []struct {
		href  string
		label string
	}{
		{"/index", "Index"},
		{"/recent", "Recent"},
		{"/random", "Random"},
		{"/create", "Create page"},
		{"/on-this-day", "On this day"},
		{"#top", "Back to top"},
	} {
		want := `<a href="` + link.href + `">` + link.label + `</a>`
		if !strings.Contains(footer, want) {
			t.Errorf("footer missing link %s:\n%s", want, footer)
		}
	}
	for _, bad := range []string{"Sign out", `href="/logout"`, `action="/search"`, `name="q"`, `href="/login"`} {
		if strings.Contains(footer, bad) {
			t.Errorf("footer must not contain %q:\n%s", bad, footer)
		}
	}
	if !strings.Contains(footer, "Powered by") || strings.Contains(footer, "©") {
		t.Errorf("footer should say Powered by Mobiki without copyright:\n%s", footer)
	}

	const repoURL = "https://github.com/worotyns/mobiki"
	href := `href="` + repoURL + `"`
	idx := strings.Index(footer, href)
	if idx < 0 {
		t.Fatalf("footer missing project attribution link %q:\n%s", repoURL, footer)
	}
	start := strings.LastIndex(footer[:idx], "<a ")
	goEnd := strings.Index(footer[idx:], "</a>")
	if start < 0 || goEnd < 0 {
		t.Fatalf("malformed attribution anchor:\n%s", footer)
	}
	anchor := footer[start : idx+goEnd+len("</a>")]
	if !strings.Contains(anchor, `rel="noopener noreferrer"`) {
		t.Errorf("attribution link missing safe rel: %s", anchor)
	}
	if !strings.Contains(anchor, `class="external-link"`) {
		t.Errorf("attribution link missing external-link class: %s", anchor)
	}
	if strings.Contains(anchor, "target=") {
		t.Errorf("attribution link must not use target: %s", anchor)
	}
	if !strings.Contains(anchor, ">Mobiki</a>") {
		t.Errorf("attribution link should say Mobiki: %s", anchor)
	}
	if !strings.Contains(footer, "Powered by <a") {
		t.Errorf("footer missing Powered by label before attribution link:\n%s", footer)
	}
	const contributionsURL = "https://github.com/worotyns/mobiki/blob/main/CONTRIBUTIONS.md"
	if !strings.Contains(footer, `href="`+contributionsURL+`"`) || !strings.Contains(footer, ">Contributions</a>") {
		t.Errorf("footer missing external CONTRIBUTIONS.md link:\n%s", footer)
	}

	// Footer targets that exist all resolve.
	if rec := env.get("/index"); rec.Code != http.StatusOK {
		t.Errorf("GET /index = %d, want 200", rec.Code)
	}
	if rec := env.get("/recent"); rec.Code != http.StatusOK {
		t.Errorf("GET /recent = %d, want 200", rec.Code)
	}
	if rec := env.get("/on-this-day"); rec.Code != http.StatusOK {
		t.Errorf("GET /on-this-day = %d, want 200", rec.Code)
	}
	if rec := env.get("/contributions"); rec.Code != http.StatusNotFound {
		t.Errorf("GET /contributions = %d, want 404 (contributions live outside the wiki)", rec.Code)
	}
	if rec := env.get("/random"); rec.Code != http.StatusFound {
		t.Errorf("GET /random = %d, want 302", rec.Code)
	}
	if rec := env.get("/create"); rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login?next=%2Fcreate" {
		t.Errorf("GET /create anonymous = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestSignOutOnlyOnOwnProfile(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.addAuthor("author-bbbbbb", "Bob Jones")
	_, aliceCookie := env.sessionFor("author-aaaaaa")
	_, bobCookie := env.sessionFor("author-bbbbbb")

	for _, target := range []string{"/", "/create", "/recent"} {
		rec := env.get(target, aliceCookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s authenticated = %d", target, rec.Code)
		}
		body := rec.Body.String()
		header := headerHTML(t, body)
		footer := footerHTML(t, body)
		if strings.Contains(header, "Sign out") || strings.Contains(header, "/logout") {
			t.Errorf("header on %s must not contain Sign out:\n%s", target, header)
		}
		if strings.Contains(footer, "Sign out") || strings.Contains(footer, "/logout") {
			t.Errorf("footer on %s must not contain Sign out:\n%s", target, footer)
		}
	}

	// Anonymous and other authors never see self account controls.
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{"anonymous", nil},
		{"other author", bobCookie},
	} {
		rec := env.get("/author/author-aaaaaa", tc.cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET profile as %s = %d", tc.name, rec.Code)
		}
		body := rec.Body.String()
		if strings.Contains(body, "Sign out") || strings.Contains(body, `href="/logout"`) {
			t.Errorf("profile as %s must not show Sign out", tc.name)
		}
	}

	// Own profile has the single Sign out action in the Account section.
	rec := env.get("/author/author-aaaaaa", aliceCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET own profile = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `href="/logout"`) || !strings.Contains(body, "Sign out") {
		t.Errorf("own profile missing Sign out link:\n%s", body)
	}
	if got := strings.Count(body, `href="/logout"`); got != 1 {
		t.Errorf("own profile has %d /logout links, want exactly 1", got)
	}
	header := headerHTML(t, body)
	footer := footerHTML(t, body)
	if strings.Contains(header, "/logout") || strings.Contains(footer, "/logout") {
		t.Error("Sign out leaked into header or footer on own profile")
	}
}

func TestCreateRouteAndNewAlias(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	// Login preserves /create as the post-login target.
	rec := env.get("/login?next=" + url.QueryEscape("/create"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `data-auth-next="/create"`) {
		t.Fatalf("GET /login next=/create = %d", rec.Code)
	}

	// Anonymous /create redirects to login with the canonical next target.
	rec = env.get("/create")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login?next=%2Fcreate" {
		t.Fatalf("GET /create anonymous = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	// Legacy GET /new redirects to /create and keeps query parameters.
	rec = env.get("/new")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/create" {
		t.Fatalf("GET /new anonymous = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	rec = env.get("/new?path=docs/hello")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/create?path=docs/hello" {
		t.Fatalf("GET /new?path = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	// Authenticated GET /create renders the canonical form.
	rec = env.get("/create", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /create authenticated = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<h1>Create page</h1>`,
		`action="/create"`,
		`method="post"`,
		`name="path"`,
		`name="title"`,
		`name="csrf_token"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /create form missing %q", want)
		}
	}
	if strings.Contains(body, `action="/new"`) {
		t.Error("create form still posts to legacy /new")
	}
	rec = env.get("/create?path=docs/hello", cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `value="docs/hello"`) {
		t.Errorf("GET /create?path did not prefill path: %d", rec.Code)
	}
	rec = env.get("/new", cookie)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/create" {
		t.Fatalf("GET /new authenticated = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	rec = env.get("/login?next="+url.QueryEscape("/create"), cookie)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/create" {
		t.Fatalf("GET /login?next=/create authenticated = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	// POST /new is a temporary (307) redirect to /create; it neither loses the
	// method/body nor creates a draft on its own.
	rec = env.postForm(sess, cookie, "/new", url.Values{"path": {"alias-page"}, "title": {"Alias"}})
	if rec.Code != http.StatusTemporaryRedirect || rec.Header().Get("Location") != "/create" {
		t.Fatalf("POST /new = %d loc=%q, want 307 /create", rec.Code, rec.Header().Get("Location"))
	}
	drafts, err := os.ReadDir(filepath.Join(env.dir, "drafts"))
	if err != nil {
		t.Fatal(err)
	}
	if len(drafts) != 0 {
		t.Fatalf("POST /new alias created drafts without following redirect: %v", drafts)
	}

	// Reserved top-level paths cannot be used as page paths, in either the
	// service or the create form.
	for _, reserved := range []string{"create", "create/foo", "index", "new"} {
		if _, err := env.wiki.StartNewPage(reserved, "author-aaaaaa", "Nope"); err == nil {
			t.Errorf("StartNewPage accepted reserved path %q", reserved)
		}
	}
	for _, reserved := range []string{"create", "index", "new"} {
		rec = env.postForm(sess, cookie, "/create", url.Values{"path": {reserved}, "title": {"Nope"}})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid page path") {
			t.Errorf("POST /create path %q = %d, want 400 Invalid page path", reserved, rec.Code)
		}
	}

	// POST /create starts a draft and redirects to the editor.
	rec = env.postForm(sess, cookie, "/create", url.Values{"path": {"docs/hello"}, "title": {"Hello"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/docs/hello/edit" {
		t.Fatalf("POST /create = %d loc=%q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	drafts, err = os.ReadDir(filepath.Join(env.dir, "drafts"))
	if err != nil {
		t.Fatal(err)
	}
	if len(drafts) != 1 {
		t.Fatalf("POST /create created %d drafts, want 1", len(drafts))
	}
}
