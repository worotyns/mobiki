package storage

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/model"
)

// CurrentManifest is the atomically replaced manifest stored in
// pages/<path>/current.json. It points at the active immutable revision.
type CurrentManifest struct {
	SchemaVersion   int    `json:"schema_version"`
	PageID          string `json:"page_id"`
	CurrentRevision int    `json:"current_revision"`
}

// Snapshot is a complete immutable page revision: Markdown content plus its
// metadata.
type Snapshot struct {
	Meta     model.PageMeta
	Content  string
	Path     string // normalized page path
	Revision int
}

// RevisionInfo describes one revision without its content.
type RevisionInfo struct {
	Revision int
	Meta     model.PageMeta
}

// PageLoadResult is the per-page result returned by ListAllPages. Snapshot is
// non-nil on success; Err is non-nil for corrupt or unreadable pages.
type PageLoadResult struct {
	Path     string
	Snapshot *Snapshot
	Err      error
}

// PageStore stores immutable page revisions behind an atomically replaced
// current.json manifest. Writes to one page path are serialized.
type PageStore struct {
	dataDir   string
	pagesRoot string

	locks sync.Map // normalized page path -> *sync.Mutex

	// treeMu serializes CreatePage across all paths so prefix/extension path
	// conflict checks and directory creation are atomic.
	treeMu sync.RWMutex

	// failpoint is an unexported test hook. It is called at well-defined
	// publication stages and a non-nil result aborts the operation.
	failpoint func(stage string) error
}

const (
	failpointAfterStaging         = "after_staging"
	failpointAfterRevisionRename  = "after_revision_rename"
	failpointBeforeManifestRename = "before_manifest_rename"
	failpointAfterManifestRename  = "after_manifest_rename"
)

var errSnapshotDirNotFound = errors.New("snapshot directory not found")

// NewPageStore opens (and creates if needed) the pages directory under
// dataDir.
func NewPageStore(dataDir string) (*PageStore, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("storage: data dir is empty")
	}
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	pagesRoot := filepath.Join(abs, "pages")
	if err := os.MkdirAll(pagesRoot, 0o755); err != nil {
		return nil, err
	}
	fi, err := os.Lstat(pagesRoot)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: pages directory must not be a symlink", fsutil.ErrInvalidPath)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("storage: %s is not a directory", pagesRoot)
	}
	return &PageStore{dataDir: abs, pagesRoot: pagesRoot}, nil
}

func normalizePagePath(raw string) (string, error) {
	norm, err := fsutil.NormalizePagePath(raw)
	if err != nil {
		return "", invalidf(err, "invalid page path %q", raw)
	}
	return norm, nil
}

