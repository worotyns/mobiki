// Package config loads and validates Mobiki configuration.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/worotyns/mobiki/internal/fsutil"
)

const (
	DefaultSiteName      = "Mobiki"
	DefaultLang          = "en"
	LangEN               = "en"
	LangPL               = "pl"
	LangES               = "es"
	DefaultOGImage       = "" // dynamic per-page SVG generator (/og/{page-path}.svg)
	OGImageAuto          = "auto"
	MaxOGImageURLLength  = 512
	DefaultBaseURL       = "http://localhost:8080"
	DefaultListenAddr    = ":8080"
	DefaultDataDir       = "./data"
	DefaultSessionTTL    = 168 * time.Hour
	DefaultPageLockTTL   = 15 * time.Minute
	DefaultMaxAssetBytes = 10 << 20  // 10 MiB
	DefaultMaxVideoBytes = 250 << 20 // 250 MiB
	MaxAssetBytesLimit   = 1 << 30   // 1 GiB (sanity cap for non-video assets)
	MaxVideoBytesLimit   = 4 << 30   // 4 GiB (sanity cap for uploaded video)
	DefaultAutosave      = 1500 * time.Millisecond
	DefaultHeartbeat     = 60 * time.Second

	DefaultUploadAsyncThresholdBytes int64 = 8 << 20 // 8 MiB

	AssetStorageFilesystem = "filesystem"
	AssetStorageS3         = "s3"
	DefaultSEOMode         = "auto"
	SEOModeAuto            = "auto"
	SEOModeManual          = "manual"
	MaxSEOTitleRunes       = 120
	MaxSEODescriptionRunes = 160
	MaxSEOKeywords         = 15
	MaxSEOKeywordRunes     = 60

	MaxSectionTitleRunes       = 120
	MaxSectionDescriptionRunes = 200
)

// SectionConfig is an optional top-level section entry in the "sections"
// configuration list. Path must be a single valid page path segment other than
// "home". Title and Description are optional display hints; an empty title
// falls back to a prettified segment name.
type SectionConfig struct {
	Path        string `json:"path"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

// SEOConfig is the optional "seo" section of config.json.
type SEOConfig struct {
	Mode        string   `json:"mode,omitempty"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"`
	Keywords    []string `json:"keywords,omitempty"`
}

// AssetStorageConfig selects where asset content and metadata are stored.
// The default "filesystem" backend keeps the historical data/assets layout.
// The "s3" backend stores objects in an S3-compatible bucket. Credentials are
// deliberately not part of config.json: they come from the environment
// (MOBIKI_S3_* or AWS_*) or the standard AWS credential chain.
type AssetStorageConfig struct {
	Backend string          `json:"backend,omitempty"`
	S3      S3StorageConfig `json:"s3,omitempty"`
}

// S3StorageConfig is the optional "asset_storage.s3" section.
type S3StorageConfig struct {
	Endpoint  string `json:"endpoint,omitempty"`
	Bucket    string `json:"bucket,omitempty"`
	Region    string `json:"region,omitempty"`
	Prefix    string `json:"prefix,omitempty"`
	PathStyle *bool  `json:"path_style,omitempty"`
}

// EffectivePathStyle returns the configured path-style setting (default true
// for broad S3-compatible compatibility, including Garage/R2/B2 endpoints).
func (s S3StorageConfig) EffectivePathStyle() bool {
	if s.PathStyle == nil {
		return true
	}
	return *s.PathStyle
}

func looksLikeSecretField(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, token := range []string{"secret", "access_key", "accesskey", "session_token", "credential", "password"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

// UnmarshalJSON rejects unknown keys and any credential-like fields so secrets
// can never be placed in config.json by accident.
func (c *AssetStorageConfig) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("invalid asset_storage: %w", err)
	}
	for key := range raw {
		if looksLikeSecretField(key) {
			return fmt.Errorf("invalid asset_storage.%s: secrets are not allowed in config; use MOBIKI_S3_* or standard AWS environment variables", key)
		}
	}
	type plain AssetStorageConfig
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var decoded plain
	if err := dec.Decode(&decoded); err != nil {
		return fmt.Errorf("invalid asset_storage: %w", err)
	}
	*c = AssetStorageConfig(decoded)
	return nil
}

