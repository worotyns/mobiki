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
	// MaxDisplayNameLength is the maximum length of a newly registered full
	// name (first and last name) in runes, after whitespace normalization.
	MaxDisplayNameLength = 80
	// MaxStoredDisplayNameLength is the maximum length accepted when reading
	// persisted display names. It leaves room for the server-assigned " #N"
	// suffix appended to names that collide with an existing author.
	MaxStoredDisplayNameLength = MaxDisplayNameLength + 24
	authorIDRandomBytes        = 16
	// DisplayNameRetention is how long a retired display name remains visible
	// in parentheses after the current name (the minimum transitional period).
	DisplayNameRetention = 30 * 24 * time.Hour
)

// DisplayNameChange records a previously used display name and the instant it
// was replaced by the current display name.
type DisplayNameChange struct {
	Name      string    `json:"name"`
	RetiredAt time.Time `json:"retired_at"`
}

// Author is the persisted public record of a wiki author. Credentials contain
// only public WebAuthn credential data, never private keys.
type Author struct {
	SchemaVersion int                   `json:"schema_version"`
	AuthorID      string                `json:"author_id"`
	DisplayName   string                `json:"display_name"`
	CreatedAt     time.Time             `json:"created_at"`
	Credentials   []webauthn.Credential `json:"credentials"`
	// DisplayNameHistory lists retired names newest first. It is optional so
	// author files written before display-name changes remain readable.
	DisplayNameHistory []DisplayNameChange `json:"display_name_history,omitempty"`
	// MCPTokens stores hashed per-author MCP tokens. It is optional so author
	// files written before MCP support remain readable.
	MCPTokens []MCPToken `json:"mcp_tokens,omitempty"`
}

// collapseDisplayNameWhitespace trims surrounding whitespace and collapses
// consecutive whitespace to a single ASCII space.
func collapseDisplayNameWhitespace(raw string) string {
	return strings.Join(strings.Fields(raw), " ")
}

// NormalizeDisplayName validates and normalizes a persisted (including legacy)
// display name. It accepts single-word and otherwise historical names so that
// existing author records remain readable, and it leaves room for the
// server-assigned " #N" suffix. New registrations must use NormalizeFullName.
func NormalizeDisplayName(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", fmt.Errorf("%w: not valid UTF-8", ErrInvalidDisplayName)
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: control characters are not allowed", ErrInvalidDisplayName)
		}
	}
	name := collapseDisplayNameWhitespace(raw)
	if name == "" || utf8.RuneCountInString(name) > MaxStoredDisplayNameLength {
		return "", fmt.Errorf("%w: must be 1-%d characters", ErrInvalidDisplayName, MaxStoredDisplayNameLength)
	}
	return name, nil
}

func isFullNameWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r)
}

func isFullNameJoiner(r rune) bool {
	switch r {
	case '-', '\'', '’', '‐', '‑':
		return true
	default:
		return false
	}
}

// NormalizeFullName validates and normalizes a new author's full name (first
// and last name). It trims surrounding whitespace, collapses consecutive
// whitespace to one space, rejects control characters, digits and '#', requires
// at least two words made of Unicode letters/marks with optional internal
// hyphens or apostrophes, and limits the base name to MaxDisplayNameLength
// runes. The server may append a " #N" suffix later, so the stored final name
// can be slightly longer.
func NormalizeFullName(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", fmt.Errorf("%w: not valid UTF-8", ErrInvalidDisplayName)
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: control characters are not allowed", ErrInvalidDisplayName)
		}
	}
	name := collapseDisplayNameWhitespace(raw)
	if name == "" {
		return "", fmt.Errorf("%w: enter a first and last name", ErrInvalidDisplayName)
	}
	if utf8.RuneCountInString(name) > MaxDisplayNameLength {
		return "", fmt.Errorf("%w: must be at most %d characters", ErrInvalidDisplayName, MaxDisplayNameLength)
	}
	for _, r := range name {
		switch {
		case r == '#':
			return "", fmt.Errorf("%w: '#' is not allowed (a suffix is added automatically)", ErrInvalidDisplayName)
		case unicode.IsDigit(r) || unicode.IsNumber(r):
			return "", fmt.Errorf("%w: digits are not allowed", ErrInvalidDisplayName)
		case unicode.IsSpace(r), isFullNameWordRune(r), isFullNameJoiner(r):
			// Validated per word below.
		default:
			return "", fmt.Errorf("%w: contains unsupported character %q", ErrInvalidDisplayName, r)
		}
	}
	words := strings.Split(name, " ")
	if len(words) < 2 {
		return "", fmt.Errorf("%w: enter a first and last name (at least two words)", ErrInvalidDisplayName)
	}
	for _, word := range words {
		runes := []rune(word)
		if len(runes) == 0 || !isFullNameWordRune(runes[0]) || !isFullNameWordRune(runes[len(runes)-1]) {
			return "", fmt.Errorf("%w: hyphens and apostrophes must be inside words", ErrInvalidDisplayName)
		}
		prevJoiner := false
		for _, r := range runes {
			if isFullNameJoiner(r) {
				if prevJoiner {
					return "", fmt.Errorf("%w: consecutive hyphens or apostrophes are not allowed", ErrInvalidDisplayName)
				}
				prevJoiner = true
				continue
			}
			if !isFullNameWordRune(r) {
				return "", fmt.Errorf("%w: contains unsupported character %q", ErrInvalidDisplayName, r)
			}
			prevJoiner = false
		}
	}
	return name, nil
}

