package wiki

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/worotyns/mobiki/internal/markdown"
	"github.com/worotyns/mobiki/internal/model"
	"github.com/worotyns/mobiki/internal/storage"
)

// LockInfo is the public view of an active edit lock. It never contains the
// lock token or its hash.
type LockInfo struct {
	PageID    string    `json:"page_id"`
	Path      string    `json:"path"`
	AuthorID  string    `json:"author_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

// EditorSession is returned when an author opens or creates an editor session.
type EditorSession struct {
	PageID        string    `json:"page_id"`
	Path          string    `json:"path"`
	Title         string    `json:"title"`
	Tags          []string  `json:"tags"`
	Content       string    `json:"content"`
	BlockIDs      []string  `json:"block_ids"`
	BaseRevision  int       `json:"base_revision"`
	DraftVersion  int       `json:"draft_version"`
	IsNew         bool      `json:"is_new"`
	LockToken     string    `json:"lock_token"`
	LockExpiresAt time.Time `json:"lock_expires_at"`
}

type lockEntry struct {
	info      LockInfo
	tokenHash [32]byte
}

func hashToken(token string) [32]byte {
	return sha256.Sum256([]byte(token))
}

func tokenMatches(hash [32]byte, token string) bool {
	candidate := hashToken(token)
	return subtle.ConstantTimeCompare(hash[:], candidate[:]) == 1
}

func (s *Service) generateLockToken() (string, [32]byte, error) {
	b, err := s.randomBytes(32)
	if err != nil {
		return "", [32]byte{}, fmt.Errorf("wiki: generate lock token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(b)
	return token, hashToken(token), nil
}

// generateUniqueLockTokenLocked generates a token that differs from the
// current lock token for pageID even if a deterministic test reader repeats
// the same bytes. It preserves the raw 32-byte base64url token format.
func (s *Service) generateUniqueLockTokenLocked(pageID string) (string, [32]byte, error) {
	b, err := s.randomBytes(32)
	if err != nil {
		return "", [32]byte{}, fmt.Errorf("wiki: generate lock token: %w", err)
	}
	original := append([]byte(nil), b...)
	for attempt := 0; attempt < 256; attempt++ {
		copy(b, original)
		if attempt > 0 {
			b[len(b)-1] = byte(int(original[len(b)-1]) + attempt)
		}
		token := base64.RawURLEncoding.EncodeToString(b)
		hash := hashToken(token)
		if existing := s.locks[pageID]; existing != nil && existing.tokenHash == hash {
			continue
		}
		return token, hash, nil
	}
	return "", [32]byte{}, errors.New("wiki: could not allocate a unique lock token")
}

func (s *Service) installLockLocked(pageID, path, authorID string, hash [32]byte, now time.Time) time.Time {
	expires := now.Add(s.lockTTL())
	s.locks[pageID] = &lockEntry{
		info: LockInfo{
			PageID:    pageID,
			Path:      path,
			AuthorID:  authorID,
			ExpiresAt: expires,
		},
		tokenHash: hash,
	}
	return expires
}

func (s *Service) pruneExpiredLocksLocked(now time.Time) {
	for pageID, entry := range s.locks {
		if !now.Before(entry.info.ExpiresAt) {
			delete(s.locks, pageID)
		}
	}
}

func (s *Service) activeLockByPageIDLocked(pageID string, now time.Time) *lockEntry {
	entry := s.locks[pageID]
	if entry == nil {
		return nil
	}
	if !now.Before(entry.info.ExpiresAt) {
		delete(s.locks, pageID)
		return nil
	}
	return entry
}

func (s *Service) activeLockByPathLocked(norm string, now time.Time) *lockEntry {
	s.pruneExpiredLocksLocked(now)
	var found *lockEntry
	for _, entry := range s.locks {
		if entry.info.Path != norm {
			continue
		}
		if found == nil || entry.info.PageID < found.info.PageID {
			found = entry
		}
	}
	return found
}

func (s *Service) requireLockLocked(pageID, authorID, token string, now time.Time) (*lockEntry, error) {
	entry := s.locks[pageID]
	if entry == nil {
		return nil, fmt.Errorf("%w: no active lock for page %q", ErrLockExpired, pageID)
	}
	if !now.Before(entry.info.ExpiresAt) {
		delete(s.locks, pageID)
		return nil, fmt.Errorf("%w: lock for page %q expired", ErrLockExpired, pageID)
	}
	if !tokenMatches(entry.tokenHash, token) {
		return nil, fmt.Errorf("%w: lock token does not match", ErrInvalidToken)
	}
	if entry.info.AuthorID != authorID {
		return nil, fmt.Errorf("%w: lock belongs to another author", ErrForbidden)
	}
	return entry, nil
}

// OpenEditor opens an editor session for an existing page, or resumes an
// existing new-page draft. If neither exists it returns ErrNotFound and never
// creates a page or draft. Other authors' active locks return *LockedError.
func (s *Service) OpenEditor(path, authorID string) (*EditorSession, error) {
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
	s.pruneExpiredLocksLocked(now)

	idx := s.currentIndex()
	if msg, bad := brokenMessage(idx, norm); bad {
		return nil, fmt.Errorf("%w: %s", ErrCorrupt, msg)
	}

	snap, err := s.pages.LoadCurrent(norm)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return s.openNewDraftEditorLocked(norm, authorID, now)
		}
		return nil, mapStorageErr(err)
	}

	pageID := snap.Meta.PageID
	if entry := s.activeLockByPageIDLocked(pageID, now); entry != nil && entry.info.AuthorID != authorID {
		return nil, &LockedError{Lock: entry.info}
	}
	if entry := s.activeLockByPathLocked(norm, now); entry != nil && entry.info.PageID != pageID && entry.info.AuthorID != authorID {
		return nil, &LockedError{Lock: entry.info}
	}

	var draft *model.Draft
	existing, err := s.drafts.LoadDraft(pageID)
	if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return nil, mapStorageErr(err)
	}
	if err == nil && existing != nil &&
		!existing.IsNew && existing.Path == norm && existing.BaseRevision == snap.Meta.PublishedRevision {
		draft = existing
	} else {
		doc, err := parseHydrated(snap.Content, snap.Meta.Blocks)
		if err != nil {
			return nil, fmt.Errorf("%w: parse page content: %w", ErrCorrupt, err)
		}
		fresh := &model.Draft{
			SchemaVersion: model.SchemaVersion,
			PageID:        pageID,
			Path:          norm,
			Title:         snap.Meta.Title,
			Tags:          cloneStrings(snap.Meta.Tags),
			BaseRevision:  snap.Meta.PublishedRevision,
			DraftVersion:  1,
			Content:       snap.Content,
			BlockIDs:      cloneStrings(markdown.BlockIDs(doc)),
			UpdatedAt:     now,
			UpdatedBy:     authorID,
			IsNew:         false,
		}
		token, hash, err := s.generateUniqueLockTokenLocked(pageID)
		if err != nil {
			return nil, err
		}
		if err := s.drafts.SaveDraft(*fresh); err != nil {
			return nil, mapStorageErr(err)
		}
		expires := s.installLockLocked(pageID, norm, authorID, hash, now)
		session := sessionFromDraft(fresh, norm, token, expires)
		return session, nil
	}

	token, hash, err := s.generateUniqueLockTokenLocked(pageID)
	if err != nil {
		return nil, err
	}
	expires := s.installLockLocked(pageID, norm, authorID, hash, now)
	return sessionFromDraft(draft, norm, token, expires), nil
}

func (s *Service) openNewDraftEditorLocked(norm, authorID string, now time.Time) (*EditorSession, error) {
	draft, err := s.findNewDraftByPathLocked(norm)
	if err != nil {
		return nil, err
	}
	if draft == nil {
		return nil, fmt.Errorf("%w: %w: no page or new-page draft for %q", ErrNotFound, storage.ErrNotFound, norm)
	}
	if entry := s.activeLockByPageIDLocked(draft.PageID, now); entry != nil && entry.info.AuthorID != authorID {
		return nil, &LockedError{Lock: entry.info}
	}
	if entry := s.activeLockByPathLocked(norm, now); entry != nil && entry.info.AuthorID != authorID {
		return nil, &LockedError{Lock: entry.info}
	}
	token, hash, err := s.generateUniqueLockTokenLocked(draft.PageID)
	if err != nil {
		return nil, err
	}
	expires := s.installLockLocked(draft.PageID, norm, authorID, hash, now)
	return sessionFromDraft(draft, norm, token, expires), nil
}

func (s *Service) findNewDraftByPathLocked(norm string) (*model.Draft, error) {
	drafts, err := s.drafts.FindDraftsByPath(norm)
	if err != nil {
		return nil, mapStorageErr(err)
	}
	for i := range drafts {
		d := drafts[i]
		if d.IsNew && d.BaseRevision == 0 {
			return &d, nil
		}
	}
	return nil, nil
}

func editorBlockIDs(draft *model.Draft) []string {
	ids := resolveDraftIDsLenient(draft)
	if ids == nil {
		return []string{}
	}
	return ids
}

func sessionFromDraft(draft *model.Draft, path, token string, expires time.Time) *EditorSession {
	if draft == nil {
		return nil
	}
	p := draft.Path
	if p == "" {
		p = path
	}
	return &EditorSession{
		PageID:        draft.PageID,
		Path:          p,
		Title:         draft.Title,
		Tags:          cloneStrings(draft.Tags),
		Content:       draft.Content,
		BlockIDs:      editorBlockIDs(draft),
		BaseRevision:  draft.BaseRevision,
		DraftVersion:  draft.DraftVersion,
		IsNew:         draft.IsNew,
		LockToken:     token,
		LockExpiresAt: expires,
	}
}

// StartNewPage explicitly creates (or resumes) a new-page draft without
// publishing anything in pages/. It validates the path and rejects existing
// pages and path conflicts.
func (s *Service) StartNewPage(path, authorID, title string) (*EditorSession, error) {
	norm, err := normalizePath(path)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(authorID) == "" {
		return nil, fmt.Errorf("%w: author id is required", ErrInvalidInput)
	}
	normTitle, err := normalizeTitle(title, false)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneExpiredLocksLocked(now)

	idx := s.currentIndex()
	if msg, bad := brokenMessage(idx, norm); bad {
		return nil, fmt.Errorf("%w: %s", ErrCorrupt, msg)
	}
	exists, err := s.pages.HasPage(norm)
	if err != nil {
		return nil, mapStorageErr(err)
	}
	if exists {
		return nil, pageExistsf("page %q already exists", norm)
	}
	conflict, err := s.pages.HasPathConflict(norm)
	if err != nil {
		return nil, mapStorageErr(err)
	}
	if conflict {
		return nil, pathConflictf("page path %q conflicts with an existing page", norm)
	}

	draft, err := s.findNewDraftByPathLocked(norm)
	if err != nil {
		return nil, err
	}
	if draft != nil {
		if entry := s.activeLockByPageIDLocked(draft.PageID, now); entry != nil && entry.info.AuthorID != authorID {
			return nil, &LockedError{Lock: entry.info}
		}
		if entry := s.activeLockByPathLocked(norm, now); entry != nil && entry.info.AuthorID != authorID {
			return nil, &LockedError{Lock: entry.info}
		}
		token, hash, err := s.generateUniqueLockTokenLocked(draft.PageID)
		if err != nil {
			return nil, err
		}
		expires := s.installLockLocked(draft.PageID, norm, authorID, hash, now)
		return sessionFromDraft(draft, norm, token, expires), nil
	}

	token, hash, err := s.generateLockToken()
	if err != nil {
		return nil, err
	}
	var pageID string
	for attempt := 0; attempt < 64; attempt++ {
		candidate, err := s.newPageID(attempt)
		if err != nil {
			return nil, err
		}
		if _, locked := s.locks[candidate]; locked {
			continue
		}
		if _, err := s.drafts.LoadDraft(candidate); err == nil {
			continue
		} else if !errors.Is(err, storage.ErrNotFound) && !errors.Is(err, storage.ErrInvalidInput) {
			return nil, mapStorageErr(err)
		}
		pageID = candidate
		break
	}
	if pageID == "" {
		return nil, errors.New("wiki: could not allocate a unique page id")
	}
	fresh := &model.Draft{
		SchemaVersion: model.SchemaVersion,
		PageID:        pageID,
		Path:          norm,
		Title:         normTitle,
		Tags:          []string{},
		BaseRevision:  0,
		DraftVersion:  1,
		Content:       "",
		BlockIDs:      []string{},
		UpdatedAt:     now,
		UpdatedBy:     authorID,
		IsNew:         true,
	}
	if err := s.drafts.SaveDraft(*fresh); err != nil {
		return nil, mapStorageErr(err)
	}
	expires := s.installLockLocked(pageID, norm, authorID, hash, now)
	return sessionFromDraft(fresh, norm, token, expires), nil
}

// LockStatus returns the active lock for pageID, if any. Expired locks are
// treated as absent and removed.
func (s *Service) LockStatus(pageID string) (LockInfo, bool) {
	if strings.TrimSpace(pageID) == "" {
		return LockInfo{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneExpiredLocksLocked(now)
	entry := s.activeLockByPageIDLocked(pageID, now)
	if entry == nil {
		return LockInfo{}, false
	}
	return entry.info, true
}

// LockStatusByPath returns the active lock for path, if any. Expired locks are
// treated as absent and removed.
func (s *Service) LockStatusByPath(path string) (LockInfo, bool) {
	norm, err := normalizePath(path)
	if err != nil {
		return LockInfo{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	entry := s.activeLockByPathLocked(norm, now)
	if entry == nil {
		return LockInfo{}, false
	}
	return entry.info, true
}

// Heartbeat validates an active lock and token and returns the current expiry.
// It never extends the TTL. Author binding is checked by
// HeartbeatForAuthor; this helper checks only the lock token.
func (s *Service) Heartbeat(pageID, token string) (time.Time, error) {
	return s.heartbeat("", pageID, token)
}

// HeartbeatForAuthor validates an active lock, its token and that the lock
// belongs to authorID. It never extends the TTL.
func (s *Service) HeartbeatForAuthor(authorID, pageID, token string) (time.Time, error) {
	if strings.TrimSpace(authorID) == "" {
		return time.Time{}, fmt.Errorf("%w: author id is required", ErrForbidden)
	}
	return s.heartbeat(authorID, pageID, token)
}

func (s *Service) heartbeat(authorID, pageID, token string) (time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	entry := s.locks[pageID]
	if entry == nil {
		return time.Time{}, fmt.Errorf("%w: no active lock for page %q", ErrLockExpired, pageID)
	}
	if !now.Before(entry.info.ExpiresAt) {
		delete(s.locks, pageID)
		return time.Time{}, fmt.Errorf("%w: lock for page %q expired", ErrLockExpired, pageID)
	}
	if !tokenMatches(entry.tokenHash, token) {
		return time.Time{}, fmt.Errorf("%w: lock token does not match", ErrInvalidToken)
	}
	if authorID != "" && entry.info.AuthorID != authorID {
		return time.Time{}, fmt.Errorf("%w: lock belongs to another author", ErrForbidden)
	}
	return entry.info.ExpiresAt, nil
}

// AbortEditor releases an editor lock owned by authorID (with matching token)
// and deletes its draft. It is used to clean up after failed scripted/MCP
// create or edit operations so abandoned drafts and locks do not linger. If
// the lock already expired, the caller's draft is still removed; an active
// lock owned by someone else is never touched.
func (s *Service) AbortEditor(pageID, authorID, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if entry, ok := s.locks[pageID]; ok {
		if now.Before(entry.info.ExpiresAt) {
			if entry.info.AuthorID != authorID {
				return fmt.Errorf("%w: lock belongs to another author", ErrForbidden)
			}
			if !tokenMatches(entry.tokenHash, token) {
				return fmt.Errorf("%w: lock token does not match", ErrInvalidToken)
			}
		}
		delete(s.locks, pageID)
	}
	if err := s.drafts.DeleteDraft(pageID); err != nil && !errors.Is(err, storage.ErrNotFound) {
		return mapStorageErr(err)
	}
	return nil
}

// ReleaseLock removes the active lock only when the token matches.
func (s *Service) ReleaseLock(pageID, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	entry := s.locks[pageID]
	if entry == nil {
		return fmt.Errorf("%w: no active lock for page %q", ErrLockExpired, pageID)
	}
	if !now.Before(entry.info.ExpiresAt) {
		delete(s.locks, pageID)
		return fmt.Errorf("%w: lock for page %q expired", ErrLockExpired, pageID)
	}
	if !tokenMatches(entry.tokenHash, token) {
		return fmt.Errorf("%w: invalid lock token", ErrInvalidToken)
	}
	delete(s.locks, pageID)
	return nil
}