// UnmarshalJSON rejects unknown keys and credential-like fields in the S3
// configuration section.
func (s *S3StorageConfig) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("invalid asset_storage.s3: %w", err)
	}
	for key := range raw {
		if looksLikeSecretField(key) {
			return fmt.Errorf("invalid asset_storage.s3.%s: secrets are not allowed in config; use MOBIKI_S3_* or standard AWS environment variables", key)
		}
	}
	type plain S3StorageConfig
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var decoded plain
	if err := dec.Decode(&decoded); err != nil {
		return fmt.Errorf("invalid asset_storage.s3: %w", err)
	}
	*s = S3StorageConfig(decoded)
	return nil
}

// Config is the runtime configuration. Durations are strings accepting Go duration syntax.
type Config struct {
	SiteName      string             `json:"site_name"`
	Lang          string             `json:"lang,omitempty"`
	Favicon       string             `json:"favicon,omitempty"`
	OGImage       string             `json:"og_image,omitempty"`
	SEO           SEOConfig          `json:"seo,omitempty"`
	Sections      []SectionConfig    `json:"sections,omitempty"`
	BaseURL       string             `json:"base_url"`
	DataDir       string             `json:"data_dir"`
	ListenAddr    string             `json:"listen_addr,omitempty"`
	SessionTTL    string             `json:"session_ttl,omitempty"`
	PageLockTTL   string             `json:"page_lock_ttl,omitempty"`
	MaxAssetBytes int64              `json:"max_asset_bytes,omitempty"`
	MaxVideoBytes int64              `json:"max_video_bytes,omitempty"`
	AssetStorage  AssetStorageConfig `json:"asset_storage,omitempty"`
	// UploadAsyncThresholdBytes is the maximum upload size (in bytes) that a
	// filesystem-backed server saves synchronously. Larger uploads, and every
	// upload with the S3 backend, run through a durable job and worker.
	UploadAsyncThresholdBytes int64 `json:"upload_async_threshold_bytes,omitempty"`
	CookieSecure              *bool `json:"cookie_secure,omitempty"`

	SessionTTLDuration  time.Duration `json:"-"`
	PageLockTTLDuration time.Duration `json:"-"`
}

