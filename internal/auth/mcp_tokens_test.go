package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

func newMCPTestService(t *testing.T, dir string, clock *fakeClock) *Service {
	t.Helper()
	cfg := Config{
		DataDir:    dir,
		SiteName:   "Test Wiki",
		BaseURL:    "https://wiki.example.com",
		SessionTTL: time.Hour,
		Now:        clock.Now,
	}
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc
}

func addTestAuthor(t *testing.T, svc *Service, id, name string, clock *fakeClock) {
	t.Helper()
	writeAuthorFixture(t, svc, &Author{
		SchemaVersion: AuthorSchemaVersion,
		AuthorID:      id,
		DisplayName:   name,
		CreatedAt:     clock.Now().UTC(),
		Credentials:   []webauthn.Credential{},
	})
}

func TestMCPTokenCreateListAuthRevokeAndRestart(t *testing.T) {
	dir := t.TempDir()
	clock := newFakeClock(testTime())
	svc := newMCPTestService(t, dir, clock)
	addTestAuthor(t, svc, testAuthorID, "Alice Author", clock)
	addTestAuthor(t, svc, testAuthorID2, "Bob Author", clock)

	// Validation errors.
	if _, _, err := svc.CreateMCPToken("bad", "", []string{ScopeSearch}); !errors.Is(err, ErrInvalidAuthorID) {
		t.Fatalf("invalid author error = %v", err)
	}
	if _, _, err := svc.CreateMCPToken("author-ffffffffffff", "", []string{ScopeSearch}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing author error = %v", err)
	}
	for _, scopes := range [][]string{nil, {}, {""}, {"admin"}, {"search", "bogus"}} {
		if _, _, err := svc.CreateMCPToken(testAuthorID, "", scopes); !errors.Is(err, ErrInvalidMCPScopes) {
			t.Errorf("scopes %v error = %v, want ErrInvalidMCPScopes", scopes, err)
		}
	}
	if _, _, err := svc.CreateMCPToken(testAuthorID, strings.Repeat("a", 61), []string{ScopeSearch}); !errors.Is(err, ErrInvalidMCPTokenName) {
		t.Fatalf("long name error = %v", err)
	}
	if _, _, err := svc.CreateMCPToken(testAuthorID, "bad\nname", []string{ScopeSearch}); !errors.Is(err, ErrInvalidMCPTokenName) {
		t.Fatalf("control char name error = %v", err)
	}

	meta, plaintext, err := svc.CreateMCPToken(testAuthorID, "  Laptop  ", []string{ScopeEdit, ScopeSearch, ScopeSearch})
	if err != nil {
		t.Fatalf("CreateMCPToken: %v", err)
	}
	if !validateMCPTokenID(meta.ID) || !strings.HasPrefix(meta.ID, "mcp-") {
		t.Fatalf("unexpected token id %q", meta.ID)
	}
	if meta.Name != "Laptop" {
		t.Fatalf("name = %q, want Laptop", meta.Name)
	}
	if len(meta.Scopes) != 2 || meta.Scopes[0] != ScopeSearch || meta.Scopes[1] != ScopeEdit {
		t.Fatalf("scopes = %v, want canonical [search edit]", meta.Scopes)
	}
	if !strings.HasPrefix(plaintext, MCPTokenPrefix+meta.ID+"_") {
		t.Fatalf("token %q does not match prefix %q", plaintext, meta.Prefix)
	}
	if !strings.HasPrefix(plaintext, meta.Prefix) {
		t.Fatalf("prefix %q is not a prefix of token", meta.Prefix)
	}
	secret := strings.TrimPrefix(plaintext, meta.Prefix)
	if len(secret) < 32 {
		t.Fatalf("secret too short: %d chars", len(secret))
	}
	if !meta.CreatedAt.Equal(testTime()) || meta.LastUsedAt != nil {
		t.Fatalf("timestamps = %v / %v", meta.CreatedAt, meta.LastUsedAt)
	}

	// Disk stores only the SHA-256 hash; plaintext is never persisted.
	raw, err := os.ReadFile(filepath.Join(dir, "authors", testAuthorID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), plaintext) || strings.Contains(string(raw), secret) {
		t.Fatal("author file contains plaintext MCP token or secret")
	}
	var stored Author
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if len(stored.MCPTokens) != 1 {
		t.Fatalf("stored tokens = %d, want 1", len(stored.MCPTokens))
	}
	sum := sha256.Sum256([]byte(plaintext))
	if stored.MCPTokens[0].TokenHash != hex.EncodeToString(sum[:]) {
		t.Fatalf("stored hash mismatch: %q", stored.MCPTokens[0].TokenHash)
	}
	if stored.MCPTokens[0].Prefix != meta.Prefix {
		t.Fatalf("stored prefix = %q", stored.MCPTokens[0].Prefix)
	}

	// List metadata never exposes hash or plaintext.
	list, err := svc.ListMCPTokens(testAuthorID)
	if err != nil {
		t.Fatalf("ListMCPTokens: %v", err)
	}
	if len(list) != 1 || list[0].ID != meta.ID || list[0].Name != "Laptop" {
		t.Fatalf("list = %+v", list)
	}
	listJSON, _ := json.Marshal(list)
	if strings.Contains(string(listJSON), "token_hash") || strings.Contains(string(listJSON), plaintext) || strings.Contains(string(listJSON), stored.MCPTokens[0].TokenHash) {
		t.Fatalf("list JSON leaked token hash/plaintext: %s", listJSON)
	}

	// Authentication succeeds via raw token or full Authorization header.
	identity, err := svc.AuthenticateMCPToken(plaintext)
	if err != nil {
		t.Fatalf("AuthenticateMCPToken: %v", err)
	}
	if identity.AuthorID != testAuthorID || identity.TokenID != meta.ID || identity.Name != "Laptop" {
		t.Fatalf("identity = %+v", identity)
	}
	if !identity.HasScope(ScopeSearch) || !identity.HasScope(ScopeEdit) || identity.HasScope("admin") {
		t.Fatalf("identity scopes = %v", identity.Scopes)
	}
	if _, err := svc.AuthenticateMCPToken("Bearer " + plaintext); err != nil {
		t.Fatalf("Authenticate bearer header: %v", err)
	}

	// last_used_at updates after successful use.
	if meta2, err := svc.ListMCPTokens(testAuthorID); err != nil || meta2[0].LastUsedAt == nil {
		t.Fatalf("last_used_at not updated: %+v, %v", meta2, err)
	}
	clock.Advance(15 * time.Minute)
	if _, err := svc.AuthenticateMCPToken(plaintext); err != nil {
		t.Fatal(err)
	}
	list, _ = svc.ListMCPTokens(testAuthorID)
	if list[0].LastUsedAt == nil || !list[0].LastUsedAt.Equal(clock.Now()) {
		t.Fatalf("last_used_at = %v, want %v", list[0].LastUsedAt, clock.Now())
	}

	// Unknown, malformed and wrong-secret tokens fail.
	badTokens := []string{
		"",
		"Bearer",
		"Bearer ",
		"not-a-token",
		MCPTokenPrefix + meta.ID + "_wrongsecretwrongsecretwrongsecret",
		MCPTokenPrefix + "mcp-0000000000000000_" + secret,
		plaintext + "x",
	}
	for _, bad := range badTokens {
		if _, err := svc.AuthenticateMCPToken(bad); !errors.Is(err, ErrInvalidMCPToken) {
			t.Errorf("AuthenticateMCPToken(%q) error = %v, want ErrInvalidMCPToken", bad, err)
		}
	}

	// Another author's token cannot be revoked through the first author.
	bobMeta, bobToken, err := svc.CreateMCPToken(testAuthorID2, "Bob token", []string{ScopeSearch})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RevokeMCPToken(testAuthorID, bobMeta.ID); !errors.Is(err, ErrMCPTokenNotFound) {
		t.Fatalf("cross-author revoke error = %v, want ErrMCPTokenNotFound", err)
	}
	if _, err := svc.AuthenticateMCPToken(bobToken); err != nil {
		t.Fatalf("bob token should still work: %v", err)
	}

	// Revocation is immediate and persists.
	if err := svc.RevokeMCPToken(testAuthorID, meta.ID); err != nil {
		t.Fatalf("RevokeMCPToken: %v", err)
	}
	if _, err := svc.AuthenticateMCPToken(plaintext); !errors.Is(err, ErrInvalidMCPToken) {
		t.Fatalf("revoked token auth error = %v", err)
	}
	if err := svc.RevokeMCPToken(testAuthorID, meta.ID); !errors.Is(err, ErrMCPTokenNotFound) {
		t.Fatalf("second revoke error = %v", err)
	}
	raw, _ = os.ReadFile(filepath.Join(dir, "authors", testAuthorID+".json"))
	if strings.Contains(string(raw), meta.ID) {
		t.Fatal("revoked token still present in author file")
	}

	// Tokens survive a service restart (index rebuilt from author files).
	restarted := newMCPTestService(t, dir, clock)
	identity, err = restarted.AuthenticateMCPToken(bobToken)
	if err != nil || identity.AuthorID != testAuthorID2 {
		t.Fatalf("restarted auth = %+v, %v", identity, err)
	}
	restartedMeta, restartedToken, err := restarted.CreateMCPToken(testAuthorID, "After restart", []string{ScopeSearch})
	if err != nil {
		t.Fatal(err)
	}
	restarted2 := newMCPTestService(t, dir, clock)
	if _, err := restarted2.AuthenticateMCPToken(restartedToken); err != nil {
		t.Fatalf("auth after second restart: %v", err)
	}
	if err := restarted2.RevokeMCPToken(testAuthorID, restartedMeta.ID); err != nil {
		t.Fatalf("revoke after restart: %v", err)
	}
	if _, err := restarted2.AuthenticateMCPToken(restartedToken); !errors.Is(err, ErrInvalidMCPToken) {
		t.Fatalf("revoked token after restart error = %v", err)
	}
}

