package wiki

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/model"
	"github.com/worotyns/mobiki/internal/storage"
)

func TestLoadBuildsIndexesAndCache(t *testing.T) {
	env := newTestEnv(t)
	now := env.clock.Now()

	publishNew(t, env.svc, "docs/home", authorA, "Home Page", []string{"start", "guide"},
		buildDoc(para("block-a1", "Welcome to the wiki. See [[docs/guide]] and [[missing/page]].")))
	env.clock.Advance(time.Minute)
	publishNew(t, env.svc, "docs/guide", authorB, "Guide Page", []string{"howto"},
		buildDoc(para("block-b1", "Guide linking back to [[docs/home]].")))

	if err := env.svc.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}

	// Cache files are written for all four exports.
	for _, name := range []string{"pages.json", "search.json", "backlinks.json", "authors.json"} {
		data := readCacheFile(t, env.dir, name)
		if len(data) == 0 {
			t.Fatalf("cache %s is empty", name)
		}
	}
	if !strings.Contains(string(readCacheFile(t, env.dir, "pages.json")), `"page_count": 2`) {
		t.Fatalf("pages.json missing page_count")
	}

	view, err := env.svc.GetPage("docs/home")
	if err != nil {
		t.Fatalf("GetPage: %v", err)
	}
	if view.Snapshot == nil || view.Record == nil || view.Snapshot.Revision != 1 || view.Snapshot.Meta.Title != "Home Page" {
		t.Fatalf("unexpected page view: %+v", view)
	}
	if !strings.Contains(string(view.HTML), "Welcome to the wiki") {
		t.Fatalf("rendered html missing content: %s", view.HTML)
	}
	if len(view.Backlinks) != 1 || view.Backlinks[0].Path != "docs/guide" {
		t.Fatalf("backlinks = %+v", view.Backlinks)
	}

	if hits := env.svc.Search("howto", 10); len(hits) != 1 || hits[0].Path != "docs/guide" {
		t.Fatalf("search tag howto = %+v", hits)
	}
	if hits := env.svc.Search("guide", 10); len(hits) < 1 || hits[0].Path != "docs/guide" {
		t.Fatalf("search guide = %+v", hits)
	}
	if hits := env.svc.Search("start howto", 10); len(hits) != 0 {
		t.Fatalf("AND search should be empty, got %+v", hits)
	}
	if bl := env.svc.Backlinks("docs/home"); len(bl) != 1 || bl[0].Path != "docs/guide" {
		t.Fatalf("Backlinks = %+v", bl)
	}
	if bl := env.svc.Backlinks("missing/page"); len(bl) != 1 || bl[0].Path != "docs/home" {
		t.Fatalf("Backlinks missing target = %+v", bl)
	}

	recent := env.svc.Recent(1)
	if len(recent) != 1 || recent[0].Path != "docs/guide" {
		t.Fatalf("Recent = %+v", recent)
	}
	all := env.svc.AllPages()
	if len(all) != 2 || all[0].Path != "docs/guide" || all[1].Path != "docs/home" {
		t.Fatalf("AllPages = %+v", all)
	}
	rec, ok := env.svc.GetByPath("docs/home")
	if !ok || rec.PageID != view.Record.PageID {
		t.Fatalf("GetByPath = %+v, %v", rec, ok)
	}
	if _, ok := env.svc.GetByPath("nope"); ok {
		t.Fatal("GetByPath on unknown path should be false")
	}
	exists, err := env.svc.PageExists("docs/home")
	if err != nil || !exists {
		t.Fatalf("PageExists existing = %v, %v", exists, err)
	}
	exists, err = env.svc.PageExists("nope")
	if err != nil || exists {
		t.Fatalf("PageExists missing = %v, %v", exists, err)
	}

	stats := env.svc.AuthorStats(authorA)
	if stats.CreatedBlocks != 1 || stats.PublishedChanges != 1 || stats.CurrentBlocks != 1 {
		t.Fatalf("stats A = %+v", stats)
	}
	statsB := env.svc.AuthorStats(authorB)
	if statsB.CreatedBlocks != 1 || statsB.CurrentBlocks != 1 {
		t.Fatalf("stats B = %+v", statsB)
	}

	if rp := env.svc.RandomPage(); rp == nil || (rp.Path != "docs/home" && rp.Path != "docs/guide") {
		t.Fatalf("RandomPage = %+v", rp)
	}

	// History is newest first and revisions render.
	revView, err := env.svc.GetRevision("docs/home", 1)
	if err != nil {
		t.Fatalf("GetRevision: %v", err)
	}
	if revView.CurrentRevision != 1 || !strings.Contains(string(revView.HTML), "Welcome") {
		t.Fatalf("revision view = %+v", revView)
	}
	if _, err := env.svc.GetRevision("docs/home", 2); !errors.Is(err, ErrRevisionNotFound) {
		t.Fatalf("missing revision error = %v", err)
	}
	if _, err := env.svc.GetRevision("docs/missing", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing page revision error = %v", err)
	}
	hist, err := env.svc.History("docs/home")
	if err != nil || len(hist) != 1 || hist[0].Revision != 1 {
		t.Fatalf("History = %+v, %v", hist, err)
	}

	if err := env.svc.Load(); err != nil {
		t.Fatalf("second Load: %v", err)
	}
	// Timestamps recorded during initial publishes remained deterministic.
	if view.Snapshot.Meta.CreatedAt != now {
		t.Fatalf("CreatedAt = %v, want %v", view.Snapshot.Meta.CreatedAt, now)
	}
}

