package wiki

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/worotyns/mobiki/internal/markdown"
	"github.com/worotyns/mobiki/internal/model"
	"github.com/worotyns/mobiki/internal/storage"
)

// Publish explicitly publishes the saved draft as a new immutable revision.
// The order of operations is: lock validation, draft validation, request
// normalization and draft comparison, metadata construction, atomic storage
// write, index update (with rebuild on failure), best-effort cache write,
// draft deletion and lock release.
func (s *Service) Publish(authorID, pageID, token string, expectedRevision, draftVersion int, title string, tags []string, content string, blockIDs ...[]string) (*PublishResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()

	if _, err := s.requireLockLocked(pageID, authorID, token, now); err != nil {
		return nil, err
	}
	draft, err := s.drafts.LoadDraft(pageID)
	if err != nil {
		return nil, mapStorageErr(err)
	}
	if draft.DraftVersion != draftVersion {
		return nil, draftConflictf("draft version %d does not match current %d", draftVersion, draft.DraftVersion)
	}
	if err := validatePublishDraftState(draft, expectedRevision); err != nil {
		return nil, err
	}
	path, err := normalizePath(draft.Path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDraftConflict, err)
	}

	normTitle, err := normalizeTitle(title, true)
	if err != nil {
		return nil, err
	}
	normTags, err := normalizeTags(tags)
	if err != nil {
		return nil, err
	}
	doc, canonical, err := normalizePublishContent(content, draft, blockIDs...)
	if err != nil {
		return nil, err
	}
	draftIDs, err := resolveDraftIDs(draft)
	if err != nil {
		return nil, err
	}
	if !draftMatches(normTitle, normTags, canonical, draft) ||
		!slicesEqualStrings(draftIDs, markdown.BlockIDs(doc)) {
		return nil, draftMismatchf("publish request differs from the saved draft; save the draft first")
	}

	var meta model.PageMeta
	if expectedRevision == 0 {
		idx := s.currentIndex()
		if msg, bad := brokenMessage(idx, path); bad {
			return nil, fmt.Errorf("%w: %s", ErrCorrupt, msg)
		}
		exists, err := s.pages.HasPage(path)
		if err != nil {
			return nil, mapStorageErr(err)
		}
		if exists {
			return nil, pageExistsf("page %q already exists", path)
		}
		conflict, err := s.pages.HasPathConflict(path)
		if err != nil {
			return nil, mapStorageErr(err)
		}
		if conflict {
			return nil, pathConflictf("page path %q conflicts with an existing page", path)
		}
		blocks := make([]model.BlockMeta, 0, len(doc.Blocks))
		for _, block := range doc.Blocks {
			blocks = append(blocks, model.BlockMeta{
				ID:        block.ID,
				Type:      block.Type,
				CreatedBy: authorID,
				CreatedAt: now,
				UpdatedBy: authorID,
				UpdatedAt: now,
			})
		}
		meta = model.PageMeta{
			SchemaVersion:     model.SchemaVersion,
			PageID:            pageID,
			Path:              path,
			Title:             normTitle,
			CreatedAt:         now,
			UpdatedAt:         now,
			CreatedBy:         authorID,
			UpdatedBy:         authorID,
			PublishedRevision: 1,
			Tags:              normTags,
			Blocks:            blocks,
			Assets:            markdown.AssetIDs(doc),
		}
		snap, err := s.pages.CreatePage(path, pageID, meta, canonical)
		if err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return nil, fmt.Errorf("%w: %w: %w", ErrPageExists, ErrConflict, err)
			}
			return nil, mapStorageErr(err)
		}
		meta = snap.Meta
	} else {
		current, err := s.pages.LoadCurrent(path)
		if err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return nil, revisionConflictf("page %q no longer exists", path)
			}
			return nil, mapStorageErr(err)
		}
		if current.Meta.PageID != pageID {
			return nil, revisionConflictf("page %q has page id %q, expected %q", path, current.Meta.PageID, pageID)
		}
		if current.Meta.PublishedRevision != expectedRevision {
			return nil, revisionConflictf("page %q expected revision %d, current is %d", path, expectedRevision, current.Meta.PublishedRevision)
		}
		prevDoc, err := parseHydrated(current.Content, current.Meta.Blocks)
		if err != nil {
			return nil, fmt.Errorf("%w: parse current revision: %w", ErrCorrupt, err)
		}
		meta = model.PageMeta{
			SchemaVersion:     model.SchemaVersion,
			PageID:            pageID,
			Path:              path,
			Title:             normTitle,
			CreatedAt:         current.Meta.CreatedAt,
			UpdatedAt:         now,
			CreatedBy:         current.Meta.CreatedBy,
			UpdatedBy:         authorID,
			PublishedRevision: expectedRevision + 1,
			Tags:              normTags,
			Blocks:            buildUpdatedBlockMetas(prevDoc, current.Meta, doc, authorID, now),
			Assets:            markdown.AssetIDs(doc),
		}
		snap, err := s.pages.PublishRevision(path, pageID, expectedRevision, meta, canonical)
		if err != nil {
			if errors.Is(err, storage.ErrConflict) {
				return nil, fmt.Errorf("%w: %w: %w", ErrRevisionConflict, ErrConflict, err)
			}
			return nil, mapStorageErr(err)
		}
		meta = snap.Meta
	}

	if err := s.applyPublishedLocked(meta, doc); err != nil {
		return nil, err
	}
	s.saveCacheBestEffort(s.currentIndex())
	s.deleteDraftBestEffort(pageID)
	delete(s.locks, pageID)
	return &PublishResult{
		PageID:   pageID,
		Path:     path,
		Revision: meta.PublishedRevision,
		URL:      "/" + path,
	}, nil
}

