package storage

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/worotyns/mobiki/internal/model"
)

func assertNoTemps(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	for _, e := range entries {
		if isTempName(e.Name()) {
			t.Errorf("temporary entry left behind: %s", filepath.Join(dir, e.Name()))
		}
	}
}

func TestFailpointsBeforeManifestPublish(t *testing.T) {
	stages := []string{
		failpointAfterStaging,
		failpointAfterRevisionRename,
		failpointBeforeManifestRename,
	}
	for _, stage := range stages {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			s := mustNewPageStore(t, dir)
			mustCreatePage(t, s, "p", pageID1, "v1")
			pageDir := filepath.Join(dir, "pages", "p")
			rev1MD, _ := os.ReadFile(filepath.Join(pageDir, "revisions", "000001", "page.md"))
			rev1JSON, _ := os.ReadFile(filepath.Join(pageDir, "revisions", "000001", "page.json"))

			boom := errors.New("injected")
			s.failpoint = func(got string) error {
				if got == stage {
					return boom
				}
				return nil
			}
			meta := testMeta(pageID1, "p")
			meta.Title = "v2"
			snap, err := s.PublishRevision("p", pageID1, 1, meta, "v2")
			if err == nil {
				t.Fatal("PublishRevision succeeded despite failpoint")
			}
			if !errors.Is(err, boom) {
				t.Fatalf("error = %v, want injected error", err)
			}
			if snap != nil {
				t.Fatalf("snapshot on error = %+v, want nil", snap)
			}
			s.failpoint = nil

			cur, err := s.LoadCurrent("p")
			if err != nil {
				t.Fatalf("LoadCurrent after failed publish: %v", err)
			}
			if cur.Revision != 1 || cur.Content != "v1" || cur.Meta.Title != "Title p" || cur.Meta.PublishedRevision != 1 {
				t.Fatalf("active snapshot changed after failure: %+v", cur)
			}
			// Active revision files must be intact.
			mdNow, _ := os.ReadFile(filepath.Join(pageDir, "revisions", "000001", "page.md"))
			jsonNow, _ := os.ReadFile(filepath.Join(pageDir, "revisions", "000001", "page.json"))
			if string(mdNow) != string(rev1MD) || string(jsonNow) != string(rev1JSON) {
				t.Fatal("active revision files modified by failed publish")
			}
			manifest := readJSONFile[CurrentManifest](t, filepath.Join(pageDir, "current.json"))
			if manifest.CurrentRevision != 1 {
				t.Fatalf("manifest changed after failure: %+v", manifest)
			}
			assertNoTemps(t, pageDir)
			assertNoTemps(t, filepath.Join(pageDir, "revisions"))
			if stage == failpointAfterStaging {
				if _, err := os.Stat(filepath.Join(pageDir, "revisions", "000002")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("revision 2 should not exist after staging failure: %v", err)
				}
			}
			// Any orphan revision above the manifest is not reported as history.
			infos, err := s.ListRevisions("p")
			if err != nil || len(infos) != 1 || infos[0].Revision != 1 {
				t.Fatalf("ListRevisions after failed publish = %+v, %v; want only revision 1", infos, err)
			}

			// A retry must succeed (replacing any unreferenced orphan).
			snap2, err := s.PublishRevision("p", pageID1, 1, meta, "v2 retry")
			if err != nil {
				t.Fatalf("retry PublishRevision: %v", err)
			}
			if snap2.Revision != 2 || snap2.Content != "v2 retry" || snap2.Meta.Title != "v2" {
				t.Fatalf("unexpected retry snapshot: %+v", snap2)
			}
			cur, err = s.LoadCurrent("p")
			if err != nil {
				t.Fatal(err)
			}
			if cur.Revision != 2 || cur.Content != "v2 retry" {
				t.Fatalf("current after retry = %+v", cur)
			}
			rev1, err := s.LoadRevision("p", 1)
			if err != nil || rev1.Content != "v1" {
				t.Fatalf("revision 1 after retry = %+v, %v", rev1, err)
			}
			infos, err = s.ListRevisions("p")
			if err != nil {
				t.Fatal(err)
			}
			if len(infos) != 2 || infos[0].Revision != 1 || infos[1].Revision != 2 {
				t.Fatalf("revisions after retry = %+v", infos)
			}
			assertNoTemps(t, pageDir)
		})
	}
}

