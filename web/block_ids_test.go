package web

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/worotyns/mobiki/internal/model"
)

func TestAPIDraftPublishBlockIDsAndEditorConfig(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	sess, cookie := env.sessionFor("author-aaaaaa")

	rec := env.postForm(sess, cookie, "/create", map[string][]string{"path": {"clean/page"}, "title": {"Clean Page"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /create = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.get("/clean/page/edit", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET edit = %d", rec.Code)
	}
	cfg := extractEditorConfig(t, rec.Body.Bytes())
	pageID := cfg["pageId"].(string)
	token := cfg["token"].(string)
	blocks, ok := cfg["blockIds"].([]any)
	if !ok || len(blocks) != 0 {
		t.Fatalf("new page editor blockIds = %v, want []", cfg["blockIds"])
	}

	cleanContent := "# Clean Heading\n\nParagraph one.\n\nParagraph two.\n"
	blockIDs := []string{"block-h1", "block-p1", "block-p2"}
	rec = env.postJSON(sess, cookie, "/api/draft", map[string]any{
		"page_id":            pageID,
		"token":              token,
		"base_draft_version": 1,
		"title":              "Clean Page",
		"tags":               []string{"clean"},
		"content":            cleanContent,
		"block_ids":          blockIDs,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/draft = %d body=%s", rec.Code, rec.Body.String())
	}
	draftVersion := int(decodeJSONBody(t, rec)["draft_version"].(float64))

	// The draft sidecar stores ordered block_ids alongside clean content.
	draftBytes, err := os.ReadFile(filepath.Join(env.dir, "drafts", pageID+".json"))
	if err != nil {
		t.Fatalf("read draft: %v", err)
	}
	var draft model.Draft
	if err := json.Unmarshal(draftBytes, &draft); err != nil {
		t.Fatalf("decode draft: %v", err)
	}
	if draft.Content != cleanContent || !reflect.DeepEqual(draft.BlockIDs, blockIDs) {
		t.Fatalf("draft sidecar = %+v", draft)
	}

	// Invalid block_ids length/duplicates/format are rejected with 422.
	for _, bad := range [][]string{
		{"block-h1", "block-p1"},
		{"block-h1", "block-h1", "block-p2"},
		{"block-h1", "bad id", "block-p2"},
	} {
		rec = env.postJSON(sess, cookie, "/api/draft", map[string]any{
			"page_id": pageID, "token": token, "base_draft_version": draftVersion,
			"title": "Clean Page", "tags": []string{"clean"},
			"content": cleanContent, "block_ids": bad,
		})
		if rec.Code != http.StatusUnprocessableEntity || decodeJSONBody(t, rec)["code"] != "invalid_document" {
			t.Fatalf("bad block_ids %v = %d body=%s", bad, rec.Code, rec.Body.String())
		}
	}

	// Publishing with different block_ids than saved draft is a mismatch.
	rec = env.postJSON(sess, cookie, "/api/publish", map[string]any{
		"page_id": pageID, "token": token, "expected_revision": 0, "draft_version": draftVersion,
		"title": "Clean Page", "tags": []string{"clean"}, "content": cleanContent,
		"block_ids": []string{"block-h1", "block-p1", "block-other"},
	})
	if rec.Code != http.StatusConflict || decodeJSONBody(t, rec)["code"] != "draft_mismatch" {
		t.Fatalf("mismatched publish block_ids = %d body=%s", rec.Code, rec.Body.String())
	}
	// Failed publish keeps lock and draft IDs intact.
	if _, ok := env.wiki.LockStatus(pageID); !ok {
		t.Fatal("lock lost after failed publish")
	}

	rec = env.postJSON(sess, cookie, "/api/publish", map[string]any{
		"page_id": pageID, "token": token, "expected_revision": 0, "draft_version": draftVersion,
		"title": "Clean Page", "tags": []string{"clean"}, "content": cleanContent,
		"block_ids": blockIDs,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/publish = %d body=%s", rec.Code, rec.Body.String())
	}

	revDir := filepath.Join(env.dir, "pages", "clean", "page", "revisions", "000001")
	md, err := os.ReadFile(filepath.Join(revDir, "page.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(md) != cleanContent {
		t.Fatalf("published page.md = %q, want %q", md, cleanContent)
	}
	if strings.Contains(string(md), "<!--") {
		t.Fatalf("published page.md contains marker: %q", md)
	}
	var meta model.PageMeta
	metaBytes, err := os.ReadFile(filepath.Join(revDir, "page.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		t.Fatal(err)
	}
	if len(meta.Blocks) != 3 {
		t.Fatalf("page.json blocks = %+v", meta.Blocks)
	}
	for i, want := range []struct{ id, typ string }{
		{"block-h1", model.BlockHeading},
		{"block-p1", model.BlockParagraph},
		{"block-p2", model.BlockParagraph},
	} {
		if meta.Blocks[i].ID != want.id || meta.Blocks[i].Type != want.typ || meta.Blocks[i].CreatedBy != "author-aaaaaa" {
			t.Fatalf("block meta %d = %+v", i, meta.Blocks[i])
		}
	}

	// Rendered HTML preserves data-block-id attributes.
	rec = env.get("/clean/page")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET page = %d", rec.Code)
	}
	for _, id := range blockIDs {
		if !strings.Contains(rec.Body.String(), `data-block-id="`+id+`"`) {
			t.Errorf("rendered page missing data-block-id %q", id)
		}
	}

	// Reopening editor exposes ordered blockIds from page.json.
	rec = env.get("/clean/page/edit", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET edit existing = %d", rec.Code)
	}
	cfg = extractEditorConfig(t, rec.Body.Bytes())
	gotIDs, _ := cfg["blockIds"].([]any)
	if len(gotIDs) != len(blockIDs) {
		t.Fatalf("editor blockIds = %v, want %v", cfg["blockIds"], blockIDs)
	}
	for i, id := range blockIDs {
		if gotIDs[i] != id {
			t.Fatalf("editor blockIds[%d] = %v, want %s", i, gotIDs[i], id)
		}
	}
}

func TestLegacyMarkerPayloadPublishesCleanMarkdownAndPreservesAuthorship(t *testing.T) {
	env := newTestEnv(t)
	env.addAuthor("author-aaaaaa", "Alice Smith")
	env.addAuthor("author-bbbbbb", "Bob Jones")

	// Legacy-like publish with markers and no block_ids still works.
	env.publishPage("legacy/page", "author-aaaaaa", "Legacy", nil,
		"<!-- block:block-a -->\nFirst block\n\n<!-- block:block-b -->\nSecond block\n")

	revDir := filepath.Join(env.dir, "pages", "legacy", "page", "revisions", "000001")
	md, err := os.ReadFile(filepath.Join(revDir, "page.md"))
	if err != nil {
		t.Fatal(err)
	}
	wantClean := "First block\n\nSecond block\n"
	if string(md) != wantClean || strings.Contains(string(md), "<!--") {
		t.Fatalf("legacy publish page.md = %q, want %q", md, wantClean)
	}

	bobSess, bobCookie := env.sessionFor("author-bbbbbb")
	rec := env.get("/legacy/page/edit", bobCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET edit = %d body=%s", rec.Code, rec.Body.String())
	}
	cfg := extractEditorConfig(t, rec.Body.Bytes())
	ids, _ := cfg["blockIds"].([]any)
	if len(ids) != 2 || ids[0] != "block-a" || ids[1] != "block-b" {
		t.Fatalf("legacy editor blockIds = %v", cfg["blockIds"])
	}
	if cfg["content"] != wantClean {
		t.Fatalf("legacy editor content = %q, want %q", cfg["content"], wantClean)
	}
	pageID := cfg["pageId"].(string)
	token := cfg["token"].(string)
	draftVersion := int(cfg["draftVersion"].(float64))

	updated := "First block\n\nSecond changed\n\nThird new\n"
	newIDs := []string{"block-a", "block-b", "block-c"}
	rec = env.postJSON(bobSess, bobCookie, "/api/draft", map[string]any{
		"page_id": pageID, "token": token, "base_draft_version": draftVersion,
		"title": "Legacy", "tags": []string{}, "content": updated, "block_ids": newIDs,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("draft = %d body=%s", rec.Code, rec.Body.String())
	}
	draftVersion = int(decodeJSONBody(t, rec)["draft_version"].(float64))
	rec = env.postJSON(bobSess, bobCookie, "/api/publish", map[string]any{
		"page_id": pageID, "token": token, "expected_revision": 1, "draft_version": draftVersion,
		"title": "Legacy", "tags": []string{}, "content": updated, "block_ids": newIDs,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("publish = %d body=%s", rec.Code, rec.Body.String())
	}
	rev2Dir := filepath.Join(env.dir, "pages", "legacy", "page", "revisions", "000002")
	md2, err := os.ReadFile(filepath.Join(rev2Dir, "page.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(md2) != updated || strings.Contains(string(md2), "<!--") {
		t.Fatalf("revision 2 page.md = %q", md2)
	}
	var meta2 model.PageMeta
	metaBytes, err := os.ReadFile(filepath.Join(rev2Dir, "page.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(metaBytes, &meta2); err != nil {
		t.Fatal(err)
	}
	if len(meta2.Blocks) != 3 {
		t.Fatalf("revision 2 blocks = %+v", meta2.Blocks)
	}
	if meta2.Blocks[0].CreatedBy != "author-aaaaaa" || meta2.Blocks[0].UpdatedBy != "author-aaaaaa" {
		t.Fatalf("unchanged block-a lost authorship: %+v", meta2.Blocks[0])
	}
	if meta2.Blocks[1].CreatedBy != "author-aaaaaa" || meta2.Blocks[1].UpdatedBy != "author-bbbbbb" {
		t.Fatalf("changed block-b authorship = %+v", meta2.Blocks[1])
	}
	if meta2.Blocks[2].CreatedBy != "author-bbbbbb" || meta2.Blocks[2].UpdatedBy != "author-bbbbbb" {
		t.Fatalf("new block-c authorship = %+v", meta2.Blocks[2])
	}

	// Revision 1 snapshot was not rewritten.
	rev1MD, err := os.ReadFile(filepath.Join(revDir, "page.md"))
	if err != nil || string(rev1MD) != wantClean {
		t.Fatalf("revision 1 changed: %q, %v", rev1MD, err)
	}

	// Restore old (still clean) revision keeps working.
	aliceSess, aliceCookie := env.sessionFor("author-aaaaaa")
	rec = env.postForm(aliceSess, aliceCookie, "/legacy/page/restore/1", map[string][]string{"expected_revision": {"2"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("restore = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = env.get("/legacy/page")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `data-block-id="block-b"`) || !strings.Contains(rec.Body.String(), "Second block") {
		t.Fatalf("restored page = %d body=%s", rec.Code, rec.Body.String())
	}
}
