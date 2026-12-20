package web

import (
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func extractMetaProperty(t *testing.T, body, property string) string {
	t.Helper()
	re := regexp.MustCompile(`<meta property="` + regexp.QuoteMeta(property) + `" content="([^"]*)">`)
	matches := re.FindAllStringSubmatch(body, -1)
	if len(matches) != 1 {
		t.Fatalf("expected exactly one meta[property=%q], found %d in:\n%s", property, len(matches), body)
	}
	return matches[0][1]
}

func assertSVGDocument(t *testing.T, data []byte) {
	t.Helper()
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	seenRoot := false
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatalf("SVG is not valid XML: %v\n%s", err, data)
		}
		if se, ok := tok.(xml.StartElement); ok {
			if !seenRoot {
				if se.Name.Local != "svg" {
					t.Fatalf("SVG root element = %q, want svg", se.Name.Local)
				}
				seenRoot = true
			}
			for _, attr := range se.Attr {
				if strings.Contains(attr.Name.Local, "on") && strings.HasPrefix(strings.ToLower(attr.Name.Local), "on") {
					t.Errorf("SVG contains inline event attribute %q", attr.Name.Local)
				}
			}
			switch strings.ToLower(se.Name.Local) {
			case "script", "foreignobject", "image", "iframe", "a":
				t.Errorf("SVG contains forbidden element <%s>", se.Name.Local)
			}
		}
	}
	if !seenRoot {
		t.Fatalf("SVG has no root element: %s", data)
	}
}

func TestOGEndpointContentPage(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("docs/getting-started", "author-aaaaaa", "Getting Started", []string{"Go", "Wiki Basics"}, "# Intro\n\nBody.\n")

	rec := env.get("/og/docs/getting-started.svg")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /og/docs/getting-started.svg = %d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/svg+xml; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	cc := rec.Header().Get("Cache-Control")
	if !strings.Contains(cc, "public") || !strings.Contains(cc, "max-age=") {
		t.Errorf("Cache-Control = %q", cc)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	assertSecurityHeaders(t, rec)
	body := rec.Body.Bytes()
	assertSVGDocument(t, body)
	out := string(body)
	for _, want := range []string{
		`width="1200"`, `height="630"`, "Getting Started", "Test Wiki",
		"/docs/getting-started", "#Go", "#Wiki Basics",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("SVG missing %q:\n%s", want, out)
		}
	}
	for _, bad := range []string{"<foreignObject", "<script", "<image", "href="} {
		if strings.Contains(strings.ToLower(out), strings.ToLower(bad)) {
			t.Errorf("SVG contains forbidden %q:\n%s", bad, out)
		}
	}

	again := env.get("/og/docs/getting-started.svg")
	if again.Code != http.StatusOK || again.Body.String() != rec.Body.String() {
		t.Errorf("OG endpoint is not deterministic")
	}
}

func TestOGEndpointEscapesXSS(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	title := `</svg><script>alert(1)</script> & "quoted"`
	tag := `"><img src=x onerror=alert(1)>`
	env.publishPage("xss-og", "author-aaaaaa", title, []string{tag}, "Body text.")

	rec := env.get("/og/xss-og.svg")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /og/xss-og.svg = %d", rec.Code)
	}
	body := rec.Body.Bytes()
	assertSVGDocument(t, body)
	out := string(body)
	for _, raw := range []string{"<script", "<img", "foreignObject"} {
		if strings.Contains(strings.ToLower(out), strings.ToLower(raw)) {
			t.Errorf("unescaped %q leaked into SVG:\n%s", raw, out)
		}
	}
	if !strings.Contains(out, "&lt;/svg&gt;&lt;script&gt;") {
		t.Errorf("title was not XML-escaped:\n%s", out)
	}
	if !strings.Contains(out, "&amp;") || !strings.Contains(out, "&#34;") {
		t.Errorf("ampersand/quotes were not XML-escaped:\n%s", out)
	}
}

func TestOGEndpointHomeAndLanding(t *testing.T) {
	env := newTestEnv(t)

	rec := env.get("/og/home.svg")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET landing /og/home.svg = %d", rec.Code)
	}
	assertSVGDocument(t, rec.Body.Bytes())
	out := rec.Body.String()
	if !strings.Contains(out, "Test Wiki") || !strings.Contains(out, "A lightweight, self-hosted wiki.") {
		t.Errorf("landing card missing site name/tagline:\n%s", out)
	}

	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("home", "author-aaaaaa", "Welcome Home", []string{"start"}, "# Welcome\n\nHome body.\n")

	rec = env.get("/og/home.svg")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET home /og/home.svg = %d", rec.Code)
	}
	assertSVGDocument(t, rec.Body.Bytes())
	out = rec.Body.String()
	if !strings.Contains(out, "Test Wiki") || !strings.Contains(out, "A lightweight, self-hosted wiki.") {
		t.Errorf("home card missing site name/tagline:\n%s", out)
	}
}

