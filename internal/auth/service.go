// Package auth implements Mobiki's passwordless author authentication:
// JSON-file author storage, WebAuthn/passkey ceremonies, in-memory sessions,
// CSRF protection and rate limiting.
package auth

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/worotyns/mobiki/internal/fsutil"
)

const (
	// DefaultSiteName is used when Config.SiteName is empty.
	DefaultSiteName = "Mobiki"
	// DefaultSessionTTL matches the application default session lifetime.
	DefaultSessionTTL = 168 * time.Hour
)

var (
	ErrNotFound               = errors.New("not found")
	ErrCorrupt                = errors.New("corrupt data")
	ErrInvalidAuthorID        = errors.New("invalid author id")
	ErrInvalidDisplayName     = errors.New("invalid display name")
	ErrDisplayNameUnchanged   = errors.New("display name unchanged")
	ErrAuthorExists           = errors.New("author already exists")
	ErrCredentialExists       = errors.New("credential already exists")
	ErrCredentialNotFound     = errors.New("credential not found")
	ErrCeremonyInvalid        = errors.New("invalid or expired ceremony")
	ErrCeremonyPurpose        = errors.New("ceremony purpose mismatch")
	ErrCeremonyAuthorMismatch = errors.New("ceremony author mismatch")
	ErrSessionInvalid         = errors.New("invalid or expired session")
	ErrRegistrationFailed     = errors.New("registration failed")
	ErrAuthenticationFailed   = errors.New("authentication failed")
)

// Config configures the authentication service.
type Config struct {
	DataDir  string
	SiteName string
	BaseURL  string
	// SessionTTL is the session lifetime; zero selects DefaultSessionTTL.
	SessionTTL time.Duration
	// CookieSecure explicitly enables the Secure cookie attribute. When false,
	// cookies default to Secure for https base URLs and not Secure for http.
	CookieSecure bool
	// InsecureCookies explicitly disables Secure cookies even for https base
	// URLs (useful for a local TLS-terminating proxy setup).
	InsecureCookies bool
	// Now injects a clock for deterministic tests; nil uses time.Now.
	Now func() time.Time
	// CeremonyTTL is the WebAuthn ceremony lifetime; zero selects
	// DefaultCeremonyTTL.
	CeremonyTTL time.Duration
	// RateLimit and RateLimitWindow configure the built-in auth rate limiter;
	// zero values select DefaultAuthRateLimit and DefaultAuthRateWindow.
	RateLimit       int
	RateLimitWindow time.Duration
}

// Service is the authentication facade used by the web layer.
type Service struct {
	cfg        Config
	siteName   string
	rpID       string
	rpOrigin   string
	now        func() time.Time
	wa         *webauthn.WebAuthn
	authorsDir string

	authorLocksMu    sync.Mutex
	authorLocks      map[string]*sync.Mutex
	authorCreationMu sync.Mutex

	mcpTokensMu sync.RWMutex
	mcpTokens   map[string]mcpTokenIndexEntry

	ceremonies  *ceremonyStore
	sessions    *sessionStore
	rateLimiter *RateLimiter

	sessionTTL   time.Duration
	ceremonyTTL  time.Duration
	cookieSecure bool
}

