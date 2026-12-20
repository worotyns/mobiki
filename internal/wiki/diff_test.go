package wiki

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/worotyns/mobiki/internal/diff"
	"github.com/worotyns/mobiki/internal/model"
)

func TestDiffRevisionsLegacyAndClean(t *testing.T) {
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
		Path:              "docs/nested/legacy",
		Title:             "Legacy Page",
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
	if _, err := env.pages.CreatePage("docs/nested/legacy", pageID, meta, legacyMD); err != nil {
		t.Fatalf("CreatePage legacy: %v", err)
	}
	if err := env.svc.RebuildIndexes(); err != nil {
		t.Fatalf("RebuildIndexes: %v", err)
	}

	// Publish a clean revision 2 with the legacy block IDs preserved.
	env.clock.Advance(time.Hour)
	sess := openEditor(t, env.svc, "docs/nested/legacy", authorB)
	updated := "First legacy\n\nSecond updated\n"
	draft, _, err := env.svc.SaveDraft(authorB, sess.PageID, sess.LockToken, sess.DraftVersion,
		"Legacy Page Updated", []string{"tag"}, updated, []string{"block-a", "block-b"})
	if err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if _, err := env.svc.Publish(authorB, sess.PageID, sess.LockToken, 1, draft.DraftVersion,
		draft.Title, draft.Tags, draft.Content, draft.BlockIDs); err != nil {
		t.Fatalf("Publish rev2: %v", err)
	}
	t1 := env.clock.Now()

	rev1Path := filepath.Join(env.dir, "pages", "docs", "nested", "legacy", "revisions", "000001", "page.md")
	rev2Path := filepath.Join(env.dir, "pages", "docs", "nested", "legacy", "revisions", "000002", "page.md")
	before1, err := os.ReadFile(rev1Path)
	if err != nil {
		t.Fatal(err)
	}
	before2, err := os.ReadFile(rev2Path)
	if err != nil {
		t.Fatal(err)
	}

	view, err := env.svc.Diff("docs/nested/legacy", 1, 2)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if view.Path != "docs/nested/legacy" {
		t.Fatalf("path = %q", view.Path)
	}
	if view.From.Revision != 1 || view.To.Revision != 2 {
		t.Fatalf("revision metadata = %+v -> %+v", view.From, view.To)
	}
	if view.From.Meta.Title != "Legacy Page" || view.To.Meta.Title != "Legacy Page Updated" {
		t.Fatalf("titles = %q / %q", view.From.Meta.Title, view.To.Meta.Title)
	}
	if view.From.Meta.UpdatedBy != authorA || !view.From.Meta.UpdatedAt.Equal(t0) {
		t.Fatalf("from meta = %+v", view.From.Meta)
	}
	if view.To.Meta.UpdatedBy != authorB || !view.To.Meta.UpdatedAt.Equal(t1) {
		t.Fatalf("to meta = %+v", view.To.Meta)
	}
	if !view.Diff.Changed || view.Diff.Removed == 0 || view.Diff.Added == 0 {
		t.Fatalf("diff result = %+v", view.Diff)
	}
	var removed, added []string
	for _, h := range view.Diff.Hunks {
		for _, line := range h.Lines {
			switch line.Kind {
			case diff.Delete:
				removed = append(removed, line.Text)
			case diff.Insert:
				added = append(added, line.Text)
			}
		}
	}
	if !contains(strings.Join(removed, "\n"), "<!-- block:block-a -->") {
		t.Fatalf("legacy marker lines missing from removed diff lines: %v", removed)
	}
	if !contains(strings.Join(added, "\n"), "Second updated") {
		t.Fatalf("new content missing from added diff lines: %v", added)
	}

	// Diffing a revision with itself (and reverse order) works without error.
	same, err := env.svc.Diff("docs/nested/legacy", 2, 2)
	if err != nil {
		t.Fatalf("Diff same: %v", err)
	}
	if same.Diff.Changed || len(same.Diff.Hunks) != 0 {
		t.Fatalf("same revision diff = %+v", same.Diff)
	}
	reverse, err := env.svc.Diff("docs/nested/legacy", 2, 1)
	if err != nil {
		t.Fatalf("Diff reverse: %v", err)
	}
	if !reverse.Diff.Changed || reverse.Diff.Added == 0 || reverse.Diff.Removed == 0 {
		t.Fatalf("reverse diff = %+v", reverse.Diff)
	}

	// Diff never modifies stored revision files.
	after1, err := os.ReadFile(rev1Path)
	if err != nil {
		t.Fatal(err)
	}
	after2, err := os.ReadFile(rev2Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before1) != string(after1) || string(before2) != string(after2) {
		t.Fatalf("Diff modified revision files")
	}
	if string(after1) != legacyMD {
		t.Fatalf("legacy page.md rewritten: %q", after1)
	}
}

func TestDiffErrors(t *testing.T) {
	env := newTestEnv(t)
	publishNew(t, env.svc, "docs/page", authorA, "Docs", nil, "one\n")
	if err := env.svc.RebuildIndexes(); err != nil {
		t.Fatal(err)
	}

	if _, err := env.svc.Diff("Docs/Page", 1, 1); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("invalid path error = %v, want ErrInvalidPath", err)
	}
	if _, err := env.svc.Diff("docs/missing", 1, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing page error = %v, want ErrNotFound", err)
	}
	for _, tc := range []struct{ from, to int }{{1, 2}, {2, 1}, {0, 1}, {1, 0}, {-1, 1}} {
		if _, err := env.svc.Diff("docs/page", tc.from, tc.to); !errors.Is(err, ErrRevisionNotFound) {
			t.Fatalf("Diff(%d,%d) error = %v, want ErrRevisionNotFound", tc.from, tc.to, err)
		}
	}

	// Corrupt current manifest yields ErrCorrupt.
	manifest := filepath.Join(env.dir, "pages", "docs", "page", "current.json")
	if err := os.WriteFile(manifest, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := env.svc.RebuildIndexes(); err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.Diff("docs/page", 1, 1); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt page error = %v, want ErrCorrupt", err)
	}
}
