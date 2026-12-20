package wiki

import (
	cryptorand "crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	mathrand "math/rand"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/worotyns/mobiki/internal/assets"
	"github.com/worotyns/mobiki/internal/config"
	"github.com/worotyns/mobiki/internal/index"
	"github.com/worotyns/mobiki/internal/markdown"
	"github.com/worotyns/mobiki/internal/model"
	"github.com/worotyns/mobiki/internal/storage"
)

// PageView is the read model for displaying a published wiki page.
type PageView struct {
	Snapshot  *storage.Snapshot
	Record    *index.PageRecord
	HTML      template.HTML
	Backlinks []index.Backlink
}

// RevisionView is the read model for displaying one historical revision.
type RevisionView struct {
	Snapshot        *storage.Snapshot
	HTML            template.HTML
	CurrentRevision int
}

// AuthorStatsView aliases the index contribution statistics type.
type AuthorStatsView = index.AuthorStats

// PublishResult describes a successfully published or restored revision.
type PublishResult struct {
	PageID   string `json:"page_id"`
	Path     string `json:"path"`
	Revision int    `json:"revision"`
	URL      string `json:"url"`
}

// Service orchestrates pages, edit locks, drafts, publishing, restore and the
// rebuildable in-memory indexes. It is safe for concurrent use.
type Service struct {
	cfg     config.Config
	dataDir string
	pages   *storage.PageStore
	drafts  *storage.DraftStore
	assets  *assets.Store

	idx atomic.Pointer[index.Index]

	// mu serializes lock state mutations, draft/page state transitions and
	// index rebuilds so multi-step operations remain consistent. Storage has
	// its own per-page/per-draft locks; this mutex coordinates service state.
	mu sync.Mutex

	randMu sync.Mutex
	rand   io.Reader
	now    func() time.Time
	logger *slog.Logger

	locks map[string]*lockEntry // pageID -> active lock
}

// Option customizes a Service, primarily for tests.
type Option func(*Service)

// WithClock injects a clock used for lock TTLs and metadata timestamps.
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// WithRand injects the source of random bytes used for lock tokens, page IDs
// and random page selection.
func WithRand(r io.Reader) Option {
	return func(s *Service) {
		if r != nil {
			s.rand = r
		}
	}
}

// WithLogger injects the logger used for corrupt pages and best-effort failures.
func WithLogger(l *slog.Logger) Option {
	return func(s *Service) {
		if l != nil {
			s.logger = l
		}
	}
}