// Default returns configuration with all defaults filled in.
func Default() Config {
	return Config{
		SiteName:                  DefaultSiteName,
		Lang:                      DefaultLang,
		OGImage:                   DefaultOGImage,
		BaseURL:                   DefaultBaseURL,
		DataDir:                   DefaultDataDir,
		ListenAddr:                DefaultListenAddr,
		SessionTTL:                DefaultSessionTTL.String(),
		PageLockTTL:               DefaultPageLockTTL.String(),
		MaxAssetBytes:             DefaultMaxAssetBytes,
		MaxVideoBytes:             DefaultMaxVideoBytes,
		UploadAsyncThresholdBytes: DefaultUploadAsyncThresholdBytes,
		AssetStorage:              AssetStorageConfig{Backend: AssetStorageFilesystem},
		SessionTTLDuration:        DefaultSessionTTL,
		PageLockTTLDuration:       DefaultPageLockTTL,
		SEO:                       SEOConfig{Mode: DefaultSEOMode},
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
	c.Lang = strings.ToLower(strings.TrimSpace(c.Lang))
	if c.Lang == "" {
		c.Lang = DefaultLang
	}
	switch c.Lang {
	case LangEN, LangPL, LangES:
	default:
		return fmt.Errorf("invalid lang %q: expected %q, %q or %q", c.Lang, LangEN, LangPL, LangES)
	}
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
	if c.MaxAssetBytes > MaxAssetBytesLimit {
		return fmt.Errorf("invalid max_asset_bytes: must not exceed %d bytes", MaxAssetBytesLimit)
	}
	if c.MaxVideoBytes == 0 {
		c.MaxVideoBytes = DefaultMaxVideoBytes
	}
	if c.MaxVideoBytes < 0 {
		return fmt.Errorf("invalid max_video_bytes: must be positive")
	}
	if c.MaxVideoBytes > MaxVideoBytesLimit {
		return fmt.Errorf("invalid max_video_bytes: must not exceed %d bytes", MaxVideoBytesLimit)
	}
	if c.UploadAsyncThresholdBytes == 0 {
		c.UploadAsyncThresholdBytes = DefaultUploadAsyncThresholdBytes
	}
	if c.UploadAsyncThresholdBytes < 0 {
		return fmt.Errorf("invalid upload_async_threshold_bytes: must be positive")
	}
	if err := normalizeAssetStorage(&c.AssetStorage); err != nil {
		return err
	}
	if err := ValidateFavicon(c.Favicon); err != nil {
		return err
	}
	ogImage, err := normalizeOGImage(c.OGImage)
	if err != nil {
		return err
	}
	c.OGImage = ogImage
	if err := validateSEO(&c.SEO); err != nil {
		return err
	}
	sections, err := normalizeSections(c.Sections)
	if err != nil {
		return err
	}
	c.Sections = sections
	if c.CookieSecure != nil && *c.CookieSecure && u.Scheme != "https" {
		// Allowed for local proxies, but warn only via documentation; no error.
		_ = u
	}
	return nil
}

var (
	assetStorageBucketRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,254}$`)
	assetStorageRegionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	assetStoragePrefixRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

func normalizeAssetStorage(c *AssetStorageConfig) error {
	backend := strings.ToLower(strings.TrimSpace(c.Backend))
	if backend == "" {
		backend = AssetStorageFilesystem
	}
	switch backend {
	case AssetStorageFilesystem, AssetStorageS3:
		c.Backend = backend
	default:
		return fmt.Errorf("invalid asset_storage.backend %q: expected %q or %q", c.Backend, AssetStorageFilesystem, AssetStorageS3)
	}

	s3 := &c.S3
	s3.Endpoint = strings.TrimSpace(s3.Endpoint)
	s3.Bucket = strings.TrimSpace(s3.Bucket)
	s3.Region = strings.TrimSpace(s3.Region)
	prefix := strings.TrimSpace(s3.Prefix)
	normPrefix, err := normalizeS3Prefix(prefix)
	if err != nil {
		return err
	}
	s3.Prefix = normPrefix
	if backend != AssetStorageS3 {
		// S3 fields are optional with the filesystem backend; validate an
		// endpoint if one is supplied so typos are caught early.
		if s3.Endpoint != "" {
			if err := validateS3Endpoint(s3.Endpoint); err != nil {
				return err
			}
			s3.Endpoint = strings.TrimRight(s3.Endpoint, "/")
		}
		return nil
	}
	if s3.Bucket == "" {
		return errors.New("invalid asset_storage.s3.bucket: required for s3 backend")
	}
	if !assetStorageBucketRe.MatchString(s3.Bucket) || strings.Contains(s3.Bucket, "..") {
		return fmt.Errorf("invalid asset_storage.s3.bucket %q: expected letters, digits, '.', '_' or '-'", s3.Bucket)
	}
	if s3.Region == "" {
		return errors.New("invalid asset_storage.s3.region: required for s3 backend")
	}
	if !assetStorageRegionRe.MatchString(s3.Region) {
		return fmt.Errorf("invalid asset_storage.s3.region %q: expected letters, digits, '_' or '-'", s3.Region)
	}
	if s3.Endpoint != "" {
		if err := validateS3Endpoint(s3.Endpoint); err != nil {
			return err
		}
		s3.Endpoint = strings.TrimRight(s3.Endpoint, "/")
	}
	return nil
}

func validateS3Endpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("invalid asset_storage.s3.endpoint %q: expected http(s)://host[:port] or empty for AWS S3", endpoint)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return fmt.Errorf("invalid asset_storage.s3.endpoint %q: userinfo, path, query and fragment are not allowed", endpoint)
	}
	if strings.ContainsAny(endpoint, " \t\r\n") {
		return fmt.Errorf("invalid asset_storage.s3.endpoint %q: whitespace is not allowed", endpoint)
	}
	return nil
}

func normalizeS3Prefix(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, `\?#% `) || hasControlChars(raw) {
		return "", fmt.Errorf("invalid asset_storage.s3.prefix %q: use a relative slash-separated prefix without whitespace, '..' or control characters", raw)
	}
	raw = strings.TrimRight(raw, "/")
	if raw == "" {
		return "", fmt.Errorf("invalid asset_storage.s3.prefix %q: prefix must contain at least one segment", raw)
	}
	segments := strings.Split(raw, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." || !assetStoragePrefixRe.MatchString(seg) {
			return "", fmt.Errorf("invalid asset_storage.s3.prefix %q: invalid path segment %q", raw, seg)
		}
	}
	return raw + "/", nil
}

