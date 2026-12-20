package config

import (
	"errors"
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
	if cfg.MaxAssetBytes != DefaultMaxAssetBytes || cfg.MaxVideoBytes != DefaultMaxVideoBytes || cfg.ListenAddr != DefaultListenAddr {
		t.Fatalf("defaults not applied: %+v", cfg)
	}
}

func TestMaxVideoBytesConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"max_video_bytes":123456,"max_asset_bytes":2048}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxVideoBytes != 123456 || cfg.MaxAssetBytes != 2048 {
		t.Fatalf("loaded limits = asset %d video %d", cfg.MaxAssetBytes, cfg.MaxVideoBytes)
	}
	if cfg.MaxVideoBytes != 250*1024*1024 && DefaultMaxVideoBytes != 250*1024*1024 {
		t.Fatalf("DefaultMaxVideoBytes = %d, want 250 MiB", DefaultMaxVideoBytes)
	}
	if err := os.WriteFile(path, []byte(`{"max_asset_bytes":999999999999}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "max_asset_bytes") {
		t.Fatalf("expected max_asset_bytes cap error, got %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"max_video_bytes":999999999999}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "max_video_bytes") {
		t.Fatalf("expected max_video_bytes cap error, got %v", err)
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
		`{"max_video_bytes":-1}`,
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

func TestSectionsValidationAndFallbacks(t *testing.T) {
	cfg := Default()
	cfg.Sections = []SectionConfig{
		{Path: "wiadomosci", Title: "  Wiadomości   lokalne ", Description: "  Najnowsze   informacje  "},
		{Path: "lokale"},
		{Path: "o-projekcie", Title: "", Description: "O nas"},
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(cfg.Sections) != 3 {
		t.Fatalf("Sections = %+v", cfg.Sections)
	}
	if cfg.Sections[0].Path != "wiadomosci" || cfg.Sections[0].Title != "Wiadomości lokalne" || cfg.Sections[0].Description != "Najnowsze informacje" {
		t.Errorf("section[0] = %+v", cfg.Sections[0])
	}
	if cfg.Sections[1].Path != "lokale" || cfg.Sections[1].Title != "Lokale" || cfg.Sections[1].Description != "" {
		t.Errorf("section[1] = %+v", cfg.Sections[1])
	}
	if cfg.Sections[2].Path != "o-projekcie" || cfg.Sections[2].Title != "O projekcie" {
		t.Errorf("section[2] = %+v", cfg.Sections[2])
	}

	// Empty/omitted sections are valid and stay nil.
	cfg = Default()
	if err := cfg.Validate(); err != nil || cfg.Sections != nil {
		t.Fatalf("Default Validate sections = %+v, err=%v", cfg.Sections, err)
	}
	cfg.Sections = []SectionConfig{}
	if err := cfg.Validate(); err != nil || cfg.Sections != nil {
		t.Fatalf("empty sections Validate sections = %+v, err=%v", cfg.Sections, err)
	}
}

func TestSectionsInvalidConfigRejected(t *testing.T) {
	cases := []struct {
		name     string
		sections []SectionConfig
		want     string
	}{
		{"empty path", []SectionConfig{{Title: "X"}}, "path is required"},
		{"multi segment", []SectionConfig{{Path: "lokale/knajpy"}}, "single segment"},
		{"home", []SectionConfig{{Path: "home"}}, "home"},
		{"reserved index", []SectionConfig{{Path: "index"}}, "reserved"},
		{"reserved search", []SectionConfig{{Path: "search"}}, "reserved"},
		{"action segment", []SectionConfig{{Path: "edit"}}, "reserved"},
		{"invalid characters", []SectionConfig{{Path: "Bad Path"}}, "invalid"},
		{"duplicate", []SectionConfig{{Path: "lokale"}, {Path: "lokale"}}, "duplicate"},
		{"title control char", []SectionConfig{{Path: "lokale", Title: "bad\x00title"}}, "control"},
		{"title too long", []SectionConfig{{Path: "lokale", Title: strings.Repeat("ą", MaxSectionTitleRunes+1)}}, "too long"},
		{"description control char", []SectionConfig{{Path: "lokale", Description: "bad\nline"}}, "control"},
		{"description too long", []SectionConfig{{Path: "lokale", Description: strings.Repeat("ą", MaxSectionDescriptionRunes+1)}}, "too long"},
	}
	for _, tc := range cases {
		cfg := Default()
		cfg.Sections = tc.sections
		err := cfg.Validate()
		if err == nil {
			t.Errorf("%s: Validate accepted invalid sections", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %q does not contain %q", tc.name, err, tc.want)
		}
	}
}

func TestAssetStorageConfigDefaultsAndS3Validation(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default Validate: %v", err)
	}
	if cfg.AssetStorage.Backend != AssetStorageFilesystem {
		t.Fatalf("default backend = %q", cfg.AssetStorage.Backend)
	}
	if cfg.UploadAsyncThresholdBytes != DefaultUploadAsyncThresholdBytes {
		t.Fatalf("default threshold = %d", cfg.UploadAsyncThresholdBytes)
	}

	dir := t.TempDir()
	write := func(raw string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	valid := []string{
		`{"asset_storage":{"backend":"filesystem","s3":{}}}`,
		`{"asset_storage":{"backend":"filesystem","s3":{"prefix":"assets/","path_style":true}}}`,
		`{"asset_storage":{"backend":"s3","s3":{"bucket":"mobiki-assets","region":"us-east-1"}}}`,
		`{"asset_storage":{"backend":"s3","s3":{"endpoint":"https://abc.r2.cloudflarestorage.com","bucket":"mobiki-assets","region":"auto","prefix":"wiki/assets/","path_style":true}}}`,
		`{"asset_storage":{"backend":"s3","s3":{"endpoint":"http://127.0.0.1:3900/","bucket":"mobiki-assets","region":"garage","prefix":"","path_style":true}}}`,
		`{"upload_async_threshold_bytes":1048576}`,
	}
	for i, raw := range valid {
		write(raw)
		c, err := Load(filepath.Join(dir, "config.json"))
		if err != nil {
			t.Errorf("valid case %d rejected: %v (%s)", i, err, raw)
			continue
		}
		if i == 4 && c.AssetStorage.S3.Endpoint != "http://127.0.0.1:3900" {
			t.Errorf("endpoint not trimmed: %q", c.AssetStorage.S3.Endpoint)
		}
		if i == 3 && c.AssetStorage.S3.Prefix != "wiki/assets/" {
			t.Errorf("prefix = %q", c.AssetStorage.S3.Prefix)
		}
		if i == 2 && !c.AssetStorage.S3.EffectivePathStyle() {
			t.Error("path_style default should be true")
		}
	}

	invalid := []struct {
		raw  string
		want string
	}{
		{`{"asset_storage":{"backend":"gcs"}}`, "backend"},
		{`{"asset_storage":{"backend":"s3","s3":{"bucket":"","region":"us-east-1"}}}`, "bucket"},
		{`{"asset_storage":{"backend":"s3","s3":{"bucket":"bad/bucket","region":"us-east-1"}}}`, "bucket"},
		{`{"asset_storage":{"backend":"s3","s3":{"bucket":"b","region":""}}}`, "region"},
		{`{"asset_storage":{"backend":"s3","s3":{"bucket":"b","region":"bad region"}}}`, "region"},
		{`{"asset_storage":{"backend":"s3","s3":{"endpoint":"ftp://example.com","bucket":"b","region":"r"}}}`, "endpoint"},
		{`{"asset_storage":{"backend":"s3","s3":{"endpoint":"https://user:pass@example.com","bucket":"b","region":"r"}}}`, "endpoint"},
		{`{"asset_storage":{"backend":"s3","s3":{"endpoint":"https://example.com/path","bucket":"b","region":"r"}}}`, "endpoint"},
		{`{"asset_storage":{"backend":"s3","s3":{"bucket":"b","region":"r","prefix":"../x"}}}`, "prefix"},
		{`{"asset_storage":{"backend":"s3","s3":{"bucket":"b","region":"r","prefix":"/abs"}}}`, "prefix"},
		{`{"asset_storage":{"backend":"s3","s3":{"bucket":"b","region":"r","prefix":"bad space/"}}}`, "prefix"},
		{`{"asset_storage":{"backend":"s3","s3":{"bucket":"b","region":"r","prefix":"a//b"}}}`, "prefix"},
		{`{"asset_storage":{"backend":"s3","s3":{"bucket":"b","region":"r","access_key_id":"x"}}}`, "secret"},
		{`{"asset_storage":{"backend":"s3","s3":{"bucket":"b","region":"r","secret_access_key":"x"}}}`, "secret"},
		{`{"asset_storage":{"backend":"s3","s3":{"bucket":"b","region":"r","session_token":"x"}}}`, "secret"},
		{`{"asset_storage":{"backend":"filesystem","secret_key":"x"}}`, "secret"},
		{`{"upload_async_threshold_bytes":-1}`, "upload_async_threshold_bytes"},
	}
	for i, tc := range invalid {
		write(tc.raw)
		_, err := Load(filepath.Join(dir, "config.json"))
		if err == nil {
			t.Errorf("invalid case %d accepted: %s", i, tc.raw)
			continue
		}
		if !strings.Contains(strings.ToLower(err.Error()), tc.want) {
			t.Errorf("invalid case %d error %q does not contain %q", i, err, tc.want)
		}
	}
}

func TestExampleConfigFilesLoad(t *testing.T) {
	for _, name := range []string{"config.example.json", "config.docker.example.json"} {
		path := filepath.Join("..", "..", name)
		cfg, err := Load(path)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if cfg.AssetStorage.Backend != AssetStorageFilesystem {
			t.Errorf("%s backend = %q", name, cfg.AssetStorage.Backend)
		}
		if cfg.UploadAsyncThresholdBytes != DefaultUploadAsyncThresholdBytes {
			t.Errorf("%s threshold = %d", name, cfg.UploadAsyncThresholdBytes)
		}
	}
}

func TestPrettifySegment(t *testing.T) {
	cases := map[string]string{
		"lokale":      "Lokale",
		"o-projekcie": "O projekcie",
		"how_to":      "How to",
		"2026":        "2026",
		"":            "",
	}
	for in, want := range cases {
		if got := PrettifySegment(in); got != want {
			t.Errorf("PrettifySegment(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInitDataDirRejectsSymlinks(t *testing.T) {
	dataDir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dataDir, "drafts")); err != nil {
		t.Fatal(err)
	}
	if err := InitDataDir(dataDir); err == nil {
		t.Fatal("InitDataDir accepted a symlinked drafts directory")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("symlink target was modified: %v", entries)
	}

	// Symlinked .gitignore must neither be followed nor overwritten.
	dataDir2 := t.TempDir()
	outsideFile := filepath.Join(outside, "gitignore-target")
	if err := os.Symlink(outsideFile, filepath.Join(dataDir2, ".gitignore")); err != nil {
		t.Fatal(err)
	}
	if err := InitDataDir(dataDir2); err == nil {
		t.Fatal("InitDataDir accepted a symlinked .gitignore")
	}
	if _, err := os.Lstat(outsideFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("InitDataDir wrote through .gitignore symlink: %v", err)
	}

	// Nested symlink component (assets -> outside) must be rejected too.
	dataDir3 := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dataDir3, "assets")); err != nil {
		t.Fatal(err)
	}
	if err := InitDataDir(dataDir3); err == nil {
		t.Fatal("InitDataDir accepted a symlinked assets directory")
	}
}

func TestInitDataDirPrivatePermissions(t *testing.T) {
	dir := t.TempDir()
	if err := InitDataDir(dir); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"drafts", "authors", "upload-jobs", "upload-jobs/staging"} {
		fi, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Errorf("%s mode = %v, want 0700", rel, fi.Mode().Perm())
		}
	}
	fi, err := os.Lstat(filepath.Join(dir, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o644 {
		t.Errorf(".gitignore mode = %v, want regular 0644", fi.Mode().Perm())
	}
}

func TestLangConfigDefaultsValidationAndExamples(t *testing.T) {
	// Default and omitted/empty language resolve to en.
	if got := Default().EffectiveLang(); got != "en" {
		t.Fatalf("Default().EffectiveLang() = %q, want en", got)
	}
	if got := (Config{}).EffectiveLang(); got != "en" {
		t.Fatalf("zero Config EffectiveLang() = %q, want en", got)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	write := func(raw string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write(`{"site_name":"Wiki"}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load omitted lang: %v", err)
	}
	if cfg.Lang != "en" || cfg.EffectiveLang() != "en" {
		t.Fatalf("omitted lang = %q", cfg.Lang)
	}

	write(`{"site_name":"Wiki","lang":""}`)
	cfg, err = Load(path)
	if err != nil {
		t.Fatalf("Load empty lang: %v", err)
	}
	if cfg.Lang != "en" {
		t.Fatalf("empty lang = %q, want en", cfg.Lang)
	}

	for _, lang := range []string{"en", "pl", "es"} {
		write(`{"site_name":"Wiki","lang":"` + lang + `"}`)
		cfg, err = Load(path)
		if err != nil {
			t.Errorf("Load lang %q: %v", lang, err)
			continue
		}
		if cfg.Lang != lang || cfg.EffectiveLang() != lang {
			t.Errorf("lang %q loaded as %q / effective %q", lang, cfg.Lang, cfg.EffectiveLang())
		}
	}

	// Case and surrounding whitespace are normalized.
	write(`{"site_name":"Wiki","lang":"  PL  "}`)
	cfg, err = Load(path)
	if err != nil || cfg.Lang != "pl" {
		t.Fatalf("Load normalized lang = %q, err=%v", cfg.Lang, err)
	}

	for _, bad := range []string{"de", "fr", "english", "en-US", "pl;xx"} {
		write(`{"site_name":"Wiki","lang":"` + bad + `"}`)
		if _, err := Load(path); err == nil {
			t.Errorf("Load accepted invalid lang %q", bad)
		} else if !strings.Contains(err.Error(), "lang") {
			t.Errorf("invalid lang %q error = %q, want mention of lang", bad, err)
		}
	}

	// Example configs document the default language.
	for _, name := range []string{"config.example.json", "config.docker.example.json"} {
		cfg, err := Load(filepath.Join("..", "..", name))
		if err != nil {
			t.Errorf("load %s: %v", name, err)
			continue
		}
		if cfg.Lang != "en" || cfg.EffectiveLang() != "en" {
			t.Errorf("%s lang = %q, want en", name, cfg.Lang)
		}
	}
}