func TestLoadRebuildsAfterIndexesRemovedAndIgnoresCache(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "alpha", authorA, "Alpha", []string{"one"}, buildDoc(para("block-a", "Alpha text [[beta]]")))
	env.clock.Advance(time.Minute)
	publishNew(t, env.svc, "beta", authorB, "Beta", []string{"two"}, buildDoc(para("block-b", "Beta text")))

	if err := env.svc.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	beforeExport, err := env.svc.currentIndex().Export()
	if err != nil {
		t.Fatalf("Export before: %v", err)
	}

	// Corrupt the cache and then delete the whole indexes directory.
	if err := os.WriteFile(filepath.Join(env.dir, "indexes", "pages.json"), []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(env.dir, "indexes")); err != nil {
		t.Fatal(err)
	}

	svc := env.reopen()
	if err := svc.Load(); err != nil {
		t.Fatalf("Load after reopen: %v", err)
	}
	if len(svc.AllPages()) != 2 || len(svc.Search("alpha", 10)) != 1 || len(svc.Backlinks("beta")) != 1 {
		t.Fatalf("rebuilt index incomplete: pages=%v search=%v backlinks=%v",
			svc.AllPages(), svc.Search("alpha", 10), svc.Backlinks("beta"))
	}
	afterExport, err := svc.currentIndex().Export()
	if err != nil {
		t.Fatalf("Export after: %v", err)
	}
	for name, want := range beforeExport {
		if string(afterExport[name]) != string(want) {
			t.Fatalf("cache %s differs after rebuild:\nwant: %s\ngot: %s", name, want, afterExport[name])
		}
	}
	for _, name := range []string{"pages.json", "search.json", "backlinks.json", "authors.json"} {
		if _, err := os.Stat(filepath.Join(env.dir, "indexes", name)); err != nil {
			t.Fatalf("cache file %s not recreated: %v", name, err)
		}
	}
}

