package assets

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/worotyns/mobiki/internal/fsutil"
)

// ErrBackend marks a failure of the configured asset storage backend (for
// example an unreachable or misconfigured S3-compatible endpoint). Errors wrap
// it so the web layer can return a generic 502 without leaking backend details.
var ErrBackend = errors.New("asset storage backend error")

var errBackendNotFound = errors.New("asset object not found")

// Backend is the storage abstraction beneath Store. Keys are slash-separated,
// deterministic object keys relative to the configured backend root, for
// example "images/asset-<id>/content" and "images/asset-<id>/asset.json".
type Backend interface {
	// Name identifies the backend ("filesystem" or "s3").
	Name() string
	// ObjectKey returns the deterministic key for a validated kind, asset ID
	// and leaf ("content" or "asset.json").
	ObjectKey(kind, assetID, leaf string) (string, error)
	// Put writes exactly size bytes from r to key. The caller guarantees the
	// reader contains size bytes. Implementations stream the payload.
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	// Get returns a streaming reader for key. Missing objects return an error
	// satisfying IsNotFound.
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// Stat returns the size of key. Missing objects return IsNotFound.
	Stat(ctx context.Context, key string) (int64, error)
	// Delete removes key. Deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error
}

// IsNotFound reports whether err means the backend object does not exist.
func IsNotFound(err error) bool {
	return errors.Is(err, errBackendNotFound) || errors.Is(err, fs.ErrNotExist)
}

// fsBackend is the local filesystem backend rooted at <data_dir>/assets. The
// Store keeps its historical atomic rename layout directly on disk, but the
// backend implements the same interface for completeness and tests.
type fsBackend struct {
	root string
}

func newFSBackend(root string) *fsBackend {
	return &fsBackend{root: root}
}

func (b *fsBackend) Name() string { return "filesystem" }

func (b *fsBackend) ObjectKey(kind, assetID, leaf string) (string, error) {
	if !isAssetKind(kind) {
		return "", fmt.Errorf("%w: invalid kind", ErrInvalidID)
	}
	if err := validateAssetID(assetID); err != nil {
		return "", err
	}
	switch leaf {
	case "content", "asset.json":
	default:
		return "", fmt.Errorf("%w: invalid object leaf", ErrInvalidID)
	}
	return kind + "/" + assetID + "/" + leaf, nil
}

func (b *fsBackend) path(key string) (string, error) {
	if key == "" || filepath.IsAbs(key) {
		return "", fmt.Errorf("%w: invalid object key", ErrInvalidID)
	}
	return fsutil.SafeJoin(b.root, filepath.FromSlash(key))
}

func (b *fsBackend) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	p, err := b.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return fmt.Errorf("%w: create object dir: %v", ErrBackend, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".tmp-*")
	if err != nil {
		return fmt.Errorf("%w: create temp object: %v", ErrBackend, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("%w: chmod temp object: %v", ErrBackend, err)
	}
	written, err := io.Copy(tmp, r)
	if err != nil {
		_ = tmp.Close()
		return fmt.Errorf("%w: write object: %v", ErrBackend, err)
	}
	if size >= 0 && written != size {
		_ = tmp.Close()
		return fmt.Errorf("%w: object size mismatch (%d != %d)", ErrBackend, written, size)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("%w: sync object: %v", ErrBackend, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("%w: close object: %v", ErrBackend, err)
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %v", ErrBackend, ctx.Err())
	}
	if err := os.Rename(tmpName, p); err != nil {
		return fmt.Errorf("%w: publish object: %v", ErrBackend, err)
	}
	cleanup = false
	return nil
}

func (b *fsBackend) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, fmt.Errorf("%w: %v", ErrBackend, ctx.Err())
	}
	p, err := b.path(key)
	if err != nil {
		return nil, err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", errBackendNotFound, key)
		}
		return nil, fmt.Errorf("%w: stat object: %v", ErrBackend, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: object is not a regular file", ErrBackend)
	}
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", errBackendNotFound, key)
		}
		return nil, fmt.Errorf("%w: open object: %v", ErrBackend, err)
	}
	return f, nil
}

func (b *fsBackend) Stat(ctx context.Context, key string) (int64, error) {
	if ctx != nil && ctx.Err() != nil {
		return 0, fmt.Errorf("%w: %v", ErrBackend, ctx.Err())
	}
	p, err := b.path(key)
	if err != nil {
		return 0, err
	}
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, fmt.Errorf("%w: %s", errBackendNotFound, key)
		}
		return 0, fmt.Errorf("%w: stat object: %v", ErrBackend, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return 0, fmt.Errorf("%w: object is not a regular file", ErrBackend)
	}
	return fi.Size(), nil
}

func (b *fsBackend) Delete(ctx context.Context, key string) error {
	if ctx != nil && ctx.Err() != nil {
		return fmt.Errorf("%w: %v", ErrBackend, ctx.Err())
	}
	p, err := b.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: delete object: %v", ErrBackend, err)
	}
	return nil
}