func TestOGEndpointErrorsHeadAndMethods(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("exists", "author-aaaaaa", "Existing Page", []string{"tag"}, "Body.")
	env.publishPage("broken", "author-aaaaaa", "Broken Page", nil, "Body.")
	manifestPath := filepath.Join(env.dir, "pages", "broken", "current.json")
	if err := os.WriteFile(manifestPath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	if rec := env.get("/og/missing.svg"); rec.Code != http.StatusNotFound {
		t.Errorf("GET missing OG = %d, want 404", rec.Code)
	} else if strings.Contains(rec.Body.String(), "Test Wiki") {
		t.Errorf("404 body leaked page/site data: %q", rec.Body.String())
	}
	if rec := env.get("/og/broken.svg"); rec.Code != http.StatusInternalServerError {
		t.Errorf("GET corrupt OG = %d, want 500", rec.Code)
	} else if strings.Contains(rec.Body.String(), "Test Wiki") {
		t.Errorf("500 body leaked page/site data: %q", rec.Body.String())
	}

	head := env.doRequest(http.MethodHead, "/og/exists.svg", nil, "", nil, nil, "")
	if head.Code != http.StatusOK {
		t.Fatalf("HEAD /og/exists.svg = %d, want 200", head.Code)
	}
	if ct := head.Header().Get("Content-Type"); ct != "image/svg+xml; charset=utf-8" {
		t.Errorf("HEAD Content-Type = %q", ct)
	}
	if head.Body.Len() != 0 {
		t.Errorf("HEAD body length = %d, want 0", head.Body.Len())
	}

	for _, tc := range []struct {
		method string
		target string
	}{
		{http.MethodPut, "/og/exists.svg"},
		{http.MethodDelete, "/og/home.svg"},
		{http.MethodPatch, "/og"},
	} {
		rec := env.doRequest(tc.method, tc.target, nil, "", nil, nil, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s = %d, want 405", tc.method, tc.target, rec.Code)
		}
		if allow := rec.Header().Get("Allow"); !strings.Contains(allow, http.MethodGet) {
			t.Errorf("%s %s Allow = %q", tc.method, tc.target, allow)
		}
	}
	if token, cookie := env.anonCSRF(); token != "" {
		rec := env.doRequest(http.MethodPost, "/og/exists.svg", nil, "", []*http.Cookie{cookie}, map[string]string{"X-CSRF-Token": token}, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST /og/exists.svg = %d, want 405", rec.Code)
		}
	}

	badPaths := []string{
		"/og",
		"/og/",
		"/og/.svg",
		"/og/foo",
		"/og/foo/bar.txt",
		"/og/Bad.svg",
		"/og/../secret.svg",
		"/og/..%2Fsecret.svg",
		"/og/api/x.svg",
		"/og/og/x.svg",
		"/og/foo//bar.svg",
		"/og/foo%20bar.svg",
		"/og/foo.svg/extra",
		"/og/foo%2fbar.svg",
	}
	for _, target := range badPaths {
		rec := env.get(target)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); strings.Contains(ct, "image/svg") {
			t.Errorf("GET %s unexpectedly served SVG Content-Type %q", target, ct)
		}
	}

	// "og" cannot be used as a page path top-level segment.
	if _, err := env.wiki.StartNewPage("og", "author-aaaaaa", "OG Page"); err == nil {
		t.Error("StartNewPage accepted reserved top-level path og")
	}
	if _, err := env.wiki.StartNewPage("og/sub", "author-aaaaaa", "OG Subpage"); err == nil {
		t.Error("StartNewPage accepted reserved top-level path og/sub")
	}
}