func (s *PageStore) pathLock(norm string) *sync.Mutex {
	v, _ := s.locks.LoadOrStore(norm, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func (s *PageStore) runFailpoint(stage string) error {
	if s.failpoint == nil {
		return nil
	}
	if err := s.failpoint(stage); err != nil {
		return fmt.Errorf("storage: failpoint %s: %w", stage, err)
	}
	return nil
}

func (s *PageStore) pageDir(norm string) (string, error) {
	dir, err := fsutil.SafeJoin(s.pagesRoot, filepath.FromSlash(norm))
	if err != nil {
		return "", invalidf(err, "page path %q", norm)
	}
	return dir, nil
}

func safeSub(base, rel string) (string, error) {
	return fsutil.SafeJoin(base, filepath.FromSlash(rel))
}

func lstatExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func isPageDir(dir string) bool {
	return lstatExists(filepath.Join(dir, "current.json")) || lstatExists(filepath.Join(dir, "revisions"))
}

func isTempName(name string) bool {
	if strings.HasPrefix(name, ".tmp-") {
		return true
	}
	if strings.HasPrefix(name, ".current-") && strings.HasSuffix(name, ".tmp") {
		return true
	}
	// fsutil.WriteFileAtomic uses ".<base>.tmp-<random>".
	if strings.HasPrefix(name, ".") && strings.Contains(name, ".tmp-") {
		return true
	}
	return false
}

func cleanupTemps(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if !isTempName(e.Name()) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// cleanupRevisionTree removes recognized temporary entries from revisions/ and
// from each direct revision subdirectory. Callers must hold the page path lock.
func cleanupRevisionTree(revisionsDir string) error {
	if err := cleanupTemps(revisionsDir); err != nil {
		return err
	}
	entries, err := os.ReadDir(revisionsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || !e.IsDir() {
			continue
		}
		if err := cleanupTemps(filepath.Join(revisionsDir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func validateManifest(m *CurrentManifest, norm string) error {
	if m.SchemaVersion != model.SchemaVersion {
		return corruptf("page %q: unsupported manifest schema_version %d", norm, m.SchemaVersion)
	}
	if err := fsutil.ValidatePageID(m.PageID); err != nil {
		return corruptWrap(err, "page %q: invalid manifest page_id %q", norm, m.PageID)
	}
	if m.CurrentRevision < 1 {
		return corruptf("page %q: invalid manifest current_revision %d", norm, m.CurrentRevision)
	}
	return nil
}

// loadManifest reads and validates current.json. A page directory that does
// not exist or is only a path container yields ErrNotFound; a page directory
// with revisions but no current.json is corrupt.
func (s *PageStore) loadManifest(pageDir, norm string) (*CurrentManifest, error) {
	currentPath, err := safeSub(pageDir, "current.json")
	if err != nil {
		return nil, corruptWrap(err, "page %q: current.json", norm)
	}
	data, err := os.ReadFile(currentPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if lstatExists(filepath.Join(pageDir, "revisions")) {
				return nil, corruptf("page %q: missing current.json", norm)
			}
			return nil, fmt.Errorf("%w: page %q", ErrNotFound, norm)
		}
		return nil, corruptWrap(err, "page %q: read current.json", norm)
	}
	var m CurrentManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, corruptWrap(err, "page %q: decode current.json", norm)
	}
	if err := validateManifest(&m, norm); err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *PageStore) readSnapshot(pageDir, norm string, revision int, expectedPageID string) (*Snapshot, error) {
	if revision < 1 {
		return nil, corruptf("page %q: invalid revision %d", norm, revision)
	}
	revName := fmt.Sprintf("%06d", revision)
	revRel := filepath.Join("revisions", revName)
	revDir, err := safeSub(pageDir, revRel)
	if err != nil {
		return nil, corruptWrap(err, "page %q revision %d: revision path", norm, revision)
	}
	fi, err := os.Lstat(revDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, errSnapshotDirNotFound
		}
		return nil, corruptWrap(err, "page %q revision %d: stat revision", norm, revision)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return nil, corruptf("page %q revision %d: revision is not a directory", norm, revision)
	}

	metaPath, err := safeSub(pageDir, filepath.Join(revRel, "page.json"))
	if err != nil {
		return nil, corruptWrap(err, "page %q revision %d: page.json path", norm, revision)
	}
	metaData, err := os.ReadFile(metaPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, corruptf("page %q revision %d: missing page.json", norm, revision)
		}
		return nil, corruptWrap(err, "page %q revision %d: read page.json", norm, revision)
	}
	var meta model.PageMeta
	if err := json.Unmarshal(metaData, &meta); err != nil {
		return nil, corruptWrap(err, "page %q revision %d: decode page.json", norm, revision)
	}
	if err := validateSnapshotMeta(meta, norm, revision, expectedPageID); err != nil {
		return nil, err
	}

	mdPath, err := safeSub(pageDir, filepath.Join(revRel, "page.md"))
	if err != nil {
		return nil, corruptWrap(err, "page %q revision %d: page.md path", norm, revision)
	}
	content, err := os.ReadFile(mdPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, corruptf("page %q revision %d: missing page.md", norm, revision)
		}
		return nil, corruptWrap(err, "page %q revision %d: read page.md", norm, revision)
	}
	return &Snapshot{
		Meta:     meta,
		Content:  string(content),
		Path:     norm,
		Revision: revision,
	}, nil
}

func validateSnapshotMeta(meta model.PageMeta, norm string, revision int, expectedPageID string) error {
	if meta.SchemaVersion != model.SchemaVersion {
		return corruptf("page %q revision %d: unsupported page.json schema_version %d", norm, revision, meta.SchemaVersion)
	}
	if err := fsutil.ValidatePageID(meta.PageID); err != nil {
		return corruptWrap(err, "page %q revision %d: invalid page_id %q", norm, revision, meta.PageID)
	}
	if meta.Path != norm {
		return corruptf("page %q revision %d: page.json path %q does not match", norm, revision, meta.Path)
	}
	if meta.PublishedRevision != revision {
		return corruptf("page %q revision %d: page.json published_revision %d does not match", norm, revision, meta.PublishedRevision)
	}
	if expectedPageID != "" && meta.PageID != expectedPageID {
		return corruptf("page %q revision %d: page_id %q does not match manifest page_id %q", norm, revision, meta.PageID, expectedPageID)
	}
	return nil
}

func (s *PageStore) loadCurrentLocked(norm string) (*Snapshot, error) {
	dir, err := s.pageDir(norm)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: page %q", ErrNotFound, norm)
		}
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%w: page %q", ErrNotFound, norm)
	}
	m, err := s.loadManifest(dir, norm)
	if err != nil {
		return nil, err
	}
	snap, err := s.readSnapshot(dir, norm, m.CurrentRevision, m.PageID)
	if err != nil {
		if errors.Is(err, errSnapshotDirNotFound) {
			return nil, corruptf("page %q: current revision %d snapshot is missing", norm, m.CurrentRevision)
		}
		return nil, err
	}
	return snap, nil
}