func TestMCPTokensPreservedByOtherAuthorMutations(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock)
	addTestAuthor(t, svc, testAuthorID, "Alice Author", clock)
	meta, plaintext, err := svc.CreateMCPToken(testAuthorID, "keep", []string{ScopeSearch})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ChangeDisplayName(testAuthorID, "Alice Newname"); err != nil {
		t.Fatalf("ChangeDisplayName: %v", err)
	}
	list, err := svc.ListMCPTokens(testAuthorID)
	if err != nil || len(list) != 1 || list[0].ID != meta.ID {
		t.Fatalf("tokens after name change = %+v, %v", list, err)
	}
	if _, err := svc.AuthenticateMCPToken(plaintext); err != nil {
		t.Fatalf("token after name change: %v", err)
	}
}

func TestMCPTokenLegacyAndCorruptRecords(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock)
	// Legacy author record without mcp_tokens remains readable.
	addTestAuthor(t, svc, testAuthorID, "Legacy Author", clock)
	author, err := svc.GetAuthor(testAuthorID)
	if err != nil {
		t.Fatalf("GetAuthor legacy: %v", err)
	}
	if len(author.MCPTokens) != 0 {
		t.Fatalf("legacy tokens = %v, want empty", author.MCPTokens)
	}
	list, err := svc.ListMCPTokens(testAuthorID)
	if err != nil || len(list) != 0 {
		t.Fatalf("legacy list = %v, %v", list, err)
	}

	validHash := strings.Repeat("ab", 32)
	cases := []struct {
		name   string
		tokens []MCPToken
	}{
		{"bad_id", []MCPToken{{ID: "bad", Prefix: "p", TokenHash: validHash, Scopes: []string{ScopeSearch}, CreatedAt: testTime()}}},
		{"duplicate_id", []MCPToken{
			{ID: "mcp-abcdef123456", Prefix: "p", TokenHash: validHash, Scopes: []string{ScopeSearch}, CreatedAt: testTime()},
			{ID: "mcp-abcdef123456", Prefix: "p", TokenHash: validHash, Scopes: []string{ScopeSearch}, CreatedAt: testTime()},
		}},
		{"bad_hash", []MCPToken{{ID: "mcp-abcdef123456", Prefix: "p", TokenHash: "xyz", Scopes: []string{ScopeSearch}, CreatedAt: testTime()}}},
		{"empty_scopes", []MCPToken{{ID: "mcp-abcdef123456", Prefix: "p", TokenHash: validHash, Scopes: nil, CreatedAt: testTime()}}},
		{"bad_scope", []MCPToken{{ID: "mcp-abcdef123456", Prefix: "p", TokenHash: validHash, Scopes: []string{"admin"}, CreatedAt: testTime()}}},
		{"bad_prefix", []MCPToken{{ID: "mcp-abcdef123456", Prefix: "", TokenHash: validHash, Scopes: []string{ScopeSearch}, CreatedAt: testTime()}}},
		{"missing_created", []MCPToken{{ID: "mcp-abcdef123456", Prefix: "p", TokenHash: validHash, Scopes: []string{ScopeSearch}}}},
		{"bad_name", []MCPToken{{ID: "mcp-abcdef123456", Prefix: "p", Name: "bad\nname", TokenHash: validHash, Scopes: []string{ScopeSearch}, CreatedAt: testTime()}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeAuthorFixture(t, svc, &Author{
				SchemaVersion: AuthorSchemaVersion,
				AuthorID:      testAuthorID,
				DisplayName:   "Alice Author",
				CreatedAt:     testTime(),
				MCPTokens:     tc.tokens,
			})
			if _, err := svc.GetAuthor(testAuthorID); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("GetAuthor error = %v, want ErrCorrupt", err)
			}
		})
	}
}

