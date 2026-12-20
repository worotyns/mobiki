// Package assets implements the local filesystem asset store for Mobiki.
//
// Assets are stored as <data_dir>/assets/<kind>/<asset_id>/{content,asset.json}.
// Uploads are validated by content sniffing and extension, and published
// atomically through a staging directory.
package assets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/model"
)

const (
	// DefaultMaxBytes is the default maximum non-video asset size (10 MiB).
	DefaultMaxBytes int64 = 10 << 20
	// DefaultMaxVideoBytes is the default maximum video upload size (250 MiB).
	DefaultMaxVideoBytes int64 = 250 << 20

	// assetIDBytes is the number of random bytes used for an asset ID.
	// Hex encoding yields 16 characters, satisfying the minimum of 12.
	assetIDBytes = 8

	tmpDirPrefix = ".tmp-"

	// sniffBytes bounds how much of an upload is buffered for MIME/type
	// detection. It matches the Ogg codec scan window; the rest of the stream
	// is copied directly to staging on disk.
	sniffBytes = 64 << 10

	// maxAssetMetaBytes bounds asset.json reads (notably from S3 backends) so
	// a corrupt or tampered object cannot exhaust server memory.
	maxAssetMetaBytes = 1 << 20
)

var (
	ErrInvalidID   = errors.New("invalid asset id")
	ErrNotFound    = errors.New("asset not found")
	ErrUnsupported = errors.New("unsupported asset type")
	ErrTooLarge    = errors.New("asset too large")
	ErrCorrupt     = errors.New("corrupt asset")
)

var assetKinds = []string{"images", "audio", "video", "attachments"}

func isAssetKind(kind string) bool {
	for _, k := range assetKinds {
		if k == kind {
			return true
		}
	}
	return false
}

func validateAssetID(id string) error {
	if err := fsutil.ValidateAssetID(id); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidID, err)
	}
	return nil
}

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

// Store is an asset store backed by the local filesystem (default) or an
// S3-compatible backend. Validation, size limits and metadata rules are
// identical for every backend.
type Store struct {
	root          string
	backend       Backend
	maxBytes      int64
	maxVideoBytes int64
	now           func() time.Time
}

// Option customizes a Store created by NewStore.
type Option func(*Store)

// WithMaxVideoBytes sets the maximum size of video uploads. Values <= 0 keep
// DefaultMaxVideoBytes.
func WithMaxVideoBytes(limit int64) Option {
	return func(s *Store) {
		if limit > 0 {
			s.maxVideoBytes = limit
		}
	}
}

// WithBackend selects a non-filesystem asset backend (for example an
// S3Backend). Passing nil restores the local filesystem backend.
func WithBackend(backend Backend) Option {
	return func(s *Store) {
		s.backend = backend
	}
}

func (s *Store) isFilesystem() bool {
	return s.backend == nil || s.backend.Name() == "filesystem"
}

// BackendKind reports the active backend name: "filesystem" or "s3".
func (s *Store) BackendKind() string {
	if s == nil || s.backend == nil {
		return "filesystem"
	}
	return s.backend.Name()
}

func (s *Store) limitForKind(kind string) int64 {
	if kind == "video" {
		if s.maxVideoBytes > 0 {
			return s.maxVideoBytes
		}
		return DefaultMaxVideoBytes
	}
	if s.maxBytes > 0 {
		return s.maxBytes
	}
	return DefaultMaxBytes
}