func TestRebuildIndexesAfterExternalChanges(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "existing", authorA, "Existing", nil, buildDoc(para("block-e1", "Old body")))

	// Add a page directly through storage, bypassing the service indexes.
	t0 := env.clock.Now().Add(time.Hour)
	extMeta := model.PageMeta{
		SchemaVersion:     model.SchemaVersion,
		PageID:            "page-ext1234567890",
		Path:              "external",
		Title:             "External Page",
		CreatedAt:         t0,
		UpdatedAt:         t0,
		CreatedBy:         authorB,
		UpdatedBy:         authorB,
		PublishedRevision: 1,
		Tags:              []string{"external"},
		Blocks: []model.BlockMeta{{
			ID: "block-x1", Type: model.BlockParagraph,
			CreatedBy: authorB, CreatedAt: t0, UpdatedBy: authorB, UpdatedAt: t0,
		}},
		Assets: []string{},
	}
	if _, err := env.pages.CreatePage("external", extMeta.PageID, extMeta, buildDoc(para("block-x1", "Externally added [[existing]]"))); err != nil {
		t.Fatalf("external CreatePage: %v", err)
	}
	// Publish a new revision of the existing page directly through storage.
	cur, err := env.pages.LoadCurrent("existing")
	if err != nil {
		t.Fatal(err)
	}
	rev2Meta := cur.Meta
	rev2Meta.PublishedRevision = 2
	rev2Meta.Title = "Existing Updated"
	rev2Meta.UpdatedAt = t0
	rev2Meta.UpdatedBy = authorB
	rev2Meta.Blocks = []model.BlockMeta{{
		ID: "block-e1", Type: model.BlockParagraph,
		CreatedBy: authorA, CreatedAt: cur.Meta.CreatedAt, UpdatedBy: authorB, UpdatedAt: t0,
	}}
	if _, err := env.pages.PublishRevision("existing", cur.Meta.PageID, 1, rev2Meta, buildDoc(para("block-e1", "New external body"))); err != nil {
		t.Fatalf("external PublishRevision: %v", err)
	}

	// Before rebuild the index still reflects the previous state.
	if rec, _ := env.svc.GetByPath("external"); rec != nil {
		t.Fatal("external page unexpectedly visible before rebuild")
	}
	if len(env.svc.Search("new external body", 10)) != 0 {
		t.Fatal("external revision unexpectedly visible before rebuild")
	}

	if err := env.svc.RebuildIndexes(); err != nil {
		t.Fatalf("RebuildIndexes: %v", err)
	}
	if rec, ok := env.svc.GetByPath("external"); !ok || rec.Title != "External Page" {
		t.Fatalf("external page not indexed: %+v, %v", rec, ok)
	}
	if bl := env.svc.Backlinks("existing"); len(bl) != 1 || bl[0].Path != "external" {
		t.Fatalf("backlinks after external add = %+v", bl)
	}
	view, err := env.svc.GetPage("existing")
	if err != nil {
		t.Fatalf("GetPage existing after external edit: %v", err)
	}
	if view.Record.Revision != 2 || view.Record.Title != "Existing Updated" || !strings.Contains(string(view.HTML), "New external body") {
		t.Fatalf("existing page not refreshed: %+v html=%s", view.Record, view.HTML)
	}
	if hits := env.svc.Search("new external body", 10); len(hits) != 1 || hits[0].Path != "existing" {
		t.Fatalf("search after external edit = %+v", hits)
	}
	if len(env.svc.Search("old body", 10)) != 0 {
		t.Fatalf("old body still indexed: %+v", env.svc.Search("old body", 10))
	}

	// Removing a page directory externally and rebuilding drops it from indexes.
	if err := os.RemoveAll(filepath.Join(env.dir, "pages", "external")); err != nil {
		t.Fatal(err)
	}
	if err := env.svc.RebuildIndexes(); err != nil {
		t.Fatalf("RebuildIndexes after remove: %v", err)
	}
	if _, ok := env.svc.GetByPath("external"); ok {
		t.Fatal("removed external page still indexed")
	}
	if _, err := env.svc.GetPage("external"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetPage removed = %v", err)
	}
}

