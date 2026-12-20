package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/auth"
)

func TestDisplayNameFormVisibilityCSRFAndAuthorization(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Mateusz Worotyński")
	env.addAuthor("author-bbbbbb", "Jan Kowalski")
	sess, aliceCookie := env.sessionFor("author-aaaaaa")
	_, bobCookie := env.sessionFor("author-bbbbbb")
	csrf, csrfCookie := env.anonCSRF()

	// Own profile shows the form with label, helper, CSRF and self-only action.
	rec := env.get("/author/author-aaaaaa", aliceCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET own profile = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`action="/author/author-aaaaaa/display-name"`,
		`method="post"`,
		`name="csrf_token"`,
		`value="` + sess.CSRFToken + `"`,
		`for="display-name-new">Imię i nazwisko</label>`,
		`name="display_name"`,
		`maxlength="80"`,
		`autocomplete="name"`,
		"30 days",
		"Change display name",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("own profile missing %q", want)
		}
	}
	if got := strings.Count(body, `href="/logout"`); got != 1 {
		t.Errorf("own profile has %d logout links, want 1", got)
	}
	assertNoInlineHandlers(t, rec.Body.Bytes())
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())

	// Anonymous and other authors do not see the change-name form.
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{"anonymous", nil},
		{"other author", bobCookie},
	} {
		rec = env.get("/author/author-aaaaaa", tc.cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET profile as %s = %d", tc.name, rec.Code)
		}
		body = rec.Body.String()
		for _, bad := range []string{`/author/author-aaaaaa/display-name`, `name="display_name"`, "Change display name"} {
			if strings.Contains(body, bad) {
				t.Errorf("profile as %s must not contain %q", tc.name, bad)
			}
		}
	}

	target := "/author/author-aaaaaa/display-name"

	// POST without CSRF is rejected by middleware.
	rec = env.postForm(nil, aliceCookie, target, url.Values{"display_name": {"Bolec Testowy"}})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST without CSRF = %d, want 403", rec.Code)
	}

	// Anonymous POST with valid anonymous CSRF is forbidden.
	rec = env.postForm(nil, csrfCookie, target, url.Values{
		"csrf_token":   {csrf},
		"display_name": {"Bolec Testowy"},
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("anonymous POST with CSRF = %d, want 403", rec.Code)
	}

	// Another signed-in author cannot change Alice's name, even with own CSRF.
	bobSess, _ := env.sessionFor("author-bbbbbb")
	rec = env.postForm(bobSess, bobCookie, target, url.Values{"display_name": {"Bolec Testowy"}})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("other author POST = %d, want 403", rec.Code)
	}

	// Invalid full name and unchanged name return 400 and do not mutate.
	rec = env.postForm(sess, aliceCookie, target, url.Values{"display_name": {"Bolec"}})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), invalidDisplayNameMessage) {
		t.Fatalf("invalid name POST = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.postForm(sess, aliceCookie, target, url.Values{"display_name": {"  mateusz   worotyński "}})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "already your current display name") {
		t.Fatalf("unchanged name POST = %d body=%s", rec.Code, rec.Body.String())
	}
	got, err := env.auth.GetAuthor("author-aaaaaa")
	if err != nil {
		t.Fatal(err)
	}
	if got.DisplayName != "Mateusz Worotyński" || len(got.DisplayNameHistory) != 0 {
		t.Fatalf("failed form posts mutated author: %+v", got)
	}

	// Method, invalid ID and unknown target checks.
	if rec := env.get(target, aliceCookie); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET change-name route = %d, want 405", rec.Code)
	}
	if rec := env.postForm(sess, aliceCookie, "/author/bad/display-name", url.Values{"display_name": {"Bolec Testowy"}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("POST invalid author id = %d, want 400", rec.Code)
	}
	if rec := env.postForm(sess, aliceCookie, "/author/author-zzzzzz/display-name", url.Values{"display_name": {"Bolec Testowy"}}); rec.Code != http.StatusForbidden {
		t.Fatalf("POST other/unknown author id = %d, want 403", rec.Code)
	}

	// Successful own-profile change redirects and shows a confirmation banner.
	rec = env.postForm(sess, aliceCookie, target, url.Values{"display_name": {"Bolec Testowy"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/author/author-aaaaaa?name_changed=1" {
		t.Fatalf("successful POST = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}
	rec = env.get(rec.Header().Get("Location"), aliceCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET changed profile = %d", rec.Code)
	}
	body = rec.Body.String()
	for _, want := range []string{
		"<h1>Bolec Testowy (Mateusz Worotyński)</h1>",
		"Display name changed",
		`>BT</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("changed profile missing %q", want)
		}
	}
	if strings.Contains(headerHTML(t, body), ">MW</a>") {
		t.Error("avatar initials still use old display name")
	}
	// Success banner only appears for an authenticated self with the query flag.
	for _, tc := range []struct {
		name   string
		target string
		cookie *http.Cookie
	}{
		{"anonymous", "/author/author-aaaaaa?name_changed=1", nil},
		{"other", "/author/author-aaaaaa?name_changed=1", bobCookie},
		{"self_without_flag", "/author/author-aaaaaa", aliceCookie},
	} {
		rec = env.get(tc.target, tc.cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", tc.name, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "Display name changed") {
			t.Errorf("%s must not show success banner", tc.name)
		}
	}
}

func TestDisplayNameVisibleAcrossRenderingAndExpiresAfter30Days(t *testing.T) {
	env := newTestEnv(t)
	const aliceID = "author-aaaaaa"
	const oldName = "Mateusz Worotyński"
	const newName = "Bolec Testowy"
	const visible = "Bolec Testowy (Mateusz Worotyński)"
	env.addAuthor(aliceID, oldName)
	env.addAuthor("author-bbbbbb", "Jan Kowalski")
	sess, aliceCookie := env.sessionFor(aliceID)
	_, bobCookie := env.sessionFor("author-bbbbbb")

	env.publishPage("docs/one", aliceID, "Doc One", nil, "<!-- block:block-b1 -->\nVersion one\n")
	publishNextRevision(t, env, "docs/one", aliceID, "Doc One", nil, "<!-- block:block-b1 -->\nVersion two\n", 1)

	beforeAuthor, err := env.auth.GetAuthor(aliceID)
	if err != nil {
		t.Fatal(err)
	}
	beforeStats := env.wiki.AuthorStats(aliceID)
	beforePage, err := env.wiki.GetPage("docs/one")
	if err != nil {
		t.Fatal(err)
	}
	pageFiles, err := filepath.Glob(filepath.Join(env.dir, "pages", "docs", "one", "revisions", "*", "page.json"))
	if err != nil || len(pageFiles) != 2 {
		t.Fatalf("page.json glob = %v, %v; want 2", pageFiles, err)
	}
	beforeFiles := make(map[string][]byte, len(pageFiles))
	for _, f := range pageFiles {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		beforeFiles[f] = data
	}

	rec := env.postForm(sess, aliceCookie, "/author/"+aliceID+"/display-name", url.Values{"display_name": {newName}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST rename = %d body=%s", rec.Code, rec.Body.String())
	}

	// Profile, pages metadata, recent, home, section listing, history,
	// revisions and diff all render the transitional name.
	rendered := map[string]string{
		"profile":  "/author/" + aliceID,
		"page":     "/docs/one",
		"recent":   "/recent",
		"home":     "/",
		"section":  "/docs",
		"history":  "/docs/one/history",
		"revision": "/docs/one/revisions/1",
		"diff":     "/docs/one/diff/1/2",
	}
	for name, target := range rendered {
		rec = env.get(target, aliceCookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s(%s) = %d", name, target, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, visible) {
			t.Errorf("%s missing visible name %q", name, visible)
		}
		if name == "profile" && !strings.Contains(body, "<h1>"+visible+"</h1>") {
			t.Errorf("profile H1 missing visible name: %s", body)
		}
		if name == "diff" && strings.Count(body, visible) < 2 {
			t.Errorf("diff should show visible name on both sides, got %d", strings.Count(body, visible))
		}
		if name == "page" && !strings.Contains(body, `href="/author/`+aliceID+`"`) {
			t.Error("page author link changed")
		}
	}

	// Locked page rendering also uses the visible name.
	if rec := env.get("/docs/one/edit", aliceCookie); rec.Code != http.StatusOK {
		t.Fatalf("alice open editor = %d", rec.Code)
	}
	rec = env.get("/docs/one/edit", bobCookie)
	if rec.Code != http.StatusLocked || !strings.Contains(rec.Body.String(), visible) {
		t.Fatalf("locked page = %d, missing visible name %q", rec.Code, visible)
	}

	// Identity, stats, authorship and page/revision files stay unchanged.
	afterAuthor, err := env.auth.GetAuthor(aliceID)
	if err != nil {
		t.Fatal(err)
	}
	if afterAuthor.AuthorID != beforeAuthor.AuthorID ||
		!afterAuthor.CreatedAt.Equal(beforeAuthor.CreatedAt) ||
		len(afterAuthor.Credentials) != len(beforeAuthor.Credentials) ||
		afterAuthor.DisplayName != newName {
		t.Fatalf("author identity/credentials changed: before=%+v after=%+v", beforeAuthor, afterAuthor)
	}
	if got := env.wiki.AuthorStats(aliceID); got != beforeStats {
		t.Fatalf("stats changed after rename: before=%+v after=%+v", beforeStats, got)
	}
	afterPage, err := env.wiki.GetPage("docs/one")
	if err != nil {
		t.Fatal(err)
	}
	if afterPage.Snapshot.Meta.UpdatedBy != beforePage.Snapshot.Meta.UpdatedBy ||
		afterPage.Snapshot.Revision != beforePage.Snapshot.Revision ||
		afterPage.Snapshot.Meta.CreatedBy != beforePage.Snapshot.Meta.CreatedBy {
		t.Fatalf("page metadata changed after rename: before=%+v after=%+v", beforePage.Snapshot.Meta, afterPage.Snapshot.Meta)
	}
	for _, f := range pageFiles {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != string(beforeFiles[f]) {
			t.Fatalf("rename modified page revision file %s", f)
		}
	}

	// Before the 30-day boundary the old name is still visible.
	env.clock.Advance(auth.DisplayNameRetention - time.Second)
	rec = env.get("/author/"+aliceID, aliceCookie)
	if !strings.Contains(rec.Body.String(), "<h1>"+visible+"</h1>") {
		t.Fatalf("profile before boundary lost old name: %s", rec.Body.String())
	}

	// At exactly 30 days the old name disappears from every public rendering.
	// Sessions from before the jump expired with their 1h TTL; sign in fresh.
	env.clock.Advance(time.Second)
	freshSess, freshCookie := env.sessionFor(aliceID)
	_ = freshSess
	for name, target := range rendered {
		rec = env.get(target, freshCookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s after expiry = %d", name, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, newName) {
			t.Errorf("%s after expiry missing current name %q", name, newName)
		}
		if strings.Contains(body, oldName) {
			t.Errorf("%s after expiry still renders old name %q", name, oldName)
		}
		if name == "profile" && !strings.Contains(body, "<h1>"+newName+"</h1>") {
			t.Errorf("profile after expiry H1 not current-only: %s", body)
		}
	}
	// Header/avatar initials are derived only from the current name.
	rec = env.get("/", freshCookie)
	header := headerHTML(t, rec.Body.String())
	if !strings.Contains(header, `>BT</a>`) || strings.Contains(header, `>MW</a>`) || strings.Contains(header, oldName) {
		t.Errorf("header after rename wrong: %s", header)
	}
	profileRec := env.get("/author/" + aliceID)
	if profileRec.Code != http.StatusOK || !strings.Contains(profileRec.Body.String(), "Created blocks") {
		t.Fatalf("profile after expiry/author link broken = %d", profileRec.Code)
	}
}

func TestDisplayNameFormEscapingAndNoInlineScripts(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	evil := `<img src=x onerror=alert(1)> Kowalski`
	rec := env.postForm(sess, cookie, "/author/author-aaaaaa/display-name", url.Values{"display_name": {evil}})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("XSS name POST = %d, want 400", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, evil) {
		t.Fatal("raw user-supplied name leaked into error re-render")
	}
	if !strings.Contains(body, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Error("expected escaped form value for rejected input")
	}
	assertNoInlineHandlers(t, rec.Body.Bytes())
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())

	// Legacy stored name containing HTML is escaped in public renderings.
	env.addAuthor("author-bbbbbb", `<script>alert(1)</script> Bob`)
	for _, target := range []string{"/author/author-bbbbbb", "/docs/one"} {
		if target == "/docs/one" {
			env.publishPage("docs/one", "author-bbbbbb", "Doc One", nil, "<!-- block:block-b1 -->\nHello\n")
		}
		rec = env.get(target)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", target, rec.Code)
		}
		body = rec.Body.String()
		if strings.Contains(body, "<script>alert(1)</script>") {
			t.Fatalf("%s rendered raw script from display name", target)
		}
		if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
			t.Errorf("%s missing escaped display name", target)
		}
		assertNoInlineHandlers(t, rec.Body.Bytes())
		assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	}
}
