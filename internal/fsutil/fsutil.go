// Package fsutil centralizes path validation and durable atomic filesystem operations.
package fsutil

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const MaxPagePathLen = 200

var (
	ErrInvalidPath = errors.New("invalid path")

	segmentRe   = regexp.MustCompile(`^[a-z0-9]+(?:[-_][a-z0-9]+)*$`)
	pageIDRe    = regexp.MustCompile(`^page-[a-z0-9]{6,32}$`)
	authorIDRe  = regexp.MustCompile(`^author-[a-z0-9]{6,32}$`)
	assetIDRe   = regexp.MustCompile(`^asset-[a-z0-9]{6,32}$`)
	blockIDRe   = regexp.MustCompile(`^block-[a-zA-Z0-9_-]{1,64}$`)
	revisionRe  = regexp.MustCompile(`^[0-9]{6,}$`)
	reservedTop = map[string]struct{}{
		"api": {}, "assets": {}, "static": {}, "og": {}, "recent": {}, "random": {},
		"search": {}, "author": {}, "login": {}, "logout": {}, "register": {},
		"new": {}, "create": {}, "index": {}, "mcp": {}, "healthz": {}, "on-this-day": {},
		"contributions": {},
		"favicon.ico":   {}, "manifest.webmanifest": {}, "sw.js": {},
	}
	reservedActionSegments = map[string]struct{}{
		"edit": {}, "history": {}, "revisions": {}, "restore": {},
		// /{path}/create is an action route; reserve it everywhere so page
		// paths stay unambiguous. "diff" is handled separately because
		// /{path}/diff/{from}/{to} only conflicts when diff is not the final
		// segment (existing pages such as legacy/diff remain valid).
		"create": {},
	}
)

// NormalizePagePath validates and normalizes a wiki page path. The result has no
// leading or trailing slash and uses '/' between validated segments.
func NormalizePagePath(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%w: empty page path", ErrInvalidPath)
	}
	if strings.TrimSpace(raw) != raw {
		return "", fmt.Errorf("%w: page path contains surrounding whitespace", ErrInvalidPath)
	}
	if len(raw) > MaxPagePathLen {
		return "", fmt.Errorf("%w: page path is too long", ErrInvalidPath)
	}
	if strings.HasPrefix(raw, "/") || strings.HasSuffix(raw, "/") {
		return "", fmt.Errorf("%w: page path must not start or end with '/'", ErrInvalidPath)
	}
	if strings.ContainsAny(raw, "\\\x00%") {
		return "", fmt.Errorf("%w: page path contains forbidden characters", ErrInvalidPath)
	}
	segments := strings.Split(raw, "/")
	for i, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: empty or relative segment", ErrInvalidPath)
		}
		if len(seg) > 64 {
			return "", fmt.Errorf("%w: segment is too long", ErrInvalidPath)
		}
		if !segmentRe.MatchString(seg) {
			return "", fmt.Errorf("%w: segment %q is not allowed", ErrInvalidPath, seg)
		}
		if i == 0 {
			if _, ok := reservedTop[seg]; ok {
				return "", fmt.Errorf("%w: %q is a reserved path", ErrInvalidPath, seg)
			}
		}
		if _, ok := reservedActionSegments[seg]; ok {
			return "", fmt.Errorf("%w: %q is a reserved path segment", ErrInvalidPath, seg)
		}
		if seg == "diff" && (i == 0 || i < len(segments)-1) {
			return "", fmt.Errorf("%w: %q is a reserved path segment", ErrInvalidPath, seg)
		}
	}
	return raw, nil
}

func IsValidPagePath(raw string) bool {
	_, err := NormalizePagePath(raw)
	return err == nil
}

// PagePathToFS returns the OS-specific relative path after validation.
func PagePathToFS(path string) (string, error) {
	p, err := NormalizePagePath(path)
	if err != nil {
		return "", err
	}
	return filepath.FromSlash(p), nil
}

func ValidatePageID(id string) error {
	if !pageIDRe.MatchString(id) {
		return fmt.Errorf("%w: invalid page id", ErrInvalidPath)
	}
	return nil
}

func ValidateAuthorID(id string) error {
	if !authorIDRe.MatchString(id) {
		return fmt.Errorf("%w: invalid author id", ErrInvalidPath)
	}
	return nil
}

func ValidateAssetID(id string) error {
	if !assetIDRe.MatchString(id) {
		return fmt.Errorf("%w: invalid asset id", ErrInvalidPath)
	}
	return nil
}

func ValidateBlockID(id string) error {
	if !blockIDRe.MatchString(id) {
		return fmt.Errorf("%w: invalid block id", ErrInvalidPath)
	}
	return nil
}

func ValidateRevision(rev int) error {
	if rev < 1 {
		return fmt.Errorf("%w: invalid revision number", ErrInvalidPath)
	}
	return nil
}

func ValidRevisionDirName(name string) bool {
	return revisionRe.MatchString(name)
}

// RandomHex returns n random bytes hex-encoded.
func RandomHex(n int) (string, error) {
	if n <= 0 {
		return "", errors.New("random byte count must be positive")
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// GenerateID returns prefix + "-" + hex(random bytes).
func GenerateID(prefix string, n int) (string, error) {
	h, err := RandomHex(n)
	if err != nil {
		return "", err
	}
	return prefix + "-" + h, nil
}

// SafeJoin joins root and rel after cleaning, rejects escaping paths and rejects
// existing symlink components underneath root.
func SafeJoin(root, rel string) (string, error) {
	if root == "" {
		return "", fmt.Errorf("%w: empty root", ErrInvalidPath)
	}
	if rel == "" {
		return "", fmt.Errorf("%w: empty relative path", ErrInvalidPath)
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("%w: absolute path", ErrInvalidPath)
	}
	cleanRel := filepath.Clean(rel)
	if cleanRel == "." || cleanRel == ".." || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: path escapes root", ErrInvalidPath)
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	rootClean := filepath.Clean(rootAbs)
	joined := filepath.Join(rootClean, cleanRel)
	relCheck, err := filepath.Rel(rootClean, joined)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) || filepath.IsAbs(relCheck) {
		return "", fmt.Errorf("%w: path escapes root", ErrInvalidPath)
	}
	// Walk existing components under root and reject symlinks.
	parts := strings.Split(cleanRel, string(filepath.Separator))
	cur := rootClean
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				break
			}
			return "", err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: symlink component is not allowed", ErrInvalidPath)
		}
	}
	return joined, nil
}

// SyncDir flushes a directory entry to durable storage.
func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err := d.Sync(); err != nil {
		return err
	}
	return d.Close()
}

// WriteFileAtomic writes data to a temporary file in the destination directory,
// fsyncs it, renames it into place and fsyncs the directory.
func WriteFileAtomic(path string, data []byte, perm fs.FileMode) (err error) {
	if path == "" {
		return fmt.Errorf("%w: empty path", ErrInvalidPath)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	if err := SyncDir(dir); err != nil {
		return err
	}
	return nil
}

// WriteJSONAtomic encodes v as readable JSON and writes it atomically.
func WriteJSONAtomic(path string, v any, perm fs.FileMode) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return WriteFileAtomic(path, buf.Bytes(), perm)
}

func ReadJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("decode %s: %w", filepath.Base(path), err)
	}
	return nil
}
