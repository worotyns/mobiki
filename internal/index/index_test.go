package index

import (
	"encoding/json"
	"errors"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/worotyns/mobiki/internal/model"
)

const (
	authorA = "author-aaaaaa"
	authorB = "author-bbbbbb"
	authorC = "author-cccccc"
)

func paragraph(id, text string) model.Block {
	return model.Block{
		ID:      id,
		Type:    model.BlockParagraph,
		Inlines: []model.Inline{{Kind: model.InlineText, Text: text}},
	}
}

func wikiBlock(id, target string) model.Block {
	return model.Block{
		ID:      id,
		Type:    model.BlockParagraph,
		Inlines: []model.Inline{{Kind: model.InlineWikiLink, Target: target}},
	}
}

func paragraphInlines(id string, inlines ...model.Inline) model.Block {
	return model.Block{ID: id, Type: model.BlockParagraph, Inlines: inlines}
}

func blockMeta(id, typ, createdBy string, at time.Time) model.BlockMeta {
	return model.BlockMeta{
		ID:        id,
		Type:      typ,
		CreatedBy: createdBy,
		CreatedAt: at,
		UpdatedBy: createdBy,
		UpdatedAt: at,
	}
}

func pageMeta(pageID, path, title string, rev int, author string, at time.Time, tags []string, blocks ...model.BlockMeta) model.PageMeta {
	return model.PageMeta{
		SchemaVersion:     model.SchemaVersion,
		PageID:            pageID,
		Path:              path,
		Title:             title,
		CreatedAt:         at,
		UpdatedAt:         at,
		CreatedBy:         author,
		UpdatedBy:         author,
		PublishedRevision: rev,
		Tags:              tags,
		Blocks:            blocks,
	}
}

func doc(blocks ...model.Block) model.Document {
	return model.Document{Blocks: blocks}
}

func mustApply(t *testing.T, idx *Index, meta model.PageMeta, document model.Document) {
	t.Helper()
	if err := idx.ApplyRevision(meta, document); err != nil {
		t.Fatalf("ApplyRevision(%s rev %d): %v", meta.PageID, meta.PublishedRevision, err)
	}
}

func TestStartupIndexes(t *testing.T) {
	idx := New()
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	t2 := t0.Add(2 * time.Hour)
	t3 := t0.Add(3 * time.Hour)

	homeV1 := pageMeta("page-home01", "home", "Home", 1, authorA, t0, []string{"start"},
		blockMeta("block-1", model.BlockParagraph, authorA, t0))
	mustApply(t, idx, homeV1, doc(paragraphInlines("block-1",
		model.Inline{Kind: model.InlineText, Text: "Welcome to the wiki. See "},
		model.Inline{Kind: model.InlineWikiLink, Target: "docs/beta"},
	)))

	homeV2 := pageMeta("page-home01", "home", "Home Updated", 2, authorB, t1, []string{"start", "overview"},
		blockMeta("block-1", model.BlockParagraph, authorA, t0),
		blockMeta("block-2", model.BlockCodeBlock, authorB, t1))
	homeV2.CreatedAt = t0
	mustApply(t, idx, homeV2, doc(
		paragraphInlines("block-1",
			model.Inline{Kind: model.InlineText, Text: "Welcome to the updated wiki. See "},
			model.Inline{Kind: model.InlineWikiLink, Target: "docs/beta"},
			model.Inline{Kind: model.InlineText, Text: " and "},
			model.Inline{Kind: model.InlineLink, Text: "gamma", Href: "/gamma"},
		),
		model.Block{ID: "block-2", Type: model.BlockCodeBlock, Language: "go", Code: "func main() { specialcode() }"},
	))

	betaMeta := pageMeta("page-beta01", "docs/beta", "Beta Guide", 1, authorA, t2, nil,
		blockMeta("block-10", model.BlockParagraph, authorA, t2))
	mustApply(t, idx, betaMeta, doc(
		paragraphInlines("block-10",
			model.Inline{Kind: model.InlineText, Text: "Beta documentation links back to "},
			model.Inline{Kind: model.InlineWikiLink, Target: "home"},
			model.Inline{Kind: model.InlineText, Text: " and "},
			model.Inline{Kind: model.InlineWikiLink, Target: "future/page"},
		),
	))

	mustApply(t, idx,
		pageMeta("page-gam001", "gamma", "Gamma", 1, authorC, t3, nil,
			blockMeta("block-20", model.BlockParagraph, authorC, t3)),
		doc(paragraph("block-20", "Gamma content.")),
	)

	if got := idx.PageCount(); got != 3 {
		t.Fatalf("PageCount = %d, want 3", got)
	}

	rec, ok := idx.GetByPath("home")
	if !ok {
		t.Fatal("GetByPath(home) not found")
	}
	if rec.PageID != "page-home01" || rec.Title != "Home Updated" || rec.Revision != 2 {
		t.Fatalf("unexpected home record: %+v", rec)
	}
	if rec.CreatedAt != t0 || rec.UpdatedAt != t1 {
		t.Fatalf("unexpected timestamps: %+v", rec)
	}
	if len(rec.Tags) != 2 || rec.Tags[1] != "overview" {
		t.Fatalf("unexpected tags: %v", rec.Tags)
	}
	if !strings.Contains(rec.Excerpt, "updated wiki") {
		t.Fatalf("unexpected excerpt: %q", rec.Excerpt)
	}

	if _, ok := idx.GetByID("page-beta01"); !ok {
		t.Fatal("GetByID(page-beta01) not found")
	}
	if _, ok := idx.GetByPath("missing"); ok {
		t.Fatal("GetByPath(missing) unexpectedly found")
	}
	if _, ok := idx.GetByID("page-missing"); ok {
		t.Fatal("GetByID(page-missing) unexpectedly found")
	}

	// Outgoing links are normalized, unique and sorted.
	gotOut := idx.Outgoing("home")
	wantOut := []string{"docs/beta", "gamma"}
	if len(gotOut) != len(wantOut) || gotOut[0] != wantOut[0] || gotOut[1] != wantOut[1] {
		t.Fatalf("Outgoing(home) = %v, want %v", gotOut, wantOut)
	}
	if idx.Outgoing("missing") != nil {
		t.Fatal("Outgoing(missing) should be nil")
	}

	// Backlinks include existing and non-existing targets.
	bl := idx.Backlinks("docs/beta")
	if len(bl) != 1 || bl[0].PageID != "page-home01" || bl[0].Title != "Home Updated" {
		t.Fatalf("Backlinks(docs/beta) = %+v", bl)
	}
	bl = idx.Backlinks("home")
	if len(bl) != 1 || bl[0].Path != "docs/beta" {
		t.Fatalf("Backlinks(home) = %+v", bl)
	}
	bl = idx.Backlinks("future/page")
	if len(bl) != 1 || bl[0].Path != "docs/beta" {
		t.Fatalf("Backlinks(future/page) = %+v", bl)
	}

	// Recent is ordered by UpdatedAt descending.
	recent := idx.Recent(0)
	if len(recent) != 3 {
		t.Fatalf("Recent len = %d, want 3", len(recent))
	}
	if recent[0].Path != "gamma" || recent[1].Path != "docs/beta" || recent[2].Path != "home" {
		t.Fatalf("Recent order = %s, %s, %s", recent[0].Path, recent[1].Path, recent[2].Path)
	}
	if limited := idx.Recent(1); len(limited) != 1 || limited[0].Path != "gamma" {
		t.Fatalf("Recent(1) = %+v", limited)
	}

	// All is sorted by path.
	all := idx.All()
	if len(all) != 3 || all[0].Path != "docs/beta" || all[1].Path != "gamma" || all[2].Path != "home" {
		t.Fatalf("All order unexpected")
	}

	// Search indexes title, tags, content and code.
	for _, q := range []string{"updated", "overview", "specialcode"} {
		res := idx.Search(q, 10)
		if len(res) != 1 || res[0].PageID != "page-home01" {
			t.Fatalf("Search(%q) = %+v", q, res)
		}
	}
}

