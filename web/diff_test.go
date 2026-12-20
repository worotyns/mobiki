package web

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/model"
	"github.com/worotyns/mobiki/internal/storage"
)

func publishNextRevision(t *testing.T, env *testEnv, path, authorID, title string, tags []string, content string, expectedRevision int) {
	t.Helper()
	if err := env.wiki.Load(); err != nil {
		t.Fatalf("wiki.Load: %v", err)
	}
	sess, err := env.wiki.OpenEditor(path, authorID)
	if err != nil {
		t.Fatalf("OpenEditor(%q): %v", path, err)
	}
	draft, _, err := env.wiki.SaveDraft(authorID, sess.PageID, sess.LockToken, sess.DraftVersion, title, tags, content)
	if err != nil {
		t.Fatalf("SaveDraft(%q): %v", path, err)
	}
	if _, err := env.wiki.Publish(authorID, sess.PageID, sess.LockToken, expectedRevision,
		draft.DraftVersion, draft.Title, draft.Tags, draft.Content, draft.BlockIDs); err != nil {
		t.Fatalf("Publish(%q): %v", path, err)
	}
}

func TestDiffRouteViewsAndLinks(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.addAuthor("author-bbbbbb", "Bob Jones")

	env.publishPage("docs/guides/page", "author-aaaaaa", "Guide", []string{"docs"},
		"# Guide\n\nOld line\n\nShared context line\n")
	env.clock.Advance(time.Hour)
	publishNextRevision(t, env, "docs/guides/page", "author-bbbbbb", "Guide Two", []string{"docs", "updated"},
		"# Guide\n\nNew line\n\nAdded line\n\nShared context line\n", 1)

	// Diff view is public and shows both revisions' metadata and a unified diff.
	rec := env.get("/docs/guides/page/diff/1/2")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET diff = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"From revision 1", "To revision 2",
		"Guide", "Guide Two",
		"Alice Smith", "Bob Jones",
		"/docs/guides/page/revisions/1", "/docs/guides/page/revisions/2",
		"/docs/guides/page/history",
		"@@ -", "diff-del", "diff-add", "diff-ctx",
		"Old line", "New line", "Added line", "Shared context line",
		"+3 added", "-1 removed",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("diff page missing %q", want)
		}
	}
	if strings.Contains(body, "No changes between") {
		t.Error("diff page with changes reported no changes")
	}
	assertNoInlineHandlers(t, rec.Body.Bytes())
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertSecurityHeaders(t, rec)

	// HEAD is allowed.
	if rec := env.doRequest(http.MethodHead, "/docs/guides/page/diff/1/2", nil, "", nil, nil, ""); rec.Code != http.StatusOK {
		t.Errorf("HEAD diff = %d, want 200", rec.Code)
	}
	// Non-GET/HEAD methods are rejected with 405 and Allow: GET.
	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := env.doRequest(method, "/docs/guides/page/diff/1/2", nil, "", nil, nil, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s diff = %d, want 405", method, rec.Code)
		}
		if allow := rec.Header().Get("Allow"); allow != "GET" {
			t.Errorf("%s diff Allow = %q, want GET", method, allow)
		}
	}
	// POST passes the global CSRF middleware first; with a valid token the
	// route itself rejects it as method not allowed.
	csrfToken, csrfCookie := env.anonCSRF()
	rec = env.doRequest(http.MethodPost, "/docs/guides/page/diff/1/2", nil, "",
		[]*http.Cookie{csrfCookie}, map[string]string{"X-CSRF-Token": csrfToken}, "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST diff = %d, want 405 body=%s", rec.Code, rec.Body.String())
	}
	if allow := rec.Header().Get("Allow"); allow != "GET" {
		t.Errorf("POST diff Allow = %q, want GET", allow)
	}

	// from == to returns a readable 200 no-changes view.
	for _, target := range []string{"/docs/guides/page/diff/1/1", "/docs/guides/page/diff/2/2"} {
		rec := env.get(target)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200 body=%s", target, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "No changes between revision") {
			t.Errorf("GET %s missing no-changes message: %s", target, rec.Body.String())
		}
	}

	// Invalid numbers and malformed paths -> 400.
	for _, target := range []string{
		"/docs/guides/page/diff/0/2",
		"/docs/guides/page/diff/1/0",
		"/docs/guides/page/diff/-1/2",
		"/docs/guides/page/diff/abc/2",
		"/docs/guides/page/diff/1/abc",
		"/docs/guides/page/diff/1/2/3",
		"/Bad/diff/1/2",
	} {
		if rec := env.get(target); rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400 body=%s", target, rec.Code, rec.Body.String())
		}
	}

	// Missing page or missing revision -> 404.
	for _, target := range []string{
		"/docs/guides/page/diff/1/99",
		"/docs/guides/page/diff/99/2",
		"/docs/guides/missing/diff/1/2",
		"/missing/diff/1/1",
	} {
		if rec := env.get(target); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404 body=%s", target, rec.Code, rec.Body.String())
		}
	}

	// History links to diff between previous and current/other revisions, without JS.
	rec = env.get("/docs/guides/page/history")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET history = %d", rec.Code)
	}
	hist := rec.Body.String()
	if !strings.Contains(hist, `href="/docs/guides/page/diff/1/2"`) {
		t.Error("history missing changes link revision 1 -> 2")
	}
	if !strings.Contains(hist, "Changes to current") {
		t.Error("history missing changes-to-current link for old revision")
	}
	if !strings.Contains(hist, `href="/docs/guides/page/revisions/1"`) || !strings.Contains(hist, `href="/docs/guides/page/revisions/2"`) {
		t.Error("history missing revision links")
	}
	assertNoInlineHandlers(t, rec.Body.Bytes())

	// Revision screen links: current has changes vs previous, old has both links.
	rec = env.get("/docs/guides/page/revisions/2")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET revision 2 = %d", rec.Code)
	}
	rev2 := rec.Body.String()
	if !strings.Contains(rev2, `href="/docs/guides/page/diff/1/2"`) || !strings.Contains(rev2, "Changes vs previous") {
		t.Error("revision 2 missing Changes vs previous link")
	}
	if strings.Contains(rev2, "Changes vs current") {
		t.Error("current revision should not show Changes vs current")
	}
	assertNoInlineHandlers(t, rec.Body.Bytes())

	rec = env.get("/docs/guides/page/revisions/1")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET revision 1 = %d", rec.Code)
	}
	rev1 := rec.Body.String()
	if strings.Contains(rev1, "Changes vs previous") {
		t.Error("first revision should not show Changes vs previous")
	}
	if !strings.Contains(rev1, `href="/docs/guides/page/diff/1/2"`) || !strings.Contains(rev1, "Changes vs current") {
		t.Error("revision 1 missing Changes vs current link")
	}
	assertNoInlineHandlers(t, rec.Body.Bytes())
}

