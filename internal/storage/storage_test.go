package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/model"
)

const (
	pageID1 = "page-aaaaaaaa111111"
	pageID2 = "page-bbbbbbbb222222"
	pageID3 = "page-cccccccc333333"
	author1 = "author-aaaaaaaa111111"
	author2 = "author-bbbbbbbb222222"
)

func testMeta(id, path string) model.PageMeta {
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	return model.PageMeta{
		SchemaVersion: model.SchemaVersion,
		PageID:        id,
		Path:          path,
		Title:         "Title " + path,
		CreatedAt:     t0,
		UpdatedAt:     t0.Add(time.Hour),
		CreatedBy:     author1,
		UpdatedBy:     author1,
		Tags:          []string{"tag1"},
		Blocks:        []model.BlockMeta{},
		Assets:        []string{},
	}
}

func mustNewPageStore(t *testing.T, dir string) *PageStore {
	t.Helper()
	s, err := NewPageStore(dir)
	if err != nil {
		t.Fatalf("NewPageStore: %v", err)
	}
	return s
}

func mustCreatePage(t *testing.T, s *PageStore, path, id, content string) *Snapshot {
	t.Helper()
	snap, err := s.CreatePage(path, id, testMeta(id, path), content)
	if err != nil {
		t.Fatalf("CreatePage(%q): %v", path, err)
	}
	return snap
}

func readJSONFile[T any](t *testing.T, path string) T {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return v
}

func TestCreateLoadReopen(t *testing.T) {
	dir := t.TempDir()
	s := mustNewPageStore(t, dir)

	meta := testMeta(pageID1, "docs/getting-started")
	meta.Title = "A <b> & title"
	meta.PublishedRevision = 99 // storage must override this
	content := "# Hello\n\nBody with <raw> & stuff\n"
	snap, err := s.CreatePage("docs/getting-started", pageID1, meta, content)
	if err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
	if snap.Revision != 1 || snap.Path != "docs/getting-started" || snap.Content != content {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	if snap.Meta.PublishedRevision != 1 {
		t.Fatalf("published_revision = %d, want 1", snap.Meta.PublishedRevision)
	}
	if snap.Meta.Title != meta.Title || snap.Meta.PageID != pageID1 || snap.Meta.Path != "docs/getting-started" {
		t.Fatalf("unexpected meta: %+v", snap.Meta)
	}

	pageDir := filepath.Join(dir, "pages", "docs", "getting-started")
	mdBytes, err := os.ReadFile(filepath.Join(pageDir, "revisions", "000001", "page.md"))
	if err != nil {
		t.Fatalf("read page.md: %v", err)
	}
	if string(mdBytes) != content {
		t.Fatalf("page.md = %q, want %q", mdBytes, content)
	}
	jsonBytes, err := os.ReadFile(filepath.Join(pageDir, "revisions", "000001", "page.json"))
	if err != nil {
		t.Fatalf("read page.json: %v", err)
	}
	if !strings.Contains(string(jsonBytes), "\n  \"schema_version\": 1,") {
		t.Fatalf("page.json is not 2-space indented JSON:\n%s", jsonBytes)
	}
	if !strings.Contains(string(jsonBytes), `"title": "A <b> & title"`) {
		t.Fatalf("page.json should not escape HTML:\n%s", jsonBytes)
	}
	if !strings.HasSuffix(string(jsonBytes), "\n") {
		t.Fatalf("page.json should end with newline")
	}
	storedMeta := readJSONFile[model.PageMeta](t, filepath.Join(pageDir, "revisions", "000001", "page.json"))
	if storedMeta.PublishedRevision != 1 {
		t.Fatalf("stored published_revision = %d, want 1", storedMeta.PublishedRevision)
	}
	manifest := readJSONFile[CurrentManifest](t, filepath.Join(pageDir, "current.json"))
	if manifest.SchemaVersion != 1 || manifest.PageID != pageID1 || manifest.CurrentRevision != 1 {
		t.Fatalf("unexpected manifest: %+v", manifest)
	}
	assertNoTemps(t, pageDir)
	assertNoTemps(t, filepath.Join(pageDir, "revisions"))

	// Simulate a restart with a fresh store instance.
	s2 := mustNewPageStore(t, dir)
	loaded, err := s2.LoadCurrent("docs/getting-started")
	if err != nil {
		t.Fatalf("LoadCurrent after reopen: %v", err)
	}
	if !reflect.DeepEqual(loaded, snap) {
		t.Fatalf("loaded snapshot mismatch:\n got %+v\nwant %+v", loaded, snap)
	}
	rev, err := s2.LoadRevision("docs/getting-started", 1)
	if err != nil {
		t.Fatalf("LoadRevision: %v", err)
	}
	if !reflect.DeepEqual(rev, snap) {
		t.Fatalf("loaded revision mismatch")
	}

	has, err := s2.HasPage("docs/getting-started")
	if err != nil || !has {
		t.Fatalf("HasPage = %v, %v; want true, nil", has, err)
	}
	has, err = s2.HasPage("docs/other")
	if err != nil || has {
		t.Fatalf("HasPage missing = %v, %v; want false, nil", has, err)
	}
	paths, err := s2.ListPagePaths()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(paths, []string{"docs/getting-started"}) {
		t.Fatalf("ListPagePaths = %v", paths)
	}
	all := s2.ListAllPages()
	if len(all) != 1 || all[0].Path != "docs/getting-started" || all[0].Err != nil || !reflect.DeepEqual(all[0].Snapshot, snap) {
		t.Fatalf("ListAllPages = %+v", all)
	}

	if _, err := s2.LoadCurrent("missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LoadCurrent missing error = %v, want ErrNotFound", err)
	}
	if _, err := s2.LoadRevision("missing", 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LoadRevision missing page error = %v, want ErrNotFound", err)
	}
	if _, err := s2.LoadRevision("docs/getting-started", 2); !errors.Is(err, ErrRevisionNotFound) {
		t.Fatalf("LoadRevision missing revision error = %v, want ErrRevisionNotFound", err)
	}
	if _, err := s2.LoadRevision("docs/getting-started", 0); !errors.Is(err, ErrRevisionNotFound) {
		t.Fatalf("LoadRevision zero revision error = %v, want ErrRevisionNotFound", err)
	}
}

