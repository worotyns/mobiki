package auth

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/worotyns/mobiki/internal/fsutil"
)

func TestNewServiceValidation(t *testing.T) {
	t.Run("defaults_http_localhost", func(t *testing.T) {
		dir := t.TempDir()
		svc, err := NewService(Config{DataDir: dir, BaseURL: "http://localhost:8080"})
		if err != nil {
			t.Fatal(err)
		}
		if svc.RPID() != "localhost" || svc.RPOrigin() != "http://localhost:8080" {
			t.Fatalf("rpid/origin = %q / %q", svc.RPID(), svc.RPOrigin())
		}
		if svc.SiteName() != DefaultSiteName {
			t.Fatalf("site name = %q", svc.SiteName())
		}
		if svc.CookieSecure() {
			t.Fatal("http default should not be Secure")
		}
		if svc.SessionTTL() != DefaultSessionTTL {
			t.Fatalf("session TTL = %v", svc.SessionTTL())
		}
		if svc.RateLimiter() == nil {
			t.Fatal("nil rate limiter")
		}
	})

	t.Run("https_normalizes_host_and_keeps_port", func(t *testing.T) {
		svc, err := NewService(Config{
			DataDir:  t.TempDir(),
			SiteName: "  My Wiki  ",
			BaseURL:  "https://Wiki.Example.com:8443/wiki/",
		})
		if err != nil {
			t.Fatal(err)
		}
		if svc.RPID() != "wiki.example.com" || svc.RPOrigin() != "https://wiki.example.com:8443" {
			t.Fatalf("rpid/origin = %q / %q", svc.RPID(), svc.RPOrigin())
		}
		if svc.SiteName() != "My Wiki" {
			t.Fatalf("site name = %q", svc.SiteName())
		}
		if !svc.CookieSecure() {
			t.Fatal("https default should be Secure")
		}
	})

	t.Run("cookie_secure_overrides", func(t *testing.T) {
		svc, err := NewService(Config{
			DataDir:      t.TempDir(),
			BaseURL:      "http://localhost:8080",
			CookieSecure: true,
		})
		if err != nil || !svc.CookieSecure() {
			t.Fatalf("explicit secure http: %v, secure=%v", err, svc != nil && svc.CookieSecure())
		}
		svc, err = NewService(Config{
			DataDir:         t.TempDir(),
			BaseURL:         "https://wiki.example.com",
			InsecureCookies: true,
		})
		if err != nil || svc.CookieSecure() {
			t.Fatalf("insecure override: %v, secure=%v", err, svc != nil && svc.CookieSecure())
		}
	})

	bad := []Config{
		{DataDir: "", BaseURL: "https://example.com"},
		{DataDir: t.TempDir(), BaseURL: ""},
		{DataDir: t.TempDir(), BaseURL: "ftp://example.com"},
		{DataDir: t.TempDir(), BaseURL: "https://"},
		{DataDir: t.TempDir(), BaseURL: "not a url"},
		{DataDir: t.TempDir(), BaseURL: "https://user:pass@example.com"},
		{DataDir: t.TempDir(), BaseURL: "https://example.com?x=1"},
		{DataDir: t.TempDir(), BaseURL: "https://example.com#frag"},
		{DataDir: t.TempDir(), BaseURL: "https://127.0.0.1:8080"},
		{DataDir: t.TempDir(), BaseURL: "https://-bad.example.com"},
		{DataDir: t.TempDir(), BaseURL: "https://example.com", SessionTTL: -time.Second},
		{DataDir: t.TempDir(), BaseURL: "https://example.com", CeremonyTTL: -time.Second},
		{DataDir: t.TempDir(), BaseURL: "https://example.com", RateLimit: -1},
		{DataDir: t.TempDir(), BaseURL: "https://example.com", RateLimitWindow: -time.Second},
	}
	for i, cfg := range bad {
		if _, err := NewService(cfg); err == nil {
			t.Errorf("case %d: NewService(%+v) succeeded, want error", i, cfg)
		}
	}
}

func decodeUserID(t *testing.T, id any) string {
	t.Helper()
	switch v := id.(type) {
	case protocol.URLEncodedBase64:
		b, err := v.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		decoded, err := base64.RawURLEncoding.DecodeString(s)
		if err != nil {
			t.Fatalf("decode user id JSON %q: %v", s, err)
		}
		return string(decoded)
	case []byte:
		return string(v)
	case string:
		return v
	default:
		t.Fatalf("unexpected user id type %T", id)
		return ""
	}
}

