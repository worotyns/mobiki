package index

import (
	"reflect"
	"sync"
	"testing"
	"time"
)

func sectionTestIndex(t *testing.T) (*Index, time.Time) {
	t.Helper()
	idx := New()
	t0 := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	add := func(pid, path, title string, rev int, at time.Time) {
		t.Helper()
		meta := pageMeta(pid, path, title, rev, authorA, at, nil,
			blockMeta("block-1", "paragraph", authorA, at))
		mustApply(t, idx, meta, doc(paragraph("block-1", "body "+path)))
	}
	add("page-home01", "home", "Home", 1, t0)
	add("page-home02", "home/sub", "Home Sub", 1, t0.Add(time.Minute))
	add("page-wiad01", "wiadomosci", "Wiadomości", 1, t0.Add(2*time.Minute))
	add("page-wiad02", "wiadomosci/beta", "Beta News", 1, t0.Add(3*time.Minute))
	add("page-wiad03", "wiadomosci/alfa", "alfa news", 1, t0.Add(4*time.Minute))
	add("page-lok001", "lokale", "Lokale", 1, t0.Add(5*time.Minute))
	add("page-lok002", "lokale/knajpy", "Knajpy", 1, t0.Add(6*time.Minute))
	add("page-lok003", "lokale/knajpy/bar", "Bar", 1, t0.Add(7*time.Minute))
	add("page-lok004", "lokale/knajpy/foo", "Foo", 1, t0.Add(8*time.Minute))
	add("page-lok005", "lokale/sklepy", "Sklepy", 1, t0.Add(9*time.Minute))
	add("page-proj01", "o-projekcie", "O projekcie", 1, t0.Add(10*time.Minute))
	return idx, t0
}

func TestDirectChildren(t *testing.T) {
	idx, _ := sectionTestIndex(t)

	root := idx.DirectChildren("")
	var rootPaths []string
	for _, rec := range root {
		rootPaths = append(rootPaths, rec.Path)
		if rec.Path == "home" {
			t.Fatal("home must be excluded from root children")
		}
	}
	wantRoot := []string{"lokale", "o-projekcie", "wiadomosci"}
	if !reflect.DeepEqual(rootPaths, wantRoot) {
		t.Fatalf("DirectChildren(root) = %v, want %v", rootPaths, wantRoot)
	}

	direct := idx.DirectChildren("wiadomosci")
	if len(direct) != 2 || direct[0].Path != "wiadomosci/alfa" || direct[1].Path != "wiadomosci/beta" {
		t.Fatalf("DirectChildren(wiadomosci) = %+v", direct)
	}
	direct = idx.DirectChildren("lokale/knajpy")
	if len(direct) != 2 || direct[0].Path != "lokale/knajpy/bar" || direct[1].Path != "lokale/knajpy/foo" {
		t.Fatalf("DirectChildren(lokale/knajpy) = %+v", direct)
	}
	if got := idx.DirectChildren("wiadomosci/alfa"); len(got) != 0 {
		t.Fatalf("page without children returned %+v", got)
	}
	if got := idx.DirectChildren("Bad Path"); got != nil {
		t.Fatalf("invalid prefix returned %+v", got)
	}

	// Returned records are copies.
	direct[0].Title = "Mutated"
	direct[0].Tags = append(direct[0].Tags, "x")
	again := idx.DirectChildren("lokale/knajpy")
	if again[0].Title != "Bar" {
		t.Fatalf("internal record mutated through copy: %+v", again[0])
	}
}