// PrettifySegment turns a path segment such as "o-projekcie" or "how_to" into
// a human-readable label ("O projekcie", "How to"). It is used as the fallback
// title for configured and derived sections.
func PrettifySegment(seg string) string {
	seg = strings.TrimSpace(seg)
	if seg == "" {
		return ""
	}
	parts := strings.FieldsFunc(seg, func(r rune) bool {
		return r == '-' || r == '_' || unicode.IsSpace(r)
	})
	text := strings.Join(parts, " ")
	if text == "" {
		text = seg
	}
	r, size := utf8.DecodeRuneInString(text)
	if r == utf8.RuneError && size == 0 {
		return text
	}
	return string(unicode.ToUpper(r)) + text[size:]
}

func normalizeSections(in []SectionConfig) ([]SectionConfig, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]SectionConfig, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for i, raw := range in {
		if raw.Path == "" {
			return nil, fmt.Errorf("invalid sections[%d].path: path is required", i)
		}
		norm, err := fsutil.NormalizePagePath(raw.Path)
		if err != nil {
			return nil, fmt.Errorf("invalid sections[%d].path %q: %w", i, raw.Path, err)
		}
		if strings.Contains(norm, "/") {
			return nil, fmt.Errorf("invalid sections[%d].path %q: section path must be a single segment", i, raw.Path)
		}
		if norm == "home" {
			return nil, fmt.Errorf("invalid sections[%d].path %q: %q is not a section", i, raw.Path, "home")
		}
		if _, dup := seen[norm]; dup {
			return nil, fmt.Errorf("invalid sections[%d].path %q: duplicate section path", i, raw.Path)
		}
		if hasControlChars(raw.Title) {
			return nil, fmt.Errorf("invalid sections[%d].title: control characters are not allowed", i)
		}
		title := strings.Join(strings.Fields(raw.Title), " ")
		if utf8.RuneCountInString(title) > MaxSectionTitleRunes {
			return nil, fmt.Errorf("invalid sections[%d].title: too long (max %d characters)", i, MaxSectionTitleRunes)
		}
		if title == "" {
			title = PrettifySegment(norm)
		}
		if hasControlChars(raw.Description) {
			return nil, fmt.Errorf("invalid sections[%d].description: control characters are not allowed", i)
		}
		description := strings.Join(strings.Fields(raw.Description), " ")
		if utf8.RuneCountInString(description) > MaxSectionDescriptionRunes {
			return nil, fmt.Errorf("invalid sections[%d].description: too long (max %d characters)", i, MaxSectionDescriptionRunes)
		}
		seen[norm] = struct{}{}
		out = append(out, SectionConfig{Path: norm, Title: title, Description: description})
	}
	return out, nil
}

