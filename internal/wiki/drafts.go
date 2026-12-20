package wiki

import (
	"errors"
	"fmt"
	"time"

	"github.com/worotyns/mobiki/internal/markdown"
	"github.com/worotyns/mobiki/internal/model"
	"github.com/worotyns/mobiki/internal/storage"
)

// SaveDraft validates the active lock/token and draft version, normalizes the
// draft fields and atomically persists the draft. Only a real change bumps
// DraftVersion and extends the lock TTL to now + PageLockTTL. A storage error
// never extends the TTL.
func (s *Service) SaveDraft(authorID, pageID, token string, baseDraftVersion int, title string, tags []string, content string, blockIDs ...[]string) (*model.Draft, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()

	entry, err := s.requireLockLocked(pageID, authorID, token, now)
	if err != nil {
		return nil, time.Time{}, err
	}
	draft, err := s.drafts.LoadDraft(pageID)
	if err != nil {
		return nil, time.Time{}, mapStorageErr(err)
	}
	if err := s.checkDraftBaseLocked(draft); err != nil {
		return nil, time.Time{}, err
	}
	if baseDraftVersion != draft.DraftVersion {
		return nil, time.Time{}, draftConflictf("draft version %d does not match current %d", baseDraftVersion, draft.DraftVersion)
	}
	normTitle, err := normalizeTitle(title, false)
	if err != nil {
		return nil, time.Time{}, err
	}
	normTags, err := normalizeTags(tags)
	if err != nil {
		return nil, time.Time{}, err
	}
	reqIDs, idsProvided := explicitBlockIDs(blockIDs)
	doc, canonical, err := normalizeContentWithIDs(content, reqIDs, idsProvided)
	if err != nil {
		return nil, time.Time{}, err
	}
	newIDs := cloneStrings(markdown.BlockIDs(doc))

	// Identical normalized values: no version bump, no write, no TTL extension.
	existingTitle, existingTags, existingContent := draftNormalizedFields(draft)
	existingIDs, err := resolveDraftIDs(draft)
	if err != nil {
		return nil, time.Time{}, err
	}
	if existingTitle == normTitle && slicesEqualStrings(existingTags, normTags) &&
		existingContent == canonical && slicesEqualStrings(existingIDs, newIDs) {
		unchanged := cloneDraft(draft)
		unchanged.BlockIDs = cloneStrings(newIDs)
		return unchanged, entry.info.ExpiresAt, nil
	}

	updated := *draft
	updated.SchemaVersion = model.SchemaVersion
	updated.Title = normTitle
	updated.Tags = normTags
	updated.Content = canonical
	updated.BlockIDs = cloneStrings(newIDs)
	updated.DraftVersion = draft.DraftVersion + 1
	updated.UpdatedAt = now
	updated.UpdatedBy = authorID
	if err := s.drafts.SaveDraft(updated); err != nil {
		return nil, time.Time{}, mapStorageErr(err)
	}
	expires := now.Add(s.lockTTL())
	entry.info.ExpiresAt = expires
	return cloneDraft(&updated), expires, nil
}

// checkDraftBaseLocked verifies that the draft still corresponds to the current
// published state of its page (or that a new-page path is still free).
func (s *Service) checkDraftBaseLocked(draft *model.Draft) error {
	path, err := normalizePath(draft.Path)
	if err != nil {
		return draftConflictf("draft has invalid path: %v", err)
	}
	if draft.IsNew {
		if draft.BaseRevision != 0 {
			return draftConflictf("new-page draft has non-zero base revision %d", draft.BaseRevision)
		}
		exists, err := s.pages.HasPage(path)
		if err != nil {
			return mapStorageErr(err)
		}
		if exists {
			return draftConflictf("page %q was published while the draft was being edited", path)
		}
		conflict, err := s.pages.HasPathConflict(path)
		if err != nil {
			return mapStorageErr(err)
		}
		if conflict {
			return pathConflictf("draft path %q conflicts with an existing page", path)
		}
		return nil
	}
	if draft.BaseRevision < 1 {
		return draftConflictf("existing-page draft has invalid base revision %d", draft.BaseRevision)
	}
	current, err := s.pages.LoadCurrent(path)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return fmt.Errorf("%w: %w: %w: page %q no longer exists", ErrDraftConflict, ErrNotFound, storage.ErrNotFound, path)
		}
		return mapStorageErr(err)
	}
	if current.Meta.PageID != draft.PageID {
		return draftConflictf("page identity changed for %q", path)
	}
	if current.Meta.PublishedRevision != draft.BaseRevision {
		return draftConflictf("page %q is at revision %d, draft is based on revision %d", path, current.Meta.PublishedRevision, draft.BaseRevision)
	}
	return nil
}

func cloneDraft(d *model.Draft) *model.Draft {
	if d == nil {
		return nil
	}
	c := *d
	c.Tags = cloneStrings(d.Tags)
	if d.BlockIDs != nil {
		c.BlockIDs = append([]string{}, d.BlockIDs...)
	}
	return &c
}
