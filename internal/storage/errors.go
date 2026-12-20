// Package storage implements the filesystem-first page, revision and draft store.
package storage

import (
	"errors"
	"fmt"
)

var (
	// ErrNotFound is returned when a page or draft does not exist.
	ErrNotFound = errors.New("storage: not found")
	// ErrConflict is returned for stale expected revisions, existing pages and
	// page identity conflicts.
	ErrConflict = errors.New("storage: conflict")
	// ErrPathConflict is returned when a page path is a prefix or extension of
	// another existing page path.
	ErrPathConflict = errors.New("storage: path conflict")
	// ErrCorrupt is returned when on-disk data fails consistency validation.
	ErrCorrupt = errors.New("storage: corrupt data")
	// ErrRevisionNotFound is returned when a requested revision does not exist.
	ErrRevisionNotFound = errors.New("storage: revision not found")
	// ErrInvalidInput is returned when arguments fail validation.
	ErrInvalidInput = errors.New("storage: invalid input")
)

func invalidf(err error, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	if err != nil {
		return fmt.Errorf("%w: %w: %s", ErrInvalidInput, err, msg)
	}
	return fmt.Errorf("%w: %s", ErrInvalidInput, msg)
}

func corruptf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrCorrupt, fmt.Sprintf(format, args...))
}

func corruptWrap(err error, format string, args ...any) error {
	return fmt.Errorf("%w: %w: %s", ErrCorrupt, err, fmt.Sprintf(format, args...))
}
