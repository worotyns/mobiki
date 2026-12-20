package index

import (
	"bytes"
	"encoding/json"
	"sort"
)

// Export renders the in-memory indexes as four readable JSON documents keyed
// by the cache filenames used in the data directory: pages.json, search.json,
// backlinks.json and authors.json. These cache files are optional and can be
// deleted at any time; the index is always rebuildable from published
// revisions.
func (idx *Index) Export() (map[string][]byte, error) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	records := make([]*PageRecord, 0, len(idx.pages))
	for _, entry := range idx.pages {
		records = append(records, copyRecord(&entry.record))
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].Path != records[j].Path {
			return records[i].Path < records[j].Path
		}
		return records[i].PageID < records[j].PageID
	})

	terms := make(map[string][]string, len(idx.searchPostings))
	for token, posting := range idx.searchPostings {
		paths := make([]string, 0, len(posting))
		for pageID := range posting {
			if entry := idx.pages[pageID]; entry != nil {
				paths = append(paths, entry.record.Path)
			}
		}
		if len(paths) == 0 {
			continue
		}
		sort.Strings(paths)
		terms[token] = paths
	}

	backlinks := make(map[string][]Backlink, len(idx.backlinks))
	for target, set := range idx.backlinks {
		list := make([]Backlink, 0, len(set))
		for pageID := range set {
			if entry := idx.pages[pageID]; entry != nil {
				list = append(list, Backlink{
					PageID: pageID,
					Path:   entry.record.Path,
					Title:  entry.record.Title,
				})
			}
		}
		if len(list) == 0 {
			continue
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Path != list[j].Path {
				return list[i].Path < list[j].Path
			}
			return list[i].PageID < list[j].PageID
		})
		backlinks[target] = list
	}

	authors := make(map[string]AuthorStats, len(idx.authors))
	for authorID := range idx.authors {
		authors[authorID] = idx.authorStatsLocked(authorID)
	}

	pagesDoc := struct {
		PageCount int           `json:"page_count"`
		Pages     []*PageRecord `json:"pages"`
	}{PageCount: len(records), Pages: records}
	searchDoc := struct {
		Terms map[string][]string `json:"terms"`
	}{Terms: terms}
	backlinksDoc := struct {
		Backlinks map[string][]Backlink `json:"backlinks"`
	}{Backlinks: backlinks}
	authorsDoc := struct {
		Authors map[string]AuthorStats `json:"authors"`
	}{Authors: authors}

	out := make(map[string][]byte, 4)
	for name, v := range map[string]any{
		"pages.json":     pagesDoc,
		"search.json":    searchDoc,
		"backlinks.json": backlinksDoc,
		"authors.json":   authorsDoc,
	} {
		data, err := marshalReadable(v)
		if err != nil {
			return nil, err
		}
		out[name] = data
	}
	return out, nil
}

func marshalReadable(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
