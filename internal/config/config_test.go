package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadDefaultsAndValidate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"site_name":"My Wiki","base_url":"https://wiki.example.com/","data_dir":"./data","session_ttl":"24h","page_lock_ttl":"5m"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SiteName != "My Wiki" || cfg.BaseURL != "https://wiki.example.com" || cfg.SessionTTLDuration != 24*time.Hour || cfg.PageLockTTLDuration != 5*time.Minute {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if !cfg.SecureCookies() || !cfg.IsHTTPS() {
		t.Fatal("expected secure cookies for https base_url")
	}
	if cfg.MaxAssetBytes != DefaultMaxAssetBytes || cfg.ListenAddr != DefaultListenAddr {
		t.Fatalf("defaults not applied: %+v", cfg)
	}
}

func TestLoadOrDefault(t *testing.T) {
	cfg, err := LoadOrDefault(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SiteName != DefaultSiteName || cfg.DataDir != DefaultDataDir || cfg.SessionTTLDuration != DefaultSessionTTL || cfg.PageLockTTLDuration != DefaultPageLockTTL {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.SecureCookies() {
		t.Fatal("http localhost should default to non-secure cookies")
	}
	secure := true
	cfg.CookieSecure = &secure
	if !cfg.SecureCookies() {
		t.Fatal("explicit cookie_secure override ignored")
	}
}

func TestFaviconValidation(t *testing.T) {
	valid := []string{
		"",
		"/static/icons/icon-192.png",
		"/static/icons/icon-512.png",
		"/static/icons/custom.webp",
		"/static/icons/custom.ico",
		"/static/icons/custom.svg",
		"/assets/asset-abcdef123456",
		"/assets/asset-0123456789abcdef",
	}
	for _, raw := range valid {
		if err := ValidateFavicon(raw); err != nil {
			t.Errorf("ValidateFavicon(%q) = %v, want nil", raw, err)
		}
		cfg := Default()
		cfg.Favicon = raw
		if err := cfg.Validate(); err != nil {
			t.Errorf("Config.Validate with favicon %q = %v, want nil", raw, err)
		}
	}

	invalid := []string{
		"http://example.com/favicon.ico",
		"https://example.com/favicon.png",
		"//evil.example/favicon.png",
		"javascript:alert(1)",
		"data:image/png;base64,AAAA",
		"../favicon.png",
		"static/icons/icon-192.png",
		"/assets/",
		"/assets/not-an-asset-id",
		"/assets/asset-ABC123",
		"/assets/asset-abc/def",
		"/static/../icons/icon-192.png",
		"/static/icons//icon-192.png",
		"/static/icons/./icon-192.png",
		"/static/icons/icon-192.png/",
		`/static/icons\icon-192.png`,
		"/static/icons/icon-192.js",
		"/static/icons/icon-192.png?x=1",
		"/static/icons/icon-192.png#frag",
		"/static/icons/icon%2e192.png",
		`/static/icons/x" onerror="alert(1)`,
		"/static/icons/<script>.png",
		"/static/icons/icon 192.png",
		"/static/icons/icon\x00192.png",
		"/static/icons/bad\n.png",
		"/favicon.ico",
		"/other/path.png",
	}
	for _, raw := range invalid {
		if err := ValidateFavicon(raw); err == nil {
			t.Errorf("ValidateFavicon(%q) = nil, want error", raw)
		} else if !strings.Contains(err.Error(), "favicon") {
			t.Errorf("ValidateFavicon(%q) error %q does not mention favicon", raw, err)
		}
		cfg := Default()
		cfg.Favicon = raw
		if err := cfg.Validate(); err == nil {
			t.Errorf("Config.Validate accepted invalid favicon %q", raw)
		}
	}
}

func TestLoadFavicon(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"favicon":"/assets/asset-abcdef123456"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Favicon != "/assets/asset-abcdef123456" {
		t.Fatalf("Favicon = %q", cfg.Favicon)
	}

	if err := os.WriteFile(path, []byte(`{"favicon":"http://evil.example/x.png"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("Load accepted external favicon URL")
	}
}

func TestInvalidConfigRejected(t *testing.T) {
	cases := []string{
		`{"base_url":"ftp://example.com"}`,
		`{"base_url":"https://user:pass@example.com"}`,
		`{"session_ttl":"nope"}`,
		`{"page_lock_ttl":"-1m"}`,
		`{"max_asset_bytes":-1}`,
		`{"favicon":"javascript:alert(1)"}`,
		`{"favicon":"/static/../icons/icon-192.png"}`,
		`not-json`,
	}
	for i, raw := range cases {
		p := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(p, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p); err == nil {
			t.Errorf("case %d: expected error for %s", i, raw)
		}
	}
}

func TestInitDataDirIdempotent(t *testing.T) {
	dir := t.TempDir()
	if err := InitDataDir(dir); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "pages", "keep.txt")
	if err := os.WriteFile(marker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := InitDataDir(dir); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		"pages", "drafts", "authors", "indexes",
		"assets/images", "assets/audio", "assets/video", "assets/attachments", ".gitignore",
	} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			t.Errorf("expected %s: %v", p, err)
		}
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("existing data removed")
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	gitignore := string(raw)
	for _, want := range []string{"indexes/", "drafts/", ".env", "tmp/", "secrets/"} {
		if !strings.Contains(gitignore, want) {
			t.Errorf("generated .gitignore missing %q:\n%s", want, gitignore)
		}
	}
}

func TestInitDataDirPreservesExistingGitignore(t *testing.T) {
	dir := t.TempDir()
	custom := "# user-managed\npages/secret.md\n"
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := InitDataDir(dir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != custom {
		t.Fatalf("existing .gitignore overwritten: %q", string(raw))
	}
}