// normalizePublishContent resolves block IDs for a publish request. Explicit
// block_ids are authoritative. Without them, legacy markers in the content are
// preserved; otherwise the saved draft's block_ids are reused when the block
// count matches (transitional edit-before-#14 compatibility); finally IDs are
// generated deterministically from the content.
func normalizePublishContent(raw string, draft *model.Draft, blockIDs ...[]string) (model.Document, string, error) {
	reqIDs, provided := explicitBlockIDs(blockIDs)
	if provided {
		return normalizeContentWithIDs(raw, reqIDs, true)
	}
	rawDoc, err := markdown.Parse(raw)
	if err != nil {
		return model.Document{}, "", fmt.Errorf("%w: parse markdown: %w", ErrInvalidDocument, err)
	}
	if allBlocksHaveIDs(rawDoc) {
		return normalizeContentWithIDs(raw, nil, false)
	}
	if draft != nil {
		if draftIDs, derr := resolveDraftIDs(draft); derr == nil && len(draftIDs) == len(rawDoc.Blocks) {
			if doc, canonical, err := normalizeContentWithIDs(raw, draftIDs, true); err == nil {
				return doc, canonical, nil
			}
		}
	}
	return normalizeContentWithIDs(raw, nil, false)
}

func validatePublishDraftState(draft *model.Draft, expectedRevision int) error {
	if expectedRevision < 0 {
		return draftConflictf("expected revision must be >= 0, got %d", expectedRevision)
	}
	if expectedRevision == 0 {
		if !draft.IsNew || draft.BaseRevision != 0 {
			return draftConflictf("expected a new-page draft with base revision 0")
		}
		return nil
	}
	if draft.IsNew {
		return draftConflictf("expected an existing-page draft for revision %d, got a new-page draft", expectedRevision)
	}
	if draft.BaseRevision != expectedRevision {
		return draftConflictf("draft base revision %d does not match expected revision %d", draft.BaseRevision, expectedRevision)
	}
	return nil
}

func (s *Service) applyPublishedLocked(meta model.PageMeta, doc model.Document) error {
	idx := s.currentIndex()
	if err := idx.ApplyRevision(meta, doc); err != nil {
		s.logger.Error("wiki: applying revision to index failed; rebuilding indexes",
			"path", meta.Path, "revision", meta.PublishedRevision, "error", err)
		if rerr := s.reloadLocked(); rerr != nil {
			s.logger.Error("wiki: index rebuild failed", "error", rerr)
			return fmt.Errorf("wiki: update index: %w (rebuild failed: %v)", err, rerr)
		}
		return fmt.Errorf("wiki: update index: %w", err)
	}
	return nil
}