func validateSEO(seo *SEOConfig) error {
	mode := strings.ToLower(strings.TrimSpace(seo.Mode))
	if mode == "" {
		mode = DefaultSEOMode
	}
	if mode != SEOModeAuto && mode != SEOModeManual {
		return fmt.Errorf("invalid seo.mode %q: expected %q or %q", seo.Mode, SEOModeAuto, SEOModeManual)
	}
	seo.Mode = mode
	if err := validateSEOText("seo.title", &seo.Title, MaxSEOTitleRunes); err != nil {
		return err
	}
	if err := validateSEOText("seo.description", &seo.Description, MaxSEODescriptionRunes); err != nil {
		return err
	}
	if len(seo.Keywords) > MaxSEOKeywords {
		return fmt.Errorf("invalid seo.keywords: at most %d keywords allowed", MaxSEOKeywords)
	}
	out := make([]string, 0, len(seo.Keywords))
	seen := make(map[string]struct{}, len(seo.Keywords))
	for i, raw := range seo.Keywords {
		if hasControlChars(raw) {
			return fmt.Errorf("invalid seo.keywords[%d]: control characters are not allowed", i)
		}
		kw := strings.ToLower(strings.Join(strings.Fields(raw), " "))
		if kw == "" {
			continue
		}
		if utf8.RuneCountInString(kw) > MaxSEOKeywordRunes {
			return fmt.Errorf("invalid seo.keywords[%d]: keyword is too long (max %d characters)", i, MaxSEOKeywordRunes)
		}
		if _, dup := seen[kw]; dup {
			continue
		}
		seen[kw] = struct{}{}
		out = append(out, kw)
	}
	if len(out) == 0 {
		out = nil
	}
	seo.Keywords = out
	return nil
}

func validateSEOText(field string, value *string, maxRunes int) error {
	if hasControlChars(*value) {
		return fmt.Errorf("invalid %s: control characters are not allowed", field)
	}
	clean := strings.Join(strings.Fields(*value), " ")
	if utf8.RuneCountInString(clean) > maxRunes {
		return fmt.Errorf("invalid %s: too long (max %d characters)", field, maxRunes)
	}
	*value = clean
	return nil
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// faviconStaticExtensions lists the raster/icon formats accepted for a
// self-hosted favicon served from the embedded /static/ filesystem.
var faviconStaticExtensions = map[string]struct{}{
	".png":  {},
	".jpg":  {},
	".jpeg": {},
	".gif":  {},
	".webp": {},
	".ico":  {},
	".svg":  {},
}

// ValidateFavicon checks that raw is empty (use the default icon) or a local,
// self-hosted favicon URL: either /assets/asset-<id> or /static/<safe image
// path>. External URLs, data:/javascript: URLs, traversal, control characters
// and query/fragment components are rejected. The static file's existence in
// the embedded FS and the asset's existence/type are checked by the web layer,
// which falls back to the default favicon when the target is unavailable.
func ValidateFavicon(raw string) error {
	if raw == "" {
		return nil
	}
	if len(raw) > 512 {
		return fmt.Errorf("invalid favicon: path is too long")
	}
	if !strings.HasPrefix(raw, "/") {
		return fmt.Errorf("invalid favicon %q: must be a local path starting with /", raw)
	}
	if strings.HasPrefix(raw, "//") {
		return fmt.Errorf("invalid favicon %q: protocol-relative URLs are not allowed", raw)
	}
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("invalid favicon %q: control characters and whitespace are not allowed", raw)
		}
	}
	if strings.ContainsAny(raw, `\?#%`) {
		return fmt.Errorf("invalid favicon %q: backslashes, queries, fragments and percent-encoding are not allowed", raw)
	}
	switch {
	case strings.HasPrefix(raw, "/assets/"):
		id := strings.TrimPrefix(raw, "/assets/")
		if id == "" || strings.Contains(id, "/") {
			return fmt.Errorf("invalid favicon %q: expected /assets/asset-<id>", raw)
		}
		if err := fsutil.ValidateAssetID(id); err != nil {
			return fmt.Errorf("invalid favicon %q: expected /assets/asset-<id>", raw)
		}
		return nil
	case strings.HasPrefix(raw, "/static/"):
		rel := strings.TrimPrefix(raw, "/static/")
		if rel == "" {
			return fmt.Errorf("invalid favicon %q: expected /static/<path>", raw)
		}
		for _, seg := range strings.Split(rel, "/") {
			if seg == "" || seg == "." || seg == ".." {
				return fmt.Errorf("invalid favicon %q: empty, '.' and '..' path segments are not allowed", raw)
			}
			for _, r := range seg {
				if !isFaviconPathRune(r) {
					return fmt.Errorf("invalid favicon %q: unsupported character in path", raw)
				}
			}
		}
		if _, ok := faviconStaticExtensions[strings.ToLower(path.Ext(rel))]; !ok {
			return fmt.Errorf("invalid favicon %q: /static/ favicon must be an image (.png, .jpg, .jpeg, .gif, .webp, .ico or .svg)", raw)
		}
		return nil
	default:
		return fmt.Errorf("invalid favicon %q: must be /assets/asset-<id> or /static/<image>", raw)
	}
}