// LoadCurrent returns the active snapshot for path.
func (s *PageStore) LoadCurrent(path string) (*Snapshot, error) {
	norm, err := normalizePagePath(path)
	if err != nil {
		return nil, err
	}
	mu := s.pathLock(norm)
	mu.Lock()
	defer mu.Unlock()
	return s.loadCurrentLocked(norm)
}

// LoadRevision returns a specific immutable revision snapshot. Historical
// revisions remain readable even after newer revisions are published.
func (s *PageStore) LoadRevision(path string, revision int) (*Snapshot, error) {
	norm, err := normalizePagePath(path)
	if err != nil {
		return nil, err
	}
	if revision < 1 {
		return nil, fmt.Errorf("%w: page %q revision %d", ErrRevisionNotFound, norm, revision)
	}
	mu := s.pathLock(norm)
	mu.Lock()
	defer mu.Unlock()

	dir, err := s.pageDir(norm)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: page %q", ErrNotFound, norm)
		}
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%w: page %q", ErrNotFound, norm)
	}
	m, err := s.loadManifest(dir, norm)
	if err != nil {
		return nil, err
	}
	if revision > m.CurrentRevision {
		return nil, fmt.Errorf("%w: page %q revision %d (current is %d)", ErrRevisionNotFound, norm, revision, m.CurrentRevision)
	}
	snap, err := s.readSnapshot(dir, norm, revision, m.PageID)
	if err != nil {
		if errors.Is(err, errSnapshotDirNotFound) {
			return nil, fmt.Errorf("%w: page %q revision %d", ErrRevisionNotFound, norm, revision)
		}
		return nil, err
	}
	return snap, nil
}

