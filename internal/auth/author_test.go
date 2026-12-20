package auth

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/worotyns/mobiki/internal/fsutil"
)

func TestDisplayNameValidation(t *testing.T) {
	valid := map[string]string{
		"Alice":                   "Alice",
		"  Alice  ":               "Alice",
		strings.Repeat("a", 80):   strings.Repeat("a", 80),
		"  Żółć i ćma 123  ":      "Żółć i ćma 123",
		strings.Repeat("ż", 80):   strings.Repeat("ż", 80),
		"Author (pseudonym) - 1!": "Author (pseudonym) - 1!",
	}
	for in, want := range valid {
		got, err := NormalizeDisplayName(in)
		if err != nil || got != want {
			t.Errorf("NormalizeDisplayName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	bad := []string{
		"",
		"   ",
		strings.Repeat("a", 81),
		strings.Repeat("ż", 81),
		"line\nbreak",
		"tab\tname",
		"nul\x00name",
		"bel\x07",
		string([]byte{0xff, 0xfe}),
	}
	for _, in := range bad {
		if got, err := NormalizeDisplayName(in); err == nil {
			t.Errorf("NormalizeDisplayName(%q) = %q, want error", in, got)
		} else if !errors.Is(err, ErrInvalidDisplayName) {
			t.Errorf("NormalizeDisplayName(%q) error = %v, want ErrInvalidDisplayName", in, err)
		}
	}
}

func TestAuthorStoreRoundTripListAndCount(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock)

	a1 := &Author{
		SchemaVersion: AuthorSchemaVersion,
		AuthorID:      testAuthorID,
		DisplayName:   "Alice",
		CreatedAt:     clock.Now(),
		Credentials:   []webauthn.Credential{testCredential(1), testCredential(2)},
	}
	clock.Advance(time.Minute)
	a2 := &Author{
		SchemaVersion: AuthorSchemaVersion,
		AuthorID:      testAuthorID2,
		DisplayName:   "Bob",
		CreatedAt:     clock.Now(),
		Credentials:   []webauthn.Credential{},
	}
	if err := svc.createAuthor(a1); err != nil {
		t.Fatal(err)
	}
	if err := svc.createAuthor(a2); err != nil {
		t.Fatal(err)
	}
	if err := svc.createAuthor(a1); !errors.Is(err, ErrAuthorExists) {
		t.Fatalf("duplicate createAuthor error = %v, want ErrAuthorExists", err)
	}

	got, err := svc.GetAuthor(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SchemaVersion != 1 || got.AuthorID != testAuthorID || got.DisplayName != "Alice" ||
		!got.CreatedAt.Equal(a1.CreatedAt) || len(got.Credentials) != 2 {
		t.Fatalf("unexpected author: %+v", got)
	}
	if string(got.Credentials[0].ID) != string(testCredential(1).ID) ||
		string(got.Credentials[1].PublicKey) != string(testCredential(2).PublicKey) {
		t.Fatalf("credentials not round-tripped: %+v", got.Credentials)
	}

	count, err := svc.AuthorCount()
	if err != nil || count != 2 {
		t.Fatalf("AuthorCount = %d, %v; want 2", count, err)
	}
	list, err := svc.ListAuthors()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].AuthorID != testAuthorID || list[1].AuthorID != testAuthorID2 {
		t.Fatalf("unexpected author list: %+v", list)
	}

	if _, err := svc.GetAuthor("author-ffffffffffff"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing author error = %v, want ErrNotFound", err)
	}
	for _, bad := range []string{"", "../escape", "author-short", "page-abcdef123456", "author-UPPER123456"} {
		if _, err := svc.GetAuthor(bad); !errors.Is(err, ErrInvalidAuthorID) || !errors.Is(err, fsutil.ErrInvalidPath) {
			t.Errorf("GetAuthor(%q) error = %v, want ErrInvalidAuthorID/fsutil.ErrInvalidPath", bad, err)
		}
	}

	// Atomic writes must leave no temporary files behind.
	entries, err := os.ReadDir(svc.authorsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("authors dir has %d entries, want 2: %v", len(entries), entries)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || !strings.HasSuffix(e.Name(), ".json") {
			t.Fatalf("unexpected leftover file %q", e.Name())
		}
	}

	// Verify the persisted JSON shape.
	raw, err := os.ReadFile(filepath.Join(svc.authorsDir, testAuthorID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schema_version", "author_id", "display_name", "created_at", "credentials"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("author JSON missing key %q", key)
		}
	}
}

func TestAuthorCorruptFiles(t *testing.T) {
	svc := newTestService(t, nil)
	dir := svc.authorsDir

	writeRaw := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name string
		id   string
		body string
	}{
		{"invalid_json", testAuthorID, `{"author_id":`},
		{"empty_file", testAuthorID, ``},
		{"wrong_schema", testAuthorID, `{"schema_version":2,"author_id":"` + testAuthorID + `","display_name":"A","created_at":"2026-01-01T00:00:00Z","credentials":[]}`},
		{"missing_schema", testAuthorID, `{"author_id":"` + testAuthorID + `","display_name":"A","credentials":[]}`},
		{"id_mismatch", testAuthorID, `{"schema_version":1,"author_id":"` + testAuthorID2 + `","display_name":"A","credentials":[]}`},
		{"invalid_display_name", testAuthorID, `{"schema_version":1,"author_id":"` + testAuthorID + `","display_name":"bad\nname","credentials":[]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, tc.id+".json")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			defer os.Remove(path)
			if _, err := svc.GetAuthor(tc.id); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("GetAuthor error = %v, want ErrCorrupt", err)
			}
		})
	}

	t.Run("list_fails_on_corrupt", func(t *testing.T) {
		good := &Author{SchemaVersion: 1, AuthorID: testAuthorID2, DisplayName: "Good", CreatedAt: testTime(), Credentials: []webauthn.Credential{}}
		writeAuthorFixture(t, svc, good)
		defer os.Remove(filepath.Join(dir, testAuthorID2+".json"))
		writeRaw(testAuthorID+".json", "not json")
		defer os.Remove(filepath.Join(dir, testAuthorID+".json"))
		if _, err := svc.ListAuthors(); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("ListAuthors error = %v, want ErrCorrupt", err)
		}
		if _, err := svc.AuthorCount(); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("AuthorCount error = %v, want ErrCorrupt", err)
		}
	})

	t.Run("unexpected_json_file_name", func(t *testing.T) {
		writeRaw("not-an-author.json", `{}`)
		defer os.Remove(filepath.Join(dir, "not-an-author.json"))
		if _, err := svc.ListAuthors(); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("ListAuthors error = %v, want ErrCorrupt", err)
		}
	})

	t.Run("hidden_and_non_json_ignored", func(t *testing.T) {
		writeRaw(".author-abcdef123456.json.tmp-123", "junk")
		writeRaw("notes.txt", "junk")
		defer os.Remove(filepath.Join(dir, ".author-abcdef123456.json.tmp-123"))
		defer os.Remove(filepath.Join(dir, "notes.txt"))
		list, err := svc.ListAuthors()
		if err != nil || len(list) != 0 {
			t.Fatalf("ListAuthors = %v, %v; want empty", list, err)
		}
	})
}

func TestAuthorCredentialsMutationAndConcurrency(t *testing.T) {
	svc := newTestService(t, nil)
	author := &Author{
		SchemaVersion: AuthorSchemaVersion,
		AuthorID:      testAuthorID,
		DisplayName:   "Alice",
		CreatedAt:     testTime(),
		Credentials:   []webauthn.Credential{testCredential(1)},
	}
	if err := svc.createAuthor(author); err != nil {
		t.Fatal(err)
	}
	if err := svc.appendCredential(testAuthorID, testCredential(2)); err != nil {
		t.Fatal(err)
	}
	if err := svc.appendCredential(testAuthorID, testCredential(2)); !errors.Is(err, ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	if err := svc.appendCredential("author-ffffffffffff", testCredential(3)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("append to missing author error = %v, want ErrNotFound", err)
	}

	updated := testCredential(1)
	updated.Authenticator.SignCount = 42
	updated.Flags.UserVerified = false
	got, err := svc.replaceCredentialAndGet(testAuthorID, updated)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Credentials) != 2 || got.Credentials[0].Authenticator.SignCount != 42 || got.Credentials[0].Flags.UserVerified {
		t.Fatalf("credential not updated: %+v", got.Credentials[0])
	}
	if got.Credentials[1].Authenticator.SignCount != 7 {
		t.Fatalf("second credential changed unexpectedly: %+v", got.Credentials[1])
	}

	missing := testCredential(9)
	if _, err := svc.replaceCredentialAndGet(testAuthorID, missing); !errors.Is(err, ErrCredentialNotFound) {
		t.Fatalf("replace missing credential error = %v, want ErrCredentialNotFound", err)
	}

	// Concurrent appends of distinct credentials must all survive.
	const extra = 16
	var wg sync.WaitGroup
	errCh := make(chan error, extra)
	for i := 0; i < extra; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cred := testCredential(byte(100 + i))
			errCh <- svc.appendCredential(testAuthorID, cred)
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent append: %v", err)
		}
	}
	final, err := svc.GetAuthor(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	if len(final.Credentials) != 2+extra {
		t.Fatalf("final credentials = %d, want %d", len(final.Credentials), 2+extra)
	}
	entries, err := os.ReadDir(svc.authorsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("leftover files after concurrent writes: %v", entries)
	}
}