// ValidateOGImage checks the optional "og_image" config field. Empty and
// "auto" select the dynamic per-page SVG generator. Local self-hosted image
// paths (/assets/asset-<id> or /static/<image>) and absolute http(s) URLs are
// accepted as a fixed override. javascript:/data:/protocol-relative URLs,
// traversal, control characters and unsupported local file types are rejected.
// External URLs are only ever rendered as escaped metadata; the server never
// fetches them.
func ValidateOGImage(raw string) error {
	_, err := normalizeOGImage(raw)
	return err
}

func normalizeOGImage(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, OGImageAuto) {
		return "", nil
	}
	if len(raw) > MaxOGImageURLLength {
		return "", fmt.Errorf("invalid og_image: URL is too long (max %d characters)", MaxOGImageURLLength)
	}
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", fmt.Errorf("invalid og_image %q: control characters and whitespace are not allowed", raw)
		}
	}
	if strings.HasPrefix(raw, "/") {
		if strings.HasPrefix(raw, "//") {
			return "", fmt.Errorf("invalid og_image %q: protocol-relative URLs are not allowed", raw)
		}
		if strings.ContainsAny(raw, `\?#%`) {
			return "", fmt.Errorf("invalid og_image %q: backslashes, queries, fragments and percent-encoding are not allowed", raw)
		}
		switch {
		case strings.HasPrefix(raw, "/assets/"):
			id := strings.TrimPrefix(raw, "/assets/")
			if id == "" || strings.Contains(id, "/") || fsutil.ValidateAssetID(id) != nil {
				return "", fmt.Errorf("invalid og_image %q: expected /assets/asset-<id>", raw)
			}
			return raw, nil
		case strings.HasPrefix(raw, "/static/"):
			rel := strings.TrimPrefix(raw, "/static/")
			if rel == "" {
				return "", fmt.Errorf("invalid og_image %q: expected /static/<path>", raw)
			}
			for _, seg := range strings.Split(rel, "/") {
				if seg == "" || seg == "." || seg == ".." {
					return "", fmt.Errorf("invalid og_image %q: empty, '.' and '..' path segments are not allowed", raw)
				}
				for _, r := range seg {
					if !isFaviconPathRune(r) {
						return "", fmt.Errorf("invalid og_image %q: unsupported character in path", raw)
					}
				}
			}
			if _, ok := faviconStaticExtensions[strings.ToLower(path.Ext(rel))]; !ok {
				return "", fmt.Errorf("invalid og_image %q: /static/ image must be .png, .jpg, .jpeg, .gif, .webp, .ico or .svg", raw)
			}
			return raw, nil
		default:
			return "", fmt.Errorf("invalid og_image %q: must be \"auto\", /assets/asset-<id>, /static/<image> or an absolute http(s) URL", raw)
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (strings.ToLower(u.Scheme) != "http" && strings.ToLower(u.Scheme) != "https") {
		return "", fmt.Errorf("invalid og_image %q: expected an absolute http(s) URL, a local /assets/... or /static/... path, or \"auto\"", raw)
	}
	if u.User != nil || u.Fragment != "" {
		return "", fmt.Errorf("invalid og_image %q: userinfo and fragments are not allowed", raw)
	}
	return raw, nil
}

func isFaviconPathRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	case r == '-', r == '_', r == '.', r == '~':
		return true
	default:
		return false
	}
}