func TestBeginRegistrationOptions(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock)

	creation, ceremonyID, err := svc.BeginRegistration("  Alice   Smith  ")
	if err != nil {
		t.Fatal(err)
	}
	if creation.Response.RelyingParty.ID != "wiki.example.com" || creation.Response.RelyingParty.Name != "Test Wiki" {
		t.Fatalf("unexpected RP: %+v", creation.Response.RelyingParty)
	}
	if creation.Response.User.Name != "Alice Smith" || creation.Response.User.DisplayName != "Alice Smith" {
		t.Fatalf("unexpected user entity: %+v", creation.Response.User)
	}
	authorID := decodeUserID(t, creation.Response.User.ID)
	if err := fsutil.ValidateAuthorID(authorID); err != nil {
		t.Fatalf("author id %q invalid: %v", authorID, err)
	}
	if len(authorID) < len("author-")+12 {
		t.Fatalf("author id too short: %q", authorID)
	}
	if len(creation.Response.Challenge) < 16 {
		t.Fatalf("challenge too short: %d", len(creation.Response.Challenge))
	}
	sel := creation.Response.AuthenticatorSelection
	if sel.UserVerification != protocol.VerificationRequired {
		t.Fatalf("userVerification = %q, want required", sel.UserVerification)
	}
	if sel.ResidentKey != protocol.ResidentKeyRequirementRequired {
		t.Fatalf("residentKey = %q, want required", sel.ResidentKey)
	}
	if sel.RequireResidentKey == nil || !*sel.RequireResidentKey {
		t.Fatalf("requireResidentKey = %v, want true", sel.RequireResidentKey)
	}
	if decoded, err := base64.RawURLEncoding.DecodeString(ceremonyID); err != nil || len(decoded) != 32 {
		t.Fatalf("ceremony id not 32-byte base64url: %v len=%d", err, len(decoded))
	}
	if svc.ceremonies.count() != 1 {
		t.Fatalf("ceremony count = %d, want 1", svc.ceremonies.count())
	}
	if count, err := svc.AuthorCount(); err != nil || count != 0 {
		t.Fatalf("author persisted before finish: count=%d err=%v", count, err)
	}
	if _, err := svc.GetAuthor(authorID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetAuthor before finish = %v, want ErrNotFound", err)
	}

	creation2, ceremonyID2, err := svc.BeginRegistration("Bob Jones")
	if err != nil {
		t.Fatal(err)
	}
	authorID2 := decodeUserID(t, creation2.Response.User.ID)
	if authorID2 == authorID {
		t.Fatal("two registrations generated the same author id")
	}
	if string(creation2.Response.Challenge) == string(creation.Response.Challenge) {
		t.Fatal("two registrations generated the same challenge")
	}
	if ceremonyID2 == ceremonyID {
		t.Fatal("two registrations generated the same ceremony id")
	}
	if svc.ceremonies.count() != 2 {
		t.Fatalf("ceremony count = %d, want 2", svc.ceremonies.count())
	}

	for _, bad := range []string{"", "   ", "Alice", "Alice 123", "Alice #2", "a\nb", strings.Repeat("x", 81)} {
		if _, _, err := svc.BeginRegistration(bad); !errors.Is(err, ErrInvalidDisplayName) {
			t.Errorf("BeginRegistration(%q) error = %v, want ErrInvalidDisplayName", bad, err)
		}
	}
	if svc.ceremonies.count() != 2 {
		t.Fatalf("failed BeginRegistration left ceremony behind: %d", svc.ceremonies.count())
	}
}

func TestBeginRegistrationDoesNotReserveDisplayName(t *testing.T) {
	svc := newTestService(t, nil)
	first, _, err := svc.BeginRegistration("Mateusz Worotyński")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := svc.BeginRegistration("  Mateusz   Worotyński ")
	if err != nil {
		t.Fatal(err)
	}
	for i, creation := range []*protocol.CredentialCreation{first, second} {
		if creation.Response.User.DisplayName != "Mateusz Worotyński" {
			t.Fatalf("begin %d display name = %q, want base without suffix", i, creation.Response.User.DisplayName)
		}
	}
	if count, err := svc.AuthorCount(); err != nil || count != 0 {
		t.Fatalf("author persisted before finish: count=%d err=%v", count, err)
	}
}