func TestSearchRankingAndSemantics(t *testing.T) {
	idx := New()
	t0 := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	mustApply(t, idx,
		pageMeta("page-title1", "title-page", "Go Programming", 1, authorA, t0, nil),
		doc(paragraph("block-1", "Learn go quickly.")),
	)
	mustApply(t, idx,
		pageMeta("page-body01", "body-page", "Cooking", 1, authorA, t0.Add(time.Minute), nil),
		doc(paragraph("block-2", "go go go go go go go go go go")),
	)
	mustApply(t, idx,
		pageMeta("page-tag001", "tag-page", "Misc", 1, authorA, t0.Add(2*time.Minute), []string{"golang", "Go-tag"}),
		doc(paragraph("block-3", "Something else.")),
	)
	mustApply(t, idx,
		pageMeta("page-uni001", "unicode-page", "Unicode Żółw", 1, authorA, t0.Add(3*time.Minute), nil),
		doc(paragraph("block-4", "Żółw spaceruje po łące. Zażółć gęślą jaźń.")),
	)
	mustApply(t, idx,
		pageMeta("page-mix001", "mixed-page", "Mixed", 1, authorA, t0.Add(4*time.Minute), nil),
		doc(
			paragraph("block-5", "Alpha content"),
			model.Block{ID: "block-6", Type: model.BlockBulletList, Items: [][]model.Inline{
				{{Kind: model.InlineText, Text: "Beta item"}},
			}},
			model.Block{ID: "block-7", Type: model.BlockCodeBlock, Language: "go", Code: "gammaFunc()"},
		),
	)

	t.Run("title outranks capped content frequency", func(t *testing.T) {
		res := idx.Search("go", 10)
		if len(res) < 2 {
			t.Fatalf("expected at least 2 results, got %+v", res)
		}
		if res[0].PageID != "page-title1" {
			t.Fatalf("title match should rank first: %+v", res)
		}
		if res[0].Score <= res[1].Score {
			t.Fatalf("expected strictly higher score for title hit: %+v", res)
		}
	})

	t.Run("case insensitive unicode", func(t *testing.T) {
		for _, q := range []string{"ŻÓŁW", "żółw", "Zażółć"} {
			res := idx.Search(q, 10)
			if len(res) != 1 || res[0].PageID != "page-uni001" {
				t.Fatalf("Search(%q) = %+v", q, res)
			}
		}
	})

	t.Run("AND semantics and list/code content", func(t *testing.T) {
		res := idx.Search("go programming", 10)
		if len(res) != 1 || res[0].PageID != "page-title1" {
			t.Fatalf("AND query = %+v", res)
		}
		if res := idx.Search("go nonexistent", 10); len(res) != 0 {
			t.Fatalf("impossible AND query returned %+v", res)
		}
		for _, q := range []string{"beta item", "gammafunc"} {
			res := idx.Search(q, 10)
			if len(res) != 1 || res[0].PageID != "page-mix001" {
				t.Fatalf("Search(%q) = %+v", q, res)
			}
		}
	})

	t.Run("empty query and limit", func(t *testing.T) {
		if res := idx.Search("", 10); len(res) != 0 {
			t.Fatalf("empty query returned %+v", res)
		}
		if res := idx.Search("   !!! --- ", 10); len(res) != 0 {
			t.Fatalf("token-less query returned %+v", res)
		}
		res := idx.Search("go", 1)
		if len(res) != 1 || res[0].PageID != "page-title1" {
			t.Fatalf("limited search = %+v", res)
		}
		if res := idx.Search("go", -1); len(res) < 2 {
			t.Fatalf("negative limit should return all results: %+v", res)
		}
	})

	t.Run("stable tie-break by path", func(t *testing.T) {
		// Both pages have the same single title token and no other matches.
		mustApply(t, idx,
			pageMeta("page-tie002", "z-tie", "SameWord", 1, authorA, t0, nil),
			doc(paragraph("block-8", "unrelated")),
		)
		mustApply(t, idx,
			pageMeta("page-tie001", "a-tie", "SameWord", 1, authorA, t0, nil),
			doc(paragraph("block-9", "unrelated")),
		)
		res := idx.Search("sameword", 10)
		if len(res) != 2 || res[0].Path != "a-tie" || res[1].Path != "z-tie" {
			t.Fatalf("tie order = %+v", res)
		}
	})
}