func TestParseBearerToken(t *testing.T) {
	valid := map[string]string{
		"Bearer abc":    "abc",
		"bearer abc":    "abc",
		"  Bearer abc ": "abc",
	}
	for header, want := range valid {
		got, ok := ParseBearerToken(header)
		if !ok || got != want {
			t.Errorf("ParseBearerToken(%q) = %q, %v; want %q", header, got, ok, want)
		}
	}
	for _, bad := range []string{"", "Bearer", "Bearer ", "Basic abc", "Bearer a b", "abc"} {
		if got, ok := ParseBearerToken(bad); ok {
			t.Errorf("ParseBearerToken(%q) = %q, true; want false", bad, got)
		}
	}
}

func TestMCPTokensConcurrentUseAndRotation(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock)
	addTestAuthor(t, svc, testAuthorID, "Alice Author", clock)

	meta, plaintext, err := svc.CreateMCPToken(testAuthorID, "shared", []string{ScopeSearch, ScopeEdit})
	if err != nil {
		t.Fatal(err)
	}
	var errMu sync.Mutex
	var firstErr error
	recordErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			identity, err := svc.AuthenticateMCPToken(plaintext)
			if err != nil {
				recordErr(err)
				return
			}
			if identity.TokenID != meta.ID || !identity.HasScope(ScopeEdit) {
				recordErr(errors.New("unexpected identity"))
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := svc.ListMCPTokens(testAuthorID); err != nil {
				recordErr(err)
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("concurrent auth/list failed: %v", firstErr)
	}

	// Concurrent creates for one author produce distinct tokens without losing writes.
	const tokenCount = 8
	created := make(chan MCPTokenMetadata, tokenCount)
	var createWG sync.WaitGroup
	for i := 0; i < tokenCount; i++ {
		createWG.Add(1)
		go func() {
			defer createWG.Done()
			m, _, err := svc.CreateMCPToken(testAuthorID, "bulk", []string{ScopeSearch})
			if err != nil {
				recordErr(err)
				return
			}
			created <- *m
		}()
	}
	createWG.Wait()
	close(created)
	seen := map[string]bool{}
	for m := range created {
		if seen[m.ID] {
			t.Fatalf("duplicate token id %q", m.ID)
		}
		seen[m.ID] = true
	}
	if firstErr != nil {
		t.Fatalf("concurrent create failed: %v", firstErr)
	}
	if len(seen) != tokenCount {
		t.Fatalf("created %d distinct tokens, want %d", len(seen), tokenCount)
	}
	list, err := svc.ListMCPTokens(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != tokenCount+1 {
		t.Fatalf("token count = %d, want %d", len(list), tokenCount+1)
	}

	// Concurrent revocations of the bulk tokens.
	var revokeWG sync.WaitGroup
	for id := range seen {
		revokeWG.Add(1)
		go func(tokenID string) {
			defer revokeWG.Done()
			if err := svc.RevokeMCPToken(testAuthorID, tokenID); err != nil {
				recordErr(err)
			}
		}(id)
	}
	revokeWG.Wait()
	if firstErr != nil {
		t.Fatalf("concurrent revoke failed: %v", firstErr)
	}
	list, err = svc.ListMCPTokens(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != meta.ID {
		t.Fatalf("remaining tokens = %+v, want only original", list)
	}
}