func TestOGMetaContentPage(t *testing.T) {
	env := newTestEnv(t, func(ec *envConfig) {
		ec.baseURL = "https://wiki.example.com/prefix/"
	})
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("docs/page", "author-aaaaaa", "Docs Page", []string{"docs"}, "# Intro\n\nUseful description for the page.\n")

	rec := env.get("/docs/page")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /docs/page = %d", rec.Code)
	}
	body := rec.Body.String()
	description := extractMetaByName(t, body, "description")
	if got := extractMetaProperty(t, body, "og:title"); got != "Docs Page · Test Wiki" {
		t.Errorf("og:title = %q", got)
	}
	if got := extractMetaProperty(t, body, "og:description"); got != description {
		t.Errorf("og:description = %q, want %q", got, description)
	}
	if got := extractMetaProperty(t, body, "og:type"); got != "article" {
		t.Errorf("og:type = %q, want article", got)
	}
	if got := extractMetaProperty(t, body, "og:url"); got != "https://wiki.example.com/prefix/docs/page" {
		t.Errorf("og:url = %q", got)
	}
	wantImage := "https://wiki.example.com/prefix/og/docs/page.svg"
	if got := extractMetaProperty(t, body, "og:image"); got != wantImage {
		t.Errorf("og:image = %q, want %q", got, wantImage)
	}
	if got := extractMetaProperty(t, body, "og:site_name"); got != "Test Wiki" {
		t.Errorf("og:site_name = %q", got)
	}
	if got := extractMetaByName(t, body, "twitter:card"); got != "summary_large_image" {
		t.Errorf("twitter:card = %q", got)
	}
	if got := extractMetaByName(t, body, "twitter:title"); got != "Docs Page · Test Wiki" {
		t.Errorf("twitter:title = %q", got)
	}
	if got := extractMetaByName(t, body, "twitter:description"); got != description {
		t.Errorf("twitter:description = %q", got)
	}
	if got := extractMetaByName(t, body, "twitter:image"); got != wantImage {
		t.Errorf("twitter:image = %q", got)
	}
	if got := extractCanonical(t, body); got != "https://wiki.example.com/prefix/docs/page" {
		t.Errorf("canonical = %q", got)
	}
	if strings.Count(body, `<meta name="description"`) != 1 {
		t.Error("meta description duplicated")
	}
	if strings.Count(body, `<meta property="og:title"`) != 1 {
		t.Error("og:title duplicated")
	}

	// The advertised og:image endpoint actually resolves.
	ogRec := env.doRequest(http.MethodGet, "/og/docs/page.svg", nil, "", nil, nil, "")
	if ogRec.Code != http.StatusOK {
		t.Errorf("GET advertised OG image = %d", ogRec.Code)
	}
	assertSVGDocument(t, ogRec.Body.Bytes())
}

func TestOGMetaHomeAndLanding(t *testing.T) {
	env := newTestEnv(t)

	landing := env.get("/")
	if landing.Code != http.StatusOK {
		t.Fatalf("GET / = %d", landing.Code)
	}
	body := landing.Body.String()
	if got := extractMetaProperty(t, body, "og:title"); got != "Test Wiki" {
		t.Errorf("landing og:title = %q", got)
	}
	if got := extractMetaProperty(t, body, "og:type"); got != "website" {
		t.Errorf("landing og:type = %q, want website", got)
	}
	if got := extractMetaProperty(t, body, "og:url"); got != "http://localhost:8080/" {
		t.Errorf("landing og:url = %q", got)
	}
	if got := extractMetaProperty(t, body, "og:image"); got != "http://localhost:8080/og/home.svg" {
		t.Errorf("landing og:image = %q", got)
	}
	if got := extractMetaProperty(t, body, "og:site_name"); got != "Test Wiki" {
		t.Errorf("landing og:site_name = %q", got)
	}
	if got := extractMetaByName(t, body, "twitter:card"); got != "summary_large_image" {
		t.Errorf("landing twitter:card = %q", got)
	}
	if got := extractMetaByName(t, body, "twitter:image"); got != "http://localhost:8080/og/home.svg" {
		t.Errorf("landing twitter:image = %q", got)
	}

	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("home", "author-aaaaaa", "Welcome Home", []string{"start"}, "# Welcome\n\nHello home body.\n")

	home := env.get("/")
	if home.Code != http.StatusOK {
		t.Fatalf("GET / with home = %d", home.Code)
	}
	body = home.Body.String()
	if got := extractMetaProperty(t, body, "og:title"); got != "Test Wiki" {
		t.Errorf("home og:title = %q", got)
	}
	if got := extractMetaProperty(t, body, "og:type"); got != "website" {
		t.Errorf("home og:type = %q, want website", got)
	}
	if got := extractMetaProperty(t, body, "og:url"); got != "http://localhost:8080/" {
		t.Errorf("home og:url = %q", got)
	}
	if got := extractMetaProperty(t, body, "og:image"); got != "http://localhost:8080/og/home.svg" {
		t.Errorf("home og:image = %q", got)
	}
}