func TestExcerptLengthInRunes(t *testing.T) {
	idx := New()
	long := strings.Repeat("ąę", 300) // 600 runes
	mustApply(t, idx,
		pageMeta("page-long01", "long", "Long", 1, authorA, time.Now().UTC(), nil),
		doc(paragraph("block-1", long)),
	)
	rec, ok := idx.GetByPath("long")
	if !ok {
		t.Fatal("page not found")
	}
	if n := utf8.RuneCountInString(rec.Excerpt); n > maxExcerptRunes || n < 100 {
		t.Fatalf("excerpt rune length = %d, want <= %d and reasonable", n, maxExcerptRunes)
	}
	if !strings.HasSuffix(rec.Excerpt, "…") {
		t.Fatalf("expected truncated excerpt to end with ellipsis: %q", rec.Excerpt)
	}
}

func TestBacklinksUpdateRenameAndRemoval(t *testing.T) {
	idx := New()
	t0 := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

	meta := pageMeta("page-a00001", "page-a", "A page", 1, authorA, t0, nil)
	mustApply(t, idx, meta, doc(
		wikiBlock("block-1", "b"),
		model.Block{ID: "block-2", Type: model.BlockParagraph, Inlines: []model.Inline{
			{Kind: model.InlineLink, Text: "C", Href: "/c"},
		}},
	))
	if got := idx.Outgoing("page-a"); len(got) != 2 || got[0] != "b" || got[1] != "c" {
		t.Fatalf("Outgoing = %v", got)
	}
	if bl := idx.Backlinks("b"); len(bl) != 1 || bl[0].PageID != "page-a00001" {
		t.Fatalf("Backlinks(b) = %+v", bl)
	}
	if bl := idx.Backlinks("c"); len(bl) != 1 || bl[0].PageID != "page-a00001" {
		t.Fatalf("Backlinks(c) = %+v", bl)
	}

	// Update: remove link to b, keep c, change title.
	meta.PublishedRevision = 2
	meta.Title = "A renamed"
	meta.UpdatedAt = t0.Add(time.Hour)
	mustApply(t, idx, meta, doc(
		model.Block{ID: "block-2", Type: model.BlockParagraph, Inlines: []model.Inline{
			{Kind: model.InlineLink, Text: "C", Href: "/c"},
		}},
	))
	if bl := idx.Backlinks("b"); len(bl) != 0 {
		t.Fatalf("removed link still in Backlinks(b): %+v", bl)
	}
	if bl := idx.Backlinks("c"); len(bl) != 1 || bl[0].Title != "A renamed" {
		t.Fatalf("Backlinks(c) after title change = %+v", bl)
	}

	// Change path: backlinks must point at the new path and old path disappears.
	meta.PublishedRevision = 3
	meta.Path = "page-a-new"
	meta.UpdatedAt = t0.Add(2 * time.Hour)
	mustApply(t, idx, meta, doc(
		wikiBlock("block-3", "b"),
		wikiBlock("block-4", "missing/target"),
	))
	if _, ok := idx.GetByPath("page-a"); ok {
		t.Fatal("old path still resolves")
	}
	if _, ok := idx.GetByPath("page-a-new"); !ok {
		t.Fatal("new path does not resolve")
	}
	if got := idx.Outgoing("page-a"); got != nil {
		t.Fatalf("Outgoing(old path) = %v, want nil", got)
	}
	if got := idx.Outgoing("page-a-new"); len(got) != 2 || got[0] != "b" || got[1] != "missing/target" {
		t.Fatalf("Outgoing(new path) = %v", got)
	}
	if bl := idx.Backlinks("c"); len(bl) != 0 {
		t.Fatalf("Backlinks(c) should be empty after removing link: %+v", bl)
	}
	if bl := idx.Backlinks("b"); len(bl) != 1 || bl[0].Path != "page-a-new" {
		t.Fatalf("Backlinks(b) = %+v", bl)
	}
	if bl := idx.Backlinks("missing/target"); len(bl) != 1 || bl[0].Path != "page-a-new" {
		t.Fatalf("Backlinks(missing/target) = %+v", bl)
	}

	// Multiple pages linking to the same target are sorted by path.
	mustApply(t, idx,
		pageMeta("page-z00001", "zzz", "Z", 1, authorA, t0, nil),
		doc(wikiBlock("block-5", "b")),
	)
	bl := idx.Backlinks("b")
	if len(bl) != 2 || bl[0].Path != "page-a-new" || bl[1].Path != "zzz" {
		t.Fatalf("Backlinks(b) multiple = %+v", bl)
	}
}