func TestPublishRevisionsImmutable(t *testing.T) {
	dir := t.TempDir()
	s := mustNewPageStore(t, dir)
	path := "topics/example"

	snap1 := mustCreatePage(t, s, path, pageID1, "revision one")
	pageDir := filepath.Join(dir, "pages", "topics", "example")
	oldMD, err := os.ReadFile(filepath.Join(pageDir, "revisions", "000001", "page.md"))
	if err != nil {
		t.Fatal(err)
	}
	oldJSON, err := os.ReadFile(filepath.Join(pageDir, "revisions", "000001", "page.json"))
	if err != nil {
		t.Fatal(err)
	}

	meta2 := testMeta(pageID1, path)
	meta2.Title = "Version 2"
	meta2.UpdatedBy = author2
	meta2.PublishedRevision = 123
	snap2, err := s.PublishRevision(path, pageID1, 1, meta2, "revision two")
	if err != nil {
		t.Fatalf("PublishRevision 2: %v", err)
	}
	if snap2.Revision != 2 || snap2.Content != "revision two" || snap2.Meta.PublishedRevision != 2 {
		t.Fatalf("unexpected revision 2 snapshot: %+v", snap2)
	}

	meta3 := testMeta(pageID1, path)
	meta3.Title = "Version 3"
	snap3, err := s.PublishRevision(path, pageID1, 2, meta3, "revision three")
	if err != nil {
		t.Fatalf("PublishRevision 3: %v", err)
	}
	if snap3.Revision != 3 || snap3.Meta.PublishedRevision != 3 {
		t.Fatalf("unexpected revision 3 snapshot: %+v", snap3)
	}

	cur, err := s.LoadCurrent(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cur, snap3) {
		t.Fatalf("current mismatch: %+v vs %+v", cur, snap3)
	}

	wantContents := map[int]string{1: "revision one", 2: "revision two", 3: "revision three"}
	for rev, want := range wantContents {
		loaded, err := s.LoadRevision(path, rev)
		if err != nil {
			t.Fatalf("LoadRevision(%d): %v", rev, err)
		}
		if loaded.Content != want || loaded.Revision != rev || loaded.Meta.PublishedRevision != rev {
			t.Fatalf("revision %d mismatch: %+v", rev, loaded)
		}
	}
	if snap1.Revision != 1 {
		t.Fatal("unexpected snap1")
	}

	// Older revision bytes must be untouched.
	nowMD, _ := os.ReadFile(filepath.Join(pageDir, "revisions", "000001", "page.md"))
	nowJSON, _ := os.ReadFile(filepath.Join(pageDir, "revisions", "000001", "page.json"))
	if string(nowMD) != string(oldMD) || string(nowJSON) != string(oldJSON) {
		t.Fatal("revision 1 was modified")
	}

	infos, err := s.ListRevisions(path)
	if err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	if len(infos) != 3 {
		t.Fatalf("ListRevisions len = %d", len(infos))
	}
	for i, info := range infos {
		wantRev := i + 1
		if info.Revision != wantRev || info.Meta.PublishedRevision != wantRev {
			t.Fatalf("revision info %d mismatch: %+v", i, info)
		}
	}
	if infos[1].Meta.Title != "Version 2" || infos[2].Meta.Title != "Version 3" {
		t.Fatalf("unexpected revision metas: %+v", infos)
	}

	manifest := readJSONFile[CurrentManifest](t, filepath.Join(pageDir, "current.json"))
	if manifest.CurrentRevision != 3 {
		t.Fatalf("manifest current_revision = %d, want 3", manifest.CurrentRevision)
	}
	assertNoTemps(t, pageDir)
}

