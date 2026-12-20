package web

import (
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/worotyns/mobiki/internal/config"
)

func mainHTML(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, "<main")
	end := strings.Index(body, "</main>")
	if start < 0 || end < 0 || end < start {
		t.Fatalf("response has no <main> block")
	}
	return body[start : end+len("</main>")]
}

func breadcrumbHTML(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `<nav class="breadcrumbs"`)
	if start < 0 {
		t.Fatalf("response has no breadcrumbs")
	}
	rest := body[start:]
	end := strings.Index(rest, "</nav>")
	if end < 0 {
		t.Fatalf("breadcrumbs nav is not closed")
	}
	return rest[:end+len("</nav>")]
}

func countFiles(t *testing.T, root string) int {
	t.Helper()
	count := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			count++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return count
}

func TestHomeSectionCardsOrderConfigAndFallback(t *testing.T) {
	env := newTestEnv(t, func(ec *envConfig) {
		ec.sections = []config.SectionConfig{
			{Path: "lokale", Title: "Lokale & Knajpy", Description: "Miejsca w mieście"},
			{Path: "wiadomosci", Title: "Wiadomości"},
		}
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("wiadomosci/alfa", "author-aaaaaa", "Alfa", nil, "Alfa body.")
	env.publishPage("wiadomosci/beta", "author-aaaaaa", "Beta", nil, "Beta body.")
	env.publishPage("lokale/knajpy/bar", "author-aaaaaa", "Bar", nil, "Bar body.")
	env.publishPage("o-projekcie", "author-aaaaaa", "O nas", nil, "Projekt body.")
	env.publishPage("home", "author-aaaaaa", "Stary Home", nil, "Legacy home page body.")

	rec := env.get("/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	body := rec.Body.String()
	main := mainHTML(t, body)
	if strings.Contains(main, `action="/search"`) || strings.Contains(main, `action="/create"`) || strings.Contains(main, `action="/new"`) {
		t.Error("home main contains search/create form")
	}
	start := strings.Index(main, `class="home-sections"`)
	end := strings.Index(main, `class="home-recent"`)
	if start < 0 || end < 0 || end < start {
		t.Fatalf("home missing sections/recent blocks:\n%s", main)
	}
	sectionsHTML := main[start:end]
	for _, want := range []string{
		`href="/lokale"`, "Lokale &amp; Knajpy", "Miejsca w mieście", "1 page",
		`href="/wiadomosci"`, "Wiadomości", "2 pages",
		`href="/o-projekcie"`, "O nas",
	} {
		if !strings.Contains(sectionsHTML, want) {
			t.Errorf("home sections missing %q:\n%s", want, sectionsHTML)
		}
	}
	if strings.Contains(sectionsHTML, `href="/home"`) {
		t.Error("home page must not be listed as a top-level section card")
	}
	iLokale := strings.Index(sectionsHTML, `href="/lokale"`)
	iWiad := strings.Index(sectionsHTML, `href="/wiadomosci"`)
	iProj := strings.Index(sectionsHTML, `href="/o-projekcie"`)
	if !(iLokale >= 0 && iLokale < iWiad && iWiad < iProj) {
		t.Errorf("section order wrong: lokale=%d wiadomosci=%d o-projekcie=%d", iLokale, iWiad, iProj)
	}
	recentPart := main[end:]
	for _, want := range []string{"Recently changed", "Stary Home", `href="/home"`} {
		if !strings.Contains(recentPart, want) {
			t.Errorf("recent block missing %q", want)
		}
	}
}

func TestSectionAutoIndexAndPages(t *testing.T) {
	env := newTestEnv(t, func(ec *envConfig) {
		ec.sections = []config.SectionConfig{
			{Path: "wiadomosci", Title: "Wiadomości", Description: "Najnowsze wieści"},
			{Path: "lokale", Title: "Lokale"},
		}
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("wiadomosci/alfa", "author-aaaaaa", "Alfa", nil, "ALFA_BODY **bold**")
	env.publishPage("wiadomosci/beta", "author-aaaaaa", "Beta", nil, "Beta body.")
	env.publishPage("wiadomosci/sub/glos", "author-aaaaaa", "Głos", nil, "GLOS_BODY")
	env.publishPage("lokale/otwarte", "author-aaaaaa", "Otwarte", nil, "Otwarte body.")
	env.publishPage("lokale/knajpy/bar", "author-aaaaaa", "Bar", nil, "Bar body.")
	env.publishPage("lokale/sklepy/sklep", "author-aaaaaa", "Sklep", nil, "Sklep body.")

	before := countFiles(t, filepath.Join(env.dir, "pages"))

	// Missing page with descendants is an automatic section index (200).
	rec := env.get("/wiadomosci")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /wiadomosci = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"<h1>Wiadomości</h1>", "Najnowsze wieści", "3 pages in this section",
		`href="/wiadomosci/alfa"`, "Alfa", `href="/wiadomosci/beta"`, "Beta",
		`href="/wiadomosci/sub"`, "Sub", "1 page",
		"Create this page", `/login?next=%2Fwiadomosci%2Fedit`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("auto-index /wiadomosci missing %q:\n%s", want, body)
		}
	}
	crumb := breadcrumbHTML(t, body)
	if !strings.Contains(crumb, `href="/">Home</a>`) || !strings.Contains(crumb, `<span aria-current="page">Wiadomości</span>`) {
		t.Errorf("auto-index breadcrumbs = %s", crumb)
	}
	assertSecurityHeaders(t, rec)
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertNoInlineHandlers(t, rec.Body.Bytes())

	// Logged-in auto-index links create action to the edit/create route.
	_, cookie := env.sessionFor("author-aaaaaa")
	rec = env.get("/wiadomosci", cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `href="/wiadomosci/edit"`) {
		t.Fatalf("logged-in /wiadomosci = %d body missing edit action", rec.Code)
	}

	// A page under the section renders its content and breadcrumbs.
	rec = env.get("/wiadomosci/alfa")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /wiadomosci/alfa = %d", rec.Code)
	}
	body = rec.Body.String()
	if !strings.Contains(body, "ALFA_BODY") || !strings.Contains(body, "<strong>bold</strong>") {
		t.Errorf("page /wiadomosci/alfa missing content:\n%s", body)
	}
	crumb = breadcrumbHTML(t, body)
	if !strings.Contains(crumb, `href="/wiadomosci">Wiadomości</a>`) || !strings.Contains(crumb, `<span aria-current="page">Alfa</span>`) {
		t.Errorf("page /wiadomosci/alfa breadcrumbs = %s", crumb)
	}

	// Nested auto-index.
	rec = env.get("/wiadomosci/sub")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /wiadomosci/sub = %d", rec.Code)
	}
	body = rec.Body.String()
	crumb = breadcrumbHTML(t, body)
	if !strings.Contains(body, "<h1>Sub</h1>") || !strings.Contains(body, "Głos") {
		t.Errorf("nested auto-index missing content:\n%s", body)
	}
	if !strings.Contains(crumb, `href="/wiadomosci">Wiadomości</a>`) || !strings.Contains(crumb, `<span aria-current="page">Sub</span>`) {
		t.Errorf("nested auto-index breadcrumbs = %s", crumb)
	}
	rec = env.get("/wiadomosci/sub/glos")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "GLOS_BODY") {
		t.Fatalf("GET /wiadomosci/sub/glos = %d", rec.Code)
	}

	// Root section auto-index lists direct child pages and subsections.
	rec = env.get("/lokale")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /lokale = %d, want 200", rec.Code)
	}
	body = rec.Body.String()
	for _, want := range []string{
		"<h1>Lokale</h1>", "3 pages in this section",
		`href="/lokale/otwarte"`, "Otwarte",
		`href="/lokale/knajpy"`, "Knajpy", `href="/lokale/sklepy"`, "Sklepy",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("auto-index /lokale missing %q:\n%s", want, body)
		}
	}
	if got := strings.Count(body, `href="/lokale/otwarte"`); got != 1 {
		t.Errorf("direct child page also rendered as subsection card: href count=%d", got)
	}

	// Nested auto-index without a page at the section prefix.
	rec = env.get("/lokale/knajpy")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /lokale/knajpy = %d", rec.Code)
	}
	body = rec.Body.String()
	if !strings.Contains(body, "<h1>Knajpy</h1>") || !strings.Contains(body, "Bar") {
		t.Errorf("nested auto-index /lokale/knajpy content missing:\n%s", body)
	}
	crumb = breadcrumbHTML(t, body)
	if !strings.Contains(crumb, `href="/lokale">Lokale</a>`) || !strings.Contains(crumb, `<span aria-current="page">Knajpy</span>`) {
		t.Errorf("nested auto-index breadcrumbs = %s", crumb)
	}

	// Missing page without descendants is still 404 create, GET creates nothing.
	rec = env.get("/lokale/brak")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET /lokale/brak = %d, want 404", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Create this page") || !strings.Contains(rec.Body.String(), `/login?next=%2Flokale%2Fbrak%2Fedit`) {
		t.Errorf("missing page action wrong:\n%s", rec.Body.String())
	}
	rec = env.get("/lokale/brak", cookie)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `href="/lokale/brak/edit"`) {
		t.Errorf("logged-in missing page action wrong: %d", rec.Code)
	}
	if after := countFiles(t, filepath.Join(env.dir, "pages")); after != before {
		t.Fatalf("GET section/missing routes created page files: before=%d after=%d", before, after)
	}
	if entries, _ := os.ReadDir(filepath.Join(env.dir, "drafts")); len(entries) != 0 {
		t.Fatalf("GET routes created drafts: %v", entries)
	}
}