// New creates a wiki service over the given stores. Call Load before serving
// reads to build indexes from the authoritative files.
func New(cfg config.Config, pages *storage.PageStore, drafts *storage.DraftStore, assetsStore *assets.Store, opts ...Option) (*Service, error) {
	if pages == nil {
		return nil, errors.New("wiki: pages store is required")
	}
	if drafts == nil {
		return nil, errors.New("wiki: drafts store is required")
	}
	if cfg.DataDir == "" {
		cfg.DataDir = config.DefaultDataDir
	}
	ttl := cfg.PageLockTTLDuration
	if ttl <= 0 {
		if cfg.PageLockTTL != "" {
			d, err := time.ParseDuration(cfg.PageLockTTL)
			if err != nil || d <= 0 {
				return nil, fmt.Errorf("wiki: invalid page_lock_ttl %q: expected positive duration", cfg.PageLockTTL)
			}
			ttl = d
		} else {
			ttl = config.DefaultPageLockTTL
		}
	}
	cfg.PageLockTTLDuration = ttl
	if cfg.PageLockTTL == "" {
		cfg.PageLockTTL = ttl.String()
	}
	abs, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("wiki: resolve data dir: %w", err)
	}
	s := &Service{
		cfg:     cfg,
		dataDir: abs,
		pages:   pages,
		drafts:  drafts,
		assets:  assetsStore,
		rand:    cryptorand.Reader,
		now:     time.Now,
		logger:  slog.Default(),
		locks:   make(map[string]*lockEntry),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.rand == nil {
		s.rand = cryptorand.Reader
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.locks == nil {
		s.locks = make(map[string]*lockEntry)
	}
	s.idx.Store(index.New())
	return s, nil
}

func (s *Service) lockTTL() time.Duration {
	if s.cfg.PageLockTTLDuration > 0 {
		return s.cfg.PageLockTTLDuration
	}
	return config.DefaultPageLockTTL
}

func (s *Service) currentIndex() *index.Index {
	return s.idx.Load()
}

func (s *Service) randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if n == 0 {
		return b, nil
	}
	s.randMu.Lock()
	_, err := io.ReadFull(s.rand, b)
	s.randMu.Unlock()
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (s *Service) randIntn(n int) int {
	if n <= 1 {
		return 0
	}
	var b [8]byte
	s.randMu.Lock()
	_, err := io.ReadFull(s.rand, b[:])
	s.randMu.Unlock()
	if err != nil {
		return mathrand.Intn(n)
	}
	return int(binary.LittleEndian.Uint64(b[:]) % uint64(n))
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneBlocksMeta(in []model.BlockMeta) []model.BlockMeta {
	if len(in) == 0 {
		return []model.BlockMeta{}
	}
	out := make([]model.BlockMeta, len(in))
	copy(out, in)
	return out
}

func brokenMessage(idx *index.Index, norm string) (string, bool) {
	if idx == nil {
		return "", false
	}
	msg, ok := idx.Broken()[norm]
	return msg, ok
}

// GetPage returns the current published page view. Corrupt pages return
// ErrCorrupt (wrapped), never ErrNotFound.
func (s *Service) GetPage(path string) (*PageView, error) {
	norm, err := normalizePath(path)
	if err != nil {
		return nil, err
	}
	idx := s.currentIndex()
	if msg, bad := brokenMessage(idx, norm); bad {
		return nil, fmt.Errorf("%w: %s", ErrCorrupt, msg)
	}
	snap, err := s.pages.LoadCurrent(norm)
	if err != nil {
		return nil, mapStorageErr(err)
	}
	doc, err := parseHydrated(snap.Content, snap.Meta.Blocks)
	if err != nil {
		return nil, fmt.Errorf("%w: parse page content: %w", ErrCorrupt, err)
	}
	html, err := markdown.Render(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: render page content: %w", ErrCorrupt, err)
	}
	record, ok := idx.GetByPath(norm)
	if !ok || record.Revision != snap.Revision {
		record = recordFromSnapshot(snap, doc)
	}
	return &PageView{
		Snapshot:  snap,
		Record:    record,
		HTML:      html,
		Backlinks: idx.Backlinks(norm),
	}, nil
}

// GetRevision returns one historical or current revision view.
func (s *Service) GetRevision(path string, rev int) (*RevisionView, error) {
	norm, err := normalizePath(path)
	if err != nil {
		return nil, err
	}
	idx := s.currentIndex()
	if msg, bad := brokenMessage(idx, norm); bad {
		return nil, fmt.Errorf("%w: %s", ErrCorrupt, msg)
	}
	snap, err := s.pages.LoadRevision(norm, rev)
	if err != nil {
		return nil, mapStorageErr(err)
	}
	doc, err := parseHydrated(snap.Content, snap.Meta.Blocks)
	if err != nil {
		return nil, fmt.Errorf("%w: parse revision %d: %w", ErrCorrupt, rev, err)
	}
	html, err := markdown.Render(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: render revision %d: %w", ErrCorrupt, rev, err)
	}
	current := snap.Revision
	if record, ok := idx.GetByPath(norm); ok {
		current = record.Revision
	} else if cur, err := s.pages.LoadCurrent(norm); err == nil {
		current = cur.Revision
	}
	return &RevisionView{
		Snapshot:        snap,
		HTML:            html,
		CurrentRevision: current,
	}, nil
}

// History returns all revisions of path ordered from newest to oldest.
func (s *Service) History(path string) ([]storage.RevisionInfo, error) {
	norm, err := normalizePath(path)
	if err != nil {
		return nil, err
	}
	idx := s.currentIndex()
	if msg, bad := brokenMessage(idx, norm); bad {
		return nil, fmt.Errorf("%w: %s", ErrCorrupt, msg)
	}
	infos, err := s.pages.ListRevisions(norm)
	if err != nil {
		return nil, mapStorageErr(err)
	}
	for i, j := 0, len(infos)-1; i < j; i, j = i+1, j-1 {
		infos[i], infos[j] = infos[j], infos[i]
	}
	return infos, nil
}

// Recent returns up to limit most recently updated pages.
func (s *Service) Recent(limit int) []*index.PageRecord {
	return s.currentIndex().Recent(limit)
}

// Search returns ranked search hits matching all query tokens.
func (s *Service) Search(query string, limit int) []index.SearchResult {
	return s.currentIndex().Search(query, limit)
}

// RandomPage returns a random indexed page, or nil if there are no pages.
func (s *Service) RandomPage() *index.PageRecord {
	pages := s.currentIndex().All()
	if len(pages) == 0 {
		return nil
	}
	return pages[s.randIntn(len(pages))]
}

// Backlinks returns pages linking to path.
func (s *Service) Backlinks(path string) []index.Backlink {
	return s.currentIndex().Backlinks(path)
}

// AllPages returns all indexed pages sorted by path.
func (s *Service) AllPages() []*index.PageRecord {
	return s.currentIndex().All()
}

// AuthorStats returns published contribution statistics for authorID.
func (s *Service) AuthorStats(authorID string) index.AuthorStats {
	return s.currentIndex().AuthorStats(authorID)
}

// GetByPath returns the indexed page record for path if it is intact.
func (s *Service) GetByPath(path string) (*index.PageRecord, bool) {
	norm, err := normalizePath(path)
	if err != nil {
		return nil, false
	}
	idx := s.currentIndex()
	if _, bad := brokenMessage(idx, norm); bad {
		return nil, false
	}
	return idx.GetByPath(norm)
}

// PageExists reports whether a page exists. A corrupt page exists but returns
// ErrCorrupt so callers do not mistake it for a missing page.
func (s *Service) PageExists(path string) (bool, error) {
	norm, err := normalizePath(path)
	if err != nil {
		return false, err
	}
	idx := s.currentIndex()
	if msg, bad := brokenMessage(idx, norm); bad {
		return true, fmt.Errorf("%w: %s", ErrCorrupt, msg)
	}
	if _, ok := idx.GetByPath(norm); ok {
		return true, nil
	}
	exists, err := s.pages.HasPage(norm)
	if err != nil {
		return false, mapStorageErr(err)
	}
	return exists, nil
}

// BrokenPages returns indexed corrupt page paths and their error messages.
func (s *Service) BrokenPages() map[string]string {
	return s.currentIndex().Broken()
}

// ParseAndRenderMarkdown parses and safely renders Markdown, e.g. for previews.
func (s *Service) ParseAndRenderMarkdown(content string) (template.HTML, error) {
	return ParseAndRenderMarkdown(content)
}

// ParseAndRenderMarkdown parses and safely renders Markdown, e.g. for previews.
func ParseAndRenderMarkdown(content string) (template.HTML, error) {
	doc, err := markdown.Parse(content)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidDocument, err)
	}
	html, err := markdown.Render(doc)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidDocument, err)
	}
	return html, nil
}