func TestValidationAndConflicts(t *testing.T) {
	dir := t.TempDir()
	s := mustNewPageStore(t, dir)

	// Invalid paths and ids.
	badPaths := []string{
		"", "/foo", "foo/", "foo//bar", "foo/../bar", "../etc/passwd", "foo/./bar",
		"Foo", "foo bar", "foo\\bar", "foo%2ebar", "foo\x00bar",
		"recent", "api/x", "assets/x", "foo/edit", "foo/revisions", "foo/history",
	}
	for _, p := range badPaths {
		if _, err := s.CreatePage(p, pageID1, testMeta(pageID1, p), "x"); err == nil {
			t.Errorf("CreatePage(%q) succeeded, want error", p)
		} else if !errors.Is(err, fsutil.ErrInvalidPath) && !errors.Is(err, ErrInvalidInput) {
			t.Errorf("CreatePage(%q) error = %v, want invalid path/input", p, err)
		}
	}
	validMeta := testMeta(pageID1, "valid")
	for _, id := range []string{"", "page-", "page-ABC", "page-short", "../page-abcdef", "author-abcdef"} {
		if _, err := s.CreatePage("valid", id, validMeta, "x"); err == nil {
			t.Errorf("CreatePage with invalid id %q succeeded", id)
		}
	}
	// Meta mismatches.
	mismatch := []model.PageMeta{
		func() model.PageMeta { m := testMeta(pageID1, "valid"); m.SchemaVersion = 2; return m }(),
		func() model.PageMeta { m := testMeta(pageID2, "valid"); return m }(),
		func() model.PageMeta { m := testMeta(pageID1, "other"); return m }(),
		func() model.PageMeta { m := testMeta("page-BAD", "valid"); return m }(),
	}
	for i, m := range mismatch {
		if _, err := s.CreatePage("valid", pageID1, m, "x"); err == nil {
			t.Errorf("CreatePage meta mismatch %d succeeded", i)
		}
	}
	if has, _ := s.HasPage("valid"); has {
		t.Fatal("failed validation left a page behind")
	}

	mustCreatePage(t, s, "foo", pageID1, "foo content")
	if _, err := s.CreatePage("foo", pageID2, testMeta(pageID2, "foo"), "dup"); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate CreatePage error = %v, want ErrConflict", err)
	}
	if _, err := s.CreatePage("foo/bar", pageID2, testMeta(pageID2, "foo/bar"), "child"); !errors.Is(err, ErrPathConflict) {
		t.Fatalf("child CreatePage error = %v, want ErrPathConflict", err)
	}
	conflict, err := s.HasPathConflict("foo/bar")
	if err != nil || !conflict {
		t.Fatalf("HasPathConflict(foo/bar) = %v, %v; want true", conflict, err)
	}
	conflict, err = s.HasPathConflict("bar/baz")
	if err != nil || conflict {
		t.Fatalf("HasPathConflict(bar/baz) = %v, %v; want false", conflict, err)
	}

	mustCreatePage(t, s, "topics/example", pageID2, "nested")
	if conflict, err := s.HasPathConflict("topics"); err != nil || !conflict {
		t.Fatalf("HasPathConflict(topics) = %v, %v; want true", conflict, err)
	}
	if _, err := s.CreatePage("topics", pageID3, testMeta(pageID3, "topics"), "parent"); !errors.Is(err, ErrPathConflict) {
		t.Fatalf("parent CreatePage error = %v, want ErrPathConflict", err)
	}
	if conflict, err := s.HasPathConflict("topics/example"); err != nil || conflict {
		t.Fatalf("exact HasPathConflict = %v, %v; want false", conflict, err)
	}

	// Publish conflicts and validation.
	if _, err := s.PublishRevision("foo", pageID1, 0, testMeta(pageID1, "foo"), "x"); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected 0 error = %v, want ErrConflict", err)
	}
	if _, err := s.PublishRevision("foo", pageID1, 2, testMeta(pageID1, "foo"), "x"); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale expected error = %v, want ErrConflict", err)
	}
	if _, err := s.PublishRevision("foo", pageID2, 1, testMeta(pageID2, "foo"), "x"); !errors.Is(err, ErrConflict) {
		t.Fatalf("wrong page_id error = %v, want ErrConflict", err)
	}
	if _, err := s.PublishRevision("missing", pageID1, 1, testMeta(pageID1, "missing"), "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("publish missing error = %v, want ErrNotFound", err)
	}
	if _, err := s.PublishRevision("foo", pageID1, 1, testMeta(pageID2, "foo"), "x"); err == nil {
		t.Fatal("publish with mismatched meta.page_id succeeded")
	}
	if _, err := s.PublishRevision("foo", pageID1, 1, testMeta(pageID1, "bar"), "x"); err == nil {
		t.Fatal("publish with mismatched meta.path succeeded")
	}
	if _, err := s.PublishRevision("foo", pageID1, 1, testMeta(pageID1, "foo"), "v2"); err != nil {
		t.Fatalf("valid publish failed: %v", err)
	}
	if _, err := s.PublishRevision("foo", pageID1, 1, testMeta(pageID1, "foo"), "stale"); !errors.Is(err, ErrConflict) {
		t.Fatalf("outdated expected error = %v, want ErrConflict", err)
	}
	cur, err := s.LoadCurrent("foo")
	if err != nil || cur.Content != "v2" || cur.Revision != 2 {
		t.Fatalf("current after conflict = %+v, %v", cur, err)
	}
}

