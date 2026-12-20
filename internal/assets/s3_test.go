package assets

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// memoryBackend is an in-memory Backend used to unit-test Store and JobManager
// without touching a network service.
type memoryBackend struct {
	mu      sync.Mutex
	objects map[string][]byte
	types   map[string]string
	failPut func(key string) error
	failGet func(key string) error
	statErr error
}

func newMemoryBackend() *memoryBackend {
	return &memoryBackend{objects: map[string][]byte{}, types: map[string]string{}}
}

func (b *memoryBackend) Name() string { return "s3" }

func (b *memoryBackend) ObjectKey(kind, assetID, leaf string) (string, error) {
	if !isAssetKind(kind) {
		return "", ErrInvalidID
	}
	if err := validateAssetID(assetID); err != nil {
		return "", err
	}
	return "assets/" + kind + "/" + assetID + "/" + leaf, nil
}

func (b *memoryBackend) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if b.failPut != nil {
		if err := b.failPut(key); err != nil {
			return err
		}
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrBackend, err)
	}
	if int64(len(data)) != size {
		return fmt.Errorf("%w: size mismatch %d != %d", ErrBackend, len(data), size)
	}
	b.mu.Lock()
	b.objects[key] = data
	b.types[key] = contentType
	b.mu.Unlock()
	return nil
}

func (b *memoryBackend) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if b.failGet != nil {
		if err := b.failGet(key); err != nil {
			return nil, err
		}
	}
	b.mu.Lock()
	data, ok := b.objects[key]
	b.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", errBackendNotFound, key)
	}
	return io.NopCloser(bytes.NewReader(append([]byte(nil), data...))), nil
}

func (b *memoryBackend) Stat(ctx context.Context, key string) (int64, error) {
	if b.statErr != nil {
		return 0, b.statErr
	}
	b.mu.Lock()
	data, ok := b.objects[key]
	b.mu.Unlock()
	if !ok {
		return 0, fmt.Errorf("%w: %s", errBackendNotFound, key)
	}
	return int64(len(data)), nil
}

func (b *memoryBackend) Delete(ctx context.Context, key string) error {
	b.mu.Lock()
	delete(b.objects, key)
	b.mu.Unlock()
	return nil
}

func (b *memoryBackend) keys() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for k := range b.objects {
		out = append(out, k)
	}
	return out
}