func TestApplyRevisionValidationAndAtomicity(t *testing.T) {
	idx := New()
	t0 := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)

	meta1 := pageMeta("page-one001", "one", "One", 1, authorA, t0, nil,
		blockMeta("block-1", model.BlockParagraph, authorA, t0))
	mustApply(t, idx, meta1, doc(paragraph("block-1", "One content [[two]]")))

	// Page ID required.
	if err := idx.ApplyRevision(model.PageMeta{Path: "new", PublishedRevision: 1}, doc()); err == nil {
		t.Fatal("expected error for empty page id")
	}
	// Invalid path.
	if err := idx.ApplyRevision(pageMeta("page-bad001", "/bad/", "Bad", 1, authorA, t0, nil), doc()); err == nil {
		t.Fatal("expected error for invalid path")
	}
	// Negative revision.
	if err := idx.ApplyRevision(pageMeta("page-bad002", "bad-rev", "Bad", -1, authorA, t0, nil), doc()); err == nil {
		t.Fatal("expected error for negative revision")
	}
	// Duplicate block IDs.
	if err := idx.ApplyRevision(pageMeta("page-bad003", "dup-block", "Bad", 1, authorA, t0, nil),
		doc(paragraph("block-1", "x"), paragraph("block-1", "y"))); err == nil {
		t.Fatal("expected error for duplicate block ids")
	}
	// Path conflict with another page.
	conflict := pageMeta("page-two001", "one", "Conflict", 1, authorB, t0, nil,
		blockMeta("block-2", model.BlockParagraph, authorB, t0))
	err := idx.ApplyRevision(conflict, doc(paragraph("block-2", "Two content")))
	if !errors.Is(err, ErrPathConflict) {
		t.Fatalf("expected ErrPathConflict, got %v", err)
	}
	if idx.PageCount() != 1 {
		t.Fatalf("PageCount after failed conflict = %d, want 1", idx.PageCount())
	}
	if got := idx.AuthorStats(authorB); got != (AuthorStats{AuthorID: authorB}) {
		t.Fatalf("failed ApplyRevision mutated author stats: %+v", got)
	}
	if bl := idx.Backlinks("one"); len(bl) != 0 {
		t.Fatalf("failed ApplyRevision mutated backlinks: %+v", bl)
	}

	// Path change conflicting with another page must not mutate the page.
	mustApply(t, idx,
		pageMeta("page-two001", "two", "Two", 1, authorB, t0, nil,
			blockMeta("block-2", model.BlockParagraph, authorB, t0)),
		doc(paragraph("block-2", "Two content")),
	)
	badUpdate := pageMeta("page-two001", "one", "Two renamed", 2, authorB, t0.Add(time.Hour), nil,
		blockMeta("block-2", model.BlockParagraph, authorB, t0))
	if err := idx.ApplyRevision(badUpdate, doc(paragraph("block-2", "Changed"))); !errors.Is(err, ErrPathConflict) {
		t.Fatalf("expected ErrPathConflict, got %v", err)
	}
	if rec, ok := idx.GetByPath("two"); !ok || rec.Title != "Two" || rec.Revision != 1 {
		t.Fatalf("page mutated after failed path change: %+v, %v", rec, ok)
	}
	if got := idx.AuthorStats(authorB); got.PublishedChanges != 1 || got.UniqueEditedBlocks != 1 {
		t.Fatalf("stats mutated after failed path change: %+v", got)
	}
}

