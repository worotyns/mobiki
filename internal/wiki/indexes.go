package wiki

import (
	"path/filepath"
	"strconv"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/index"
	"github.com/worotyns/mobiki/internal/model"
	"github.com/worotyns/mobiki/internal/storage"
)

type loadedRevision struct {
	snapshot *storage.Snapshot
	doc      model.Document
}

type loadedPage struct {
	path string
	revs []loadedRevision
}

// Load scans pages/, builds all in-memory indexes from the authoritative
// revision files and writes the best-effort disk cache. Corrupt pages are
// recorded via index.SetBroken and logged without failing the whole load.
func (s *Service) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadLocked()
}

// RebuildIndexes manually refreshes indexes from files (for example after
// external edits), atomically swaps the index pointer and refreshes the cache.
func (s *Service) RebuildIndexes() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadLocked()
}

func (s *Service) reloadLocked() error {
	idx, err := s.buildIndexLocked()
	if err != nil {
		return err
	}
	s.idx.Store(idx)
	s.saveCacheBestEffort(idx)
	return nil
}

func (s *Service) buildIndexLocked() (*index.Index, error) {
	paths, err := s.pages.ListPagePaths()
	if err != nil {
		return nil, mapStorageErr(err)
	}
	broken := make(map[string]string)
	good := make([]loadedPage, 0, len(paths))
	for _, path := range paths {
		infos, err := s.pages.ListRevisions(path)
		if err != nil {
			broken[path] = err.Error()
			continue
		}
		page := loadedPage{path: path, revs: make([]loadedRevision, 0, len(infos))}
		failed := false
		for _, info := range infos {
			snap, err := s.pages.LoadRevision(path, info.Revision)
			if err != nil {
				broken[path] = err.Error()
				failed = true
				break
			}
			doc, err := parseHydrated(snap.Content, snap.Meta.Blocks)
			if err != nil {
				broken[path] = "parse revision " + strconv.Itoa(info.Revision) + ": " + err.Error()
				failed = true
				break
			}
			page.revs = append(page.revs, loadedRevision{snapshot: snap, doc: doc})
		}
		if failed {
			continue
		}
		if len(page.revs) == 0 {
			broken[path] = "page has no revisions"
			continue
		}
		good = append(good, page)
	}

	// ApplyRevision validates before mutating, but if a later revision of a
	// page fails (for example duplicate block IDs in externally edited data)
	// earlier revisions of that page could already be indexed. Rebuild from
	// scratch excluding broken pages to keep the index atomic and clean.
	excluded := make(map[string]bool)
	for {
		idx := index.New()
		failedPath := ""
		var failedErr error
		for _, page := range good {
			if excluded[page.path] {
				continue
			}
			pageFailed := false
			for _, rev := range page.revs {
				if err := idx.ApplyRevision(rev.snapshot.Meta, rev.doc); err != nil {
					failedPath = page.path
					failedErr = err
					pageFailed = true
					break
				}
			}
			if pageFailed {
				break
			}
		}
		if failedPath == "" {
			for path, msg := range broken {
				idx.SetBroken(path, msg)
			}
			for path := range broken {
				s.logger.Warn("wiki: corrupt or unindexable page", "path", path, "error", broken[path])
			}
			return idx, nil
		}
		excluded[failedPath] = true
		if failedErr == nil {
			broken[failedPath] = "failed to index page"
		} else {
			broken[failedPath] = failedErr.Error()
		}
	}
}

func (s *Service) saveCacheBestEffort(idx *index.Index) {
	if idx == nil {
		return
	}
	files, err := idx.Export()
	if err != nil {
		s.logger.Warn("wiki: export index cache failed", "error", err)
		return
	}
	for _, name := range []string{"pages.json", "search.json", "backlinks.json", "authors.json"} {
		data, ok := files[name]
		if !ok {
			continue
		}
		path, err := fsutil.SafeJoin(s.dataDir, filepath.Join("indexes", name))
		if err != nil {
			s.logger.Warn("wiki: unsafe index cache path", "file", name, "error", err)
			continue
		}
		if err := fsutil.WriteFileAtomic(path, data, 0o644); err != nil {
			s.logger.Warn("wiki: write index cache failed", "file", name, "error", err)
		}
	}
}
