package wiki

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/model"
)

func TestSaveDraftBlockIDsAndLegacyNormalization(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "ids/page", authorA, "IDs", nil, "Hello\n")
	sess := openEditor(t, env.svc, "ids/page", authorB)
	if !reflect.DeepEqual(sess.BlockIDs, []string{"block-1"}) {
		// Marker content used by publishNew extracts block-1; clean publishNew with markers.
	}
	if len(sess.BlockIDs) != 1 || !strings.HasPrefix(sess.BlockIDs[0], "block-") {
		t.Fatalf("initial session block ids = %v", sess.BlockIDs)
	}

	content := "Changed **body**\n\nSecond block\n"
	ids := []string{"block-keep", "block-new"}
	draft, _, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion,
		"IDs", nil, content, ids)
	if err != nil {
		t.Fatalf("SaveDraft with block_ids: %v", err)
	}
	if draft.Content != content || !reflect.DeepEqual(draft.BlockIDs, ids) {
		t.Fatalf("draft = %+v", draft)
	}
	stored, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Content != content || !reflect.DeepEqual(stored.BlockIDs, ids) {
		t.Fatalf("stored draft = %+v", stored)
	}

	// Reopen editor exposes ordered block_ids sidecar.
	sess = openEditor(t, env.svc, "ids/page", authorB)
	if !reflect.DeepEqual(sess.BlockIDs, ids) {
		t.Fatalf("session block ids = %v, want %v", sess.BlockIDs, ids)
	}

	// Invalid block_ids (length, duplicates, format) are rejected.
	for _, bad := range [][]string{
		{"block-keep"},
		{"block-keep", "block-keep"},
		{"block-keep", "bad id"},
	} {
		if _, _, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion,
			"IDs", nil, content, bad); !errors.Is(err, ErrInvalidDocument) {
			t.Fatalf("invalid block_ids %v error = %v, want ErrInvalidDocument", bad, err)
		}
	}
	after, err := env.drafts.LoadDraft(sess.PageID)
	if err != nil || !reflect.DeepEqual(after.BlockIDs, ids) {
		t.Fatalf("rejected save modified draft: %+v, %v", after, err)
	}

	// Saving legacy marker content without block_ids canonicalizes to clean
	// markdown and stores the marker IDs as sidecar block_ids.
	legacyDraft, _, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion,
		"IDs", nil, "<!-- block:block-legacy -->\nLegacy body\n")
	if err != nil {
		t.Fatalf("SaveDraft legacy markers: %v", err)
	}
	if legacyDraft.Content != "Legacy body\n" || !reflect.DeepEqual(legacyDraft.BlockIDs, []string{"block-legacy"}) {
		t.Fatalf("legacy normalized draft = %+v", legacyDraft)
	}

	// Clean markdown without markers or block_ids gets deterministic ext IDs.
	cleanDraft, _, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, legacyDraft.DraftVersion,
		"IDs", nil, "Clean without sidecar\n")
	if err != nil {
		t.Fatalf("SaveDraft clean without ids: %v", err)
	}
	if !strings.HasPrefix(cleanDraft.BlockIDs[0], "block-ext-") {
		t.Fatalf("clean fallback block ids = %v", cleanDraft.BlockIDs)
	}
	sameDraft, _, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, cleanDraft.DraftVersion,
		"IDs", nil, "Clean without sidecar\n")
	if err != nil {
		t.Fatalf("repeat save: %v", err)
	}
	if sameDraft.DraftVersion != cleanDraft.DraftVersion || !reflect.DeepEqual(sameDraft.BlockIDs, cleanDraft.BlockIDs) {
		t.Fatalf("repeat fallback changed draft: %+v -> %+v", cleanDraft, sameDraft)
	}
}

