// Package index maintains rebuildable in-memory indexes over published page
// revisions: page metadata, full-text search tokens, backlinks, and author
// contribution statistics.
//
// Indexes are not the source of truth. They are built at startup by calling
// ApplyRevision for each published revision in ascending revision order and
// updated after each publish or restore. Removing any exported cache files must
// never lose data: the index can always be rebuilt from the immutable revision
// snapshots on disk.
//
// All exported methods are safe for concurrent use. Returned records and slices
// are copies and may be freely modified by callers.
package index

import (
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"sync"
	"time"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/markdown"
	"github.com/worotyns/mobiki/internal/model"
)

// ErrPathConflict is returned by ApplyRevision when a page tries to claim a
// path already owned by a different page ID.
var ErrPathConflict = errors.New("index: page path conflict")

// PageRecord is the in-memory representation of a page's latest published
// revision. It intentionally keeps only metadata, block metadata, links and a
// short plain-text excerpt rather than the full page content.
type PageRecord struct {
	PageID    string            `json:"page_id"`
	Path      string            `json:"path"`
	Title     string            `json:"title"`
	Tags      []string          `json:"tags"`
	Revision  int               `json:"revision"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
	CreatedBy string            `json:"created_by"`
	UpdatedBy string            `json:"updated_by"`
	Blocks    []model.BlockMeta `json:"blocks"`
	// Outgoing holds unique sorted normalized paths of pages linked from this page.
	Outgoing []string `json:"outgoing"`
	// Excerpt is a short plain-text fragment of the page content.
	Excerpt string `json:"excerpt"`
}

// SearchResult is a single ranked search hit.
type SearchResult struct {
	PageID  string `json:"page_id"`
	Path    string `json:"path"`
	Title   string `json:"title"`
	Excerpt string `json:"excerpt"`
	Score   int    `json:"score"`
}

// Backlink identifies a page that links to a target path.
type Backlink struct {
	PageID string `json:"page_id"`
	Path   string `json:"path"`
	Title  string `json:"title"`
}

// AuthorStats holds published contribution statistics for one author.
type AuthorStats struct {
	AuthorID           string `json:"author_id"`
	CreatedBlocks      int    `json:"created_blocks"`
	UniqueEditedBlocks int    `json:"unique_edited_blocks"`
	PublishedChanges   int    `json:"published_changes"`
	// CurrentBlocks counts blocks in the latest revisions whose created_by is
	// the author. Deleted blocks are not included.
	CurrentBlocks int `json:"current_blocks"`
}

// PageStats is a compact per-page statistics view, suitable for export.
type PageStats struct {
	PageID    string    `json:"page_id"`
	Path      string    `json:"path"`
	Title     string    `json:"title"`
	Revision  int       `json:"revision"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Index is the thread-safe in-memory index.
type Index struct {
	mu sync.RWMutex

	pages          map[string]*pageEntry // pageID -> page
	pathToID       map[string]string     // normalized path -> pageID
	backlinks      map[string]map[string]struct{}
	searchPostings map[string]map[string]int // token -> pageID -> token weight
	authors        map[string]*authorState
	broken         map[string]string
}

type blockState struct {
	hash        string
	typ         string
	substantive bool
}

type pageEntry struct {
	record          PageRecord
	terms           map[string]int // token -> weight for this page
	blocks          map[string]blockState
	seen            map[string]struct{} // every block ID ever seen on this page
	currentCreators map[string]int      // resolved created_by counts for latest blocks
}

type authorState struct {
	createdBlocks    int
	publishedChanges int
	edited           map[string]struct{} // pageID + "\x00" + blockID
	currentBlocks    int
}

// New returns an initialized, empty Index.
func New() *Index {
	return &Index{
		pages:          make(map[string]*pageEntry),
		pathToID:       make(map[string]string),
		backlinks:      make(map[string]map[string]struct{}),
		searchPostings: make(map[string]map[string]int),
		authors:        make(map[string]*authorState),
		broken:         make(map[string]string),
	}
}

func (idx *Index) ensureMapsLocked() {
	if idx.pages == nil {
		idx.pages = make(map[string]*pageEntry)
	}
	if idx.pathToID == nil {
		idx.pathToID = make(map[string]string)
	}
	if idx.backlinks == nil {
		idx.backlinks = make(map[string]map[string]struct{})
	}
	if idx.searchPostings == nil {
		idx.searchPostings = make(map[string]map[string]int)
	}
	if idx.authors == nil {
		idx.authors = make(map[string]*authorState)
	}
	if idx.broken == nil {
		idx.broken = make(map[string]string)
	}
}

// ApplyRevision indexes a published revision of a page.
//
// meta and doc describe the complete state of the revision. Callers should
// invoke ApplyRevision in ascending revision order at startup (1..N for every
// page) and once for each published or restored revision afterwards. Drafts
// and autosaves must never be passed here.
//
// If meta.PublishedRevision is lower than or equal to the already indexed
// revision for the same page ID, the call is an idempotent no-op and returns
// nil. A negative revision is rejected.
//
// ApplyRevision validates all inputs and detects path conflicts before mutating
// any index state, so an error never leaves a partially updated index.
func (idx *Index) ApplyRevision(meta model.PageMeta, doc model.Document) error {
	if meta.PageID == "" {
		return errors.New("index: page id is required")
	}
	if meta.PublishedRevision < 0 {
		return fmt.Errorf("index: invalid revision %d", meta.PublishedRevision)
	}
	path, err := fsutil.NormalizePagePath(meta.Path)
	if err != nil {
		return fmt.Errorf("index: invalid page path: %w", err)
	}

	newBlocks := make(map[string]blockState, len(doc.Blocks))
	seenInDoc := make(map[string]struct{}, len(doc.Blocks))
	for _, block := range doc.Blocks {
		if block.ID == "" {
			continue
		}
		if _, dup := seenInDoc[block.ID]; dup {
			return fmt.Errorf("index: duplicate block id %q", block.ID)
		}
		seenInDoc[block.ID] = struct{}{}
		newBlocks[block.ID] = blockState{
			hash:        markdown.BlockHash(block),
			typ:         block.Type,
			substantive: markdown.IsSubstantive(block),
		}
	}

	blockMetas := make(map[string]model.BlockMeta, len(meta.Blocks))
	for _, bm := range meta.Blocks {
		if bm.ID != "" {
			blockMetas[bm.ID] = bm
		}
	}
	newCurrentCreators := make(map[string]int)
	for _, block := range doc.Blocks {
		if block.ID == "" {
			continue
		}
		creator := blockMetas[block.ID].CreatedBy
		if creator == "" {
			creator = meta.UpdatedBy
		}
		if creator != "" {
			newCurrentCreators[creator]++
		}
	}

	contentText := documentPlainText(doc)
	terms := buildSearchTerms(meta.Title, meta.Tags, contentText)
	outgoing := markdown.OutgoingLinks(doc)

	record := PageRecord{
		PageID:    meta.PageID,
		Path:      path,
		Title:     meta.Title,
		Tags:      cloneStrings(meta.Tags),
		Revision:  meta.PublishedRevision,
		CreatedAt: meta.CreatedAt,
		UpdatedAt: meta.UpdatedAt,
		CreatedBy: meta.CreatedBy,
		UpdatedBy: meta.UpdatedBy,
		Blocks:    cloneBlockMetas(meta.Blocks),
		Outgoing:  append(make([]string, 0, len(outgoing)), outgoing...),
		Excerpt:   makeExcerpt(contentText, maxExcerptRunes),
	}

	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.ensureMapsLocked()

	old := idx.pages[meta.PageID]
	if old != nil && meta.PublishedRevision <= old.record.Revision {
		// Duplicate or out-of-order stale revision: ignore idempotently.
		return nil
	}
	if existingID, ok := idx.pathToID[path]; ok && existingID != meta.PageID {
		return fmt.Errorf("%w: %q is already used by page %q", ErrPathConflict, path, existingID)
	}

	// --- Commit: no errors can occur below this point. ---

	// Author statistics.
	var oldBlocks map[string]blockState
	seenSet := make(map[string]struct{})
	if old != nil {
		oldBlocks = old.blocks
		if old.seen != nil {
			seenSet = old.seen
		}
		for author, n := range old.currentCreators {
			idx.adjustCurrentLocked(author, -n)
		}
	}
	for id, next := range newBlocks {
		if !next.substantive {
			continue
		}
		if prev, hadPrev := oldBlocks[id]; hadPrev {
			if prev.hash != next.hash || prev.typ != next.typ {
				idx.recordEditLocked(meta.UpdatedBy, meta.PageID, id)
			}
			continue
		}
		if _, wasSeen := seenSet[id]; wasSeen {
			// Restored block: counts as a change for the restoring publisher,
			// but never as a newly created block.
			idx.recordEditLocked(meta.UpdatedBy, meta.PageID, id)
			continue
		}
		creator := blockMetas[id].CreatedBy
		if creator == "" {
			creator = meta.UpdatedBy
		}
		idx.recordCreateLocked(creator, meta.PageID, id)
	}
	for id, prev := range oldBlocks {
		if _, exists := newBlocks[id]; exists {
			continue
		}
		if prev.substantive {
			idx.recordEditLocked(meta.UpdatedBy, meta.PageID, id)
		}
	}
	for id := range newBlocks {
		seenSet[id] = struct{}{}
	}
	for author, n := range newCurrentCreators {
		idx.adjustCurrentLocked(author, n)
	}

	// Backlinks and path map.
	if old != nil {
		for _, target := range old.record.Outgoing {
			if set := idx.backlinks[target]; set != nil {
				delete(set, meta.PageID)
				if len(set) == 0 {
					delete(idx.backlinks, target)
				}
			}
		}
		if old.record.Path != path {
			delete(idx.pathToID, old.record.Path)
		}
	}
	for _, target := range outgoing {
		set := idx.backlinks[target]
		if set == nil {
			set = make(map[string]struct{})
			idx.backlinks[target] = set
		}
		set[meta.PageID] = struct{}{}
	}
	idx.pathToID[path] = meta.PageID

	// Search postings.
	if old != nil {
		for token := range old.terms {
			if posting := idx.searchPostings[token]; posting != nil {
				delete(posting, meta.PageID)
				if len(posting) == 0 {
					delete(idx.searchPostings, token)
				}
			}
		}
	}
	for token, score := range terms {
		posting := idx.searchPostings[token]
		if posting == nil {
			posting = make(map[string]int)
			idx.searchPostings[token] = posting
		}
		posting[meta.PageID] = score
	}

	idx.pages[meta.PageID] = &pageEntry{
		record:          record,
		terms:           terms,
		blocks:          newBlocks,
		seen:            seenSet,
		currentCreators: newCurrentCreators,
	}
	return nil
}

func (idx *Index) ensureAuthorLocked(authorID string) *authorState {
	st := idx.authors[authorID]
	if st == nil {
		st = &authorState{edited: make(map[string]struct{})}
		idx.authors[authorID] = st
	}
	if st.edited == nil {
		st.edited = make(map[string]struct{})
	}
	return st
}

func editedKey(pageID, blockID string) string {
	return pageID + "\x00" + blockID
}

func (idx *Index) recordCreateLocked(author, pageID, blockID string) {
	if author == "" {
		return
	}
	st := idx.ensureAuthorLocked(author)
	st.createdBlocks++
	st.publishedChanges++
	st.edited[editedKey(pageID, blockID)] = struct{}{}
}

func (idx *Index) recordEditLocked(author, pageID, blockID string) {
	if author == "" {
		return
	}
	st := idx.ensureAuthorLocked(author)
	st.publishedChanges++
	st.edited[editedKey(pageID, blockID)] = struct{}{}
}

func (idx *Index) adjustCurrentLocked(author string, delta int) {
	if author == "" || delta == 0 {
		return
	}
	st := idx.ensureAuthorLocked(author)
	st.currentBlocks += delta
}

// SetBroken records that a page path could not be indexed (for example because
// its metadata was corrupt). It does not affect other indexes.
func (idx *Index) SetBroken(path, message string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.ensureMapsLocked()
	idx.broken[path] = message
}

// Broken returns a copy of all recorded broken page paths and their messages.
func (idx *Index) Broken() map[string]string {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	out := make(map[string]string, len(idx.broken))
	for path, msg := range idx.broken {
		out[path] = msg
	}
	return out
}

// GetByPath returns the page indexed under path, if any.
func (idx *Index) GetByPath(path string) (*PageRecord, bool) {
	norm, err := fsutil.NormalizePagePath(path)
	if err != nil {
		return nil, false
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	pageID, ok := idx.pathToID[norm]
	if !ok {
		return nil, false
	}
	entry := idx.pages[pageID]
	if entry == nil {
		return nil, false
	}
	return copyRecord(&entry.record), true
}

// GetByID returns the page indexed under pageID, if any.
func (idx *Index) GetByID(pageID string) (*PageRecord, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	entry := idx.pages[pageID]
	if entry == nil {
		return nil, false
	}
	return copyRecord(&entry.record), true
}

// Backlinks returns all pages linking to path, sorted by source page path.
// Links to pages that do not exist yet are still indexed.
func (idx *Index) Backlinks(path string) []Backlink {
	norm, err := fsutil.NormalizePagePath(path)
	if err != nil {
		return nil
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	set := idx.backlinks[norm]
	if len(set) == 0 {
		return nil
	}
	out := make([]Backlink, 0, len(set))
	for pageID := range set {
		if entry := idx.pages[pageID]; entry != nil {
			out = append(out, Backlink{
				PageID: pageID,
				Path:   entry.record.Path,
				Title:  entry.record.Title,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].PageID < out[j].PageID
	})
	return out
}

// Recent returns up to limit pages ordered by most recently updated first.
// Ties are broken by path ascending. A non-positive limit returns all pages.
func (idx *Index) Recent(limit int) []*PageRecord {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	out := make([]*PageRecord, 0, len(idx.pages))
	for _, entry := range idx.pages {
		out = append(out, copyRecord(&entry.record))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].PageID < out[j].PageID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Random returns a random page, or nil when the index has no pages. If rng is
// nil the package-level math/rand source is used; passing a seeded *rand.Rand
// makes selection deterministic in tests.
func (idx *Index) Random(rng *rand.Rand) *PageRecord {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if len(idx.pages) == 0 {
		return nil
	}
	entries := make([]*pageEntry, 0, len(idx.pages))
	for _, entry := range idx.pages {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].record.Path != entries[j].record.Path {
			return entries[i].record.Path < entries[j].record.Path
		}
		return entries[i].record.PageID < entries[j].record.PageID
	})
	var n int
	if rng != nil {
		n = rng.Intn(len(entries))
	} else {
		n = rand.Intn(len(entries))
	}
	return copyRecord(&entries[n].record)
}

// All returns all page records sorted by path ascending.
func (idx *Index) All() []*PageRecord {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	out := make([]*PageRecord, 0, len(idx.pages))
	for _, entry := range idx.pages {
		out = append(out, copyRecord(&entry.record))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].PageID < out[j].PageID
	})
	return out
}

// Outgoing returns a copy of the normalized outgoing link paths for the page
// at path.
func (idx *Index) Outgoing(path string) []string {
	norm, err := fsutil.NormalizePagePath(path)
	if err != nil {
		return nil
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	pageID, ok := idx.pathToID[norm]
	if !ok {
		return nil
	}
	entry := idx.pages[pageID]
	if entry == nil {
		return nil
	}
	return cloneStrings(entry.record.Outgoing)
}

// AuthorStats returns published contribution statistics for authorID. Unknown
// authors return a zero value with AuthorID set.
func (idx *Index) AuthorStats(authorID string) AuthorStats {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.authorStatsLocked(authorID)
}

func (idx *Index) authorStatsLocked(authorID string) AuthorStats {
	out := AuthorStats{AuthorID: authorID}
	if st := idx.authors[authorID]; st != nil {
		out.CreatedBlocks = st.createdBlocks
		out.UniqueEditedBlocks = len(st.edited)
		out.PublishedChanges = st.publishedChanges
		out.CurrentBlocks = st.currentBlocks
	}
	return out
}

// AllAuthorStats returns statistics for all authors known to the index.
func (idx *Index) AllAuthorStats() map[string]AuthorStats {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	out := make(map[string]AuthorStats, len(idx.authors))
	for authorID := range idx.authors {
		out[authorID] = idx.authorStatsLocked(authorID)
	}
	return out
}

// PageCount returns the number of indexed pages.
func (idx *Index) PageCount() int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return len(idx.pages)
}

func copyRecord(r *PageRecord) *PageRecord {
	c := *r
	c.Tags = cloneStrings(r.Tags)
	c.Blocks = cloneBlockMetas(r.Blocks)
	c.Outgoing = cloneStrings(r.Outgoing)
	return &c
}

func cloneStrings(s []string) []string {
	if s == nil {
		return nil
	}
	c := make([]string, len(s))
	copy(c, s)
	return c
}

func cloneBlockMetas(s []model.BlockMeta) []model.BlockMeta {
	if s == nil {
		return nil
	}
	c := make([]model.BlockMeta, len(s))
	copy(c, s)
	return c
}