func TestOGImageOverride(t *testing.T) {
	t.Run("local static", func(t *testing.T) {
		env := newTestEnv(t, func(ec *envConfig) {
			ec.baseURL = "https://wiki.example.com/prefix/"
			ec.ogImage = "/static/icons/icon-192.png"
		})
		env.addAuthor("author-aaaaaa", "Alice Smith")
		env.publishPage("page", "author-aaaaaa", "Page", nil, "Body.")
		want := "https://wiki.example.com/prefix/static/icons/icon-192.png"
		body := env.get("/page").Body.String()
		if got := extractMetaProperty(t, body, "og:image"); got != want {
			t.Errorf("page og:image = %q, want %q", got, want)
		}
		if got := extractMetaByName(t, body, "twitter:image"); got != want {
			t.Errorf("page twitter:image = %q, want %q", got, want)
		}
		homeBody := env.get("/").Body.String()
		if got := extractMetaProperty(t, homeBody, "og:image"); got != want {
			t.Errorf("home og:image = %q, want %q", got, want)
		}
	})

	t.Run("local asset", func(t *testing.T) {
		env := newTestEnv(t, func(ec *envConfig) {
			ec.ogImage = "/assets/asset-abcdef123456"
		})
		env.addAuthor("author-aaaaaa", "Alice Smith")
		env.publishPage("page", "author-aaaaaa", "Page", nil, "Body.")
		want := "http://localhost:8080/assets/asset-abcdef123456"
		if got := extractMetaProperty(t, env.get("/page").Body.String(), "og:image"); got != want {
			t.Errorf("og:image = %q, want %q", got, want)
		}
	})

	t.Run("external https", func(t *testing.T) {
		env := newTestEnv(t, func(ec *envConfig) {
			ec.ogImage = "https://cdn.example.com/social/card.png?v=1"
		})
		env.addAuthor("author-aaaaaa", "Alice Smith")
		env.publishPage("page", "author-aaaaaa", "Page", nil, "Body.")
		want := "https://cdn.example.com/social/card.png?v=1"
		if got := extractMetaProperty(t, env.get("/page").Body.String(), "og:image"); got != want {
			t.Errorf("og:image = %q, want %q", got, want)
		}
		if got := extractMetaProperty(t, env.get("/").Body.String(), "og:image"); got != want {
			t.Errorf("home og:image = %q, want %q", got, want)
		}
	})

	t.Run("explicit auto", func(t *testing.T) {
		env := newTestEnv(t, func(ec *envConfig) {
			ec.ogImage = "auto"
		})
		env.addAuthor("author-aaaaaa", "Alice Smith")
		env.publishPage("page", "author-aaaaaa", "Page", nil, "Body.")
		want := "http://localhost:8080/og/page.svg"
		if got := extractMetaProperty(t, env.get("/page").Body.String(), "og:image"); got != want {
			t.Errorf("og:image = %q, want %q", got, want)
		}
	})
}

func TestOGMetaEscapingXSS(t *testing.T) {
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
	ogTitle := extractMetaProperty(t, body, "og:title")
	ogDesc := extractMetaProperty(t, body, "og:description")
	twTitle := extractMetaByName(t, body, "twitter:title")
	twDesc := extractMetaByName(t, body, "twitter:description")
	for name, val := range map[string]string{
		"og:title": ogTitle, "og:description": ogDesc,
		"twitter:title": twTitle, "twitter:description": twDesc,
	} {
		if strings.Contains(val, "<") || strings.Contains(val, ">") {
			t.Errorf("%s contains raw angle brackets: %q", name, val)
		}
		if strings.Contains(val, `"`) {
			t.Errorf("%s contains raw quote: %q", name, val)
		}
	}
	ogImage := extractMetaProperty(t, body, "og:image")
	ogURL := extractMetaProperty(t, body, "og:url")
	if strings.Contains(ogImage, `"`) || strings.Contains(ogURL, `"`) {
		t.Errorf("URL meta contains raw quote: image=%q url=%q", ogImage, ogURL)
	}
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertNoInlineHandlers(t, rec.Body.Bytes())
}

func TestOGMetaOmittedOnSystemPages(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("docs/page", "author-aaaaaa", "Docs Page", nil, "Body.")

	for _, target := range []string{"/login", "/search?q=docs", "/docs/page/history", "/missing-page"} {
		rec := env.get(target)
		body := rec.Body.String()
		for _, forbidden := range []string{`property="og:`, `name="twitter:`} {
			if strings.Contains(body, forbidden) {
				t.Errorf("GET %s should not render %s", target, forbidden)
			}
		}
	}
}