func TestAuthorStatsLifecycle(t *testing.T) {
	idx := New()
	t0 := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	const pageID = "page-stats1"

	// Revision 1: author A creates two substantive blocks.
	meta := pageMeta(pageID, "stats", "Stats", 1, authorA, t0, nil,
		blockMeta("block-1", model.BlockParagraph, authorA, t0),
		blockMeta("block-2", model.BlockParagraph, authorA, t0),
	)
	mustApply(t, idx, meta, doc(
		paragraph("block-1", "Hello"),
		paragraph("block-2", "World"),
	))
	gotA := idx.AuthorStats(authorA)
	if gotA != (AuthorStats{AuthorID: authorA, CreatedBlocks: 2, UniqueEditedBlocks: 2, PublishedChanges: 2, CurrentBlocks: 2}) {
		t.Fatalf("after rev1 A = %+v", gotA)
	}

	// Revision 2: A edits block-1 again and creates block-3.
	meta.PublishedRevision = 2
	meta.UpdatedAt = t0.Add(time.Hour)
	meta.Blocks = []model.BlockMeta{
		blockMeta("block-1", model.BlockParagraph, authorA, t0),
		blockMeta("block-2", model.BlockParagraph, authorA, t0),
		blockMeta("block-3", model.BlockParagraph, authorA, meta.UpdatedAt),
	}
	mustApply(t, idx, meta, doc(
		paragraph("block-1", "Hello again"),
		paragraph("block-2", "World"),
		paragraph("block-3", "New block"),
	))
	gotA = idx.AuthorStats(authorA)
	// b1 changed -> unique already counted; b3 new -> created++ and unique++.
	if gotA.CreatedBlocks != 3 || gotA.UniqueEditedBlocks != 3 || gotA.PublishedChanges != 4 || gotA.CurrentBlocks != 3 {
		t.Fatalf("after rev2 A = %+v", gotA)
	}

	// Revision 3: author B edits existing block-2.
	meta.PublishedRevision = 3
	meta.UpdatedBy = authorB
	meta.UpdatedAt = t0.Add(2 * time.Hour)
	meta.Blocks = []model.BlockMeta{
		blockMeta("block-1", model.BlockParagraph, authorA, t0),
		blockMeta("block-2", model.BlockParagraph, authorA, t0),
		blockMeta("block-3", model.BlockParagraph, authorA, meta.UpdatedAt),
	}
	mustApply(t, idx, meta, doc(
		paragraph("block-1", "Hello again"),
		paragraph("block-2", "World edited by B"),
		paragraph("block-3", "New block"),
	))
	gotB := idx.AuthorStats(authorB)
	if gotB != (AuthorStats{AuthorID: authorB, CreatedBlocks: 0, UniqueEditedBlocks: 1, PublishedChanges: 1, CurrentBlocks: 0}) {
		t.Fatalf("after rev3 B = %+v", gotB)
	}
	gotA = idx.AuthorStats(authorA)
	if gotA.CurrentBlocks != 3 || gotA.CreatedBlocks != 3 {
		t.Fatalf("after rev3 A = %+v", gotA)
	}

	// Revision 4: B deletes block-2. History remains, current blocks decrease.
	meta.PublishedRevision = 4
	meta.UpdatedAt = t0.Add(3 * time.Hour)
	meta.Blocks = []model.BlockMeta{
		blockMeta("block-1", model.BlockParagraph, authorA, t0),
		blockMeta("block-3", model.BlockParagraph, authorA, t0),
	}
	mustApply(t, idx, meta, doc(
		paragraph("block-1", "Hello again"),
		paragraph("block-3", "New block"),
	))
	gotB = idx.AuthorStats(authorB)
	if gotB.PublishedChanges != 2 || gotB.UniqueEditedBlocks != 1 || gotB.CreatedBlocks != 0 {
		t.Fatalf("after deletion B = %+v", gotB)
	}
	gotA = idx.AuthorStats(authorA)
	if gotA.CurrentBlocks != 2 || gotA.CreatedBlocks != 3 || gotA.UniqueEditedBlocks != 3 || gotA.PublishedChanges != 4 {
		t.Fatalf("after deletion A = %+v", gotA)
	}

	// Revision 5: B restores block-2. No new CreatedBlocks, but a new change.
	meta.PublishedRevision = 5
	meta.UpdatedAt = t0.Add(4 * time.Hour)
	meta.Blocks = []model.BlockMeta{
		blockMeta("block-1", model.BlockParagraph, authorA, t0),
		blockMeta("block-2", model.BlockParagraph, authorA, t0),
		blockMeta("block-3", model.BlockParagraph, authorA, t0),
	}
	mustApply(t, idx, meta, doc(
		paragraph("block-1", "Hello again"),
		paragraph("block-2", "World edited by B"),
		paragraph("block-3", "New block"),
	))
	gotB = idx.AuthorStats(authorB)
	if gotB.CreatedBlocks != 0 || gotB.PublishedChanges != 3 || gotB.UniqueEditedBlocks != 1 {
		t.Fatalf("after restore B = %+v", gotB)
	}
	gotA = idx.AuthorStats(authorA)
	if gotA.CreatedBlocks != 3 || gotA.CurrentBlocks != 3 {
		t.Fatalf("after restore A = %+v", gotA)
	}

	// Revision 6: B edits the same block again: changes grows, unique stays.
	meta.PublishedRevision = 6
	meta.UpdatedAt = t0.Add(5 * time.Hour)
	mustApply(t, idx, meta, doc(
		paragraph("block-1", "Hello again"),
		paragraph("block-2", "World edited twice by B"),
		paragraph("block-3", "New block"),
	))
	gotB = idx.AuthorStats(authorB)
	if gotB.PublishedChanges != 4 || gotB.UniqueEditedBlocks != 1 || gotB.CreatedBlocks != 0 {
		t.Fatalf("after repeated edit B = %+v", gotB)
	}

	// Revision 7: author C edits the same block: separate unique contribution.
	meta.PublishedRevision = 7
	meta.UpdatedBy = authorC
	meta.UpdatedAt = t0.Add(6 * time.Hour)
	mustApply(t, idx, meta, doc(
		paragraph("block-1", "Hello again"),
		paragraph("block-2", "World edited by C"),
		paragraph("block-3", "New block"),
	))
	gotC := idx.AuthorStats(authorC)
	if gotC != (AuthorStats{AuthorID: authorC, CreatedBlocks: 0, UniqueEditedBlocks: 1, PublishedChanges: 1, CurrentBlocks: 0}) {
		t.Fatalf("after C edit = %+v", gotC)
	}
	if gotB.PublishedChanges = idx.AuthorStats(authorB).PublishedChanges; gotB.PublishedChanges != 4 {
		t.Fatalf("B stats changed by C edit: %+v", gotB)
	}

	// Unknown author returns a zero value with AuthorID.
	if got := idx.AuthorStats("author-unknown"); got != (AuthorStats{AuthorID: "author-unknown"}) {
		t.Fatalf("unknown author = %+v", got)
	}

	all := idx.AllAuthorStats()
	if len(all) != 3 {
		t.Fatalf("AllAuthorStats len = %d, want 3: %+v", len(all), all)
	}
	if all[authorA].CreatedBlocks != 3 || all[authorB].PublishedChanges != 4 || all[authorC].UniqueEditedBlocks != 1 {
		t.Fatalf("AllAuthorStats = %+v", all)
	}
}