func TestBeginDiscoverableLoginOptions(t *testing.T) {
	svc := newTestService(t, nil)
	assertion, ceremonyID, err := svc.BeginDiscoverableLogin()
	if err != nil {
		t.Fatal(err)
	}
	if assertion.Response.RelyingPartyID != "wiki.example.com" {
		t.Fatalf("RPID = %q", assertion.Response.RelyingPartyID)
	}
	if len(assertion.Response.Challenge) < 16 {
		t.Fatalf("challenge too short")
	}
	if assertion.Response.UserVerification != protocol.VerificationRequired {
		t.Fatalf("userVerification = %q, want required", assertion.Response.UserVerification)
	}
	if len(assertion.Response.AllowedCredentials) != 0 {
		t.Fatalf("discoverable login should not restrict credentials: %v", assertion.Response.AllowedCredentials)
	}
	if decoded, err := base64.RawURLEncoding.DecodeString(ceremonyID); err != nil || len(decoded) != 32 {
		t.Fatalf("ceremony id not 32-byte base64url: %v len=%d", err, len(decoded))
	}
	assertion2, ceremonyID2, err := svc.BeginDiscoverableLogin()
	if err != nil {
		t.Fatal(err)
	}
	if string(assertion2.Response.Challenge) == string(assertion.Response.Challenge) {
		t.Fatal("login challenges are not unique")
	}
	if ceremonyID2 == ceremonyID {
		t.Fatal("login ceremony ids are not unique")
	}
}

func TestCeremonyOneTimeAndPurposeBinding(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock)

	if _, _, _, err := svc.FinishRegistration("unknown", httptest.NewRequest("POST", "/", nil)); !errors.Is(err, ErrCeremonyInvalid) {
		t.Fatalf("unknown ceremony error = %v, want ErrCeremonyInvalid", err)
	}
	if _, _, _, err := svc.FinishRegistration("", httptest.NewRequest("POST", "/", nil)); !errors.Is(err, ErrCeremonyInvalid) {
		t.Fatalf("empty ceremony error = %v, want ErrCeremonyInvalid", err)
	}

	// Registration failure consumes the ceremony and does not write an author.
	_, regID, err := svc.BeginRegistration("Alice Smith")
	if err != nil {
		t.Fatal(err)
	}
	badReq := httptest.NewRequest("POST", "/register/finish", strings.NewReader(`{}`))
	badReq.Header.Set("Content-Type", "application/json")
	if _, _, _, err := svc.FinishRegistration(regID, badReq); err == nil {
		t.Fatal("FinishRegistration with invalid response succeeded")
	} else if errors.Is(err, ErrCeremonyInvalid) {
		t.Fatalf("first finish should fail validation, got ceremony error: %v", err)
	}
	if svc.ceremonies.count() != 0 {
		t.Fatalf("failed finish left ceremony behind: %d", svc.ceremonies.count())
	}
	if count, _ := svc.AuthorCount(); count != 0 {
		t.Fatalf("failed registration persisted an author: %d", count)
	}
	if _, _, _, err := svc.FinishRegistration(regID, badReq); !errors.Is(err, ErrCeremonyInvalid) {
		t.Fatalf("reused ceremony error = %v, want ErrCeremonyInvalid", err)
	}

	// Expiry.
	_, expID, err := svc.BeginRegistration("Alice Smith")
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(DefaultCeremonyTTL)
	if _, _, _, err := svc.FinishRegistration(expID, badReq); !errors.Is(err, ErrCeremonyInvalid) {
		t.Fatalf("expired ceremony error = %v, want ErrCeremonyInvalid", err)
	}
	if svc.ceremonies.count() != 0 {
		t.Fatalf("expired ceremony not cleaned: %d", svc.ceremonies.count())
	}

	// Not expired just before TTL (validated request fails, ceremony consumed).
	_, almostID, err := svc.BeginRegistration("Alice Smith")
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(DefaultCeremonyTTL - time.Second)
	if _, _, _, err := svc.FinishRegistration(almostID, badReq); err == nil || errors.Is(err, ErrCeremonyInvalid) {
		t.Fatalf("ceremony before TTL error = %v, want validation error", err)
	}

	// Purpose mismatch is rejected and consumes the ceremony.
	_, loginID, err := svc.BeginDiscoverableLogin()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.FinishRegistration(loginID, badReq); !errors.Is(err, ErrCeremonyPurpose) {
		t.Fatalf("purpose mismatch error = %v, want ErrCeremonyPurpose", err)
	}
	if _, _, _, err := svc.FinishDiscoverableLogin(loginID, badReq); !errors.Is(err, ErrCeremonyInvalid) {
		t.Fatalf("consumed ceremony error = %v, want ErrCeremonyInvalid", err)
	}

	_, regID2, err := svc.BeginRegistration("Alice Smith")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := svc.FinishDiscoverableLogin(regID2, badReq); !errors.Is(err, ErrCeremonyPurpose) {
		t.Fatalf("login with register ceremony error = %v, want ErrCeremonyPurpose", err)
	}
}