func recordFromSnapshot(snap *storage.Snapshot, doc model.Document) *index.PageRecord {
	meta := snap.Meta
	return &index.PageRecord{
		PageID:    meta.PageID,
		Path:      snap.Path,
		Title:     meta.Title,
		Tags:      cloneStrings(meta.Tags),
		Revision:  snap.Revision,
		CreatedAt: meta.CreatedAt,
		UpdatedAt: meta.UpdatedAt,
		CreatedBy: meta.CreatedBy,
		UpdatedBy: meta.UpdatedBy,
		Blocks:    cloneBlocksMeta(meta.Blocks),
		Outgoing:  markdown.OutgoingLinks(doc),
	}
}

func (s *Service) newPageID(attempt int) (string, error) {
	b, err := s.randomBytes(8)
	if err != nil {
		return "", fmt.Errorf("wiki: generate page id: %w", err)
	}
	if attempt > 0 {
		b[len(b)-1] = byte(int(b[len(b)-1]) + attempt)
	}
	return "page-" + fmt.Sprintf("%x", b), nil
}

// DirectChildren returns pages exactly one segment below prefix, sorted
// deterministically. For the root prefix ("") top-level pages are returned
// except the legacy "home" page.
func (s *Service) DirectChildren(prefix string) []*index.PageRecord {
	return s.currentIndex().DirectChildren(prefix)
}

// ChildSections returns derived direct child sections below prefix.
func (s *Service) ChildSections(prefix string) []index.SectionSummary {
	return s.currentIndex().ChildSections(prefix)
}

// HasDescendants reports whether any published page exists below prefix.
func (s *Service) HasDescendants(prefix string) bool {
	return s.currentIndex().HasDescendants(prefix)
}