// NewStore creates the asset directory layout under dataDir and returns a store.
// maxBytes <= 0 selects DefaultMaxBytes. Video uploads use DefaultMaxVideoBytes
// unless overridden with WithMaxVideoBytes.
func NewStore(dataDir string, maxBytes int64, opts ...Option) (*Store, error) {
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
		root:          root,
		maxBytes:      maxBytes,
		maxVideoBytes: DefaultMaxVideoBytes,
		now:           time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.backend == nil {
		s.backend = newFSBackend(root)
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

type uploadPlan struct {
	name        string
	ext         string
	contentType string
	kind        string
}

func classifyUpload(filename string, prefix []byte) (uploadPlan, error) {
	if len(prefix) == 0 {
		return uploadPlan{}, fmt.Errorf("%w: empty file", ErrUnsupported)
	}
	name := sanitizeFilename(filename)
	ext := strings.ToLower(filepath.Ext(name))
	if ext != "" && isDeniedExtension(ext) {
		return uploadPlan{}, fmt.Errorf("%w: forbidden extension %q", ErrUnsupported, ext)
	}
	contentType := detectContentType(prefix, ext)
	if contentType == "" {
		return uploadPlan{}, fmt.Errorf("%w: unknown content type", ErrUnsupported)
	}
	if isDeniedMIME(contentType) {
		return uploadPlan{}, fmt.Errorf("%w: forbidden content type %q", ErrUnsupported, contentType)
	}
	spec, ok := allowedTypes[contentType]
	if !ok {
		return uploadPlan{}, fmt.Errorf("%w: content type %q", ErrUnsupported, contentType)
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
			return uploadPlan{}, fmt.Errorf("%w: missing extension for %q", ErrUnsupported, contentType)
		}
	} else if _, ok := spec.exts[ext]; !ok {
		return uploadPlan{}, fmt.Errorf("%w: extension %q does not match content type %q", ErrUnsupported, ext, contentType)
	}
	return uploadPlan{name: name, ext: ext, contentType: contentType, kind: spec.kind}, nil
}

// Save validates r and stores it as a new asset. filename is sanitized to a
// basename; extension and sniffed content type must agree. The upload is
// streamed to a staging file in bounded memory; video uploads use the video
// limit, all other kinds use the general asset limit. For the filesystem
// backend the content is published atomically via a staging directory. For S3
// the staged file is streamed to the bucket and removed afterwards.
func (s *Store) Save(r io.Reader, filename, createdBy string) (*AssetMeta, error) {
	if s == nil || s.root == "" {
		return nil, errors.New("assets: nil store")
	}
	if r == nil {
		return nil, errors.New("assets: nil reader")
	}

	name := sanitizeFilename(filename)
	ext := strings.ToLower(filepath.Ext(name))
	if ext != "" && isDeniedExtension(ext) {
		return nil, fmt.Errorf("%w: forbidden extension %q", ErrUnsupported, ext)
	}

	// Buffer only the sniffing window; the rest of the upload is streamed.
	sniff := make([]byte, sniffBytes)
	n, readErr := io.ReadFull(r, sniff)
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("assets: read upload: %w", readErr)
	}
	prefix := sniff[:n]
	if len(prefix) == 0 {
		return nil, fmt.Errorf("%w: empty file", ErrUnsupported)
	}
	plan, err := classifyUpload(filename, prefix)
	if err != nil {
		return nil, err
	}
	kind := plan.kind
	limit := s.limitForKind(kind)
	if int64(len(prefix)) > limit {
		return nil, ErrTooLarge
	}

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

	staging, size, err := stageContent(kindDir, prefix, r, limit)
	if err != nil {
		return nil, err
	}
	defer func() {
		if staging != "" {
			_ = os.RemoveAll(staging)
		}
	}()

	if !s.isFilesystem() {
		return s.putS3FromFile(context.Background(), filepath.Join(staging, "content"), size, plan, createdBy)
	}

	now := time.Now
	if s.now != nil {
		now = s.now
	}

	const maxAttempts = 8
	metaPath := filepath.Join(staging, "asset.json")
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
			Filename:      plan.name,
			ContentType:   plan.contentType,
			Size:          size,
			CreatedAt:     now().UTC(),
			CreatedBy:     createdBy,
		}

		if err := fsutil.WriteJSONAtomic(metaPath, meta, 0o644); err != nil {
			return nil, fmt.Errorf("assets: write asset metadata: %w", err)
		}
		if err := fsutil.SyncDir(staging); err != nil {
			return nil, fmt.Errorf("assets: sync staging dir: %w", err)
		}
		// Refuse to replace an existing asset directory.
		if _, statErr := os.Lstat(finalPath); statErr == nil {
			continue
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			return nil, fmt.Errorf("assets: stat final dir: %w", statErr)
		}
		if err := os.Rename(staging, finalPath); err != nil {
			if errors.Is(err, fs.ErrExist) {
				continue
			}
			return nil, fmt.Errorf("assets: publish asset: %w", err)
		}
		staging = ""
		if err := fsutil.SyncDir(kindDir); err != nil {
			return nil, fmt.Errorf("assets: sync kind dir: %w", err)
		}
		return meta, nil
	}
	return nil, errors.New("assets: could not allocate a unique asset id")
}

