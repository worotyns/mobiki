package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/markdown"
	"github.com/worotyns/mobiki/internal/model"
)

// DraftStore stores unpublished working copies in drafts/<page_id>.json.
// Drafts are not part of the public page tree or indexes.
type DraftStore struct {
	dataDir    string
	draftsRoot string

	locks sync.Map // page_id -> *sync.Mutex
}

// NewDraftStore opens (and creates if needed) the drafts directory under
// dataDir.
func NewDraftStore(dataDir string) (*DraftStore, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("storage: data dir is empty")
	}
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	draftsRoot := filepath.Join(abs, "drafts")
	if err := os.MkdirAll(draftsRoot, 0o700); err != nil {
		return nil, err
	}
	fi, err := os.Lstat(draftsRoot)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: drafts directory must not be a symlink", fsutil.ErrInvalidPath)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("storage: %s is not a directory", draftsRoot)
	}
	if err := os.Chmod(draftsRoot, 0o700); err != nil {
		return nil, err
	}
	return &DraftStore{dataDir: abs, draftsRoot: draftsRoot}, nil
}

func (s *DraftStore) pageLock(pageID string) *sync.Mutex {
	v, _ := s.locks.LoadOrStore(pageID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func (s *DraftStore) draftPath(pageID string) (string, error) {
	p, err := fsutil.SafeJoin(s.draftsRoot, pageID+".json")
	if err != nil {
		return "", invalidf(err, "draft page id %q", pageID)
	}
	return p, nil
}

func validateDraftPath(path string) (string, error) {
	norm, err := fsutil.NormalizePagePath(path)
	if err != nil {
		return "", err
	}
	return norm, nil
}

func validateDraftForSave(d model.Draft) error {
	if err := fsutil.ValidatePageID(d.PageID); err != nil {
		return invalidf(err, "invalid draft page_id %q", d.PageID)
	}
	if d.SchemaVersion != model.SchemaVersion {
		return invalidf(nil, "unsupported draft schema_version %d", d.SchemaVersion)
	}
	if d.Path != "" {
		norm, err := validateDraftPath(d.Path)
		if err != nil {
			return invalidf(err, "invalid draft path %q", d.Path)
		}
		if norm != d.Path {
			return invalidf(nil, "draft path %q is not normalized", d.Path)
		}
	}
	if d.BlockIDs != nil {
		if err := validateDraftBlockIDs(d); err != nil {
			return invalidf(err, "draft %q: invalid block_ids", d.PageID)
		}
	}
	return nil
}

// validateDraftBlockIDs validates optional sidecar block_ids: every ID must be
// valid, unique and present 1:1 for the top-level blocks in Content. A nil
// BlockIDs slice is a legacy draft and is accepted without validation.
func validateDraftBlockIDs(d model.Draft) error {
	if d.BlockIDs == nil {
		return nil
	}
	seen := make(map[string]struct{}, len(d.BlockIDs))
	for i, id := range d.BlockIDs {
		if err := fsutil.ValidateBlockID(id); err != nil {
			return fmt.Errorf("block_ids[%d]: %w", i, err)
		}
		if _, dup := seen[id]; dup {
			return fmt.Errorf("duplicate block id %q in block_ids", id)
		}
		seen[id] = struct{}{}
	}
	doc, err := markdown.Parse(d.Content)
	if err != nil {
		return fmt.Errorf("parse markdown: %w", err)
	}
	if len(doc.Blocks) != len(d.BlockIDs) {
		return fmt.Errorf("block_ids length %d does not match %d content blocks", len(d.BlockIDs), len(doc.Blocks))
	}
	return nil
}

func validateLoadedDraft(d model.Draft, pageID string) error {
	if d.SchemaVersion != model.SchemaVersion {
		return corruptf("draft %q: unsupported schema_version %d", pageID, d.SchemaVersion)
	}
	if err := fsutil.ValidatePageID(d.PageID); err != nil {
		return corruptWrap(err, "draft %q: invalid page_id %q", pageID, d.PageID)
	}
	if d.PageID != pageID {
		return corruptf("draft %q: embedded page_id %q does not match filename", pageID, d.PageID)
	}
	if d.Path != "" {
		norm, err := validateDraftPath(d.Path)
		if err != nil {
			return corruptWrap(err, "draft %q: invalid path %q", pageID, d.Path)
		}
		if norm != d.Path {
			return corruptf("draft %q: path %q is not normalized", pageID, d.Path)
		}
	}
	if d.BlockIDs != nil {
		if err := validateDraftBlockIDs(d); err != nil {
			return corruptWrap(err, "draft %q: invalid block_ids", pageID)
		}
	}
	return nil
}

// LoadDraft loads drafts/<page_id>.json. A missing draft returns ErrNotFound;
// malformed or inconsistent data returns ErrCorrupt.
func (s *DraftStore) LoadDraft(pageID string) (*model.Draft, error) {
	if err := fsutil.ValidatePageID(pageID); err != nil {
		return nil, invalidf(err, "invalid page id %q", pageID)
	}
	mu := s.pageLock(pageID)
	mu.Lock()
	defer mu.Unlock()
	return s.loadDraftLocked(pageID)
}

func (s *DraftStore) loadDraftLocked(pageID string) (*model.Draft, error) {
	path, err := s.draftPath(pageID)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: draft %q", ErrNotFound, pageID)
		}
		return nil, corruptWrap(err, "draft %q: read", pageID)
	}
	var d model.Draft
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, corruptWrap(err, "draft %q: decode", pageID)
	}
	if err := validateLoadedDraft(d, pageID); err != nil {
		return nil, err
	}
	return &d, nil
}