// --- DraftStore tests ---

func mustNewDraftStore(t *testing.T, dir string) *DraftStore {
	t.Helper()
	s, err := NewDraftStore(dir)
	if err != nil {
		t.Fatalf("NewDraftStore: %v", err)
	}
	return s
}

func testDraft(id, path, content string, updated time.Time) model.Draft {
	return model.Draft{
		SchemaVersion: model.SchemaVersion,
		PageID:        id,
		Path:          path,
		Title:         "Draft " + id,
		Tags:          []string{"draft"},
		BaseRevision:  1,
		DraftVersion:  3,
		Content:       content,
		UpdatedAt:     updated,
		UpdatedBy:     author1,
	}
}

func TestDraftsSaveLoadDeleteAndIsolation(t *testing.T) {
	dir := t.TempDir()
	s := mustNewDraftStore(t, dir)
	t0 := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)

	d1 := testDraft(pageID1, "fresh/page", "content 1", t0)
	if err := s.SaveDraft(d1); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	loaded, err := s.LoadDraft(pageID1)
	if err != nil {
		t.Fatalf("LoadDraft: %v", err)
	}
	if loaded.PageID != d1.PageID || loaded.Content != d1.Content || loaded.Path != d1.Path ||
		loaded.Title != d1.Title || loaded.BaseRevision != d1.BaseRevision ||
		loaded.DraftVersion != d1.DraftVersion || !loaded.UpdatedAt.Equal(d1.UpdatedAt) ||
		!reflect.DeepEqual(loaded.Tags, d1.Tags) {
		t.Fatalf("loaded draft mismatch:\n got %+v\nwant %+v", loaded, d1)
	}
	path := filepath.Join(dir, "drafts", pageID1+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\n  \"page_id\":") {
		t.Fatalf("draft JSON not readable/indented:\n%s", raw)
	}

	// Isolation per page_id, including same path.
	d2 := testDraft(pageID2, "fresh/page", "content 2", t0.Add(time.Hour))
	if err := s.SaveDraft(d2); err != nil {
		t.Fatalf("SaveDraft 2: %v", err)
	}
	l1, err := s.LoadDraft(pageID1)
	if err != nil || l1.Content != "content 1" {
		t.Fatalf("page 1 draft changed: %+v, %v", l1, err)
	}
	l2, err := s.LoadDraft(pageID2)
	if err != nil || l2.Content != "content 2" {
		t.Fatalf("page 2 draft: %+v, %v", l2, err)
	}

	// Overwrite atomically.
	d1v2 := testDraft(pageID1, "fresh/page", "content 1 v2", t0.Add(2*time.Hour))
	if err := s.SaveDraft(d1v2); err != nil {
		t.Fatal(err)
	}
	l1, err = s.LoadDraft(pageID1)
	if err != nil || l1.Content != "content 1 v2" {
		t.Fatalf("overwritten draft: %+v, %v", l1, err)
	}
	assertNoTemps(t, filepath.Join(dir, "drafts"))

	// Different path draft.
	d3 := testDraft(pageID3, "other", "content 3", t0.Add(30*time.Minute))
	if err := s.SaveDraft(d3); err != nil {
		t.Fatal(err)
	}

	found, err := s.FindDraftsByPath("fresh/page")
	if err != nil {
		t.Fatalf("FindDraftsByPath: %v", err)
	}
	if len(found) != 2 || found[0].PageID != pageID1 || found[1].PageID != pageID2 {
		t.Fatalf("FindDraftsByPath order/result = %+v", found)
	}
	foundNone, err := s.FindDraftsByPath("nothing-here")
	if err != nil || len(foundNone) != 0 {
		t.Fatalf("FindDraftsByPath none = %v, %v", foundNone, err)
	}

	all, err := s.ListDrafts()
	if err != nil {
		t.Fatalf("ListDrafts: %v", err)
	}
	if len(all) != 3 || all[0].PageID != pageID1 || all[1].PageID != pageID2 || all[2].PageID != pageID3 {
		t.Fatalf("ListDrafts order = %+v", all)
	}

	// Ignore temp files while listing.
	if err := os.WriteFile(filepath.Join(dir, "drafts", ".page-aaaaaaaa111111.json.tmp-123"), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "drafts", ".tmp-draft"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "drafts", "README.txt"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	all, err = s.ListDrafts()
	if err != nil || len(all) != 3 {
		t.Fatalf("ListDrafts with temp files = %d, %v", len(all), err)
	}
	assertNoTemps(t, filepath.Join(dir, "drafts"))

	// Reopen store: drafts persist.
	s2 := mustNewDraftStore(t, dir)
	l2, err = s2.LoadDraft(pageID2)
	if err != nil || l2.Content != "content 2" {
		t.Fatalf("LoadDraft after reopen = %+v, %v", l2, err)
	}

	if err := s2.DeleteDraft(pageID1); err != nil {
		t.Fatalf("DeleteDraft: %v", err)
	}
	if _, err := s2.LoadDraft(pageID1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LoadDraft deleted error = %v, want ErrNotFound", err)
	}
	if err := s2.DeleteDraft(pageID1); err != nil {
		t.Fatalf("DeleteDraft missing should be idempotent: %v", err)
	}
	if _, err := s.LoadDraft("page-dddddddd444444"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LoadDraft missing error = %v, want ErrNotFound", err)
	}
	if err := s.SaveDraft(testDraft("bad", "p", "x", t0)); err == nil {
		t.Fatal("SaveDraft invalid id succeeded")
	}
	if err := s.SaveDraft(model.Draft{SchemaVersion: 2, PageID: pageID1, Path: "p"}); err == nil {
		t.Fatal("SaveDraft invalid schema succeeded")
	}
	if err := s.SaveDraft(model.Draft{SchemaVersion: 1, PageID: pageID1, Path: "../escape"}); err == nil {
		t.Fatal("SaveDraft invalid path succeeded")
	}
}