func TestAuthorStatsUniqueKeyPerPage(t *testing.T) {
	idx := New()
	t0 := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

	for i, pid := range []string{"page-key001", "page-key002"} {
		path := []string{"key-one", "key-two"}[i]
		mustApply(t, idx,
			pageMeta(pid, path, "Key", 1, authorA, t0, nil,
				blockMeta("block-1", model.BlockParagraph, authorA, t0)),
			doc(paragraph("block-1", "Same block id on different page")),
		)
	}
	got := idx.AuthorStats(authorA)
	if got.CreatedBlocks != 2 || got.UniqueEditedBlocks != 2 || got.CurrentBlocks != 2 {
		t.Fatalf("unique blocks must be keyed by pageID+blockID: %+v", got)
	}
}

func TestAuthorStatsSkipEmptyAndFallbackCreator(t *testing.T) {
	idx := New()
	t0 := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	const pageID = "page-empty1"

	// Revision 1: one substantive block plus one empty paragraph.
	meta := pageMeta(pageID, "empty-test", "Empty", 1, authorA, t0, nil,
		blockMeta("block-1", model.BlockParagraph, authorA, t0),
		blockMeta("block-2", model.BlockParagraph, authorA, t0),
	)
	mustApply(t, idx, meta, doc(
		paragraph("block-1", "Real content"),
		model.Block{ID: "block-2", Type: model.BlockParagraph},
	))
	gotA := idx.AuthorStats(authorA)
	if gotA.CreatedBlocks != 1 || gotA.PublishedChanges != 1 || gotA.UniqueEditedBlocks != 1 {
		t.Fatalf("empty paragraph should be skipped: %+v", gotA)
	}

	// Revision 2: B adds an empty paragraph and changes nothing substantive.
	meta.PublishedRevision = 2
	meta.UpdatedBy = authorB
	meta.UpdatedAt = t0.Add(time.Hour)
	meta.Blocks = []model.BlockMeta{
		blockMeta("block-1", model.BlockParagraph, authorA, t0),
		blockMeta("block-2", model.BlockParagraph, authorA, t0),
		blockMeta("block-3", model.BlockParagraph, authorB, meta.UpdatedAt),
	}
	mustApply(t, idx, meta, doc(
		paragraph("block-1", "Real content"),
		model.Block{ID: "block-2", Type: model.BlockParagraph},
		model.Block{ID: "block-3", Type: model.BlockParagraph, Inlines: []model.Inline{{Kind: model.InlineText, Text: "   "}}},
	))
	if got := idx.AuthorStats(authorB); got.PublishedChanges != 0 || got.CreatedBlocks != 0 || got.UniqueEditedBlocks != 0 {
		t.Fatalf("empty changes counted for B: %+v", got)
	}

	// Revision 3: block created without metadata created_by falls back to UpdatedBy.
	meta.PublishedRevision = 3
	meta.UpdatedBy = authorC
	meta.UpdatedAt = t0.Add(2 * time.Hour)
	meta.Blocks = []model.BlockMeta{
		blockMeta("block-1", model.BlockParagraph, authorA, t0),
		{ID: "block-4", Type: model.BlockParagraph},
	}
	mustApply(t, idx, meta, doc(
		paragraph("block-1", "Real content"),
		paragraph("block-4", "Block without metadata"),
	))
	gotC := idx.AuthorStats(authorC)
	if gotC.CreatedBlocks != 1 || gotC.PublishedChanges != 1 || gotC.UniqueEditedBlocks != 1 || gotC.CurrentBlocks != 1 {
		t.Fatalf("fallback creator stats = %+v", gotC)
	}
	// Deleting the empty block-2 and empty block-3 must not affect stats.
	gotA = idx.AuthorStats(authorA)
	if gotA.CreatedBlocks != 1 || gotA.CurrentBlocks != 1 {
		t.Fatalf("A stats after removals = %+v", gotA)
	}
}

func TestAuthorStatsIdempotentDuplicateRevision(t *testing.T) {
	idx := New()
	t0 := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	const pageID = "page-idem01"

	rev1 := pageMeta(pageID, "idem", "Idem", 1, authorA, t0, nil,
		blockMeta("block-1", model.BlockParagraph, authorA, t0))
	mustApply(t, idx, rev1, doc(paragraph("block-1", "Initial")))

	rev2 := pageMeta(pageID, "idem", "Idem 2", 2, authorB, t0.Add(time.Hour), nil,
		blockMeta("block-1", model.BlockParagraph, authorA, t0),
		blockMeta("block-2", model.BlockParagraph, authorB, t0.Add(time.Hour)))
	mustApply(t, idx, rev2, doc(
		paragraph("block-1", "Edited"),
		paragraph("block-2", "Created by B"),
	))
	wantA := idx.AuthorStats(authorA)
	wantB := idx.AuthorStats(authorB)
	wantRec, _ := idx.GetByID(pageID)

	// Exact duplicate of revision 2 must be ignored.
	mustApply(t, idx, rev2, doc(
		paragraph("block-1", "Edited"),
		paragraph("block-2", "Created by B"),
	))
	if gotA, gotB := idx.AuthorStats(authorA), idx.AuthorStats(authorB); gotA != wantA || gotB != wantB {
		t.Fatalf("duplicate revision changed stats: A %+v -> %+v, B %+v -> %+v", wantA, gotA, wantB, gotB)
	}

	// Stale revision 1 must also be ignored, even with different content.
	mustApply(t, idx, rev1, doc(paragraph("block-1", "Something stale")))
	if gotB := idx.AuthorStats(authorB); gotB != wantB {
		t.Fatalf("stale revision changed stats: %+v -> %+v", wantB, gotB)
	}
	gotRec, _ := idx.GetByID(pageID)
	if gotRec.Revision != wantRec.Revision || gotRec.Title != wantRec.Title || gotRec.Excerpt != wantRec.Excerpt {
		t.Fatalf("stale revision changed record: %+v vs %+v", gotRec, wantRec)
	}
	if idx.PageCount() != 1 {
		t.Fatalf("PageCount = %d, want 1", idx.PageCount())
	}
}