// SaveDraft atomically writes drafts/<page_id>.json with fsync.
func (s *DraftStore) SaveDraft(d model.Draft) error {
	if err := validateDraftForSave(d); err != nil {
		return err
	}
	mu := s.pageLock(d.PageID)
	mu.Lock()
	defer mu.Unlock()

	path, err := s.draftPath(d.PageID)
	if err != nil {
		return err
	}
	return fsutil.WriteJSONAtomic(path, d, 0o600)
}

// DeleteDraft removes a draft. Deleting a missing draft is not an error.
func (s *DraftStore) DeleteDraft(pageID string) error {
	if err := fsutil.ValidatePageID(pageID); err != nil {
		return invalidf(err, "invalid page id %q", pageID)
	}
	mu := s.pageLock(pageID)
	mu.Lock()
	defer mu.Unlock()

	path, err := s.draftPath(pageID)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := fsutil.SyncDir(s.draftsRoot); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return nil
}

func draftTempPageID(name string) (string, bool) {
	if !strings.HasPrefix(name, ".") {
		return "", false
	}
	rest := strings.TrimPrefix(name, ".")
	idx := strings.Index(rest, ".json.tmp-")
	if idx <= 0 {
		return "", false
	}
	id := rest[:idx]
	if fsutil.ValidatePageID(id) != nil {
		return "", false
	}
	return id, true
}

// ListDrafts returns all valid drafts sorted by UpdatedAt descending (page_id
// ascending as a tie-breaker). Temporary files are ignored and cleaned up
// during scanning.
func (s *DraftStore) ListDrafts() ([]model.Draft, error) {
	entries, err := os.ReadDir(s.draftsRoot)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []model.Draft{}, nil
		}
		return nil, err
	}
	drafts := make([]model.Draft, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			if isTempName(name) {
				p := filepath.Join(s.draftsRoot, name)
				if id, ok := draftTempPageID(name); ok {
					mu := s.pageLock(id)
					mu.Lock()
					err := os.RemoveAll(p)
					mu.Unlock()
					if err != nil && !errors.Is(err, fs.ErrNotExist) {
						return nil, err
					}
				} else if err := os.RemoveAll(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return nil, err
				}
			}
			continue
		}
		if !e.Type().IsRegular() {
			continue
		}
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		pageID := strings.TrimSuffix(name, ".json")
		if err := fsutil.ValidatePageID(pageID); err != nil {
			return nil, corruptWrap(err, "draft file %q has invalid page id", name)
		}
		mu := s.pageLock(pageID)
		mu.Lock()
		d, err := s.loadDraftLocked(pageID)
		mu.Unlock()
		if err != nil {
			return nil, err
		}
		drafts = append(drafts, *d)
	}
	sortDraftsNewestFirst(drafts)
	return drafts, nil
}

// FindDraftsByPath returns all drafts whose path equals path, sorted by
// UpdatedAt descending.
func (s *DraftStore) FindDraftsByPath(path string) ([]model.Draft, error) {
	norm, err := normalizePagePath(path)
	if err != nil {
		return nil, err
	}
	all, err := s.ListDrafts()
	if err != nil {
		return nil, err
	}
	filtered := make([]model.Draft, 0)
	for _, d := range all {
		if d.Path == norm {
			filtered = append(filtered, d)
		}
	}
	sortDraftsNewestFirst(filtered)
	return filtered, nil
}

func sortDraftsNewestFirst(drafts []model.Draft) {
	sort.Slice(drafts, func(i, j int) bool {
		ti, tj := drafts[i].UpdatedAt, drafts[j].UpdatedAt
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return drafts[i].PageID < drafts[j].PageID
	})
}
