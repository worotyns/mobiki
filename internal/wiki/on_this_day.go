package wiki

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// OnThisDayEntry describes one published revision of a page that was edited on
// the same calendar day (month and day) as now in a previous year. All fields
// come from the matched revision's metadata; when a page was edited multiple
// times on that day in the same year, the newest matching revision is returned.
type OnThisDayEntry struct {
	PageID    string    `json:"page_id"`
	Path      string    `json:"path"`
	Title     string    `json:"title"`
	Revision  int       `json:"revision"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy string    `json:"updated_by"`
	Tags      []string  `json:"tags,omitempty"`
	// Year is the calendar year of UpdatedAt in the location of the now
	// argument passed to OnThisDay. It is used for grouping and sorting.
	Year int `json:"year"`
}

// OnThisDay returns published revisions edited on the same month and day as
// now, but in a different year. Calendar matching uses the location of now
// (normally the server's local time zone): UpdatedAt is converted with
// UpdatedAt.In(now.Location()) before comparing month, day and year.
//
// Only published revisions are scanned through the page store; drafts and
// autosaves are never considered. The scan reads revision metadata per request
// without parsing or rendering page content. Corrupt pages or revisions are
// logged and skipped so a single damaged page cannot fail the whole view. The
// result is sorted by year descending, then title (case-insensitive), title and
// path ascending. It is never nil; an empty slice is returned when nothing
// matches.
func (s *Service) OnThisDay(now time.Time) ([]OnThisDayEntry, error) {
	loc := now.Location()
	wantMonth, wantDay, wantYear := now.Month(), now.Day(), now.Year()

	paths, err := s.pages.ListPagePaths()
	if err != nil {
		return nil, fmt.Errorf("wiki: list pages for on this day: %w", mapStorageErr(err))
	}

	type entryKey struct {
		path string
		year int
	}
	best := make(map[entryKey]OnThisDayEntry)

	for _, path := range paths {
		infos, err := s.pages.ListRevisions(path)
		if err != nil {
			s.logger.Warn("wiki: on this day skipped corrupt page", "path", path, "error", err)
			continue
		}
		for _, info := range infos {
			meta := info.Meta
			if meta.UpdatedAt.IsZero() {
				s.logger.Warn("wiki: on this day skipped revision without timestamp",
					"path", path, "revision", info.Revision)
				continue
			}
			local := meta.UpdatedAt.In(loc)
			if local.Month() != wantMonth || local.Day() != wantDay || local.Year() == wantYear {
				continue
			}
			entry := OnThisDayEntry{
				PageID:    meta.PageID,
				Path:      path,
				Title:     meta.Title,
				Revision:  info.Revision,
				UpdatedAt: meta.UpdatedAt,
				UpdatedBy: meta.UpdatedBy,
				Tags:      cloneStrings(meta.Tags),
				Year:      local.Year(),
			}
			key := entryKey{path: path, year: local.Year()}
			if prev, ok := best[key]; ok {
				// Keep the newest revision from that day/year: compare
				// UpdatedAt first and fall back to the revision number.
				if entry.UpdatedAt.Before(prev.UpdatedAt) ||
					(entry.UpdatedAt.Equal(prev.UpdatedAt) && entry.Revision < prev.Revision) {
					continue
				}
			}
			best[key] = entry
		}
	}

	out := make([]OnThisDayEntry, 0, len(best))
	for _, entry := range best {
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Year != b.Year {
			return a.Year > b.Year
		}
		la, lb := strings.ToLower(a.Title), strings.ToLower(b.Title)
		if la != lb {
			return la < lb
		}
		if a.Title != b.Title {
			return a.Title < b.Title
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Revision < b.Revision
	})
	return out, nil
}