// ListRevisions returns metadata for all valid revision directories in
// ascending revision order.
func (s *PageStore) ListRevisions(path string) ([]RevisionInfo, error) {
	norm, err := normalizePagePath(path)
	if err != nil {
		return nil, err
	}
	mu := s.pathLock(norm)
	mu.Lock()
	defer mu.Unlock()

	dir, err := s.pageDir(norm)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: page %q", ErrNotFound, norm)
		}
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%w: page %q", ErrNotFound, norm)
	}
	m, err := s.loadManifest(dir, norm)
	if err != nil {
		return nil, err
	}
	revisionsDir, err := safeSub(dir, "revisions")
	if err != nil {
		return nil, corruptWrap(err, "page %q: revisions directory", norm)
	}
	rfi, err := os.Lstat(revisionsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, corruptf("page %q: missing revisions directory", norm)
		}
		return nil, corruptWrap(err, "page %q: stat revisions", norm)
	}
	if rfi.Mode()&os.ModeSymlink != 0 || !rfi.IsDir() {
		return nil, corruptf("page %q: revisions is not a directory", norm)
	}
	if err := cleanupRevisionTree(revisionsDir); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(revisionsDir)
	if err != nil {
		return nil, corruptWrap(err, "page %q: list revisions", norm)
	}
	infos := make([]RevisionInfo, 0, len(entries))
	foundCurrent := false
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if !e.IsDir() {
			continue
		}
		if !fsutil.ValidRevisionDirName(name) {
			continue
		}
		rev, err := strconv.Atoi(name)
		if err != nil || rev < 1 || fmt.Sprintf("%06d", rev) != name {
			return nil, corruptf("page %q: invalid revision directory %q", norm, name)
		}
		// Directories above the manifest's current revision are unreferenced
		// orphans left by an interrupted publication; they are not active history.
		if rev > m.CurrentRevision {
			continue
		}
		snap, err := s.readSnapshot(dir, norm, rev, m.PageID)
		if err != nil {
			if errors.Is(err, errSnapshotDirNotFound) {
				return nil, corruptf("page %q revision %d: snapshot is missing", norm, rev)
			}
			return nil, err
		}
		if rev == m.CurrentRevision {
			foundCurrent = true
		}
		infos = append(infos, RevisionInfo{Revision: rev, Meta: snap.Meta})
	}
	if !foundCurrent {
		return nil, corruptf("page %q: current revision %d snapshot is missing", norm, m.CurrentRevision)
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].Revision < infos[j].Revision })
	return infos, nil
}

// ListPagePaths scans pages/ and returns every page directory path, including
// corrupt ones, sorted lexicographically. Temporary entries are ignored and
// cleaned up during scanning.
func (s *PageStore) ListPagePaths() ([]string, error) {
	// Creating pages holds the write lock; hold the read lock so scanning never
	// observes a page directory mid-initialization.
	s.treeMu.RLock()
	defer s.treeMu.RUnlock()
	paths := make([]string, 0)
	if err := s.scanPagesDir("", &paths); err != nil {
		return nil, err
	}
	sort.Strings(paths)
	return paths, nil
}

