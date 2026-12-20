package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/storage"
	"github.com/worotyns/mobiki/internal/wiki"
)

func TestFullEditAutosavePublishRevisionRestoreFlow(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.addAuthor("author-bbbbbb", "Bob Jones")
	sess, cookie := env.sessionFor("author-aaaaaa")

	// Create a new page through /create -> new draft, not published yet.
	rec := env.postForm(sess, cookie, "/create", url.Values{"path": {"docs/hello"}, "title": {"Hello"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/docs/hello/edit" {
		t.Fatalf("POST /create = %d loc=%q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if rec := env.get("/docs/hello"); rec.Code != http.StatusNotFound {
		t.Fatalf("GET unpublished page = %d, want 404", rec.Code)
	}

	// Open editor and inspect the DOM/config contract for the #8 editor.
	rec = env.get("/docs/hello/edit", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET edit new = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, id := range []string{
		`id="editor-app"`, `id="editor-toolbar"`, `id="editor-content"`, `id="editor-status"`,
		`id="page-title"`, `id="page-tags"`, `id="publish-button"`, `id="editor-config"`,
		`/static/js/editor.bundle.js`, `/static/vendor/alpine.csp.min.js`,
	} {
		if !strings.Contains(body, id) {
			t.Errorf("editor page missing %s", id)
		}
	}
	if strings.Contains(body, "/static/js/auth.js") {
		t.Error("editor page should not load auth.js")
	}
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())
	assertNoInlineHandlers(t, rec.Body.Bytes())
	assertSecurityHeaders(t, rec)
	if csrf := extractMetaCSRF(t, rec.Body.Bytes()); csrf != sess.CSRFToken {
		t.Fatalf("editor meta csrf = %q, want session token", csrf)
	}

	cfg := extractEditorConfig(t, rec.Body.Bytes())
	pageID, _ := cfg["pageId"].(string)
	token, _ := cfg["token"].(string)
	if pageID == "" || token == "" {
		t.Fatalf("editor config missing pageId/token: %v", cfg)
	}
	if cfg["path"] != "docs/hello" || cfg["title"] != "Hello" || cfg["isNew"] != true {
		t.Fatalf("editor config = %v", cfg)
	}
	if cfg["draftVersion"] != float64(1) || cfg["expectedRevision"] != float64(0) {
		t.Fatalf("editor versions = %v", cfg)
	}
	if cfg["csrfToken"] != sess.CSRFToken {
		t.Fatalf("editor config csrf = %v", cfg["csrfToken"])
	}
	if cfg["autosaveDebounceMs"] != float64(1500) || cfg["heartbeatIntervalMs"] != float64(60000) {
		t.Fatalf("editor timings = %v %v", cfg["autosaveDebounceMs"], cfg["heartbeatIntervalMs"])
	}
	endpoints, _ := cfg["endpoints"].(map[string]any)
	for k, want := range map[string]string{"draft": "/api/draft", "publish": "/api/publish", "heartbeat": "/api/heartbeat", "assets": "/api/assets"} {
		if endpoints[k] != want {
			t.Errorf("editor endpoint %s = %v, want %s", k, endpoints[k], want)
		}
	}

	// Save draft (autosave) with token and CSRF header.
	content1 := "<!-- block:block-b1 -->\nHello **world** linking [[docs/target]]\n"
	rec = env.postJSON(sess, cookie, "/api/draft", map[string]any{
		"page_id":            pageID,
		"token":              token,
		"base_draft_version": 1,
		"title":              "Hello World",
		"tags":               []string{"tag1", "tag2"},
		"content":            content1,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/draft = %d body=%s", rec.Code, rec.Body.String())
	}
	out := decodeJSONBody(t, rec)
	if out["draft_version"] != float64(2) {
		t.Fatalf("draft response = %v", out)
	}
	if _, err := time.Parse(time.RFC3339Nano, out["expires_at"].(string)); err != nil {
		t.Errorf("draft expires_at not RFC3339: %v", out["expires_at"])
	}
	if _, err := time.Parse(time.RFC3339Nano, out["updated_at"].(string)); err != nil {
		t.Errorf("draft updated_at not RFC3339: %v", out["updated_at"])
	}

	// Heartbeat works and returns expiry.
	rec = env.postJSON(sess, cookie, "/api/heartbeat", map[string]any{"page_id": pageID, "token": token})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/heartbeat = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, ok := decodeJSONBody(t, rec)["expires_at"]; !ok {
		t.Fatal("heartbeat missing expires_at")
	}

	// Stale draft version, invalid token and missing CSRF.
	rec = env.postJSON(sess, cookie, "/api/draft", map[string]any{"page_id": pageID, "token": token, "base_draft_version": 1, "title": "Hello World", "tags": []string{"tag1", "tag2"}, "content": content1})
	if rec.Code != http.StatusConflict || decodeJSONBody(t, rec)["code"] != "draft_conflict" {
		t.Fatalf("stale draft = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.postJSON(sess, cookie, "/api/draft", map[string]any{"page_id": pageID, "token": "wrong-token", "base_draft_version": 2, "title": "Hello World", "tags": []string{"tag1", "tag2"}, "content": content1})
	if rec.Code != http.StatusForbidden || decodeJSONBody(t, rec)["code"] != "invalid_token" {
		t.Fatalf("bad token draft = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.doRequest(http.MethodPost, "/api/draft", []byte(`{}`), "application/json", []*http.Cookie{cookie}, nil, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("draft without CSRF = %d", rec.Code)
	}
	// Invalid document (duplicate block IDs) -> 422.
	badContent := "<!-- block:block-dup -->\nOne\n\n<!-- block:block-dup -->\nTwo\n"
	rec = env.postJSON(sess, cookie, "/api/draft", map[string]any{"page_id": pageID, "token": token, "base_draft_version": 2, "title": "Hello World", "tags": []string{}, "content": badContent})
	if rec.Code != http.StatusUnprocessableEntity || decodeJSONBody(t, rec)["code"] != "invalid_document" {
		t.Fatalf("invalid document draft = %d body=%s", rec.Code, rec.Body.String())
	}
	// Cross-author token use is forbidden.
	env.addAuthor("author-cccccc", "Carol White")
	sessC, cookieC := env.sessionFor("author-cccccc")
	rec = env.postJSON(sessC, cookieC, "/api/draft", map[string]any{"page_id": pageID, "token": token, "base_draft_version": 2, "title": "Hello World", "tags": []string{"tag1", "tag2"}, "content": content1})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-author draft = %d body=%s", rec.Code, rec.Body.String())
	}

	// Publish revision 1.
	rec = env.postJSON(sess, cookie, "/api/publish", map[string]any{
		"page_id":           pageID,
		"token":             token,
		"expected_revision": 0,
		"draft_version":     2,
		"title":             "Hello World",
		"tags":              []string{"tag1", "tag2"},
		"content":           content1,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/publish = %d body=%s", rec.Code, rec.Body.String())
	}
	out = decodeJSONBody(t, rec)
	if out["revision"] != float64(1) || out["url"] != "/docs/hello" || out["redirect"] != "/docs/hello" {
		t.Fatalf("publish response = %v", out)
	}
	// Lock released after publish.
	rec = env.postJSON(sess, cookie, "/api/heartbeat", map[string]any{"page_id": pageID, "token": token})
	if rec.Code != http.StatusGone || decodeJSONBody(t, rec)["code"] != "lock_expired" {
		t.Fatalf("heartbeat after publish = %d body=%s", rec.Code, rec.Body.String())
	}

	// Public page rendering.
	rec = env.get("/docs/hello")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET published page = %d", rec.Code)
	}
	pageBody := rec.Body.String()
	for _, want := range []string{"Hello World", "<strong>world</strong>", `href="/docs/target"`, "tag1", "tag2", "Alice Smith", "/docs/hello/history"} {
		if !strings.Contains(pageBody, want) {
			t.Errorf("published page missing %q", want)
		}
	}
	if !strings.Contains(pageBody, "/login?next=%2Fdocs%2Fhello%2Fedit") {
		t.Error("anonymous page missing login-next edit link")
	}
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())

	// Search, recent, random.
	rec = env.get("/search?q=world")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Hello World") || !strings.Contains(rec.Body.String(), "/docs/hello") {
		t.Fatalf("search results missing page: %d", rec.Code)
	}
	rec = env.get("/search?q=tag2")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Hello World") {
		t.Fatalf("tag search missing page: %d", rec.Code)
	}
	rec = env.get("/recent")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Hello World") {
		t.Fatalf("recent missing page: %d", rec.Code)
	}
	rec = env.get("/random")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/docs/hello" {
		t.Fatalf("random = %d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	// Revision view and 404/400.
	rec = env.get("/docs/hello/revisions/1")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Revision 1") || !strings.Contains(rec.Body.String(), "<strong>world</strong>") {
		t.Fatalf("revision 1 view = %d", rec.Code)
	}
	if rec := env.get("/docs/hello/revisions/99"); rec.Code != http.StatusNotFound {
		t.Errorf("missing revision = %d, want 404", rec.Code)
	}
	if rec := env.get("/docs/hello/revisions/abc"); rec.Code != http.StatusBadRequest {
		t.Errorf("bad revision = %d, want 400", rec.Code)
	}

	// History shows revision 1 as current, no restore form for current.
	rec = env.get("/docs/hello/history", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET history = %d", rec.Code)
	}
	hist := rec.Body.String()
	if !strings.Contains(hist, "#1") || !strings.Contains(hist, "/docs/hello/revisions/1") || !strings.Contains(hist, "Alice Smith") {
		t.Fatalf("history missing revision info: %s", hist)
	}
	if strings.Contains(hist, `action="/docs/hello/restore/1"`) {
		t.Error("restore form should not be shown for current revision")
	}

	// Open editor for revision 2, save draft, publish.
	rec = env.get("/docs/hello/edit", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET edit existing = %d body=%s", rec.Code, rec.Body.String())
	}
	cfg = extractEditorConfig(t, rec.Body.Bytes())
	if cfg["expectedRevision"] != float64(1) || cfg["isNew"] != false || cfg["pageId"] != pageID {
		t.Fatalf("existing editor config = %v", cfg)
	}
	cleanContent1 := "Hello **world** linking [[docs/target]]\n"
	if cfg["content"] != cleanContent1 {
		t.Fatalf("existing editor content = %q, want %q", cfg["content"], cleanContent1)
	}
	ids, _ := cfg["blockIds"].([]any)
	if len(ids) != 1 || ids[0] != "block-b1" {
		t.Fatalf("existing editor blockIds = %v, want [block-b1]", cfg["blockIds"])
	}
	token2 := cfg["token"].(string)
	draftVersion := int(cfg["draftVersion"].(float64))
	content2 := "<!-- block:block-b1 -->\nUpdated **content** for [[docs/target]]\n"
	rec = env.postJSON(sess, cookie, "/api/draft", map[string]any{
		"page_id":            pageID,
		"token":              token2,
		"base_draft_version": draftVersion,
		"title":              "Hello World",
		"tags":               []string{"tag1", "tag2"},
		"content":            content2,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("draft rev2 = %d body=%s", rec.Code, rec.Body.String())
	}
	draftVersion2 := int(decodeJSONBody(t, rec)["draft_version"].(float64))

	// Publishing with wrong expected revision -> 409.
	rec = env.postJSON(sess, cookie, "/api/publish", map[string]any{
		"page_id": pageID, "token": token2, "expected_revision": 0, "draft_version": draftVersion2,
		"title": "Hello World", "tags": []string{"tag1", "tag2"}, "content": content2,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("publish stale revision = %d body=%s", rec.Code, rec.Body.String())
	}
	if code := decodeJSONBody(t, rec)["code"]; code != "draft_conflict" && code != "revision_conflict" {
		t.Fatalf("publish stale revision code = %v", code)
	}
	rec = env.postJSON(sess, cookie, "/api/publish", map[string]any{
		"page_id": pageID, "token": token2, "expected_revision": 1, "draft_version": draftVersion2,
		"title": "Hello World", "tags": []string{"tag1", "tag2"}, "content": content2,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("publish rev2 = %d body=%s", rec.Code, rec.Body.String())
	}
	if decodeJSONBody(t, rec)["revision"] != float64(2) {
		t.Fatalf("publish rev2 body = %s", rec.Body.String())
	}

	// Current page updated; revision 1 preserved.
	rec = env.get("/docs/hello")
	if !strings.Contains(rec.Body.String(), "<strong>content</strong>") || strings.Contains(rec.Body.String(), "Hello <strong>world</strong>") {
		t.Fatalf("current page not updated: %s", rec.Body.String())
	}
	rec = env.get("/docs/hello/revisions/1")
	if !strings.Contains(rec.Body.String(), "Hello <strong>world</strong>") {
		t.Fatalf("revision 1 changed: %s", rec.Body.String())
	}

	// History now offers restore form with expected_revision=2.
	rec = env.get("/docs/hello/history", cookie)
	hist = rec.Body.String()
	if !strings.Contains(hist, `action="/docs/hello/restore/1"`) || !strings.Contains(hist, `name="expected_revision" value="2"`) {
		t.Fatalf("history missing restore form: %s", hist)
	}
	if !strings.Contains(hist, "#2") || !strings.Contains(hist, "#1") {
		t.Fatal("history missing revisions")
	}
	// Anonymous history has no restore form but has sign-in link.
	rec = env.get("/docs/hello/history")
	if strings.Contains(rec.Body.String(), `action="/docs/hello/restore/1"`) {
		t.Error("anonymous history should not show restore form")
	}
	if !strings.Contains(rec.Body.String(), "/login?next=") {
		t.Error("anonymous history missing sign-in link")
	}

	// Restore revision 1 creates a new revision 3, preserving revision 2.
	rec = env.postForm(sess, cookie, "/docs/hello/restore/1", url.Values{"expected_revision": {"2"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/docs/hello" {
		t.Fatalf("POST restore = %d loc=%q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	rec = env.get("/docs/hello")
	if !strings.Contains(rec.Body.String(), "Hello <strong>world</strong>") {
		t.Fatalf("restore did not restore content: %s", rec.Body.String())
	}
	rec = env.get("/docs/hello/revisions/2")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Updated <strong>content</strong>") {
		t.Fatalf("restore removed newer revision: %d", rec.Code)
	}
	rec = env.get("/docs/hello/history", cookie)
	hist = rec.Body.String()
	for _, rev := range []string{"#3", "#2", "#1"} {
		if !strings.Contains(hist, rev) {
			t.Errorf("history after restore missing %s", rev)
		}
	}

	// Stale restore expected_revision and missing expected_revision.
	rec = env.postForm(sess, cookie, "/docs/hello/restore/2", url.Values{"expected_revision": {"2"}})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Restore conflict") {
		t.Fatalf("stale restore = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.postForm(sess, cookie, "/docs/hello/restore/2", url.Values{})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("restore missing expected_revision = %d", rec.Code)
	}
	// Repair expected_revision present but revision missing -> 404.
	rec = env.postForm(sess, cookie, "/docs/hello/restore/99", url.Values{"expected_revision": {"3"}})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("restore missing revision = %d", rec.Code)
	}

	// Backlinks: second page links to /docs/hello.
	env.publishPage("docs/other", "author-bbbbbb", "Other Page", nil, "<!-- block:block-b1 -->\nSee [[docs/hello]] and uniqueothertoken\n")
	rec = env.get("/docs/hello")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Linked from") || !strings.Contains(rec.Body.String(), "/docs/other") {
		t.Fatalf("backlinks missing: %d", rec.Code)
	}
	rec = env.get("/search?q=uniqueothertoken")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Other Page") {
		t.Fatalf("search second page = %d", rec.Code)
	}
	rec = env.get("/recent")
	if !strings.Contains(rec.Body.String(), "Other Page") || !strings.Contains(rec.Body.String(), "Hello World") {
		t.Fatalf("recent missing pages: %s", rec.Body.String())
	}
	rec = env.get("/random")
	if rec.Code != http.StatusFound {
		t.Fatalf("random = %d", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if loc != "/docs/hello" && loc != "/docs/other" {
		t.Fatalf("random location = %q", loc)
	}

	// Editor config JSON safely escapes </script> in titles.
	rec = env.postForm(sess, cookie, "/create", url.Values{"path": {"xss-title"}, "title": {"</script><script>alert(1)</script>"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("create xss-title = %d", rec.Code)
	}
	rec = env.get("/xss-title/edit", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("edit xss-title = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "</script><script>alert(1)</script>") {
		t.Fatal("editor config JSON not safely escaped")
	}
	if !strings.Contains(rec.Body.String(), `\u003c/script\u003e`) {
		t.Error("expected HTML-escaped JSON sequence in editor config")
	}
	extractEditorConfig(t, rec.Body.Bytes())
	assertScriptsExternalOrJSON(t, rec.Body.Bytes())

	// JSON body limit (2 MiB) returns 413.
	huge := `{"page_id":"` + pageID + `","token":"` + token + `","base_draft_version":1,"title":"x","tags":[],"content":"` + strings.Repeat("a", defaultMaxBody) + `"}`
	rec = env.doRequest(http.MethodPost, "/api/draft", []byte(huge), "application/json", []*http.Cookie{cookie}, map[string]string{"X-CSRF-Token": sess.CSRFToken}, "")
	if rec.Code != http.StatusRequestEntityTooLarge || decodeJSONBody(t, rec)["code"] != "request_too_large" {
		t.Fatalf("oversized draft = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestReindexAPI(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	// Publish a page through a separate service so the running server's index
	// does not know about it (simulating external filesystem changes).
	pages, err := storage.NewPageStore(env.dir)
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := storage.NewDraftStore(env.dir)
	if err != nil {
		t.Fatal(err)
	}
	assetStore, err := assets.NewStore(env.dir, env.cfg.MaxAssetBytes)
	if err != nil {
		t.Fatal(err)
	}
	external, err := wiki.New(env.cfg, pages, drafts, assetStore, wiki.WithClock(env.clock.Now))
	if err != nil {
		t.Fatal(err)
	}
	if err := external.Load(); err != nil {
		t.Fatal(err)
	}
	extSess, err := external.StartNewPage("external-page", "author-aaaaaa", "External Page")
	if err != nil {
		t.Fatal(err)
	}
	draft, _, err := external.SaveDraft("author-aaaaaa", extSess.PageID, extSess.LockToken, extSess.DraftVersion, "External Page", nil, "<!-- block:block-b1 -->\nexternaluniquetoken\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := external.Publish("author-aaaaaa", extSess.PageID, extSess.LockToken, 0, draft.DraftVersion, draft.Title, draft.Tags, draft.Content); err != nil {
		t.Fatal(err)
	}

	// Running server index is stale.
	rec := env.get("/search?q=externaluniquetoken")
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "External Page") {
		t.Fatalf("stale index unexpectedly found external page: %d", rec.Code)
	}

	// Reindex requires CSRF and auth.
	anonCSRF, anonCookie := env.anonCSRF()
	rec = env.doRequest(http.MethodPost, "/api/reindex", nil, "", []*http.Cookie{anonCookie}, nil, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("reindex without CSRF = %d", rec.Code)
	}
	rec = env.doRequest(http.MethodPost, "/api/reindex", nil, "", []*http.Cookie{anonCookie}, map[string]string{"X-CSRF-Token": anonCSRF}, "")
	if rec.Code != http.StatusUnauthorized || decodeJSONBody(t, rec)["code"] != "unauthorized" {
		t.Fatalf("reindex anonymous = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.postJSON(sess, cookie, "/api/reindex", map[string]any{})
	if rec.Code != http.StatusOK || decodeJSONBody(t, rec)["ok"] != true {
		t.Fatalf("POST /api/reindex = %d body=%s", rec.Code, rec.Body.String())
	}

	// After rebuild the page is indexed, searchable and recent.
	rec = env.get("/search?q=externaluniquetoken")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "External Page") {
		t.Fatalf("reindex did not update search: %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.get("/recent")
	if !strings.Contains(rec.Body.String(), "External Page") {
		t.Fatal("reindex did not update recent")
	}
}

func TestEditorLockingAndExpiry(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.addAuthor("author-bbbbbb", "Bob Jones")
	env.publishPage("docs/lock", "author-aaaaaa", "Locked Page", nil, "<!-- block:block-b1 -->\nVersion one\n")

	aliceSess, aliceCookie := env.sessionFor("author-aaaaaa")
	bobSess, bobCookie := env.sessionFor("author-bbbbbb")

	// Alice opens editor and holds a lock.
	rec := env.get("/docs/lock/edit", aliceCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("Alice edit = %d", rec.Code)
	}
	cfg := extractEditorConfig(t, rec.Body.Bytes())
	pageID := cfg["pageId"].(string)
	aliceToken := cfg["token"].(string)

	// Bob sees 423 locked page with author name and expiry.
	rec = env.get("/docs/lock/edit", bobCookie)
	if rec.Code != http.StatusLocked {
		t.Fatalf("Bob edit locked = %d, want 423", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Page is being edited") || !strings.Contains(body, "Alice Smith") || !strings.Contains(body, "/author/author-aaaaaa") || !strings.Contains(body, "/docs/lock") {
		t.Fatalf("locked page missing details: %s", body)
	}
	// Bob cannot use Alice's lock token to save.
	rec = env.postJSON(bobSess, bobCookie, "/api/draft", map[string]any{
		"page_id": pageID, "token": aliceToken, "base_draft_version": 1,
		"title": "Locked Page", "tags": []string{}, "content": "<!-- block:block-b1 -->\nBob was here\n",
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("Bob with Alice token = %d body=%s", rec.Code, rec.Body.String())
	}

	// Locked history hides restore form, and restore while locked returns 423.
	// First create a second revision without Alice's lock via a fresh service
	// path? Instead use current lock and attempt restore of revision 1 (same
	// revision) -- still should be rejected as locked before revision checks.
	rec = env.postForm(bobSess, bobCookie, "/docs/lock/restore/1", url.Values{"expected_revision": {"1"}})
	if rec.Code != http.StatusLocked {
		t.Fatalf("restore while locked = %d, want 423", rec.Code)
	}
	rec = env.get("/docs/lock/history", bobCookie)
	hist := rec.Body.String()
	if !strings.Contains(hist, "currently being edited by") || strings.Contains(hist, `action="/docs/lock/restore/`) {
		t.Fatalf("history while locked wrong: %s", hist)
	}

	// Advance past the lock TTL: heartbeat and draft fail with 410.
	env.clock.Advance(15*time.Minute + time.Second)
	rec = env.postJSON(aliceSess, aliceCookie, "/api/heartbeat", map[string]any{"page_id": pageID, "token": aliceToken})
	if rec.Code != http.StatusGone || decodeJSONBody(t, rec)["code"] != "lock_expired" {
		t.Fatalf("expired heartbeat = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.postJSON(aliceSess, aliceCookie, "/api/draft", map[string]any{
		"page_id": pageID, "token": aliceToken, "base_draft_version": 1,
		"title": "Locked Page", "tags": []string{}, "content": "<!-- block:block-b1 -->\nLate save\n",
	})
	if rec.Code != http.StatusGone || decodeJSONBody(t, rec)["code"] != "lock_expired" {
		t.Fatalf("expired draft = %d body=%s", rec.Code, rec.Body.String())
	}

	// After expiry Bob can open editor.
	rec = env.get("/docs/lock/edit", bobCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("Bob edit after expiry = %d body=%s", rec.Code, rec.Body.String())
	}
	// Restore is rejected while Bob's lock is active.
	rec = env.postForm(aliceSess, aliceCookie, "/docs/lock/restore/1", url.Values{"expected_revision": {"1"}})
	if rec.Code != http.StatusLocked {
		t.Fatalf("restore while Bob locks = %d, want 423", rec.Code)
	}
}