func TestStoreWithMemoryBackendRoundTripAndValidation(t *testing.T) {
	backend := newMemoryBackend()
	dataDir := t.TempDir()
	store, err := NewStore(dataDir, 128, WithMaxVideoBytes(512), WithBackend(backend))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if store.BackendKind() != "s3" {
		t.Fatalf("backend kind = %q", store.BackendKind())
	}
	meta, err := store.Save(bytes.NewReader(pngBytes), "My Secret Photo.png", "author-1")
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if meta.Kind != "images" || meta.ContentType != "image/png" || meta.Size != int64(len(pngBytes)) {
		t.Fatalf("meta = %+v", meta)
	}
	contentKey := "assets/images/" + meta.AssetID + "/content"
	metaKey := "assets/images/" + meta.AssetID + "/asset.json"
	keys := backend.keys()
	if len(keys) != 2 {
		t.Fatalf("backend keys = %v", keys)
	}
	for _, key := range keys {
		if strings.Contains(key, "Secret") || strings.Contains(key, "Photo") {
			t.Fatalf("original filename leaked into key %q", key)
		}
	}
	if _, ok := backend.objects[contentKey]; !ok {
		t.Fatalf("missing content key %q in %v", contentKey, keys)
	}
	if _, ok := backend.objects[metaKey]; !ok {
		t.Fatalf("missing metadata key %q in %v", metaKey, keys)
	}
	if backend.types[contentKey] != "image/png" {
		t.Errorf("content content-type = %q", backend.types[contentKey])
	}
	// No local asset directory or staging remains after S3 save.
	assertNoTempDirs(t, filepath.Join(dataDir, "assets"))
	entries, _ := os.ReadDir(filepath.Join(dataDir, "assets", "images"))
	if len(entries) != 0 {
		t.Fatalf("local images dir not empty: %v", entries)
	}

	loaded, err := store.LoadMeta(meta.AssetID)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	if loaded.Filename != "My Secret Photo.png" || loaded.Size != meta.Size {
		t.Fatalf("loaded meta = %+v", loaded)
	}
	openedMeta, rc, err := store.OpenContent(meta.AssetID)
	if err != nil {
		t.Fatalf("OpenContent: %v", err)
	}
	data, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("read content: %v", err)
	}
	if openedMeta.AssetID != meta.AssetID || !bytes.Equal(data, pngBytes) {
		t.Fatalf("round trip mismatch")
	}

	// Identical validation and limits as filesystem.
	if _, err := store.Save(strings.NewReader("<html><body>x</body></html>"), "evil.html", "author-1"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unsupported file = %v, want ErrUnsupported", err)
	}
	tooBig := bytes.Repeat([]byte("a"), 129)
	if _, err := store.Save(bytes.NewReader(tooBig), "big.txt", "author-1"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("too large text = %v, want ErrTooLarge", err)
	}
	video := append(append([]byte{}, webmBytes...), bytes.Repeat([]byte("v"), 300)...)
	videoMeta, err := store.Save(bytes.NewReader(video), "clip.webm", "author-1")
	if err != nil {
		t.Fatalf("video Save: %v", err)
	}
	if videoMeta.Kind != "video" || videoMeta.Size != int64(len(video)) {
		t.Fatalf("video meta = %+v", videoMeta)
	}
	if _, err := store.LoadMeta("../asset-abcdef123456"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("invalid id = %v", err)
	}
	if _, err := store.LoadMeta("asset-ffffffffffffffff"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing meta = %v", err)
	}
}

func TestStoreS3MetadataSizeLimit(t *testing.T) {
	backend := newMemoryBackend()
	store, err := NewStore(t.TempDir(), 0, WithBackend(backend))
	if err != nil {
		t.Fatal(err)
	}
	meta, err := store.Save(bytes.NewReader(pngBytes), "pixel.png", "author-1")
	if err != nil {
		t.Fatal(err)
	}
	metaKey := "assets/images/" + meta.AssetID + "/asset.json"
	backend.mu.Lock()
	original := append([]byte(nil), backend.objects[metaKey]...)
	backend.objects[metaKey] = append(original, bytes.Repeat([]byte(" "), maxAssetMetaBytes)...)
	backend.mu.Unlock()
	if _, err := store.LoadMeta(meta.AssetID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("LoadMeta oversized metadata = %v, want ErrCorrupt", err)
	}
}

func TestStoreS3BackendFailuresCleanupAndErrors(t *testing.T) {
	backend := newMemoryBackend()
	dataDir := t.TempDir()
	store, err := NewStore(dataDir, 0, WithBackend(backend))
	if err != nil {
		t.Fatal(err)
	}
	// Simulate metadata upload failure after content upload: content must be removed.
	backend.failPut = func(key string) error {
		if strings.HasSuffix(key, "/asset.json") {
			return fmt.Errorf("%w: inject metadata failure", ErrBackend)
		}
		return nil
	}
	if _, err := store.Save(bytes.NewReader(pngBytes), "cat.png", "author-1"); !errors.Is(err, ErrBackend) {
		t.Fatalf("Save metadata failure = %v, want ErrBackend", err)
	}
	if keys := backend.keys(); len(keys) != 0 {
		t.Fatalf("orphan objects left after failed metadata upload: %v", keys)
	}
	assertNoTempDirs(t, filepath.Join(dataDir, "assets"))

	backend.failPut = nil
	meta, err := store.Save(bytes.NewReader(pngBytes), "cat.png", "author-1")
	if err != nil {
		t.Fatal(err)
	}

	// Backend read failures map to ErrBackend without leaking details.
	backend.failGet = func(key string) error {
		return fmt.Errorf("%w: inject get failure", ErrBackend)
	}
	if _, err := store.LoadMeta(meta.AssetID); !errors.Is(err, ErrBackend) {
		t.Fatalf("LoadMeta backend failure = %v", err)
	}
	if _, _, err := store.OpenContent(meta.AssetID); !errors.Is(err, ErrBackend) {
		t.Fatalf("OpenContent backend failure = %v", err)
	}
	backend.failGet = nil

	// Missing content with existing metadata is corruption.
	contentKey := "assets/images/" + meta.AssetID + "/content"
	backend.mu.Lock()
	delete(backend.objects, contentKey)
	backend.mu.Unlock()
	if _, _, err := store.OpenContent(meta.AssetID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("OpenContent missing content = %v, want ErrCorrupt", err)
	}
}