func TestDraftsCorruptAndValidation(t *testing.T) {
	dir := t.TempDir()
	s := mustNewDraftStore(t, dir)
	draftFile := filepath.Join(dir, "drafts", pageID1+".json")

	cases := []string{
		`{not json`,
		`{"schema_version":2,"page_id":"` + pageID1 + `","path":"foo"}`,
		`{"schema_version":1,"page_id":"` + pageID2 + `","path":"foo"}`,
		`{"schema_version":1,"page_id":"` + pageID1 + `","path":"../bad"}`,
		`{"schema_version":1,"page_id":"` + pageID1 + `","path":"foo/bar/"}`,
	}
	for i, raw := range cases {
		if err := os.WriteFile(draftFile, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := s.LoadDraft(pageID1); !errors.Is(err, ErrCorrupt) {
			t.Errorf("case %d: LoadDraft error = %v, want ErrCorrupt", i, err)
		}
		if _, err := s.ListDrafts(); !errors.Is(err, ErrCorrupt) {
			t.Errorf("case %d: ListDrafts error = %v, want ErrCorrupt", i, err)
		}
	}
	if err := os.Remove(draftFile); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadDraft(pageID1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing draft error = %v", err)
	}
	if _, err := s.FindDraftsByPath("../bad"); err == nil {
		t.Fatal("FindDraftsByPath accepted invalid path")
	}
}

func TestListPagePathsNestedSorted(t *testing.T) {
	dir := t.TempDir()
	s := mustNewPageStore(t, dir)
	for _, p := range []string{"zeta", "alpha", "topics/b", "topics/a"} {
		mustCreatePage(t, s, p, pageID1, p)
	}
	// Reuse same page id for all pages here only to keep test short; storage does
	// not enforce global page_id uniqueness (the service layer does).
	paths, err := s.ListPagePaths()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"alpha", "topics/a", "topics/b", "zeta"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
	// Ensure deterministic sorted order even if map-like scanning changes.
	if !sort.StringsAreSorted(paths) {
		t.Fatal("paths not sorted")
	}
}