func (s *PageStore) scanPagesDir(rel string, out *[]string) error {
	dir := s.pagesRoot
	if rel != "" {
		dir = filepath.Join(s.pagesRoot, filepath.FromSlash(rel))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			if isTempName(name) {
				if err := os.RemoveAll(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			continue
		}
		if !e.IsDir() {
			continue
		}
		childRel := name
		if rel != "" {
			childRel = rel + "/" + name
		}
		if _, err := fsutil.NormalizePagePath(childRel); err != nil {
			continue
		}
		childAbs := filepath.Join(dir, name)
		if isPageDir(childAbs) {
			mu := s.pathLock(childRel)
			mu.Lock()
			if isPageDir(childAbs) {
				if err := cleanupTemps(childAbs); err != nil {
					mu.Unlock()
					return err
				}
				revDir := filepath.Join(childAbs, "revisions")
				if rfi, err := os.Lstat(revDir); err == nil && rfi.IsDir() && rfi.Mode()&os.ModeSymlink == 0 {
					if err := cleanupRevisionTree(revDir); err != nil {
						mu.Unlock()
						return err
					}
				}
				*out = append(*out, childRel)
			}
			mu.Unlock()
			continue
		}
		if err := s.scanPagesDir(childRel, out); err != nil {
			return err
		}
	}
	return nil
}

// ListAllPages loads every page directory. Corrupt pages are reported as
// per-path errors without failing the whole scan.
func (s *PageStore) ListAllPages() []PageLoadResult {
	paths, err := s.ListPagePaths()
	if err != nil {
		return []PageLoadResult{{Err: err}}
	}
	results := make([]PageLoadResult, 0, len(paths))
	for _, p := range paths {
		snap, err := s.LoadCurrent(p)
		results = append(results, PageLoadResult{Path: p, Snapshot: snap, Err: err})
	}
	return results
}

// HasPage reports whether a page directory (valid or corrupt) exists at path.
func (s *PageStore) HasPage(path string) (bool, error) {
	norm, err := normalizePagePath(path)
	if err != nil {
		return false, err
	}
	mu := s.pathLock(norm)
	mu.Lock()
	defer mu.Unlock()

	dir, err := s.pageDir(norm)
	if err != nil {
		return false, err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return false, nil
	}
	return isPageDir(dir), nil
}

// HasPathConflict reports whether an existing page is a proper prefix or an
// extension of path (for example page "foo" vs "foo/bar").
func (s *PageStore) HasPathConflict(path string) (bool, error) {
	norm, err := normalizePagePath(path)
	if err != nil {
		return false, err
	}
	s.treeMu.RLock()
	defer s.treeMu.RUnlock()
	return s.hasPathConflictLocked(norm)
}

func (s *PageStore) hasPathConflictLocked(norm string) (bool, error) {
	if _, err := fsutil.SafeJoin(s.pagesRoot, filepath.FromSlash(norm)); err != nil {
		return false, invalidf(err, "page path %q", norm)
	}
	segments := strings.Split(norm, "/")
	cur := s.pagesRoot
	for i := 0; i < len(segments)-1; i++ {
		cur = filepath.Join(cur, segments[i])
		fi, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return false, nil
			}
			return false, err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return false, invalidf(fsutil.ErrInvalidPath, "symlink in path %q", norm)
		}
		if !fi.IsDir() {
			return true, nil
		}
		if isPageDir(cur) {
			return true, nil
		}
	}
	fullDir := filepath.Join(s.pagesRoot, filepath.FromSlash(norm))
	fi, err := os.Lstat(fullDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return false, invalidf(fsutil.ErrInvalidPath, "symlink in path %q", norm)
	}
	if !fi.IsDir() {
		return false, nil
	}
	return hasDescendantPage(fullDir)
}

func hasDescendantPage(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	parentIsPage := isPageDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || !e.IsDir() {
			continue
		}
		if parentIsPage && e.Name() == "revisions" {
			continue
		}
		child := filepath.Join(dir, e.Name())
		if isPageDir(child) {
			return true, nil
		}
		found, err := hasDescendantPage(child)
		if err != nil {
			return false, err
		}
		if found {
			return true, nil
		}
	}
	return false, nil
}

func validateMetaForWrite(norm, pageID string, meta model.PageMeta) error {
	if err := fsutil.ValidatePageID(pageID); err != nil {
		return invalidf(err, "invalid page id %q", pageID)
	}
	if meta.SchemaVersion != model.SchemaVersion {
		return invalidf(nil, "unsupported schema_version %d", meta.SchemaVersion)
	}
	if err := fsutil.ValidatePageID(meta.PageID); err != nil {
		return invalidf(err, "invalid meta.page_id %q", meta.PageID)
	}
	if meta.PageID != pageID {
		return invalidf(nil, "meta.page_id %q does not match page id %q", meta.PageID, pageID)
	}
	if meta.Path != norm {
		return invalidf(nil, "meta.path %q does not match page path %q", meta.Path, norm)
	}
	return nil
}