// EffectiveLang returns the configured UI language, defaulting to "en" for
// empty or omitted values.
func (c Config) EffectiveLang() string {
	lang := strings.ToLower(strings.TrimSpace(c.Lang))
	if lang == "" {
		return DefaultLang
	}
	return lang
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
// removing any existing data. Subdirectories and .gitignore are checked for
// symlinks so writes stay inside the configured data directory. Drafts,
// authors and upload-job directories are private (0700).
func InitDataDir(dataDir string) error {
	if dataDir == "" {
		return errors.New("data_dir is empty")
	}
	specs := []struct {
		rel     string
		perm    os.FileMode
		private bool
	}{
		{"pages", 0o755, false},
		{"drafts", 0o700, true},
		{"authors", 0o700, true},
		{"assets/images", 0o755, false},
		{"assets/audio", 0o755, false},
		{"assets/video", 0o755, false},
		{"assets/attachments", 0o755, false},
		{"upload-jobs", 0o700, true},
		{"upload-jobs/staging", 0o700, true},
		{"indexes", 0o755, false},
	}
	for _, spec := range specs {
		rel := filepath.FromSlash(spec.rel)
		joined, err := fsutil.SafeJoin(dataDir, rel)
		if err != nil {
			return fmt.Errorf("create %s: %w", spec.rel, err)
		}
		if err := os.MkdirAll(joined, spec.perm); err != nil {
			return fmt.Errorf("create %s: %w", spec.rel, err)
		}
		fi, err := os.Lstat(joined)
		if err != nil {
			return fmt.Errorf("stat %s: %w", spec.rel, err)
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return fmt.Errorf("create %s: not a safe directory", spec.rel)
		}
		if spec.private {
			if err := os.Chmod(joined, 0o700); err != nil {
				return fmt.Errorf("chmod %s: %w", spec.rel, err)
			}
		}
	}
	gitignorePath, err := fsutil.SafeJoin(dataDir, ".gitignore")
	if err != nil {
		return fmt.Errorf("prepare .gitignore: %w", err)
	}
	fi, err := os.Lstat(gitignorePath)
	switch {
	case errors.Is(err, os.ErrNotExist):
		content := "# Runtime\n*.log\n*.pid\n\n# Secrets and sessions\n.env\n.env.*\nsecrets/\nsessions/\n\n# Temporary data\ntmp/\ntemp/\nupload-jobs/\n*.tmp\nlogs/\n\n# Cache and rebuildable data\ncache/\nindexes/\n\n# Drafts are excluded from Git backups by default; scripts/git-backup.sh\n# can include them with GIT_BACKUP_INCLUDE_DRAFTS=1.\ndrafts/\n"
		if err := fsutil.WriteFileAtomic(gitignorePath, []byte(content), 0o644); err != nil {
			return fmt.Errorf("write .gitignore: %w", err)
		}
	case err != nil:
		return fmt.Errorf("stat .gitignore: %w", err)
	case fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular():
		return errors.New("prepare .gitignore: not a regular file")
	}
	return nil
}
