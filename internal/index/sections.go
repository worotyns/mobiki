package index

import (
	"sort"
	"strings"
	"time"

	"github.com/worotyns/mobiki/internal/fsutil"
)

// SectionSummary describes a derived section prefix: a path segment below a
// prefix that contains at least one published page at that path or deeper.
// Counts and timestamps are computed from the current index records; sections
// are never stored as separate files or sources of truth.
type SectionSummary struct {
	// Path is the full section prefix (for example "lokale" or
	// "lokale/knajpy").
	Path string `json:"path"`
	// DirectPageCount is the number of pages exactly one segment below Path.
	DirectPageCount int `json:"direct_page_count"`
	// TotalPages counts every page at Path or anywhere below it.
	TotalPages int `json:"total_pages"`
	// LastUpdated is the newest UpdatedAt among the pages in the subtree.
	LastUpdated time.Time `json:"last_updated"`
}

func normalizeSectionPrefix(prefix string) (string, bool) {
	if prefix == "" {
		return "", true
	}
	norm, err := fsutil.NormalizePagePath(prefix)
	if err != nil {
		return "", false
	}
	return norm, true
}

// DirectChildren returns page records that are direct children of prefix: the
// pages exactly one path segment below prefix. For the root prefix ("") it
// returns top-level pages, excluding the legacy "home" page. Records are
// sorted deterministically by case-insensitive title, then path and page ID.
// Returned records are copies safe for callers to modify.
func (idx *Index) DirectChildren(prefix string) []*PageRecord {
	p, ok := normalizeSectionPrefix(prefix)
	if !ok {
		return nil
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	out := make([]*PageRecord, 0)
	for _, entry := range idx.pages {
		rec := &entry.record
		if p == "" {
			if strings.Contains(rec.Path, "/") || rec.Path == "home" {
				continue
			}
		} else {
			rest, ok := strings.CutPrefix(rec.Path, p+"/")
			if !ok || rest == "" || strings.Contains(rest, "/") {
				continue
			}
		}
		out = append(out, copyRecord(rec))
	}
	sort.Slice(out, func(i, j int) bool {
		ti := strings.ToLower(out[i].Title)
		tj := strings.ToLower(out[j].Title)
		if ti != tj {
			return ti < tj
		}
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].PageID < out[j].PageID
	})
	return out
}

// ChildSections returns the direct child sections of prefix, sorted by path.
// A section exists for every first path segment below prefix that has at
// least one published page at that path or deeper. For the root prefix ("")
// top-level sections are returned and the legacy "home" page (and its
// subtree) is excluded. A top-level page without children is still a section
// with TotalPages == 1.
func (idx *Index) ChildSections(prefix string) []SectionSummary {
	p, ok := normalizeSectionPrefix(prefix)
	if !ok {
		return nil
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	type accumulator struct {
		direct int
		total  int
		last   time.Time
	}
	groups := make(map[string]*accumulator)
	for _, entry := range idx.pages {
		path := entry.record.Path
		var childPath, restFromChild string
		if p == "" {
			first, rest, _ := strings.Cut(path, "/")
			if first == "home" {
				continue
			}
			childPath = first
			restFromChild = rest
		} else {
			rem, ok := strings.CutPrefix(path, p+"/")
			if !ok || rem == "" {
				continue
			}
			first, rest, _ := strings.Cut(rem, "/")
			childPath = p + "/" + first
			restFromChild = rest
		}
		acc := groups[childPath]
		if acc == nil {
			acc = &accumulator{}
			groups[childPath] = acc
		}
		acc.total++
		if restFromChild != "" && !strings.Contains(restFromChild, "/") {
			acc.direct++
		}
		if entry.record.UpdatedAt.After(acc.last) {
			acc.last = entry.record.UpdatedAt
		}
	}
	out := make([]SectionSummary, 0, len(groups))
	for path, acc := range groups {
		out = append(out, SectionSummary{
			Path:            path,
			DirectPageCount: acc.direct,
			TotalPages:      acc.total,
			LastUpdated:     acc.last,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Path < out[j].Path
	})
	return out
}

// HasDescendants reports whether any published page exists strictly below
// prefix (path "prefix/..."). For the root prefix ("") it reports whether any
// non-"home" page exists. It is used to distinguish a section auto-index from
// a 404 without creating any page or directory.
func (idx *Index) HasDescendants(prefix string) bool {
	p, ok := normalizeSectionPrefix(prefix)
	if !ok {
		return false
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	for _, entry := range idx.pages {
		path := entry.record.Path
		if p == "" {
			first, _, _ := strings.Cut(path, "/")
			if first != "home" {
				return true
			}
			continue
		}
		if strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}