func (s *Service) deleteDraftBestEffort(pageID string) {
	if err := s.drafts.DeleteDraft(pageID); err != nil {
		s.logger.Warn("wiki: delete draft after publish failed", "page_id", pageID, "error", err)
	}
}

func buildUpdatedBlockMetas(prevDoc model.Document, prevMeta model.PageMeta, newDoc model.Document, authorID string, now time.Time) []model.BlockMeta {
	prevBlocks := blocksByID(prevDoc)
	prevMetaByID := blockMetaByID(prevMeta.Blocks)
	out := make([]model.BlockMeta, 0, len(newDoc.Blocks))
	for _, block := range newDoc.Blocks {
		prevBlock, hadPrevBlock := prevBlocks[block.ID]
		prevBlockMeta, hadPrevMeta := prevMetaByID[block.ID]
		if hadPrevBlock && hadPrevMeta &&
			prevBlock.Type == block.Type &&
			markdown.BlockHash(prevBlock) == markdown.BlockHash(block) {
			preserved := prevBlockMeta
			preserved.ID = block.ID
			preserved.Type = block.Type
			out = append(out, preserved)
			continue
		}
		if hadPrevBlock {
			createdBy := authorID
			createdAt := now
			if hadPrevMeta {
				createdBy = prevBlockMeta.CreatedBy
				createdAt = prevBlockMeta.CreatedAt
			}
			out = append(out, model.BlockMeta{
				ID:        block.ID,
				Type:      block.Type,
				CreatedBy: createdBy,
				CreatedAt: createdAt,
				UpdatedBy: authorID,
				UpdatedAt: now,
			})
			continue
		}
		// New block ID (including blocks re-added after being deleted in the
		// previous revision): the publishing author created it now.
		out = append(out, model.BlockMeta{
			ID:        block.ID,
			Type:      block.Type,
			CreatedBy: authorID,
			CreatedAt: now,
			UpdatedBy: authorID,
			UpdatedAt: now,
		})
	}
	return out
}

func buildRestoredBlockMetas(currentDoc, targetDoc model.Document, currentMeta, targetMeta model.PageMeta, authorID string, now time.Time) []model.BlockMeta {
	currentBlocks := blocksByID(currentDoc)
	currentMetaByID := blockMetaByID(currentMeta.Blocks)
	targetMetaByID := blockMetaByID(targetMeta.Blocks)
	out := make([]model.BlockMeta, 0, len(targetDoc.Blocks))
	for _, block := range targetDoc.Blocks {
		curBlock, hadCurBlock := currentBlocks[block.ID]
		if hadCurBlock &&
			curBlock.Type == block.Type &&
			markdown.BlockHash(curBlock) == markdown.BlockHash(block) {
			if curMeta, ok := currentMetaByID[block.ID]; ok {
				preserved := curMeta
				preserved.ID = block.ID
				preserved.Type = block.Type
				out = append(out, preserved)
				continue
			}
		}
		createdBy := authorID
		createdAt := now
		if targetMeta, ok := targetMetaByID[block.ID]; ok && targetMeta.CreatedBy != "" {
			createdBy = targetMeta.CreatedBy
			createdAt = targetMeta.CreatedAt
		} else if curMeta, ok := currentMetaByID[block.ID]; ok && curMeta.CreatedBy != "" {
			createdBy = curMeta.CreatedBy
			createdAt = curMeta.CreatedAt
		}
		out = append(out, model.BlockMeta{
			ID:        block.ID,
			Type:      block.Type,
			CreatedBy: createdBy,
			CreatedAt: createdAt,
			UpdatedBy: authorID,
			UpdatedAt: now,
		})
	}
	return out
}

func blocksByID(doc model.Document) map[string]model.Block {
	out := make(map[string]model.Block, len(doc.Blocks))
	for _, block := range doc.Blocks {
		if block.ID != "" {
			out[block.ID] = block
		}
	}
	return out
}

