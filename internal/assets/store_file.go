package assets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/worotyns/mobiki/internal/fsutil"
	"github.com/worotyns/mobiki/internal/model"
)

func encodeAssetMeta(meta *AssetMeta) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(meta); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func wrapBackendError(op string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrBackend) || errors.Is(err, errBackendNotFound) || errors.Is(err, ErrInvalidID) {
		return err
	}
	return fmt.Errorf("%w: %s failed: %s", ErrBackend, op, redactS3Secrets(err.Error()))
}

// ImportFile validates and stores an already-staged upload file. Filesystem
// storage publishes the file atomically without copying it again; S3 storage
// streams it to the bucket. The caller owns the staging path on error and
// should remove it when done.
func (s *Store) ImportFile(path, filename, createdBy string) (*AssetMeta, error) {
	if s == nil || s.root == "" {
		return nil, errors.New("assets: nil store")
	}
	if path == "" {
		return nil, errors.New("assets: empty upload path")
	}
	fi, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: upload staging file is missing", ErrUnsupported)
		}
		return nil, fmt.Errorf("assets: stat upload staging file: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: upload staging is not a regular file", ErrInvalidID)
	}
	if fi.Size() <= 0 {
		return nil, fmt.Errorf("%w: empty file", ErrUnsupported)
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("assets: open upload staging file: %w", err)
	}
	sniff := make([]byte, sniffBytes)
	n, readErr := io.ReadFull(f, sniff)
	_ = f.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("assets: read upload: %w", readErr)
	}
	plan, err := classifyUpload(filename, sniff[:n])
	if err != nil {
		return nil, err
	}
	limit := s.limitForKind(plan.kind)
	if fi.Size() > limit {
		return nil, ErrTooLarge
	}

	if s.isFilesystem() {
		return s.importFileFS(path, plan, createdBy, fi.Size())
	}
	return s.putS3FromFile(context.Background(), path, fi.Size(), plan, createdBy)
}

func (s *Store) importFileFS(filePath string, plan uploadPlan, createdBy string, size int64) (*AssetMeta, error) {
	kind := plan.kind
	kindDir, err := fsutil.SafeJoin(s.root, kind)
	if err != nil {
		return nil, fmt.Errorf("%w: unsafe kind path: %v", ErrInvalidID, err)
	}
	if fi, err := os.Lstat(kindDir); err != nil {
		return nil, fmt.Errorf("assets: stat %s dir: %w", kind, err)
	} else if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return nil, fmt.Errorf("%w: kind directory is not safe", ErrInvalidID)
	}
	staging, err := os.MkdirTemp(kindDir, tmpDirPrefix)
	if err != nil {
		return nil, fmt.Errorf("assets: create staging dir: %w", err)
	}
	defer func() {
		if staging != "" {
			_ = os.RemoveAll(staging)
		}
	}()
	if err := os.Chmod(staging, 0o755); err != nil {
		return nil, fmt.Errorf("assets: chmod staging dir: %w", err)
	}
	contentPath := filepath.Join(staging, "content")
	if err := moveOrCopyFile(filePath, contentPath); err != nil {
		return nil, fmt.Errorf("assets: stage upload content: %w", err)
	}
	if err := os.Chmod(contentPath, 0o644); err != nil {
		return nil, fmt.Errorf("assets: chmod content: %w", err)
	}
	if cf, err := os.Open(contentPath); err == nil {
		_ = cf.Sync()
		_ = cf.Close()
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
			continue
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

func moveOrCopyFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = out.Close()
			_ = os.Remove(dst)
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	ok = true
	_ = in.Close()
	if err := os.Remove(src); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Store) allocateBackendID(ctx context.Context, kind string) (string, error) {
	const maxAttempts = 8
	for attempt := 0; attempt < maxAttempts; attempt++ {
		id, err := fsutil.GenerateID("asset", assetIDBytes)
		if err != nil {
			return "", fmt.Errorf("assets: generate id: %w", err)
		}
		metaKey, err := s.backend.ObjectKey(kind, id, "asset.json")
		if err != nil {
			return "", err
		}
		contentKey, err := s.backend.ObjectKey(kind, id, "content")
		if err != nil {
			return "", err
		}
		exists := false
		for _, key := range []string{metaKey, contentKey} {
			_, statErr := s.backend.Stat(ctx, key)
			if statErr == nil {
				exists = true
				break
			}
			if !IsNotFound(statErr) {
				return "", wrapBackendError("stat", statErr)
			}
		}
		if !exists {
			return id, nil
		}
	}
	return "", errors.New("assets: could not allocate a unique asset id")
}

func (s *Store) putS3FromFile(ctx context.Context, contentPath string, size int64, plan uploadPlan, createdBy string) (*AssetMeta, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	id, err := s.allocateBackendID(ctx, plan.kind)
	if err != nil {
		return nil, err
	}
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	meta := &AssetMeta{
		SchemaVersion: model.SchemaVersion,
		AssetID:       id,
		Kind:          plan.kind,
		Filename:      plan.name,
		ContentType:   plan.contentType,
		Size:          size,
		CreatedAt:     now().UTC(),
		CreatedBy:     createdBy,
	}
	metaBytes, err := encodeAssetMeta(meta)
	if err != nil {
		return nil, fmt.Errorf("assets: encode asset metadata: %w", err)
	}
	contentKey, err := s.backend.ObjectKey(plan.kind, id, "content")
	if err != nil {
		return nil, err
	}
	metaKey, err := s.backend.ObjectKey(plan.kind, id, "asset.json")
	if err != nil {
		return nil, err
	}
	f, err := os.Open(contentPath)
	if err != nil {
		return nil, fmt.Errorf("assets: open staged content: %w", err)
	}
	putErr := s.backend.Put(ctx, contentKey, f, size, meta.ContentType)
	_ = f.Close()
	if putErr != nil {
		return nil, wrapBackendError("put content", putErr)
	}
	if err := s.backend.Put(ctx, metaKey, bytes.NewReader(metaBytes), int64(len(metaBytes)), "application/json"); err != nil {
		_ = s.backend.Delete(ctx, contentKey)
		return nil, wrapBackendError("put metadata", err)
	}
	return meta, nil
}