// stageContent streams prefix plus the remainder of r into a new hidden staging
// directory under kindDir, enforcing limit bytes in total. On success it returns
// the staging directory and written size; on error the directory is removed.
func stageContent(kindDir string, prefix []byte, r io.Reader, limit int64) (string, int64, error) {
	dir, err := os.MkdirTemp(kindDir, tmpDirPrefix)
	if err != nil {
		return "", 0, fmt.Errorf("assets: create staging dir: %w", err)
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(dir)
		}
	}()
	if err := os.Chmod(dir, 0o755); err != nil {
		return "", 0, fmt.Errorf("assets: chmod staging dir: %w", err)
	}

	contentPath := filepath.Join(dir, "content")
	f, err := os.OpenFile(contentPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", 0, fmt.Errorf("assets: create content file: %w", err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = f.Close()
		}
	}()

	written := int64(len(prefix))
	if _, err = f.Write(prefix); err != nil {
		return "", 0, fmt.Errorf("assets: write content file: %w", err)
	}
	remaining := limit - written
	if remaining < 0 {
		return "", 0, ErrTooLarge
	}
	// Read one byte beyond the remaining allowance so oversized uploads are
	// detected without trusting any declared Content-Length.
	reader := io.LimitReader(r, remaining+1)
	copied, err := io.Copy(f, reader)
	if err != nil {
		return "", 0, fmt.Errorf("assets: read upload: %w", err)
	}
	if copied > remaining {
		return "", 0, ErrTooLarge
	}
	written += copied

	if err = f.Sync(); err != nil {
		return "", 0, fmt.Errorf("assets: sync content file: %w", err)
	}
	if err = f.Close(); err != nil {
		return "", 0, fmt.Errorf("assets: close content file: %w", err)
	}
	closed = true
	success = true
	return dir, written, nil
}

// LoadMeta loads and validates asset.json for assetID.
func (s *Store) LoadMeta(assetID string) (*AssetMeta, error) {
	if s == nil || s.root == "" {
		return nil, errors.New("assets: nil store")
	}
	if err := validateAssetID(assetID); err != nil {
		return nil, err
	}
	if !s.isFilesystem() {
		return s.loadMetaBackend(assetID)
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

func (s *Store) loadMetaBackend(assetID string) (*AssetMeta, error) {
	ctx := context.Background()
	for _, kind := range assetKinds {
		key, err := s.backend.ObjectKey(kind, assetID, "asset.json")
		if err != nil {
			return nil, err
		}
		rc, err := s.backend.Get(ctx, key)
		if err != nil {
			if IsNotFound(err) {
				continue
			}
			return nil, wrapBackendError("get metadata", err)
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, maxAssetMetaBytes+1))
		_ = rc.Close()
		if readErr != nil {
			return nil, fmt.Errorf("%w: read asset.json: %v", ErrCorrupt, readErr)
		}
		if len(data) > maxAssetMetaBytes {
			return nil, fmt.Errorf("%w: asset.json exceeds size limit", ErrCorrupt)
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
// together with an open read-only stream to the raw content. The caller must
// close the returned reader.
func (s *Store) OpenContent(assetID string) (*AssetMeta, io.ReadCloser, error) {
	meta, err := s.LoadMeta(assetID)
	if err != nil {
		return nil, nil, err
	}
	if !s.isFilesystem() {
		return s.openContentBackend(meta)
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

func (s *Store) openContentBackend(meta *AssetMeta) (*AssetMeta, io.ReadCloser, error) {
	ctx := context.Background()
	contentKey, err := s.backend.ObjectKey(meta.Kind, meta.AssetID, "content")
	if err != nil {
		return nil, nil, err
	}
	size, err := s.backend.Stat(ctx, contentKey)
	if err != nil {
		if IsNotFound(err) {
			return nil, nil, fmt.Errorf("%w: missing content", ErrCorrupt)
		}
		return nil, nil, wrapBackendError("stat content", err)
	}
	if size != meta.Size {
		return nil, nil, fmt.Errorf("%w: content size %d does not match metadata %d", ErrCorrupt, size, meta.Size)
	}
	rc, err := s.backend.Get(ctx, contentKey)
	if err != nil {
		if IsNotFound(err) {
			return nil, nil, fmt.Errorf("%w: missing content", ErrCorrupt)
		}
		return nil, nil, wrapBackendError("get content", err)
	}
	return meta, rc, nil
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