func TestDiffNoLinkForOnlyRevision(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("solo", "author-aaaaaa", "Solo", nil, "Only line\n")

	rec := env.get("/solo/history")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET history = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "/solo/diff/") {
		t.Error("single-revision history should not link to diff")
	}
	rec = env.get("/solo/revisions/1")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET revision = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "/solo/diff/") {
		t.Error("single-revision revision page should not link to diff")
	}
}

func TestDiffEscapesUserContent(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.addAuthor("author-bbbbbb", "Bob Jones")

	title1 := `</title><script>alert("t1")</script>`
	content1 := "<script>alert('one')</script>\n\n<img src=x onerror=alert(1)>\n\nplain old\n"
	title2 := `<svg onload=alert(2)>`
	content2 := "<script>alert('two')</script>\n\n\"><iframe src=javascript:alert(1)></iframe>\n\nplain new\n"
	env.publishPage("xss/page", "author-aaaaaa", title1, nil, content1)
	env.clock.Advance(time.Hour)
	publishNextRevision(t, env, "xss/page", "author-bbbbbb", title2, nil, content2, 1)

	rec := env.get("/xss/page/diff/1/2")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET xss diff = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, raw := range []string{
		`<script>alert("t1")</script>`,
		`<script>alert('one')</script>`,
		`<script>alert('two')</script>`,
		`<img src=x onerror=alert(1)>`,
		`<svg onload=alert(2)>`,
		`<iframe src=javascript:alert(1)>`,
		`onerror=alert(1)>`,
		`onload=alert(2)>`,
	} {
		if strings.Contains(body, raw) {
			t.Errorf("diff page contains unescaped user content %q", raw)
		}
	}
	for _, escaped := range []string{`&lt;script&gt;`, `&lt;img`, `&lt;svg`, `&lt;iframe`} {
		if !strings.Contains(body, escaped) {
			t.Errorf("diff page missing escaped content %q", escaped)
		}
	}
	assertNoInlineHandlers(t, rec.Body.Bytes())
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertSecurityHeaders(t, rec)

	// History and revision metadata also escape titles.
	for _, target := range []string{"/xss/page/history", "/xss/page/revisions/1", "/xss/page/revisions/2"} {
		rec := env.get(target)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", target, rec.Code)
		}
		b := rec.Body.String()
		if strings.Contains(b, `<script>alert(`) || strings.Contains(b, `<svg onload`) {
			t.Errorf("GET %s contains raw user HTML", target)
		}
		assertNoInlineHandlers(t, rec.Body.Bytes())
	}
}