func TestAuthorStatsRestoreBySameAuthorDoesNotDoubleCreate(t *testing.T) {
	idx := New()
	t0 := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	const pageID = "page-rest01"

	base := pageMeta(pageID, "restore-page", "Restore", 1, authorA, t0, nil,
		blockMeta("block-1", model.BlockParagraph, authorA, t0),
		blockMeta("block-2", model.BlockParagraph, authorA, t0))
	mustApply(t, idx, base, doc(
		paragraph("block-1", "Keep"),
		paragraph("block-2", "Remove me"),
	))
	// Delete block-2 by A.
	del := pageMeta(pageID, "restore-page", "Restore", 2, authorA, t0.Add(time.Hour), nil,
		blockMeta("block-1", model.BlockParagraph, authorA, t0))
	mustApply(t, idx, del, doc(paragraph("block-1", "Keep")))
	// Restore block-2 by A.
	restore := pageMeta(pageID, "restore-page", "Restore", 3, authorA, t0.Add(2*time.Hour), nil,
		blockMeta("block-1", model.BlockParagraph, authorA, t0),
		blockMeta("block-2", model.BlockParagraph, authorA, t0))
	mustApply(t, idx, restore, doc(
		paragraph("block-1", "Keep"),
		paragraph("block-2", "Remove me"),
	))
	got := idx.AuthorStats(authorA)
	// Created: 2 (block-2 not created again). Changes: create 2 + delete 1 + restore 1 = 4.
	// Unique: block-1, block-2 = 2. Current: 2.
	if got.CreatedBlocks != 2 || got.PublishedChanges != 4 || got.UniqueEditedBlocks != 2 || got.CurrentBlocks != 2 {
		t.Fatalf("same-author restore stats = %+v", got)
	}
}

func TestBroken(t *testing.T) {
	idx := New()
	idx.SetBroken("bad/one", "corrupt page.json")
	idx.SetBroken("bad/two", "missing page.md")
	got := idx.Broken()
	if len(got) != 2 || got["bad/one"] != "corrupt page.json" || got["bad/two"] != "missing page.md" {
		t.Fatalf("Broken() = %v", got)
	}
	// Returned map is a copy.
	got["bad/one"] = "mutated"
	delete(got, "bad/two")
	again := idx.Broken()
	if len(again) != 2 || again["bad/one"] != "corrupt page.json" || again["bad/two"] != "missing page.md" {
		t.Fatalf("Broken() was mutated through returned map: %v", again)
	}
	if idx.PageCount() != 0 {
		t.Fatalf("broken entries should not create pages")
	}
}

func TestExportProducesFourValidJSONDocuments(t *testing.T) {
	empty := New()
	if export, err := empty.Export(); err != nil {
		t.Fatalf("empty Export: %v", err)
	} else {
		for _, name := range []string{"pages.json", "search.json", "backlinks.json", "authors.json"} {
			if !json.Valid(export[name]) {
				t.Fatalf("empty export %s is not valid JSON: %s", name, export[name])
			}
		}
	}

	idx := New()
	t0 := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	mustApply(t, idx,
		pageMeta("page-exp001", "export-a", "Export A", 1, authorA, t0, []string{"tag"},
			blockMeta("block-1", model.BlockParagraph, authorA, t0)),
		doc(wikiBlock("block-1", "export-b")),
	)
	mustApply(t, idx,
		pageMeta("page-exp002", "export-b", "Export B", 1, authorB, t0.Add(time.Hour), nil,
			blockMeta("block-2", model.BlockParagraph, authorB, t0)),
		doc(paragraph("block-2", "Target content")),
	)

	export, err := idx.Export()
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	wantKeys := []string{"pages.json", "search.json", "backlinks.json", "authors.json"}
	if len(export) != len(wantKeys) {
		t.Fatalf("Export keys = %d, want %d", len(export), len(wantKeys))
	}
	for _, name := range wantKeys {
		data, ok := export[name]
		if !ok {
			t.Fatalf("missing export key %s", name)
		}
		if !json.Valid(data) {
			t.Fatalf("%s is not valid JSON: %s", name, data)
		}
		if !json.Valid(data) || len(data) == 0 {
			t.Fatalf("%s is empty", name)
		}
	}

	var pages struct {
		PageCount int           `json:"page_count"`
		Pages     []*PageRecord `json:"pages"`
	}
	if err := json.Unmarshal(export["pages.json"], &pages); err != nil {
		t.Fatalf("decode pages.json: %v", err)
	}
	if pages.PageCount != 2 || len(pages.Pages) != 2 || pages.Pages[0].Path != "export-a" {
		t.Fatalf("pages.json unexpected: %+v", pages)
	}

	var search struct {
		Terms map[string][]string `json:"terms"`
	}
	if err := json.Unmarshal(export["search.json"], &search); err != nil {
		t.Fatalf("decode search.json: %v", err)
	}
	if paths := search.Terms["target"]; len(paths) != 1 || paths[0] != "export-b" {
		t.Fatalf("search.json terms unexpected: %v", search.Terms)
	}

	var backlinks struct {
		Backlinks map[string][]Backlink `json:"backlinks"`
	}
	if err := json.Unmarshal(export["backlinks.json"], &backlinks); err != nil {
		t.Fatalf("decode backlinks.json: %v", err)
	}
	if list := backlinks.Backlinks["export-b"]; len(list) != 1 || list[0].PageID != "page-exp001" {
		t.Fatalf("backlinks.json unexpected: %+v", backlinks)
	}

	var authors struct {
		Authors map[string]AuthorStats `json:"authors"`
	}
	if err := json.Unmarshal(export["authors.json"], &authors); err != nil {
		t.Fatalf("decode authors.json: %v", err)
	}
	if authors.Authors[authorA].CreatedBlocks != 1 || authors.Authors[authorB].CreatedBlocks != 1 {
		t.Fatalf("authors.json unexpected: %+v", authors)
	}
}

