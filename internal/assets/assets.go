// Package assets implements the local filesystem asset store for Mobiki.
//
// Assets are stored as <data_dir>/assets/<kind>/<asset_id>/{content,asset.json}.
// Uploads are validated by content sniffing and extension, and published
// atomically through a staging directory.
package assets

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/model"
)

const (
	// DefaultMaxBytes is the default maximum asset size (10 MiB).
	DefaultMaxBytes int64 = 10 << 20

	// assetIDBytes is the number of random bytes used for an asset ID.
	// Hex encoding yields 16 characters, satisfying the minimum of 12.
	assetIDBytes = 8

	tmpDirPrefix = ".tmp-"
)

var (
	ErrInvalidID   = errors.New("invalid asset id")
	ErrNotFound    = errors.New("asset not found")
	ErrUnsupported = errors.New("unsupported asset type")
	ErrTooLarge    = errors.New("asset too large")
	ErrCorrupt     = errors.New("corrupt asset")
)

var assetKinds = []string{"images", "audio", "video", "attachments"}

// AssetMeta is the persisted metadata for a single asset.
type AssetMeta struct {
	SchemaVersion int       `json:"schema_version"`
	AssetID       string    `json:"asset_id"`
	Kind          string    `json:"kind"`         // images | audio | video | attachments
	Filename      string    `json:"filename"`     // original name sanitized to basename
	ContentType   string    `json:"content_type"` // exact allowed MIME type
	Size          int64     `json:"size"`
	CreatedAt     time.Time `json:"created_at"`
	CreatedBy     string    `json:"created_by"`
}

// Store is a local filesystem-backed asset store.
type Store struct {
	root     string
	maxBytes int64
	now      func() time.Time
}

// NewStore creates the asset directory layout under dataDir and returns a store.
// maxBytes <= 0 selects DefaultMaxBytes.
func NewStore(dataDir string, maxBytes int64) (*Store, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("assets: empty data directory")
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	root := filepath.Join(dataDir, "assets")
	if err := ensureDirNoSymlink(root); err != nil {
		return nil, fmt.Errorf("assets: create root: %w", err)
	}
	s := &Store{
		root:     root,
		maxBytes: maxBytes,
		now:      time.Now,
	}
	for _, kind := range assetKinds {
		dir := filepath.Join(root, kind)
		if err := ensureDirNoSymlink(dir); err != nil {
			return nil, fmt.Errorf("assets: create %s dir: %w", kind, err)
		}
		if err := cleanTempDirs(dir); err != nil {
			return nil, fmt.Errorf("assets: clean %s temp dirs: %w", kind, err)
		}
	}
	return s, nil
}

func ensureDirNoSymlink(path string) error {
	fi, err := os.Lstat(path)
	if err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s: symlink is not allowed", path)
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s: not a directory", path)
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}
	fi, err = os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("%s: not a regular directory", path)
	}
	return nil
}