func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeFileSync(path string, data []byte, perm fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (s *PageStore) syncCreationAncestors(norm string) error {
	if err := fsutil.SyncDir(s.pagesRoot); err != nil {
		return err
	}
	segments := strings.Split(norm, "/")
	cur := s.pagesRoot
	for i := 0; i < len(segments)-1; i++ {
		cur = filepath.Join(cur, segments[i])
		if err := fsutil.SyncDir(cur); err != nil {
			return err
		}
	}
	return nil
}

// CreatePage creates a new page and publishes its revision 1.
func (s *PageStore) CreatePage(path, pageID string, meta model.PageMeta, content string) (*Snapshot, error) {
	norm, err := normalizePagePath(path)
	if err != nil {
		return nil, err
	}
	if err := validateMetaForWrite(norm, pageID, meta); err != nil {
		return nil, err
	}

	// Serialize all creates so path prefix/extension checks are atomic.
	s.treeMu.Lock()
	defer s.treeMu.Unlock()

	mu := s.pathLock(norm)
	mu.Lock()
	defer mu.Unlock()

	dir, err := s.pageDir(norm)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(dir)
	existed := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if existed {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() || isPageDir(dir) {
			return nil, fmt.Errorf("%w: page %q already exists", ErrConflict, norm)
		}
	}
	conflict, err := s.hasPathConflictLocked(norm)
	if err != nil {
		return nil, err
	}
	if conflict {
		return nil, fmt.Errorf("%w: page path %q conflicts with an existing page", ErrPathConflict, norm)
	}

	createdDir := false
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if !existed {
		createdDir = true
	}
	revisionsDir := filepath.Join(dir, "revisions")
	if err := os.MkdirAll(revisionsDir, 0o755); err != nil {
		if createdDir {
			_ = os.RemoveAll(dir)
		}
		return nil, err
	}
	if err := s.syncCreationAncestors(norm); err != nil {
		if createdDir {
			_ = os.RemoveAll(dir)
		}
		return nil, err
	}
	if err := fsutil.SyncDir(dir); err != nil {
		if createdDir {
			_ = os.RemoveAll(dir)
		}
		return nil, err
	}

	snap, committed, err := s.writeRevisionLocked(dir, norm, pageID, 1, meta, content, 0)
	if err != nil {
		if !committed && createdDir {
			_ = os.RemoveAll(dir)
			_ = s.syncCreationAncestorsAfterRemove(norm)
		}
		return nil, err
	}
	return snap, nil
}

func (s *PageStore) syncCreationAncestorsAfterRemove(norm string) error {
	segments := strings.Split(norm, "/")
	cur := s.pagesRoot
	for i := 0; i < len(segments)-1; i++ {
		next := filepath.Join(cur, segments[i])
		if !lstatExists(next) {
			break
		}
		if err := fsutil.SyncDir(cur); err != nil {
			return err
		}
		cur = next
	}
	return fsutil.SyncDir(s.pagesRoot)
}

// PublishRevision publishes revision expectedRevision+1 for an existing page.
func (s *PageStore) PublishRevision(path, pageID string, expectedRevision int, meta model.PageMeta, content string) (*Snapshot, error) {
	norm, err := normalizePagePath(path)
	if err != nil {
		return nil, err
	}
	if err := validateMetaForWrite(norm, pageID, meta); err != nil {
		return nil, err
	}
	if expectedRevision < 1 {
		return nil, fmt.Errorf("%w: expected_revision must be >= 1, got %d", ErrConflict, expectedRevision)
	}

	mu := s.pathLock(norm)
	mu.Lock()
	defer mu.Unlock()

	dir, err := s.pageDir(norm)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: page %q", ErrNotFound, norm)
		}
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%w: page %q", ErrNotFound, norm)
	}
	m, err := s.loadManifest(dir, norm)
	if err != nil {
		return nil, err
	}
	if m.PageID != pageID {
		return nil, fmt.Errorf("%w: page %q has page_id %q, got %q", ErrConflict, norm, m.PageID, pageID)
	}
	if m.CurrentRevision != expectedRevision {
		return nil, fmt.Errorf("%w: page %q expected revision %d, current is %d", ErrConflict, norm, expectedRevision, m.CurrentRevision)
	}
	// Verify the active snapshot is complete before appending a new revision so
	// we never silently publish over corrupt data.
	if _, err := s.readSnapshot(dir, norm, m.CurrentRevision, m.PageID); err != nil {
		if errors.Is(err, errSnapshotDirNotFound) {
			return nil, corruptf("page %q: current revision %d snapshot is missing", norm, m.CurrentRevision)
		}
		return nil, err
	}
	snap, _, err := s.writeRevisionLocked(dir, norm, pageID, expectedRevision+1, meta, content, m.CurrentRevision)
	if err != nil {
		return nil, err
	}
	return snap, nil
}