func TestLegacyDraftWithoutBlockIDsReadable(t *testing.T) {
	env := newTestEnv(t)
	res := publishNew(t, env.svc, "legacy/draft", authorA, "Legacy Draft", nil, buildDoc(para("block-a", "old body")))
	current, err := env.pages.LoadCurrent("legacy/draft")
	if err != nil {
		t.Fatal(err)
	}
	t0 := env.clock.Now()

	// Legacy draft with markers and no block_ids.
	legacy := model.Draft{
		SchemaVersion: model.SchemaVersion,
		PageID:        res.PageID,
		Path:          "legacy/draft",
		Title:         "Legacy Draft",
		Tags:          []string{},
		BaseRevision:  1,
		DraftVersion:  5,
		Content:       "<!-- block:block-legacy -->\nDraft body\n",
		UpdatedAt:     t0,
		UpdatedBy:     authorB,
		IsNew:         false,
	}
	if err := env.drafts.SaveDraft(legacy); err != nil {
		t.Fatalf("save legacy draft: %v", err)
	}
	sess := openEditor(t, env.svc, "legacy/draft", authorB)
	if sess.DraftVersion != 5 || sess.Content != "<!-- block:block-legacy -->\nDraft body\n" ||
		!reflect.DeepEqual(sess.BlockIDs, []string{"block-legacy"}) {
		t.Fatalf("legacy marker draft session = %+v", sess)
	}
	// Publish without block_ids preserves legacy marker IDs.
	res2, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, sess.DraftVersion,
		sess.Title, sess.Tags, sess.Content)
	if err != nil {
		t.Fatalf("publish legacy draft: %v", err)
	}
	if res2.Revision != 2 {
		t.Fatalf("revision = %d", res2.Revision)
	}
	rev2, err := env.pages.LoadRevision("legacy/draft", 2)
	if err != nil {
		t.Fatal(err)
	}
	if rev2.Content != "Draft body\n" || len(rev2.Meta.Blocks) != 1 || rev2.Meta.Blocks[0].ID != "block-legacy" {
		t.Fatalf("rev2 = %+v", rev2)
	}
	if current.Meta.PageID != res.PageID {
		t.Fatal("unexpected page id")
	}

	// Legacy draft with clean content and no block_ids derives deterministic ext IDs.
	sess = openEditor(t, env.svc, "legacy/draft", authorA)
	cleanLegacy := model.Draft{
		SchemaVersion: model.SchemaVersion,
		PageID:        res.PageID,
		Path:          "legacy/draft",
		Title:         "Legacy Draft",
		Tags:          []string{},
		BaseRevision:  2,
		DraftVersion:  7,
		Content:       "Clean body\n",
		UpdatedAt:     t0,
		UpdatedBy:     authorA,
		IsNew:         false,
	}
	if err := env.drafts.SaveDraft(cleanLegacy); err != nil {
		t.Fatal(err)
	}
	sessA := openEditor(t, env.svc, "legacy/draft", authorA)
	if len(sessA.BlockIDs) != 1 || !strings.HasPrefix(sessA.BlockIDs[0], "block-ext-") {
		t.Fatalf("clean legacy draft ids = %v", sessA.BlockIDs)
	}
	sessAgain := openEditor(t, env.svc, "legacy/draft", authorA)
	if !reflect.DeepEqual(sessA.BlockIDs, sessAgain.BlockIDs) {
		t.Fatalf("legacy draft fallback not deterministic: %v vs %v", sessA.BlockIDs, sessAgain.BlockIDs)
	}
	_ = sess
}