func cleanTempDirs(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), tmpDirPrefix) {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// Save validates r and stores it as a new asset. filename is sanitized to a
// basename; extension and sniffed content type must agree. The content is
// published atomically via a staging directory.
func (s *Store) Save(r io.Reader, filename, createdBy string) (*AssetMeta, error) {
	if s == nil || s.root == "" {
		return nil, errors.New("assets: nil store")
	}
	if r == nil {
		return nil, errors.New("assets: nil reader")
	}

	limit := s.maxBytes
	var reader io.Reader = r
	if limit < math.MaxInt64 {
		reader = io.LimitReader(r, limit+1)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("assets: read upload: %w", err)
	}
	if int64(len(data)) > s.maxBytes {
		return nil, ErrTooLarge
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty file", ErrUnsupported)
	}

	name := sanitizeFilename(filename)
	ext := strings.ToLower(filepath.Ext(name))
	if ext != "" && isDeniedExtension(ext) {
		return nil, fmt.Errorf("%w: forbidden extension %q", ErrUnsupported, ext)
	}

	contentType := detectContentType(data, ext)
	if contentType == "" {
		return nil, fmt.Errorf("%w: unknown content type", ErrUnsupported)
	}
	if isDeniedMIME(contentType) {
		return nil, fmt.Errorf("%w: forbidden content type %q", ErrUnsupported, contentType)
	}
	spec, ok := allowedTypes[contentType]
	if !ok {
		return nil, fmt.Errorf("%w: content type %q", ErrUnsupported, contentType)
	}
	if name == "" {
		if spec.kind == "attachments" {
			name = "attachment"
			ext = ""
		} else {
			name = "attachment" + spec.defaultExt
			ext = spec.defaultExt
		}
	}
	if ext == "" {
		if spec.kind != "attachments" {
			return nil, fmt.Errorf("%w: missing extension for %q", ErrUnsupported, contentType)
		}
	} else if _, ok := spec.exts[ext]; !ok {
		return nil, fmt.Errorf("%w: extension %q does not match content type %q", ErrUnsupported, ext, contentType)
	}

	kind := spec.kind
	kindDir, err := fsutil.SafeJoin(s.root, kind)
	if err != nil {
		return nil, fmt.Errorf("%w: unsafe kind path: %v", ErrInvalidID, err)
	}
	// Re-check the kind directory in case it was replaced by a symlink.
	if fi, err := os.Lstat(kindDir); err != nil {
		return nil, fmt.Errorf("assets: stat %s dir: %w", kind, err)
	} else if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return nil, fmt.Errorf("%w: kind directory is not safe", ErrInvalidID)
	}

	now := time.Now
	if s.now != nil {
		now = s.now
	}

	const maxAttempts = 8
	for attempt := 0; attempt < maxAttempts; attempt++ {
		id, err := fsutil.GenerateID("asset", assetIDBytes)
		if err != nil {
			return nil, fmt.Errorf("assets: generate id: %w", err)
		}
		finalPath, err := fsutil.SafeJoin(s.root, filepath.Join(kind, id))
		if err != nil {
			return nil, fmt.Errorf("%w: unsafe asset path: %v", ErrInvalidID, err)
		}
		if _, err := os.Lstat(finalPath); err == nil {
			continue // Collision; try another random ID.
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("assets: stat asset dir: %w", err)
		}

		meta := &AssetMeta{
			SchemaVersion: model.SchemaVersion,
			AssetID:       id,
			Kind:          kind,
			Filename:      name,
			ContentType:   contentType,
			Size:          int64(len(data)),
			CreatedAt:     now().UTC(),
			CreatedBy:     createdBy,
		}

		if err := publishAsset(kindDir, finalPath, data, meta); err != nil {
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return nil, err
		}
		return meta, nil
	}
	return nil, errors.New("assets: could not allocate a unique asset id")
}

func publishAsset(kindDir, finalPath string, data []byte, meta *AssetMeta) (err error) {
	staging, err := os.MkdirTemp(kindDir, tmpDirPrefix)
	if err != nil {
		return fmt.Errorf("assets: create staging dir: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(staging)
		}
	}()
	if err := os.Chmod(staging, 0o755); err != nil {
		return fmt.Errorf("assets: chmod staging dir: %w", err)
	}

	contentPath := filepath.Join(staging, "content")
	f, err := os.OpenFile(contentPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("assets: create content file: %w", err)
	}
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("assets: write content file: %w", err)
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("assets: sync content file: %w", err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("assets: close content file: %w", err)
	}

	metaPath := filepath.Join(staging, "asset.json")
	if err = fsutil.WriteJSONAtomic(metaPath, meta, 0o644); err != nil {
		return fmt.Errorf("assets: write asset metadata: %w", err)
	}
	if err = fsutil.SyncDir(staging); err != nil {
		return fmt.Errorf("assets: sync staging dir: %w", err)
	}

	// Refuse to replace an existing asset directory.
	if _, statErr := os.Lstat(finalPath); statErr == nil {
		return fs.ErrExist
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		return fmt.Errorf("assets: stat final dir: %w", statErr)
	}
	if err = os.Rename(staging, finalPath); err != nil {
		return fmt.Errorf("assets: publish asset: %w", err)
	}
	if err = fsutil.SyncDir(kindDir); err != nil {
		return fmt.Errorf("assets: sync kind dir: %w", err)
	}
	return nil
}