func (s *PageStore) writeRevisionLocked(pageDir, norm, pageID string, nextRev int, meta model.PageMeta, content string, protectedRevision int) (*Snapshot, bool, error) {
	revisionsDir, err := safeSub(pageDir, "revisions")
	if err != nil {
		return nil, false, corruptWrap(err, "page %q: revisions directory", norm)
	}
	rfi, err := os.Lstat(revisionsDir)
	if err != nil {
		return nil, false, corruptWrap(err, "page %q: stat revisions", norm)
	}
	if rfi.Mode()&os.ModeSymlink != 0 || !rfi.IsDir() {
		return nil, false, corruptf("page %q: revisions is not a directory", norm)
	}

	stageDir, err := os.MkdirTemp(pageDir, ".tmp-*")
	if err != nil {
		return nil, false, err
	}
	if err := os.Chmod(stageDir, 0o755); err != nil {
		_ = os.RemoveAll(stageDir)
		return nil, false, err
	}
	stageMoved := false
	defer func() {
		if !stageMoved {
			_ = os.RemoveAll(stageDir)
		}
	}()

	metaCopy := meta
	metaCopy.PublishedRevision = nextRev

	if err := writeFileSync(filepath.Join(stageDir, "page.md"), []byte(content), 0o644); err != nil {
		return nil, false, err
	}
	metaBytes, err := encodeJSON(metaCopy)
	if err != nil {
		return nil, false, err
	}
	if err := writeFileSync(filepath.Join(stageDir, "page.json"), metaBytes, 0o644); err != nil {
		return nil, false, err
	}
	if err := fsutil.SyncDir(stageDir); err != nil {
		return nil, false, err
	}
	if err := s.runFailpoint(failpointAfterStaging); err != nil {
		return nil, false, err
	}

	revName := fmt.Sprintf("%06d", nextRev)
	targetDir := filepath.Join(revisionsDir, revName)
	if tfi, err := os.Lstat(targetDir); err == nil {
		if nextRev == protectedRevision {
			return nil, false, corruptf("page %q: refusing to overwrite active revision %d", norm, nextRev)
		}
		if tfi.Mode()&os.ModeSymlink != 0 {
			return nil, false, corruptWrap(fsutil.ErrInvalidPath, "page %q: revision %d is a symlink", norm, nextRev)
		}
		// An unreferenced orphan left by an interrupted attempt may be replaced.
		if tfi.IsDir() {
			if err := os.RemoveAll(targetDir); err != nil {
				return nil, false, err
			}
		} else {
			if err := os.Remove(targetDir); err != nil {
				return nil, false, err
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	if err := os.Rename(stageDir, targetDir); err != nil {
		return nil, false, err
	}
	stageMoved = true
	if err := fsutil.SyncDir(revisionsDir); err != nil {
		return nil, false, err
	}
	if err := s.runFailpoint(failpointAfterRevisionRename); err != nil {
		return nil, false, err
	}
	if err := s.runFailpoint(failpointBeforeManifestRename); err != nil {
		return nil, false, err
	}

	manifest := CurrentManifest{
		SchemaVersion:   model.SchemaVersion,
		PageID:          pageID,
		CurrentRevision: nextRev,
	}
	currentPath, err := safeSub(pageDir, "current.json")
	if err != nil {
		return nil, false, corruptWrap(err, "page %q: current.json", norm)
	}
	if err := fsutil.WriteJSONAtomic(currentPath, manifest, 0o644); err != nil {
		committed := false
		if m, rerr := s.loadManifest(pageDir, norm); rerr == nil && m.PageID == pageID && m.CurrentRevision == nextRev {
			committed = true
		}
		return nil, committed, err
	}
	committed := true
	if err := s.runFailpoint(failpointAfterManifestRename); err != nil {
		return nil, committed, err
	}
	return &Snapshot{
		Meta:     metaCopy,
		Content:  content,
		Path:     norm,
		Revision: nextRev,
	}, committed, nil
}