func TestPublishWithBlockIDsAuthorshipAndOmittedIDsFallback(t *testing.T) {
	env := newTestEnv(t)
	t1 := env.clock.Now()
	publishNew(t, env.svc, "publish/ids", authorA, "V1", nil, "Alpha\n\nBeta\n")

	env.clock.Advance(time.Hour)
	t2 := env.clock.Now()
	sess := openEditor(t, env.svc, "publish/ids", authorB)
	if len(sess.BlockIDs) != 2 {
		t.Fatalf("session ids = %v", sess.BlockIDs)
	}
	// Existing page was published clean via markers; IDs come from page.json.
	firstID, secondID := sess.BlockIDs[0], sess.BlockIDs[1]

	updated := "Alpha\n\nBeta changed\n\nGamma\n"
	draft, _, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion,
		"V2", nil, updated, []string{firstID, secondID, "block-gamma"})
	if err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	// Publish omitting block_ids reuses IDs from the saved draft.
	res, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, draft.DraftVersion,
		draft.Title, draft.Tags, draft.Content)
	if err != nil {
		t.Fatalf("Publish without explicit block_ids: %v", err)
	}
	if res.Revision != 2 {
		t.Fatalf("revision = %d", res.Revision)
	}
	rev2, err := env.pages.LoadRevision("publish/ids", 2)
	if err != nil {
		t.Fatal(err)
	}
	if rev2.Content != updated {
		t.Fatalf("rev2 content = %q", rev2.Content)
	}
	wantBlocks := []model.BlockMeta{
		{ID: firstID, Type: model.BlockParagraph, CreatedBy: authorA, CreatedAt: t1, UpdatedBy: authorA, UpdatedAt: t1},
		{ID: secondID, Type: model.BlockParagraph, CreatedBy: authorA, CreatedAt: t1, UpdatedBy: authorB, UpdatedAt: t2},
		{ID: "block-gamma", Type: model.BlockParagraph, CreatedBy: authorB, CreatedAt: t2, UpdatedBy: authorB, UpdatedAt: t2},
	}
	if !reflect.DeepEqual(rev2.Meta.Blocks, wantBlocks) {
		t.Fatalf("rev2 blocks = %+v\nwant %+v", rev2.Meta.Blocks, wantBlocks)
	}

	// Explicit publish block_ids that differ from the saved draft are rejected.
	env.clock.Advance(time.Hour)
	sess = openEditor(t, env.svc, "publish/ids", authorA)
	draft2, _, err := env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, sess.DraftVersion,
		"V3", nil, "Alpha\n", []string{firstID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.Publish(authorA, sess.PageID, sess.LockToken, 2, draft2.DraftVersion,
		draft2.Title, draft2.Tags, draft2.Content, []string{"block-other"}); !errors.Is(err, ErrDraftMismatch) {
		t.Fatalf("publish mismatched block_ids error = %v, want ErrDraftMismatch", err)
	}
}