func TestRandomAndReturnedCopies(t *testing.T) {
	idx := New()
	if got := idx.Random(rand.New(rand.NewSource(1))); got != nil {
		t.Fatalf("Random on empty index = %+v", got)
	}
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for i, path := range []string{"rnd-a", "rnd-b", "rnd-c"} {
		pid := []string{"page-rnd001", "page-rnd002", "page-rnd003"}[i]
		meta := pageMeta(pid, path, "Random "+path, 1, authorA, t0.Add(time.Duration(i)*time.Minute),
			[]string{"t"}, blockMeta("block-1", model.BlockParagraph, authorA, t0))
		mustApply(t, idx, meta, doc(paragraph("block-1", "body "+path)))
	}

	// Same seed yields the same deterministic selection sequence.
	if got := idx.Random(rand.New(rand.NewSource(42))); got.Path != idx.Random(rand.New(rand.NewSource(42))).Path {
		t.Fatal("Random is not deterministic for equal seeds")
	}
	for i := 0; i < 20; i++ {
		if got := idx.Random(rand.New(rand.NewSource(int64(i)))); got == nil {
			t.Fatal("Random returned nil with pages present")
		}
	}
	if got := idx.Random(nil); got == nil {
		t.Fatal("Random(nil) returned nil with pages present")
	}

	// Returned records and slices are copies.
	rec, _ := idx.GetByPath("rnd-a")
	rec.Title = "Mutated"
	rec.Tags[0] = "mutated"
	rec.Outgoing = append(rec.Outgoing, "evil")
	rec.Blocks[0].CreatedBy = "mutated"
	again, _ := idx.GetByPath("rnd-a")
	if again.Title != "Random rnd-a" || again.Tags[0] != "t" || len(again.Outgoing) != 0 || again.Blocks[0].CreatedBy != authorA {
		t.Fatalf("internal record mutated through returned copy: %+v", again)
	}
	all := idx.All()
	all[0].Title = "Mutated all"
	if recAgain, _ := idx.GetByPath(all[0].Path); recAgain.Title == "Mutated all" {
		t.Fatal("All returned internal pointer")
	}
	recent := idx.Recent(0)
	recent[0].Title = "Mutated recent"
	if recAgain, _ := idx.GetByPath(recent[0].Path); recAgain.Title == "Mutated recent" {
		t.Fatal("Recent returned internal pointer")
	}
}

func TestConcurrentAccess(t *testing.T) {
	idx := New()
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	mustApply(t, idx,
		pageMeta("page-base01", "base", "Base", 1, authorA, t0, nil,
			blockMeta("block-0", model.BlockParagraph, authorA, t0)),
		doc(paragraph("block-0", "Base content links [[shared]]")),
	)

	const workers = 8
	const revisions = 5
	var wg sync.WaitGroup
	errCh := make(chan error, workers)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			pid := "page-worker" + string(rune('a'+w))
			path := "worker-" + string(rune('a'+w))
			for rev := 1; rev <= revisions; rev++ {
				at := t0.Add(time.Duration(rev) * time.Minute)
				meta := pageMeta(pid, path, "Worker", rev, authorA, at, []string{"concurrent"},
					blockMeta("block-0", model.BlockParagraph, authorA, at),
					blockMeta("block-1", model.BlockParagraph, authorA, at))
				document := doc(
					paragraph("block-0", "content rev "+string(rune('0'+rev))+" links [[shared]] [[base]]"),
					paragraph("block-1", "extra concurrent text"),
				)
				if err := idx.ApplyRevision(meta, document); err != nil {
					errCh <- err
					return
				}
				_, _ = idx.GetByPath(path)
				_, _ = idx.GetByID(pid)
				_ = idx.Search("concurrent", 10)
				_ = idx.Backlinks("shared")
				_ = idx.Outgoing(path)
				_ = idx.Recent(3)
				_ = idx.All()
				_ = idx.AuthorStats(authorA)
				_ = idx.AllAuthorStats()
				_ = idx.PageCount()
				_ = idx.Broken()
				_ = idx.Random(rand.New(rand.NewSource(int64(w*10 + rev))))
				if _, err := idx.Export(); err != nil {
					errCh <- err
					return
				}
			}
		}(w)
	}

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_ = idx.Search("base", 5)
				_ = idx.Backlinks("base")
				_ = idx.Recent(5)
				_ = idx.All()
				if _, err := idx.Export(); err != nil {
					errCh <- err
					return
				}
				idx.SetBroken("broken-"+string(rune('a'+j%3)), "msg")
				_ = idx.Broken()
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent ApplyRevision failed: %v", err)
	}
	if got := idx.PageCount(); got != 1+workers {
		t.Fatalf("PageCount = %d, want %d", got, 1+workers)
	}
}
