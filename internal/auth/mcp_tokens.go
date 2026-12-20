package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/worotyns/mobiki/internal/fsutil"
)

const (
	// ScopeSearch grants read-only MCP tools (get_page, search_page, index).
	ScopeSearch = "search"
	// ScopeEdit grants MCP write tools (create_page, edit_page).
	ScopeEdit = "edit"

	// MCPTokenPrefix prefixes every plaintext MCP token.
	MCPTokenPrefix = "mobiki_mcp_"
	// MaxMCPTokenNameLength is the maximum length of an optional token label.
	MaxMCPTokenNameLength = 60

	mcpTokenIDRandomBytes = 8
	mcpTokenSecretBytes   = 32
)

var (
	// ErrInvalidMCPToken indicates a malformed, unknown or revoked MCP token.
	ErrInvalidMCPToken = errors.New("invalid MCP token")
	// ErrInvalidMCPTokenName indicates an invalid optional token label.
	ErrInvalidMCPTokenName = errors.New("invalid MCP token name")
	// ErrInvalidMCPScopes indicates an empty or unsupported scope set.
	ErrInvalidMCPScopes = errors.New("invalid MCP token scopes")
	// ErrMCPTokenNotFound indicates that the author has no token with that ID.
	ErrMCPTokenNotFound = errors.New("MCP token not found")
)

