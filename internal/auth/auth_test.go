package auth

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	testAuthorID  = "author-abcdef123456"
	testAuthorID2 = "author-abcdef654321"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock(t time.Time) *fakeClock {
	return &fakeClock{t: t}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

func testTime() time.Time {
	return time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
}

func newTestService(t *testing.T, clock *fakeClock, opts ...func(*Config)) *Service {
	t.Helper()
	cfg := Config{
		DataDir:    t.TempDir(),
		SiteName:   "Test Wiki",
		BaseURL:    "https://wiki.example.com",
		SessionTTL: time.Hour,
	}
	if clock != nil {
		cfg.Now = clock.Now
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc
}

func testCredential(id byte) webauthn.Credential {
	return webauthn.Credential{
		ID:                []byte{id, 'c', 'r', 'e', 'd'},
		PublicKey:         []byte{0xA5, id, 0x01, 0x02},
		AttestationType:   "none",
		AttestationFormat: "none",
		Flags: webauthn.CredentialFlags{
			UserPresent:  true,
			UserVerified: true,
		},
		Authenticator: webauthn.Authenticator{
			AAGUID:    []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16},
			SignCount: 7,
		},
	}
}

func writeAuthorFixture(t *testing.T, svc *Service, author *Author) {
	t.Helper()
	path, err := svc.authorPath(author.AuthorID)
	if err != nil {
		t.Fatalf("authorPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(author, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func findResponseCookie(rec interface{ Result() *http.Response }, name string) *http.Cookie {
	resp := rec.Result()
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func setCookies(rec interface{ Result() *http.Response }) []*http.Cookie {
	return rec.Result().Cookies()
}
