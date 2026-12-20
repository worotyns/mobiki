// Package config loads and validates Mobiki configuration.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultSiteName      = "Mobiki"
	DefaultBaseURL       = "http://localhost:8080"
	DefaultListenAddr    = ":8080"
	DefaultDataDir       = "./data"
	DefaultSessionTTL    = 168 * time.Hour
	DefaultPageLockTTL   = 15 * time.Minute
	DefaultMaxAssetBytes = 10 << 20 // 10 MiB
	DefaultAutosave      = 1500 * time.Millisecond
	DefaultHeartbeat     = 60 * time.Second
)

// Config is the runtime configuration. Durations are strings accepting Go duration syntax.
type Config struct {
	SiteName      string `json:"site_name"`
	BaseURL       string `json:"base_url"`
	DataDir       string `json:"data_dir"`
	ListenAddr    string `json:"listen_addr,omitempty"`
	SessionTTL    string `json:"session_ttl,omitempty"`
	PageLockTTL   string `json:"page_lock_ttl,omitempty"`
	MaxAssetBytes int64  `json:"max_asset_bytes,omitempty"`
	CookieSecure  *bool  `json:"cookie_secure,omitempty"`

	SessionTTLDuration  time.Duration `json:"-"`
	PageLockTTLDuration time.Duration `json:"-"`
}

// Default returns configuration with all defaults filled in.
func Default() Config {
	return Config{
		SiteName:            DefaultSiteName,
		BaseURL:             DefaultBaseURL,
		DataDir:             DefaultDataDir,
		ListenAddr:          DefaultListenAddr,
		SessionTTL:          DefaultSessionTTL.String(),
		PageLockTTL:         DefaultPageLockTTL.String(),
		MaxAssetBytes:       DefaultMaxAssetBytes,
		SessionTTLDuration:  DefaultSessionTTL,
		PageLockTTLDuration: DefaultPageLockTTL,
	}
}

// Load reads config from path, applying defaults for omitted fields. A missing file
// returns os.ErrNotExist wrapped so callers can decide whether to use defaults.
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// LoadOrDefault loads path, or Default() if the file does not exist.
func LoadOrDefault(path string) (Config, error) {
	cfg, err := Load(path)
	if err == nil {
		return cfg, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		cfg = Default()
		if err := cfg.Validate(); err != nil {
			return Config{}, err
		}
		return cfg, nil
	}
	return Config{}, err
}

// Validate applies defaults and checks all fields.
func (c *Config) Validate() error {
	if strings.TrimSpace(c.SiteName) == "" {
		c.SiteName = DefaultSiteName
	}
	c.SiteName = strings.TrimSpace(c.SiteName)
	if c.BaseURL == "" {
		c.BaseURL = DefaultBaseURL
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid base_url %q: expected http(s)://host", c.BaseURL)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("invalid base_url %q: userinfo, query and fragment are not allowed", c.BaseURL)
	}
	u.Path = strings.TrimRight(u.Path, "/")
	c.BaseURL = strings.TrimRight(u.String(), "/")

	if c.DataDir == "" {
		c.DataDir = DefaultDataDir
	}
	if c.ListenAddr == "" {
		c.ListenAddr = DefaultListenAddr
	}
	if c.SessionTTL == "" {
		c.SessionTTL = DefaultSessionTTL.String()
	}
	c.SessionTTLDuration, err = time.ParseDuration(c.SessionTTL)
	if err != nil || c.SessionTTLDuration <= 0 {
		return fmt.Errorf("invalid session_ttl %q: expected positive duration", c.SessionTTL)
	}
	if c.PageLockTTL == "" {
		c.PageLockTTL = DefaultPageLockTTL.String()
	}
	c.PageLockTTLDuration, err = time.ParseDuration(c.PageLockTTL)
	if err != nil || c.PageLockTTLDuration <= 0 {
		return fmt.Errorf("invalid page_lock_ttl %q: expected positive duration", c.PageLockTTL)
	}
	if c.MaxAssetBytes == 0 {
		c.MaxAssetBytes = DefaultMaxAssetBytes
	}
	if c.MaxAssetBytes < 0 {
		return fmt.Errorf("invalid max_asset_bytes: must be positive")
	}
	if c.CookieSecure != nil && *c.CookieSecure && u.Scheme != "https" {
		// Allowed for local proxies, but warn only via documentation; no error.
		_ = u
	}
	return nil
}

// SecureCookies reports whether cookies should carry the Secure attribute.
func (c Config) SecureCookies() bool {
	if c.CookieSecure != nil {
		return *c.CookieSecure
	}
	return strings.HasPrefix(strings.ToLower(c.BaseURL), "https://")
}

// IsHTTPS reports whether BaseURL uses https.
func (c Config) IsHTTPS() bool {
	return strings.HasPrefix(strings.ToLower(c.BaseURL), "https://")
}

// AbsDataDir returns the absolute data directory path.
func (c Config) AbsDataDir() (string, error) {
	return filepath.Abs(c.DataDir)
}

// InitDataDir creates the standard filesystem layout and a data .gitignore without
// removing any existing data.
func InitDataDir(dataDir string) error {
	if dataDir == "" {
		return errors.New("data_dir is empty")
	}
	dirs := []string{
		filepath.Join(dataDir, "pages"),
		filepath.Join(dataDir, "drafts"),
		filepath.Join(dataDir, "authors"),
		filepath.Join(dataDir, "assets", "images"),
		filepath.Join(dataDir, "assets", "audio"),
		filepath.Join(dataDir, "assets", "video"),
		filepath.Join(dataDir, "assets", "attachments"),
		filepath.Join(dataDir, "indexes"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("create %s: %w", d, err)
		}
	}
	gitignorePath := filepath.Join(dataDir, ".gitignore")
	if _, err := os.Stat(gitignorePath); errors.Is(err, os.ErrNotExist) {
		content := "# Runtime\n*.log\n*.pid\n\n# Secrets and sessions\n.env\n.env.*\nsecrets/\nsessions/\n\n# Temporary data\ntmp/\ntemp/\n*.tmp\nlogs/\n\n# Cache and rebuildable data\ncache/\nindexes/\n\n# Drafts are excluded from Git backups by default; scripts/git-backup.sh\n# can include them with GIT_BACKUP_INCLUDE_DRAFTS=1.\ndrafts/\n"
		if err := os.WriteFile(gitignorePath, []byte(content), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", gitignorePath, err)
		}
	}
	return nil
}