func TestBreadcrumbPrecedenceAndEscaping(t *testing.T) {
	env := newTestEnv(t, func(ec *envConfig) {
		ec.sections = []config.SectionConfig{
			{Path: "news", Title: `<script>alert(1)</script> & News`, Description: `Desc <img src=x onerror=alert(2)>`},
		}
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("news/a", "author-aaaaaa", `Artykuł <b>1</b>`, nil, "Article body.")
	env.publishPage("news/sub/b", "author-aaaaaa", "Podartykuł", nil, "Nested body.")
	env.publishPage("o-projekcie", "author-aaaaaa", "O projekcie", nil, "Top body.")

	// Page under configured section: current label escaped, section title from config.
	rec := env.get("/news/a")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /news/a = %d", rec.Code)
	}
	body := rec.Body.String()
	crumb := breadcrumbHTML(t, body)
	if strings.Contains(crumb, "<script>") || strings.Contains(crumb, "<b>1</b>") {
		t.Errorf("raw HTML leaked into breadcrumbs: %s", crumb)
	}
	for _, want := range []string{
		`href="/">Home</a>`,
		`href="/news">&lt;script&gt;alert(1)&lt;/script&gt; &amp; News</a>`,
		`<span aria-current="page">Artykuł &lt;b&gt;1&lt;/b&gt;</span>`,
	} {
		if !strings.Contains(crumb, want) {
			t.Errorf("page breadcrumbs missing %q: %s", want, crumb)
		}
	}
	if strings.Contains(crumb[strings.LastIndex(crumb, "<li>"):], `<a `) {
		t.Errorf("current breadcrumb item must not be a link: %s", crumb)
	}

	// Three levels: Home / configured top-level section / prettified subsection / page.
	rec = env.get("/news/sub/b")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /news/sub/b = %d", rec.Code)
	}
	crumb = breadcrumbHTML(t, rec.Body.String())
	for _, want := range []string{
		`href="/news">&lt;script&gt;alert(1)&lt;/script&gt; &amp; News</a>`,
		`href="/news/sub">Sub</a>`,
		`<span aria-current="page">Podartykuł</span>`,
	} {
		if !strings.Contains(crumb, want) {
			t.Errorf("3-level breadcrumbs missing %q: %s", want, crumb)
		}
	}

	// Auto-index breadcrumbs.
	rec = env.get("/news/sub")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /news/sub = %d", rec.Code)
	}
	crumb = breadcrumbHTML(t, rec.Body.String())
	if !strings.Contains(crumb, `href="/news">&lt;script&gt;alert(1)&lt;/script&gt; &amp; News</a>`) || !strings.Contains(crumb, `<span aria-current="page">Sub</span>`) {
		t.Errorf("auto-index breadcrumbs = %s", crumb)
	}

	// One-level top-level page breadcrumbs.
	rec = env.get("/o-projekcie")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /o-projekcie = %d", rec.Code)
	}
	crumb = breadcrumbHTML(t, rec.Body.String())
	if !strings.Contains(crumb, `href="/">Home</a>`) || !strings.Contains(crumb, `<span aria-current="page">O projekcie</span>`) {
		t.Errorf("top-level breadcrumbs = %s", crumb)
	}
	if strings.Contains(crumb, `href="/o-projekcie"`) {
		t.Errorf("current top-level breadcrumb is a link: %s", crumb)
	}

	// Config title/description XSS is escaped in home section cards.
	rec = env.get("/")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	body = rec.Body.String()
	if strings.Contains(body, "<script>alert(1)</script>") || strings.Contains(body, "<img src=x onerror=alert(2)>") {
		t.Error("raw configured section HTML leaked into home")
	}
	for _, want := range []string{"&lt;script&gt;alert(1)&lt;/script&gt; &amp; News", "Desc &lt;img src=x onerror=alert(2)&gt;"} {
		if !strings.Contains(body, want) {
			t.Errorf("home missing escaped config text %q", want)
		}
	}
}