func TestLoadCorruptPageReportedNotHidden(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "good/page", authorA, "Good", nil, buildDoc(para("block-g1", "Good content")))
	publishNew(t, env.svc, "bad/page", authorA, "Bad", nil, buildDoc(para("block-b1", "Bad content [[good/page]]")))

	// Corrupt the Markdown of the active revision so parsing fails.
	mdPath := filepath.Join(env.dir, "pages", "bad", "page", "revisions", "000001", "page.md")
	if err := os.WriteFile(mdPath, []byte("```go\nunterminated fence\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := env.reopen()
	if err := svc.Load(); err != nil {
		t.Fatalf("Load with corrupt page should not fail: %v", err)
	}
	broken := svc.BrokenPages()
	if _, ok := broken["bad/page"]; !ok {
		t.Fatalf("bad/page not reported broken: %+v", broken)
	}
	if _, ok := broken["good/page"]; ok {
		t.Fatalf("good/page unexpectedly broken: %+v", broken)
	}

	// Corrupt page returns ErrCorrupt, not ErrNotFound, and is not shown as nonexistent.
	if _, err := svc.GetPage("bad/page"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("GetPage corrupt error = %v", err)
	}
	if _, err := svc.GetPage("bad/page"); errors.Is(err, ErrNotFound) {
		t.Fatalf("corrupt page must not be ErrNotFound: %v", err)
	}
	if exists, err := svc.PageExists("bad/page"); !exists || !errors.Is(err, ErrCorrupt) {
		t.Fatalf("PageExists corrupt = %v, %v", exists, err)
	}
	if _, ok := svc.GetByPath("bad/page"); ok {
		t.Fatal("corrupt page should not be returned by GetByPath")
	}
	if _, err := svc.GetRevision("bad/page", 1); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("GetRevision corrupt error = %v", err)
	}
	if _, err := svc.History("bad/page"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("History corrupt error = %v", err)
	}
	if hits := svc.Search("Bad", 10); len(hits) != 0 {
		t.Fatalf("corrupt page leaked into search: %+v", hits)
	}
	if rec, ok := svc.GetByPath("good/page"); !ok || rec.Title != "Good" {
		t.Fatalf("good page missing from index: %+v, %v", rec, ok)
	}
	if bl := svc.Backlinks("good/page"); len(bl) != 0 {
		t.Fatalf("corrupt page backlinks should not be indexed: %+v", bl)
	}

	// Corrupt metadata is also reported broken rather than 404.
	badMetaDir := filepath.Join(env.dir, "pages", "meta", "broken", "revisions", "000001")
	if err := os.MkdirAll(badMetaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badMetaDir, "page.json"), []byte("{bad json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badMetaDir, "page.md"), []byte(buildDoc(para("block-m1", "meta bad"))), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.dir, "pages", "meta", "broken", "current.json"),
		[]byte(`{"schema_version":1,"page_id":"page-meta1234567890","current_revision":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := svc.RebuildIndexes(); err != nil {
		t.Fatalf("RebuildIndexes with corrupt meta: %v", err)
	}
	if _, ok := svc.BrokenPages()["meta/broken"]; !ok {
		t.Fatalf("meta/broken not reported: %+v", svc.BrokenPages())
	}
	if _, err := svc.GetPage("meta/broken"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("GetPage meta/broken error = %v", err)
	}
}

func TestCacheWriteFailureDoesNotBlockLoad(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "page-one", authorA, "Page One", nil, buildDoc(para("block-1", "Cache test")))

	// Replace the indexes directory with a regular file so cache writes fail.
	indexesDir := filepath.Join(env.dir, "indexes")
	if err := os.RemoveAll(indexesDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexesDir, []byte("blocker"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := env.reopen()
	if err := svc.Load(); err != nil {
		t.Fatalf("Load should ignore cache write failure, got: %v", err)
	}
	if rec, ok := svc.GetByPath("page-one"); !ok || rec.Title != "Page One" {
		t.Fatalf("index not built despite cache failure: %+v, %v", rec, ok)
	}
	if err := svc.RebuildIndexes(); err != nil {
		t.Fatalf("RebuildIndexes should ignore cache write failure, got: %v", err)
	}
}

func TestGetPageInvalidPathAndHistoryOrder(t *testing.T) {
	env := newTestEnv(t)
	if _, err := env.svc.GetPage("../escape"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("GetPage invalid path error = %v", err)
	}
	if _, err := env.svc.GetPage("recent"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("GetPage reserved path error = %v", err)
	}
	if exists, err := env.svc.PageExists("Bad Path"); !errors.Is(err, ErrInvalidPath) || exists {
		t.Fatalf("PageExists invalid = %v, %v", exists, err)
	}

	publishNew(t, env.svc, "multi", authorA, "V1", nil, buildDoc(para("block-1", "one")))
	sess := openEditor(t, env.svc, "multi", authorB)
	saveDraft(t, env.svc, sess, authorB, "V2", nil, buildDoc(para("block-1", "two")))
	publishDraft(t, env.svc, sess, authorB, 1)
	env.clock.Advance(time.Minute)
	sess = openEditor(t, env.svc, "multi", authorA)
	saveDraft(t, env.svc, sess, authorA, "V3", nil, buildDoc(para("block-1", "three")))
	publishDraft(t, env.svc, sess, authorA, 2)

	hist, err := env.svc.History("multi")
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(hist) != 3 || hist[0].Revision != 3 || hist[1].Revision != 2 || hist[2].Revision != 1 {
		t.Fatalf("History order = %+v", hist)
	}
	if hist[0].Meta.Title != "V3" || hist[2].Meta.Title != "V1" {
		t.Fatalf("History metadata = %+v", hist)
	}
	rev2, err := env.svc.GetRevision("multi", 2)
	if err != nil {
		t.Fatalf("GetRevision 2: %v", err)
	}
	if rev2.CurrentRevision != 3 || rev2.Snapshot.Meta.Title != "V2" {
		t.Fatalf("revision 2 view = %+v", rev2)
	}
	if _, err := env.svc.History("does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("History missing error = %v", err)
	}
}

func TestParseAndRenderMarkdown(t *testing.T) {
	html, err := ParseAndRenderMarkdown("# Hi")
	if err != nil || !strings.Contains(string(html), "<h1>Hi</h1>") {
		t.Fatalf("ParseAndRenderMarkdown = %q, %v", html, err)
	}
	html2, err := (&Service{}).ParseAndRenderMarkdown(para("block-1", "Hello **world**"))
	if err != nil || !strings.Contains(string(html2), "<strong>world</strong>") {
		t.Fatalf("method ParseAndRenderMarkdown = %q, %v", html2, err)
	}
	if _, err := ParseAndRenderMarkdown("```go\nunclosed"); !errors.Is(err, ErrInvalidDocument) {
		t.Fatalf("ParseAndRenderMarkdown invalid error = %v", err)
	}
}

func TestStorageExportsPreserved(t *testing.T) {
	// Ensure mapped storage errors keep both wiki and storage sentinels.
	env := newTestEnv(t)
	if _, err := env.svc.GetPage("missing"); !errors.Is(err, ErrNotFound) || !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("mapped not found error = %v", err)
	}
}
