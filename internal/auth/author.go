package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/worotyns/mobiki/internal/fsutil"
)

const (
	// AuthorSchemaVersion is the schema version stored in author JSON files.
	AuthorSchemaVersion = 1
	// MaxDisplayNameLength is the maximum display name length in runes.
	MaxDisplayNameLength = 80
	authorIDRandomBytes  = 16
)

// Author is the persisted public record of a wiki author. Credentials contain
// only public WebAuthn credential data, never private keys.
type Author struct {
	SchemaVersion int                   `json:"schema_version"`
	AuthorID      string                `json:"author_id"`
	DisplayName   string                `json:"display_name"`
	CreatedAt     time.Time             `json:"created_at"`
	Credentials   []webauthn.Credential `json:"credentials"`
}

// NormalizeDisplayName trims surrounding whitespace and validates that the
// public pseudonym is 1-80 runes and contains no control characters.
func NormalizeDisplayName(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", fmt.Errorf("%w: not valid UTF-8", ErrInvalidDisplayName)
	}
	name := strings.TrimSpace(raw)
	if name == "" || utf8.RuneCountInString(name) > MaxDisplayNameLength {
		return "", fmt.Errorf("%w: must be 1-%d characters", ErrInvalidDisplayName, MaxDisplayNameLength)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: control characters are not allowed", ErrInvalidDisplayName)
		}
	}
	return name, nil
}

func validateAuthorID(id string) error {
	if err := fsutil.ValidateAuthorID(id); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidAuthorID, err)
	}
	return nil
}

func (s *Service) authorPath(authorID string) (string, error) {
	if err := validateAuthorID(authorID); err != nil {
		return "", err
	}
	p, err := fsutil.SafeJoin(s.authorsDir, authorID+".json")
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidAuthorID, err)
	}
	return p, nil
}

// GetAuthor loads an author record from disk. Missing files return ErrNotFound
// and malformed or inconsistent files return ErrCorrupt.
func (s *Service) GetAuthor(authorID string) (*Author, error) {
	path, err := s.authorPath(authorID)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: author %s", ErrNotFound, authorID)
		}
		return nil, fmt.Errorf("%w: read author %s: %w", ErrCorrupt, authorID, err)
	}
	var author Author
	if err := json.Unmarshal(data, &author); err != nil {
		return nil, fmt.Errorf("%w: author %s: %v", ErrCorrupt, authorID, err)
	}
	if author.SchemaVersion != AuthorSchemaVersion {
		return nil, fmt.Errorf("%w: author %s: unsupported schema_version %d", ErrCorrupt, authorID, author.SchemaVersion)
	}
	if author.AuthorID != authorID {
		return nil, fmt.Errorf("%w: author %s: author_id mismatch (%q)", ErrCorrupt, authorID, author.AuthorID)
	}
	name, err := NormalizeDisplayName(author.DisplayName)
	if err != nil {
		return nil, fmt.Errorf("%w: author %s: %v", ErrCorrupt, authorID, err)
	}
	author.DisplayName = name
	if author.Credentials == nil {
		author.Credentials = []webauthn.Credential{}
	}
	return &author, nil
}

// ListAuthors scans the authors directory and returns all valid author records
// sorted by creation time and then author ID. A corrupt author file fails the
// listing rather than being silently skipped.
func (s *Service) ListAuthors() ([]*Author, error) {
	entries, err := os.ReadDir(s.authorsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []*Author{}, nil
		}
		return nil, fmt.Errorf("read authors directory: %w", err)
	}
	authors := make([]*Author, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		authorID := strings.TrimSuffix(name, ".json")
		if err := validateAuthorID(authorID); err != nil {
			return nil, fmt.Errorf("%w: unexpected file %s", ErrCorrupt, filepath.Base(name))
		}
		author, err := s.GetAuthor(authorID)
		if err != nil {
			return nil, err
		}
		authors = append(authors, author)
	}
	sort.Slice(authors, func(i, j int) bool {
		if !authors[i].CreatedAt.Equal(authors[j].CreatedAt) {
			return authors[i].CreatedAt.Before(authors[j].CreatedAt)
		}
		return authors[i].AuthorID < authors[j].AuthorID
	})
	return authors, nil
}

