// Package wiki implements the service layer for Mobiki pages, editing locks,
// drafts/autosave, publishing, revision restore and rebuildable indexes.
//
// HTTP handlers should call this package instead of touching filesystem
// storage or the in-memory index directly.
package wiki

import (
	"errors"
	"fmt"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/storage"
)

var (
	// ErrNotFound indicates that a page, draft or requested resource does not exist.
	ErrNotFound = errors.New("wiki: not found")
	// ErrCorrupt indicates that on-disk data or an indexed page is corrupt.
	ErrCorrupt = errors.New("wiki: corrupt data")
	// ErrConflict indicates a generic state conflict.
	ErrConflict = errors.New("wiki: conflict")
	// ErrRevisionConflict indicates a stale expected page revision or page identity mismatch.
	ErrRevisionConflict = errors.New("wiki: revision conflict")
	// ErrRevisionNotFound indicates that the requested revision does not exist.
	ErrRevisionNotFound = errors.New("wiki: revision not found")
	// ErrLocked indicates that another author holds an active edit lock.
	// Callers can extract the lock details with errors.As on *LockedError.
	ErrLocked = errors.New("wiki: page is locked")
	// ErrLockExpired indicates that a lock expired or no active lock exists.
	ErrLockExpired = errors.New("wiki: lock expired")
	// ErrInvalidToken indicates that a lock token does not match the active lock.
	ErrInvalidToken = errors.New("wiki: invalid lock token")
	// ErrDraftConflict indicates a stale draft version or a draft based on an old revision.
	ErrDraftConflict = errors.New("wiki: draft conflict")
	// ErrDraftMismatch indicates that a publish request differs from the saved draft.
	ErrDraftMismatch = errors.New("wiki: draft does not match request")
	// ErrInvalidDocument indicates malformed Markdown, missing/duplicate block IDs,
	// unsafe content or unsupported blocks.
	ErrInvalidDocument = errors.New("wiki: invalid document")
	// ErrInvalidInput indicates invalid title, tags or other input arguments.
	ErrInvalidInput = errors.New("wiki: invalid input")
	// ErrInvalidPath indicates a malformed, reserved or unsafe page path.
	ErrInvalidPath = errors.New("wiki: invalid path")
	// ErrForbidden indicates a valid lock token used with the wrong author.
	ErrForbidden = errors.New("wiki: forbidden")
	// ErrPageExists indicates an attempt to create a page that already exists.
	ErrPageExists = errors.New("wiki: page already exists")
	// ErrPathConflict indicates a prefix/extension conflict with another page path.
	ErrPathConflict = errors.New("wiki: path conflict")
)

// LockedError carries information about the active lock blocking an operation.
// It unwraps to ErrLocked, so both errors.Is(err, ErrLocked) and errors.As with
// *LockedError work.
type LockedError struct {
	Lock LockInfo
}

func (e *LockedError) Error() string {
	if e == nil {
		return ErrLocked.Error()
	}
	return fmt.Sprintf("%s: page %s is locked by %s until %s", ErrLocked, e.Lock.Path, e.Lock.AuthorID, e.Lock.ExpiresAt.Format(timeRFC3339))
}

// Unwrap returns ErrLocked.
func (e *LockedError) Unwrap() error { return ErrLocked }

// Lock returns a copy of the blocking lock info.
func (e *LockedError) LockInfo() LockInfo {
	if e == nil {
		return LockInfo{}
	}
	return e.Lock
}

const timeRFC3339 = "2006-01-02T15:04:05Z07:00"

func normalizePath(raw string) (string, error) {
	norm, err := fsutil.NormalizePagePath(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %w: %w", ErrInvalidPath, ErrInvalidInput, err)
	}
	return norm, nil
}

func mapStorageErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, storage.ErrRevisionNotFound):
		return fmt.Errorf("%w: %w", ErrRevisionNotFound, err)
	case errors.Is(err, storage.ErrPathConflict):
		return fmt.Errorf("%w: %w: %w", ErrPathConflict, ErrConflict, err)
	case errors.Is(err, storage.ErrConflict):
		return fmt.Errorf("%w: %w", ErrConflict, err)
	case errors.Is(err, storage.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	case errors.Is(err, storage.ErrCorrupt):
		return fmt.Errorf("%w: %w", ErrCorrupt, err)
	case errors.Is(err, storage.ErrInvalidInput):
		if errors.Is(err, fsutil.ErrInvalidPath) {
			return fmt.Errorf("%w: %w: %w", ErrInvalidInput, ErrInvalidPath, err)
		}
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	default:
		return err
	}
}

func draftConflictf(format string, args ...any) error {
	return fmt.Errorf("%w: %w: %s", ErrDraftConflict, ErrConflict, fmt.Sprintf(format, args...))
}

func revisionConflictf(format string, args ...any) error {
	return fmt.Errorf("%w: %w: %s", ErrRevisionConflict, ErrConflict, fmt.Sprintf(format, args...))
}

func draftMismatchf(format string, args ...any) error {
	return fmt.Errorf("%w: %w: %s", ErrDraftMismatch, ErrConflict, fmt.Sprintf(format, args...))
}

func pageExistsf(format string, args ...any) error {
	return fmt.Errorf("%w: %w: %s", ErrPageExists, ErrConflict, fmt.Sprintf(format, args...))
}

func pathConflictf(format string, args ...any) error {
	return fmt.Errorf("%w: %w: %s", ErrPathConflict, ErrConflict, fmt.Sprintf(format, args...))
}