func TestFailpointsBeforeManifestCreate(t *testing.T) {
	stages := []string{
		failpointAfterStaging,
		failpointAfterRevisionRename,
		failpointBeforeManifestRename,
	}
	for _, stage := range stages {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			s := mustNewPageStore(t, dir)
			boom := errors.New("injected")
			s.failpoint = func(got string) error {
				if got == stage {
					return boom
				}
				return nil
			}
			snap, err := s.CreatePage("fresh/page", pageID1, testMeta(pageID1, "fresh/page"), "content")
			if !errors.Is(err, boom) || snap != nil {
				t.Fatalf("CreatePage = %+v, %v; want nil, injected", snap, err)
			}
			s.failpoint = nil

			if has, err := s.HasPage("fresh/page"); err != nil || has {
				t.Fatalf("HasPage after failed create = %v, %v", has, err)
			}
			if _, err := s.LoadCurrent("fresh/page"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("LoadCurrent after failed create = %v, want ErrNotFound", err)
			}
			paths, err := s.ListPagePaths()
			if err != nil || len(paths) != 0 {
				t.Fatalf("ListPagePaths after failed create = %v, %v", paths, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "pages", "fresh", "page")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("failed create left page directory behind: %v", err)
			}

			// Retry succeeds cleanly.
			snap, err = s.CreatePage("fresh/page", pageID1, testMeta(pageID1, "fresh/page"), "content")
			if err != nil {
				t.Fatalf("retry CreatePage: %v", err)
			}
			if snap.Revision != 1 || snap.Content != "content" {
				t.Fatalf("retry snapshot = %+v", snap)
			}
			assertNoTemps(t, filepath.Join(dir, "pages", "fresh", "page"))
		})
	}
}

func TestFailpointAfterManifestRenameCommitted(t *testing.T) {
	t.Run("publish", func(t *testing.T) {
		dir := t.TempDir()
		s := mustNewPageStore(t, dir)
		mustCreatePage(t, s, "p", pageID1, "v1")
		boom := errors.New("injected after manifest")
		s.failpoint = func(got string) error {
			if got == failpointAfterManifestRename {
				return boom
			}
			return nil
		}
		meta := testMeta(pageID1, "p")
		meta.Title = "v2"
		snap, err := s.PublishRevision("p", pageID1, 1, meta, "v2 committed")
		if !errors.Is(err, boom) || snap != nil {
			t.Fatalf("PublishRevision = %+v, %v; want nil, injected", snap, err)
		}
		s.failpoint = nil

		cur, err := s.LoadCurrent("p")
		if err != nil {
			t.Fatalf("LoadCurrent after manifest rename failure: %v", err)
		}
		if cur.Revision != 2 || cur.Content != "v2 committed" || cur.Meta.PublishedRevision != 2 || cur.Meta.Title != "v2" {
			t.Fatalf("new revision not complete/active: %+v", cur)
		}
		rev1, err := s.LoadRevision("p", 1)
		if err != nil || rev1.Content != "v1" {
			t.Fatalf("old revision = %+v, %v", rev1, err)
		}
		infos, err := s.ListRevisions("p")
		if err != nil || len(infos) != 2 {
			t.Fatalf("ListRevisions = %+v, %v", infos, err)
		}
		assertNoTemps(t, filepath.Join(dir, "pages", "p"))

		// Publishing continues normally from the committed revision.
		snap3, err := s.PublishRevision("p", pageID1, 2, testMeta(pageID1, "p"), "v3")
		if err != nil {
			t.Fatalf("publish after committed failure: %v", err)
		}
		if snap3.Revision != 3 {
			t.Fatalf("revision = %d, want 3", snap3.Revision)
		}
	})

	t.Run("create", func(t *testing.T) {
		dir := t.TempDir()
		s := mustNewPageStore(t, dir)
		boom := errors.New("injected after manifest")
		s.failpoint = func(got string) error {
			if got == failpointAfterManifestRename {
				return boom
			}
			return nil
		}
		snap, err := s.CreatePage("p", pageID1, testMeta(pageID1, "p"), "v1 committed")
		if !errors.Is(err, boom) || snap != nil {
			t.Fatalf("CreatePage = %+v, %v; want nil, injected", snap, err)
		}
		s.failpoint = nil

		cur, err := s.LoadCurrent("p")
		if err != nil {
			t.Fatalf("LoadCurrent after manifest rename failure: %v", err)
		}
		if cur.Revision != 1 || cur.Content != "v1 committed" || cur.Meta.PublishedRevision != 1 {
			t.Fatalf("new page not complete/active: %+v", cur)
		}
		if has, err := s.HasPage("p"); err != nil || !has {
			t.Fatalf("HasPage = %v, %v", has, err)
		}
	})
}