func blockMetaByID(blocks []model.BlockMeta) map[string]model.BlockMeta {
	out := make(map[string]model.BlockMeta, len(blocks))
	for _, block := range blocks {
		if block.ID != "" {
			out[block.ID] = block
		}
	}
	return out
}

// Restore publishes a new revision based on an older revision. It is rejected
// when the page has an active (unexpired) edit lock, when expectedRevision does
// not match the current page revision, or when revision is missing/current.
// Newer revisions remain in history.
func (s *Service) Restore(path string, revision int, authorID string, expectedRevision int) (*PublishResult, error) {
	norm, err := normalizePath(path)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(authorID) == "" {
		return nil, fmt.Errorf("%w: author id is required", ErrInvalidInput)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()

	if entry := s.activeLockByPathLocked(norm, now); entry != nil {
		return nil, &LockedError{Lock: entry.info}
	}
	idx := s.currentIndex()
	if msg, bad := brokenMessage(idx, norm); bad {
		return nil, fmt.Errorf("%w: %s", ErrCorrupt, msg)
	}
	current, err := s.pages.LoadCurrent(norm)
	if err != nil {
		return nil, mapStorageErr(err)
	}
	if entry := s.activeLockByPageIDLocked(current.Meta.PageID, now); entry != nil {
		return nil, &LockedError{Lock: entry.info}
	}
	if current.Meta.PublishedRevision != expectedRevision {
		return nil, revisionConflictf("page %q expected revision %d, current is %d", norm, expectedRevision, current.Meta.PublishedRevision)
	}
	if revision == current.Meta.PublishedRevision {
		return nil, fmt.Errorf("%w: revision %d is already the current revision", ErrConflict, revision)
	}
	target, err := s.pages.LoadRevision(norm, revision)
	if err != nil {
		return nil, mapStorageErr(err)
	}
	currentDoc, err := parseHydrated(current.Content, current.Meta.Blocks)
	if err != nil {
		return nil, fmt.Errorf("%w: parse current revision: %w", ErrCorrupt, err)
	}
	targetDoc, err := parseHydrated(target.Content, target.Meta.Blocks)
	if err != nil {
		return nil, fmt.Errorf("%w: parse revision %d: %w", ErrCorrupt, revision, err)
	}
	if err := markdown.ValidateForPublish(targetDoc); err != nil {
		return nil, fmt.Errorf("%w: validate revision %d: %w", ErrCorrupt, revision, err)
	}
	canonical, err := markdown.Serialize(targetDoc)
	if err != nil {
		return nil, fmt.Errorf("%w: serialize revision %d: %w", ErrCorrupt, revision, err)
	}
	meta := model.PageMeta{
		SchemaVersion:     model.SchemaVersion,
		PageID:            current.Meta.PageID,
		Path:              norm,
		Title:             target.Meta.Title,
		CreatedAt:         current.Meta.CreatedAt,
		UpdatedAt:         now,
		CreatedBy:         current.Meta.CreatedBy,
		UpdatedBy:         authorID,
		PublishedRevision: expectedRevision + 1,
		Tags:              cloneStrings(target.Meta.Tags),
		Blocks:            buildRestoredBlockMetas(currentDoc, targetDoc, current.Meta, target.Meta, authorID, now),
		Assets:            markdown.AssetIDs(targetDoc),
	}
	snap, err := s.pages.PublishRevision(norm, current.Meta.PageID, expectedRevision, meta, canonical)
	if err != nil {
		if errors.Is(err, storage.ErrConflict) {
			return nil, fmt.Errorf("%w: %w: %w", ErrRevisionConflict, ErrConflict, err)
		}
		return nil, mapStorageErr(err)
	}
	meta = snap.Meta
	if err := s.applyPublishedLocked(meta, targetDoc); err != nil {
		return nil, err
	}
	s.saveCacheBestEffort(s.currentIndex())
	s.deleteDraftBestEffort(current.Meta.PageID)
	return &PublishResult{
		PageID:   meta.PageID,
		Path:     norm,
		Revision: meta.PublishedRevision,
		URL:      "/" + norm,
	}, nil
}