func TestImportFileFilesystemMovesStagedFile(t *testing.T) {
	store, dataDir := newTestStore(t, 0)
	stagingDir := t.TempDir()
	staged := filepath.Join(stagingDir, "upload.part")
	if err := os.WriteFile(staged, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	meta, err := store.ImportFile(staged, "dir/photo.png", "author-1")
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}
	if meta.Kind != "images" || meta.ContentType != "image/png" || meta.Filename != "photo.png" {
		t.Fatalf("meta = %+v", meta)
	}
	if _, err := os.Lstat(staged); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staging file should have been moved, stat err=%v", err)
	}
	contentPath := filepath.Join(dataDir, "assets", "images", meta.AssetID, "content")
	got, err := os.ReadFile(contentPath)
	if err != nil || !bytes.Equal(got, pngBytes) {
		t.Fatalf("stored content mismatch: %v", err)
	}
	if fi, err := os.Stat(contentPath); err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("content permissions = %v, err=%v", fi.Mode().Perm(), err)
	}

	// Unsupported staged file is rejected without creating an asset.
	bad := filepath.Join(stagingDir, "bad.part")
	if err := os.WriteFile(bad, []byte("<html></html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ImportFile(bad, "bad.html", "author-1"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unsupported ImportFile = %v", err)
	}
	// Oversized staged file is rejected by the per-kind limit.
	storeSmall, _ := newTestStore(t, 16)
	big := filepath.Join(stagingDir, "big.part")
	if err := os.WriteFile(big, bytes.Repeat([]byte("a"), 32), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := storeSmall.ImportFile(big, "big.txt", "author-1"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized ImportFile = %v", err)
	}
}

func TestImportFileMemoryBackend(t *testing.T) {
	backend := newMemoryBackend()
	store, err := NewStore(t.TempDir(), 0, WithBackend(backend))
	if err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(t.TempDir(), "upload.part")
	if err := os.WriteFile(staged, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	meta, err := store.ImportFile(staged, "photo.png", "author-1")
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}
	if len(backend.keys()) != 2 {
		t.Fatalf("keys = %v", backend.keys())
	}
	if _, err := os.Stat(staged); err != nil {
		t.Fatalf("S3 ImportFile should leave staging for caller cleanup: %v", err)
	}
	if _, rc, err := store.OpenContent(meta.AssetID); err != nil {
		t.Fatal(err)
	} else {
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		if !bytes.Equal(data, pngBytes) {
			t.Fatal("content mismatch")
		}
	}
}

// --- S3 SDK integration via an httptest path-style endpoint ---

type s3Mock struct {
	mu      sync.Mutex
	bucket  string
	objects map[string][]byte
	types   map[string]string
	reqs    []string
	fail    atomic.Bool
	secret  string
}

type s3ErrorXML struct {
	XMLName xml.Name `xml:"Error"`
	Code    string   `xml:"Code"`
	Message string   `xml:"Message"`
}

func newS3Mock(bucket string) *s3Mock {
	return &s3Mock{bucket: bucket, objects: map[string][]byte{}, types: map[string]string{}}
}