// MCPToken is the persisted record of an author-scoped MCP token. Only the
// SHA-256 hash of the plaintext token is stored; the plaintext is returned
// once at creation time and never persisted.
type MCPToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name,omitempty"`
	Prefix     string     `json:"prefix"`
	TokenHash  string     `json:"token_hash"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

// MCPTokenMetadata is the public view of an MCP token. It never includes the
// token hash or plaintext.
type MCPTokenMetadata struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// MCPTokenIdentity is the authenticated identity derived from a valid MCP
// bearer token.
type MCPTokenIdentity struct {
	AuthorID string
	TokenID  string
	Name     string
	Scopes   []string
}

// HasScope reports whether the token identity grants scope.
func (i *MCPTokenIdentity) HasScope(scope string) bool {
	if i == nil {
		return false
	}
	for _, s := range i.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

type mcpTokenIndexEntry struct {
	authorID string
	tokenID  string
	name     string
	scopes   []string
	hash     [32]byte
}

// normalizeMCPTokenName validates and trims the optional token label.
func normalizeMCPTokenName(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", fmt.Errorf("%w: not valid UTF-8", ErrInvalidMCPTokenName)
	}
	for _, r := range raw {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("%w: control characters are not allowed", ErrInvalidMCPTokenName)
		}
	}
	name := strings.TrimSpace(raw)
	if utf8.RuneCountInString(name) > MaxMCPTokenNameLength {
		return "", fmt.Errorf("%w: must be at most %d characters", ErrInvalidMCPTokenName, MaxMCPTokenNameLength)
	}
	return name, nil
}

// normalizeMCPScopes validates and deduplicates scopes in canonical order.
func normalizeMCPScopes(raw []string) ([]string, error) {
	seen := map[string]bool{}
	for _, scope := range raw {
		scope = strings.TrimSpace(scope)
		switch scope {
		case ScopeSearch, ScopeEdit:
			seen[scope] = true
		case "":
			return nil, fmt.Errorf("%w: scopes must not be empty", ErrInvalidMCPScopes)
		default:
			return nil, fmt.Errorf("%w: unsupported scope %q", ErrInvalidMCPScopes, scope)
		}
	}
	out := make([]string, 0, 2)
	if seen[ScopeSearch] {
		out = append(out, ScopeSearch)
	}
	if seen[ScopeEdit] {
		out = append(out, ScopeEdit)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: at least one scope is required", ErrInvalidMCPScopes)
	}
	return out, nil
}

func validateMCPTokenID(id string) bool {
	if !strings.HasPrefix(id, "mcp-") || len(id) < 8 || len(id) > 32 {
		return false
	}
	for _, r := range id[len("mcp-"):] {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

func decodeMCPTokenHash(raw string) ([32]byte, error) {
	var out [32]byte
	if len(raw) != 64 {
		return out, errors.New("hash must be 64 hex characters")
	}
	b, err := hex.DecodeString(raw)
	if err != nil || len(b) != 32 {
		return out, errors.New("hash must be valid hex")
	}
	copy(out[:], b)
	return out, nil
}

func validateMCPTokens(authorID string, tokens []MCPToken) ([]MCPToken, error) {
	if len(tokens) == 0 {
		return nil, nil
	}
	out := make([]MCPToken, len(tokens))
	seen := make(map[string]struct{}, len(tokens))
	for i, tok := range tokens {
		if !validateMCPTokenID(tok.ID) {
			return nil, fmt.Errorf("%w: author %s: mcp_tokens[%d]: invalid id", ErrCorrupt, authorID, i)
		}
		if _, dup := seen[tok.ID]; dup {
			return nil, fmt.Errorf("%w: author %s: mcp_tokens[%d]: duplicate id", ErrCorrupt, authorID, i)
		}
		seen[tok.ID] = struct{}{}
		name, err := normalizeMCPTokenName(tok.Name)
		if err != nil {
			return nil, fmt.Errorf("%w: author %s: mcp_tokens[%d]: %v", ErrCorrupt, authorID, i, err)
		}
		tok.Name = name
		if !utf8.ValidString(tok.Prefix) || strings.TrimSpace(tok.Prefix) == "" || strings.ContainsAny(tok.Prefix, "\r\n\x00") || len(tok.Prefix) > 100 {
			return nil, fmt.Errorf("%w: author %s: mcp_tokens[%d]: invalid prefix", ErrCorrupt, authorID, i)
		}
		if _, err := decodeMCPTokenHash(tok.TokenHash); err != nil {
			return nil, fmt.Errorf("%w: author %s: mcp_tokens[%d]: %v", ErrCorrupt, authorID, i, err)
		}
		scopes, err := normalizeMCPScopes(tok.Scopes)
		if err != nil {
			return nil, fmt.Errorf("%w: author %s: mcp_tokens[%d]: %v", ErrCorrupt, authorID, i, err)
		}
		tok.Scopes = scopes
		if tok.CreatedAt.IsZero() {
			return nil, fmt.Errorf("%w: author %s: mcp_tokens[%d]: missing created_at", ErrCorrupt, authorID, i)
		}
		if tok.LastUsedAt != nil {
			at := tok.LastUsedAt.UTC()
			tok.LastUsedAt = &at
		}
		out[i] = tok
	}
	return out, nil
}

func tokenMetadata(tok MCPToken) MCPTokenMetadata {
	meta := MCPTokenMetadata{
		ID:        tok.ID,
		Name:      tok.Name,
		Prefix:    tok.Prefix,
		Scopes:    append([]string{}, tok.Scopes...),
		CreatedAt: tok.CreatedAt,
	}
	if tok.LastUsedAt != nil {
		at := *tok.LastUsedAt
		meta.LastUsedAt = &at
	}
	return meta
}

// ParseBearerToken extracts a bearer token from an Authorization header value.
func ParseBearerToken(header string) (string, bool) {
	header = strings.TrimSpace(header)
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(parts[1])
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}

func (s *Service) rebuildMCPTokenIndex() {
	index := make(map[string]mcpTokenIndexEntry)
	entries, err := os.ReadDir(s.authorsDir)
	if err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
				continue
			}
			authorID := strings.TrimSuffix(name, ".json")
			if validateAuthorID(authorID) != nil {
				continue
			}
			author, err := s.GetAuthor(authorID)
			if err != nil {
				continue
			}
			for _, tok := range author.MCPTokens {
				hash, err := decodeMCPTokenHash(tok.TokenHash)
				if err != nil {
					continue
				}
				if _, exists := index[tok.ID]; exists {
					continue
				}
				index[tok.ID] = mcpTokenIndexEntry{
					authorID: authorID,
					tokenID:  tok.ID,
					name:     tok.Name,
					scopes:   append([]string{}, tok.Scopes...),
					hash:     hash,
				}
			}
		}
	}
	s.mcpTokensMu.Lock()
	s.mcpTokens = index
	s.mcpTokensMu.Unlock()
}

// CreateMCPToken creates a new MCP token for authorID, persists only its hash
// in authors/<id>.json and returns the metadata plus the plaintext token. The
// plaintext is never stored on disk.
func (s *Service) CreateMCPToken(authorID, name string, scopes []string) (*MCPTokenMetadata, string, error) {
	if err := validateAuthorID(authorID); err != nil {
		return nil, "", err
	}
	normName, err := normalizeMCPTokenName(name)
	if err != nil {
		return nil, "", err
	}
	normScopes, err := normalizeMCPScopes(scopes)
	if err != nil {
		return nil, "", err
	}
	path, err := s.authorPath(authorID)
	if err != nil {
		return nil, "", err
	}

	unlock := s.lockAuthor(authorID)
	defer unlock()

	author, err := s.GetAuthor(authorID)
	if err != nil {
		return nil, "", err
	}

	var id string
	for attempt := 0; attempt < 16; attempt++ {
		b := make([]byte, mcpTokenIDRandomBytes)
		if _, err := rand.Read(b); err != nil {
			return nil, "", fmt.Errorf("generate MCP token id: %w", err)
		}
		candidate := "mcp-" + hex.EncodeToString(b)
		duplicate := false
		for _, existing := range author.MCPTokens {
			if existing.ID == candidate {
				duplicate = true
				break
			}
		}
		if !duplicate {
			s.mcpTokensMu.RLock()
			_, inIndex := s.mcpTokens[candidate]
			s.mcpTokensMu.RUnlock()
			duplicate = inIndex
		}
		if !duplicate {
			id = candidate
			break
		}
	}
	if id == "" {
		return nil, "", errors.New("auth: could not allocate a unique MCP token id")
	}

	secretBytes := make([]byte, mcpTokenSecretBytes)
	if _, err := rand.Read(secretBytes); err != nil {
		return nil, "", fmt.Errorf("generate MCP token secret: %w", err)
	}
	secret := base64.RawURLEncoding.EncodeToString(secretBytes)
	prefix := MCPTokenPrefix + id + "_"
	plaintext := prefix + secret
	sum := sha256.Sum256([]byte(plaintext))
	createdAt := s.now().UTC()
	record := MCPToken{
		ID:        id,
		Name:      normName,
		Prefix:    prefix,
		TokenHash: hex.EncodeToString(sum[:]),
		Scopes:    normScopes,
		CreatedAt: createdAt,
	}
	author.MCPTokens = append(author.MCPTokens, record)
	if err := fsutil.WriteJSONAtomic(path, author, 0o600); err != nil {
		return nil, "", fmt.Errorf("write author %s: %w", authorID, err)
	}
	entry := mcpTokenIndexEntry{
		authorID: authorID,
		tokenID:  id,
		name:     normName,
		scopes:   append([]string{}, normScopes...),
		hash:     sum,
	}
	s.mcpTokensMu.Lock()
	if s.mcpTokens == nil {
		s.mcpTokens = make(map[string]mcpTokenIndexEntry)
	}
	s.mcpTokens[id] = entry
	s.mcpTokensMu.Unlock()

	meta := tokenMetadata(record)
	return &meta, plaintext, nil
}

// ListMCPTokens returns metadata for all tokens owned by authorID. Hashes and
// plaintext tokens are never included.
func (s *Service) ListMCPTokens(authorID string) ([]MCPTokenMetadata, error) {
	author, err := s.GetAuthor(authorID)
	if err != nil {
		return nil, err
	}
	out := make([]MCPTokenMetadata, 0, len(author.MCPTokens))
	for _, tok := range author.MCPTokens {
		out = append(out, tokenMetadata(tok))
	}
	return out, nil
}

// RevokeMCPToken permanently removes a token owned by authorID from both the
// author file and the in-memory verification index. Tokens belonging to other
// authors are indistinguishable from missing tokens.
func (s *Service) RevokeMCPToken(authorID, tokenID string) error {
	if err := validateAuthorID(authorID); err != nil {
		return err
	}
	if !validateMCPTokenID(tokenID) {
		return ErrMCPTokenNotFound
	}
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
	found := -1
	for i, tok := range author.MCPTokens {
		if tok.ID == tokenID {
			found = i
			break
		}
	}
	if found < 0 {
		return ErrMCPTokenNotFound
	}
	remaining := make([]MCPToken, 0, len(author.MCPTokens)-1)
	remaining = append(remaining, author.MCPTokens[:found]...)
	remaining = append(remaining, author.MCPTokens[found+1:]...)
	author.MCPTokens = remaining
	if err := fsutil.WriteJSONAtomic(path, author, 0o600); err != nil {
		return fmt.Errorf("write author %s: %w", authorID, err)
	}
	s.mcpTokensMu.Lock()
	delete(s.mcpTokens, tokenID)
	s.mcpTokensMu.Unlock()
	return nil
}

// AuthenticateMCPToken validates a plaintext MCP token (or a full
// "Bearer <token>" Authorization header value) against the in-memory hash
// index. Unknown, malformed or revoked tokens return ErrInvalidMCPToken.
// Successful authentication updates last_used_at best effort.
func (s *Service) AuthenticateMCPToken(tokenOrHeader string) (*MCPTokenIdentity, error) {
	raw := strings.TrimSpace(tokenOrHeader)
	if bearer, ok := ParseBearerToken(raw); ok {
		raw = bearer
	} else if len(raw) >= 7 && strings.EqualFold(raw[:7], "Bearer ") {
		return nil, ErrInvalidMCPToken
	}
	if !strings.HasPrefix(raw, MCPTokenPrefix) {
		return nil, ErrInvalidMCPToken
	}
	rest := strings.TrimPrefix(raw, MCPTokenPrefix)
	sep := strings.IndexByte(rest, '_')
	if sep <= 0 || sep >= len(rest)-1 {
		return nil, ErrInvalidMCPToken
	}
	id := rest[:sep]
	secret := rest[sep+1:]
	if !validateMCPTokenID(id) || len(secret) < 20 || len(secret) > 128 {
		return nil, ErrInvalidMCPToken
	}
	for _, r := range secret {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return nil, ErrInvalidMCPToken
		}
	}

	candidate := sha256.Sum256([]byte(raw))
	s.mcpTokensMu.RLock()
	entry, ok := s.mcpTokens[id]
	s.mcpTokensMu.RUnlock()

	var expected [32]byte
	if ok {
		expected = entry.hash
	}
	match := subtle.ConstantTimeCompare(candidate[:], expected[:]) == 1
	if !ok || !match {
		return nil, ErrInvalidMCPToken
	}

	identity := &MCPTokenIdentity{
		AuthorID: entry.authorID,
		TokenID:  entry.tokenID,
		Name:     entry.name,
		Scopes:   append([]string{}, entry.scopes...),
	}
	s.touchMCPToken(identity.AuthorID, identity.TokenID)
	return identity, nil
}

// touchMCPToken records the last use of a token. It is best effort: failures
// are ignored and never fail authentication. The write runs under the
// per-author mutex so concurrent uses cannot lose token updates.
func (s *Service) touchMCPToken(authorID, tokenID string) {
	path, err := s.authorPath(authorID)
	if err != nil {
		return
	}
	unlock := s.lockAuthor(authorID)
	defer unlock()
	author, err := s.GetAuthor(authorID)
	if err != nil {
		return
	}
	now := s.now().UTC()
	for i := range author.MCPTokens {
		if author.MCPTokens[i].ID != tokenID {
			continue
		}
		if author.MCPTokens[i].LastUsedAt != nil && author.MCPTokens[i].LastUsedAt.Equal(now) {
			return
		}
		at := now
		author.MCPTokens[i].LastUsedAt = &at
		_ = fsutil.WriteJSONAtomic(path, author, 0o600)
		return
	}
}
