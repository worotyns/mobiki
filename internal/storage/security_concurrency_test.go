package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/model"
)

func TestPathTraversalAndReservedPaths(t *testing.T) {
	dir := t.TempDir()
	s := mustNewPageStore(t, dir)
	bad := []string{
		"../escape", "a/../../escape", "/abs", "foo/../bar", "foo//bar",
		"foo\\bar", "foo%2ebar", "foo\x00bar", "recent", "api/x", "assets/x",
		"foo/edit", "foo/history", "foo/revisions", "foo/restore", "login",
		".", "..", "foo/", "/", " ", "foo ",
	}
	for _, p := range bad {
		if _, err := s.CreatePage(p, pageID1, testMeta(pageID1, p), "x"); !errors.Is(err, fsutil.ErrInvalidPath) {
			t.Errorf("CreatePage(%q) error = %v, want ErrInvalidPath", p, err)
		}
		if _, err := s.LoadCurrent(p); !errors.Is(err, fsutil.ErrInvalidPath) {
			t.Errorf("LoadCurrent(%q) error = %v, want ErrInvalidPath", p, err)
		}
		if _, err := s.LoadRevision(p, 1); !errors.Is(err, fsutil.ErrInvalidPath) {
			t.Errorf("LoadRevision(%q) error = %v, want ErrInvalidPath", p, err)
		}
		if _, err := s.ListRevisions(p); !errors.Is(err, fsutil.ErrInvalidPath) {
			t.Errorf("ListRevisions(%q) error = %v, want ErrInvalidPath", p, err)
		}
		if _, err := s.HasPage(p); !errors.Is(err, fsutil.ErrInvalidPath) {
			t.Errorf("HasPage(%q) error = %v, want ErrInvalidPath", p, err)
		}
		if _, err := s.HasPathConflict(p); !errors.Is(err, fsutil.ErrInvalidPath) {
			t.Errorf("HasPathConflict(%q) error = %v, want ErrInvalidPath", p, err)
		}
		if _, err := s.PublishRevision(p, pageID1, 1, testMeta(pageID1, p), "x"); !errors.Is(err, fsutil.ErrInvalidPath) {
			t.Errorf("PublishRevision(%q) error = %v, want ErrInvalidPath", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "escape")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("traversal created a file outside pages: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "escape")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("traversal created a file outside data dir: %v", err)
	}
	paths, err := s.ListPagePaths()
	if err != nil || len(paths) != 0 {
		t.Fatalf("ListPagePaths = %v, %v", paths, err)
	}
}

func TestSymlinksInPagesRejected(t *testing.T) {
	dir := t.TempDir()
	s := mustNewPageStore(t, dir)
	outside := t.TempDir()

	// Prepare an outside directory that looks like a valid page; it must never
	// be followed.
	if err := os.MkdirAll(filepath.Join(outside, "revisions", "000001"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "current.json"), []byte(`{"schema_version":1,"page_id":"`+pageID1+`","current_revision":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := testMeta(pageID1, "escape")
	metaBytes, _ := encodeJSON(meta)
	if err := os.WriteFile(filepath.Join(outside, "revisions", "000001", "page.json"), metaBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "revisions", "000001", "page.md"), []byte("outside secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "pages", "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadCurrent("escape"); !errors.Is(err, fsutil.ErrInvalidPath) {
		t.Fatalf("LoadCurrent through symlink = %v, want ErrInvalidPath", err)
	}
	if _, err := s.LoadRevision("escape", 1); !errors.Is(err, fsutil.ErrInvalidPath) {
		t.Fatalf("LoadRevision through symlink = %v, want ErrInvalidPath", err)
	}
	if _, err := s.ListRevisions("escape"); !errors.Is(err, fsutil.ErrInvalidPath) {
		t.Fatalf("ListRevisions through symlink = %v, want ErrInvalidPath", err)
	}
	if _, err := s.HasPage("escape"); !errors.Is(err, fsutil.ErrInvalidPath) {
		t.Fatalf("HasPage through symlink = %v, want ErrInvalidPath", err)
	}
	if _, err := s.CreatePage("escape", pageID2, testMeta(pageID2, "escape"), "x"); !errors.Is(err, fsutil.ErrInvalidPath) {
		t.Fatalf("CreatePage through symlink = %v, want ErrInvalidPath", err)
	}
	if _, err := s.CreatePage("escape/child", pageID2, testMeta(pageID2, "escape/child"), "x"); !errors.Is(err, fsutil.ErrInvalidPath) {
		t.Fatalf("CreatePage below symlink = %v, want ErrInvalidPath", err)
	}
	paths, err := s.ListPagePaths()
	if err != nil || len(paths) != 0 {
		t.Fatalf("ListPagePaths followed/listed symlink: %v, %v", paths, err)
	}
	if _, err := os.Stat(filepath.Join(outside, "child")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("write escaped through symlink: %v", err)
	}

	// Symlinks inside an otherwise valid page directory.
	mustCreatePage(t, s, "p", pageID1, "v1")
	pageDir := filepath.Join(dir, "pages", "p")
	outsideFile := filepath.Join(outside, "secret.md")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	mdPath := filepath.Join(pageDir, "revisions", "000001", "page.md")
	if err := os.Remove(mdPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, mdPath); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadCurrent("p"); err == nil {
		t.Fatal("LoadCurrent followed symlinked page.md")
	}

	// Symlinked current.json.
	if err := os.Remove(mdPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mdPath, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	currentPath := filepath.Join(pageDir, "current.json")
	if err := os.Remove(currentPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "current.json"), currentPath); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadCurrent("p"); err == nil {
		t.Fatal("LoadCurrent followed symlinked current.json")
	}

	// Symlinked revision directory.
	mustCreatePage(t, s, "q", pageID2, "q1")
	qRev := filepath.Join(dir, "pages", "q", "revisions", "000001")
	if err := os.RemoveAll(qRev); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "revisions", "000001"), qRev); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadCurrent("q"); err == nil {
		t.Fatal("LoadCurrent followed symlinked revision directory")
	}
}

func TestNewStoresRejectSymlinkRoots(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "pages")); err != nil {
		t.Fatal(err)
	}
	if _, err := NewPageStore(dir); err == nil {
		t.Fatal("NewPageStore accepted symlinked pages directory")
	}

	dir2 := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir2, "drafts")); err != nil {
		t.Fatal(err)
	}
	if _, err := NewDraftStore(dir2); err == nil {
		t.Fatal("NewDraftStore accepted symlinked drafts directory")
	}
}

func TestDraftSecurityAndTraversal(t *testing.T) {
	dir := t.TempDir()
	s := mustNewDraftStore(t, dir)
	outside := t.TempDir()
	t0 := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)

	badIDs := []string{"", "../" + pageID1, "page-../x", "page-short", "page-ABC", pageID1 + "/.."}
	for _, id := range badIDs {
		if _, err := s.LoadDraft(id); err == nil {
			t.Errorf("LoadDraft(%q) succeeded", id)
		}
		if err := s.DeleteDraft(id); err == nil {
			t.Errorf("DeleteDraft(%q) succeeded", id)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "page-aaaaaaaa111111.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("path traversal created a file")
	}
	// Draft paths must also be valid page paths.
	for _, p := range []string{"../x", "/abs", "recent", "foo/edit", "Foo", "foo/"} {
		d := testDraft(pageID1, p, "x", t0)
		if err := s.SaveDraft(d); err == nil {
			t.Errorf("SaveDraft with path %q succeeded", p)
		}
	}

	// Symlinked draft file must not be followed or overwritten.
	outsideFile := filepath.Join(outside, "draft.json")
	valid := testDraft(pageID1, "p", "outside", t0)
	validBytes, _ := encodeJSON(valid)
	if err := os.WriteFile(outsideFile, validBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(dir, "drafts", pageID1+".json")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadDraft(pageID1); err == nil {
		t.Fatal("LoadDraft followed symlinked draft")
	}
	if err := s.SaveDraft(testDraft(pageID1, "p", "attacker", t0)); err == nil {
		t.Fatal("SaveDraft wrote through symlinked draft")
	}
	if err := s.DeleteDraft(pageID1); err == nil {
		t.Fatal("DeleteDraft removed symlinked draft")
	}
	after, err := os.ReadFile(outsideFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(validBytes) {
		t.Fatal("outside symlink target was modified")
	}
	drafts, err := s.ListDrafts()
	if err != nil {
		t.Fatalf("ListDrafts with symlink: %v", err)
	}
	if len(drafts) != 0 {
		t.Fatalf("ListDrafts included symlink: %+v", drafts)
	}
}

func TestConcurrentPublishSamePage(t *testing.T) {
	dir := t.TempDir()
	s := mustNewPageStore(t, dir)
	mustCreatePage(t, s, "race", pageID1, "v1")

	const n = 8
	start := make(chan struct{})
	type result struct {
		idx  int
		snap *Snapshot
		err  error
	}
	results := make(chan result, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			meta := testMeta(pageID1, "race")
			meta.Title = fmt.Sprintf("title-%d", i)
			snap, err := s.PublishRevision("race", pageID1, 1, meta, fmt.Sprintf("content-%d", i))
			results <- result{idx: i, snap: snap, err: err}
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)

	var winner *result
	conflicts := 0
	for r := range results {
		r := r
		if r.err == nil {
			if winner != nil {
				t.Fatalf("multiple publishers succeeded: %d and %d", winner.idx, r.idx)
			}
			winner = &r
		} else if !errors.Is(r.err, ErrConflict) {
			t.Fatalf("unexpected publish error: %v", r.err)
		} else {
			conflicts++
		}
	}
	if winner == nil {
		t.Fatal("no publisher succeeded")
	}
	if conflicts != n-1 {
		t.Fatalf("conflicts = %d, want %d", conflicts, n-1)
	}
	if winner.snap.Revision != 2 || winner.snap.Content != fmt.Sprintf("content-%d", winner.idx) {
		t.Fatalf("winner snapshot = %+v", winner.snap)
	}
	cur, err := s.LoadCurrent("race")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cur, winner.snap) {
		t.Fatalf("current snapshot differs from winner:\ncur %+v\nwin %+v", cur, winner.snap)
	}
	rev1, err := s.LoadRevision("race", 1)
	if err != nil || rev1.Content != "v1" || rev1.Revision != 1 {
		t.Fatalf("revision 1 = %+v, %v", rev1, err)
	}
	infos, err := s.ListRevisions("race")
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 2 || infos[0].Revision != 1 || infos[1].Revision != 2 || infos[1].Meta.Title != winner.snap.Meta.Title {
		t.Fatalf("revision infos = %+v", infos)
	}
	assertNoTemps(t, filepath.Join(dir, "pages", "race"))
}

func TestConcurrentCreateConflictingPaths(t *testing.T) {
	for iter := 0; iter < 5; iter++ {
		dir := t.TempDir()
		s := mustNewPageStore(t, dir)
		parentPath := fmt.Sprintf("race-%d", iter)
		childPath := parentPath + "/child"

		start := make(chan struct{})
		type result struct {
			path string
			err  error
		}
		results := make(chan result, 2)
		var wg sync.WaitGroup
		for _, p := range []string{parentPath, childPath} {
			wg.Add(1)
			go func(p string) {
				defer wg.Done()
				<-start
				id := pageID1
				if p == childPath {
					id = pageID2
				}
				_, err := s.CreatePage(p, id, testMeta(id, p), p)
				results <- result{path: p, err: err}
			}(p)
		}
		close(start)
		wg.Wait()
		close(results)

		winner := ""
		losses := 0
		for r := range results {
			if r.err == nil {
				if winner != "" {
					t.Fatalf("iter %d: both conflicting creates succeeded", iter)
				}
				winner = r.path
			} else if errors.Is(r.err, ErrPathConflict) {
				losses++
			} else {
				t.Fatalf("iter %d: unexpected error for %s: %v", iter, r.path, r.err)
			}
		}
		if winner == "" || losses != 1 {
			t.Fatalf("iter %d: winner=%q losses=%d", iter, winner, losses)
		}
		paths, err := s.ListPagePaths()
		if err != nil || !reflect.DeepEqual(paths, []string{winner}) {
			t.Fatalf("iter %d: paths = %v, %v; want [%s]", iter, paths, err, winner)
		}
	}
}

func TestConcurrentCreateSamePath(t *testing.T) {
	dir := t.TempDir()
	s := mustNewPageStore(t, dir)
	ids := []string{pageID1, pageID2, pageID3, "page-dddddddd444444", "page-eeeeeeee555555"}
	start := make(chan struct{})
	type result struct {
		id   string
		snap *Snapshot
		err  error
	}
	results := make(chan result, len(ids))
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			<-start
			snap, err := s.CreatePage("same", id, testMeta(id, "same"), "content-"+id)
			results <- result{id: id, snap: snap, err: err}
		}(id)
	}
	close(start)
	wg.Wait()
	close(results)

	winners := 0
	var winID string
	for r := range results {
		if r.err == nil {
			winners++
			winID = r.id
			if r.snap == nil || r.snap.Meta.PageID != r.id || r.snap.Content != "content-"+r.id {
				t.Fatalf("winner snapshot mismatch: %+v", r.snap)
			}
			continue
		}
		if !errors.Is(r.err, ErrConflict) {
			t.Fatalf("unexpected create error: %v", r.err)
		}
	}
	if winners != 1 || winID == "" {
		t.Fatalf("winners = %d, winID = %q", winners, winID)
	}
	cur, err := s.LoadCurrent("same")
	if err != nil {
		t.Fatal(err)
	}
	if cur.Meta.PageID != winID || cur.Content != "content-"+winID {
		t.Fatalf("current = %+v, want winner %s", cur, winID)
	}
	paths, err := s.ListPagePaths()
	if err != nil || !reflect.DeepEqual(paths, []string{"same"}) {
		t.Fatalf("paths = %v, %v", paths, err)
	}
}

func TestConcurrentReadersDuringPublish(t *testing.T) {
	dir := t.TempDir()
	s := mustNewPageStore(t, dir)
	mustCreatePage(t, s, "p", pageID1, "v1")

	stop := make(chan struct{})
	errCh := make(chan error, 8)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				snap, err := s.LoadCurrent("p")
				if err != nil {
					if errors.Is(err, ErrNotFound) {
						continue
					}
					select {
					case errCh <- fmt.Errorf("LoadCurrent: %w", err):
					default:
					}
					return
				}
				if snap.Meta.PublishedRevision != snap.Revision || snap.Content != fmt.Sprintf("v%d", snap.Revision) {
					select {
					case errCh <- fmt.Errorf("mixed snapshot: rev=%d content=%q meta_rev=%d", snap.Revision, snap.Content, snap.Meta.PublishedRevision):
					default:
					}
					return
				}
			}
		}()
	}
	for rev := 2; rev <= 10; rev++ {
		if _, err := s.PublishRevision("p", pageID1, rev-1, testMeta(pageID1, "p"), fmt.Sprintf("v%d", rev)); err != nil {
			t.Fatalf("publish rev %d: %v", rev, err)
		}
	}
	close(stop)
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	cur, err := s.LoadCurrent("p")
	if err != nil || cur.Revision != 10 || cur.Content != "v10" {
		t.Fatalf("final current = %+v, %v", cur, err)
	}
	assertNoTemps(t, filepath.Join(dir, "pages", "p"))
	// Ensure meta type used throughout has correct revision.
	var _ model.PageMeta = cur.Meta
}