// displayNameKey returns a case-insensitive, whitespace-normalized comparison
// key for display names.
func displayNameKey(name string) string {
	return strings.ToLower(collapseDisplayNameWhitespace(name))
}

// UniqueDisplayName returns base when no existing author has an equivalent
// name, or the first free "base #N" suffix starting at N=2. Comparison ignores
// case and redundant whitespace. Existing suffixed names and gaps are handled
// because candidates are checked against the existing set in order.
func UniqueDisplayName(base string, existing []string) string {
	base = collapseDisplayNameWhitespace(base)
	taken := make(map[string]struct{}, len(existing))
	for _, name := range existing {
		if key := displayNameKey(name); key != "" {
			taken[key] = struct{}{}
		}
	}
	if _, ok := taken[displayNameKey(base)]; !ok {
		return base
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s #%d", base, n)
		if _, ok := taken[displayNameKey(candidate)]; !ok {
			return candidate
		}
	}
}

// VisibleDisplayName returns the public rendering of an author's name at now:
// the current display name followed by each still-active retired name in
// parentheses, newest retired name first. A retired name is visible while
// now is strictly before retired_at + DisplayNameRetention; at the exact
// 30-day boundary and afterwards it is hidden.
func VisibleDisplayName(author *Author, now time.Time) string {
	if author == nil {
		return ""
	}
	name := author.DisplayName
	active := make([]DisplayNameChange, 0, len(author.DisplayNameHistory))
	for _, change := range author.DisplayNameHistory {
		if change.RetiredAt.IsZero() {
			continue
		}
		if now.Before(change.RetiredAt.Add(DisplayNameRetention)) {
			active = append(active, change)
		}
	}
	sort.SliceStable(active, func(i, j int) bool {
		return active[i].RetiredAt.After(active[j].RetiredAt)
	})
	for _, change := range active {
		name += " (" + change.Name + ")"
	}
	return name
}

func validateDisplayNameHistory(authorID string, history []DisplayNameChange) ([]DisplayNameChange, error) {
	if len(history) == 0 {
		return nil, nil
	}
	out := make([]DisplayNameChange, len(history))
	for i, change := range history {
		name, err := NormalizeDisplayName(change.Name)
		if err != nil {
			return nil, fmt.Errorf("%w: author %s: display_name_history[%d]: %v", ErrCorrupt, authorID, i, err)
		}
		if change.RetiredAt.IsZero() {
			return nil, fmt.Errorf("%w: author %s: display_name_history[%d]: missing retired_at", ErrCorrupt, authorID, i)
		}
		out[i] = DisplayNameChange{Name: name, RetiredAt: change.RetiredAt}
	}
	return out, nil
}