func TestDiffLegacyRevisionWithBlockMarkers(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.addAuthor("author-bbbbbb", "Bob Jones")
	t0 := env.clock.Now()
	pageID := "page-legacy123456"
	legacyMD := "<!-- block:block-a -->\nLegacy first line\n\n<!-- block:block-b -->\nLegacy second line\n"
	meta := model.PageMeta{
		SchemaVersion:     model.SchemaVersion,
		PageID:            pageID,
		Path:              "legacy/diff",
		Title:             "Legacy Diff",
		CreatedAt:         t0,
		UpdatedAt:         t0,
		CreatedBy:         "author-aaaaaa",
		UpdatedBy:         "author-aaaaaa",
		PublishedRevision: 1,
		Tags:              []string{},
		Blocks: []model.BlockMeta{
			{ID: "block-a", Type: model.BlockParagraph, CreatedBy: "author-aaaaaa", CreatedAt: t0, UpdatedBy: "author-aaaaaa", UpdatedAt: t0},
			{ID: "block-b", Type: model.BlockParagraph, CreatedBy: "author-aaaaaa", CreatedAt: t0, UpdatedBy: "author-aaaaaa", UpdatedAt: t0},
		},
		Assets: []string{},
	}
	pages, err := storage.NewPageStore(env.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pages.CreatePage("legacy/diff", pageID, meta, legacyMD); err != nil {
		t.Fatalf("CreatePage legacy: %v", err)
	}
	if err := env.wiki.RebuildIndexes(); err != nil {
		t.Fatalf("RebuildIndexes: %v", err)
	}

	env.clock.Advance(time.Hour)
	// Publish a clean revision 2 while preserving the legacy block IDs.
	sess, err := env.wiki.OpenEditor("legacy/diff", "author-bbbbbb")
	if err != nil {
		t.Fatalf("OpenEditor legacy: %v", err)
	}
	clean := "Legacy first line\n\nLegacy second line changed\n"
	draft, _, err := env.wiki.SaveDraft("author-bbbbbb", sess.PageID, sess.LockToken, sess.DraftVersion,
		"Legacy Diff Updated", nil, clean, []string{"block-a", "block-b"})
	if err != nil {
		t.Fatalf("SaveDraft legacy: %v", err)
	}
	if _, err := env.wiki.Publish("author-bbbbbb", sess.PageID, sess.LockToken, 1,
		draft.DraftVersion, draft.Title, draft.Tags, draft.Content, draft.BlockIDs); err != nil {
		t.Fatalf("Publish legacy rev2: %v", err)
	}

	rec := env.get("/legacy/diff/diff/1/2")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET legacy diff = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		`&lt;!-- block:block-a --&gt;`,
		`&lt;!-- block:block-b --&gt;`,
		"Legacy second line changed",
		"diff-del",
		"diff-add",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("legacy diff page missing %q", want)
		}
	}
	assertNoInlineHandlers(t, rec.Body.Bytes())
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())

	// Stored legacy revision was not rewritten.
	legacyPath := filepath.Join(env.dir, "pages", "legacy", "diff", "revisions", "000001", "page.md")
	data, err := os.ReadFile(legacyPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != legacyMD {
		t.Fatalf("legacy revision 1 changed: %q", data)
	}

	// Corrupt page returns 500 on diff route.
	manifest := filepath.Join(env.dir, "pages", "legacy", "diff", "current.json")
	if err := os.WriteFile(manifest, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := env.wiki.RebuildIndexes(); err != nil {
		t.Fatal(err)
	}
	rec = env.get("/legacy/diff/diff/1/2")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET corrupt page diff = %d, want 500 body=%s", rec.Code, rec.Body.String())
	}
}

func TestDiffWikiServiceErrorsMapToHTTP(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.publishPage("service/check", "author-aaaaaa", "Service", nil, "One line\n")
	env.clock.Advance(time.Hour)
	publishNextRevision(t, env, "service/check", "author-aaaaaa", "Service", nil, "Two lines\n\nMore\n", 1)

	if rec := env.get("/service/check/diff/1/2"); rec.Code != http.StatusOK {
		t.Fatalf("valid diff = %d", rec.Code)
	}
	if rec := env.get("/service/check/diff/2/1"); rec.Code != http.StatusOK {
		t.Fatalf("reverse diff = %d", rec.Code)
	}
}