func (m *s3Mock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	m.reqs = append(m.reqs, r.Method+" "+r.URL.Path)
	fail := m.fail.Load()
	secret := m.secret
	m.mu.Unlock()
	prefix := "/" + m.bucket + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		http.NotFound(w, r)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, prefix)
	if fail {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "<Error><Code>InternalError</Code><Message>"+secret+"</Message></Error>")
		return
	}
	switch r.Method {
	case http.MethodPut:
		data, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read", http.StatusBadRequest)
			return
		}
		m.mu.Lock()
		m.objects[key] = data
		m.types[key] = r.Header.Get("Content-Type")
		m.mu.Unlock()
		w.Header().Set("ETag", `"mock-etag"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		m.mu.Lock()
		data, ok := m.objects[key]
		ct := m.types[key]
		m.mu.Unlock()
		if !ok {
			m.writeNotFound(w)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
		if ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	case http.MethodHead:
		m.mu.Lock()
		data, ok := m.objects[key]
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
		w.WriteHeader(http.StatusOK)
	case http.MethodDelete:
		m.mu.Lock()
		delete(m.objects, key)
		m.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (m *s3Mock) writeNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusNotFound)
	_ = xml.NewEncoder(w).Encode(s3ErrorXML{Code: "NoSuchKey", Message: "missing"})
}

func (m *s3Mock) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.reqs)
}

func newS3TestBackend(t *testing.T, mock *s3Mock) (*Store, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(mock)
	t.Cleanup(srv.Close)
	t.Setenv("MOBIKI_S3_ACCESS_KEY_ID", "test-access-key")
	t.Setenv("MOBIKI_S3_SECRET_ACCESS_KEY", "super-secret-key-value")
	t.Setenv("MOBIKI_S3_SESSION_TOKEN", "test-session-token")
	backend, err := NewS3Backend(context.Background(), S3Config{
		Endpoint:  srv.URL,
		Bucket:    mock.bucket,
		Region:    "us-east-1",
		Prefix:    "assets/",
		PathStyle: true,
	})
	if err != nil {
		t.Fatalf("NewS3Backend: %v", err)
	}
	if mock.count() != 0 {
		t.Fatalf("NewS3Backend performed network requests: %d", mock.count())
	}
	store, err := NewStore(t.TempDir(), 1<<20, WithBackend(backend))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return store, srv
}

func TestS3BackendPathStyleMockRoundTrip(t *testing.T) {
	mock := newS3Mock("test-bucket")
	mock.secret = "super-secret-key-value"
	store, _ := newS3TestBackend(t, mock)

	meta, err := store.Save(bytes.NewReader(pngBytes), "private name.png", "author-1")
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if meta.Kind != "images" || meta.ContentType != "image/png" || meta.Size != int64(len(pngBytes)) {
		t.Fatalf("meta = %+v", meta)
	}
	contentKey := "assets/images/" + meta.AssetID + "/content"
	metaKey := "assets/images/" + meta.AssetID + "/asset.json"
	mock.mu.Lock()
	_, hasContent := mock.objects[contentKey]
	_, hasMeta := mock.objects[metaKey]
	contentType := mock.types[contentKey]
	reqs := append([]string(nil), mock.reqs...)
	mock.mu.Unlock()
	if !hasContent || !hasMeta {
		t.Fatalf("missing objects; keys=%v reqs=%v", mapKeys(mock.objects), reqs)
	}
	if contentType != "image/png" {
		t.Errorf("content type = %q", contentType)
	}
	foundPathStyle := false
	for _, r := range reqs {
		if strings.Contains(r, " /test-bucket/assets/images/"+meta.AssetID+"/content") {
			foundPathStyle = true
		}
		if strings.Contains(r, "private") || strings.Contains(r, "name.png") {
			t.Fatalf("original filename leaked in request path: %s", r)
		}
	}
	if !foundPathStyle {
		t.Fatalf("expected path-style bucket request, got %v", reqs)
	}

	// LoadMeta via GetObject, status route via OpenContent.
	loaded, err := store.LoadMeta(meta.AssetID)
	if err != nil {
		t.Fatalf("LoadMeta: %v", err)
	}
	if loaded.AssetID != meta.AssetID || loaded.Filename != "private name.png" {
		t.Fatalf("loaded meta = %+v", loaded)
	}
	_, rc, err := store.OpenContent(meta.AssetID)
	if err != nil {
		t.Fatalf("OpenContent: %v", err)
	}
	data, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || !bytes.Equal(data, pngBytes) {
		t.Fatalf("content mismatch: %v", err)
	}

	// Direct backend Stat/Delete.
	backend := store.backend.(*S3Backend)
	key, err := backend.ObjectKey("images", meta.AssetID, "content")
	if err != nil {
		t.Fatal(err)
	}
	if size, err := backend.Stat(context.Background(), key); err != nil || size != int64(len(pngBytes)) {
		t.Fatalf("Stat = %d, %v", size, err)
	}
	if err := backend.Delete(context.Background(), key); err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Stat(context.Background(), key); !IsNotFound(err) {
		t.Fatalf("Stat after Delete = %v, want not found", err)
	}

	// ImportFile streams into S3.
	staged := filepath.Join(t.TempDir(), "upload.part")
	if err := os.WriteFile(staged, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	imported, err := store.ImportFile(staged, "photo.png", "author-2")
	if err != nil {
		t.Fatalf("ImportFile: %v", err)
	}
	if imported.Kind != "images" {
		t.Fatalf("imported meta = %+v", imported)
	}
	_ = os.Remove(staged)
}

func mapKeys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestS3BackendErrorsAndSecretRedaction(t *testing.T) {
	mock := newS3Mock("test-bucket")
	mock.secret = "super-secret-key-value"
	store, _ := newS3TestBackend(t, mock)

	// Missing asset metadata is a normal 404, not a backend failure.
	if _, err := store.LoadMeta("asset-0123456789abcdef"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LoadMeta missing = %v", err)
	}

	// Backend failure returns ErrBackend and never includes credentials.
	mock.fail.Store(true)
	_, err := store.Save(bytes.NewReader(pngBytes), "cat.png", "author-1")
	if !errors.Is(err, ErrBackend) {
		t.Fatalf("Save failure = %v, want ErrBackend", err)
	}
	if err == nil || strings.Contains(err.Error(), "super-secret-key-value") {
		t.Fatalf("backend error leaked secret: %v", err)
	}
	if strings.Contains(err.Error(), "test-access-key") || strings.Contains(err.Error(), "test-session-token") {
		t.Fatalf("backend error leaked credential: %v", err)
	}

	// Invalid local credentials pairing fails early.
	t.Setenv("MOBIKI_S3_ACCESS_KEY_ID", "only-key")
	t.Setenv("MOBIKI_S3_SECRET_ACCESS_KEY", "")
	if _, err := NewS3Backend(context.Background(), S3Config{Bucket: "b", Region: "r"}); err == nil {
		t.Fatal("partial MOBIKI_S3 credentials accepted")
	}
}

func TestS3BackendUsesStandardAWSEnvWhenMobikiEnvUnset(t *testing.T) {
	mock := newS3Mock("test-bucket")
	srv := httptest.NewServer(mock)
	defer srv.Close()

	t.Setenv("MOBIKI_S3_ACCESS_KEY_ID", "")
	t.Setenv("MOBIKI_S3_SECRET_ACCESS_KEY", "")
	t.Setenv("MOBIKI_S3_SESSION_TOKEN", "")
	t.Setenv("AWS_ACCESS_KEY_ID", "aws-access-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "aws-secret-key")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	backend, err := NewS3Backend(context.Background(), S3Config{
		Endpoint: srv.URL, Bucket: "test-bucket", Region: "us-east-1", PathStyle: true,
	})
	if err != nil {
		t.Fatalf("NewS3Backend: %v", err)
	}
	if err := backend.Put(context.Background(), "assets/x", strings.NewReader("abc"), 3, "text/plain"); err != nil {
		t.Fatalf("Put with standard AWS env: %v", err)
	}
}