// takenDisplayNames collects the current and still-active retired display
// names of all authors except excludeAuthorID. Active retired names count as
// taken so a new or renamed author cannot become ambiguous with a name still
// rendered in parentheses for another author.
func takenDisplayNames(authors []*Author, excludeAuthorID string, now time.Time) []string {
	out := make([]string, 0, len(authors))
	for _, author := range authors {
		if author == nil || author.AuthorID == excludeAuthorID {
			continue
		}
		out = append(out, author.DisplayName)
		for _, change := range author.DisplayNameHistory {
			if change.RetiredAt.IsZero() {
				continue
			}
			if now.Before(change.RetiredAt.Add(DisplayNameRetention)) {
				out = append(out, change.Name)
			}
		}
	}
	return out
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
	history, err := validateDisplayNameHistory(authorID, author.DisplayNameHistory)
	if err != nil {
		return nil, err
	}
	author.DisplayNameHistory = history
	mcpTokens, err := validateMCPTokens(authorID, author.MCPTokens)
	if err != nil {
		return nil, err
	}
	author.MCPTokens = mcpTokens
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

// createAuthorWithUniqueDisplayName atomically allocates a unique final display
// name from baseName against the current author set and writes the new author.
// The whole read-allocate-write sequence runs under authorCreationMu, so
// concurrent registrations cannot receive the same name. No suffix is reserved
// before this succeeds.
func (s *Service) createAuthorWithUniqueDisplayName(author *Author, baseName string) error {
	if author == nil {
		return errors.New("author is nil")
	}
	base, err := NormalizeFullName(baseName)
	if err != nil {
		return err
	}
	s.authorCreationMu.Lock()
	defer s.authorCreationMu.Unlock()
	authors, err := s.ListAuthors()
	if err != nil {
		return err
	}
	author.DisplayName = UniqueDisplayName(base, takenDisplayNames(authors, "", s.now()))
	return s.createAuthor(author)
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

// ChangeDisplayName validates a new full name and atomically updates an
// existing author's display name. The previous current name is prepended to
// DisplayNameHistory with RetiredAt set to the service clock, while expired
// history entries are pruned on this write. Collisions with other authors'
// current names and with their still-active retired names receive the server
// "#N" suffix; the author's own current/historical names never block them, and
// returning to an active own historical name removes its old history entry so
// the name is not repeated in parentheses. An equivalent name is rejected with
// ErrDisplayNameUnchanged without writing history.
func (s *Service) ChangeDisplayName(authorID, rawNewName string) (*Author, error) {
	if err := validateAuthorID(authorID); err != nil {
		return nil, err
	}
	base, err := NormalizeFullName(rawNewName)
	if err != nil {
		return nil, err
	}
	path, err := s.authorPath(authorID)
	if err != nil {
		return nil, err
	}

	// Serialize allocation with registrations and other name changes, then
	// take the per-author lock so credential updates cannot be lost.
	s.authorCreationMu.Lock()
	defer s.authorCreationMu.Unlock()
	unlock := s.lockAuthor(authorID)
	defer unlock()

	author, err := s.GetAuthor(authorID)
	if err != nil {
		return nil, err
	}
	if displayNameKey(author.DisplayName) == displayNameKey(base) {
		return nil, ErrDisplayNameUnchanged
	}

	now := s.now()
	authors, err := s.ListAuthors()
	if err != nil {
		return nil, err
	}
	existing := takenDisplayNames(authors, authorID, now)
	newName := UniqueDisplayName(base, existing)

	history := make([]DisplayNameChange, 0, len(author.DisplayNameHistory)+1)
	for _, change := range author.DisplayNameHistory {
		if change.RetiredAt.IsZero() {
			continue
		}
		if !now.Before(change.RetiredAt.Add(DisplayNameRetention)) {
			// Lazy cleanup of expired entries happens on write only.
			continue
		}
		if displayNameKey(change.Name) == displayNameKey(newName) {
			// Returning to an active own historical name: it becomes current,
			// so drop the old history entry instead of rendering "(X) (X)".
			continue
		}
		history = append(history, change)
	}
	oldName := author.DisplayName
	history = append([]DisplayNameChange{{Name: oldName, RetiredAt: now}}, history...)
	author.DisplayName = newName
	author.DisplayNameHistory = history
	if err := fsutil.WriteJSONAtomic(path, author, 0o600); err != nil {
		return nil, fmt.Errorf("write author %s: %w", authorID, err)
	}
	return author, nil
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