func TestFinishDiscoverableLoginFailureIsGenericAndConsumes(t *testing.T) {
	svc := newTestService(t, nil)
	_, loginID, err := svc.BeginDiscoverableLogin()
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/login/finish", strings.NewReader(`{"id":"bad"}`))
	req.Header.Set("Content-Type", "application/json")
	_, _, _, err = svc.FinishDiscoverableLogin(loginID, req)
	if !errors.Is(err, ErrAuthenticationFailed) {
		t.Fatalf("error = %v, want ErrAuthenticationFailed", err)
	}
	if err.Error() != ErrAuthenticationFailed.Error() {
		t.Fatalf("login error leaked details: %q", err.Error())
	}
	if svc.ceremonies.count() != 0 {
		t.Fatalf("failed login left ceremony: %d", svc.ceremonies.count())
	}
	if _, _, _, err := svc.FinishDiscoverableLogin(loginID, req); !errors.Is(err, ErrCeremonyInvalid) {
		t.Fatalf("reused login ceremony error = %v, want ErrCeremonyInvalid", err)
	}
}

func TestAddPasskeyBeginsAndExcludesExisting(t *testing.T) {
	svc := newTestService(t, nil)
	author := &Author{
		SchemaVersion: AuthorSchemaVersion,
		AuthorID:      testAuthorID,
		DisplayName:   "Alice Smith",
		CreatedAt:     testTime(),
		Credentials:   []webauthn.Credential{testCredential(1), testCredential(2)},
	}
	if err := svc.createAuthor(author); err != nil {
		t.Fatal(err)
	}

	creation, ceremonyID, err := svc.BeginAddPasskey(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	if creation.Response.RelyingParty.ID != "wiki.example.com" {
		t.Fatalf("RPID = %q", creation.Response.RelyingParty.ID)
	}
	if got := decodeUserID(t, creation.Response.User.ID); got != testAuthorID {
		t.Fatalf("user id = %q, want %q", got, testAuthorID)
	}
	if creation.Response.User.DisplayName != "Alice Smith" {
		t.Fatalf("display name = %q", creation.Response.User.DisplayName)
	}
	if len(creation.Response.CredentialExcludeList) != 2 {
		t.Fatalf("exclude list len = %d, want 2", len(creation.Response.CredentialExcludeList))
	}
	for i, desc := range creation.Response.CredentialExcludeList {
		want := testCredential(byte(i + 1)).ID
		if string(desc.CredentialID) != string(want) {
			t.Fatalf("exclude[%d] = %v, want %v", i, desc.CredentialID, want)
		}
	}
	if _, err := base64.RawURLEncoding.DecodeString(ceremonyID); err != nil {
		t.Fatalf("ceremony id invalid: %v", err)
	}

	if _, _, err := svc.BeginAddPasskey("author-ffffffffffff"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing author error = %v, want ErrNotFound", err)
	}
	if _, _, err := svc.BeginAddPasskey("bad"); !errors.Is(err, ErrInvalidAuthorID) {
		t.Fatalf("invalid author error = %v, want ErrInvalidAuthorID", err)
	}
}

func TestFinishAddPasskeyBindingAndFailure(t *testing.T) {
	svc := newTestService(t, nil)
	for _, id := range []string{testAuthorID, testAuthorID2} {
		if err := svc.createAuthor(&Author{
			SchemaVersion: AuthorSchemaVersion,
			AuthorID:      id,
			DisplayName:   "Author Person",
			CreatedAt:     testTime(),
			Credentials:   []webauthn.Credential{testCredential(1)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	_, cid, err := svc.BeginAddPasskey(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	badReq := httptest.NewRequest("POST", "/passkey", strings.NewReader(`{}`))
	badReq.Header.Set("Content-Type", "application/json")
	if err := svc.FinishAddPasskey(testAuthorID2, cid, badReq); !errors.Is(err, ErrCeremonyAuthorMismatch) {
		t.Fatalf("author mismatch error = %v, want ErrCeremonyAuthorMismatch", err)
	}
	// Ceremony is consumed even on mismatch.
	if err := svc.FinishAddPasskey(testAuthorID, cid, badReq); !errors.Is(err, ErrCeremonyInvalid) {
		t.Fatalf("consumed ceremony error = %v, want ErrCeremonyInvalid", err)
	}

	_, cid2, err := svc.BeginAddPasskey(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.FinishAddPasskey(testAuthorID, cid2, badReq); err == nil || errors.Is(err, ErrCeremonyInvalid) {
		t.Fatalf("invalid finish error = %v, want registration failure", err)
	}
	if err := svc.FinishAddPasskey(testAuthorID, cid2, badReq); !errors.Is(err, ErrCeremonyInvalid) {
		t.Fatalf("reused add-passkey ceremony error = %v, want ErrCeremonyInvalid", err)
	}
	got, err := svc.GetAuthor(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Credentials) != 1 {
		t.Fatalf("failed finish changed credentials: %d", len(got.Credentials))
	}
}

func TestServiceRateLimiterDefaultsAndConfig(t *testing.T) {
	clock := newFakeClock(testTime())
	svc := newTestService(t, clock)
	rl := svc.RateLimiter()
	for i := 0; i < DefaultAuthRateLimit; i++ {
		if !rl.Allow("client") {
			t.Fatalf("request %d denied by default limiter", i+1)
		}
	}
	if rl.Allow("client") {
		t.Fatal("default limiter allowed over limit")
	}
	if rl.RetryAfter("client") <= 0 {
		t.Fatal("expected positive retry after")
	}

	custom := newTestService(t, clock, func(c *Config) {
		c.RateLimit = 2
		c.RateLimitWindow = time.Minute
	})
	if !custom.RateLimiter().Allow("x") || !custom.RateLimiter().Allow("x") || custom.RateLimiter().Allow("x") {
		t.Fatal("custom limiter did not enforce limit 2")
	}
}

func TestDestroyRequestSessionRotationHelper(t *testing.T) {
	svc := newTestService(t, nil)
	_, token, err := svc.CreateSession(testAuthorID)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/login/finish", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: token})
	svc.destroyRequestSession(req)
	if _, ok := svc.ValidateSession(token); ok {
		t.Fatal("request session was not destroyed")
	}
}

func TestNewServiceRejectsSymlinkedAuthorsDirAndUsesPrivateDir(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "authors")); err != nil {
		t.Fatal(err)
	}
	if _, err := NewService(Config{DataDir: dir, BaseURL: "http://localhost:8080"}); err == nil {
		t.Fatal("NewService accepted a symlinked authors directory")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("symlink target was modified: %v", entries)
	}

	dir2 := t.TempDir()
	svc, err := NewService(Config{DataDir: dir2, BaseURL: "http://localhost:8080"})
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(svc.authorsDir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("authors dir mode = %v, want 0700", fi.Mode().Perm())
	}
}

func TestValidateAssertedCredentialRejectsCloneWarning(t *testing.T) {
	okCred := testCredential(1)
	if err := validateAssertedCredential(&okCred); err != nil {
		t.Fatalf("valid credential rejected: %v", err)
	}
	if err := validateAssertedCredential(nil); !errors.Is(err, ErrAuthenticationFailed) {
		t.Fatalf("nil credential error = %v", err)
	}
	clone := testCredential(1)
	clone.Authenticator.CloneWarning = true
	if err := validateAssertedCredential(&clone); !errors.Is(err, ErrAuthenticationFailed) {
		t.Fatalf("clone warning credential error = %v, want ErrAuthenticationFailed", err)
	}
}