func TestGlobalIndexGroupsAllPublishedPages(t *testing.T) {
	env := newTestEnv(t, func(ec *envConfig) {
		ec.sections = []config.SectionConfig{
			{Path: "lokale", Title: "Lokale", Description: "Miejsca"},
			{Path: "wiadomosci", Title: "Wiadomości"},
		}
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("wiadomosci/beta", "author-aaaaaa", "Beta", nil, "Beta body.")
	env.publishPage("wiadomosci/alfa", "author-aaaaaa", "Alfa", nil, "Alfa body.")
	env.publishPage("lokale/knajpy/bar", "author-aaaaaa", "Bar", nil, "Bar body.")
	env.publishPage("o-projekcie", "author-aaaaaa", "O projekcie", nil, "Projekt body.")
	env.publishPage("home", "author-aaaaaa", "Stary Home", nil, "Legacy body.")

	rec := env.get("/index")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /index = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"<title>Index · Test Wiki</title>",
		"<h1>Index</h1>",
		"Index of all published pages",
		"5 pages total",
		"Lokale", "Miejsca", "Wiadomości",
		`href="/lokale/knajpy/bar"`, `href="/wiadomosci/alfa"`, `href="/wiadomosci/beta"`,
		`href="/o-projekcie"`, `href="/home"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/index missing %q", want)
		}
	}
	crumb := breadcrumbHTML(t, body)
	if !strings.Contains(crumb, `href="/">Home</a>`) || !strings.Contains(crumb, `<span aria-current="page">Index</span>`) {
		t.Errorf("/index breadcrumbs = %s", crumb)
	}
	if strings.Contains(body, `name="robots"`) {
		t.Error("/index should be indexable (no robots noindex)")
	}
	// Configured section order first, then remaining alphabetically.
	iLokale := strings.Index(body, `<a href="/lokale">Lokale</a>`)
	iWiad := strings.Index(body, `<a href="/wiadomosci">Wiadomości</a>`)
	iHome := strings.Index(body, `<a href="/home">`)
	iProj := strings.Index(body, `<a href="/o-projekcie">`)
	if !(iLokale >= 0 && iLokale < iWiad && iWiad < iHome && iHome < iProj) {
		t.Errorf("index group order wrong: lokale=%d wiadomosci=%d home=%d projekt=%d", iLokale, iWiad, iHome, iProj)
	}
	// Pages within a group sorted by path.
	if strings.Index(body, `href="/wiadomosci/alfa"`) > strings.Index(body, `href="/wiadomosci/beta"`) {
		t.Error("pages inside section are not sorted by path")
	}
	assertSecurityHeaders(t, rec)
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertNoInlineHandlers(t, rec.Body.Bytes())

	// Empty state.
	empty := newTestEnv(t)
	rec = empty.get("/index")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET empty /index = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "No pages yet.") {
		t.Errorf("empty /index missing empty state:\n%s", rec.Body.String())
	}

	// Reserved path: neither page creation nor the editor accepts "index".
	if _, err := env.wiki.StartNewPage("index", "author-aaaaaa", "Index Page"); err == nil {
		t.Error("StartNewPage accepted reserved path index")
	}
	sess, cookie := env.sessionFor("author-aaaaaa")
	rec = env.postForm(sess, cookie, "/create", url.Values{"path": {"index"}, "title": {"Nope"}})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid page path") {
		t.Fatalf("POST /create path index = %d, want 400", rec.Code)
	}
}

func TestSectionsUpdateAfterPublish(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")

	rec := env.get("/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "No sections yet.") {
		t.Fatalf("empty home sections missing: %d", rec.Code)
	}
	env.publishPage("nowa/strone", "author-aaaaaa", "Pierwsza", nil, "Body one.")
	rec = env.get("/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `href="/nowa"`) {
		t.Fatalf("home did not show newly published section: %d", rec.Code)
	}
	rec = env.get("/nowa")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Pierwsza") {
		t.Fatalf("auto-index /nowa = %d", rec.Code)
	}
	env.publishPage("nowa/druga", "author-aaaaaa", "Druga", nil, "Body two.")
	rec = env.get("/nowa")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Pierwsza") || !strings.Contains(body, "Druga") || !strings.Contains(body, "2 pages in this section") {
		t.Fatalf("auto-index /nowa did not update: %d", rec.Code)
	}
	rec = env.get("/index")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `href="/nowa/druga"`) {
		t.Fatalf("/index did not update after publish: %d", rec.Code)
	}
}