// LoadMeta loads and validates asset.json for assetID.
func (s *Store) LoadMeta(assetID string) (*AssetMeta, error) {
	if s == nil || s.root == "" {
		return nil, errors.New("assets: nil store")
	}
	if err := fsutil.ValidateAssetID(assetID); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidID, err)
	}
	for _, kind := range assetKinds {
		dirPath, err := fsutil.SafeJoin(s.root, filepath.Join(kind, assetID))
		if err != nil {
			return nil, fmt.Errorf("%w: unsafe asset path: %v", ErrInvalidID, err)
		}
		fi, err := os.Lstat(dirPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, fmt.Errorf("assets: stat asset dir: %w", err)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("%w: symlink asset directory is not allowed", ErrInvalidID)
		}
		if !fi.IsDir() {
			return nil, fmt.Errorf("%w: asset path is not a directory", ErrCorrupt)
		}

		metaPath, err := fsutil.SafeJoin(s.root, filepath.Join(kind, assetID, "asset.json"))
		if err != nil {
			return nil, fmt.Errorf("%w: unsafe metadata path: %v", ErrInvalidID, err)
		}
		data, err := os.ReadFile(metaPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("%w: missing asset.json", ErrCorrupt)
			}
			return nil, fmt.Errorf("%w: read asset.json: %v", ErrCorrupt, err)
		}
		var meta AssetMeta
		if err := json.Unmarshal(data, &meta); err != nil {
			return nil, fmt.Errorf("%w: decode asset.json: %v", ErrCorrupt, err)
		}
		if err := validateMeta(&meta, kind, assetID); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		return &meta, nil
	}
	return nil, fmt.Errorf("%w: %s", ErrNotFound, assetID)
}

// OpenContent validates metadata and content integrity and returns the metadata
// together with an open read-only handle to the raw content. The caller must
// close the returned file.
func (s *Store) OpenContent(assetID string) (*AssetMeta, *os.File, error) {
	meta, err := s.LoadMeta(assetID)
	if err != nil {
		return nil, nil, err
	}
	contentPath, err := fsutil.SafeJoin(s.root, filepath.Join(meta.Kind, assetID, "content"))
	if err != nil {
		return nil, nil, fmt.Errorf("%w: unsafe content path: %v", ErrInvalidID, err)
	}
	fi, err := os.Lstat(contentPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fmt.Errorf("%w: missing content", ErrCorrupt)
		}
		return nil, nil, fmt.Errorf("%w: stat content: %v", ErrCorrupt, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, nil, fmt.Errorf("%w: symlink content is not allowed", ErrInvalidID)
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("%w: content is not a regular file", ErrCorrupt)
	}
	if fi.Size() != meta.Size {
		return nil, nil, fmt.Errorf("%w: content size %d does not match metadata %d", ErrCorrupt, fi.Size(), meta.Size)
	}

	f, err := os.Open(contentPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, fmt.Errorf("%w: missing content", ErrCorrupt)
		}
		return nil, nil, fmt.Errorf("%w: open content: %v", ErrCorrupt, err)
	}
	fi, err = f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%w: stat content: %v", ErrCorrupt, err)
	}
	if !fi.Mode().IsRegular() || fi.Size() != meta.Size {
		_ = f.Close()
		return nil, nil, fmt.Errorf("%w: content changed while opening", ErrCorrupt)
	}
	return meta, f, nil
}

func validateMeta(meta *AssetMeta, kind, assetID string) error {
	if meta.SchemaVersion != model.SchemaVersion {
		return fmt.Errorf("unsupported schema version %d", meta.SchemaVersion)
	}
	if meta.AssetID != assetID {
		return fmt.Errorf("asset id mismatch")
	}
	if meta.Kind != kind {
		return fmt.Errorf("kind mismatch")
	}
	if meta.Filename == "" || meta.Filename != sanitizeFilename(meta.Filename) {
		return fmt.Errorf("invalid filename")
	}
	spec, ok := allowedTypes[meta.ContentType]
	if !ok {
		return fmt.Errorf("unsupported content type %q", meta.ContentType)
	}
	if spec.kind != kind {
		return fmt.Errorf("content type %q does not belong to kind %q", meta.ContentType, kind)
	}
	ext := strings.ToLower(filepath.Ext(meta.Filename))
	if ext == "" {
		if kind != "attachments" {
			return fmt.Errorf("missing extension for content type %q", meta.ContentType)
		}
	} else if _, ok := spec.exts[ext]; !ok {
		return fmt.Errorf("filename extension %q does not match content type %q", ext, meta.ContentType)
	}
	if meta.Size <= 0 {
		return fmt.Errorf("invalid size %d", meta.Size)
	}
	return nil
}