func TestChildSectionsAndHasDescendants(t *testing.T) {
	idx, t0 := sectionTestIndex(t)

	root := idx.ChildSections("")
	byPath := map[string]SectionSummary{}
	var paths []string
	for _, sec := range root {
		paths = append(paths, sec.Path)
		byPath[sec.Path] = sec
		if sec.Path == "home" {
			t.Fatal("home must not be a top-level section")
		}
	}
	wantPaths := []string{"lokale", "o-projekcie", "wiadomosci"}
	if !reflect.DeepEqual(paths, wantPaths) {
		t.Fatalf("ChildSections(root) paths = %v, want %v", paths, wantPaths)
	}
	expect := func(path string, direct, total int, last time.Time) {
		t.Helper()
		sec, ok := byPath[path]
		if !ok {
			t.Fatalf("missing section %q in %+v", path, root)
		}
		if sec.DirectPageCount != direct || sec.TotalPages != total || !sec.LastUpdated.Equal(last) {
			t.Errorf("section %q = %+v, want direct=%d total=%d last=%v", path, sec, direct, total, last)
		}
	}
	expect("wiadomosci", 2, 3, t0.Add(4*time.Minute))
	expect("lokale", 2, 5, t0.Add(9*time.Minute))
	expect("o-projekcie", 0, 1, t0.Add(10*time.Minute))

	nested := idx.ChildSections("lokale")
	byPath = map[string]SectionSummary{}
	for _, sec := range nested {
		byPath[sec.Path] = sec
	}
	if len(nested) != 2 || nested[0].Path != "lokale/knajpy" || nested[1].Path != "lokale/sklepy" {
		t.Fatalf("ChildSections(lokale) = %+v", nested)
	}
	if sec := byPath["lokale/knajpy"]; sec.DirectPageCount != 2 || sec.TotalPages != 3 || !sec.LastUpdated.Equal(t0.Add(8*time.Minute)) {
		t.Errorf("lokale/knajpy = %+v", sec)
	}
	if sec := byPath["lokale/sklepy"]; sec.DirectPageCount != 0 || sec.TotalPages != 1 {
		t.Errorf("lokale/sklepy = %+v", sec)
	}
	if got := idx.ChildSections("o-projekcie"); len(got) != 0 {
		t.Fatalf("leaf section children = %+v", got)
	}

	for _, prefix := range []string{"wiadomosci", "lokale/knajpy", "home"} {
		if !idx.HasDescendants(prefix) {
			t.Errorf("HasDescendants(%q) = false, want true", prefix)
		}
	}
	for _, prefix := range []string{"o-projekcie", "wiadomosci/alfa", "missing"} {
		if idx.HasDescendants(prefix) {
			t.Errorf("HasDescendants(%q) = true, want false", prefix)
		}
	}
	if !idx.HasDescendants("") {
		t.Error("HasDescendants(root) = false, want true")
	}
	empty := New()
	if empty.HasDescendants("") || len(empty.ChildSections("")) != 0 || len(empty.DirectChildren("")) != 0 {
		t.Fatal("empty index returned sections")
	}
}

func TestSectionsUpdateOnRevisionPathAndTitleChanges(t *testing.T) {
	idx, t0 := sectionTestIndex(t)

	// Rename page path and title via a new revision.
	meta := pageMeta("page-wiad02", "lokale/beta-news", "Alfa Lokal", 2, authorA, t0.Add(20*time.Minute), nil,
		blockMeta("block-1", "paragraph", authorA, t0.Add(20*time.Minute)))
	mustApply(t, idx, meta, doc(paragraph("block-1", "moved")))

	root := idx.ChildSections("")
	found := false
	for _, sec := range root {
		if sec.Path == "wiadomosci" {
			if sec.TotalPages != 2 || sec.DirectPageCount != 1 {
				t.Fatalf("wiadomosci after move = %+v", sec)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("wiadomosci disappeared after move")
	}
	for _, rec := range idx.DirectChildren("lokale") {
		if rec.Path == "lokale/beta-news" && rec.Title == "Alfa Lokal" {
			return
		}
	}
	var got []string
	for _, rec := range idx.DirectChildren("lokale") {
		got = append(got, rec.Path+"="+rec.Title)
	}
	t.Fatalf("moved page not reflected in lokale children: %v", got)
}

func TestSectionsConcurrentAccess(t *testing.T) {
	idx, t0 := sectionTestIndex(t)
	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				_ = idx.DirectChildren("")
				_ = idx.DirectChildren("lokale")
				_ = idx.ChildSections("")
				_ = idx.ChildSections("lokale/knajpy")
				_ = idx.HasDescendants("wiadomosci")
				if w == 0 {
					at := t0.Add(time.Duration(30+i) * time.Minute)
					meta := pageMeta("page-conc01", "lokale/knajpy/nowy", "Nowy", i+1, authorA, at, nil,
						blockMeta("block-1", "paragraph", authorA, at))
					_ = idx.ApplyRevision(meta, doc(paragraph("block-1", "concurrent")))
				}
			}
		}(w)
	}
	wg.Wait()
}