func TestTempEntriesIgnoredAndCleaned(t *testing.T) {
	dir := t.TempDir()
	s := mustNewPageStore(t, dir)
	mustCreatePage(t, s, "a", pageID1, "a")
	mustCreatePage(t, s, "b/c", pageID2, "b/c")

	pageA := filepath.Join(dir, "pages", "a")
	pageC := filepath.Join(dir, "pages", "b", "c")
	tempPaths := []string{
		filepath.Join(pageA, ".tmp-dead"),
		filepath.Join(pageA, ".current-abc.tmp"),
		filepath.Join(pageA, ".current.json.tmp-xyz"),
		filepath.Join(pageA, "revisions", ".tmp-rev"),
		filepath.Join(pageC, ".tmp-other"),
		filepath.Join(dir, "pages", "b", ".tmp-container"),
	}
	if err := os.MkdirAll(filepath.Join(pageA, "revisions", ".tmp-rev"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pageA, "revisions", ".tmp-rev", "page.md"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(pageA, ".current-abc.tmp"),
		filepath.Join(pageA, ".current.json.tmp-xyz"),
		filepath.Join(pageA, ".tmp-dead"),
		filepath.Join(pageC, ".tmp-other"),
		filepath.Join(dir, "pages", "b", ".tmp-container"),
	} {
		if err := os.WriteFile(p, []byte("junk"), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	// Unrelated hidden files and stray files are ignored but not mistaken for pages.
	otherHidden := filepath.Join(pageA, ".keepme")
	if err := os.WriteFile(otherHidden, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pages", "stray.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "pages", "BadName"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "pages", ".hidden-dir"), 0o755); err != nil {
		t.Fatal(err)
	}

	paths, err := s.ListPagePaths()
	if err != nil {
		t.Fatalf("ListPagePaths: %v", err)
	}
	if !reflect.DeepEqual(paths, []string{"a", "b/c"}) {
		t.Fatalf("paths = %v, want [a b/c]", paths)
	}
	for _, p := range tempPaths {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("temp entry %s still exists (err=%v)", p, err)
		}
	}
	if _, err := os.Stat(otherHidden); err != nil {
		t.Errorf("unrelated hidden file was removed: %v", err)
	}

	// ListRevisions also cleans temp entries in revisions/ and ignores them.
	if err := os.MkdirAll(filepath.Join(pageA, "revisions", "000001", ".tmp-x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(pageA, "revisions", ".tmp-y"), 0o755); err != nil {
		t.Fatal(err)
	}
	infos, err := s.ListRevisions("a")
	if err != nil {
		t.Fatalf("ListRevisions: %v", err)
	}
	if len(infos) != 1 || infos[0].Revision != 1 {
		t.Fatalf("ListRevisions = %+v", infos)
	}
	if _, err := os.Lstat(filepath.Join(pageA, "revisions", "000001", ".tmp-x")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temp inside revision dir not cleaned: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(pageA, "revisions", ".tmp-y")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temp in revisions dir not cleaned: %v", err)
	}
	all := s.ListAllPages()
	if len(all) != 2 {
		t.Fatalf("ListAllPages = %+v", all)
	}
	for _, r := range all {
		if r.Err != nil || r.Snapshot == nil {
			t.Fatalf("unexpected load result: %+v", r)
		}
	}
}

func TestCorruptDataDetection(t *testing.T) {
	t.Run("current.json invalid JSON", func(t *testing.T) {
		dir := t.TempDir()
		s := mustNewPageStore(t, dir)
		mustCreatePage(t, s, "p", pageID1, "v1")
		pageDir := filepath.Join(dir, "pages", "p")
		if err := os.WriteFile(filepath.Join(pageDir, "current.json"), []byte("{bad"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := s.LoadCurrent("p"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("LoadCurrent = %v, want ErrCorrupt", err)
		}
		if _, err := s.LoadRevision("p", 1); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("LoadRevision = %v, want ErrCorrupt", err)
		}
		if _, err := s.ListRevisions("p"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("ListRevisions = %v, want ErrCorrupt", err)
		}
		if has, err := s.HasPage("p"); err != nil || !has {
			t.Fatalf("HasPage = %v, %v; want true", has, err)
		}
		all := s.ListAllPages()
		if len(all) != 1 || all[0].Path != "p" || !errors.Is(all[0].Err, ErrCorrupt) || all[0].Snapshot != nil {
			t.Fatalf("ListAllPages = %+v", all)
		}
	})

	t.Run("manifest field validation", func(t *testing.T) {
		mutations := map[string]func(*CurrentManifest){
			"schema":   func(m *CurrentManifest) { m.SchemaVersion = 2 },
			"page_id":  func(m *CurrentManifest) { m.PageID = "bad-id" },
			"revision": func(m *CurrentManifest) { m.CurrentRevision = 0 },
		}
		for name, mutate := range mutations {
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				s := mustNewPageStore(t, dir)
				mustCreatePage(t, s, "p", pageID1, "v1")
				pageDir := filepath.Join(dir, "pages", "p")
				m := readJSONFile[CurrentManifest](t, filepath.Join(pageDir, "current.json"))
				mutate(&m)
				data, _ := encodeJSON(m)
				if err := os.WriteFile(filepath.Join(pageDir, "current.json"), data, 0o644); err != nil {
					t.Fatal(err)
				}
				if _, err := s.LoadCurrent("p"); !errors.Is(err, ErrCorrupt) {
					t.Fatalf("LoadCurrent = %v, want ErrCorrupt", err)
				}
			})
		}
	})

	t.Run("manifest points to missing revision", func(t *testing.T) {
		dir := t.TempDir()
		s := mustNewPageStore(t, dir)
		mustCreatePage(t, s, "p", pageID1, "v1")
		pageDir := filepath.Join(dir, "pages", "p")
		m := readJSONFile[CurrentManifest](t, filepath.Join(pageDir, "current.json"))
		m.CurrentRevision = 99
		data, _ := encodeJSON(m)
		if err := os.WriteFile(filepath.Join(pageDir, "current.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := s.LoadCurrent("p"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("LoadCurrent = %v, want ErrCorrupt", err)
		}
	})

	t.Run("page.json corrupt or missing", func(t *testing.T) {
		for _, mode := range []string{"invalid", "missing"} {
			t.Run(mode, func(t *testing.T) {
				dir := t.TempDir()
				s := mustNewPageStore(t, dir)
				mustCreatePage(t, s, "p", pageID1, "v1")
				pageDir := filepath.Join(dir, "pages", "p")
				jsonPath := filepath.Join(pageDir, "revisions", "000001", "page.json")
				if mode == "invalid" {
					if err := os.WriteFile(jsonPath, []byte("{bad"), 0o644); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Remove(jsonPath); err != nil {
					t.Fatal(err)
				}
				if _, err := s.LoadCurrent("p"); !errors.Is(err, ErrCorrupt) {
					t.Fatalf("LoadCurrent = %v, want ErrCorrupt", err)
				}
				if _, err := s.LoadRevision("p", 1); !errors.Is(err, ErrCorrupt) {
					t.Fatalf("LoadRevision = %v, want ErrCorrupt", err)
				}
				if _, err := s.PublishRevision("p", pageID1, 1, testMeta(pageID1, "p"), "v2"); !errors.Is(err, ErrCorrupt) {
					t.Fatalf("PublishRevision = %v, want ErrCorrupt", err)
				}
			})
		}
	})

	t.Run("missing page.md", func(t *testing.T) {
		dir := t.TempDir()
		s := mustNewPageStore(t, dir)
		mustCreatePage(t, s, "p", pageID1, "v1")
		pageDir := filepath.Join(dir, "pages", "p")
		if err := os.Remove(filepath.Join(pageDir, "revisions", "000001", "page.md")); err != nil {
			t.Fatal(err)
		}
		if _, err := s.LoadCurrent("p"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("LoadCurrent = %v, want ErrCorrupt", err)
		}
		if _, err := s.LoadRevision("p", 1); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("LoadRevision = %v, want ErrCorrupt", err)
		}
		if _, err := s.ListRevisions("p"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("ListRevisions = %v, want ErrCorrupt", err)
		}
		before, _ := os.ReadFile(filepath.Join(pageDir, "current.json"))
		if _, err := s.PublishRevision("p", pageID1, 1, testMeta(pageID1, "p"), "v2"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("PublishRevision = %v, want ErrCorrupt", err)
		}
		after, _ := os.ReadFile(filepath.Join(pageDir, "current.json"))
		if string(before) != string(after) {
			t.Fatal("publish silently modified corrupt page manifest")
		}
		if _, err := os.Stat(filepath.Join(pageDir, "revisions", "000002")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("publish created a revision for corrupt page: %v", err)
		}
	})

	t.Run("page.json metadata mismatches", func(t *testing.T) {
		mutations := map[string]func(*model.PageMeta){
			"page_id":            func(m *model.PageMeta) { m.PageID = pageID2 },
			"path":               func(m *model.PageMeta) { m.Path = "other" },
			"published_revision": func(m *model.PageMeta) { m.PublishedRevision = 2 },
			"schema_version":     func(m *model.PageMeta) { m.SchemaVersion = 2 },
		}
		for name, mutate := range mutations {
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				s := mustNewPageStore(t, dir)
				mustCreatePage(t, s, "p", pageID1, "v1")
				pageDir := filepath.Join(dir, "pages", "p")
				jsonPath := filepath.Join(pageDir, "revisions", "000001", "page.json")
				m := readJSONFile[model.PageMeta](t, jsonPath)
				mutate(&m)
				data, _ := encodeJSON(m)
				if err := os.WriteFile(jsonPath, data, 0o644); err != nil {
					t.Fatal(err)
				}
				if _, err := s.LoadCurrent("p"); !errors.Is(err, ErrCorrupt) {
					t.Fatalf("LoadCurrent = %v, want ErrCorrupt", err)
				}
				if _, err := s.LoadRevision("p", 1); !errors.Is(err, ErrCorrupt) {
					t.Fatalf("LoadRevision = %v, want ErrCorrupt", err)
				}
				if _, err := s.PublishRevision("p", pageID1, 1, testMeta(pageID1, "p"), "v2"); !errors.Is(err, ErrCorrupt) {
					t.Fatalf("PublishRevision = %v, want ErrCorrupt", err)
				}
			})
		}
	})

	t.Run("missing current revision directory", func(t *testing.T) {
		dir := t.TempDir()
		s := mustNewPageStore(t, dir)
		mustCreatePage(t, s, "p", pageID1, "v1")
		pageDir := filepath.Join(dir, "pages", "p")
		if err := os.RemoveAll(filepath.Join(pageDir, "revisions", "000001")); err != nil {
			t.Fatal(err)
		}
		if _, err := s.LoadCurrent("p"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("LoadCurrent = %v, want ErrCorrupt", err)
		}
		if _, err := s.LoadRevision("p", 1); !errors.Is(err, ErrRevisionNotFound) {
			t.Fatalf("LoadRevision = %v, want ErrRevisionNotFound", err)
		}
		if _, err := s.ListRevisions("p"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("ListRevisions = %v, want ErrCorrupt", err)
		}
		if _, err := s.PublishRevision("p", pageID1, 1, testMeta(pageID1, "p"), "v2"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("PublishRevision = %v, want ErrCorrupt", err)
		}
	})

	t.Run("missing current.json with revisions present", func(t *testing.T) {
		dir := t.TempDir()
		s := mustNewPageStore(t, dir)
		mustCreatePage(t, s, "p", pageID1, "v1")
		pageDir := filepath.Join(dir, "pages", "p")
		if err := os.Remove(filepath.Join(pageDir, "current.json")); err != nil {
			t.Fatal(err)
		}
		if _, err := s.LoadCurrent("p"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("LoadCurrent = %v, want ErrCorrupt", err)
		}
		if _, err := s.LoadRevision("p", 1); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("LoadRevision = %v, want ErrCorrupt", err)
		}
		if _, err := s.ListRevisions("p"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("ListRevisions = %v, want ErrCorrupt", err)
		}
		if _, err := s.PublishRevision("p", pageID1, 1, testMeta(pageID1, "p"), "v2"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("PublishRevision = %v, want ErrCorrupt", err)
		}
		paths, err := s.ListPagePaths()
		if err != nil || !reflect.DeepEqual(paths, []string{"p"}) {
			t.Fatalf("ListPagePaths = %v, %v", paths, err)
		}
		all := s.ListAllPages()
		if len(all) != 1 || !errors.Is(all[0].Err, ErrCorrupt) {
			t.Fatalf("ListAllPages = %+v", all)
		}
	})

	t.Run("corrupt old revision does not break current", func(t *testing.T) {
		dir := t.TempDir()
		s := mustNewPageStore(t, dir)
		mustCreatePage(t, s, "p", pageID1, "v1")
		if _, err := s.PublishRevision("p", pageID1, 1, testMeta(pageID1, "p"), "v2"); err != nil {
			t.Fatal(err)
		}
		pageDir := filepath.Join(dir, "pages", "p")
		if err := os.WriteFile(filepath.Join(pageDir, "revisions", "000001", "page.json"), []byte("{bad"), 0o644); err != nil {
			t.Fatal(err)
		}
		cur, err := s.LoadCurrent("p")
		if err != nil || cur.Revision != 2 || cur.Content != "v2" {
			t.Fatalf("LoadCurrent = %+v, %v", cur, err)
		}
		if _, err := s.LoadRevision("p", 1); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("LoadRevision(1) = %v, want ErrCorrupt", err)
		}
		if _, err := s.ListRevisions("p"); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("ListRevisions = %v, want ErrCorrupt", err)
		}
	})

	t.Run("ListAllPages reports corrupt alongside valid", func(t *testing.T) {
		dir := t.TempDir()
		s := mustNewPageStore(t, dir)
		mustCreatePage(t, s, "good", pageID1, "good")
		mustCreatePage(t, s, "bad", pageID2, "bad")
		badDir := filepath.Join(dir, "pages", "bad")
		if err := os.WriteFile(filepath.Join(badDir, "current.json"), []byte("not-json"), 0o644); err != nil {
			t.Fatal(err)
		}
		all := s.ListAllPages()
		if len(all) != 2 {
			t.Fatalf("ListAllPages len = %d: %+v", len(all), all)
		}
		if all[0].Path != "bad" || !errors.Is(all[0].Err, ErrCorrupt) || all[0].Snapshot != nil {
			t.Fatalf("bad result = %+v", all[0])
		}
		if all[1].Path != "good" || all[1].Err != nil || all[1].Snapshot == nil || all[1].Snapshot.Content != "good" {
			t.Fatalf("good result = %+v", all[1])
		}
	})

	t.Run("manifest roundtrip types", func(t *testing.T) {
		// Sanity check that the exported manifest encodes with the expected field names.
		b, err := json.Marshal(CurrentManifest{SchemaVersion: 1, PageID: pageID1, CurrentRevision: 2})
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"schema_version", "page_id", "current_revision"} {
			if !strings.Contains(string(b), key) {
				t.Fatalf("manifest JSON missing %q: %s", key, b)
			}
		}
	})
}