// AuthorCount returns the number of stored author records.
func (s *Service) AuthorCount() (int, error) {
	authors, err := s.ListAuthors()
	if err != nil {
		return 0, err
	}
	return len(authors), nil
}

// lockAuthor serializes mutations for a single author. The returned function
// releases the lock.
func (s *Service) lockAuthor(authorID string) func() {
	s.authorLocksMu.Lock()
	lock := s.authorLocks[authorID]
	if lock == nil {
		lock = &sync.Mutex{}
		s.authorLocks[authorID] = lock
	}
	s.authorLocksMu.Unlock()
	lock.Lock()
	return lock.Unlock
}

// createAuthor writes a brand-new author file atomically. It fails with
// ErrAuthorExists if the file already exists.
func (s *Service) createAuthor(author *Author) error {
	if author == nil {
		return errors.New("author is nil")
	}
	path, err := s.authorPath(author.AuthorID)
	if err != nil {
		return err
	}
	name, err := NormalizeDisplayName(author.DisplayName)
	if err != nil {
		return err
	}
	author.DisplayName = name
	if author.SchemaVersion == 0 {
		author.SchemaVersion = AuthorSchemaVersion
	}
	if author.SchemaVersion != AuthorSchemaVersion {
		return fmt.Errorf("unsupported author schema version %d", author.SchemaVersion)
	}
	if author.Credentials == nil {
		author.Credentials = []webauthn.Credential{}
	}

	unlock := s.lockAuthor(author.AuthorID)
	defer unlock()
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%w: author %s", ErrAuthorExists, author.AuthorID)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("stat author %s: %w", author.AuthorID, err)
	}
	if err := fsutil.WriteJSONAtomic(path, author, 0o600); err != nil {
		return fmt.Errorf("write author %s: %w", author.AuthorID, err)
	}
	return nil
}

// appendCredential atomically adds a new passkey to an existing author. The
// credential ID must not already be present.
func (s *Service) appendCredential(authorID string, cred webauthn.Credential) error {
	path, err := s.authorPath(authorID)
	if err != nil {
		return err
	}
	unlock := s.lockAuthor(authorID)
	defer unlock()
	author, err := s.GetAuthor(authorID)
	if err != nil {
		return err
	}
	if hasCredentialID(author, cred.ID) {
		return fmt.Errorf("%w: author %s", ErrCredentialExists, authorID)
	}
	author.Credentials = append(author.Credentials, cred)
	if err := fsutil.WriteJSONAtomic(path, author, 0o600); err != nil {
		return fmt.Errorf("write author %s: %w", authorID, err)
	}
	return nil
}

// replaceCredentialAndGet atomically replaces the stored credential with the
// same ID (for sign count and flag updates) and returns the updated author.
func (s *Service) replaceCredentialAndGet(authorID string, cred webauthn.Credential) (*Author, error) {
	path, err := s.authorPath(authorID)
	if err != nil {
		return nil, err
	}
	unlock := s.lockAuthor(authorID)
	defer unlock()
	author, err := s.GetAuthor(authorID)
	if err != nil {
		return nil, err
	}
	for i := range author.Credentials {
		if bytes.Equal(author.Credentials[i].ID, cred.ID) {
			author.Credentials[i] = cred
			if err := fsutil.WriteJSONAtomic(path, author, 0o600); err != nil {
				return nil, fmt.Errorf("write author %s: %w", authorID, err)
			}
			return author, nil
		}
	}
	return nil, fmt.Errorf("%w: author %s", ErrCredentialNotFound, authorID)
}

func hasCredentialID(author *Author, id []byte) bool {
	if author == nil || len(id) == 0 {
		return false
	}
	for i := range author.Credentials {
		if bytes.Equal(author.Credentials[i].ID, id) {
			return true
		}
	}
	return false
}