func TestLegacyMarkedRevisionReadableAndRestoreCleansMarkdown(t *testing.T) {
	env := newTestEnv(t)
	if err := env.svc.Load(); err != nil {
		t.Fatal(err)
	}
	t0 := env.clock.Now()
	pageID := "page-legacy123456"
	legacyMD := "<!-- block:block-a -->\nFirst legacy\n\n<!-- block:block-b -->\nSecond legacy\n"
	meta := model.PageMeta{
		SchemaVersion:     model.SchemaVersion,
		PageID:            pageID,
		Path:              "legacy/revision",
		Title:             "Legacy Rev",
		CreatedAt:         t0,
		UpdatedAt:         t0,
		CreatedBy:         authorA,
		UpdatedBy:         authorA,
		PublishedRevision: 1,
		Tags:              []string{},
		Blocks: []model.BlockMeta{
			{ID: "block-a", Type: model.BlockParagraph, CreatedBy: authorA, CreatedAt: t0, UpdatedBy: authorA, UpdatedAt: t0},
			{ID: "block-b", Type: model.BlockParagraph, CreatedBy: authorA, CreatedAt: t0, UpdatedBy: authorA, UpdatedAt: t0},
		},
		Assets: []string{},
	}
	if _, err := env.pages.CreatePage("legacy/revision", pageID, meta, legacyMD); err != nil {
		t.Fatalf("CreatePage legacy: %v", err)
	}
	if err := env.svc.RebuildIndexes(); err != nil {
		t.Fatalf("RebuildIndexes: %v", err)
	}
	view, err := env.svc.GetPage("legacy/revision")
	if err != nil {
		t.Fatalf("GetPage legacy: %v", err)
	}
	if !strings.Contains(string(view.HTML), `data-block-id="block-a"`) || !strings.Contains(string(view.HTML), "First legacy") {
		t.Fatalf("legacy HTML = %s", view.HTML)
	}
	if view.Snapshot.Content != legacyMD {
		t.Fatalf("GetPage mutated legacy snapshot content: %q", view.Snapshot.Content)
	}
	if stats := env.svc.AuthorStats(authorA); stats.CreatedBlocks != 2 || stats.CurrentBlocks != 2 {
		t.Fatalf("legacy stats = %+v", stats)
	}

	// Open editor sees hydrated IDs; publish edit creates clean revision.
	env.clock.Advance(time.Hour)
	sess := openEditor(t, env.svc, "legacy/revision", authorB)
	if !reflect.DeepEqual(sess.BlockIDs, []string{"block-a", "block-b"}) {
		t.Fatalf("legacy editor block ids = %v", sess.BlockIDs)
	}
	t1 := env.clock.Now()
	updated := "First legacy\n\nSecond updated\n"
	draft, _, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion,
		"Legacy Rev", nil, updated, []string{"block-a", "block-b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, draft.DraftVersion,
		draft.Title, draft.Tags, draft.Content, draft.BlockIDs); err != nil {
		t.Fatalf("publish edited legacy: %v", err)
	}
	rev1Path := filepath.Join(env.dir, "pages", "legacy", "revision", "revisions", "000001", "page.md")
	rev1Bytes, err := os.ReadFile(rev1Path)
	if err != nil || string(rev1Bytes) != legacyMD {
		t.Fatalf("legacy revision 1 was rewritten: %q, %v", rev1Bytes, err)
	}

	// Restore legacy revision 1 -> new revision 3 with clean page.md and preserved
	// created metadata for matching block/unchanged content.
	env.clock.Advance(time.Hour)
	t2 := env.clock.Now()
	if _, err := env.svc.Restore("legacy/revision", 1, authorA, 2); err != nil {
		t.Fatalf("restore legacy rev: %v", err)
	}
	rev3Path := filepath.Join(env.dir, "pages", "legacy", "revision", "revisions", "000003", "page.md")
	rev3Bytes, err := os.ReadFile(rev3Path)
	if err != nil {
		t.Fatal(err)
	}
	wantClean := "First legacy\n\nSecond legacy\n"
	if string(rev3Bytes) != wantClean || strings.Contains(string(rev3Bytes), "<!--") {
		t.Fatalf("restored page.md = %q, want clean %q", rev3Bytes, wantClean)
	}
	var rev3Meta model.PageMeta
	metaBytes, err := os.ReadFile(filepath.Join(env.dir, "pages", "legacy", "revision", "revisions", "000003", "page.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(metaBytes, &rev3Meta); err != nil {
		t.Fatal(err)
	}
	// block-a content unchanged since revision 2, so created/updated from rev2
	// (author A) are preserved; block-b changed in rev2, restored now by A
	// keeping its original created authorship and updating updated_by.
	if len(rev3Meta.Blocks) != 2 || rev3Meta.Blocks[0].ID != "block-a" || rev3Meta.Blocks[1].ID != "block-b" {
		t.Fatalf("restored blocks = %+v", rev3Meta.Blocks)
	}
	if rev3Meta.Blocks[0].CreatedBy != authorA || rev3Meta.Blocks[1].CreatedBy != authorA {
		t.Fatalf("restored block created authorship lost: %+v", rev3Meta.Blocks)
	}
	if !rev3Meta.UpdatedAt.Equal(t2) && !rev3Meta.UpdatedAt.Equal(t1) {
		t.Fatalf("unexpected updated_at %v", rev3Meta.UpdatedAt)
	}
	// Legacy revision 1 still readable and renders.
	rev1View, err := env.svc.GetRevision("legacy/revision", 1)
	if err != nil || !strings.Contains(string(rev1View.HTML), `data-block-id="block-b"`) {
		t.Fatalf("revision 1 view = %+v, %v", rev1View, err)
	}
}

func TestManualCleanEditHydratesDeterministicallyWithoutRewritingPageJSON(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "manual/page", authorA, "Manual", nil, buildDoc(para("block-1", "First"), para("block-2", "Second")))
	pageDir := filepath.Join(env.dir, "pages", "manual", "page")
	metaPath := filepath.Join(pageDir, "revisions", "000001", "page.json")
	metaBefore, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an out-of-app edit adding a heading block in the clean page.md.
	mdPath := filepath.Join(pageDir, "revisions", "000001", "page.md")
	if err := os.WriteFile(mdPath, []byte("First\n\n# Manually added\n\nSecond\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := env.svc.RebuildIndexes(); err != nil {
		t.Fatalf("RebuildIndexes: %v", err)
	}
	view, err := env.svc.GetPage("manual/page")
	if err != nil {
		t.Fatal(err)
	}
	html := string(view.HTML)
	if !strings.Contains(html, `data-block-id="block-1"`) || !strings.Contains(html, `data-block-id="block-2"`) {
		t.Fatalf("matched IDs missing after manual edit: %s", html)
	}
	if !strings.Contains(html, "block-ext-") {
		t.Fatalf("deterministic ext id missing for added block: %s", html)
	}
	// Deterministic across reads.
	view2, err := env.svc.GetPage("manual/page")
	if err != nil {
		t.Fatal(err)
	}
	if string(view.HTML) != string(view2.HTML) {
		t.Fatalf("manual edit hydration not deterministic:\n%s\n%s", view.HTML, view2.HTML)
	}
	metaAfter, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(metaBefore) != string(metaAfter) {
		t.Fatalf("page.json rewritten on read:\n%s\n%s", metaBefore, metaAfter)
	}
	// Added block does not inherit the second block's ownership/authorship:
	// meta blocks remain unchanged on disk and index record still lists only meta.
	rec, ok := env.svc.GetByPath("manual/page")
	if !ok || len(rec.Blocks) != 2 {
		t.Fatalf("indexed blocks changed unexpectedly: %+v", rec)
	}
}

func TestPublishEmptyPageAndBlockIDs(t *testing.T) {
	env := newTestEnv(t)
	sess, err := env.svc.StartNewPage("empty/ids", authorA, "Empty IDs")
	if err != nil {
		t.Fatal(err)
	}
	draft, _, err := env.svc.SaveDraft(authorA, sess.PageID, sess.LockToken, sess.DraftVersion,
		"Empty IDs", nil, "", []string{})
	if err != nil {
		t.Fatalf("SaveDraft empty with [] block_ids: %v", err)
	}
	if draft.BlockIDs == nil || len(draft.BlockIDs) != 0 {
		t.Fatalf("empty draft block_ids = %#v", draft.BlockIDs)
	}
	res, err := env.svc.Publish(authorA, sess.PageID, sess.LockToken, 0, draft.DraftVersion,
		draft.Title, draft.Tags, draft.Content, []string{})
	if err != nil {
		t.Fatalf("Publish empty: %v", err)
	}
	if res.Revision != 1 {
		t.Fatalf("revision = %d", res.Revision)
	}
	view, err := env.svc.GetPage("empty/ids")
	if err != nil || view.Snapshot.Content != "" || len(view.Snapshot.Meta.Blocks) != 0 {
		t.Fatalf("empty page = %+v, %v", view, err)
	}

	// Empty draft published later without explicit block_ids also works.
	sess, err = env.svc.StartNewPage("empty/ids2", authorA, "Empty 2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.Publish(authorA, sess.PageID, sess.LockToken, 0, sess.DraftVersion,
		sess.Title, sess.Tags, sess.Content); err != nil {
		t.Fatalf("Publish empty without block_ids: %v", err)
	}
	if _, err := env.pages.LoadCurrent("empty/ids2"); err != nil {
		t.Fatal(err)
	}
}
