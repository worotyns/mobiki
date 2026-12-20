package wiki

import (
	"fmt"

	"github.com/worotyns/mobiki/internal/diff"
	"github.com/worotyns/mobiki/internal/model"
)

// DiffRevision carries the revision number and metadata captured in a diff.
type DiffRevision struct {
	Revision int
	Meta     model.PageMeta
}

// DiffView is the read model for comparing two revisions of a page.
type DiffView struct {
	Path string
	From DiffRevision
	To   DiffRevision
	Diff diff.Result
}

// Diff compares two immutable revisions of path using their raw page.md
// content. It never rewrites or normalizes the stored content, so legacy
// revisions with block markers diff verbatim against newer clean revisions.
func (s *Service) Diff(path string, from, to int) (*DiffView, error) {
	norm, err := normalizePath(path)
	if err != nil {
		return nil, err
	}
	idx := s.currentIndex()
	if msg, bad := brokenMessage(idx, norm); bad {
		return nil, fmt.Errorf("%w: %s", ErrCorrupt, msg)
	}
	if from < 1 || to < 1 {
		return nil, fmt.Errorf("%w: page %q revision range %d..%d", ErrRevisionNotFound, norm, from, to)
	}
	fromSnap, err := s.pages.LoadRevision(norm, from)
	if err != nil {
		return nil, mapStorageErr(err)
	}
	toSnap := fromSnap
	if to != from {
		toSnap, err = s.pages.LoadRevision(norm, to)
		if err != nil {
			return nil, mapStorageErr(err)
		}
	}
	return &DiffView{
		Path: norm,
		From: DiffRevision{Revision: fromSnap.Revision, Meta: fromSnap.Meta},
		To:   DiffRevision{Revision: toSnap.Revision, Meta: toSnap.Meta},
		Diff: diff.Diff(fromSnap.Content, toSnap.Content, diff.DefaultContext),
	}, nil
}