// NewService validates the configuration, prepares the authors directory and
// constructs the WebAuthn relying party.
func NewService(cfg Config) (*Service, error) {
	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir == "" {
		return nil, errors.New("auth: data_dir is required")
	}
	if cfg.SessionTTL < 0 {
		return nil, errors.New("auth: session_ttl must be positive")
	}
	sessionTTL := cfg.SessionTTL
	if sessionTTL == 0 {
		sessionTTL = DefaultSessionTTL
	}
	if cfg.CeremonyTTL < 0 {
		return nil, errors.New("auth: ceremony_ttl must be positive")
	}
	ceremonyTTL := cfg.CeremonyTTL
	if ceremonyTTL == 0 {
		ceremonyTTL = DefaultCeremonyTTL
	}
	if cfg.RateLimit < 0 {
		return nil, errors.New("auth: rate_limit must not be negative")
	}
	rateLimit := cfg.RateLimit
	if rateLimit == 0 {
		rateLimit = DefaultAuthRateLimit
	}
	if cfg.RateLimitWindow < 0 {
		return nil, errors.New("auth: rate_limit_window must not be negative")
	}
	rateWindow := cfg.RateLimitWindow
	if rateWindow == 0 {
		rateWindow = DefaultAuthRateWindow
	}

	siteName := strings.TrimSpace(cfg.SiteName)
	if siteName == "" {
		siteName = DefaultSiteName
	}
	rpID, origin, isHTTPS, err := parseBaseURL(cfg.BaseURL)
	if err != nil {
		return nil, err
	}

	wa, err := webauthn.New(&webauthn.Config{
		RPID:          rpID,
		RPDisplayName: siteName,
		RPOrigins:     []string{origin},
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			// Passkeys must verify the user (PIN, biometric or device unlock);
			// do not accept mere presence-only assertions.
			UserVerification: protocol.VerificationRequired,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("auth: invalid webauthn configuration: %w", err)
	}

	authorsDir := filepath.Join(dataDir, "authors")
	if err := ensurePrivateAuthorsDir(authorsDir); err != nil {
		return nil, err
	}

	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	cookieSecure := false
	switch {
	case cfg.InsecureCookies:
		cookieSecure = false
	case cfg.CookieSecure:
		cookieSecure = true
	default:
		cookieSecure = isHTTPS
	}

	s := &Service{
		cfg:          cfg,
		siteName:     siteName,
		rpID:         rpID,
		rpOrigin:     origin,
		now:          now,
		wa:           wa,
		authorsDir:   authorsDir,
		authorLocks:  make(map[string]*sync.Mutex),
		mcpTokens:    make(map[string]mcpTokenIndexEntry),
		ceremonies:   newCeremonyStore(ceremonyTTL, now),
		sessions:     newSessionStore(sessionTTL, now),
		rateLimiter:  NewRateLimiter(rateLimit, rateWindow, now),
		sessionTTL:   sessionTTL,
		ceremonyTTL:  ceremonyTTL,
		cookieSecure: cookieSecure,
	}
	// Rebuild the in-memory MCP token verification index from persisted author
	// files so tokens survive process restarts.
	s.rebuildMCPTokenIndex()
	return s, nil
}

// ensurePrivateAuthorsDir creates the authors directory with private
// permissions and refuses a symlinked or non-directory path so credentials and
// token hashes cannot be redirected outside the data directory.
func ensurePrivateAuthorsDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("auth: create authors directory: %w", err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("auth: stat authors directory: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("auth: authors directory %q is not a safe directory", dir)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("auth: chmod authors directory: %w", err)
	}
	return nil
}

func parseBaseURL(raw string) (rpID, origin string, isHTTPS bool, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false, errors.New("auth: base_url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", false, fmt.Errorf("auth: invalid base_url %q: %w", raw, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" || u.Host == "" {
		return "", "", false, fmt.Errorf("auth: invalid base_url %q: expected http(s)://host", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", "", false, fmt.Errorf("auth: invalid base_url %q: userinfo, query and fragment are not allowed", raw)
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return "", "", false, fmt.Errorf("auth: invalid base_url %q: missing host", raw)
	}
	rpID = strings.ToLower(host)
	origin = scheme + "://" + strings.ToLower(u.Host)
	isHTTPS = scheme == "https"
	return rpID, origin, isHTTPS, nil
}

// RPID returns the configured WebAuthn Relying Party ID.
func (s *Service) RPID() string { return s.rpID }

// RPOrigin returns the configured single WebAuthn origin.
func (s *Service) RPOrigin() string { return s.rpOrigin }

// VisibleDisplayName is the method form of the package helper, using the
// caller-supplied instant.
func (s *Service) VisibleDisplayName(author *Author, now time.Time) string {
	return VisibleDisplayName(author, now)
}

// SiteName returns the configured relying party display name.
func (s *Service) SiteName() string { return s.siteName }

// RateLimiter returns the service's default in-memory rate limiter for auth
// endpoints.
func (s *Service) RateLimiter() *RateLimiter { return s.rateLimiter }

// webauthnUser adapts an Author (or a not-yet-persisted author during
// registration) to the webauthn.User interface.
type webauthnUser struct {
	id          []byte
	name        string
	displayName string
	credentials []webauthn.Credential
}

func newWebAuthnUser(a *Author) *webauthnUser {
	creds := make([]webauthn.Credential, len(a.Credentials))
	copy(creds, a.Credentials)
	return &webauthnUser{
		id:          []byte(a.AuthorID),
		name:        a.DisplayName,
		displayName: a.DisplayName,
		credentials: creds,
	}
}

func newRegistrationUser(authorID, displayName string) *webauthnUser {
	return &webauthnUser{
		id:          []byte(authorID),
		name:        displayName,
		displayName: displayName,
		credentials: []webauthn.Credential{},
	}
}

func (u *webauthnUser) WebAuthnID() []byte                         { return u.id }
func (u *webauthnUser) WebAuthnName() string                       { return u.name }
func (u *webauthnUser) WebAuthnDisplayName() string                { return u.displayName }
func (u *webauthnUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

func (s *Service) generateAuthorID() (string, error) {
	for attempt := 0; attempt < 16; attempt++ {
		id, err := fsutil.GenerateID("author", authorIDRandomBytes)
		if err != nil {
			return "", fmt.Errorf("generate author id: %w", err)
		}
		if err := validateAuthorID(id); err != nil {
			return "", err
		}
		path, err := s.authorPath(id)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return id, nil
		} else if err != nil {
			return "", fmt.Errorf("stat author path: %w", err)
		}
	}
	return "", errors.New("auth: failed to generate a unique author id")
}

// BeginRegistration starts passkey registration for a new author. The author
// is not persisted until FinishRegistration succeeds.
func (s *Service) BeginRegistration(displayName string) (*protocol.CredentialCreation, string, error) {
	name, err := NormalizeFullName(displayName)
	if err != nil {
		return nil, "", err
	}
	authorID, err := s.generateAuthorID()
	if err != nil {
		return nil, "", err
	}
	user := newRegistrationUser(authorID, name)
	creation, sessionData, err := s.wa.BeginRegistration(
		user,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
	)
	if err != nil {
		return nil, "", fmt.Errorf("auth: begin registration: %w", err)
	}
	ceremonyID, err := s.ceremonies.put(purposeRegister, authorID, name, sessionData)
	if err != nil {
		return nil, "", err
	}
	return creation, ceremonyID, nil
}

// FinishRegistration consumes a registration ceremony, validates the WebAuthn
// response, persists the new author with its first credential and creates a
// new session. Nothing is written if validation fails.
func (s *Service) FinishRegistration(ceremonyID string, r *http.Request) (*Author, *Session, string, error) {
	cer, err := s.ceremonies.take(ceremonyID, purposeRegister)
	if err != nil {
		return nil, nil, "", err
	}
	user := newRegistrationUser(cer.AuthorID, cer.DisplayName)
	credential, err := s.wa.FinishRegistration(user, *cer.SessionData, r)
	if err != nil {
		return nil, nil, "", fmt.Errorf("%w: %v", ErrRegistrationFailed, err)
	}
	if credential == nil {
		return nil, nil, "", ErrRegistrationFailed
	}
	author := &Author{
		SchemaVersion: AuthorSchemaVersion,
		AuthorID:      cer.AuthorID,
		DisplayName:   cer.DisplayName,
		CreatedAt:     s.now(),
		Credentials:   []webauthn.Credential{*credential},
	}
	// Allocate the unique final name only now, after the WebAuthn ceremony has
	// succeeded, so failed or abandoned ceremonies never reserve a suffix.
	if err := s.createAuthorWithUniqueDisplayName(author, cer.DisplayName); err != nil {
		return nil, nil, "", err
	}
	s.destroyRequestSession(r)
	sess, token, err := s.CreateSession(author.AuthorID)
	if err != nil {
		return nil, nil, "", err
	}
	return author, sess, token, nil
}

// BeginDiscoverableLogin starts a usernameless (discoverable passkey) login.
func (s *Service) BeginDiscoverableLogin() (*protocol.CredentialAssertion, string, error) {
	assertion, sessionData, err := s.wa.BeginDiscoverableLogin(
		webauthn.WithUserVerification(protocol.VerificationRequired),
	)
	if err != nil {
		return nil, "", fmt.Errorf("auth: begin login: %w", err)
	}
	ceremonyID, err := s.ceremonies.put(purposeLogin, "", "", sessionData)
	if err != nil {
		return nil, "", err
	}
	return assertion, ceremonyID, nil
}

// validateAssertedCredential rejects a credential whose stored signature
// counter did not advance (the WebAuthn library marks this as CloneWarning).
// The counter update itself is persisted by replaceCredentialAndGet.
func validateAssertedCredential(cred *webauthn.Credential) error {
	if cred == nil || cred.Authenticator.CloneWarning {
		return ErrAuthenticationFailed
	}
	return nil
}

// FinishDiscoverableLogin consumes a login ceremony, locates the author by the
// user handle (author_id) and credential ID, verifies the assertion, updates
// the credential sign count/flags on disk and issues a brand-new session.
// Authentication failures intentionally return a generic ErrAuthenticationFailed.
func (s *Service) FinishDiscoverableLogin(ceremonyID string, r *http.Request) (*Author, *Session, string, error) {
	cer, err := s.ceremonies.take(ceremonyID, purposeLogin)
	if err != nil {
		return nil, nil, "", err
	}
	var found *Author
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		if len(userHandle) == 0 {
			return nil, ErrAuthenticationFailed
		}
		authorID := string(userHandle)
		if err := validateAuthorID(authorID); err != nil {
			return nil, ErrAuthenticationFailed
		}
		author, err := s.GetAuthor(authorID)
		if err != nil {
			return nil, ErrAuthenticationFailed
		}
		if !hasCredentialID(author, rawID) {
			return nil, ErrAuthenticationFailed
		}
		found = author
		return newWebAuthnUser(author), nil
	}
	user, credential, err := s.wa.FinishPasskeyLogin(handler, *cer.SessionData, r)
	if err != nil || user == nil || credential == nil || found == nil {
		return nil, nil, "", ErrAuthenticationFailed
	}
	if !bytes.Equal(user.WebAuthnID(), []byte(found.AuthorID)) {
		return nil, nil, "", ErrAuthenticationFailed
	}
	if err := validateAssertedCredential(credential); err != nil {
		return nil, nil, "", err
	}
	updated, err := s.replaceCredentialAndGet(found.AuthorID, *credential)
	if err != nil {
		return nil, nil, "", ErrAuthenticationFailed
	}
	s.destroyRequestSession(r)
	sess, token, err := s.CreateSession(updated.AuthorID)
	if err != nil {
		return nil, nil, "", err
	}
	return updated, sess, token, nil
}

// BeginAddPasskey starts registration of an additional passkey for an already
// authenticated author, excluding existing credentials.
func (s *Service) BeginAddPasskey(authorID string) (*protocol.CredentialCreation, string, error) {
	author, err := s.GetAuthor(authorID)
	if err != nil {
		return nil, "", err
	}
	descriptors := make([]protocol.CredentialDescriptor, len(author.Credentials))
	for i := range author.Credentials {
		descriptors[i] = author.Credentials[i].Descriptor()
	}
	user := newWebAuthnUser(author)
	creation, sessionData, err := s.wa.BeginRegistration(
		user,
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithExclusions(descriptors),
	)
	if err != nil {
		return nil, "", fmt.Errorf("auth: begin add passkey: %w", err)
	}
	ceremonyID, err := s.ceremonies.put(purposeAddPasskey, author.AuthorID, author.DisplayName, sessionData)
	if err != nil {
		return nil, "", err
	}
	return creation, ceremonyID, nil
}

// FinishAddPasskey consumes an add-passkey ceremony belonging to authorID,
// validates the response and atomically appends the new credential.
func (s *Service) FinishAddPasskey(authorID, ceremonyID string, r *http.Request) error {
	cer, err := s.ceremonies.take(ceremonyID, purposeAddPasskey)
	if err != nil {
		return err
	}
	if cer.AuthorID != authorID {
		return ErrCeremonyAuthorMismatch
	}
	author, err := s.GetAuthor(authorID)
	if err != nil {
		return err
	}
	user := newWebAuthnUser(author)
	credential, err := s.wa.FinishRegistration(user, *cer.SessionData, r)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrRegistrationFailed, err)
	}
	if credential == nil {
		return ErrRegistrationFailed
	}
	return s.appendCredential(authorID, *credential)
}
